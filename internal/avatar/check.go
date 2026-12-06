package avatar

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"os"
	"strings"
)

// Outcomes of Check.
const (
	CheckOK          = "ok"
	CheckPlaceholder = "placeholder" // Anilist's "no image" picture (…/default.jpg)
	CheckNotImage    = "not_image"   // answered, but not with an image
	CheckHTTPError   = "http_error"
	CheckNetwork     = "network_error"
	CheckTimeout     = "timeout"
	CheckMissingFile = "missing_file" // a local path that does not exist
)

// IsPlaceholder reports whether src is Anilist's "no image" picture.
func IsPlaceholder(src string) bool {
	i := strings.LastIndex(src, "/")
	return i >= 0 && strings.HasPrefix(src[i+1:], "default.")
}

// Check tells whether the card image at src can be loaded, without
// downloading it: a HEAD request, or a one-byte GET when the server refuses
// HEAD. detail explains anything but CheckOK.
func Check(ctx context.Context, client *http.Client, src string) (outcome, detail string) {
	if !IsURL(src) {
		if _, err := os.Stat(src); err != nil {
			return CheckMissingFile, err.Error()
		}
		return CheckOK, ""
	}
	if IsPlaceholder(src) {
		return CheckPlaceholder, "Anilist placeholder image"
	}
	resp, err := request(ctx, client, http.MethodHead, src)
	if err == nil && (resp.StatusCode == http.StatusMethodNotAllowed || resp.StatusCode == http.StatusNotImplemented) {
		resp.Body.Close()
		resp, err = request(ctx, client, http.MethodGet, src)
	}
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return CheckTimeout, err.Error()
		}
		return CheckNetwork, err.Error()
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return CheckHTTPError, fmt.Sprintf("HTTP %d", resp.StatusCode)
	}
	if mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); !strings.HasPrefix(mt, "image/") {
		return CheckNotImage, "content type " + resp.Header.Get("Content-Type")
	}
	return CheckOK, ""
}

func request(ctx context.Context, client *http.Client, method, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, nil)
	if err != nil {
		return nil, err
	}
	if method == http.MethodGet {
		req.Header.Set("Range", "bytes=0-0")
	}
	return client.Do(req)
}
