package engine

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	serrors "github.com/Irithell/hoshie/internal/errors"
	"github.com/Irithell/hoshie/internal/store"
)

// Range bounds a numeric filter; a nil end is open.
type Range struct {
	Min *int64 `json:"min,omitempty"`
	Max *int64 `json:"max,omitempty"`
}

type SearchFilters struct {
	NameFull   string `json:"name_full,omitempty"`  // contains, ignoring ASCII case
	MainMedia  string `json:"main_media,omitempty"` // contains, ignoring ASCII case
	Gender     string `json:"gender,omitempty"`     // equal, ignoring case
	Rarity     string `json:"rarity,omitempty"`     // equal, ignoring case
	ID         *Range `json:"id,omitempty"`
	Favourites *Range `json:"favourites,omitempty"`
	BotLikes   *Range `json:"bot_likes,omitempty"`
	Lumas      *Range `json:"lumas,omitempty"`   // value with no keys
	Unowned    bool   `json:"unowned,omitempty"` // nobody in the group has it
}

type SearchInput struct {
	GroupID        string        `json:"group_id"`
	Query          string        `json:"query,omitempty"` // in the name or the main media
	Filters        SearchFilters `json:"filters"`
	OrderBy        string        `json:"order_by,omitempty"`        // favourites (default), bot_likes, id or lumas
	OrderDirection string        `json:"order_direction,omitempty"` // desc (default) or asc
	Page           int64         `json:"page,omitempty"`            // from 1
	PageSize       int64         `json:"page_size,omitempty"`       // 1 to 100; default 15
}

// lumasSQL is the no-key lumas value in SQL, identical to Lumas with 0 keys
// (checked against the whole catalog in hoshie-dev).
const lumasSQL = `max(10, CASE c."rarity" WHEN 'Mythic' THEN 500 WHEN 'Legendary' THEN 350 WHEN 'Epic' THEN 150
	WHEN 'Rare' THEN 50 ELSE 10 END + CAST((c."favourites" * 0.1) AS INTEGER) + (c."botLikes" * 10))`

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func contains(s string) string { return "%" + likeEscaper.Replace(s) + "%" }

