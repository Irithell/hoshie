package engine

import (
	"context"
	"math/rand/v2"
	"path/filepath"
	"testing"

	serrors "github.com/Irithell/hoshie/internal/errors"
	"github.com/Irithell/hoshie/internal/store"
)

func TestLumas(t *testing.T) {
	cases := []struct {
		rarity           string
		fav, likes, keys int64
		want             int64
	}{
		{"Mythic", 14317, 0, 0, 1931},
		{"Mythic", 14317, 0, 1, 2027},  // 1931 × 1.05 = 2027.55
		{"Mythic", 14317, 0, 2, 2027},  // 2 keys is still the 1-key tier
		{"Mythic", 14317, 0, 3, 2220},  // × 1.15 = 2220.65
		{"Mythic", 14317, 0, 6, 2510},  // × 1.3 = 2510.3
		{"Mythic", 14317, 0, 10, 2896}, // × 1.5 = 2896.5
		{"Mythic", 14317, 0, 99, 2896},
		{"Rare", 26, 2, 0, 72},    // 50 + 2 + 20
		{"Common", 0, 0, 0, 10},   // floor of 10
		{"Common", 9, 0, 0, 10},   // floor(0.9) = 0
		{"Unknown", 5, 0, 0, 10},  // unknown rarity counts 0, then the floor of 10
		{"Epic", 4554, 3, 0, 635}, // 150 + 455 + 30
		{"Legendary", 8025, 0, 0, 1152},
	}
	for _, c := range cases {
		if got := Lumas(c.rarity, c.fav, c.likes, c.keys); got != c.want {
			t.Errorf("Lumas(%s, %d, %d, %d) = %d, want %d", c.rarity, c.fav, c.likes, c.keys, got, c.want)
		}
	}
}

func TestParsePool(t *testing.T) {
	for _, s := range []string{"wa", "HA", "m"} {
		if _, err := ParsePool(s); err != nil {
			t.Errorf("ParsePool(%q): %v", s, err)
		}
	}
	if _, err := ParsePool("x"); serrors.ExtractCode(err) != serrors.CodeInvalidInput {
		t.Errorf("ParsePool(x) = %v", err)
	}
}

// testCatalog builds a catalog from (id, gender, media, favourites, botLikes) rows.
func testCatalog(t *testing.T, chars [][5]any) *Catalog {
	t.Helper()
	ctx := context.Background()
	s, err := store.Open(ctx, filepath.Join(t.TempDir(), "c.db"), store.Options{Create: true})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, c := range chars {
		_, err := s.DB().Exec(`INSERT INTO "Character" ("id", "nameFull", "gender", "mainMedia", "favourites", "botLikes", "updatedAt")
			VALUES (?, 'x', ?, ?, ?, ?, 0)`, c[0], c[1], c[2], c[3], c[4])
		if err != nil {
			t.Fatal(err)
		}
	}
	cat, err := LoadCatalog(ctx, s.DB())
	if err != nil {
		t.Fatal(err)
	}
	return cat
}

func draws(t *testing.T, cat *Catalog, p Pool, rules DrawRules, n int) map[int64]int {
	t.Helper()
	rng := rand.New(rand.NewPCG(1, 2))
	seen := map[int64]int{}
	for range n {
		id, ok := cat.Draw(p, rules, rng)
		if !ok {
			t.Fatal("draw returned nothing")
		}
		seen[id]++
	}
	return seen
}

func TestCatalog_PoolsOrderAndRules(t *testing.T) {
	cat := testCatalog(t, [][5]any{
		{1, "Female", "Series A", 100, 0},
		{2, "Male", "Series A", 90, 0},
		{3, "female", "Series B", 80, 0},
		{4, nil, nil, 70, 0},             // no gender, no media
		{5, "Female", "Series C", 80, 5}, // ties id 3 on favourites, wins on bot likes
		{6, "Female", "series b", 10, 0},
	})
	if cat.Size(PoolWaifu) != 4 || cat.Size(PoolHusbando) != 1 || cat.Size(PoolMixed) != 6 {
		t.Fatalf("pool sizes wa=%d ha=%d m=%d", cat.Size(PoolWaifu), cat.Size(PoolHusbando), cat.Size(PoolMixed))
	}

	// gamemode 2 keeps the most popular: waifu order is 1, 5 (bot likes), 3, 6
	seen := draws(t, cat, PoolWaifu, DrawRules{Gamemode: 2, LimroulWaifu: 2}, 500)
	if len(seen) != 2 || seen[1] == 0 || seen[5] == 0 {
		t.Fatalf("limroul 2 drew %v, want only 1 and 5", seen)
	}
	// limroul is ignored outside gamemode 2, and when it covers the whole pool
	if seen := draws(t, cat, PoolWaifu, DrawRules{LimroulWaifu: 1}, 500); len(seen) != 4 {
		t.Fatalf("gamemode 1 drew %v", seen)
	}
	if seen := draws(t, cat, PoolWaifu, DrawRules{Gamemode: 2, LimroulWaifu: 50}, 500); len(seen) != 4 {
		t.Fatalf("oversized limroul drew %v", seen)
	}

	// disabled series are compared case-insensitively; anti-disabled ones stay
	seen = draws(t, cat, PoolWaifu, DrawRules{Disabled: []string{"SERIES B"}}, 500)
	if seen[3] != 0 || seen[6] != 0 || len(seen) != 2 {
		t.Fatalf("disabled Series B but drew %v", seen)
	}
	seen = draws(t, cat, PoolWaifu, DrawRules{Disabled: []string{"Series B", "Series A"}, AntiDisabled: []string{"series b"}}, 500)
	if seen[1] != 0 || seen[3] == 0 || seen[6] == 0 {
		t.Fatalf("anti-disabled Series B but drew %v", seen)
	}
	// characters without media are "Unknown"
	seen = draws(t, cat, PoolMixed, DrawRules{Disabled: []string{"unknown"}}, 500)
	if seen[4] != 0 {
		t.Fatalf("disabled Unknown but drew character 4: %v", seen)
	}
}

func TestCatalog_EmptyPool(t *testing.T) {
	cat := testCatalog(t, [][5]any{{1, "Female", "Only", 1, 0}})
	rng := rand.New(rand.NewPCG(1, 2))
	if _, ok := cat.Draw(PoolHusbando, DrawRules{}, rng); ok {
		t.Error("drew from an empty pool")
	}
	if _, ok := cat.Draw(PoolWaifu, DrawRules{Disabled: []string{"only"}}, rng); ok {
		t.Error("drew although every series is disabled")
	}
}
