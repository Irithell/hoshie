package store

import (
	"context"
	"database/sql"
	"fmt"

	serrors "github.com/Irithell/hoshie/internal/errors"
)

// The types below mirror the Prisma models column by column. Responses define
// their own shapes; these types are only the rows.

type Character struct {
	ID                 int64
	Description        sql.NullString
	Gender             sql.NullString
	Age                sql.NullString
	BloodType          sql.NullString
	SiteURL            sql.NullString
	Favourites         int64
	BotLikes           int64
	Rarity             string
	ImageLarge         sql.NullString
	ImageMedium        sql.NullString
	NameFirst          sql.NullString
	NameMiddle         sql.NullString
	NameLast           sql.NullString
	NameFull           string
	NameNative         sql.NullString
	NameUserPreferred  sql.NullString
	AlternativeNames   sql.NullString
	AlternativeSpoiler sql.NullString
	DobDay             sql.NullInt64
	DobMonth           sql.NullInt64
	DobYear            sql.NullInt64
	MainMedia          sql.NullString
	AllMedia           sql.NullString
	CreatedAt          Time
	UpdatedAt          Time
}

// CharacterColumns is the column list matching [ScanCharacter], for SELECT statements.
const CharacterColumns = `"id", "description", "gender", "age", "bloodType", "siteUrl", "favourites", "botLikes",
	"rarity", "imageLarge", "imageMedium", "nameFirst", "nameMiddle", "nameLast", "nameFull", "nameNative",
	"nameUserPreferred", "alternativeNames", "alternativeSpoiler", "dobDay", "dobMonth", "dobYear",
	"mainMedia", "allMedia", "createdAt", "updatedAt"`

// ScanCharacter reads a row selected with [CharacterColumns].
func ScanCharacter(row interface{ Scan(...any) error }) (Character, error) {
	var c Character
	err := row.Scan(c.Dest()...)
	return c, err
}

// Dest returns the scan destinations in [CharacterColumns] order, for rows that
// join the character with other tables.
func (c *Character) Dest() []any {
	return []any{&c.ID, &c.Description, &c.Gender, &c.Age, &c.BloodType, &c.SiteURL, &c.Favourites, &c.BotLikes,
		&c.Rarity, &c.ImageLarge, &c.ImageMedium, &c.NameFirst, &c.NameMiddle, &c.NameLast, &c.NameFull, &c.NameNative,
		&c.NameUserPreferred, &c.AlternativeNames, &c.AlternativeSpoiler, &c.DobDay, &c.DobMonth, &c.DobYear,
		&c.MainMedia, &c.AllMedia, &c.CreatedAt, &c.UpdatedAt}
}

type User struct {
	ID         string
	GlobalName sql.NullString
	CreatedAt  Time
}

const UserColumns = `"id", "globalName", "createdAt"`

func ScanUser(row interface{ Scan(...any) error }) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.GlobalName, &u.CreatedAt)
	return u, err
}

type Group struct {
	ID              string
	Name            sql.NullString
	RollsLimit      int64
	RollResetTimer  int64 // minutes
	DailyTimer      int64 // hours
	ClaimTimer      int64 // minutes
	SnipeTimer      int64 // seconds
	Gamemode        int64
	LimroulWaifu    int64
	LimroulHusbando int64
	LimroulBoth     int64
	CreatedAt       Time
}

const GroupColumns = `"id", "name", "rollsLimit", "rollResetTimer", "dailyTimer", "claimTimer", "snipeTimer",
	"gamemode", "limroulWaifu", "limroulHusbando", "limroulBoth", "createdAt"`

func ScanGroup(row interface{ Scan(...any) error }) (Group, error) {
	var g Group
	err := row.Scan(&g.ID, &g.Name, &g.RollsLimit, &g.RollResetTimer, &g.DailyTimer, &g.ClaimTimer, &g.SnipeTimer,
		&g.Gamemode, &g.LimroulWaifu, &g.LimroulHusbando, &g.LimroulBoth, &g.CreatedAt)
	return g, err
}

