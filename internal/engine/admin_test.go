package engine

import (
	"context"
	"sync"
	"testing"
	"time"

	serrors "github.com/Irithell/hoshie/internal/errors"
	"github.com/Irithell/hoshie/internal/store"
)

func (env *testEnv) group(t *testing.T, id string) store.Group {
	t.Helper()
	g, ok, err := readGroup(context.Background(), env.s.DB(), id)
	if err != nil || !ok {
		t.Fatalf("group %s: exists=%v %v", id, ok, err)
	}
	return g
}

func TestAdminSettingsAndLimroul(t *testing.T) {
	env := newEnv(t)
	ctx := context.Background()
	p := func(v int64) *int64 { return &v }

	// R4: a group nobody configured is created with the defaults, then changed
	r, err := env.e.AdminSettings(ctx, SettingsInput{GroupID: "g1", RollsLimit: p(12), ClaimTimer: p(0), Gamemode: p(2)})
	if err != nil || r.Status != StatusSuccess {
		t.Fatal(r, err)
	}
	g := env.group(t, "g1")
	if g.RollsLimit != 12 || g.ClaimTimer != 0 || g.Gamemode != 2 || g.DailyTimer != defaultGroup.DailyTimer {
		t.Fatalf("%+v", g)
	}
	if r, err := env.e.Limroul(ctx, LimroulInput{GroupID: "g2", Waifu: p(100), Mixed: p(0)}); err != nil || r.Status != StatusSuccess {
		t.Fatal(r, err) // the original threw for a missing group (problem 10)
	}
	if g := env.group(t, "g2"); g.LimroulWaifu != 100 || g.LimroulHusbando != 0 {
		t.Fatalf("%+v", g)
	}

	for _, in := range []SettingsInput{{GroupID: "g1"}, {GroupID: "g1", RollsLimit: p(-1)}, {GroupID: "g1", Gamemode: p(3)}, {RollsLimit: p(1)}} {
		_, err := env.e.AdminSettings(ctx, in)
		wantCode(t, err, serrors.CodeInvalidInput)
	}
	for _, in := range []LimroulInput{{GroupID: "g1"}, {GroupID: "g1", Husbando: p(-5)}} {
		_, err := env.e.Limroul(ctx, in)
		wantCode(t, err, serrors.CodeInvalidInput) // D4
	}
	if g := env.group(t, "g1"); g.RollsLimit != 12 {
		t.Fatal("a rejected update changed the group")
	}
}

func TestSeriesRules(t *testing.T) {
	env := newEnv(t)
	ctx := context.Background()
	in := func(s string) SeriesInput { return SeriesInput{GroupID: "g1", Series: s} }
	steps := []struct {
		f    func(context.Context, SeriesInput) (StatusResult, error)
		s    string
		want string
	}{
		{env.e.DisableSeries, " Naruto ", StatusSuccess}, // R4 creates the group; trimmed
		{env.e.DisableSeries, "Naruto", StatusAlreadyExists},
		{env.e.DisableSeries, "NARUTO", StatusAlreadyExists}, // the draw ignores case
		{env.e.AntiDisable, "Naruto", StatusSuccess},
		{env.e.EnableSeries, "naruto", StatusSuccess},
		{env.e.EnableSeries, "naruto", StatusNotFound},
		{env.e.RemoveAntiDisable, "NARUTO", StatusSuccess},
		{env.e.RemoveAntiDisable, "Bleach", StatusNotFound},
	}
	for i, s := range steps {
		r, err := s.f(ctx, in(s.s))
		if err != nil || r.Status != s.want {
			t.Fatalf("step %d (%q): %+v %v, want %s", i, s.s, r, err, s.want)
		}
	}
	if env.count(t, "DisabledSeries") != 0 || env.count(t, "AntiDisabled") != 0 {
		t.Fatal("rules left behind")
	}
	_, err := env.e.DisableSeries(ctx, in("  "))
	wantCode(t, err, serrors.CodeInvalidInput)
}

