package engine

import (
	"context"
	"testing"
)

func TestCatalogStats(t *testing.T) {
	env, _ := rollEnv(t) // Asuka (F, Mythic), Shinji (M, Rare), Rei (F, Epic), all Evangelion
	env.exec(t, `INSERT INTO "Character" ("id", "nameFull", "gender", "mainMedia", "rarity", "favourites", "imageLarge", "updatedAt") VALUES
		(4, 'Nobody', NULL, 'Other', 'Common', 0, 'https://s4.anilist.co/file/anilistcdn/character/large/default.jpg', 0),
		(5, 'Kaworu', 'Non-binary', 'Evangelion', 'Rare', 3, 'https://img.example/k.png', 0),
		(6, 'asuka', 'Female', 'EVANGELION', 'Common', 1, NULL, 0),
		(1000000, 'Custom', '', 'Other', 'Common', 0, '/srv/custom.png', 0)`)
	st, err := env.e.CatalogStats(context.Background(), SearchFilters{}, 1)
	if err != nil {
		t.Fatal(err)
	}
	check := func(what string, got, want int64) {
		t.Helper()
		if got != want {
			t.Errorf("%s = %d, want %d", what, got, want)
		}
	}
	check("characters", st.Characters, 7)
	check("custom", st.Custom, 1)
	check("pool wa", st.Pools["wa"], 3)
	check("pool ha", st.Pools["ha"], 1)
	check("pool m", st.Pools["m"], 7)
	check("female", st.Gender["female"], 3)
	check("other gender", st.Gender["other"], 1)
	check("no gender", st.Gender["none"], 2)
	check("rarity Common", st.Rarity["Common"], 3)
	check("no image", st.Images.None, 4) // the 3 from rollEnv and #6
	check("placeholder", st.Images.Placeholder, 1)
	check("favourites 0", st.Favourites.Zero, 2)
	check("favourites max", st.Favourites.Max, 14317)
	check("duplicate groups", st.Duplicates.Groups, 1)
	check("duplicate characters", st.Duplicates.Characters, 2)
	if len(st.TopSeries) != 1 || st.TopSeries[0].Name != "Evangelion" || st.TopSeries[0].Count != 4 {
		t.Errorf("top series %+v (EVANGELION in other case is a separate main_media)", st.TopSeries)
	}
	if len(st.Duplicates.Largest) != 1 || len(st.Duplicates.Largest[0].IDs) != 2 {
		t.Errorf("largest duplicates %+v", st.Duplicates.Largest)
	}
	hosts := map[string]int64{}
	for _, h := range st.Images.Hosts {
		hosts[h.Name] = h.Count
	}
	if hosts["https://s4.anilist.co"] != 1 || hosts["https://img.example"] != 1 || hosts["(local path)"] != 1 {
		t.Errorf("hosts %+v", st.Images.Hosts)
	}

	f, _ := env.e.CatalogStats(context.Background(), SearchFilters{Gender: "Female"}, 0)
	if f.Characters != 3 || f.Pools["ha"] != 0 || len(f.TopSeries) == 0 {
		t.Errorf("filtered stats: %+v", f)
	}

	all, _ := env.e.ImageTargets(context.Background(), SearchFilters{}, 0)
	if len(all) != 3 || all[0].ID != 4 || all[2].ID != 1000000 {
		t.Fatalf("all images: %+v", all)
	}
	sample, _ := env.e.ImageTargets(context.Background(), SearchFilters{}, 2)
	if len(sample) != 2 || sample[0].ID == sample[1].ID {
		t.Fatalf("sample: %+v", sample)
	}
	_, err = env.e.CatalogStats(context.Background(), SearchFilters{Unowned: true}, 0)
	wantCode(t, err, "ERR_INVALID_INPUT")
}
