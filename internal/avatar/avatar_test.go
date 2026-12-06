package avatar

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	serrors "github.com/Irithell/hoshie/internal/errors"
)

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func wantCode(t *testing.T, err error, code serrors.Code) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected %s, got nil", code)
	}
	if got := serrors.ExtractCode(err); got != code {
		t.Fatalf("expected %s, got %s (%v)", code, got, err)
	}
}

func TestLoad_File(t *testing.T) {
	dir := t.TempDir()
	ok := filepath.Join(dir, "ok.png")
	os.WriteFile(ok, pngBytes(t, 4, 6), 0o644)
	img, err := Load(context.Background(), http.DefaultClient, ok, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 4 || b.Dy() != 6 {
		t.Fatalf("bounds = %v", b)
	}

	text := filepath.Join(dir, "x.png")
	os.WriteFile(text, []byte("not an image"), 0o644)
	_, err = Load(context.Background(), http.DefaultClient, text, 1<<20)
	wantCode(t, err, serrors.CodeAvatarInvalid)

	_, err = Load(context.Background(), http.DefaultClient, filepath.Join(dir, "missing.png"), 1<<20)
	wantCode(t, err, serrors.CodeAvatarUnavailable)

	_, err = Load(context.Background(), http.DefaultClient, ok, 10)
	wantCode(t, err, serrors.CodeAvatarInvalid)

	_, err = Load(context.Background(), http.DefaultClient, dir, 1<<20)
	wantCode(t, err, serrors.CodeAvatarUnavailable)
}

func TestLoad_RejectsHugeDimensions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "big.png")
	os.WriteFile(path, pngBytes(t, MaxDimension+1, 1), 0o644)
	_, err := Load(context.Background(), http.DefaultClient, path, 1<<30)
	wantCode(t, err, serrors.CodeAvatarInvalid)
}

func TestLoad_URL(t *testing.T) {
	img := pngBytes(t, 3, 3)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok.png":
			w.Write(img)
		case "/slow.png":
			time.Sleep(200 * time.Millisecond)
			w.Write(img)
		case "/big.png":
			w.Write(bytes.Repeat([]byte{0}, 2048)) // no Content-Length check: chunked body
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	if _, err := Load(context.Background(), srv.Client(), srv.URL+"/ok.png", 1<<20); err != nil {
		t.Fatal(err)
	}

	_, err := Load(context.Background(), srv.Client(), srv.URL+"/missing.png", 1<<20)
	wantCode(t, err, serrors.CodeAvatarUnavailable)

	_, err = Load(context.Background(), srv.Client(), srv.URL+"/big.png", 1024)
	wantCode(t, err, serrors.CodeAvatarInvalid)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err = Load(ctx, srv.Client(), srv.URL+"/slow.png", 1<<20)
	wantCode(t, err, serrors.CodeProcessTimeout)
}
