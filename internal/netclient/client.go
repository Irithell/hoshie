package netclient

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const caBundleHint = "set SSL_CERT_FILE to a CA bundle file (Termux: $PREFIX/etc/tls/cert.pem)"

var defaultSystemCACertPaths = []string{
	"/etc/ssl/certs/ca-certificates.crt",
	"/etc/ssl/cert.pem",
	"/etc/pki/tls/certs/ca-bundle.crt",
	"/system/etc/security/cacerts",
}

var (
	sharedOnce sync.Once
	shared     *http.Client
)

// Shared returns the process-wide client. It has no overall timeout: callers bound each request with a context.
func Shared() *http.Client {
	sharedOnce.Do(func() { shared = newClient(buildResolver(), os.Getenv("PREFIX"), defaultSystemCACertPaths) })
	return shared
}

func newClient(resolver *net.Resolver, prefix string, caPaths []string) *http.Client {
	return &http.Client{Transport: &caFallback{
		base:     newTransport(resolver, nil),
		resolver: resolver,
		prefix:   prefix,
		caPaths:  caPaths,
	}}
}

// newTransport clones the default transport; resolver and roots are applied only when set.
// SSL_CERT_FILE and SSL_CERT_DIR keep working through the default system pool.
func newTransport(resolver *net.Resolver, roots *x509.CertPool) *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	if resolver != nil {
		dialer := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second, Resolver: resolver}
		t.DialContext = dialIPv4First(dialer.DialContext)
	}
	if roots != nil {
		t.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	}
	return t
}

// caFallback retries a request once with the CA bundle files when the system roots do not know the server's
// authority (a CGO_ENABLED=0 binary on Termux may not find them). Once that pool is built every later request
// uses it directly: it holds the system roots plus the bundle files, so it trusts everything the first did.
type caFallback struct {
	base     http.RoundTripper
	resolver *net.Resolver
	prefix   string
	caPaths  []string

	once  sync.Once
	retry atomic.Pointer[http.Transport]
}

func (c *caFallback) RoundTrip(req *http.Request) (*http.Response, error) {
	if r := c.retry.Load(); r != nil {
		return r.RoundTrip(req)
	}
	resp, err := c.base.RoundTrip(req)
	if err == nil || !isUnknownAuthorityError(err) {
		return resp, err
	}
	c.once.Do(func() {
		if pool, ok := loadFallbackCertPool(c.prefix, c.caPaths); ok {
			c.retry.Store(newTransport(c.resolver, pool))
		}
	})
	r := c.retry.Load()
	if r == nil || (req.Body != nil && req.Body != http.NoBody && req.GetBody == nil) {
		return nil, withCABundleHint(err)
	}
	if req.GetBody != nil {
		if req.Body, err = req.GetBody(); err != nil {
			return nil, err
		}
	}
	resp, err = r.RoundTrip(req)
	if err != nil && isUnknownAuthorityError(err) {
		// Report the retry's own error otherwise: once the bundle is trusted the failure can be anything else.
		return nil, withCABundleHint(err)
	}
	return resp, err
}

// dialIPv4First is used with the fallback resolver (Android/Termux). Some mobile networks
// never answer AAAA queries sent to public DNS servers, and Go waits for that query to time
// out (about 20 s) before using the A records. Dialing tcp4 asks only for A records; plain
// tcp is tried only when IPv4 fails, for networks without IPv4.
func dialIPv4First(dial func(ctx context.Context, network, address string) (net.Conn, error)) func(ctx context.Context, network, address string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		if network != "tcp" {
			return dial(ctx, network, address)
		}
		conn, err := dial(ctx, "tcp4", address)
		if err == nil || ctx.Err() != nil {
			return conn, err
		}
		return dial(ctx, network, address)
	}
}

// isUnknownAuthorityError matches unknown/missing CA root failures returned by
// Go's TLS handshake without retrying unrelated errors (e.g. connection refused
// or hostname mismatches). On Go 1.23+, tls.CertificateVerificationError wraps
// x509.UnknownAuthorityError.
func isUnknownAuthorityError(err error) bool {
	var unknownAuth x509.UnknownAuthorityError
	if errors.As(err, &unknownAuth) {
		return true
	}
	var sysRoots x509.SystemRootsError
	return errors.As(err, &sysRoots)
}

func withCABundleHint(err error) error {
	return fmt.Errorf("%w; %s", err, caBundleHint)
}

// existingCACertFiles returns existing CA certificate files in strict order:
//  1. $PREFIX/etc/tls/cert.pem (only when PREFIX is non-empty)
//  2. $PREFIX/etc/ssl/certs/ca-certificates.crt (only when PREFIX is non-empty)
//  3. candidatePaths (regular files directly, and regular files inside directory entries)
func existingCACertFiles(prefix string, candidatePaths []string) []string {
	var candidates []string
	if trimmed := strings.TrimSpace(prefix); trimmed != "" {
		candidates = append(
			candidates,
			filepath.Join(trimmed, "etc", "tls", "cert.pem"),
			filepath.Join(trimmed, "etc", "ssl", "certs", "ca-certificates.crt"),
		)
	}
	candidates = append(candidates, candidatePaths...)

	var existing []string
	seen := make(map[string]struct{})
	addFile := func(path string) {
		if _, dup := seen[path]; dup {
			return
		}
		seen[path] = struct{}{}
		existing = append(existing, path)
	}

	for _, path := range candidates {
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		if !info.IsDir() {
			if info.Mode().IsRegular() {
				addFile(path)
			}
			continue
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			fullPath := filepath.Join(path, entry.Name())
			entryInfo, err := os.Stat(fullPath)
			if err != nil || entryInfo.IsDir() || !entryInfo.Mode().IsRegular() {
				continue
			}
			addFile(fullPath)
		}
	}
	return existing
}

func loadFallbackCertPool(prefix string, candidatePaths []string) (*x509.CertPool, bool) {
	files := existingCACertFiles(prefix, candidatePaths)
	if len(files) == 0 {
		return nil, false
	}

	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}

	loadedAny := false
	for _, path := range files {
		pemBytes, readErr := os.ReadFile(path)
		if readErr != nil {
			continue
		}
		if pool.AppendCertsFromPEM(pemBytes) {
			loadedAny = true
		}
	}
	if !loadedAny {
		return nil, false
	}
	return pool, true
}