// where builds the condition and arguments of a search. Text matches use LIKE,
// which ignores case for ASCII only, like the original (Prisma contains on
// SQLite); wildcards in the text are matched literally.
func (in SearchInput) where() (string, []any) {
	var conds []string
	var args []any
	if q := strings.TrimSpace(in.Query); q != "" {
		conds = append(conds, `(c."nameFull" LIKE ? ESCAPE '\' OR c."mainMedia" LIKE ? ESCAPE '\')`)
		args = append(args, contains(q), contains(q))
	}
	f := in.Filters
	if f.NameFull != "" {
		conds, args = append(conds, `c."nameFull" LIKE ? ESCAPE '\'`), append(args, contains(f.NameFull))
	}
	if f.MainMedia != "" {
		conds, args = append(conds, `c."mainMedia" LIKE ? ESCAPE '\'`), append(args, contains(f.MainMedia))
	}
	if f.Gender != "" {
		conds, args = append(conds, `lower(c."gender") = lower(?)`), append(args, f.Gender)
	}
	if f.Rarity != "" {
		conds, args = append(conds, `lower(c."rarity") = lower(?)`), append(args, f.Rarity)
	}
	for _, r := range []struct {
		expr string
		rng  *Range
	}{{`c."id"`, f.ID}, {`c."favourites"`, f.Favourites}, {`c."botLikes"`, f.BotLikes}, {lumasSQL, f.Lumas}} {
		if r.rng == nil {
			continue
		}
		if r.rng.Min != nil {
			conds, args = append(conds, r.expr+` >= ?`), append(args, *r.rng.Min)
		}
		if r.rng.Max != nil {
			conds, args = append(conds, r.expr+` <= ?`), append(args, *r.rng.Max)
		}
	}
	if f.Unowned {
		conds = append(conds, `NOT EXISTS (SELECT 1 FROM "Harem" h JOIN "Member" m ON m."id" = h."memberId"
			WHERE h."characterId" = c."id" AND m."groupId" = ?)`)
		args = append(args, in.GroupID)
	}
	if len(conds) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

// CharacterDetail is a character with every catalog field.
type CharacterDetail struct {
	CharacterView
	Description      string `json:"description,omitempty"`
	Age              string `json:"age,omitempty"`
	BloodType        string `json:"blood_type,omitempty"`
	SiteURL          string `json:"site_url,omitempty"`
	ImageMedium      string `json:"image_medium,omitempty"`
	AlternativeNames string `json:"alternative_names,omitempty"`
	AllMedia         string `json:"all_media,omitempty"`
	DobDay           int64  `json:"dob_day,omitempty"`
	DobMonth         int64  `json:"dob_month,omitempty"`
	DobYear          int64  `json:"dob_year,omitempty"`
	CreatedAt        int64  `json:"created_at,omitempty"` // ms; bots show it as the date of a character nobody owns
}

func detailOf(c store.Character) CharacterDetail {
	return CharacterDetail{CharacterView: viewOf(c), Description: c.Description.String, Age: c.Age.String,
		BloodType: c.BloodType.String, SiteURL: c.SiteURL.String, ImageMedium: c.ImageMedium.String,
		AlternativeNames: c.AlternativeNames.String, AllMedia: c.AllMedia.String,
		DobDay: c.DobDay.Int64, DobMonth: c.DobMonth.Int64, DobYear: c.DobYear.Int64,
		CreatedAt: c.CreatedAt.Millis()}
}

type SearchResult struct {
	Status    string           `json:"status"`
	Character *CharacterDetail `json:"character,omitempty"`
	OwnerID   string           `json:"owner_id,omitempty"` // who has it in the group
}

// Search returns the first character (lowest id, as the original) matching the
// query and filters, with its owner in the group. Unlike the original, the
// lumas and unowned filters apply here too (it ignored them; problem 17). The card is not rendered
// here: it comes from hoshie card, as for rolls.
func (e *Engine) Search(ctx context.Context, in SearchInput) (SearchResult, error) {
	if err := requireGroup(in.GroupID); err != nil {
		return SearchResult{}, err
	}
	where, args := in.where()
	c, err := store.ScanCharacter(e.db.QueryRowContext(ctx, `SELECT `+prefixed("c", store.CharacterColumns)+` FROM "Character" c`+where+` ORDER BY c."id" LIMIT 1`, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return SearchResult{Status: StatusNotFound}, nil
	}
	if err != nil {
		return SearchResult{}, storeErr("cannot search", err)
	}
	_, owner, _, err := groupOwner(ctx, e.db, in.GroupID, c.ID)
	if err != nil {
		return SearchResult{}, err
	}
	d := detailOf(c)
	return SearchResult{Status: StatusSuccess, Character: &d, OwnerID: owner}, nil
}

type SearchListResult struct {
	Status      string          `json:"status"`
	Characters  []CharacterView `json:"characters"`
	TotalCount  int64           `json:"total_count"`
	TotalPages  int64           `json:"total_pages"`
	CurrentPage int64           `json:"current_page"`
}

var searchOrder = map[string]string{"": `c."favourites"`, "favourites": `c."favourites"`, "likes": `c."favourites"`,
	"bot_likes": `c."botLikes"`, "botlikes": `c."botLikes"`, "id": `c."id"`, "lumas": lumasSQL}

// SearchList pages through the characters matching the query and filters. No
// match is NOT_FOUND, as in the original.
func (e *Engine) SearchList(ctx context.Context, in SearchInput) (SearchListResult, error) {
	if err := requireGroup(in.GroupID); err != nil {
		return SearchListResult{}, err
	}
	if in.Page == 0 {
		in.Page = 1
	}
	if in.PageSize == 0 {
		in.PageSize = 15
	}
	order, ok := searchOrder[strings.ToLower(in.OrderBy)]
	dir := strings.ToLower(in.OrderDirection)
	switch {
	case in.Page < 0:
		return SearchListResult{}, serrors.New(serrors.CodeInvalidInput, "page must be 1 or more")
	case in.PageSize < 0 || in.PageSize > 100:
		return SearchListResult{}, serrors.New(serrors.CodeInvalidInput, "page_size must be 1 to 100")
	case !ok:
		return SearchListResult{}, serrors.New(serrors.CodeInvalidInput, "order_by must be favourites, bot_likes, id or lumas")
	case dir != "" && dir != "asc" && dir != "desc":
		return SearchListResult{}, serrors.New(serrors.CodeInvalidInput, "order_direction must be asc or desc")
	}
	if dir == "" {
		dir = "desc"
	}
	where, args := in.where()
	var total int64
	if err := e.db.QueryRowContext(ctx, `SELECT count(*) FROM "Character" c`+where, args...).Scan(&total); err != nil {
		return SearchListResult{}, storeErr("cannot search", err)
	}
	rows, err := e.db.QueryContext(ctx, `SELECT `+prefixed("c", store.CharacterColumns)+` FROM "Character" c`+where+
		` ORDER BY `+order+` `+dir+`, c."id" LIMIT ? OFFSET ?`, append(args, in.PageSize, (in.Page-1)*in.PageSize)...)
	if err != nil {
		return SearchListResult{}, storeErr("cannot search", err)
	}
	defer rows.Close()
	res := SearchListResult{Status: StatusSuccess, Characters: []CharacterView{}, TotalCount: total,
		TotalPages: (total + in.PageSize - 1) / in.PageSize, CurrentPage: in.Page}
	for rows.Next() {
		c, err := store.ScanCharacter(rows)
		if err != nil {
			return SearchListResult{}, storeErr("cannot search", err)
		}
		res.Characters = append(res.Characters, viewOf(c))
	}
	if err := rows.Err(); err != nil {
		return SearchListResult{}, storeErr("cannot search", err)
	}
	if len(res.Characters) == 0 {
		res.Status = StatusNotFound
	}
	return res, nil
}
