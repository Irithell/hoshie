// Package store opens the hoshie SQLite database. Databases from earlier versions are upgraded once with
// [Store.Migrate].
package store

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	serrors "github.com/Irithell/hoshie/internal/errors"
	_ "modernc.org/sqlite" // register the pure-Go driver
)

// SchemaVersion is the schema this build reads and writes. Older databases (user_version 0 or 1) are refused
// until [Store.Migrate] upgrades them.
const SchemaVersion = 2

//go:embed schema.sql
var schemaSQL string

// Store is an open database. It uses a single connection: SQLite serialises
// writers anyway, and one connection keeps transactions simple and race free.
type Store struct {
	db      *sql.DB
	path    string
	version int // schema version found on open
}

// Options controls how [Open] treats a missing file.
type Options struct {
	// Create makes a new database with the schema when path does not exist.
	Create bool
	// Migrate opens a database of an older schema so that [Store.Migrate] can upgrade it; nothing else may use it.
	Migrate bool
}

// Open opens path and checks that its schema is one this build can use.
func Open(ctx context.Context, path string, opts Options) (*Store, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, serrors.Wrap(serrors.CodeStoreIO, "invalid database path", err)
	}
	if _, err := os.Stat(abs); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, serrors.Wrap(serrors.CodeStoreIO, "cannot access database", err)
		}
		if !opts.Create {
			return nil, serrors.New(serrors.CodeStoreIO, "database not found: "+abs)
		}
	}

	dsn := fileURI(filepath.ToSlash(abs)) +
		"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, serrors.Wrap(serrors.CodeStoreIO, "cannot open database", err)
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db, path: abs}
	if err := s.prepare(ctx, opts); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// fileURI turns an absolute slash path into a SQLite file URI. A Windows path (C:/db) needs a leading slash
// (file:///C:/db): without it SQLite reads the drive as a URI authority and refuses the path.
func fileURI(p string) string {
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
}

// Close releases the database.
func (s *Store) Close() error { return s.db.Close() }

// Path returns the absolute path of the database file.
func (s *Store) Path() string { return s.path }

// DB exposes the connection to the engine packages.
func (s *Store) DB() *sql.DB { return s.db }

func (s *Store) prepare(ctx context.Context, opts Options) error {
	var version int
	if err := s.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return serrors.Wrap(serrors.CodeStoreIO, "cannot read database", err)
	}
	var tables int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type = 'table'").Scan(&tables); err != nil {
		return serrors.Wrap(serrors.CodeStoreIO, "cannot read database", err)
	}

	s.version = version
	switch {
	case version > SchemaVersion:
		return serrors.New(serrors.CodeStoreIncompatible, fmt.Sprintf("database schema version %d is newer than this build supports (%d); update hoshie", version, SchemaVersion))
	case tables == 0:
		s.version = SchemaVersion
		return s.create(ctx)
	case version < SchemaVersion && opts.Migrate:
		return nil
	case version < SchemaVersion:
		return serrors.New(serrors.CodeStoreIncompatible, fmt.Sprintf("database schema version %d is from an earlier version; upgrade it with: hoshie db migrate --db %s", version, s.path))
	}
	return s.checkColumns(ctx)
}

func (s *Store) create(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return serrors.Wrap(serrors.CodeStoreIO, "cannot create database", err)
	}
	defer tx.Rollback()
	for _, stmt := range splitStatements(schemaSQL) {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return serrors.Wrap(serrors.CodeStoreIO, "cannot create database schema", err)
		}
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", SchemaVersion)); err != nil {
		return serrors.Wrap(serrors.CodeStoreIO, "cannot create database schema", err)
	}
	if err := tx.Commit(); err != nil {
		return serrors.Wrap(serrors.CodeStoreIO, "cannot create database schema", err)
	}
	return nil
}

// splitStatements splits schema.sql on the semicolons that end its statements,
// dropping comment lines. The schema has no semicolons inside statements.
func splitStatements(script string) []string {
	var lines []string
	for _, l := range strings.Split(script, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(l), "--") {
			lines = append(lines, l)
		}
	}
	var out []string
	for _, stmt := range strings.Split(strings.Join(lines, "\n"), ";") {
		if stmt = strings.TrimSpace(stmt); stmt != "" {
			out = append(out, stmt)
		}
	}
	return out
}

// requiredColumns are the columns the engines read and write. A database
// missing any of them was not created by hoshie and is refused.
var requiredColumns = map[string][]string{
	"User":           {"id", "globalName", "createdAt"},
	"Group":          {"id", "name", "rollsLimit", "rollResetTimer", "dailyTimer", "claimTimer", "snipeTimer", "gamemode", "limroulWaifu", "limroulHusbando", "limroulBoth", "createdAt"},
	"Member":         {"id", "userId", "groupId", "lumas", "lumaScraps", "towerFloors", "badgeBronze", "badgeSilver", "badgeGold", "badgeSapphire", "badgeRuby", "badgeEmerald", "rollsAvailable", "nextRollReset", "nextClaimReset", "nextDailyReset"},
	"Character":      {"id", "nameFull", "nameNative", "gender", "favourites", "botLikes", "rarity", "imageLarge", "mainMedia", "createdAt", "updatedAt"},
	"Harem":          {"id", "memberId", "characterId", "customImage", "alias", "note", "isFavorite", "keys", "claimedAt"},
	"HaremBackup":    {"id", "memberId", "groupId", "characterId", "customImage", "alias", "keys", "deletedAt", "reason"},
	"Wishlist":       {"id", "memberId", "characterId", "isFirstWish", "createdAt"},
	"Like":           {"id", "userId", "groupId", "characterId", "createdAt"},
	"ActiveDrop":     {"id", "groupId", "userId", "characterId", "createdAt", "expiresAt"},
	"LumaDrop":       {"id", "groupId", "characterId", "lumaValue", "expiresAt"},
	"DisabledSeries": {"id", "groupId", "series", "createdAt"},
	"AntiDisabled":   {"id", "groupId", "series", "createdAt"},
}

func (s *Store) checkColumns(ctx context.Context) error {
	for table, cols := range requiredColumns {
		rows, err := s.db.QueryContext(ctx, `SELECT name FROM pragma_table_info(?)`, table)
		if err != nil {
			return serrors.Wrap(serrors.CodeStoreIO, "cannot read database schema", err)
		}
		have := map[string]bool{}
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				rows.Close()
				return serrors.Wrap(serrors.CodeStoreIO, "cannot read database schema", err)
			}
			have[name] = true
		}
		rows.Close()
		if len(have) == 0 {
			return serrors.New(serrors.CodeStoreIncompatible, fmt.Sprintf("table %s is missing; not a hoshie database", table))
		}
		for _, c := range cols {
			if !have[c] {
				return serrors.New(serrors.CodeStoreIncompatible, fmt.Sprintf("column %s.%s is missing; not a hoshie database", table, c))
			}
		}
	}
	return nil
}

// Backup writes a consistent copy of the database to dst with VACUUM INTO.
// dst must not exist.
func (s *Store) Backup(ctx context.Context, dst string) error {
	abs, err := filepath.Abs(dst)
	if err != nil {
		return serrors.Wrap(serrors.CodeStoreIO, "invalid backup path", err)
	}
	if _, err := os.Stat(abs); err == nil {
		return serrors.New(serrors.CodeStoreIO, "backup file already exists: "+abs)
	}
	if _, err := s.db.ExecContext(ctx, "VACUUM INTO ?", abs); err != nil {
		return serrors.Wrap(serrors.CodeStoreIO, "backup failed", err)
	}
	return nil
}
