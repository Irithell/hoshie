package engine

import (
	"context"
	"database/sql"
	"errors"
	"math/rand/v2"
	"sync"
	"time"

	serrors "github.com/Irithell/hoshie/internal/errors"
	"github.com/Irithell/hoshie/internal/store"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// Engine runs the game operations against one database.
type Engine struct {
	db  *sql.DB
	now func() time.Time
	// rng is not safe for concurrent use; it is only used inside e.tx, and the
	// store's single connection serialises transactions within the process.
	rng Rand

	catMu     sync.Mutex
	cat       *Catalog // loaded on the first roll
	catSeen   int64    // PRAGMA data_version when the catalog was last checked
	catPrint  [2]int64 // catalog fingerprint (count, latest updatedAt) of the loaded pools
	reloading bool
	catGen    int // bumped by invalidateCatalog; a reload started before it is discarded
}

// catalog returns the draw pools, loading them on first use. When another
// connection changed the catalog (a catalog import by another process), it
// reloads them in the background; rolls keep the current pools until then.
func (e *Engine) catalog(ctx context.Context) (*Catalog, error) {
	e.catMu.Lock()
	defer e.catMu.Unlock()
	if e.cat == nil {
		seen, print, err := e.catalogState(ctx, true)
		if err != nil {
			return nil, err
		}
		cat, err := LoadCatalog(ctx, e.db)
		if err != nil {
			return nil, err
		}
		e.cat, e.catSeen, e.catPrint = cat, seen, print
		return cat, nil
	}
	if !e.reloading {
		if seen, _, err := e.catalogState(ctx, false); err == nil && seen != e.catSeen {
			e.catSeen = seen
			if _, print, err := e.catalogState(ctx, true); err == nil && print != e.catPrint {
				e.reloading = true
				go e.reload(print, e.catGen)
			}
		}
	}
	return e.cat, nil
}

// catalogState reads PRAGMA data_version (it changes when another connection
// commits) and, with withPrint, the catalog fingerprint: how many characters and
// the latest updatedAt, whatever encoding it is stored in.
func (e *Engine) catalogState(ctx context.Context, withPrint bool) (seen int64, print [2]int64, err error) {
	if err = e.db.QueryRowContext(ctx, `PRAGMA data_version`).Scan(&seen); err != nil || !withPrint {
		return seen, print, err
	}
	var latest sql.NullInt64
	err = e.db.QueryRowContext(ctx, `SELECT count(*), max(CASE typeof("updatedAt") WHEN 'integer' THEN "updatedAt"
		ELSE CAST(strftime('%s', "updatedAt") AS INTEGER) * 1000 END) FROM "Character"`).Scan(&print[0], &latest)
	print[1] = latest.Int64
	return seen, print, err
}

func (e *Engine) reload(print [2]int64, gen int) {
	cat, err := LoadCatalog(context.Background(), e.db)
	e.catMu.Lock()
	defer e.catMu.Unlock()
	e.reloading = false
	if err == nil && gen == e.catGen {
		e.cat, e.catPrint = cat, print
	}
}

// invalidateCatalog makes the next roll reload the pools (after adding characters).
func (e *Engine) invalidateCatalog() {
	e.catMu.Lock()
	e.cat = nil
	e.catGen++
	e.catMu.Unlock()
}

// Option customises an [Engine]; tests use it to fix the clock and the dice.
type Option func(*Engine)

// WithClock replaces time.Now.
func WithClock(now func() time.Time) Option { return func(e *Engine) { e.now = now } }

// WithRand replaces the random source.
func WithRand(r Rand) Option { return func(e *Engine) { e.rng = r } }

// New returns an engine over s.
func New(s *store.Store, opts ...Option) *Engine {
	e := &Engine{db: s.DB(), now: time.Now, rng: rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64()))}
	for _, o := range opts {
		o(e)
	}
	return e
}

// Defaults of a group nobody configured yet: the Prisma column defaults.
var defaultGroup = store.Group{
	RollsLimit:     10,
	RollResetTimer: 60,
	DailyTimer:     20,
	ClaimTimer:     180,
	SnipeTimer:     8,
	Gamemode:       1,
}

// tx runs fn in an immediate transaction: the write lock is taken at BEGIN, so a
// read-then-write inside fn cannot interleave with another writer, in this
// process or another one.
func (e *Engine) tx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := e.db.BeginTx(ctx, nil)
	if err != nil {
		return storeErr("cannot start a transaction", err)
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return storeErr("cannot commit", err)
	}
	return nil
}

