package engine

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"

	serrors "github.com/Irithell/hoshie/internal/errors"
	"github.com/Irithell/hoshie/internal/store"
)

const haremPageSize = 15

// ownedEntry is a harem entry with its character.
type ownedEntry struct {
	h store.Harem
	c store.Character
}

func (o ownedEntry) lumas() int64 {
	return Lumas(o.c.Rarity, o.c.Favourites, o.c.BotLikes, o.h.Keys)
}

// readHarem returns the member's harem by character id: the order the original
// gets from Prisma (which reads through the memberId+characterId unique index),
// kept by ties when sorting and by the name search.
func readHarem(ctx context.Context, q querier, memberID string) ([]ownedEntry, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+prefixed("h", store.HaremColumns)+`, `+prefixed("c", store.CharacterColumns)+`
		FROM "Harem" h JOIN "Character" c ON c."id" = h."characterId" WHERE h."memberId" = ? ORDER BY h."characterId"`, memberID)
	if err != nil {
		return nil, storeErr("cannot read harem", err)
	}
	defer rows.Close()
	var out []ownedEntry
	for rows.Next() {
		var o ownedEntry
		if err := rows.Scan(append(o.h.Dest(), o.c.Dest()...)...); err != nil {
			return nil, storeErr("cannot read harem", err)
		}
		out = append(out, o)
	}
	if err := rows.Err(); err != nil {
		return nil, storeErr("cannot read harem", err)
	}
	return out, nil
}

// readOwned returns one entry of the member's harem.
func readOwned(ctx context.Context, q querier, memberID string, characterID int64) (ownedEntry, bool, error) {
	var o ownedEntry
	err := q.QueryRowContext(ctx, `SELECT `+prefixed("h", store.HaremColumns)+`, `+prefixed("c", store.CharacterColumns)+`
		FROM "Harem" h JOIN "Character" c ON c."id" = h."characterId" WHERE h."memberId" = ? AND h."characterId" = ?`,
		memberID, characterID).Scan(append(o.h.Dest(), o.c.Dest()...)...)
	if errors.Is(err, sql.ErrNoRows) {
		return o, false, nil
	}
	if err != nil {
		return o, false, storeErr("cannot read harem", err)
	}
	return o, true, nil
}

// memberID returns the id of an existing member; ok is false when the player
// never played in the group.
func memberID(ctx context.Context, q querier, userID, groupID string) (string, bool, error) {
	var id string
	err := q.QueryRowContext(ctx, `SELECT "id" FROM "Member" WHERE "userId" = ? AND "groupId" = ?`, userID, groupID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, storeErr("cannot read member", err)
	}
	return id, true, nil
}

type HaremInput struct {
	UserGroup
	Page   int64  `json:"page,omitempty"`    // from 1; 0 means 1
	Gender string `json:"gender,omitempty"`  // w, h, or empty for both
	SortBy string `json:"sort_by,omitempty"` // date (default), lumas or keys
}

// HaremCharacter is a character as the owner has it.
type HaremCharacter struct {
	CharacterView
	Keys        int64  `json:"keys"`
	IsFavorite  bool   `json:"is_favorite"`
	CustomImage string `json:"custom_image,omitempty"`
	Alias       string `json:"alias,omitempty"`
	ClaimedAt   int64  `json:"claimed_at"`
	LumaValue   int64  `json:"luma_value"` // with the keys
}

type HaremResult struct {
	Status          string           `json:"status"`
	Characters      []HaremCharacter `json:"characters"`
	TotalPages      int64            `json:"total_pages"`
	CurrentPage     int64            `json:"current_page"`
	TotalCharacters int64            `json:"total_characters"`
	LumasTotal      int64            `json:"lumas_total"`
}

