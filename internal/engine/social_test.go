package engine

import (
	"context"
	"fmt"
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	serrors "github.com/Irithell/hoshie/internal/errors"
	"github.com/Irithell/hoshie/internal/store"
)

// Lumas with no keys of the characters rollEnv creates.
const (
	asukaLumas  = 1931 // Mythic, 14317 favourites
	shinjiLumas = 140  // Rare, 900
	reiLumas    = 230  // Epic, 800
)

// own puts a character in the member's harem (creating the member) and returns
// the harem entry id.
func (env *testEnv) own(t *testing.T, user, group string, characterID, keys int64, claimedAt any) string {
	t.Helper()
	env.setMember(t, user, group, `"lumas" = "lumas"`)
	id := store.NewID()
	env.exec(t, `INSERT INTO "Harem" ("id", "memberId", "characterId", "keys", "claimedAt")
		VALUES (?, (SELECT "id" FROM "Member" WHERE "userId" = ? AND "groupId" = ?), ?, ?, ?)`, id, user, group, characterID, keys, claimedAt)
	return id
}

func (env *testEnv) owner(t *testing.T, group string, characterID int64) string {
	t.Helper()
	_, owner, _, err := groupOwner(context.Background(), env.s.DB(), group, characterID)
	if err != nil {
		t.Fatal(err)
	}
	return owner
}

func ids(chars []HaremCharacter) []int64 {
	out := make([]int64, len(chars))
	for i, c := range chars {
		out[i] = c.ID
	}
	return out
}

func TestHarem(t *testing.T) {
	env, _ := rollEnv(t)
	ctx := context.Background()

	r, err := env.e.Harem(ctx, HaremInput{UserGroup: UserGroup{"nobody", "g1"}})
	if err != nil || r.Status != StatusSuccess || len(r.Characters) != 0 || r.TotalPages != 0 || r.CurrentPage != 1 {
		t.Fatalf("unknown player: %+v %v", r, err)
	}
	if env.count(t, "Member") != 0 || env.count(t, "User") != 0 {
		t.Fatal("listing the harem of an unknown player wrote rows (R2)")
	}

	// claim dates in the three stored encodings
	env.own(t, "u", "g1", 1, 0, t0.Add(-time.Hour).UnixMilli())
	env.own(t, "u", "g1", 2, 6, "2026-12-04T12:30:00.000+00:00")
	env.own(t, "u", "g1", 3, 0, "2026-12-01 08:00:00")

	r, _ = env.e.Harem(ctx, HaremInput{UserGroup: UserGroup{"u", "g1"}})
	if fmt.Sprint(ids(r.Characters)) != "[2 1 3]" {
		t.Fatalf("by date: %v, want newest first [2 1 3]", ids(r.Characters))
	}
	wantTotal := int64(asukaLumas + shinjiLumas*13/10 + reiLumas)
	if r.LumasTotal != wantTotal || r.TotalCharacters != 3 || r.TotalPages != 1 {
		t.Fatalf("totals: %+v, want lumas %d", r, wantTotal)
	}
	if r.Characters[0].LumaValue != shinjiLumas*13/10 || r.Characters[0].Lumas != shinjiLumas || r.Characters[0].Keys != 6 {
		t.Fatalf("Shinji with 6 keys: %+v", r.Characters[0])
	}

	r, _ = env.e.Harem(ctx, HaremInput{UserGroup: UserGroup{"u", "g1"}, SortBy: "lumas"})
	if fmt.Sprint(ids(r.Characters)) != "[1 3 2]" {
		t.Fatalf("by lumas: %v", ids(r.Characters))
	}
	r, _ = env.e.Harem(ctx, HaremInput{UserGroup: UserGroup{"u", "g1"}, SortBy: "keys"})
	if fmt.Sprint(ids(r.Characters)) != "[2 1 3]" {
		t.Fatalf("by keys (ties by character id): %v", ids(r.Characters))
	}
	r, _ = env.e.Harem(ctx, HaremInput{UserGroup: UserGroup{"u", "g1"}, Gender: "w", SortBy: "lumas"})
	if fmt.Sprint(ids(r.Characters)) != "[1 3]" || r.LumasTotal != asukaLumas+reiLumas {
		t.Fatalf("waifus: %v total %d", ids(r.Characters), r.LumasTotal)
	}
	r, _ = env.e.Harem(ctx, HaremInput{UserGroup: UserGroup{"u", "g1"}, Page: 2})
	if len(r.Characters) != 0 || r.TotalCharacters != 3 || r.CurrentPage != 2 {
		t.Fatalf("page past the end: %+v", r)
	}

	for _, in := range []HaremInput{{Page: -1}, {Gender: "x"}, {SortBy: "name"}} {
		in.UserGroup = UserGroup{"u", "g1"}
		_, err := env.e.Harem(ctx, in)
		wantCode(t, err, serrors.CodeInvalidInput)
	}
}

