package avatar

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestCheck(t *testing.T) {
	var hits atomic.Int32
	mux := http.NewServeMux()
	img := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Write([]byte{0x89})
	}
	mux.HandleFunc("/ok.png", img)
	mux.HandleFunc("/gone.png", func(w http.ResponseWriter, _ *http.Request) { http.NotFound(w, nil) })
	mux.HandleFunc("/broken.png", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) })
	mux.HandleFunc("/page.png", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<html>"))
	})
	mux.HandleFunc("/slow.png", func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(2 * time.Second):
		case <-r.Context().Done():
		}
	})
	mux.HandleFunc("/moved.png", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/ok.png", http.StatusFound) })
	mux.HandleFunc("/nohead.png", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if r.Header.Get("Range") != "bytes=0-0" {
			t.Errorf("fallback GET without a one-byte range")
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.WriteHeader(http.StatusPartialContent)
		w.Write([]byte{0xff})
	})
	mux.HandleFunc("/large/default.jpg", func(w http.ResponseWriter, _ *http.Request) { hits.Add(1); img(w, nil) })
	srv := httptest.NewServer(mux)
	defer srv.Close()

	local := filepath.Join(t.TempDir(), "card.png")
	os.WriteFile(local, []byte{0x89}, 0o644)
	cases := map[string]string{
		srv.URL + "/ok.png":            CheckOK,
		srv.URL + "/gone.png":          CheckHTTPError,
		srv.URL + "/broken.png":        CheckHTTPError,
		srv.URL + "/page.png":          CheckNotImage,
		srv.URL + "/slow.png":          CheckTimeout,
		srv.URL + "/moved.png":         CheckOK,
		srv.URL + "/nohead.png":        CheckOK,
		srv.URL + "/large/default.jpg": CheckPlaceholder,
		"http://127.0.0.1:1/x.png":     CheckNetwork,
		local:                          CheckOK,
		local + ".missing":             CheckMissingFile,
	}
	for src, want := range cases {
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		got, detail := Check(ctx, http.DefaultClient, src)
		cancel()
		if got != want {
			t.Errorf("%s: %s (%s), want %s", src, got, detail, want)
		}
	}
	if hits.Load() != 0 {
		t.Error("a placeholder was requested; it is known from its name")
	}
}