// Harem lists the member's characters, 15 per page, optionally filtered by
// gender and sorted by claim date (newest first), lumas value or keys. A player
// who never played has an empty harem (R2).
func (e *Engine) Harem(ctx context.Context, in HaremInput) (HaremResult, error) {
	if err := requireIDs(in.UserID, in.GroupID); err != nil {
		return HaremResult{}, err
	}
	if in.Page == 0 {
		in.Page = 1
	}
	if in.Page < 0 {
		return HaremResult{}, serrors.New(serrors.CodeInvalidInput, "page must be 1 or more")
	}
	gender := map[string]string{"": "", "w": "female", "h": "male"}
	want, okGender := gender[strings.ToLower(in.Gender)]
	if !okGender {
		return HaremResult{}, serrors.New(serrors.CodeInvalidInput, "gender must be w or h")
	}
	sortBy := strings.ToLower(in.SortBy)
	if sortBy != "" && sortBy != "date" && sortBy != "lumas" && sortBy != "keys" {
		return HaremResult{}, serrors.New(serrors.CodeInvalidInput, "sort_by must be date, lumas or keys")
	}

	res := HaremResult{Status: StatusSuccess, Characters: []HaremCharacter{}, CurrentPage: in.Page}
	id, exists, err := memberID(ctx, e.db, in.UserID, in.GroupID)
	if err != nil || !exists {
		return res, err
	}
	all, err := readHarem(ctx, e.db, id)
	if err != nil {
		return res, err
	}
	entries := all[:0:0]
	for _, o := range all {
		if want == "" || strings.ToLower(o.c.Gender.String) == want {
			entries = append(entries, o)
		}
	}
	switch sortBy {
	case "lumas":
		sort.SliceStable(entries, func(i, j int) bool { return entries[i].lumas() > entries[j].lumas() })
	case "keys":
		sort.SliceStable(entries, func(i, j int) bool { return entries[i].h.Keys > entries[j].h.Keys })
	default:
		sort.SliceStable(entries, func(i, j int) bool { return entries[i].h.ClaimedAt.After(entries[j].h.ClaimedAt.Time) })
	}

	res.TotalCharacters = int64(len(entries))
	res.TotalPages = (res.TotalCharacters + haremPageSize - 1) / haremPageSize
	for _, o := range entries {
		res.LumasTotal += o.lumas()
	}
	start := (in.Page - 1) * haremPageSize
	for i := start; i < start+haremPageSize && i < res.TotalCharacters; i++ {
		o := entries[i]
		res.Characters = append(res.Characters, HaremCharacter{
			CharacterView: viewOf(o.c), Keys: o.h.Keys, IsFavorite: o.h.IsFavorite,
			CustomImage: o.h.CustomImage.String, Alias: o.h.Alias.String,
			ClaimedAt: o.h.ClaimedAt.Millis(), LumaValue: o.lumas(),
		})
	}
	return res, nil
}

type SetFavoriteInput struct {
	UserGroup
	CharacterID int64  `json:"character_id,omitempty"`
	Name        string `json:"name,omitempty"` // used when character_id is not given
}

type CharacterResult struct {
	Status             string         `json:"status"`
	Character          *CharacterView `json:"character,omitempty"`
	PossibleDuplicates []int64        `json:"possible_duplicates,omitempty"` // add_custom_character: same name and main series
}