func TestHarem_Pages(t *testing.T) {
	env, _ := rollEnv(t)
	for i := int64(10); i < 30; i++ {
		env.exec(t, `INSERT INTO "Character" ("id", "nameFull", "rarity", "updatedAt") VALUES (?, ?, 'Common', 0)`, i, fmt.Sprint("C", i))
		env.own(t, "u", "g1", i, 0, t0.Add(time.Duration(i)*time.Minute).UnixMilli())
	}
	r, _ := env.e.Harem(context.Background(), HaremInput{UserGroup: UserGroup{"u", "g1"}, Page: 2})
	if r.TotalPages != 2 || r.TotalCharacters != 20 || len(r.Characters) != 5 || r.Characters[0].ID != 14 || r.LumasTotal != 200 {
		t.Fatalf("page 2: pages %d total %d len %d first %d lumas %d", r.TotalPages, r.TotalCharacters, len(r.Characters), r.Characters[0].ID, r.LumasTotal)
	}
}

func TestSetFavorite(t *testing.T) {
	env, _ := rollEnv(t)
	ctx := context.Background()
	env.exec(t, `UPDATE "Character" SET "nameFull" = 'Reimu Hakurei' WHERE "id" = 2`)
	env.own(t, "u", "g1", 2, 0, t0.UnixMilli()) // comes before Rei (id 3)
	env.own(t, "u", "g1", 3, 0, t0.UnixMilli())
	env.own(t, "u", "g1", 1, 0, t0.UnixMilli())

	favourite := func() int64 {
		var id int64
		env.s.DB().QueryRow(`SELECT "characterId" FROM "Harem" WHERE "isFavorite"`).Scan(&id)
		return id
	}
	for _, c := range []struct {
		in   SetFavoriteInput
		want int64
	}{
		{SetFavoriteInput{CharacterID: 1}, 1},
		{SetFavoriteInput{Name: "rei"}, 3},   // exact name beats the earlier "Reimu"
		{SetFavoriteInput{Name: "REIMU"}, 2}, // substring, case-insensitive
		{SetFavoriteInput{Name: "asu"}, 1},
	} {
		c.in.UserGroup = UserGroup{"u", "g1"}
		r, err := env.e.SetFavorite(ctx, c.in)
		if err != nil || r.Status != StatusSuccess || r.Character.ID != c.want {
			t.Fatalf("%+v: %+v %v", c.in, r, err)
		}
		var n int
		env.s.DB().QueryRow(`SELECT count(*) FROM "Harem" WHERE "isFavorite"`).Scan(&n)
		if n != 1 || favourite() != c.want {
			t.Fatalf("%+v: %d favourites, favourite %d", c.in, n, favourite())
		}
	}
	p, _ := env.e.Profile(ctx, UserGroup{"u", "g1"})
	if p.FirstMarry == nil || p.FirstMarry.ID != 1 {
		t.Fatalf("profile first marry: %+v", p.FirstMarry)
	}

	for _, in := range []SetFavoriteInput{{CharacterID: 4}, {Name: "shinji"}, {UserGroup: UserGroup{UserID: "nobody"}, CharacterID: 1}} {
		if in.UserID == "" {
			in.UserID = "u"
		}
		in.GroupID = "g1"
		r, err := env.e.SetFavorite(ctx, in)
		if err != nil || r.Status != StatusNotFound {
			t.Fatalf("%+v: %+v %v, want NOT_FOUND (R3)", in, r, err)
		}
	}
	if favourite() != 1 {
		t.Fatal("a NOT_FOUND changed the favourite")
	}
	_, err := env.e.SetFavorite(ctx, SetFavoriteInput{UserGroup: UserGroup{"u", "g1"}, Name: "  "})
	wantCode(t, err, serrors.CodeInvalidInput)
}