func TestResetTimers(t *testing.T) {
	env := newEnv(t)
	ctx := context.Background()
	env.setMember(t, "u", "g1", `"rollsAvailable" = 0, "towerFloors" = 4, "nextRollReset" = ?, "nextClaimReset" = ?, "nextDailyReset" = ?`,
		store.At(t0.Add(time.Hour)), store.At(t0.Add(time.Hour)), store.At(t0.Add(time.Hour)))

	r, err := env.e.ResetTimers(ctx, ResetTimersInput{TargetInput: TargetInput{"g1", "u"}, Rolls: true, Daily: true})
	if err != nil || r.Status != StatusSuccess || !r.RollsReset || r.ClaimReset || !r.DailyReset || *r.RollsAvailable != 12 {
		t.Fatalf("%+v %v", r, err)
	}
	m := env.member(t, "u", "g1")
	if m.RollsAvailable != 12 || m.NextRollReset.Millis() != 0 || m.NextDailyReset.Millis() != 0 || !m.NextClaimReset.Equal(t0.Add(time.Hour)) {
		t.Fatalf("%+v", m)
	}
	if r, _ := env.e.ResetTimers(ctx, ResetTimersInput{TargetInput: TargetInput{"g1", "nobody"}, Claim: true}); r.Status != StatusNotFound {
		t.Fatal(r) // R5
	}
	_, err = env.e.ResetTimers(ctx, ResetTimersInput{TargetInput: TargetInput{"g1", "u"}})
	wantCode(t, err, serrors.CodeInvalidInput)
}

func TestAddCustomCharacter(t *testing.T) {
	env, rng := rollEnv(t)
	ctx := context.Background()
	if n := env.roll(t, "u", "m"); n.Status != StatusSuccess { // loads the catalog
		t.Fatal(n)
	}
	for i, want := range []int64{1_000_000, 1_000_001} {
		r, err := env.e.AddCustomCharacter(ctx, AddCharacterInput{NameFull: " Custom ", Rarity: "mythic", BotLikes: 2, MainMedia: "Port"})
		if err != nil || r.Status != StatusSuccess || r.Character.ID != want || r.Character.NameFull != "Custom" ||
			r.Character.Rarity != "Mythic" || r.Character.Lumas != 520 {
			t.Fatalf("add %d: %+v %v", i, r.Character, err)
		}
	}
	cat, err := env.e.catalog(ctx)
	if err != nil || cat.Size(PoolMixed) != 5 {
		t.Fatalf("catalog not reloaded after adding: %d", cat.Size(PoolMixed))
	}
	rng.floats = []float64{noWish}
	rng.ints = []int{4} // the last of the 5, by popularity
	if r := env.roll(t, "u", "m"); r.Character == nil || r.Character.ID < 1_000_000 {
		t.Fatalf("custom character not drawable: %+v", r.Character)
	}
	for _, in := range []AddCharacterInput{{Rarity: "Rare"}, {NameFull: "x", Rarity: "Super"}, {NameFull: "x", Rarity: "Rare", BotLikes: -1}} {
		_, err := env.e.AddCustomCharacter(ctx, in)
		wantCode(t, err, serrors.CodeInvalidInput)
	}
}

// TestCleanThenRestore is decision D6: the original deleted the member, so
// restoring after clean_user never worked (problem 11).
func TestCleanThenRestore(t *testing.T) {
	env, _ := rollEnv(t)
	ctx := context.Background()
	env.own(t, "u", "g1", 1, 4, t0.UnixMilli())
	env.own(t, "u", "g1", 2, 0, t0.UnixMilli())
	env.e.SetAlias(ctx, AliasInput{UserGroup{"u", "g1"}, 1, "Princess"})
	env.e.WishlistAdd(ctx, CharacterInput{UserGroup{"u", "g1"}, 3})
	env.setMember(t, "u", "g1", `"lumas" = 900, "badgeRuby" = 2, "towerFloors" = 3, "rollsAvailable" = 0, "nextClaimReset" = ?`, store.At(t0.Add(time.Hour)))
	before := env.member(t, "u", "g1")

	r, err := env.e.CleanUser(ctx, TargetInput{"g1", "u"})
	if err != nil || r.Status != StatusSuccess || r.CharactersRemoved != 2 {
		t.Fatal(r, err)
	}
	m := env.member(t, "u", "g1")
	if m.ID != before.ID || m.Lumas != 0 || m.BadgeRuby != 0 || m.TowerFloors != 0 || m.RollsAvailable != 10 || !m.NextClaimReset.Equal(t0) {
		t.Fatalf("member after clean: %+v", m)
	}
	if env.count(t, "Harem") != 0 || env.count(t, "Wishlist") != 0 || env.count(t, "HaremBackup") != 2 {
		t.Fatal("clean did not move the harem to backups and drop the wishlist")
	}

	// meanwhile someone claims character 2
	env.own(t, "other", "g1", 2, 0, t0.UnixMilli())
	rs, err := env.e.RestoreUser(ctx, TargetInput{"g1", "u"})
	if err != nil || rs.Status != StatusSuccess || *rs.CharactersRestored != 1 || *rs.CharactersSkipped != 1 {
		t.Fatalf("%+v %v", rs, err)
	}
	h, _ := env.e.Harem(ctx, HaremInput{UserGroup: UserGroup{"u", "g1"}})
	if len(h.Characters) != 1 || h.Characters[0].ID != 1 || h.Characters[0].Keys != 4 || h.Characters[0].Alias != "Princess" {
		t.Fatalf("restored: %+v", h.Characters)
	}
	if env.count(t, "HaremBackup") != 0 || env.owner(t, "g1", 2) != "other" {
		t.Fatal("backups kept or the other owner lost the character")
	}

	for _, f := range []func(context.Context, TargetInput) (PurgeResult, error){env.e.CleanUser, env.e.RestoreUser} {
		if r, _ := f(ctx, TargetInput{"g1", "nobody"}); r.Status != StatusNotFound {
			t.Fatal(r) // R5
		}
	}
}

