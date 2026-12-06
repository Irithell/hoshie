package netclient

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestExistingCACertFiles(t *testing.T) {
	t.Run("PREFIX defined with files preserves exact candidate order", func(t *testing.T) {
		root := t.TempDir()
		prefix := filepath.Join(root, "prefix")
		prefixTLS := filepath.Join(prefix, "etc", "tls", "cert.pem")
		prefixSSL := filepath.Join(prefix, "etc", "ssl", "certs", "ca-certificates.crt")
		sysA := filepath.Join(root, "sys-a.crt")
		sysB := filepath.Join(root, "sys-b.pem")
		cacertsDir := filepath.Join(root, "cacerts")
		cacertFile1 := filepath.Join(cacertsDir, "11111111.0")
		cacertFile2 := filepath.Join(cacertsDir, "22222222.0")

		for _, f := range []string{prefixTLS, prefixSSL, sysA, sysB, cacertFile1, cacertFile2} {
			if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(f, []byte("cert"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.MkdirAll(filepath.Join(cacertsDir, "nested-dir"), 0o755); err != nil {
			t.Fatal(err)
		}

		missingSys := filepath.Join(root, "missing.crt")
		got := existingCACertFiles(prefix, []string{sysA, missingSys, sysB, cacertsDir})
		want := []string{prefixTLS, prefixSSL, sysA, sysB, cacertFile1, cacertFile2}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("PREFIX defined without files skips missing prefix entries", func(t *testing.T) {
		root := t.TempDir()
		prefix := filepath.Join(root, "empty-prefix")
		if err := os.MkdirAll(prefix, 0o755); err != nil {
			t.Fatal(err)
		}
		sysFile := filepath.Join(root, "ca-bundle.crt")
		if err := os.WriteFile(sysFile, []byte("cert"), 0o644); err != nil {
			t.Fatal(err)
		}

		got := existingCACertFiles(prefix, []string{filepath.Join(root, "nope"), sysFile})
		want := []string{sysFile}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("only cacerts directory present returns regular files inside it", func(t *testing.T) {
		root := t.TempDir()
		cacertsDir := filepath.Join(root, "system-cacerts")
		f1 := filepath.Join(cacertsDir, "00673b5b.0")
		f2 := filepath.Join(cacertsDir, "04f60c28.0")
		for _, f := range []string{f1, f2} {
			if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(f, []byte("cert"), 0o644); err != nil {
				t.Fatal(err)
			}
		}

		got := existingCACertFiles("", []string{
			filepath.Join(root, "missing-1"),
			filepath.Join(root, "missing-2"),
			cacertsDir,
		})
		want := []string{f1, f2}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	})

	t.Run("no candidates present returns nil", func(t *testing.T) {
		root := t.TempDir()
		got := existingCACertFiles(filepath.Join(root, "missing-prefix"), []string{
			filepath.Join(root, "a"),
			filepath.Join(root, "b"),
		})
		if len(got) != 0 {
			t.Fatalf("expected no candidates, got %v", got)
		}
	})
}

func serverCertPEM(t *testing.T, srv *httptest.Server) []byte {
	t.Helper()
	cert := srv.Certificate()
	if cert == nil {
		t.Fatal("httptest server has nil Certificate()")
	}
	return pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: cert.Raw,
	})
}

func newEphemeralTLSServer(t *testing.T, handler http.Handler) *httptest.Server {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate ecdsa key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(42),
		Subject:      pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1)},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create self-signed cert: %v", err)
	}
	srv := httptest.NewUnstartedServer(handler)
	srv.TLS = &tls.Config{
		Certificates: []tls.Certificate{{
			Certificate: [][]byte{der},
			PrivateKey:  key,
		}},
		MinVersion: tls.VersionTLS12,
	}
	srv.StartTLS()
	return srv
}

func TestDialIPv4First(t *testing.T) {
	var calls []string
	fake := func(failTCP4 bool) func(ctx context.Context, network, address string) (net.Conn, error) {
		return func(ctx context.Context, network, address string) (net.Conn, error) {
			calls = append(calls, network)
			if network == "tcp4" && failTCP4 {
				return nil, errors.New("no IPv4")
			}
			c1, c2 := net.Pipe()
			_ = c2.Close()
			return c1, nil
		}
	}

	calls = nil
	if _, err := dialIPv4First(fake(false))(context.Background(), "tcp", "github.com:443"); err != nil || !reflect.DeepEqual(calls, []string{"tcp4"}) {
		t.Fatalf("expected a single tcp4 dial, got %v err=%v", calls, err)
	}

	calls = nil
	if _, err := dialIPv4First(fake(true))(context.Background(), "tcp", "github.com:443"); err != nil || !reflect.DeepEqual(calls, []string{"tcp4", "tcp"}) {
		t.Fatalf("expected tcp4 then tcp, got %v err=%v", calls, err)
	}

	calls = nil
	if _, err := dialIPv4First(fake(true))(context.Background(), "udp", "8.8.8.8:53"); err != nil || !reflect.DeepEqual(calls, []string{"udp"}) {
		t.Fatalf("expected other networks to pass through, got %v err=%v", calls, err)
	}
}

// writeBundle puts srv's certificate (after some non-PEM text, like Termux bundles) at $PREFIX/etc/tls/cert.pem.
func writeBundle(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	prefix := t.TempDir()
	certPath := filepath.Join(prefix, "etc", "tls", "cert.pem")
	if err := os.MkdirAll(filepath.Dir(certPath), 0o755); err != nil {
		t.Fatal(err)
	}
	bundle := append([]byte("# Android/Termux CA header\nSubject: Test\n"), serverCertPEM(t, srv)...)
	if err := os.WriteFile(certPath, bundle, 0o644); err != nil {
		t.Fatal(err)
	}
	return prefix
}

func get(c *http.Client, url string) (int, string, error) {
	resp, err := c.Get(url)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), err
}

func TestCAFallback(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/forbidden" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte("sums"))
	}))
	defer srv.Close()

	t.Run("no bundle: the certificate error comes back with the hint", func(t *testing.T) {
		c := newClient(nil, filepath.Join(t.TempDir(), "missing-prefix"), []string{filepath.Join(t.TempDir(), "missing.crt")})
		_, _, err := get(c, srv.URL)
		if !isUnknownAuthorityError(err) || !strings.Contains(err.Error(), caBundleHint) {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("bundle under PREFIX: retried once, then used directly", func(t *testing.T) {
		c := newClient(nil, writeBundle(t, srv), nil)
		for i := range 2 {
			if code, body, err := get(c, srv.URL); err != nil || code != 200 || body != "sums" {
				t.Fatalf("request %d: %d %q %v", i, code, body, err)
			}
		}
		if c.Transport.(*caFallback).retry.Load() == nil {
			t.Fatal("the bundle transport was not kept")
		}
	})

	t.Run("after the retry, an HTTP error is the server's answer", func(t *testing.T) {
		c := newClient(nil, writeBundle(t, srv), nil)
		if code, _, err := get(c, srv.URL+"/forbidden"); err != nil || code != http.StatusForbidden {
			t.Fatalf("got %d %v, want 403", code, err)
		}
	})

	t.Run("connection error: no retry, no hint", func(t *testing.T) {
		closed := httptest.NewTLSServer(http.NewServeMux())
		url := closed.URL
		closed.Close()
		c := newClient(nil, writeBundle(t, srv), nil)
		_, _, err := get(c, url)
		if err == nil || strings.Contains(err.Error(), caBundleHint) {
			t.Fatalf("err = %v", err)
		}
		if c.Transport.(*caFallback).retry.Load() != nil {
			t.Fatal("bundle loaded for a non-certificate error")
		}
	})

	t.Run("the bundle does not make an unknown server trusted", func(t *testing.T) {
		other := newEphemeralTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		defer other.Close()
		c := newClient(nil, writeBundle(t, srv), nil)
		_, _, err := get(c, other.URL)
		var unknownAuth x509.UnknownAuthorityError
		if !errors.As(err, &unknownAuth) || !strings.Contains(err.Error(), caBundleHint) {
			t.Fatalf("err = %v", err)
		}
	})
}