func TestCustomImageAndAlias(t *testing.T) {
	env, _ := rollEnv(t)
	ctx := context.Background()
	env.own(t, "u", "g1", 1, 0, t0.UnixMilli())

	if r, err := env.e.SetCustomImage(ctx, CustomImageInput{UserGroup{"u", "g1"}, 1, "https://example.test/a.png"}); err != nil || r.Status != StatusSuccess {
		t.Fatal(r, err)
	}
	if r, err := env.e.SetAlias(ctx, AliasInput{UserGroup{"u", "g1"}, 1, "Princess"}); err != nil || r.Status != StatusSuccess {
		t.Fatal(r, err)
	}
	h, _ := env.e.Harem(ctx, HaremInput{UserGroup: UserGroup{"u", "g1"}})
	if h.Characters[0].CustomImage != "https://example.test/a.png" || h.Characters[0].Alias != "Princess" {
		t.Fatalf("%+v", h.Characters[0])
	}
	if r, _ := env.e.SetFavorite(ctx, SetFavoriteInput{UserGroup: UserGroup{"u", "g1"}, Name: "princess"}); r.Status != StatusSuccess {
		t.Fatal("alias not matched by set_favorite")
	}

	env.e.SetAlias(ctx, AliasInput{UserGroup{"u", "g1"}, 1, ""})
	env.e.SetCustomImage(ctx, CustomImageInput{UserGroup{"u", "g1"}, 1, " "})
	var nulls int
	env.s.DB().QueryRow(`SELECT count(*) FROM "Harem" WHERE "alias" IS NULL AND "customImage" IS NULL`).Scan(&nulls)
	if nulls != 1 {
		t.Fatal("empty values did not clear alias and image")
	}

	for _, ug := range []UserGroup{{"u", "g1"}, {"nobody", "g1"}, {"u", "g2"}} {
		for _, id := range []int64{2, 1} {
			if ug.UserID == "u" && ug.GroupID == "g1" && id == 1 {
				continue
			}
			a, _ := env.e.SetAlias(ctx, AliasInput{ug, id, "x"})
			i, _ := env.e.SetCustomImage(ctx, CustomImageInput{ug, id, "x"})
			if a.Status != StatusNotFound || i.Status != StatusNotFound {
				t.Fatalf("%v character %d: %s %s, want NOT_FOUND", ug, id, a.Status, i.Status)
			}
		}
	}
	_, err := env.e.SetAlias(ctx, AliasInput{UserGroup{"u", "g1"}, 0, "x"})
	wantCode(t, err, serrors.CodeInvalidInput)
}

