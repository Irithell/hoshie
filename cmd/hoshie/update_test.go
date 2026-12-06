package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	serrors "github.com/Irithell/hoshie/internal/errors"
)

// release serves files by name and records which ones were downloaded.
type release struct {
	mu    sync.Mutex
	files map[string][]byte
	sums  map[string]string // overrides checksums.sha256 entries; "" drops the entry
	got   []string
}

func newRelease(files map[string]string) *release {
	r := &release{files: map[string][]byte{}, sums: map[string]string{}}
	for k, v := range files {
		r.files[k] = []byte(v)
	}
	return r
}

func (r *release) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	name := strings.TrimPrefix(req.URL.Path, "/")
	r.mu.Lock()
	r.got = append(r.got, name)
	r.mu.Unlock()
	if name == "checksums.sha256" {
		for k, v := range r.files {
			sum := sha256Hex(v)
			if s, ok := r.sums[k]; ok {
				sum = s
			}
			if sum != "" {
				fmt.Fprintf(w, "%s  %s\n", sum, k)
			}
		}
		return
	}
	b, ok := r.files[name]
	if !ok {
		http.NotFound(w, req)
		return
	}
	_, _ = w.Write(b)
}

// install writes an executable and a pack with the given contents into a temp dir; "" skips the pack.
func install(t *testing.T, exeName, exe, pak string) (dir, exePath string) {
	t.Helper()
	dir = t.TempDir()
	exePath = filepath.Join(dir, exeName)
	if err := os.WriteFile(exePath, []byte(exe), 0o755); err != nil {
		t.Fatal(err)
	}
	if pak != "" {
		if err := os.WriteFile(filepath.Join(dir, fontPakName), []byte(pak), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir, exePath
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func leftovers(t *testing.T, dir string) []string {
	t.Helper()
	m, _ := filepath.Glob(filepath.Join(dir, ".hoshie-update-*"))
	return m
}

func runUpdateTest(t *testing.T, rel *release, exe, goos string, check bool) (map[string]any, error) {
	t.Helper()
	srv := httptest.NewServer(rel)
	t.Cleanup(srv.Close)
	return update(context.Background(), srv.Client(), srv.URL, exe, goos, "amd64", check)
}

func TestUpdateReplacesBinaryAndPack(t *testing.T) {
	rel := newRelease(map[string]string{"hoshie-linux-amd64": "new-bin", fontPakName: "new-pak", "hoshie-linux-arm64": "other"})
	dir, exe := install(t, "hoshie", "old-bin", "old-pak")
	data, err := runUpdateTest(t, rel, exe, "linux", false)
	if err != nil {
		t.Fatal(err)
	}
	if read(t, exe) != "new-bin" || read(t, filepath.Join(dir, fontPakName)) != "new-pak" {
		t.Fatal("files not replaced")
	}
	if fi, _ := os.Stat(exe); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o755 {
		t.Fatalf("binary mode %v", fi.Mode())
	}
	if got := fmt.Sprint(data["updated"]); got != "[hoshie-linux-amd64 hoshie-fonts.pak]" {
		t.Fatalf("updated = %s", got)
	}
	if l := leftovers(t, dir); len(l) > 0 {
		t.Fatalf("temporary files left: %v", l)
	}
}

func TestUpdateUpToDateDownloadsOnlyChecksums(t *testing.T) {
	rel := newRelease(map[string]string{"hoshie-linux-amd64": "bin", fontPakName: "pak"})
	_, exe := install(t, "hoshie", "bin", "pak")
	data, err := runUpdateTest(t, rel, exe, "linux", false)
	if err != nil {
		t.Fatal(err)
	}
	if data["up_to_date"] != true || data["updated"] != nil {
		t.Fatalf("data = %v", data)
	}
	if fmt.Sprint(rel.got) != "[checksums.sha256]" {
		t.Fatalf("downloaded %v", rel.got)
	}
}

func TestUpdateOnlyThePackOrMissingPack(t *testing.T) {
	rel := newRelease(map[string]string{"hoshie-linux-amd64": "bin", fontPakName: "pak"})
	dir, exe := install(t, "hoshie", "bin", "")
	data, err := runUpdateTest(t, rel, exe, "linux", false)
	if err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(dir, fontPakName)) != "pak" || fmt.Sprint(data["updated"]) != "[hoshie-fonts.pak]" {
		t.Fatalf("data = %v", data)
	}
	for _, g := range rel.got {
		if g == "hoshie-linux-amd64" {
			t.Fatal("binary downloaded although it was current")
		}
	}
}

func TestUpdateCheckChangesNothing(t *testing.T) {
	rel := newRelease(map[string]string{"hoshie-linux-amd64": "new-bin", fontPakName: "pak"})
	dir, exe := install(t, "hoshie", "old-bin", "pak")
	data, err := runUpdateTest(t, rel, exe, "linux", true)
	if err != nil {
		t.Fatal(err)
	}
	if data["up_to_date"] != false || fmt.Sprint(data["stale"]) != "[hoshie-linux-amd64]" {
		t.Fatalf("data = %v", data)
	}
	if read(t, exe) != "old-bin" || len(leftovers(t, dir)) > 0 {
		t.Fatal("--check changed files")
	}
}

func TestUpdateFailuresKeepInstalledFiles(t *testing.T) {
	cases := map[string]func(r *release){
		"checksum mismatch": func(r *release) {
			r.files[fontPakName] = []byte("tampered")
			r.sums[fontPakName] = sha256Hex([]byte("new-pak"))
		},
		"pack not downloadable": func(r *release) { delete(r.files, fontPakName); r.sums[fontPakName] = sha256Hex([]byte("new-pak")) },
		"no checksum entry":     func(r *release) { r.sums["hoshie-linux-amd64"] = "" },
	}
	for name, breakIt := range cases {
		t.Run(name, func(t *testing.T) {
			rel := newRelease(map[string]string{"hoshie-linux-amd64": "new-bin", fontPakName: "new-pak"})
			breakIt(rel)
			dir, exe := install(t, "hoshie", "old-bin", "old-pak")
			_, err := runUpdateTest(t, rel, exe, "linux", false)
			if serrors.ExtractCode(err) != serrors.CodeUpdateFailed {
				t.Fatalf("err = %v", err)
			}
			if read(t, exe) != "old-bin" || read(t, filepath.Join(dir, fontPakName)) != "old-pak" {
				t.Fatal("installed files changed after a failed update")
			}
			if l := leftovers(t, dir); len(l) > 0 {
				t.Fatalf("temporary files left: %v", l)
			}
		})
	}
}

func TestUpdateWindowsMovesRunningExeAside(t *testing.T) {
	rel := newRelease(map[string]string{"hoshie-windows-amd64.exe": "new-bin", fontPakName: "pak"})
	dir, exe := install(t, "hoshie.exe", "old-bin", "pak")
	if err := os.WriteFile(exe+".old", []byte("older"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := runUpdateTest(t, rel, exe, "windows", false); err != nil {
		t.Fatal(err)
	}
	if read(t, exe) != "new-bin" || read(t, exe+".old") != "old-bin" {
		t.Fatalf("exe=%q old=%q", read(t, exe), read(t, exe+".old"))
	}
	_ = dir
}

func TestParseChecksums(t *testing.T) {
	h := strings.Repeat("a", 64)
	m := parseChecksums([]byte(h + "  hoshie-linux-amd64\n" + strings.ToUpper(h) + " *hoshie-fonts.pak\nbad line\n"))
	if m["hoshie-linux-amd64"] != h || m[fontPakName] != h || len(m) != 2 {
		t.Fatalf("%v", m)
	}
}
