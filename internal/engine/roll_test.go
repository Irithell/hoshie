package engine

import (
	"context"
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	"github.com/Irithell/hoshie/internal/store"
)

// scripted returns queued values, then falls back to a seeded source.
type scripted struct {
	floats []float64
	ints   []int
	rest   *rand.Rand
}

func (s *scripted) Float64() float64 {
	if len(s.floats) > 0 {
		f := s.floats[0]
		s.floats = s.floats[1:]
		return f
	}
	return s.rest.Float64()
}

func (s *scripted) IntN(n int) int {
	if len(s.ints) > 0 {
		i := s.ints[0]
		s.ints = s.ints[1:]
		return i % n
	}
	return s.rest.IntN(n)
}

// noWish makes the wishlist roll fail, so the draw decides.
const noWish = 0.99

func rollEnv(t *testing.T) (*testEnv, *scripted) {
	t.Helper()
	env := newEnv(t)
	rng := &scripted{rest: rand.New(rand.NewPCG(9, 9))}
	env.e.rng = rng
	env.exec(t, `INSERT INTO "Character" ("id", "nameFull", "nameNative", "gender", "mainMedia", "favourites", "botLikes", "rarity", "updatedAt") VALUES
		(1, 'Asuka', '惣流', 'Female', 'Evangelion', 14317, 0, 'Mythic', 0),
		(2, 'Shinji', NULL, 'Male', 'Evangelion', 900, 0, 'Rare', 0),
		(3, 'Rei', NULL, 'Female', 'Evangelion', 800, 0, 'Epic', 0)`)
	return env, rng
}