func TestWishlist(t *testing.T) {
	env, _ := rollEnv(t)
	ctx := context.Background()
	in := func(user string, id int64) CharacterInput { return CharacterInput{UserGroup{user, "g1"}, id} }

	if r, _ := env.e.WishlistList(ctx, UserGroup{"u", "g1"}); len(r.Characters) != 0 || r.Characters == nil {
		t.Fatalf("unknown player: %+v", r)
	}
	if r, _ := env.e.WishlistRemove(ctx, in("u", 1)); r.Status != StatusNotFound {
		t.Fatal(r)
	}
	if env.count(t, "Member") != 0 {
		t.Fatal("list/remove of an unknown player wrote rows")
	}

	r, err := env.e.WishlistAdd(ctx, in("u", 1)) // R1: creates the member (the original answered ERROR)
	if err != nil || r.Status != StatusSuccess || r.Count != 1 || r.Limit != 10 {
		t.Fatalf("%+v %v", r, err)
	}
	if r, _ := env.e.WishlistAdd(ctx, in("u", 1)); r.Status != StatusAlreadyWished || r.Count != 1 {
		t.Fatal(r)
	}
	if r, _ := env.e.WishlistAdd(ctx, in("u", 99)); r.Status != StatusNotFound {
		t.Fatal(r)
	}

	// listed oldest first, whatever the stored encoding
	m := env.member(t, "u", "g1")
	env.exec(t, `UPDATE "Wishlist" SET "createdAt" = ? WHERE "characterId" = 1`, t0.UnixMilli())
	env.exec(t, `INSERT INTO "Wishlist" ("id", "memberId", "characterId", "createdAt") VALUES (?, ?, 2, '2026-12-01 10:00:00'), (?, ?, 3, '2026-12-04T11:00:00.000+00:00')`,
		store.NewID(), m.ID, store.NewID(), m.ID)
	l, _ := env.e.WishlistList(ctx, UserGroup{"u", "g1"})
	if len(l.Characters) != 3 || l.Characters[0].ID != 2 || l.Characters[1].ID != 3 || l.Characters[2].ID != 1 {
		t.Fatalf("order: %+v", l.Characters)
	}

	if r, _ := env.e.WishlistRemove(ctx, in("u", 2)); r.Status != StatusSuccess {
		t.Fatal(r)
	}
	if r, _ := env.e.WishlistRemove(ctx, in("u", 2)); r.Status != StatusNotFound {
		t.Fatal(r)
	}

	// limit: 10 plus 2 per bronze level (D1)
	for i := int64(10); i < 22; i++ {
		env.exec(t, `INSERT INTO "Character" ("id", "nameFull", "rarity", "updatedAt") VALUES (?, 'C', 'Common', 0)`, i)
	}
	for i := int64(10); i < 18; i++ {
		env.e.WishlistAdd(ctx, in("u", i))
	}
	if r, _ := env.e.WishlistAdd(ctx, in("u", 18)); r.Status != StatusLimitReached || r.Count != 10 {
		t.Fatalf("at 10: %+v", r)
	}
	env.setMember(t, "u", "g1", `"badgeBronze" = 1`)
	for i, want := range []string{StatusSuccess, StatusSuccess, StatusLimitReached} {
		if r, _ := env.e.WishlistAdd(ctx, in("u", 18+int64(i))); r.Status != want || r.Limit != 12 {
			t.Fatalf("bronze 1, wish %d: %+v", i, r)
		}
	}
}

func TestLike(t *testing.T) {
	env, _ := rollEnv(t)
	ctx := context.Background()
	if r, _ := env.e.Like(ctx, CharacterInput{UserGroup{"u", "g1"}, 99}); r.Status != StatusNotFound {
		t.Fatal(r)
	}
	if env.count(t, "User") != 0 {
		t.Fatal("liking a missing character wrote rows")
	}
	r, err := env.e.Like(ctx, CharacterInput{UserGroup{"u", "g1"}, 2})
	if err != nil || r.Status != StatusSuccess || r.TotalBotLikes != 1 || r.Character.Lumas != shinjiLumas+10 {
		t.Fatalf("%+v %v", r, err)
	}
	if r, _ := env.e.Like(ctx, CharacterInput{UserGroup{"u", "g1"}, 2}); r.Status != StatusAlreadyLiked {
		t.Fatal(r)
	}
	if r, _ := env.e.Like(ctx, CharacterInput{UserGroup{"u", "g2"}, 2}); r.Status != StatusSuccess || r.TotalBotLikes != 2 {
		t.Fatal("a like in another group must count", r)
	}
	env.member(t, "u", "g2") // R1
}