type Member struct {
	ID             string
	UserID         string
	GroupID        string
	Lumas          int64
	LumaScraps     int64
	TowerFloors    int64
	BadgeBronze    int64
	BadgeSilver    int64
	BadgeGold      int64
	BadgeSapphire  int64
	BadgeRuby      int64
	BadgeEmerald   int64
	RollsAvailable int64
	NextRollReset  Time
	NextClaimReset Time
	NextDailyReset Time
}

const MemberColumns = `"id", "userId", "groupId", "lumas", "lumaScraps", "towerFloors", "badgeBronze",
	"badgeSilver", "badgeGold", "badgeSapphire", "badgeRuby", "badgeEmerald", "rollsAvailable",
	"nextRollReset", "nextClaimReset", "nextDailyReset"`

func ScanMember(row interface{ Scan(...any) error }) (Member, error) {
	var m Member
	err := row.Scan(&m.ID, &m.UserID, &m.GroupID, &m.Lumas, &m.LumaScraps, &m.TowerFloors, &m.BadgeBronze,
		&m.BadgeSilver, &m.BadgeGold, &m.BadgeSapphire, &m.BadgeRuby, &m.BadgeEmerald, &m.RollsAvailable,
		&m.NextRollReset, &m.NextClaimReset, &m.NextDailyReset)
	return m, err
}

type Harem struct {
	ID          string
	MemberID    string
	CharacterID int64
	CustomImage sql.NullString
	Alias       sql.NullString
	Note        sql.NullString
	IsFavorite  bool
	Keys        int64
	ClaimedAt   Time
}

const HaremColumns = `"id", "memberId", "characterId", "customImage", "alias", "note", "isFavorite", "keys", "claimedAt"`

func ScanHarem(row interface{ Scan(...any) error }) (Harem, error) {
	var h Harem
	err := row.Scan(h.Dest()...)
	return h, err
}

// Dest returns the scan destinations in [HaremColumns] order.
func (h *Harem) Dest() []any {
	return []any{&h.ID, &h.MemberID, &h.CharacterID, &h.CustomImage, &h.Alias, &h.Note, &h.IsFavorite, &h.Keys, &h.ClaimedAt}
}

type HaremBackup struct {
	ID          string
	MemberID    string
	GroupID     string
	CharacterID int64
	CustomImage sql.NullString
	Alias       sql.NullString
	Keys        int64
	DeletedAt   Time
	Reason      string
}

const HaremBackupColumns = `"id", "memberId", "groupId", "characterId", "customImage", "alias", "keys", "deletedAt", "reason"`

func ScanHaremBackup(row interface{ Scan(...any) error }) (HaremBackup, error) {
	var b HaremBackup
	err := row.Scan(&b.ID, &b.MemberID, &b.GroupID, &b.CharacterID, &b.CustomImage, &b.Alias, &b.Keys, &b.DeletedAt, &b.Reason)
	return b, err
}

type Wishlist struct {
	ID          string
	MemberID    string
	CharacterID int64
	IsFirstWish bool
	CreatedAt   Time
}

const WishlistColumns = `"id", "memberId", "characterId", "isFirstWish", "createdAt"`

func ScanWishlist(row interface{ Scan(...any) error }) (Wishlist, error) {
	var w Wishlist
	err := row.Scan(&w.ID, &w.MemberID, &w.CharacterID, &w.IsFirstWish, &w.CreatedAt)
	return w, err
}

type Like struct {
	ID          string
	UserID      string
	GroupID     string
	CharacterID int64
	CreatedAt   Time
}

const LikeColumns = `"id", "userId", "groupId", "characterId", "createdAt"`

func ScanLike(row interface{ Scan(...any) error }) (Like, error) {
	var l Like
	err := row.Scan(&l.ID, &l.UserID, &l.GroupID, &l.CharacterID, &l.CreatedAt)
	return l, err
}

type ActiveDrop struct {
	ID          string
	GroupID     string
	UserID      string
	CharacterID int64
	CreatedAt   Time
	ExpiresAt   Time
}

const ActiveDropColumns = `"id", "groupId", "userId", "characterId", "createdAt", "expiresAt"`