// SetFavorite makes one harem character the member's favourite (the first marry
// of the profile). The character is chosen by id; by name, an exact match of the
// name or alias wins, otherwise the first one containing the text, as in the
// original. Not owning it is NOT_FOUND (R3).
func (e *Engine) SetFavorite(ctx context.Context, in SetFavoriteInput) (CharacterResult, error) {
	if err := requireIDs(in.UserID, in.GroupID); err != nil {
		return CharacterResult{}, err
	}
	query := strings.ToLower(strings.TrimSpace(in.Name))
	if in.CharacterID == 0 && query == "" {
		return CharacterResult{}, serrors.New(serrors.CodeInvalidInput, "character_id or name is required")
	}
	var res CharacterResult
	err := e.tx(ctx, func(tx *sql.Tx) error {
		id, exists, err := memberID(ctx, tx, in.UserID, in.GroupID)
		if err != nil {
			return err
		}
		res.Status = StatusNotFound
		if !exists {
			return nil
		}
		var target *ownedEntry
		if in.CharacterID != 0 {
			o, ok, err := readOwned(ctx, tx, id, in.CharacterID)
			if err != nil || !ok {
				return err
			}
			target = &o
		} else {
			harem, err := readHarem(ctx, tx, id)
			if err != nil {
				return err
			}
			target = matchByName(harem, query)
		}
		if target == nil {
			return nil
		}
		if _, err := tx.ExecContext(ctx, `UPDATE "Harem" SET "isFavorite" = ("id" = ?) WHERE "memberId" = ? AND ("isFavorite" OR "id" = ?)`,
			target.h.ID, id, target.h.ID); err != nil {
			return storeErr("cannot set favourite", err)
		}
		view := viewOf(target.c)
		res = CharacterResult{Status: StatusSuccess, Character: &view}
		return nil
	})
	return res, err
}

// matchByName finds query (lower-case) among the names and aliases of harem.
func matchByName(harem []ownedEntry, query string) *ownedEntry {
	for i, o := range harem {
		if strings.ToLower(o.c.NameFull) == query || strings.ToLower(o.h.Alias.String) == query {
			return &harem[i]
		}
	}
	for i, o := range harem {
		if strings.Contains(strings.ToLower(o.c.NameFull), query) ||
			(o.h.Alias.Valid && o.h.Alias.String != "" && strings.Contains(strings.ToLower(o.h.Alias.String), query)) {
			return &harem[i]
		}
	}
	return nil
}

type CustomImageInput struct {
	UserGroup
	CharacterID int64  `json:"character_id"`
	ImageURL    string `json:"image_url"` // empty removes the custom image
}

type AliasInput struct {
	UserGroup
	CharacterID int64  `json:"character_id"`
	Alias       string `json:"alias"` // empty removes the alias
}

// SetCustomImage changes the image the card of an owned character uses.
func (e *Engine) SetCustomImage(ctx context.Context, in CustomImageInput) (StatusResult, error) {
	return e.setHaremText(ctx, in.UserGroup, in.CharacterID, "customImage", in.ImageURL)
}

// SetAlias changes the name an owned character is shown with.
func (e *Engine) SetAlias(ctx context.Context, in AliasInput) (StatusResult, error) {
	return e.setHaremText(ctx, in.UserGroup, in.CharacterID, "alias", in.Alias)
}

// setHaremText sets a text column of an owned character; not owning it (or
// never having played) is NOT_FOUND (R3).
func (e *Engine) setHaremText(ctx context.Context, ug UserGroup, characterID int64, column, value string) (StatusResult, error) {
	if err := requireIDs(ug.UserID, ug.GroupID); err != nil {
		return StatusResult{}, err
	}
	if characterID == 0 {
		return StatusResult{}, serrors.New(serrors.CodeInvalidInput, "character_id is required")
	}
	v := sql.NullString{String: strings.TrimSpace(value), Valid: strings.TrimSpace(value) != ""}
	res := StatusResult{Status: StatusNotFound}
	err := e.tx(ctx, func(tx *sql.Tx) error {
		r, err := tx.ExecContext(ctx, `UPDATE "Harem" SET "`+column+`" = ? WHERE "characterId" = ? AND "memberId" =
			(SELECT "id" FROM "Member" WHERE "userId" = ? AND "groupId" = ?)`, v, characterID, ug.UserID, ug.GroupID)
		if err != nil {
			return storeErr("cannot update harem", err)
		}
		if n, _ := r.RowsAffected(); n == 1 {
			res.Status = StatusSuccess
		}
		return nil
	})
	return res, err
}
