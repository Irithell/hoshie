package engine

import (
	"context"
	"database/sql"
	"sort"
	"strings"
	"unicode/utf8"

	serrors "github.com/Irithell/hoshie/internal/errors"
	"github.com/Irithell/hoshie/internal/store"
)

// groupMembers returns the members of a group in storage order, the order the
// original reads them in (no index starts with groupId, so SQLite scans the table).
func groupMembers(ctx context.Context, q querier, groupID string) ([]store.Member, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+store.MemberColumns+` FROM "Member" WHERE "groupId" = ? ORDER BY "rowid"`, groupID)
	if err != nil {
		return nil, storeErr("cannot read members", err)
	}
	defer rows.Close()
	var out []store.Member
	for rows.Next() {
		m, err := store.ScanMember(rows)
		if err != nil {
			return nil, storeErr("cannot read members", err)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

type TopInput struct {
	GroupID string `json:"group_id"`
	Limit   int64  `json:"limit,omitempty"` // entries per ranking; 0 means 10
}

func (in *TopInput) validate() error {
	if err := requireGroup(in.GroupID); err != nil {
		return err
	}
	if in.Limit < 0 {
		return serrors.New(serrors.CodeInvalidInput, "limit must be 0 or more")
	}
	if in.Limit == 0 {
		in.Limit = 10
	}
	return nil
}

type MemberStat struct {
	UserID string `json:"user_id"`
	Value  int64  `json:"value"`
}

type CharacterStat struct {
	CharacterID int64  `json:"character_id"`
	NameFull    string `json:"name_full"`
	OwnerID     string `json:"owner_id"`
	Value       int64  `json:"value"`
}

type GroupStats struct {
	TotalMembers           int64 `json:"total_members"`
	TotalClaimedCharacters int64 `json:"total_claimed_characters"`
	TotalLumasLiquid       int64 `json:"total_lumas_liquid"`
	TotalLumasHarem        int64 `json:"total_lumas_harem"`
	TotalLumasCirculating  int64 `json:"total_lumas_circulating"`
	TotalKeys              int64 `json:"total_keys"`
	TotalScraps            int64 `json:"total_scraps"`
	TotalTowerFloors       int64 `json:"total_tower_floors"`
}

type StatsResult struct {
	Status         string          `json:"status"`
	GroupStats     GroupStats      `json:"group_stats"`
	TopLumas       []MemberStat    `json:"top_lumas"` // balance plus harem value
	TopHaremSize   []MemberStat    `json:"top_harem_size"`
	TopKeys        []MemberStat    `json:"top_keys"`
	TopTowerFloors []MemberStat    `json:"top_tower_floors"`
	MostValuable   []CharacterStat `json:"most_valuable"`
	MostKeys       []CharacterStat `json:"most_keys"`
}

// Stats summarises a group: totals, member rankings and the most valuable
// characters. Ties keep the original's order. A group nobody configured yet has
// empty stats (R4; the original answered ERROR).
func (e *Engine) Stats(ctx context.Context, in TopInput) (StatsResult, error) {
	if err := in.validate(); err != nil {
		return StatsResult{}, err
	}
	members, err := groupMembers(ctx, e.db, in.GroupID)
	if err != nil {
		return StatsResult{}, err
	}
	all, err := groupHarem(ctx, e.db, in.GroupID)
	if err != nil {
		return StatsResult{}, err
	}
	byMember := map[string][]ownedEntry{}
	for _, o := range all {
		byMember[o.h.MemberID] = append(byMember[o.h.MemberID], o)
	}

	res := StatsResult{Status: StatusSuccess}
	var lumas, size, keys, tower []MemberStat
	var valuable, keyed []CharacterStat
	gs := &res.GroupStats
	gs.TotalMembers = int64(len(members))
	for _, m := range members {
		gs.TotalLumasLiquid += m.Lumas
		gs.TotalScraps += m.LumaScraps
		gs.TotalTowerFloors += m.TowerFloors
		harem := byMember[m.ID]
		gs.TotalClaimedCharacters += int64(len(harem))
		var value, memberKeys int64
		for _, o := range harem {
			v := o.lumas()
			value += v
			memberKeys += o.h.Keys
			valuable = append(valuable, CharacterStat{o.c.ID, o.c.NameFull, m.UserID, v})
			if o.h.Keys > 0 {
				keyed = append(keyed, CharacterStat{o.c.ID, o.c.NameFull, m.UserID, o.h.Keys})
			}
		}
		gs.TotalKeys += memberKeys
		gs.TotalLumasHarem += value
		lumas = append(lumas, MemberStat{m.UserID, m.Lumas + value})
		size = append(size, MemberStat{m.UserID, int64(len(harem))})
		keys = append(keys, MemberStat{m.UserID, memberKeys})
		tower = append(tower, MemberStat{m.UserID, m.TowerFloors})
	}
	gs.TotalLumasCirculating = gs.TotalLumasLiquid + gs.TotalLumasHarem
	res.TopLumas, res.TopHaremSize = topMembers(lumas, in.Limit), topMembers(size, in.Limit)
	res.TopKeys, res.TopTowerFloors = topMembers(keys, in.Limit), topMembers(tower, in.Limit)
	res.MostValuable, res.MostKeys = topCharacters(valuable, in.Limit), topCharacters(keyed, in.Limit)
	return res, nil
}

func topMembers(s []MemberStat, limit int64) []MemberStat {
	sort.SliceStable(s, func(i, j int) bool { return s[i].Value > s[j].Value })
	return capped(s, limit)
}

func topCharacters(s []CharacterStat, limit int64) []CharacterStat {
	sort.SliceStable(s, func(i, j int) bool { return s[i].Value > s[j].Value })
	return capped(s, limit)
}

func capped[T any](s []T, limit int64) []T {
	if s == nil {
		return []T{}
	}
	return s[:min(int64(len(s)), limit)]
}

type RawMember struct {
	UserID         string `json:"user_id"`
	Lumas          int64  `json:"lumas"`
	LumaScraps     int64  `json:"luma_scraps"`
	TowerFloors    int64  `json:"tower_floors"`
	RollsAvailable int64  `json:"rolls_available"`
	NextRollReset  int64  `json:"next_roll_reset"`
	NextClaimReset int64  `json:"next_claim_reset"`
	NextDailyReset int64  `json:"next_daily_reset"`
	Badges         Badges `json:"badges"`
	HaremCount     int64  `json:"harem_count"`
	WishlistCount  int64  `json:"wishlist_count"`
}

type RawMembersResult struct {
	Status  string      `json:"status"`
	Members []RawMember `json:"members"`
}

// RawMembers dumps every member of the group, for bots that build their own
// views. Empty for a group nobody configured yet (R4).
func (e *Engine) RawMembers(ctx context.Context, in GroupInput) (RawMembersResult, error) {
	if err := requireGroup(in.GroupID); err != nil {
		return RawMembersResult{}, err
	}
	members, err := groupMembers(ctx, e.db, in.GroupID)
	if err != nil {
		return RawMembersResult{}, err
	}
	counts := func(table string) (map[string]int64, error) {
		rows, err := e.db.QueryContext(ctx, `SELECT t."memberId", count(*) FROM "`+table+`" t JOIN "Member" m ON m."id" = t."memberId"
			WHERE m."groupId" = ? GROUP BY t."memberId"`, in.GroupID)
		if err != nil {
			return nil, storeErr("cannot count "+table, err)
		}
		defer rows.Close()
		out := map[string]int64{}
		for rows.Next() {
			var id string
			var n int64
			if err := rows.Scan(&id, &n); err != nil {
				return nil, storeErr("cannot count "+table, err)
			}
			out[id] = n
		}
		return out, rows.Err()
	}
	harem, err := counts("Harem")
	if err != nil {
		return RawMembersResult{}, err
	}
	wishes, err := counts("Wishlist")
	if err != nil {
		return RawMembersResult{}, err
	}
	res := RawMembersResult{Status: StatusSuccess, Members: make([]RawMember, 0, len(members))}
	for _, m := range members {
		res.Members = append(res.Members, RawMember{
			UserID: m.UserID, Lumas: m.Lumas, LumaScraps: m.LumaScraps, TowerFloors: m.TowerFloors,
			RollsAvailable: m.RollsAvailable, NextRollReset: m.NextRollReset.Millis(), NextClaimReset: m.NextClaimReset.Millis(),
			NextDailyReset: m.NextDailyReset.Millis(), Badges: badgesOf(m), HaremCount: harem[m.ID], WishlistCount: wishes[m.ID],
		})
	}
	return res, nil
}

type RawHaremEntry struct {
	MemberID       string `json:"member_id"`
	UserID         string `json:"user_id"`
	CharacterID    int64  `json:"character_id"`
	Keys           int64  `json:"keys"`
	IsFavorite     bool   `json:"is_favorite"`
	HasCustomImage bool   `json:"has_custom_image"`
	HasAlias       bool   `json:"has_alias"`
	ClaimedAt      int64  `json:"claimed_at"`
	Rarity         string `json:"rarity"`
	BotLikes       int64  `json:"bot_likes"`
	Gender         string `json:"gender,omitempty"`
}

type RawHaremResult struct {
	Status string          `json:"status"`
	Harems []RawHaremEntry `json:"harems"`
}

// RawHarem dumps every claimed character of the group, by member and character.
func (e *Engine) RawHarem(ctx context.Context, in GroupInput) (RawHaremResult, error) {
	if err := requireGroup(in.GroupID); err != nil {
		return RawHaremResult{}, err
	}
	members, err := groupMembers(ctx, e.db, in.GroupID)
	if err != nil {
		return RawHaremResult{}, err
	}
	users := map[string]string{}
	for _, m := range members {
		users[m.ID] = m.UserID
	}
	all, err := groupHarem(ctx, e.db, in.GroupID)
	if err != nil {
		return RawHaremResult{}, err
	}
	res := RawHaremResult{Status: StatusSuccess, Harems: make([]RawHaremEntry, 0, len(all))}
	for _, o := range all {
		res.Harems = append(res.Harems, RawHaremEntry{
			MemberID: o.h.MemberID, UserID: users[o.h.MemberID], CharacterID: o.c.ID, Keys: o.h.Keys, IsFavorite: o.h.IsFavorite,
			HasCustomImage: o.h.CustomImage.Valid, HasAlias: o.h.Alias.Valid, ClaimedAt: o.h.ClaimedAt.Millis(),
			Rarity: o.c.Rarity, BotLikes: o.c.BotLikes, Gender: o.c.Gender.String,
		})
	}
	return res, nil
}

type WishlistMetric struct {
	CharacterID     int64    `json:"character_id"`
	LocalWishCount  int64    `json:"local_wish_count"`  // members of this group
	GlobalWishCount int64    `json:"global_wish_count"` // every group
	Members         []string `json:"members"`           // member ids of this group
}

type WishlistMetricsResult struct {
	Status  string           `json:"status"`
	Metrics []WishlistMetric `json:"metrics"`
}

// WishlistMetrics counts the wishes of each character wished in the group, here
// and in every group. Characters come in the order of their first wish, by
// member (storage order) and character, as in the original.
func (e *Engine) WishlistMetrics(ctx context.Context, in GroupInput) (WishlistMetricsResult, error) {
	if err := requireGroup(in.GroupID); err != nil {
		return WishlistMetricsResult{}, err
	}
	rows, err := e.db.QueryContext(ctx, `SELECT w."characterId", w."memberId",
			(SELECT count(*) FROM "Wishlist" g WHERE g."characterId" = w."characterId")
		FROM "Wishlist" w JOIN "Member" m ON m."id" = w."memberId" WHERE m."groupId" = ? ORDER BY m."rowid", w."characterId"`, in.GroupID)
	if err != nil {
		return WishlistMetricsResult{}, storeErr("cannot read wishlists", err)
	}
	defer rows.Close()
	res := WishlistMetricsResult{Status: StatusSuccess, Metrics: []WishlistMetric{}}
	index := map[int64]int{}
	for rows.Next() {
		var id, global int64
		var member string
		if err := rows.Scan(&id, &member, &global); err != nil {
			return res, storeErr("cannot read wishlists", err)
		}
		i, ok := index[id]
		if !ok {
			i = len(res.Metrics)
			index[id] = i
			res.Metrics = append(res.Metrics, WishlistMetric{CharacterID: id, GlobalWishCount: global})
		}
		res.Metrics[i].LocalWishCount++
		res.Metrics[i].Members = append(res.Metrics[i].Members, member)
	}
	return res, rows.Err()
}

type GroupSettings struct {
	RollsLimit      int64 `json:"rolls_limit"`
	RollResetTimer  int64 `json:"roll_reset_timer"`
	DailyTimer      int64 `json:"daily_timer"`
	ClaimTimer      int64 `json:"claim_timer"`
	SnipeTimer      int64 `json:"snipe_timer"`
	Gamemode        int64 `json:"gamemode"`
	LimroulWaifu    int64 `json:"limroul_waifu"`
	LimroulHusbando int64 `json:"limroul_husbando"`
	LimroulBoth     int64 `json:"limroul_both"`
}

// SeriesIndex groups series names by initial: A to Z, and Specials for the rest.
type SeriesIndex map[string][]string

type GroupStateResult struct {
	Status            string        `json:"status"`
	Settings          GroupSettings `json:"settings"`
	GeneralTotal      int64         `json:"general_total"` // series neither disabled nor anti-disabled
	DisabledTotal     int64         `json:"disabled_total"`
	AntiDisabledTotal int64         `json:"anti_disabled_total"`
	General           SeriesIndex   `json:"general"`
	Disabled          SeriesIndex   `json:"disabled"`
	AntiDisabled      SeriesIndex   `json:"anti_disabled"`
}

func newSeriesIndex() SeriesIndex {
	idx := SeriesIndex{"Specials": {}}
	for c := 'A'; c <= 'Z'; c++ {
		idx[string(c)] = []string{}
	}
	return idx
}

// add files a series under its initial, as the original: the first character,
// upper-cased, when it is A to Z.
func (idx SeriesIndex) add(series string) {
	r, _ := utf8.DecodeRuneInString(series)
	key := strings.ToUpper(string(r))
	if len(key) == 1 && key[0] >= 'A' && key[0] <= 'Z' {
		idx[key] = append(idx[key], series)
		return
	}
	idx["Specials"] = append(idx["Specials"], series)
}

// GroupState reports the group settings and every series of the catalog by
// initial, split into general, disabled and anti-disabled. A group nobody
// configured yet reports the defaults (R4; the original answered ERROR).
func (e *Engine) GroupState(ctx context.Context, in GroupInput) (GroupStateResult, error) {
	if err := requireGroup(in.GroupID); err != nil {
		return GroupStateResult{}, err
	}
	g, _, err := readGroup(ctx, e.db, in.GroupID)
	if err != nil {
		return GroupStateResult{}, err
	}
	res := GroupStateResult{Status: StatusSuccess,
		Settings: GroupSettings{g.RollsLimit, g.RollResetTimer, g.DailyTimer, g.ClaimTimer, g.SnipeTimer, g.Gamemode,
			g.LimroulWaifu, g.LimroulHusbando, g.LimroulBoth},
		General: newSeriesIndex(), Disabled: newSeriesIndex(), AntiDisabled: newSeriesIndex()}

	excluded := map[string]bool{}
	for _, r := range []struct {
		table string
		idx   SeriesIndex
		total *int64
	}{{"DisabledSeries", res.Disabled, &res.DisabledTotal}, {"AntiDisabled", res.AntiDisabled, &res.AntiDisabledTotal}} {
		// ordered by series: the original reads them through the (groupId, series) index
		rows, err := e.db.QueryContext(ctx, `SELECT "series" FROM "`+r.table+`" WHERE "groupId" = ? ORDER BY "series"`, in.GroupID)
		if err != nil {
			return res, storeErr("cannot read series rules", err)
		}
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				rows.Close()
				return res, storeErr("cannot read series rules", err)
			}
			r.idx.add(s)
			*r.total++
			excluded[strings.ToLower(s)] = true
		}
		rows.Close()
	}

	rows, err := e.db.QueryContext(ctx, `SELECT "mainMedia" FROM "Character" WHERE "mainMedia" IS NOT NULL GROUP BY "mainMedia" ORDER BY min("rowid")`)
	if err != nil {
		return res, storeErr("cannot read series", err)
	}
	defer rows.Close()
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return res, storeErr("cannot read series", err)
		}
		if !excluded[strings.ToLower(s)] {
			res.General.add(s)
			res.GeneralTotal++
		}
	}
	return res, rows.Err()
}