func TestDivorce(t *testing.T) {
	env, _ := rollEnv(t)
	ctx := context.Background()
	ug := UserGroup{"u", "g1"}

	if r, err := env.e.Divorce(ctx, DivorceInput{UserGroup: ug, Mode: "all"}); err != nil || r.Status != StatusNotFound {
		t.Fatalf("unknown player: %+v %v", r, err)
	}
	env.own(t, "u", "g1", 1, 3, t0.UnixMilli())
	env.own(t, "u", "g1", 2, 0, t0.UnixMilli())
	env.own(t, "u", "g1", 3, 0, t0.UnixMilli())

	r, err := env.e.Divorce(ctx, DivorceInput{UserGroup: ug, CharacterID: 1})
	want := int64(asukaLumas*115/100) / 2 // 3 keys
	if err != nil || r.Status != StatusSuccess || r.LumasEarned != want || r.CharactersDivorced != 1 || r.Character.ID != 1 {
		t.Fatalf("%+v %v, want %d", r, err, want)
	}
	if env.member(t, "u", "g1").Lumas != want || env.owner(t, "g1", 1) != "" {
		t.Fatal("divorce did not pay or did not remove")
	}
	if r, _ := env.e.Divorce(ctx, DivorceInput{UserGroup: ug, CharacterID: 1}); r.Status != StatusNotFound {
		t.Fatal(r)
	}
	if r, _ := env.e.Divorce(ctx, DivorceInput{UserGroup: ug, Mode: "rarity", Filter: "mythic"}); r.Status != StatusNotFound {
		t.Fatal("no mythic left", r)
	}
	r, _ = env.e.Divorce(ctx, DivorceInput{UserGroup: ug, Mode: "gender", Filter: "MALE"})
	if r.CharactersDivorced != 1 || r.LumasEarned != shinjiLumas/2 || env.owner(t, "g1", 2) != "" || env.owner(t, "g1", 3) != "u" {
		t.Fatalf("gender: %+v", r)
	}

	env.own(t, "u", "g1", 1, 0, t0.UnixMilli())
	env.own(t, "u", "g1", 2, 0, t0.UnixMilli())
	r, _ = env.e.Divorce(ctx, DivorceInput{UserGroup: ug, Mode: "half"})
	if r.CharactersDivorced != 2 || env.count(t, "Harem") != 1 {
		t.Fatalf("half of 3: %+v", r)
	}
	r, _ = env.e.Divorce(ctx, DivorceInput{UserGroup: ug, Mode: "all"})
	if r.CharactersDivorced != 1 || env.count(t, "Harem") != 0 {
		t.Fatalf("all: %+v", r)
	}

	for _, in := range []DivorceInput{{}, {CharacterID: 1, Mode: "all"}, {Mode: "some"}, {Mode: "rarity"}, {Mode: "gender", Filter: " "}} {
		in.UserGroup = ug
		_, err := env.e.Divorce(ctx, in)
		wantCode(t, err, serrors.CodeInvalidInput)
	}
}

func TestDivorce_HalfIsUniform(t *testing.T) {
	// every character must be equally likely to go; the original's
	// sort(() => 0.5 - Math.random()) is not (problem 5)
	counts := map[int64]int{}
	const runs = 4000
	e := &Engine{rng: rand.New(rand.NewPCG(1, 2))}
	for range runs {
		harem := []ownedEntry{{h: store.Harem{CharacterID: 1}}, {h: store.Harem{CharacterID: 2}}, {h: store.Harem{CharacterID: 3}}, {h: store.Harem{CharacterID: 4}}}
		for _, o := range e.divorceSelection(harem, "half", "") {
			counts[o.h.CharacterID]++
		}
	}
	for id := int64(1); id <= 4; id++ {
		if share := float64(counts[id]) / runs; share < 0.45 || share > 0.55 {
			t.Fatalf("character %d divorced in %.2f of the runs, want ~0.5 (%v)", id, share, counts)
		}
	}
}

