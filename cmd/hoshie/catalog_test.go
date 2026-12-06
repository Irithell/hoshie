package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Irithell/hoshie/internal/engine"
	serrors "github.com/Irithell/hoshie/internal/errors"
)

func TestCatalog_ExportInitImport(t *testing.T) {
	env := newExecEnv(t)
	for _, c := range []string{
		`{"name_full":"Asuka","gender":"Female","main_media":"Evangelion","rarity":"Mythic"}`,
		`{"name_full":"Shinji","gender":"Male","main_media":"Evangelion","rarity":"Rare"}`,
		`{"name_full":"Rei","gender":"Female","main_media":"Evangelion","rarity":"Epic"}`,
	} {
		env.status("add_custom_character", c, "SUCCESS")
	}
	dir := t.TempDir()
	pack := filepath.Join(dir, "waifus.pack")
	var out bytes.Buffer
	if err := runCatalog(&env.cfg, []string{"export", "--gender", "Female", "--out", pack}, nil, &out); err != nil {
		t.Fatal(err)
	}
	data := decode(t, &out).Data.(map[string]any)
	if data["characters"] != float64(2) || data["bytes"].(float64) <= 0 {
		t.Fatalf("export: %v", data)
	}
	f, _ := os.Open(pack)
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal("pack is not gzip:", err)
	}
	plain, _ := io.ReadAll(gz)
	f.Close()

	// a friend's bot: a new database with only the waifus
	friend := env.cfg
	friend.DBPath = filepath.Join(dir, "friend.db")
	out.Reset()
	if err := runDB(&friend, []string{"init", "--catalog", pack}, nil, &out); err != nil {
		t.Fatal(err)
	}
	if c := decode(t, &out).Data.(map[string]any)["catalog"].(map[string]any); c["added"] != float64(2) {
		t.Fatalf("init --catalog: %v", c)
	}
	out.Reset()
	cfg := friend
	if err := runExec(&cfg, []string{"roll", "--params", "-"}, strings.NewReader(`{"user_id":"u","group_id":"g","type":"ha"}`), &out); err != nil {
		t.Fatal(err)
	}
	if st := decode(t, &out).Data.(map[string]any)["status"]; st != "POOL_EMPTY" {
		t.Fatalf("husbando roll on a waifu-only database: %v", st)
	}

	// importing the plain JSON Lines (not gzipped) from stdin into the source: nothing changes
	out.Reset()
	if err := runCatalog(&env.cfg, []string{"import", "--dry-run", "-"}, bytes.NewReader(plain), &out); err != nil {
		t.Fatal(err)
	}
	if d := decode(t, &out).Data.(map[string]any); d["unchanged"] != float64(2) || d["dry_run"] != true {
		t.Fatalf("dry run: %v", d)
	}
	out.Reset()
	if err := runCatalog(&env.cfg, []string{"import", pack}, nil, &out); err != nil {
		t.Fatal(err)
	}
	backup := decode(t, &out).Data.(map[string]any)["backup"].(string)
	if _, err := os.Stat(backup); err != nil || !strings.HasPrefix(backup, env.path+".before-import-") {
		t.Fatalf("backup %q: %v", backup, err)
	}

	broken := filepath.Join(dir, "broken.pack")
	os.WriteFile(broken, plain[:len(plain)/2], 0o644)
	wantCode(t, runCatalog(&env.cfg, []string{"import", "--no-backup", broken}, nil, &out), serrors.CodeInvalidInput)
	bad := env.cfg
	bad.DBPath = filepath.Join(dir, "bad.db")
	wantCode(t, runDB(&bad, []string{"init", "--catalog", broken}, nil, &out), serrors.CodeInvalidInput)
	if _, err := os.Stat(bad.DBPath); err == nil {
		t.Fatal("init --catalog left a database behind after a broken pack")
	}
	wantCode(t, runCatalog(&env.cfg, []string{"export"}, nil, &out), serrors.CodeInvalidRequest)
	wantCode(t, runCatalog(&env.cfg, []string{"export", "--filters", `{"unowned":true}`, "--out", filepath.Join(dir, "x.pack")}, nil, &out), serrors.CodeInvalidInput)
	if _, err := os.Stat(filepath.Join(dir, "x.pack")); err == nil {
		t.Fatal("a failed export left a pack behind")
	}
	wantCode(t, runCatalog(&env.cfg, []string{"nope"}, nil, &out), serrors.CodeInvalidRequest)
}

