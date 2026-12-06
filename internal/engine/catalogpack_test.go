package engine

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	serrors "github.com/Irithell/hoshie/internal/errors"
	"github.com/Irithell/hoshie/internal/store"
)

// opener hands ImportCatalog the pack from its start on every pass.
func opener(pack []byte) func() (io.ReadCloser, error) {
	return func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(pack)), nil }
}

func exportPack(t *testing.T, e *Engine, f SearchFilters) []byte {
	t.Helper()
	var buf bytes.Buffer
	if _, err := e.ExportCatalog(context.Background(), f, &buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// fullCatalog is rollEnv's catalog plus a character with every field, empty
// strings, a text timestamp (as old Prisma rows have) and a custom id.
func fullCatalog(t *testing.T) *testEnv {
	env, _ := rollEnv(t)
	env.exec(t, `INSERT INTO "Character" ("id", "nameFull", "nameFirst", "nameMiddle", "nameLast", "nameNative", "nameUserPreferred",
		"alternativeNames", "alternativeSpoiler", "description", "gender", "age", "bloodType", "siteUrl", "favourites", "botLikes",
		"rarity", "imageLarge", "imageMedium", "dobDay", "dobMonth", "dobYear", "mainMedia", "allMedia", "createdAt", "updatedAt")
		VALUES (4, 'Naruto Uzumaki', 'Naruto', '', 'Uzumaki', 'うずまきナルト', 'Naruto', '["Nine-Tails"]', NULL, 'Ninja "quoted"
multi-line', 'Male', '17', 'B', 'https://anilist.co/character/17', 20000, 7, 'Legendary', 'https://x/l.png', 'https://x/m.png',
		10, 10, NULL, 'Naruto', '["Naruto","Boruto"]', '2026-05-26T01:08:43.903+00:00', 1779000000000),
		(1000000, 'Custom', NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, NULL, 0, 3, 'Rare', NULL, NULL, NULL, NULL, NULL,
		NULL, NULL, 0, 0)`)
	return env
}

func newDB(t *testing.T) (*store.Store, *Engine) {
	t.Helper()
	s, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "new.db"), store.Options{Create: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s, New(s, WithClock(func() time.Time { return t0 }))
}

func TestCatalogPack_RoundTrip(t *testing.T) {
	env := fullCatalog(t)
	pack := exportPack(t, env.e, SearchFilters{})
	if lines := strings.Count(string(pack), "\n"); lines != 1+5+1 {
		t.Fatalf("%d lines, want manifest + 5 characters + end", lines)
	}
	s, e := newDB(t)
	res, err := e.ImportCatalog(context.Background(), s, opener(pack), ImportOptions{})
	if err != nil || res.Added != 5 || res.Updated != 0 || res.Manifest.Format != PackFormat {
		t.Fatalf("%+v %v", res, err)
	}
	if again := exportPack(t, e, SearchFilters{}); !bytes.Equal(again, pack) {
		t.Fatalf("export → import → export changed the pack:\n%s\n---\n%s", pack, again)
	}
	var likes int
	s.DB().QueryRow(`SELECT sum("botLikes") FROM "Character"`).Scan(&likes)
	if likes != 0 {
		t.Fatal("botLikes travelled with the pack")
	}

	// importing the same pack again changes nothing
	res, _ = e.ImportCatalog(context.Background(), s, opener(pack), ImportOptions{})
	if res.Unchanged != 5 || res.Added+res.Updated != 0 {
		t.Fatalf("second import: %+v", res)
	}
}

func TestCatalogPack_FilterUpdateConflictAndBackup(t *testing.T) {
	env := fullCatalog(t)
	waifus := exportPack(t, env.e, SearchFilters{Gender: "Female"})
	// 2 waifus, and the manifest records the filter
	if n := strings.Count(string(waifus), `"gender":"Female"`); n != 3 || strings.Count(string(waifus), "\n") != 4 {
		t.Fatalf("waifu pack:\n%s", waifus)
	}
	_, err := env.e.ExportCatalog(context.Background(), SearchFilters{Unowned: true}, &bytes.Buffer{})
	wantCode(t, err, serrors.CodeInvalidInput)

	// the target has old data for Asuka, a like on her, its own custom 1000000 and nothing else
	s, e := newDB(t)
	s.DB().Exec(`INSERT INTO "Character" ("id", "nameFull", "gender", "favourites", "botLikes", "rarity", "updatedAt") VALUES
		(1, 'Asuka (old)', 'Female', 1, 9, 'Common', 0), (1000000, 'Someone else', NULL, 0, 0, 'Rare', 0), (42, 'Only here', NULL, 0, 0, 'Rare', 0)`)
	full := exportPack(t, env.e, SearchFilters{})
	ctx := context.Background()

	dry, err := e.ImportCatalog(ctx, s, opener(full), ImportOptions{DryRun: true, Backup: filepath.Join(t.TempDir(), "unused.db")})
	if err != nil || dry.Added != 3 || dry.Updated != 1 || len(dry.Conflicts) != 1 || dry.Backup != "" {
		t.Fatalf("dry run: %+v %v", dry, err)
	}
	var n int
	s.DB().QueryRow(`SELECT count(*) FROM "Character"`).Scan(&n)
	if n != 3 {
		t.Fatal("dry run wrote")
	}

	backup := filepath.Join(t.TempDir(), "before.db")
	res, err := e.ImportCatalog(ctx, s, opener(full), ImportOptions{Backup: backup})
	if err != nil || res.Added != 3 || res.Updated != 1 || len(res.Conflicts) != 1 || res.Conflicts[0] != 1000000 || res.Backup != backup {
		t.Fatalf("%+v %v", res, err)
	}
	var name, rarity string
	var likes, updated int64
	s.DB().QueryRow(`SELECT "nameFull", "rarity", "botLikes", "updatedAt" FROM "Character" WHERE "id" = 1`).Scan(&name, &rarity, &likes, &updated)
	if name != "Asuka" || rarity != "Mythic" || likes != 9 || updated != t0.UnixMilli() {
		t.Fatalf("updated Asuka: %s %s likes=%d updatedAt=%d", name, rarity, likes, updated)
	}
	s.DB().QueryRow(`SELECT "nameFull" FROM "Character" WHERE "id" = 1000000`).Scan(&name)
	if name != "Someone else" {
		t.Fatal("a conflicting custom character was overwritten")
	}
	s.DB().QueryRow(`SELECT count(*) FROM "Character" WHERE "id" = 42`).Scan(&n)
	if n != 1 {
		t.Fatal("import deleted a character the pack does not have")
	}
	b, err := store.Open(ctx, backup, store.Options{})
	if err != nil {
		t.Fatal("no backup:", err)
	}
	b.DB().QueryRow(`SELECT count(*) FROM "Character"`).Scan(&n)
	b.Close()
	if n != 3 {
		t.Fatalf("backup has %d characters, want the 3 from before", n)
	}
}

func TestCatalogPack_RefusesBrokenPacks(t *testing.T) {
	env := fullCatalog(t)
	pack := string(exportPack(t, env.e, SearchFilters{}))
	lines := strings.SplitAfter(pack, "\n")
	cases := map[string]string{
		"empty":       "",
		"not a pack":  `{"hello":1}` + "\n",
		"version":     strings.Replace(pack, `"version":1`, `"version":9`, 1),
		"truncated":   strings.Join(lines[:4], ""),
		"edited":      strings.Replace(pack, "Asuka", "Asuko", 1),
		"extra field": strings.Replace(pack, `"name_full":"Rei"`, `"name_full":"Rei","power":9000`, 1),
		"bad rarity":  strings.Replace(pack, `"rarity":"Epic"`, `"rarity":"epic"`, 1),
		"after end":   pack + `{"id":99}` + "\n",
	}
	for name, p := range cases {
		s, e := newDB(t)
		_, err := e.ImportCatalog(context.Background(), s, opener([]byte(p)), ImportOptions{})
		if serrors.ExtractCode(err) != serrors.CodeInvalidInput {
			t.Errorf("%s: %v, want ERR_INVALID_INPUT", name, err)
			continue
		}
		var n int
		s.DB().QueryRow(`SELECT count(*) FROM "Character"`).Scan(&n)
		if n != 0 {
			t.Errorf("%s: %d characters written from a refused pack", name, n)
		}
	}
}

// TestCatalog_ReloadsAfterAnotherConnectionImports: a long-lived engine (the
// worker) sees characters another process imported, without restarting.
func TestCatalog_ReloadsAfterAnotherConnectionImports(t *testing.T) {
	env, _ := rollEnv(t)
	ctx := context.Background()
	cat, err := env.e.catalog(ctx)
	if err != nil || cat.Size(PoolMixed) != 3 {
		t.Fatalf("%v %v", cat, err)
	}
	if again, _ := env.e.catalog(ctx); again != cat {
		t.Fatal("reloaded with nothing changed")
	}

	// a write that is not to the catalog must not reload it
	other, err := store.Open(ctx, env.path, store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	other.DB().Exec(`INSERT INTO "User" ("id", "createdAt") VALUES ('x', 0)`)
	if again, _ := env.e.catalog(ctx); again != cat {
		t.Fatal("reloaded after a write outside the catalog")
	}

	src := fullCatalog(t)
	if _, err := New(other).ImportCatalog(ctx, other, opener(exportPack(t, src.e, SearchFilters{})), ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if c, _ := env.e.catalog(ctx); c.Size(PoolMixed) == 5 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	c, _ := env.e.catalog(ctx)
	t.Fatalf("pool has %d characters after another connection imported 2 more, want 5", c.Size(PoolMixed))
}

// TestCatalogPack_Batches: a pack broken anywhere writes nothing (it is checked
// first), and the import commits importBatch characters at a time, so a pack
// that changes between the check and the apply (or an import cut short) leaves
// whole batches that a second run completes.
func TestCatalogPack_Batches(t *testing.T) {
	src, srcEngine := newDB(t)
	const n = 4500
	tx, _ := src.DB().Begin()
	for i := 1; i <= n; i++ {
		tx.Exec(`INSERT INTO "Character" ("id", "nameFull", "rarity", "favourites", "updatedAt") VALUES (?, ?, 'Common', ?, 0)`, i, fmt.Sprint("C", i), i)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	pack := exportPack(t, srcEngine, SearchFilters{})
	broken := []byte(strings.Replace(string(pack), `"name_full":"C3000"`, `"name_full":"C3000","x":1`, 1))
	ctx := context.Background()
	count := func(s *store.Store) (k int) {
		s.DB().QueryRow(`SELECT count(*) FROM "Character"`).Scan(&k)
		return k
	}

	s, e := newDB(t)
	if _, err := e.ImportCatalog(ctx, s, opener(broken), ImportOptions{}); serrors.ExtractCode(err) != serrors.CodeInvalidInput || count(s) != 0 {
		t.Fatalf("broken at line 3000: %v, %d written", err, count(s))
	}

	calls := 0
	changing := func() (io.ReadCloser, error) { // valid when checked, broken when applied
		calls++
		if calls == 1 {
			return opener(pack)()
		}
		return opener(broken)()
	}
	if _, err := e.ImportCatalog(ctx, s, changing, ImportOptions{}); err == nil || count(s) != importBatch {
		t.Fatalf("pack changed after the check: %v, %d written, want the first batch of %d", err, count(s), importBatch)
	}
	res, err := e.ImportCatalog(ctx, s, opener(pack), ImportOptions{})
	if err != nil || res.Added != n-importBatch || res.Unchanged != importBatch || count(s) != n {
		t.Fatalf("second run: %+v %v, %d characters", res, err, count(s))
	}
}