func TestThanosAndBitesTheDust(t *testing.T) {
	env, _ := rollEnv(t)
	ctx := context.Background()
	env.own(t, "a", "g1", 1, 3, t0.UnixMilli())
	env.own(t, "a", "g1", 2, 0, t0.UnixMilli())
	env.own(t, "b", "g1", 3, 0, t0.UnixMilli())
	env.own(t, "c", "g2", 1, 0, t0.UnixMilli()) // another group: never touched

	r, err := env.e.Thanos(ctx, GroupInput{"g1"})
	if err != nil || r.CharactersRemoved != 2 || env.count(t, "Harem") != 2 || env.count(t, "HaremBackup") != 2 {
		t.Fatalf("thanos: %+v %v", r, err)
	}
	if env.owner(t, "g2", 1) != "c" {
		t.Fatal("thanos touched another group")
	}
	env.e.RestoreUser(ctx, TargetInput{"g1", "a"})
	env.e.RestoreUser(ctx, TargetInput{"g1", "b"})
	if env.count(t, "Harem") != 4 {
		t.Fatal("restore after thanos")
	}

	asuka3 := int64(asukaLumas * 115 / 100)
	r, _ = env.e.BitesTheDust(ctx, BitesTheDustInput{GroupID: "g1", Requiem: true})
	if *r.LumasGenerated != asuka3+shinjiLumas+reiLumas || r.CharactersRemoved != 0 || env.count(t, "Harem") != 4 {
		t.Fatalf("requiem: %+v", r)
	}
	r, _ = env.e.BitesTheDust(ctx, BitesTheDustInput{GroupID: "g1"})
	if r.CharactersRemoved != 3 || env.count(t, "Harem") != 1 {
		t.Fatalf("bites the dust: %+v", r)
	}
	if a, b := env.member(t, "a", "g1").Lumas, env.member(t, "b", "g1").Lumas; a != 2*(asuka3+shinjiLumas) || b != 2*reiLumas {
		t.Fatalf("paid a=%d b=%d", a, b)
	}
	if r, _ := env.e.Thanos(ctx, GroupInput{"empty"}); r.Status != StatusSuccess || r.CharactersRemoved != 0 {
		t.Fatal(r)
	}
}

func TestStatsAndStateOfAnUnknownGroup(t *testing.T) {
	env := newEnv(t)
	ctx := context.Background()
	st, err := env.e.Stats(ctx, TopInput{GroupID: "nobody"})
	if err != nil || st.Status != StatusSuccess || st.TopLumas == nil || len(st.MostValuable) != 0 {
		t.Fatalf("%+v %v", st, err)
	}
	gs, err := env.e.GroupState(ctx, GroupInput{"nobody"})
	if err != nil || gs.Settings.RollsLimit != 10 || gs.Settings.ClaimTimer != 180 || len(gs.General) != 27 {
		t.Fatalf("%+v %v", gs.Settings, err)
	}
	if env.count(t, "Group") != 0 {
		t.Fatal("reads created the group")
	}
	_, err = env.e.Stats(ctx, TopInput{GroupID: "g", Limit: -1})
	wantCode(t, err, serrors.CodeInvalidInput)
}