func TestGiveCharacter(t *testing.T) {
	env, _ := rollEnv(t)
	ctx := context.Background()
	env.own(t, "a", "g1", 1, 5, t0.UnixMilli())
	env.e.SetAlias(ctx, AliasInput{UserGroup{"a", "g1"}, 1, "x"})
	env.e.SetFavorite(ctx, SetFavoriteInput{UserGroup: UserGroup{"a", "g1"}, CharacterID: 1})

	r, err := env.e.GiveCharacter(ctx, GiveCharacterInput{"g1", "a", "b", 1})
	if err != nil || r.Status != StatusSuccess || env.owner(t, "g1", 1) != "b" {
		t.Fatalf("%+v %v", r, err)
	}
	h, _ := env.e.Harem(ctx, HaremInput{UserGroup: UserGroup{"b", "g1"}})
	if c := h.Characters[0]; c.Keys != 0 || c.Alias != "" || c.IsFavorite {
		t.Fatalf("given character kept the owner's data: %+v", c)
	}
	if got := env.member(t, "b", "g1").NextClaimReset; !got.Equal(t0.Add(180 * time.Minute)) {
		t.Fatalf("receiver claim cooldown %v", got)
	}

	env.setMember(t, "c", "g1", `"badgeEmerald" = 4`)
	env.e.GiveCharacter(ctx, GiveCharacterInput{"g1", "b", "c", 1})
	if got := env.member(t, "c", "g1").NextClaimReset; !got.Equal(t0) {
		t.Fatalf("emerald 4 receiver got a cooldown: %v", got)
	}

	for _, in := range []GiveCharacterInput{{"g1", "a", "b", 1}, {"g1", "nobody", "b", 1}, {"g2", "c", "b", 1}} {
		if r, _ := env.e.GiveCharacter(ctx, in); r.Status != StatusNotFound {
			t.Fatalf("%+v: %s, want NOT_FOUND", in, r.Status)
		}
	}
	_, err = env.e.GiveCharacter(ctx, GiveCharacterInput{"g1", "c", "c", 1})
	wantCode(t, err, serrors.CodeInvalidInput)
}

