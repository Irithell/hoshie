package engine

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"

	serrors "github.com/Irithell/hoshie/internal/errors"
	"github.com/Irithell/hoshie/internal/store"
)

// AddCharacterInput is the contract of a new catalog character, used by
// add_custom_character (exec, worker) and hoshie catalog add. Empty strings and
// lists mean "not given".
type AddCharacterInput struct {
	ID                 int64    `json:"id,omitempty"` // 0: the next id from 1,000,000
	NameFull           string   `json:"name_full"`
	NameFirst          string   `json:"name_first,omitempty"`
	NameMiddle         string   `json:"name_middle,omitempty"`
	NameLast           string   `json:"name_last,omitempty"`
	NameNative         string   `json:"name_native,omitempty"`
	NameUserPreferred  string   `json:"name_user_preferred,omitempty"`
	AlternativeNames   []string `json:"alternative_names,omitempty"`
	AlternativeSpoiler []string `json:"alternative_spoiler,omitempty"`
	Description        string   `json:"description,omitempty"`
	Gender             string   `json:"gender,omitempty"`
	Age                string   `json:"age,omitempty"`
	BloodType          string   `json:"blood_type,omitempty"`
	SiteURL            string   `json:"site_url,omitempty"`
	Favourites         int64    `json:"favourites,omitempty"`
	Rarity             string   `json:"rarity"`
	ImageLarge         string   `json:"image_large,omitempty"`
	ImageMedium        string   `json:"image_medium,omitempty"`
	DobDay             int64    `json:"dob_day,omitempty"`
	DobMonth           int64    `json:"dob_month,omitempty"`
	DobYear            int64    `json:"dob_year,omitempty"`
	MainMedia          string   `json:"main_media,omitempty"`
	AllMedia           []string `json:"all_media,omitempty"`
	BotLikes           int64    `json:"bot_likes,omitempty"` // starting likes
}

// ContractField documents one field of AddCharacterInput for hoshie catalog template.
type ContractField struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Required bool   `json:"required"`
	Rule     string `json:"rule"`
	Example  any    `json:"example"`
}

const (
	maxNameRunes        = 256
	maxDescriptionRunes = 20000
)

// Contract lists the fields of a new character and their rules.
var Contract = []ContractField{
	{"id", "integer", false, "omit for the next custom id (from 1,000,000); if given, > 0 and not in the database (use catalog import to change existing characters)", nil},
	{"name_full", "string", true, "1 to 256 characters", "Asuka Langley Souryuu"},
	{"name_first", "string", false, "up to 256 characters", "Asuka"},
	{"name_middle", "string", false, "up to 256 characters", "Langley"},
	{"name_last", "string", false, "up to 256 characters", "Souryuu"},
	{"name_native", "string", false, "up to 256 characters; shown on the card when a font covers it", "惣流・アスカ・ラングレー"},
	{"name_user_preferred", "string", false, "up to 256 characters", "Asuka Langley Souryuu"},
	{"alternative_names", "list of strings", false, "each up to 256 characters", []string{"Asuka Langley Shikinami"}},
	{"alternative_spoiler", "list of strings", false, "each up to 256 characters", []string{}},
	{"description", "string", false, "up to 20,000 characters", "Pilot of Evangelion Unit-02."},
	{"gender", "string", false, "free text; Female and Male decide the wa and ha pools", "Female"},
	{"age", "string", false, "free text, up to 256 characters", "14"},
	{"blood_type", "string", false, "up to 256 characters", "A"},
	{"site_url", "string", false, "http(s) URL", nil},
	{"favourites", "integer", false, ">= 0; ranks the character in the draw pools and its lumas value", 14317},
	{"rarity", "string", true, "Common, Rare, Epic, Legendary or Mythic", "Mythic"},
	{"image_large", "string", false, "http(s) URL or a path the renderer can read; the card image (no image: card without avatar)", nil},
	{"image_medium", "string", false, "http(s) URL or a path", nil},
	{"dob_day", "integer", false, "1 to 31", 7},
	{"dob_month", "integer", false, "1 to 12", 12},
	{"dob_year", "integer", false, "any year", 2001},
	{"main_media", "string", false, "up to 256 characters; the series series rules and searches use", "Shin Seiki Evangelion"},
	{"all_media", "list of strings", false, "each up to 256 characters", []string{"Shin Seiki Evangelion", "The End of Evangelion"}},
	{"bot_likes", "integer", false, ">= 0; starting likes (game data, never in packs)", 0},
}