func TestCatalog_TemplateAndAdd(t *testing.T) {
	env := newExecEnv(t)
	var out bytes.Buffer
	if err := runCatalog(&env.cfg, []string{"template"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	tpl := decode(t, &out).Data.(map[string]any)
	example, _ := json.Marshal(tpl["example"])
	if fields := tpl["fields"].([]any); len(fields) != len(engine.Contract) {
		t.Fatalf("%d fields", len(fields))
	}
	file := filepath.Join(t.TempDir(), "asuka.json")
	os.WriteFile(file, example, 0o644)
	out.Reset()
	if err := runCatalog(&env.cfg, []string{"add", "--params", file}, nil, &out); err != nil {
		t.Fatal("the template's example is refused:", err)
	}
	if r := decode(t, &out); len(r.Data.(map[string]any)["characters"].([]any)) != 1 || len(r.Warnings) != 0 {
		t.Fatalf("add: %+v", r)
	}

	out.Reset()
	list := `[{"name_full":"Asuka Langley Souryuu","main_media":"Shin Seiki Evangelion","rarity":"Mythic"},{"name_full":"Mari","rarity":"Epic"}]`
	if err := runCatalog(&env.cfg, []string{"add", "--params", "-"}, strings.NewReader(list), &out); err != nil {
		t.Fatal(err)
	}
	if r := decode(t, &out); len(r.Warnings) != 1 || r.Warnings[0].Code != WarnPossibleDuplicate {
		t.Fatalf("duplicate warning: %+v", r.Warnings)
	}
	bad := `[{"name_full":"Ok","rarity":"Rare"},{"name_full":"Bad","rarity":"Rare","dob_month":13}]`
	err := runCatalog(&env.cfg, []string{"add", "--params", "-"}, strings.NewReader(bad), &out)
	wantCode(t, err, serrors.CodeInvalidInput)
	if !strings.Contains(err.Error(), "character 1") || !strings.Contains(err.Error(), "dob_month") {
		t.Fatalf("error does not point at the field: %v", err)
	}
	wantCode(t, runCatalog(&env.cfg, []string{"add", "--params", "-"}, strings.NewReader(`{"name_full":"X","rarity":"Rare","power":1}`), &out), serrors.CodeInvalidRequest)
	wantCode(t, runCatalog(&env.cfg, []string{"add"}, nil, &out), serrors.CodeInvalidRequest)
}

// TestCatalog_CheckImagesConcurrency: the check never has more requests in
// flight than --concurrency, and reports what is broken.
func TestCatalog_CheckImagesConcurrency(t *testing.T) {
	env := newExecEnv(t)
	var inFlight, peak atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := inFlight.Add(1)
		defer inFlight.Add(-1)
		for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
		}
		time.Sleep(40 * time.Millisecond)
		if strings.HasSuffix(r.URL.Path, "bad.png") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/png")
	}))
	defer srv.Close()
	var list []string
	for i := range 12 {
		name := "ok"
		if i%4 == 0 {
			name = "bad"
		}
		list = append(list, fmt.Sprintf(`{"name_full":"C%d","rarity":"Common","image_large":"%s/%d-%s.png"}`, i, srv.URL, i, name))
	}
	var out bytes.Buffer
	if err := runCatalog(&env.cfg, []string{"add", "--params", "-"}, strings.NewReader("["+strings.Join(list, ",")+"]"), &out); err != nil {
		t.Fatal(err)
	}
	report := filepath.Join(t.TempDir(), "broken.jsonl")
	out.Reset()
	if err := runCatalog(&env.cfg, []string{"check-images", "--all", "--concurrency", "3", "--out", report}, nil, &out); err != nil {
		t.Fatal(err)
	}
	d := decode(t, &out).Data.(map[string]any)
	if d["checked"] != float64(12) || len(d["broken"].([]any)) != 3 || d["counts"].(map[string]any)["http_error"] != float64(3) {
		t.Fatalf("report: %v", d)
	}
	if p := peak.Load(); p > 3 || p < 2 {
		t.Fatalf("%d requests in flight at most, want 2 to 3 with --concurrency 3", p)
	}
	if b, _ := os.ReadFile(report); strings.Count(string(b), "\n") != 3 {
		t.Fatalf("--out has %q", b)
	}
	out.Reset()
	if err := runCatalog(&env.cfg, []string{"check-images", "--sample", "5", "--concurrency", "1"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	if d := decode(t, &out).Data.(map[string]any); d["checked"] != float64(5) || d["sampled"] != true {
		t.Fatalf("sample: %v", d)
	}
	wantCode(t, runCatalog(&env.cfg, []string{"check-images", "--concurrency", "17"}, nil, &out), serrors.CodeInvalidInput)

	out.Reset()
	if err := runCatalog(&env.cfg, []string{"stats", "--top", "3"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	if st := decode(t, &out).Data.(map[string]any)["stats"].(map[string]any); st["characters"] != float64(12) {
		t.Fatalf("stats: %v", st)
	}
}
