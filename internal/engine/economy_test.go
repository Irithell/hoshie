package engine

import (
	"context"
	"database/sql"
	"encoding/json"
	"math/rand/v2"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	serrors "github.com/Irithell/hoshie/internal/errors"
	"github.com/Irithell/hoshie/internal/store"
)

var t0 = time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)

type testEnv struct {
	e     *Engine
	s     *store.Store
	clock *time.Time
	path  string
}

func newEnv(t *testing.T) *testEnv {
	t.Helper()
	path := filepath.Join(t.TempDir(), "game.db")
	s, err := store.Open(context.Background(), path, store.Options{Create: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	clock := t0
	e := New(s, WithClock(func() time.Time { return clock }), WithRand(rand.New(rand.NewPCG(3, 5))))
	return &testEnv{e: e, s: s, clock: &clock, path: path}
}

func (env *testEnv) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := env.s.DB().Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

func (env *testEnv) count(t *testing.T, table string) int {
	t.Helper()
	var n int
	env.s.DB().QueryRow(`SELECT count(*) FROM "` + table + `"`).Scan(&n)
	return n
}

func (env *testEnv) member(t *testing.T, user, group string) store.Member {
	t.Helper()
	m, err := store.ScanMember(env.s.DB().QueryRow(`SELECT `+store.MemberColumns+` FROM "Member" WHERE "userId" = ? AND "groupId" = ?`, user, group))
	if err != nil {
		t.Fatalf("member %s/%s: %v", user, group, err)
	}
	return m
}

// setMember creates a member through Daily's R1 path, then overwrites columns.
func (env *testEnv) setMember(t *testing.T, user, group, set string, args ...any) {
	t.Helper()
	ctx := context.Background()
	if err := env.e.tx(ctx, func(tx *sql.Tx) error { _, _, err := ensureMember(ctx, tx, user, group, *env.clock); return err }); err != nil {
		t.Fatal(err)
	}
	env.exec(t, `UPDATE "Member" SET `+set+` WHERE "userId" = ? AND "groupId" = ?`, append(args, user, group)...)
}

func wantCode(t *testing.T, err error, code serrors.Code) {
	t.Helper()
	if got := serrors.ExtractCode(err); err == nil || got != code {
		t.Fatalf("expected %s, got %v", code, err)
	}
}

func TestDaily(t *testing.T) {
	env := newEnv(t)
	ctx := context.Background()
	ug := UserGroup{UserID: "u1", GroupID: "g1"}

	res, err := env.e.Daily(ctx, ug)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != StatusSuccess || res.AmountGranted != 150 || res.ResetAt != t0.Add(20*time.Hour).UnixMilli() {
		t.Fatalf("first daily = %+v", res)
	}
	if env.count(t, "User") != 1 || env.count(t, "Group") != 1 || env.count(t, "Member") != 1 {
		t.Fatal("daily did not create user, group and member (R1)")
	}

	res, _ = env.e.Daily(ctx, ug)
	if res.Status != StatusOnCooldown || res.ResetAt != t0.Add(20*time.Hour).UnixMilli() {
		t.Fatalf("second daily = %+v", res)
	}

	env.exec(t, `UPDATE "Member" SET "towerFloors" = 4, "rollsAvailable" = 0`)
	*env.clock = t0.Add(20 * time.Hour)
	res, _ = env.e.Daily(ctx, ug)
	m := env.member(t, "u1", "g1")
	if res.AmountGranted != 250 || m.Lumas != 400 || m.RollsAvailable != 12 {
		t.Fatalf("tower daily = %+v, member lumas %d rolls %d", res, m.Lumas, m.RollsAvailable)
	}

	_, err = env.e.Daily(ctx, UserGroup{UserID: "u1"})
	wantCode(t, err, serrors.CodeInvalidInput)
}

func TestReadsForUnknownPlayersWriteNothing(t *testing.T) {
	env := newEnv(t)
	ctx := context.Background()
	ug := UserGroup{UserID: "ghost", GroupID: "nowhere"}

	timers, err := env.e.Timers(ctx, ug)
	if err != nil || timers.RollsAvailable != 10 || timers.NextDailyReset != t0.UnixMilli() {
		t.Fatalf("timers = %+v, %v", timers, err)
	}
	profile, err := env.e.Profile(ctx, ug)
	if err != nil || profile.RollsAvailable != 10 || profile.Lumas != 0 || profile.FirstMarry != nil || profile.HaremCount != 0 {
		t.Fatalf("profile = %+v, %v", profile, err)
	}
	shop, err := env.e.Shop(ctx, ug)
	if err != nil || len(shop.Items) != 8 || shop.Items[0].FinalCost != 1000 {
		t.Fatalf("shop = %+v, %v", shop, err)
	}
	forge, err := env.e.ForgeOverview(ctx, ug)
	if err != nil || forge.UserScraps != 0 || len(forge.Items) != 2 {
		t.Fatalf("forge overview = %+v, %v", forge, err)
	}
	for _, table := range []string{"User", "Group", "Member"} {
		if n := env.count(t, table); n != 0 {
			t.Fatalf("a read created %d %s rows", n, table)
		}
	}

	// a configured group's roll limit is what a new member would get
	env.exec(t, `INSERT INTO "Group" ("id", "rollsLimit", "createdAt") VALUES ('g15', 15, 0)`)
	timers, _ = env.e.Timers(ctx, UserGroup{UserID: "ghost", GroupID: "g15"})
	if timers.RollsAvailable != 15 {
		t.Fatalf("new member of a 15-roll group reports %d rolls", timers.RollsAvailable)
	}
}

func TestProfile(t *testing.T) {
	env := newEnv(t)
	ctx := context.Background()
	env.setMember(t, "u1", "g1", `"lumas" = 77, "badgeRuby" = 2`)
	env.exec(t, `INSERT INTO "Character" ("id", "nameFull", "updatedAt") VALUES (1, 'Asuka', 0), (2, 'Rei', 0)`)
	m := env.member(t, "u1", "g1")
	env.exec(t, `INSERT INTO "Harem" ("id", "memberId", "characterId", "isFavorite") VALUES ('h1', ?, 1, 0), ('h2', ?, 2, 1)`, m.ID, m.ID)

	p, err := env.e.Profile(ctx, UserGroup{UserID: "u1", GroupID: "g1"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Lumas != 77 || p.Badges.Ruby != 2 || p.HaremCount != 2 || p.FirstMarry == nil || p.FirstMarry.NameFull != "Rei" {
		t.Fatalf("profile = %+v", p)
	}
}

func TestPurchase(t *testing.T) {
	env := newEnv(t)
	ctx := context.Background()
	buy := func(user, typ string) PurchaseResult {
		t.Helper()
		r, err := env.e.Purchase(ctx, PurchaseInput{UserGroup{user, "g1"}, typ})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	if r := buy("ghost", "bronze"); r.Status != StatusInsufficientFunds {
		t.Fatalf("unknown player bought: %+v", r)
	}
	if env.count(t, "Member") != 0 {
		t.Fatal("a failed purchase created a member")
	}

	env.setMember(t, "u1", "g1", `"lumas" = 1000`)
	r := buy("u1", "bronze")
	if r.Status != StatusSuccess || *r.NewBalance != 0 || *r.NewLevel != 1 {
		t.Fatalf("bronze 1 = %+v", r)
	}
	// a zero balance must still be reported
	b, _ := json.Marshal(r)
	if !strings.Contains(string(b), `"new_balance":0`) {
		t.Fatalf("zero balance missing from %s", b)
	}
	if r := buy("u1", "bronze"); r.Status != StatusInsufficientFunds {
		t.Fatalf("bronze 2 with 0 lumas = %+v", r)
	}

	env.setMember(t, "u2", "g1", `"lumas" = 100000, "badgeSilver" = 4`)
	if r := buy("u2", "silver"); r.Status != StatusMaxLevel {
		t.Fatalf("silver above max = %+v", r)
	}
	if r := buy("u2", "tower"); *r.NewBalance != 95000 || *r.NewLevel != 1 {
		t.Fatalf("tower 1 = %+v", r)
	}
	if r := buy("u2", "tower"); *r.NewBalance != 89000 || *r.NewLevel != 2 {
		t.Fatalf("tower 2 costs 6000: %+v", r)
	}

	// ruby at level 4 gives 25% off badges (not the tower)
	env.setMember(t, "u3", "g1", `"lumas" = 10000, "badgeRuby" = 4, "badgeGold" = 1`)
	if r := buy("u3", "gold"); *r.NewBalance != 5500 {
		t.Fatalf("gold 2 with ruby discount should cost 4500: %+v", r)
	}

	env.setMember(t, "u4", "g1", `"lumas" = 1000`)
	r = buy("u4", "loot")
	m := env.member(t, "u4", "g1")
	if r.Status != StatusSuccess || *r.ScrapsEarned < 1 || *r.ScrapsEarned > 10 || m.LumaScraps != *r.ScrapsEarned || m.Lumas != 0 {
		t.Fatalf("loot = %+v, member scraps %d", r, m.LumaScraps)
	}

	_, err := env.e.Purchase(ctx, PurchaseInput{UserGroup{"u1", "g1"}, "diamond"})
	wantCode(t, err, serrors.CodeInvalidInput)
}

func TestForge(t *testing.T) {
	env := newEnv(t)
	ctx := context.Background()
	forge := func(user, typ string) ForgeResult {
		t.Helper()
		r, err := env.e.Forge(ctx, ForgeInput{UserGroup{user, "g1"}, typ})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := forge("ghost", "lumas"); r.Status != StatusInsufficientScraps {
		t.Fatalf("unknown player forged: %+v", r)
	}
	env.setMember(t, "u1", "g1", `"lumaScraps" = 16`)
	if r := forge("u1", "tower"); r.Status != StatusSuccess || *r.ScrapsRemaining != 1 || *r.NewTowerLevel != 1 || r.LumasEarned != nil {
		t.Fatalf("forge tower = %+v", r)
	}
	if r := forge("u1", "lumas"); *r.LumasEarned != 100 || *r.ScrapsRemaining != 0 {
		t.Fatalf("forge lumas = %+v", r)
	}
	if r := forge("u1", "lumas"); r.Status != StatusInsufficientScraps {
		t.Fatalf("forge with 0 scraps = %+v", r)
	}
	m := env.member(t, "u1", "g1")
	if m.TowerFloors != 1 || m.Lumas != 100 || m.LumaScraps != 0 {
		t.Fatalf("member after forging: %+v", m)
	}
	_, err := env.e.Forge(ctx, ForgeInput{UserGroup{"u1", "g1"}, "gem"})
	wantCode(t, err, serrors.CodeInvalidInput)
}

func TestGiveLumas(t *testing.T) {
	env := newEnv(t)
	ctx := context.Background()
	give := func(from, to string, amount int64) (StatusResult, error) {
		return env.e.GiveLumas(ctx, GiveLumasInput{GroupID: "g1", SenderID: from, ReceiverID: to, Amount: amount})
	}
	for _, bad := range []struct {
		from, to string
		amount   int64
	}{{"a", "b", 0}, {"a", "b", -5}, {"a", "a", 10}, {"", "b", 1}} {
		_, err := give(bad.from, bad.to, bad.amount)
		wantCode(t, err, serrors.CodeInvalidInput)
	}
	if r, _ := give("ghost", "b", 1); r.Status != StatusInsufficientFunds {
		t.Fatalf("unknown sender gave: %+v", r)
	}

	env.setMember(t, "a", "g1", `"lumas" = 50`)
	if r, _ := give("a", "b", 51); r.Status != StatusInsufficientFunds {
		t.Fatalf("overdraft: %+v", r)
	}
	if r, _ := give("a", "b", 50); r.Status != StatusSuccess {
		t.Fatalf("give 50: %+v", r)
	}
	if a, b := env.member(t, "a", "g1"), env.member(t, "b", "g1"); a.Lumas != 0 || b.Lumas != 50 {
		t.Fatalf("balances a=%d b=%d", a.Lumas, b.Lumas)
	}
}

// TestConcurrency_SeparateConnections runs operations from several engines, each
// with its own connection to the same file, the way separate hoshie processes would.
func TestConcurrency_SeparateConnections(t *testing.T) {
	env := newEnv(t)
	ctx := context.Background()
	env.setMember(t, "rich", "g1", `"lumas" = 100`)

	engines := make([]*Engine, 4)
	for i := range engines {
		s, err := store.Open(ctx, env.path, store.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		engines[i] = New(s, WithClock(func() time.Time { return t0 }))
	}

	var mu sync.Mutex
	statuses := map[string]int{}
	var wg sync.WaitGroup
	for i, e := range engines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range 50 {
				r, err := e.GiveLumas(ctx, GiveLumasInput{GroupID: "g1", SenderID: "rich", ReceiverID: []string{"p1", "p2", "p3"}[(i+j)%3], Amount: 1})
				if err != nil {
					t.Error(err)
					return
				}
				d, err := e.Daily(ctx, UserGroup{UserID: "racer", GroupID: "g1"})
				if err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				statuses["give "+r.Status]++
				statuses["daily "+d.Status]++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	if statuses["give SUCCESS"] != 100 || statuses["give INSUFFICIENT_FUNDS"] != 100 {
		t.Fatalf("gift outcomes %v: want exactly 100 successes for 100 lumas", statuses)
	}
	if statuses["daily SUCCESS"] != 1 {
		t.Fatalf("daily granted %d times concurrently", statuses["daily SUCCESS"])
	}
	var total int64
	env.s.DB().QueryRow(`SELECT sum("lumas") FROM "Member" WHERE "userId" IN ('rich', 'p1', 'p2', 'p3')`).Scan(&total)
	if total != 100 || env.member(t, "rich", "g1").Lumas != 0 || env.member(t, "racer", "g1").Lumas != 150 {
		t.Fatalf("lumas not conserved: total %d", total)
	}
}