// ContractExample is a filled-in character for hoshie catalog template.
func ContractExample() map[string]any {
	ex := map[string]any{}
	for _, f := range Contract {
		if f.Example != nil && f.Example != "" {
			ex[f.Name] = f.Example
		}
	}
	return ex
}

// validate checks the contract; errors name the field (callers add the code).
func (in *AddCharacterInput) validate() error {
	bad := func(field, msg string) error { return fmt.Errorf("%s: %s", field, msg) }
	in.NameFull = strings.TrimSpace(in.NameFull)
	if in.NameFull == "" {
		return bad("name_full", "required")
	}
	rarity, ok := rarities[strings.ToLower(strings.TrimSpace(in.Rarity))]
	if !ok {
		return bad("rarity", "must be Common, Rare, Epic, Legendary or Mythic")
	}
	in.Rarity = rarity
	short := map[string]string{"name_full": in.NameFull, "name_first": in.NameFirst, "name_middle": in.NameMiddle,
		"name_last": in.NameLast, "name_native": in.NameNative, "name_user_preferred": in.NameUserPreferred, "gender": in.Gender,
		"age": in.Age, "blood_type": in.BloodType, "main_media": in.MainMedia}
	for field, v := range short {
		if utf8.RuneCountInString(v) > maxNameRunes {
			return bad(field, fmt.Sprintf("longer than %d characters", maxNameRunes))
		}
	}
	for field, list := range map[string][]string{"alternative_names": in.AlternativeNames, "alternative_spoiler": in.AlternativeSpoiler, "all_media": in.AllMedia} {
		for i, v := range list {
			if utf8.RuneCountInString(v) > maxNameRunes {
				return bad(fmt.Sprintf("%s[%d]", field, i), fmt.Sprintf("longer than %d characters", maxNameRunes))
			}
		}
	}
	if utf8.RuneCountInString(in.Description) > maxDescriptionRunes {
		return bad("description", fmt.Sprintf("longer than %d characters", maxDescriptionRunes))
	}
	switch {
	case in.ID < 0:
		return bad("id", "must be > 0")
	case in.Favourites < 0:
		return bad("favourites", "must be 0 or more")
	case in.BotLikes < 0:
		return bad("bot_likes", "must be 0 or more")
	case in.DobDay != 0 && (in.DobDay < 1 || in.DobDay > 31):
		return bad("dob_day", "must be 1 to 31")
	case in.DobMonth != 0 && (in.DobMonth < 1 || in.DobMonth > 12):
		return bad("dob_month", "must be 1 to 12")
	}
	if in.SiteURL != "" {
		if u, err := url.Parse(in.SiteURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return bad("site_url", "must be an http(s) URL")
		}
	}
	return nil
}

// AddCharactersResult is hoshie catalog add's answer; PossibleDuplicates holds,
// per added character, existing characters with the same name and main series.
type AddCharactersResult struct {
	Status             string          `json:"status"`
	Characters         []CharacterView `json:"characters"`
	PossibleDuplicates []Duplicate     `json:"possible_duplicates,omitempty"`
}

type Duplicate struct {
	Index    int     `json:"index"` // position in the request
	ID       int64   `json:"id"`
	Existing []int64 `json:"existing"`
}