func (env *testEnv) roll(t *testing.T, user, typ string) RollResult {
	t.Helper()
	r, err := env.e.Roll(context.Background(), RollInput{UserGroup{user, "g1"}, typ})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestRoll_CreatesDropAndLumaReaction(t *testing.T) {
	env, rng := rollEnv(t)
	rng.floats = []float64{noWish, 0.5}
	rng.ints = []int{0} // first waifu by popularity: Asuka

	r := env.roll(t, "u1", "wa")
	if r.Status != StatusSuccess || r.Character == nil || r.Character.ID != 1 || r.DropID == "" || r.IsAutoKey || r.IsWished {
		t.Fatalf("roll = %+v", r)
	}
	if r.RollsLeft != 9 || r.ExpiresAt != t0.Add(5*time.Minute).UnixMilli() || r.SnipeProtectionAt != t0.Add(8*time.Second).UnixMilli() {
		t.Fatalf("roll timing = %+v", r)
	}
	// luma reaction: floor(1931 × (0.01 + 0.5² × 0.09)) = floor(1931 × 0.0325) = 62
	if r.LumaValue != 62 || r.Character.Lumas != 1931 || r.Character.NameNative != "惣流" {
		t.Fatalf("lumas value %d, character %+v", r.LumaValue, r.Character)
	}
	if env.count(t, "ActiveDrop") != 1 || env.count(t, "LumaDrop") != 1 || env.member(t, "u1", "g1").RollsAvailable != 9 {
		t.Fatal("drop, luma drop or roll count not stored")
	}
}

func TestRoll_OutOfRollsAndReset(t *testing.T) {
	env, rng := rollEnv(t)
	for range 10 {
		rng.floats = append(rng.floats, noWish, 0.1)
		if r := env.roll(t, "u1", "m"); r.Status != StatusSuccess {
			t.Fatalf("roll = %+v", r)
		}
	}
	r := env.roll(t, "u1", "m")
	if r.Status != StatusOutOfRolls || r.NextRollReset != t0.Add(time.Hour).UnixMilli() {
		t.Fatalf("11th roll = %+v", r)
	}
	// the reset refills to the group limit plus one per two tower floors
	env.exec(t, `UPDATE "Member" SET "towerFloors" = 5`)
	*env.clock = t0.Add(time.Hour)
	rng.floats = []float64{noWish, 0.1}
	if r := env.roll(t, "u1", "m"); r.Status != StatusSuccess || r.RollsLeft != 11 {
		t.Fatalf("roll after reset = %+v (want 12 - 1)", r)
	}
}

func TestRoll_AutoKeyForOwnCharacter(t *testing.T) {
	env, rng := rollEnv(t)
	env.setMember(t, "u1", "g1", `"lumas" = 0`)
	m := env.member(t, "u1", "g1")
	env.exec(t, `INSERT INTO "Harem" ("id", "memberId", "characterId", "keys") VALUES ('h1', ?, 1, 1)`, m.ID)

	want := []struct{ keys, reward int64 }{
		{2, 0},        // under 3 keys: no lumas
		{3, 2220 / 2}, // Lumas(…, 3) = 2220, half
		{4, 2220 / 2},
		{5, 2220 / 2},
		{6, 2510}, // from 6 keys: the full value
	}
	var total int64
	for _, w := range want {
		rng.floats = []float64{noWish}
		rng.ints = []int{0}
		r := env.roll(t, "u1", "wa")
		if !r.IsAutoKey || r.DropID != "" || r.CurrentKeys != w.keys || r.LumasReward != w.reward {
			t.Fatalf("auto key %d = %+v, want reward %d", w.keys, r, w.reward)
		}
		total += w.reward
	}
	if env.count(t, "ActiveDrop") != 0 || env.member(t, "u1", "g1").Lumas != total {
		t.Fatal("auto key created a drop or paid the wrong amount")
	}
}

func TestRoll_WishlistAndEmptyPool(t *testing.T) {
	env, rng := rollEnv(t)
	env.setMember(t, "u2", "g1", `"badgeSilver" = 0`)
	m := env.member(t, "u2", "g1")
	env.exec(t, `INSERT INTO "Wishlist" ("id", "memberId", "characterId") VALUES ('w1', ?, 2)`, m.ID)

	// 0.029 < 3%: the wishlist roll succeeds even on a waifu roll
	rng.floats = []float64{0.029, 0.5}
	r := env.roll(t, "u1", "wa")
	if !r.IsWished || r.Character.ID != 2 {
		t.Fatalf("wishlist roll = %+v", r)
	}
	// 0.031 misses with no silver badge
	rng.floats = []float64{0.031, 0.5}
	rng.ints = []int{0}
	if r := env.roll(t, "u1", "wa"); r.IsWished {
		t.Fatalf("missed wishlist roll returned a wish: %+v", r)
	}

	env.exec(t, `INSERT INTO "DisabledSeries" ("id", "groupId", "series") VALUES ('d1', 'g1', 'evangelion')`)
	rng.floats = []float64{noWish}
	if r := env.roll(t, "u1", "ha"); r.Status != StatusPoolEmpty {
		t.Fatalf("roll with every series disabled = %+v", r)
	}
}

func (env *testEnv) claim(t *testing.T, user, group, drop string) ClaimResult {
	t.Helper()
	r, err := env.e.Claim(context.Background(), DropInput{UserGroup{user, group}, drop})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestClaim(t *testing.T) {
	env, rng := rollEnv(t)
	rng.floats = []float64{noWish, 0.5}
	rng.ints = []int{0}
	drop := env.roll(t, "roller", "wa").DropID

	// another player waits for the snipe protection
	*env.clock = t0.Add(3 * time.Second)
	if r := env.claim(t, "sniper", "g1", drop); r.Status != StatusSnipeProtected || r.TimeRemainingMs != 5000 {
		t.Fatalf("early snipe = %+v", r)
	}
	// D7: the same drop from another group does not exist there
	*env.clock = t0.Add(9 * time.Second)
	if r := env.claim(t, "sniper", "other", drop); r.Status != StatusExpiredOrClaimed {
		t.Fatalf("claim from another group = %+v", r)
	}
	if env.count(t, "Harem") != 0 {
		t.Fatal("cross-group claim married the character")
	}
	r := env.claim(t, "sniper", "g1", drop)
	if r.Status != StatusSuccess || r.CharacterID != 1 {
		t.Fatalf("snipe after protection = %+v", r)
	}
	sniper := env.member(t, "sniper", "g1")
	if sniper.NextClaimReset.Millis() != env.clock.Add(180*time.Minute).UnixMilli() {
		t.Fatalf("claim cooldown ends at %v", sniper.NextClaimReset)
	}
	if r := env.claim(t, "roller", "g1", drop); r.Status != StatusExpiredOrClaimed {
		t.Fatalf("claiming a claimed drop = %+v", r)
	}

	// cooldown, then the character is already owned in the group
	rng.floats = []float64{noWish, 0.5}
	rng.ints = []int{1} // Rei
	drop2 := env.roll(t, "sniper", "wa").DropID
	if r := env.claim(t, "sniper", "g1", drop2); r.Status != StatusOnCooldown {
		t.Fatalf("claim during cooldown = %+v", r)
	}
	rng.floats = []float64{noWish, 0.5}
	rng.ints = []int{0} // Asuka again, owned by sniper
	drop3 := env.roll(t, "roller", "wa").DropID
	if r := env.claim(t, "roller", "g1", drop3); r.Status != StatusAlreadyOwnedInGroup {
		t.Fatalf("claim of an owned character = %+v", r)
	}

	// emerald 3 cuts the 180-minute timer by 30%: floor(180 × 0.7) is 125, not 126, in
	// float64 (180 × 0.7 = 125.99999999999999), in Go and in the original JavaScript alike
	env.setMember(t, "green", "g1", `"badgeEmerald" = 3`)
	*env.clock = t0.Add(2 * time.Minute) // drop2 (rolled at 9 s) lives until 5 min 9 s
	if r := env.claim(t, "green", "g1", drop2); r.Status != StatusSuccess {
		t.Fatalf("emerald claim = %+v", r)
	}
	if got := env.member(t, "green", "g1").NextClaimReset.Millis(); got != env.clock.Add(125*time.Minute).UnixMilli() {
		t.Fatalf("emerald cooldown ends at %d", got)
	}

	// drops expire after 5 minutes
	*env.clock = t0.Add(2 * time.Hour)
	if r := env.claim(t, "roller", "g1", drop3); r.Status != StatusExpiredOrClaimed {
		t.Fatalf("claim of an expired drop = %+v", r)
	}
}

func TestLumaReactAndExpiry(t *testing.T) {
	env, rng := rollEnv(t)
	rng.floats = []float64{noWish, 0.5}
	rng.ints = []int{0}
	drop := env.roll(t, "roller", "wa").DropID
	ctx := context.Background()

	if r, _ := env.e.LumaReact(ctx, DropInput{UserGroup{"other", "g2"}, drop}); r.Status != StatusExpiredOrClaimed {
		t.Fatalf("lumas from another group = %+v", r)
	}
	r, err := env.e.LumaReact(ctx, DropInput{UserGroup{"fast", "g1"}, drop})
	if err != nil || r.Status != StatusSuccess || r.AmountGranted != 62 || env.member(t, "fast", "g1").Lumas != 62 {
		t.Fatalf("lumas react = %+v, %v", r, err)
	}
	if r, _ := env.e.LumaReact(ctx, DropInput{UserGroup{"slow", "g1"}, drop}); r.Status != StatusExpiredOrClaimed {
		t.Fatalf("second lumas react = %+v", r)
	}

	// expiry with the three timestamp encodings found in Prisma databases
	env.exec(t, `INSERT INTO "ActiveDrop" ("id", "groupId", "userId", "characterId", "createdAt", "expiresAt") VALUES
		('old-text', 'g1', 'roller', 1, 0, '2026-12-04T11:00:00.000+00:00'),
		('old-sql', 'g1', 'roller', 1, 0, '2026-12-04 11:30:00'),
		('old-int', 'g1', 'roller', 1, 0, ?),
		('live', 'g1', 'roller', 1, 0, ?)`, t0.Add(-time.Minute).UnixMilli(), t0.Add(time.Hour).UnixMilli())
	res, err := env.e.ExpireDrops(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// the roll's drop is still live at t0; the three old ones are not
	if res.DropsExpired != 3 || env.count(t, "ActiveDrop") != 2 {
		t.Fatalf("expire = %+v, %d drops left", res, env.count(t, "ActiveDrop"))
	}
	if r, _ := env.e.ExpireDrop(ctx, "live"); r.Status != StatusSuccess {
		t.Fatalf("expire one = %+v", r)
	}
	if r, _ := env.e.ExpireDrop(ctx, "live"); r.Status != StatusNotFound {
		t.Fatalf("expire one twice = %+v", r)
	}
}

// TestClaim_ConcurrentClaimsOfOneDrop races claims from separate connections.
func TestClaim_ConcurrentClaimsOfOneDrop(t *testing.T) {
	env, rng := rollEnv(t)
	rng.floats = []float64{noWish, 0.5}
	rng.ints = []int{0}
	drop := env.roll(t, "roller", "wa").DropID
	ctx := context.Background()

	var mu sync.Mutex
	statuses := map[string]int{}
	var wg sync.WaitGroup
	for i := range 8 {
		s, err := store.Open(ctx, env.path, store.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		e := New(s, WithClock(func() time.Time { return t0.Add(time.Minute) }))
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := e.Claim(ctx, DropInput{UserGroup{[]string{"a", "b", "c", "d", "e", "f", "g", "h"}[i], "g1"}, drop})
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			statuses[r.Status]++
			mu.Unlock()
		}()
	}
	wg.Wait()
	if statuses[StatusSuccess] != 1 || statuses[StatusExpiredOrClaimed] != 7 || env.count(t, "Harem") != 1 {
		t.Fatalf("concurrent claims: %v, %d harem rows", statuses, env.count(t, "Harem"))
	}
}
