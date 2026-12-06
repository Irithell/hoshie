package engine

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"

	serrors "github.com/Irithell/hoshie/internal/errors"
)

// placeholderImage matches Anilist's "no image" picture (…/default.jpg).
const placeholderImage = `c."imageLarge" LIKE '%/default.%'`

type NameCount struct {
	Name  string `json:"name"`
	Count int64  `json:"count"`
}

type DuplicateGroup struct {
	NameFull  string  `json:"name_full"`
	MainMedia string  `json:"main_media"`
	IDs       []int64 `json:"ids"`
}

type CatalogStatsResult struct {
	Status     string           `json:"status"`
	Characters int64            `json:"characters"`
	Custom     int64            `json:"custom"` // id >= 1,000,000
	Pools      map[string]int64 `json:"pools"`  // wa, ha, m
	Rarity     map[string]int64 `json:"rarity"`
	Gender     map[string]int64 `json:"gender"` // female, male, other, none
	TopSeries  []NameCount      `json:"top_series"`
	Images     struct {
		None        int64       `json:"none"`
		Placeholder int64       `json:"placeholder"`
		Hosts       []NameCount `json:"hosts"`
	} `json:"images"`
	Duplicates struct {
		Groups     int64            `json:"groups"`     // same name and main series
		Characters int64            `json:"characters"` // in those groups
		Largest    []DuplicateGroup `json:"largest"`
	} `json:"duplicates"`
	Favourites struct {
		Zero int64 `json:"zero"`
		Min  int64 `json:"min"`
		Max  int64 `json:"max"`
	} `json:"favourites"`
}

