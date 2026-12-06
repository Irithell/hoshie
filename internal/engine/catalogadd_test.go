package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	serrors "github.com/Irithell/hoshie/internal/errors"
)

// example is the template's example as a client would send it.
func example(t *testing.T) AddCharacterInput {
	t.Helper()
	b, _ := json.Marshal(ContractExample())
	var in AddCharacterInput
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		t.Fatalf("the template's example does not fit the contract: %v", err)
	}
	return in
}

func TestAddCharacters_ExampleAndStorage(t *testing.T) {
	env, _ := rollEnv(t)
	ctx := context.Background()
	in := example(t)
	in.MainMedia = "Session Series" // not Evangelion: no duplicate warning here
	res, err := env.e.AddCharacters(ctx, []AddCharacterInput{in, {NameFull: "Bare", Rarity: "rare"}})
	if err != nil || len(res.Characters) != 2 || res.Characters[0].ID != firstCustomID || res.Characters[1].ID != firstCustomID+1 {
		t.Fatalf("%+v %v", res, err)
	}
	var alt, spoiler, media, bareAlt string
	var day, month, year int64
	env.s.DB().QueryRow(`SELECT "alternativeNames", "alternativeSpoiler", "allMedia", "dobDay", "dobMonth", "dobYear" FROM "Character" WHERE "id" = ?`,
		firstCustomID).Scan(&alt, &spoiler, &media, &day, &month, &year)
	env.s.DB().QueryRow(`SELECT "alternativeNames" FROM "Character" WHERE "id" = ?`, firstCustomID+1).Scan(&bareAlt)
	if alt != `["Asuka Langley Shikinami"]` || spoiler != `[]` || media != `["Shin Seiki Evangelion","The End of Evangelion"]` ||
		bareAlt != `[]` || day != 7 || month != 12 || year != 2001 {
		t.Fatalf("stored: %q %q %q %q %d/%d/%d", alt, spoiler, media, bareAlt, day, month, year)
	}
	if res.Characters[1].Rarity != "Rare" {
		t.Fatal("rarity not normalised")
	}

	// the added characters survive a pack round trip unchanged
	pack := exportPack(t, env.e, SearchFilters{ID: &Range{Min: ptr(int64(firstCustomID))}})
	s, e := newDB(t)
	if _, err := e.ImportCatalog(ctx, s, opener(pack), ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	if again := exportPack(t, e, SearchFilters{ID: &Range{Min: ptr(int64(firstCustomID))}}); !bytes.Equal(dropManifest(again), dropManifest(pack)) {
		t.Fatalf("round trip changed the added characters:\n%s\n%s", pack, again)
	}

	// the same process draws them at once
	cat, _ := env.e.catalog(ctx)
	if cat.Size(PoolMixed) != 5 || cat.Size(PoolWaifu) != 3 {
		t.Fatalf("pools after add: m=%d wa=%d", cat.Size(PoolMixed), cat.Size(PoolWaifu))
	}
}

func dropManifest(pack []byte) []byte { return pack[bytes.IndexByte(pack, '\n')+1:] }

func TestAddCharacters_Rules(t *testing.T) {
	env, _ := rollEnv(t)
	long := strings.Repeat("x", maxNameRunes+1)
	cases := map[string]func(*AddCharacterInput){
		"name_full":     func(in *AddCharacterInput) { in.NameFull = "  " },
		"rarity":        func(in *AddCharacterInput) { in.Rarity = "Super" },
		"name_native":   func(in *AddCharacterInput) { in.NameNative = long },
		"all_media[1]":  func(in *AddCharacterInput) { in.AllMedia = []string{"ok", long} },
		"description":   func(in *AddCharacterInput) { in.Description = strings.Repeat("y", maxDescriptionRunes+1) },
		"id":            func(in *AddCharacterInput) { in.ID = -1 },
		"favourites":    func(in *AddCharacterInput) { in.Favourites = -1 },
		"bot_likes":     func(in *AddCharacterInput) { in.BotLikes = -1 },
		"dob_day":       func(in *AddCharacterInput) { in.DobDay = 32 },
		"dob_month":     func(in *AddCharacterInput) { in.DobMonth = 13 },
		"site_url":      func(in *AddCharacterInput) { in.SiteURL = "ftp://x/y" },
		"site_url host": func(in *AddCharacterInput) { in.SiteURL = "https://" },
	}
	for name, mutate := range cases {
		in := example(t)
		mutate(&in)
		_, err := env.e.AddCharacters(context.Background(), []AddCharacterInput{example(t), in})
		field := strings.Fields(name)[0]
		if serrors.ExtractCode(err) != serrors.CodeInvalidInput || !strings.Contains(err.Error(), "character 1") || !strings.Contains(err.Error(), field+":") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if n := env.count(t, "Character"); n != 3 {
		t.Fatalf("%d characters after only invalid lists, want the 3 from before", n)
	}
	// a single add names the field without a position
	_, err := env.e.AddCustomCharacter(context.Background(), AddCharacterInput{Rarity: "Rare"})
	if err == nil || !strings.HasPrefix(err.Error(), "ERR_INVALID_INPUT: name_full: required") {
		t.Fatalf("single add: %v", err)
	}
}

func TestAddCharacters_IDsAndDuplicates(t *testing.T) {
	env, _ := rollEnv(t)
	ctx := context.Background()
	// explicit id that exists: refused, and the valid one before it in the list is not added either
	_, err := env.e.AddCharacters(ctx, []AddCharacterInput{{NameFull: "New", Rarity: "Rare"}, {ID: 2, NameFull: "Again", Rarity: "Rare"}})
	if serrors.ExtractCode(err) != serrors.CodeInvalidInput || !strings.Contains(err.Error(), "2 already exists") || env.count(t, "Character") != 3 {
		t.Fatalf("existing id: %v, %d characters", err, env.count(t, "Character"))
	}
	res, err := env.e.AddCharacters(ctx, []AddCharacterInput{{ID: 500, NameFull: "Gap filler", Rarity: "Common"},
		{NameFull: "asuka", MainMedia: "EVANGELION", Rarity: "Rare"}})
	if err != nil || res.Characters[0].ID != 500 || res.Characters[1].ID != firstCustomID {
		t.Fatalf("%+v %v", res, err)
	}
	if len(res.PossibleDuplicates) != 1 || res.PossibleDuplicates[0].Index != 1 || res.PossibleDuplicates[0].Existing[0] != 1 {
		t.Fatalf("duplicates: %+v", res.PossibleDuplicates)
	}
	one, err := env.e.AddCustomCharacter(ctx, AddCharacterInput{NameFull: "Rei", MainMedia: "Evangelion", Rarity: "Epic"})
	if err != nil || len(one.PossibleDuplicates) != 1 || one.PossibleDuplicates[0] != 3 {
		t.Fatalf("add_custom_character duplicate: %+v %v", one, err)
	}
	_, err = env.e.AddCharacters(ctx, nil)
	wantCode(t, err, serrors.CodeInvalidInput)
}