func TestSearch(t *testing.T) {
	env, _ := rollEnv(t)
	ctx := context.Background()
	env.exec(t, `INSERT INTO "Character" ("id", "nameFull", "rarity", "createdAt", "updatedAt") VALUES (4, '100% Asuka_', 'Common', '2026-05-24 10:00:00', 0)`)
	env.own(t, "u", "g1", 1, 0, t0.UnixMilli())

	r, err := env.e.Search(ctx, SearchInput{GroupID: "g1", Query: "ASU"})
	if err != nil || r.Character.ID != 1 || r.OwnerID != "u" {
		t.Fatalf("%+v %v", r, err)
	}
	if r, _ := env.e.Search(ctx, SearchInput{GroupID: "g1", Query: "0% a"}); r.Character == nil || r.Character.ID != 4 ||
		r.Character.CreatedAt != time.Date(2026, 5, 24, 10, 0, 0, 0, time.UTC).UnixMilli() {
		t.Fatal("% must match literally, with the catalog date", r)
	}
	if r, _ := env.e.Search(ctx, SearchInput{GroupID: "g1", Query: "a_"}); r.Character == nil || r.Character.ID != 4 {
		t.Fatal("_ must match literally", r)
	}
	if r, _ := env.e.Search(ctx, SearchInput{GroupID: "g1", Query: "evangelion", Filters: SearchFilters{Unowned: true, Gender: "female"}}); r.Character.ID != 3 {
		t.Fatal("unowned waifu of Evangelion is Rei", r)
	}
	if r, _ := env.e.Search(ctx, SearchInput{GroupID: "g1", Query: "nobody"}); r.Status != StatusNotFound {
		t.Fatal(r)
	}

	l, err := env.e.SearchList(ctx, SearchInput{GroupID: "g1", OrderBy: "lumas", PageSize: 2})
	if err != nil || l.TotalCount != 4 || l.TotalPages != 2 || len(l.Characters) != 2 || l.Characters[0].ID != 1 || l.Characters[1].ID != 3 {
		t.Fatalf("%+v %v", l, err)
	}
	if l, _ := env.e.SearchList(ctx, SearchInput{GroupID: "g1", Page: 3, PageSize: 2}); l.Status != StatusNotFound {
		t.Fatal(l)
	}
	min := int64(1000)
	if l, _ := env.e.SearchList(ctx, SearchInput{GroupID: "g1", Filters: SearchFilters{Lumas: &Range{Min: &min}}}); l.TotalCount != 1 {
		t.Fatal("lumas filter", l)
	}
	for _, in := range []SearchInput{{GroupID: "g1", PageSize: 101}, {GroupID: "g1", Page: -1}, {GroupID: "g1", OrderBy: "name"}, {GroupID: "g1", OrderDirection: "up"}, {}} {
		_, err := env.e.SearchList(ctx, in)
		wantCode(t, err, serrors.CodeInvalidInput)
	}
}

// TestConcurrency_BitesTheDustAgainstDivorces races a group wipe with divorces
// of the same characters from separate connections: every character is paid
// exactly once, by the divorce (half) or by the wipe (full).
func TestConcurrency_BitesTheDustAgainstDivorces(t *testing.T) {
	env, _ := rollEnv(t)
	ctx := context.Background()
	values := map[int64]int64{1: asukaLumas, 2: shinjiLumas, 3: reiLumas}
	for id := range values {
		env.own(t, "u", "g1", id, 0, t0.UnixMilli())
	}
	engines := make([]*Engine, 4)
	for i := range engines {
		s, err := store.Open(ctx, env.path, store.Options{})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		engines[i] = New(s, WithClock(func() time.Time { return t0 }))
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	divorced := map[int64]bool{}
	wg.Add(4)
	go func() {
		defer wg.Done()
		if _, err := engines[0].BitesTheDust(ctx, BitesTheDustInput{GroupID: "g1"}); err != nil {
			t.Error(err)
		}
	}()
	for i, id := range []int64{1, 2, 3} {
		go func() {
			defer wg.Done()
			r, err := engines[i+1].Divorce(ctx, DivorceInput{UserGroup: UserGroup{"u", "g1"}, CharacterID: id})
			if err != nil {
				t.Error(err)
				return
			}
			if r.Status == StatusSuccess {
				mu.Lock()
				divorced[id] = true
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	var want int64
	for id, v := range values {
		if divorced[id] {
			want += v / 2
		} else {
			want += v
		}
	}
	if got := env.member(t, "u", "g1").Lumas; got != want {
		t.Fatalf("lumas %d, want %d (divorced %v)", got, want, divorced)
	}
	if env.count(t, "Harem") != 0 || env.count(t, "HaremBackup") != 3-len(divorced) {
		t.Fatalf("harem %d, backups %d", env.count(t, "Harem"), env.count(t, "HaremBackup"))
	}
}
