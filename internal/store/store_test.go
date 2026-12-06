package store

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	serrors "github.com/Irithell/hoshie/internal/errors"
)

func wantCode(t *testing.T, err error, code serrors.Code) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected %s, got nil", code)
	}
	if got := serrors.ExtractCode(err); got != code {
		t.Fatalf("expected %s, got %s (%v)", code, got, err)
	}
}

func schemaObjects(t *testing.T, db *sql.DB) []string {
	t.Helper()
	rows, err := db.Query(`SELECT sql FROM sqlite_master WHERE sql IS NOT NULL AND name <> 'sqlite_sequence'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		rows.Scan(&s)
		out = append(out, strings.TrimSpace(s))
	}
	sort.Strings(out)
	return out
}

// dbWith creates a database from a schema script and sets its user_version, without going through Open.
func dbWith(t *testing.T, schema string, version int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "waifu.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, stmt := range append(splitStatements(schema), fmt.Sprintf("PRAGMA user_version = %d", version)) {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

// currentDB is a database of this build's schema.
func currentDB(t *testing.T) string { return dbWith(t, schemaSQL, SchemaVersion) }

// legacyDB is a database of an earlier version: schema 1 with user_version 0.
func legacyDB(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("testdata/schema-v1.sql")
	if err != nil {
		t.Fatal(err)
	}
	return dbWith(t, string(b), 0)
}

func TestOpen_CreatesSchema(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "new.db"), Options{Create: true})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	want := splitStatements(schemaSQL)
	sort.Strings(want)
	if got := schemaObjects(t, s.DB()); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("schema differs from schema.sql:\n%s", strings.Join(got, "\n"))
	}
	if len(want) != 22 {
		t.Fatalf("schema.sql has %d statements, want 12 tables + 10 indexes", len(want))
	}
	var version int
	s.DB().QueryRow("PRAGMA user_version").Scan(&version)
	if version != SchemaVersion {
		t.Fatalf("user_version = %d, want %d", version, SchemaVersion)
	}
	counts, err := s.Check(ctx)
	if err != nil || len(counts) != 12 {
		t.Fatalf("Check = %v, %v", counts, err)
	}
}

func TestOpen_OldDatabaseIsRefusedUntouched(t *testing.T) {
	path := legacyDB(t)
	_, err := Open(context.Background(), path, Options{})
	wantCode(t, err, serrors.CodeStoreIncompatible)
	if !strings.Contains(err.Error(), "hoshie db migrate") {
		t.Fatalf("error does not say how to migrate: %v", err)
	}
	raw, _ := sql.Open("sqlite", "file:"+path)
	defer raw.Close()
	var version int
	raw.QueryRow("PRAGMA user_version").Scan(&version)
	if version != 0 {
		t.Fatalf("opening an old database changed user_version to %d", version)
	}
}

func TestOpen_ReadsTheThreeDateEncodings(t *testing.T) {
	ctx := context.Background()
	path := currentDB(t)
	raw, _ := sql.Open("sqlite", "file:"+path)
	raw.Exec(`INSERT INTO "Group" ("id") VALUES ('g1')`)
	raw.Exec(`INSERT INTO "User" ("id", "createdAt") VALUES ('u1', 1778621332734)`)
	raw.Exec(`INSERT INTO "Member" ("id", "userId", "groupId", "nextRollReset", "nextClaimReset")
		VALUES ('m1', 'u1', 'g1', '2026-05-26T01:08:43.903+00:00', 1778621332734)`)
	raw.Close()

	s, err := Open(ctx, path, Options{})
	if err != nil {
		t.Fatal(err)
	}
	var version int
	s.DB().QueryRow("PRAGMA user_version").Scan(&version)
	if version != SchemaVersion {
		t.Fatalf("user_version = %d", version)
	}
	counts, err := s.Check(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if counts["Member"] != 1 || counts["User"] != 1 || counts["Group"] != 1 {
		t.Fatalf("counts = %v", counts)
	}

	m, err := ScanMember(s.DB().QueryRow(`SELECT ` + MemberColumns + ` FROM "Member"`))
	if err != nil {
		t.Fatal(err)
	}
	if m.NextRollReset.Millis() != 1779757723903 || m.NextClaimReset.Millis() != 1778621332734 {
		t.Fatalf("dates read as %d and %d", m.NextRollReset.Millis(), m.NextClaimReset.Millis())
	}
	// the CURRENT_TIMESTAMP default is the third encoding
	if m.NextDailyReset.IsZero() || time.Since(m.NextDailyReset.Time) > time.Hour {
		t.Fatalf("CURRENT_TIMESTAMP default read as %v", m.NextDailyReset)
	}
	s.Close()
}

func TestOpen_Errors(t *testing.T) {
	ctx := context.Background()

	_, err := Open(ctx, filepath.Join(t.TempDir(), "missing.db"), Options{})
	wantCode(t, err, serrors.CodeStoreIO)

	_, err = Open(ctx, dbWith(t, schemaSQL, SchemaVersion+1), Options{})
	wantCode(t, err, serrors.CodeStoreIncompatible)

	foreign := filepath.Join(t.TempDir(), "other.db")
	raw, _ := sql.Open("sqlite", "file:"+foreign)
	raw.Exec("CREATE TABLE notes (id INTEGER)")
	raw.Close()
	_, err = Open(ctx, foreign, Options{})
	wantCode(t, err, serrors.CodeStoreIncompatible)

	partial := currentDB(t)
	raw, _ = sql.Open("sqlite", "file:"+partial)
	raw.Exec(`ALTER TABLE "Member" DROP COLUMN "badgeEmerald"`)
	raw.Close()
	_, err = Open(ctx, partial, Options{})
	wantCode(t, err, serrors.CodeStoreIncompatible)
}

func TestTime_ScanAndValue(t *testing.T) {
	want := int64(1779757723903)
	cases := []any{
		want,
		float64(want),
		time.UnixMilli(want),
		"2026-05-26T01:08:43.903+00:00",
		[]byte("2026-05-26T01:08:43.903Z"),
		"2026-05-26 01:08:43.903",
		"1779757723903",
	}
	for _, src := range cases {
		var tm Time
		if err := tm.Scan(src); err != nil {
			t.Fatalf("Scan(%T %v): %v", src, src, err)
		}
		if tm.Millis() != want {
			t.Errorf("Scan(%T %v) = %d, want %d", src, src, tm.Millis(), want)
		}
	}
	var tm Time
	if err := tm.Scan("2026-05-26 01:08:43"); err != nil || tm.Millis() != 1779757723000 {
		t.Errorf("CURRENT_TIMESTAMP text: %d, %v", tm.Millis(), err)
	}
	for _, bad := range []any{"yesterday", nil, true} {
		if err := tm.Scan(bad); err == nil {
			t.Errorf("Scan(%v) accepted an invalid value", bad)
		}
	}
	v, _ := FromMillis(want).Value()
	if v != want {
		t.Errorf("Value() = %v, want epoch milliseconds", v)
	}
}

func TestBackup(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(ctx, filepath.Join(dir, "a.db"), Options{Create: true})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.DB().Exec(`INSERT INTO "Group" ("id") VALUES ('g1')`)

	dst := filepath.Join(dir, "backup.db")
	if err := s.Backup(ctx, dst); err != nil {
		t.Fatal(err)
	}
	b, err := Open(ctx, dst, Options{})
	if err != nil {
		t.Fatal(err)
	}
	counts, _ := b.Check(ctx)
	b.Close()
	if counts["Group"] != 1 {
		t.Fatalf("backup counts = %v", counts)
	}
	wantCode(t, s.Backup(ctx, dst), serrors.CodeStoreIO)
}

func TestNewID(t *testing.T) {
	re := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	seen := map[string]bool{}
	for range 1000 {
		id := NewID()
		if !re.MatchString(id) || seen[id] {
			t.Fatalf("bad or repeated id %q", id)
		}
		seen[id] = true
	}
}

func TestFileURI(t *testing.T) {
	for in, want := range map[string]string{
		"/home/u/waifu.db":    "file:///home/u/waifu.db",
		"/tmp/a b#1.db":       "file:///tmp/a%20b%231.db",
		"C:/Users/u/waifu.db": "file:///C:/Users/u/waifu.db",
		"Z:/tmp/dir/t.db":     "file:///Z:/tmp/dir/t.db",
	} {
		if got := fileURI(in); got != want {
			t.Errorf("fileURI(%q) = %q, want %q", in, got, want)
		}
	}
}