func ScanActiveDrop(row interface{ Scan(...any) error }) (ActiveDrop, error) {
	var d ActiveDrop
	err := row.Scan(&d.ID, &d.GroupID, &d.UserID, &d.CharacterID, &d.CreatedAt, &d.ExpiresAt)
	return d, err
}

type LumaDrop struct {
	ID          string
	GroupID     string
	CharacterID int64
	LumaValue   int64
	ExpiresAt   Time
}

const LumaDropColumns = `"id", "groupId", "characterId", "lumaValue", "expiresAt"`

func ScanLumaDrop(row interface{ Scan(...any) error }) (LumaDrop, error) {
	var d LumaDrop
	err := row.Scan(&d.ID, &d.GroupID, &d.CharacterID, &d.LumaValue, &d.ExpiresAt)
	return d, err
}

// SeriesRule is a row of DisabledSeries or AntiDisabled, which share a layout.
type SeriesRule struct {
	ID        string
	GroupID   string
	Series    string
	CreatedAt Time
}

const SeriesRuleColumns = `"id", "groupId", "series", "createdAt"`

func ScanSeriesRule(row interface{ Scan(...any) error }) (SeriesRule, error) {
	var r SeriesRule
	err := row.Scan(&r.ID, &r.GroupID, &r.Series, &r.CreatedAt)
	return r, err
}

// tableScanners pairs each table with its column list and row reader, so Check
// can read every row through the same code the engines use.
var tableScanners = []struct {
	table   string
	columns string
	scan    func(*sql.Rows) error
}{
	{"User", UserColumns, func(r *sql.Rows) error { _, err := ScanUser(r); return err }},
	{"Group", GroupColumns, func(r *sql.Rows) error { _, err := ScanGroup(r); return err }},
	{"Member", MemberColumns, func(r *sql.Rows) error { _, err := ScanMember(r); return err }},
	{"Character", CharacterColumns, func(r *sql.Rows) error { _, err := ScanCharacter(r); return err }},
	{"Harem", HaremColumns, func(r *sql.Rows) error { _, err := ScanHarem(r); return err }},
	{"HaremBackup", HaremBackupColumns, func(r *sql.Rows) error { _, err := ScanHaremBackup(r); return err }},
	{"Wishlist", WishlistColumns, func(r *sql.Rows) error { _, err := ScanWishlist(r); return err }},
	{"Like", LikeColumns, func(r *sql.Rows) error { _, err := ScanLike(r); return err }},
	{"ActiveDrop", ActiveDropColumns, func(r *sql.Rows) error { _, err := ScanActiveDrop(r); return err }},
	{"LumaDrop", LumaDropColumns, func(r *sql.Rows) error { _, err := ScanLumaDrop(r); return err }},
	{"DisabledSeries", SeriesRuleColumns, func(r *sql.Rows) error { _, err := ScanSeriesRule(r); return err }},
	{"AntiDisabled", SeriesRuleColumns, func(r *sql.Rows) error { _, err := ScanSeriesRule(r); return err }},
}

// Check reads every row of every table into its typed model and returns the row
// count per table. It fails on the first row the engines could not read.
func (s *Store) Check(ctx context.Context) (map[string]int, error) {
	counts := make(map[string]int, len(tableScanners))
	for _, ts := range tableScanners {
		rows, err := s.db.QueryContext(ctx, fmt.Sprintf(`SELECT %s FROM %q`, ts.columns, ts.table))
		if err != nil {
			return nil, serrors.Wrap(serrors.CodeStoreIO, "cannot read table "+ts.table, err)
		}
		n := 0
		for rows.Next() {
			if err := ts.scan(rows); err != nil {
				rows.Close()
				return nil, serrors.Wrap(serrors.CodeStoreIncompatible, fmt.Sprintf("row %d of %s is unreadable", n+1, ts.table), err)
			}
			n++
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, serrors.Wrap(serrors.CodeStoreIO, "cannot read table "+ts.table, err)
		}
		counts[ts.table] = n
	}
	return counts, nil
}
