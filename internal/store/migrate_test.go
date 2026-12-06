package store

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// fillLegacy adds a member with a balance and scraps, and one drop, to a schema 1 database.
func fillLegacy(t *testing.T, path string) {
	t.Helper()
	raw, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	for _, stmt := range []string{
		`INSERT INTO "Group" ("id") VALUES ('g1')`,
		`INSERT INTO "User" ("id", "createdAt") VALUES ('u1', 1778621332734)`,
		`INSERT INTO "Member" ("id", "userId", "groupId", "kakera", "kakeraScraps", "nextRollReset") VALUES ('m1', 'u1', 'g1', 500, 3, '2026-05-26T01:08:43.903+00:00')`,
		`INSERT INTO "Character" ("id", "nameFull", "favourites", "botLikes", "rarity", "createdAt", "updatedAt") VALUES (7, 'Rem', 1, 0, 'Rare', 1, 1)`,
		`INSERT INTO "KakeraDrop" ("id", "groupId", "characterId", "kakeraValue", "expiresAt") VALUES ('d1', 'g1', 7, 120, 1778621332734)`,
	} {
		if _, err := raw.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
}

func TestMigrate_LegacyDatabase(t *testing.T) {
	ctx := context.Background()
	path := legacyDB(t)
	fillLegacy(t, path)
	backup := filepath.Join(t.TempDir(), "before.db")

	s, err := Open(ctx, path, Options{Migrate: true})
	if err != nil {
		t.Fatal(err)
	}
	from, err := s.Migrate(ctx, backup)
	if err != nil || from != 0 {
		t.Fatalf("Migrate = %d, %v", from, err)
	}

	// The migrated schema is exactly the schema a new database gets.
	want := splitStatements(schemaSQL)
	sort.Strings(want)
	if got := schemaObjects(t, s.DB()); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("migrated schema differs from schema.sql:\n%s", strings.Join(got, "\n"))
	}
	m, err := ScanMember(s.DB().QueryRow(`SELECT ` + MemberColumns + ` FROM "Member"`))
	if err != nil || m.Lumas != 500 || m.LumaScraps != 3 || m.NextRollReset.Millis() != 1779757723903 {
		t.Fatalf("member after migration: %+v, %v", m, err)
	}
	var value int
	if err := s.DB().QueryRow(`SELECT "lumaValue" FROM "LumaDrop" WHERE "id" = 'd1'`).Scan(&value); err != nil || value != 120 {
		t.Fatalf("drop after migration: %d, %v", value, err)
	}
	s.Close()

	// The backup is the database as it was.
	old, _ := sql.Open("sqlite", "file:"+backup)
	defer old.Close()
	var oldValue int
	if err := old.QueryRow(`SELECT "kakeraValue" FROM "KakeraDrop"`).Scan(&oldValue); err != nil || oldValue != 120 {
		t.Fatalf("backup: %d, %v", oldValue, err)
	}

	// Now it opens normally, and migrating again does nothing.
	s, err = Open(ctx, path, Options{})
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, _ = Open(ctx, path, Options{Migrate: true})
	defer s.Close()
	again := filepath.Join(t.TempDir(), "again.db")
	if from, err := s.Migrate(ctx, again); err != nil || from != SchemaVersion {
		t.Fatalf("second Migrate = %d, %v", from, err)
	}
	if _, err := os.Stat(again); err == nil {
		t.Fatal("a current database was backed up again")
	}
}

func TestMigrate_FailureChangesNothing(t *testing.T) {
	ctx := context.Background()
	path := legacyDB(t)
	fillLegacy(t, path)
	raw, _ := sql.Open("sqlite", "file:"+path)
	raw.Exec(`DROP TABLE "KakeraDrop"`) // the migration fails half way
	raw.Close()

	s, err := Open(ctx, path, Options{Migrate: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Migrate(ctx, filepath.Join(t.TempDir(), "b.db")); err == nil {
		t.Fatal("expected the migration to fail")
	}
	var version, lumas int
	s.DB().QueryRow("PRAGMA user_version").Scan(&version)
	err = s.DB().QueryRow(`SELECT "kakera" FROM "Member"`).Scan(&lumas)
	s.Close()
	if version != 0 || err != nil || lumas != 500 {
		t.Fatalf("after a failed migration: user_version %d, old column %d (%v)", version, lumas, err)
	}
}

func TestMigrate_BackupMustNotExist(t *testing.T) {
	ctx := context.Background()
	path := legacyDB(t)
	backup := filepath.Join(t.TempDir(), "taken.db")
	os.WriteFile(backup, []byte("x"), 0o644)
	s, _ := Open(ctx, path, Options{Migrate: true})
	defer s.Close()
	if _, err := s.Migrate(ctx, backup); err == nil {
		t.Fatal("migrated over an existing backup file")
	}
	var version int
	s.DB().QueryRow("PRAGMA user_version").Scan(&version)
	if version != 0 {
		t.Fatal("migrated without a backup")
	}
}