type TopHarem struct {
	UserID         string `json:"user_id"`
	GlobalName     string `json:"global_name,omitempty"`
	HaremSize      int64  `json:"harem_size"`
	TotalLumaValue int64  `json:"total_luma_value"`
}

type TopHaremsResult struct {
	Status string     `json:"status"`
	Harems []TopHarem `json:"harems"`
}

// TopHarems ranks the members of the group with characters by the total value
// of their harems (with keys), ties by user id.
func (e *Engine) TopHarems(ctx context.Context, in TopInput) (TopHaremsResult, error) {
	if err := in.validate(); err != nil {
		return TopHaremsResult{}, err
	}
	rows, err := e.db.QueryContext(ctx, `SELECT m."userId", u."globalName", c."rarity", c."favourites", c."botLikes", h."keys"
		FROM "Harem" h JOIN "Member" m ON m."id" = h."memberId" JOIN "Character" c ON c."id" = h."characterId"
		LEFT JOIN "User" u ON u."id" = m."userId" WHERE m."groupId" = ? ORDER BY m."userId"`, in.GroupID)
	if err != nil {
		return TopHaremsResult{}, storeErr("cannot read harems", err)
	}
	defer rows.Close()
	var out []TopHarem
	for rows.Next() {
		var user, rarity string
		var name sql.NullString
		var fav, likes, keys int64
		if err := rows.Scan(&user, &name, &rarity, &fav, &likes, &keys); err != nil {
			return TopHaremsResult{}, storeErr("cannot read harems", err)
		}
		if len(out) == 0 || out[len(out)-1].UserID != user {
			out = append(out, TopHarem{UserID: user, GlobalName: name.String})
		}
		t := &out[len(out)-1]
		t.HaremSize++
		t.TotalLumaValue += Lumas(rarity, fav, likes, keys)
	}
	if err := rows.Err(); err != nil {
		return TopHaremsResult{}, storeErr("cannot read harems", err)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].TotalLumaValue > out[j].TotalLumaValue })
	return TopHaremsResult{Status: StatusSuccess, Harems: capped(out, in.Limit)}, nil
}