// storeErr maps a database error to ERR_STORE_LOCKED when another writer kept the
// database busy past the timeout, and to ERR_STORE_IO otherwise.
func storeErr(msg string, err error) error {
	var se *sqlite.Error
	if errors.As(err, &se) && (se.Code()&0xff == sqlite3.SQLITE_BUSY || se.Code()&0xff == sqlite3.SQLITE_LOCKED) {
		return serrors.Wrap(serrors.CodeStoreLocked, "database is busy", err)
	}
	var app *serrors.AppError
	if errors.As(err, &app) {
		return err
	}
	return serrors.Wrap(serrors.CodeStoreIO, msg, err)
}

type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// readGroup returns the group, or the defaults for a group that does not exist (R2, R4).
func readGroup(ctx context.Context, q querier, groupID string) (store.Group, bool, error) {
	g, err := store.ScanGroup(q.QueryRowContext(ctx, `SELECT `+store.GroupColumns+` FROM "Group" WHERE "id" = ?`, groupID))
	if errors.Is(err, sql.ErrNoRows) {
		g = defaultGroup
		g.ID = groupID
		return g, false, nil
	}
	if err != nil {
		return g, false, storeErr("cannot read group", err)
	}
	return g, true, nil
}

// readMember returns the member, or what a new member of the group would look
// like, without writing anything (R2, R3).
func readMember(ctx context.Context, q querier, userID, groupID string, now time.Time) (store.Member, bool, error) {
	m, err := store.ScanMember(q.QueryRowContext(ctx, `SELECT `+store.MemberColumns+` FROM "Member" WHERE "userId" = ? AND "groupId" = ?`, userID, groupID))
	if errors.Is(err, sql.ErrNoRows) {
		g, _, err := readGroup(ctx, q, groupID)
		if err != nil {
			return m, false, err
		}
		t := store.At(now)
		return store.Member{UserID: userID, GroupID: groupID, RollsAvailable: g.RollsLimit,
			NextRollReset: t, NextClaimReset: t, NextDailyReset: t}, false, nil
	}
	if err != nil {
		return m, false, storeErr("cannot read member", err)
	}
	return m, true, nil
}

// ensureGroup creates the group with the defaults when missing (R4).
func ensureGroup(ctx context.Context, tx *sql.Tx, groupID string, now time.Time) (store.Group, error) {
	_, err := tx.ExecContext(ctx, `INSERT INTO "Group" ("id", "createdAt") VALUES (?, ?) ON CONFLICT ("id") DO NOTHING`, groupID, store.At(now))
	if err != nil {
		return store.Group{}, storeErr("cannot create group", err)
	}
	g, _, err := readGroup(ctx, tx, groupID)
	return g, err
}

// ensureMember creates the user, the group and the member that are missing, in
// the caller's transaction (R1). A new member starts with the group's roll limit
// and every timer already available.
func ensureMember(ctx context.Context, tx *sql.Tx, userID, groupID string, now time.Time) (store.Member, store.Group, error) {
	g, err := ensureGroup(ctx, tx, groupID, now)
	if err != nil {
		return store.Member{}, g, err
	}
	t := store.At(now)
	if _, err := tx.ExecContext(ctx, `INSERT INTO "User" ("id", "createdAt") VALUES (?, ?) ON CONFLICT ("id") DO NOTHING`, userID, t); err != nil {
		return store.Member{}, g, storeErr("cannot create user", err)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO "Member" ("id", "userId", "groupId", "rollsAvailable", "nextRollReset", "nextClaimReset", "nextDailyReset")
		VALUES (?, ?, ?, ?, ?, ?, ?) ON CONFLICT ("userId", "groupId") DO NOTHING`,
		store.NewID(), userID, groupID, g.RollsLimit, t, t, t)
	if err != nil {
		return store.Member{}, g, storeErr("cannot create member", err)
	}
	m, _, err := readMember(ctx, tx, userID, groupID, now)
	return m, g, err
}

// maxRolls is the roll limit of a member: the group limit plus one per two tower floors.
func maxRolls(g store.Group, m store.Member) int64 {
	return g.RollsLimit + m.TowerFloors/2
}

// requireIDs rejects empty identifiers before they reach the database.
func requireIDs(ids ...string) error {
	for _, id := range ids {
		if id == "" {
			return serrors.New(serrors.CodeInvalidInput, "user_id and group_id are required")
		}
	}
	return nil
}