func TestTrade(t *testing.T) {
	env, _ := rollEnv(t)
	ctx := context.Background()
	env.own(t, "a", "g1", 1, 2, t0.UnixMilli())
	env.own(t, "b", "g1", 2, 0, t0.UnixMilli())
	env.setMember(t, "a", "g1", `"lumas" = 50`)
	env.setMember(t, "b", "g1", `"lumas" = 300`)

	trade := func(a, b TradeSide) TradeResult {
		t.Helper()
		r, err := env.e.Trade(ctx, TradeInput{"g1", a, b})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := trade(TradeSide{"a", 1, 0}, TradeSide{"b", 0, 301}); r.Status != StatusInvalidSide || r.Side != "b" {
		t.Fatalf("b lacks lumas: %+v", r)
	}
	if r := trade(TradeSide{"a", 3, 0}, TradeSide{"b", 0, 10}); r.Status != StatusInvalidSide || r.Side != "a" {
		t.Fatalf("a does not own 3: %+v", r)
	}
	if r := trade(TradeSide{"a", 1, 20}, TradeSide{"b", 2, 300}); r.Status != StatusSuccess {
		t.Fatal(r)
	}
	if env.owner(t, "g1", 1) != "b" || env.owner(t, "g1", 2) != "a" {
		t.Fatal("characters not swapped")
	}
	if a, b := env.member(t, "a", "g1").Lumas, env.member(t, "b", "g1").Lumas; a != 330 || b != 20 {
		t.Fatalf("lumas a=%d b=%d, want 330 and 20", a, b)
	}

	// R1: a new player can receive in a trade
	if r := trade(TradeSide{"a", 0, 30}, TradeSide{"new", 0, 0}); r.Status != StatusSuccess || env.member(t, "new", "g1").Lumas != 30 {
		t.Fatal(r)
	}

	// the same character in both harems (not possible through the engine)
	env.own(t, "new", "g1", 2, 0, t0.UnixMilli())
	if r := trade(TradeSide{"a", 2, 0}, TradeSide{"new", 0, 0}); r.Status != StatusAlreadyOwned || r.Side != "b" {
		t.Fatalf("%+v", r)
	}

	for _, in := range []TradeInput{ // D8
		{"g1", TradeSide{"a", 0, 10}, TradeSide{"a", 0, 0}},
		{"g1", TradeSide{"a", 0, -100}, TradeSide{"b", 0, 0}},
		{"g1", TradeSide{"a", 0, 0}, TradeSide{"b", 0, 0}},
		{"g1", TradeSide{"a", 0, 1}, TradeSide{"", 0, 0}},
	} {
		_, err := env.e.Trade(ctx, in)
		wantCode(t, err, serrors.CodeInvalidInput)
	}
}

// TestConcurrency_OneCharacterManyOperations races trades, gifts and divorces of
// the same character from separate connections: exactly one may succeed, and
// lumas is neither lost nor created.
func TestConcurrency_OneCharacterManyOperations(t *testing.T) {
	env, _ := rollEnv(t)
	ctx := context.Background()
	env.own(t, "a", "g1", 1, 0, t0.UnixMilli())
	for _, u := range []string{"a", "b", "c", "d"} {
		env.setMember(t, u, "g1", `"lumas" = 1000`)
	}

	ops := []func(e *Engine) (string, error){
		func(e *Engine) (string, error) {
			r, err := e.Trade(ctx, TradeInput{"g1", TradeSide{"a", 1, 0}, TradeSide{"b", 0, 500}})
			return r.Status, err
		},
		func(e *Engine) (string, error) {
			r, err := e.Trade(ctx, TradeInput{"g1", TradeSide{"a", 1, 0}, TradeSide{"c", 0, 700}})
			return r.Status, err
		},
		func(e *Engine) (string, error) {
			r, err := e.GiveCharacter(ctx, GiveCharacterInput{"g1", "a", "d", 1})
			return r.Status, err
		},
		func(e *Engine) (string, error) {
			r, err := e.Divorce(ctx, DivorceInput{UserGroup: UserGroup{"a", "g1"}, CharacterID: 1})
			return r.Status, err
		},
	}
	var mu sync.Mutex
	statuses := map[string]int{}
	var wg sync.WaitGroup
	for round := range 2 {
		for i, op := range ops {
			s, err := store.Open(ctx, env.path, store.Options{})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { s.Close() })
			e := New(s, WithClock(func() time.Time { return t0 }))
			wg.Add(1)
			go func() {
				defer wg.Done()
				st, err := op(e)
				if err != nil {
					t.Errorf("op %d round %d: %v", i, round, err)
					return
				}
				mu.Lock()
				statuses[st]++
				mu.Unlock()
			}()
		}
	}
	wg.Wait()
	if statuses[StatusSuccess] != 1 {
		t.Fatalf("statuses %v, want exactly one SUCCESS", statuses)
	}
	var total int64
	env.s.DB().QueryRow(`SELECT sum("lumas") FROM "Member"`).Scan(&total)
	owner := env.owner(t, "g1", 1)
	switch {
	case owner == "" && total == 4000+asukaLumas/2: // divorced
	case owner != "" && owner != "a" && total == 4000: // traded or given
	default:
		t.Fatalf("owner %q, total lumas %d", owner, total)
	}
	t.Logf("statuses %v, owner %q", statuses, owner)
}