// AddCharacters validates every character first and adds them all in one
// transaction, or none. Errors name the position and the field.
func (e *Engine) AddCharacters(ctx context.Context, list []AddCharacterInput) (AddCharactersResult, error) {
	if len(list) == 0 {
		return AddCharactersResult{}, serrors.New(serrors.CodeInvalidInput, "no character given")
	}
	for i := range list {
		if err := list[i].validate(); err != nil {
			return AddCharactersResult{}, serrors.New(serrors.CodeInvalidInput, fmt.Sprintf("character %d: %v", i, err))
		}
	}
	text := func(s string) sql.NullString {
		s = strings.TrimSpace(s)
		return sql.NullString{String: s, Valid: s != ""}
	}
	num := func(n int64) sql.NullInt64 { return sql.NullInt64{Int64: n, Valid: n != 0} }
	jsonList := func(l []string) string { // stored as production does: JSON text, [] when empty
		if l == nil {
			l = []string{}
		}
		b, _ := json.Marshal(l)
		return string(b)
	}
	now := store.At(e.now())
	res := AddCharactersResult{Status: StatusSuccess, Characters: []CharacterView{}}
	err := e.tx(ctx, func(tx *sql.Tx) error {
		for i, in := range list {
			id := in.ID
			if id == 0 {
				if err := tx.QueryRowContext(ctx, `SELECT max(?, coalesce(max("id") + 1, 0)) FROM "Character" WHERE "id" >= ?`, firstCustomID, firstCustomID).Scan(&id); err != nil {
					return storeErr("cannot pick a character id", err)
				}
			} else if _, exists, err := readCharacter(ctx, tx, id); err != nil {
				return err
			} else if exists {
				return serrors.New(serrors.CodeInvalidInput, fmt.Sprintf("character %d: id: %d already exists (catalog import changes existing characters)", i, id))
			}
			var dups []int64
			if rows, err := tx.QueryContext(ctx, `SELECT "id" FROM "Character" WHERE lower("nameFull") = lower(?) AND coalesce(lower("mainMedia"), '') = lower(?)`, in.NameFull, strings.TrimSpace(in.MainMedia)); err == nil {
				for rows.Next() {
					var d int64
					rows.Scan(&d)
					dups = append(dups, d)
				}
				rows.Close()
			}
			_, err := tx.ExecContext(ctx, `INSERT INTO "Character" ("id", "nameFull", "nameFirst", "nameMiddle", "nameLast", "nameNative",
				"nameUserPreferred", "alternativeNames", "alternativeSpoiler", "description", "gender", "age", "bloodType", "siteUrl",
				"favourites", "botLikes", "rarity", "imageLarge", "imageMedium", "dobDay", "dobMonth", "dobYear", "mainMedia", "allMedia",
				"createdAt", "updatedAt") VALUES (`+strings.TrimSuffix(strings.Repeat("?, ", 26), ", ")+`)`,
				id, in.NameFull, text(in.NameFirst), text(in.NameMiddle), text(in.NameLast), text(in.NameNative), text(in.NameUserPreferred),
				jsonList(in.AlternativeNames), jsonList(in.AlternativeSpoiler), text(in.Description), text(in.Gender), text(in.Age),
				text(in.BloodType), text(in.SiteURL), in.Favourites, in.BotLikes, in.Rarity, text(in.ImageLarge), text(in.ImageMedium),
				num(in.DobDay), num(in.DobMonth), num(in.DobYear), text(in.MainMedia), jsonList(in.AllMedia), now, now)
			if err != nil {
				return storeErr(fmt.Sprintf("cannot add character %d", i), err)
			}
			c, _, err := readCharacter(ctx, tx, id)
			if err != nil {
				return err
			}
			res.Characters = append(res.Characters, viewOf(c))
			if len(dups) > 0 {
				res.PossibleDuplicates = append(res.PossibleDuplicates, Duplicate{Index: i, ID: id, Existing: dups})
			}
		}
		return nil
	})
	if err != nil {
		return AddCharactersResult{}, err
	}
	e.invalidateCatalog()
	return res, nil
}

// AddCustomCharacter adds one character (the add_custom_character operation).
func (e *Engine) AddCustomCharacter(ctx context.Context, in AddCharacterInput) (CharacterResult, error) {
	if err := in.validate(); err != nil { // field errors without a list position
		return CharacterResult{}, serrors.New(serrors.CodeInvalidInput, err.Error())
	}
	r, err := e.AddCharacters(ctx, []AddCharacterInput{in})
	if err != nil {
		return CharacterResult{}, err
	}
	res := CharacterResult{Status: StatusSuccess, Character: &r.Characters[0]}
	if len(r.PossibleDuplicates) > 0 {
		res.PossibleDuplicates = r.PossibleDuplicates[0].Existing
	}
	return res, nil
}