// CatalogStats summarises the characters matching filters: pools, rarity,
// gender, the biggest series, images (missing, placeholder, hosts), probable
// duplicates and favourites. Read only.
func (e *Engine) CatalogStats(ctx context.Context, filters SearchFilters, top int) (CatalogStatsResult, error) {
	if filters.Unowned {
		return CatalogStatsResult{}, serrors.New(serrors.CodeInvalidInput, "unowned depends on a group and cannot select catalog stats")
	}
	if top <= 0 {
		top = 20
	}
	where, args := SearchInput{Filters: filters}.where()
	and := " WHERE "
	if where != "" {
		and = where + " AND "
	}
	res := CatalogStatsResult{Status: StatusSuccess, Pools: map[string]int64{}, Rarity: map[string]int64{},
		TopSeries: []NameCount{}}
	fail := func(err error) (CatalogStatsResult, error) {
		return CatalogStatsResult{}, storeErr("cannot read the catalog", err)
	}

	var minFav, maxFav sql.NullInt64
	var female, male, other, none int64
	err := e.db.QueryRowContext(ctx, `SELECT count(*),
		count(*) FILTER (WHERE c."id" >= `+strconv.Itoa(firstCustomID)+`),
		count(*) FILTER (WHERE lower(c."gender") = 'female'),
		count(*) FILTER (WHERE lower(c."gender") = 'male'),
		count(*) FILTER (WHERE c."gender" IS NOT NULL AND c."gender" <> '' AND lower(c."gender") NOT IN ('female', 'male')),
		count(*) FILTER (WHERE c."gender" IS NULL OR c."gender" = ''),
		count(*) FILTER (WHERE c."imageLarge" IS NULL OR c."imageLarge" = ''),
		count(*) FILTER (WHERE `+placeholderImage+`),
		count(*) FILTER (WHERE c."favourites" = 0), min(c."favourites"), max(c."favourites")
		FROM "Character" c`+where, args...).Scan(&res.Characters, &res.Custom, &female, &male, &other, &none,
		&res.Images.None, &res.Images.Placeholder, &res.Favourites.Zero, &minFav, &maxFav)
	if err != nil {
		return fail(err)
	}
	res.Gender = map[string]int64{"female": female, "male": male, "other": other, "none": none}
	res.Favourites.Min, res.Favourites.Max = minFav.Int64, maxFav.Int64
	res.Pools = map[string]int64{"wa": res.Gender["female"], "ha": res.Gender["male"], "m": res.Characters}

	counts := func(query string, into func(name string, n int64)) error {
		rows, err := e.db.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var name sql.NullString
			var n int64
			if err := rows.Scan(&name, &n); err != nil {
				return err
			}
			into(name.String, n)
		}
		return rows.Err()
	}
	if err := counts(`SELECT c."rarity", count(*) FROM "Character" c`+where+` GROUP BY 1`, func(k string, n int64) { res.Rarity[k] = n }); err != nil {
		return fail(err)
	}
	if err := counts(`SELECT c."mainMedia", count(*) FROM "Character" c`+where+` GROUP BY 1 ORDER BY 2 DESC, 1 LIMIT `+strconv.Itoa(top),
		func(k string, n int64) { res.TopSeries = append(res.TopSeries, NameCount{k, n}) }); err != nil {
		return fail(err)
	}
	res.Images.Hosts = []NameCount{}
	if err := counts(`SELECT CASE WHEN c."imageLarge" LIKE 'http%://%' THEN substr(c."imageLarge", 1, instr(substr(c."imageLarge", 9), '/') + 7)
		ELSE '(local path)' END, count(*) FROM "Character" c`+and+`c."imageLarge" <> '' GROUP BY 1 ORDER BY 2 DESC`,
		func(k string, n int64) { res.Images.Hosts = append(res.Images.Hosts, NameCount{k, n}) }); err != nil {
		return fail(err)
	}

	res.Duplicates.Largest = []DuplicateGroup{}
	dupWhere := `FROM "Character" c` + where + ` GROUP BY lower(c."nameFull"), lower(coalesce(c."mainMedia", '')) HAVING count(*) > 1`
	if err := e.db.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(n), 0) FROM (SELECT count(*) n `+dupWhere+`)`, args...).
		Scan(&res.Duplicates.Groups, &res.Duplicates.Characters); err != nil {
		return fail(err)
	}
	rows, err := e.db.QueryContext(ctx, `SELECT min(c."nameFull"), coalesce(min(c."mainMedia"), ''), json_group_array(c."id") `+dupWhere+
		` ORDER BY count(*) DESC, min(c."nameFull") LIMIT 10`, args...)
	if err != nil {
		return fail(err)
	}
	defer rows.Close()
	for rows.Next() {
		var g DuplicateGroup
		var ids string
		if err := rows.Scan(&g.NameFull, &g.MainMedia, &ids); err != nil {
			return fail(err)
		}
		json.Unmarshal([]byte(ids), &g.IDs)
		res.Duplicates.Largest = append(res.Duplicates.Largest, g)
	}
	return res, rows.Err()
}

// ImageTarget is one character image to check.
type ImageTarget struct {
	ID       int64  `json:"id"`
	NameFull string `json:"name_full"`
	URL      string `json:"url"`
}

// ImageTargets returns the images of the characters matching filters: a
// random sample of n, or all of them (by id) when n <= 0.
func (e *Engine) ImageTargets(ctx context.Context, filters SearchFilters, n int) ([]ImageTarget, error) {
	if filters.Unowned {
		return nil, serrors.New(serrors.CodeInvalidInput, "unowned depends on a group and cannot select images")
	}
	where, args := SearchInput{Filters: filters}.where()
	and := " WHERE "
	if where != "" {
		and = where + " AND "
	}
	order := ` ORDER BY c."id"`
	if n > 0 {
		order = ` ORDER BY random() LIMIT ` + strconv.Itoa(n)
	}
	rows, err := e.db.QueryContext(ctx, `SELECT c."id", c."nameFull", c."imageLarge" FROM "Character" c`+and+`c."imageLarge" <> ''`+order, args...)
	if err != nil {
		return nil, storeErr("cannot read the catalog", err)
	}
	defer rows.Close()
	out := []ImageTarget{}
	for rows.Next() {
		var t ImageTarget
		if err := rows.Scan(&t.ID, &t.NameFull, &t.URL); err != nil {
			return nil, storeErr("cannot read the catalog", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
