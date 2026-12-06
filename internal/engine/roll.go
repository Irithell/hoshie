package engine

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"strings"
	"time"

	serrors "github.com/Irithell/hoshie/internal/errors"
	"github.com/Irithell/hoshie/internal/store"
)

const (
	StatusOutOfRolls          = "OUT_OF_ROLLS"
	StatusPoolEmpty           = "POOL_EMPTY" // the group's filters leave nothing to draw
	StatusExpiredOrClaimed    = "EXPIRED_OR_CLAIMED"
	StatusSnipeProtected      = "SNIPE_PROTECTED"
	StatusKeyAdded            = "KEY_ADDED"
	StatusAlreadyOwnedInGroup = "ALREADY_OWNED_IN_GROUP"

	dropLifetime     = 5 * time.Minute
	lumaDropLifetime = 4 * time.Hour
)

// CharacterView is a character as operations return it: enough to show it and to
// render its card.
type CharacterView struct {
	ID         int64  `json:"id"`
	NameFull   string `json:"name_full"`
	NameNative string `json:"name_native,omitempty"`
	Gender     string `json:"gender,omitempty"`
	Favourites int64  `json:"favourites"`
	BotLikes   int64  `json:"bot_likes"`
	Rarity     string `json:"rarity"`
	MainMedia  string `json:"main_media,omitempty"`
	ImageLarge string `json:"image_large,omitempty"`
	Lumas      int64  `json:"lumas"` // value with no keys
}

func viewOf(c store.Character) CharacterView {
	return CharacterView{
		ID: c.ID, NameFull: c.NameFull, NameNative: c.NameNative.String, Gender: c.Gender.String,
		Favourites: c.Favourites, BotLikes: c.BotLikes, Rarity: c.Rarity, MainMedia: c.MainMedia.String,
		ImageLarge: c.ImageLarge.String, Lumas: Lumas(c.Rarity, c.Favourites, c.BotLikes, 0),
	}
}

func readCharacter(ctx context.Context, q querier, id int64) (store.Character, bool, error) {
	c, err := store.ScanCharacter(q.QueryRowContext(ctx, `SELECT `+store.CharacterColumns+` FROM "Character" WHERE "id" = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return c, false, nil
	}
	if err != nil {
		return c, false, storeErr("cannot read character", err)
	}
	return c, true, nil
}

// groupOwner returns the harem entry and owner of a character in a group, if any.
func groupOwner(ctx context.Context, q querier, groupID string, characterID int64) (h store.Harem, ownerID string, ok bool, err error) {
	row := q.QueryRowContext(ctx, `SELECT `+prefixed("h", store.HaremColumns)+`, m."userId" FROM "Harem" h
		JOIN "Member" m ON m."id" = h."memberId" WHERE m."groupId" = ? AND h."characterId" = ?`, groupID, characterID)
	err = row.Scan(append(h.Dest(), &ownerID)...)
	if errors.Is(err, sql.ErrNoRows) {
		return h, "", false, nil
	}
	if err != nil {
		return h, "", false, storeErr("cannot read harem", err)
	}
	return h, ownerID, true, nil
}

func seriesRules(ctx context.Context, q querier, table, groupID string) ([]string, error) {
	rows, err := q.QueryContext(ctx, `SELECT "series" FROM "`+table+`" WHERE "groupId" = ?`, groupID)
	if err != nil {
		return nil, storeErr("cannot read series rules", err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, storeErr("cannot read series rules", err)
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

type RollInput struct {
	UserGroup
	Type string `json:"type"` // wa, ha or m
}

type RollResult struct {
	Status            string         `json:"status"`
	Character         *CharacterView `json:"character,omitempty"`
	RollsLeft         int64          `json:"rolls_left"`
	NextRollReset     int64          `json:"next_roll_reset"`
	DropID            string         `json:"drop_id,omitempty"`
	ExpiresAt         int64          `json:"expires_at,omitempty"`
	SnipeProtectionAt int64          `json:"snipe_protection_at,omitempty"`
	LumaValue         int64          `json:"luma_value,omitempty"` // of the luma reaction created with the drop
	IsWished          bool           `json:"is_wished"`
	OwnerID           string         `json:"owner_id,omitempty"`
	IsAutoKey         bool           `json:"is_auto_key"`
	CurrentKeys       int64          `json:"current_keys,omitempty"`
	LumasReward       int64          `json:"lumas_reward,omitempty"`
}

// Roll spends a roll and draws a character. A wished character of the group comes
// up with 3% chance, plus 1% per silver level (8% at level 4). Rolling a
// character the roller already owns adds a key instead of a drop (and pays
// lumas from 3 keys);
// otherwise a drop is created for 5 minutes with a luma reaction for 4 hours.
// Rendering the card is a separate step (hoshie card), so a roll stays fast.
func (e *Engine) Roll(ctx context.Context, in RollInput) (RollResult, error) {
	if err := requireIDs(in.UserID, in.GroupID); err != nil {
		return RollResult{}, err
	}
	pool, err := ParsePool(in.Type)
	if err != nil {
		return RollResult{}, err
	}
	cat, err := e.catalog(ctx)
	if err != nil {
		return RollResult{}, err
	}
	now := e.now()
	var res RollResult
	err = e.tx(ctx, func(tx *sql.Tx) error {
		m, g, err := ensureMember(ctx, tx, in.UserID, in.GroupID, now)
		if err != nil {
			return err
		}
		if !m.NextRollReset.After(now) {
			m.RollsAvailable = maxRolls(g, m)
			m.NextRollReset = store.At(now.Add(time.Duration(g.RollResetTimer) * time.Minute))
			if _, err := tx.ExecContext(ctx, `UPDATE "Member" SET "rollsAvailable" = ?, "nextRollReset" = ? WHERE "id" = ?`,
				m.RollsAvailable, m.NextRollReset, m.ID); err != nil {
				return storeErr("cannot reset rolls", err)
			}
		}
		res.NextRollReset = m.NextRollReset.Millis()
		if m.RollsAvailable <= 0 {
			res.Status = StatusOutOfRolls
			return nil
		}

		characterID, wished, err := e.pickWished(ctx, tx, in.GroupID, m)
		if err != nil {
			return err
		}
		if !wished {
			disabled, err := seriesRules(ctx, tx, "DisabledSeries", in.GroupID)
			if err != nil {
				return err
			}
			anti, err := seriesRules(ctx, tx, "AntiDisabled", in.GroupID)
			if err != nil {
				return err
			}
			var ok bool
			characterID, ok = cat.Draw(pool, DrawRules{Gamemode: g.Gamemode, LimroulWaifu: g.LimroulWaifu,
				LimroulHusbando: g.LimroulHusbando, LimroulBoth: g.LimroulBoth, Disabled: disabled, AntiDisabled: anti}, e.rng)
			if !ok {
				res.Status = StatusPoolEmpty
				return nil
			}
		}
		c, found, err := readCharacter(ctx, tx, characterID)
		if err != nil {
			return err
		}
		if !found {
			res.Status = StatusPoolEmpty // the catalog cache is older than the database
			return nil
		}
		view := viewOf(c)
		res.Character, res.IsWished, res.RollsLeft = &view, wished, m.RollsAvailable-1

		h, ownerID, owned, err := groupOwner(ctx, tx, in.GroupID, c.ID)
		if err != nil {
			return err
		}
		res.OwnerID = ownerID
		if owned && ownerID == in.UserID {
			keys := h.Keys + 1
			value := Lumas(c.Rarity, c.Favourites, c.BotLikes, keys)
			var reward int64
			switch {
			case keys >= 6:
				reward = value
			case keys >= 3:
				reward = value / 2
			}
			if _, err := tx.ExecContext(ctx, `UPDATE "Harem" SET "keys" = ? WHERE "id" = ?`, keys, h.ID); err != nil {
				return storeErr("cannot add key", err)
			}
			if _, err := tx.ExecContext(ctx, `UPDATE "Member" SET "rollsAvailable" = "rollsAvailable" - 1, "lumas" = "lumas" + ? WHERE "id" = ?`, reward, m.ID); err != nil {
				return storeErr("cannot spend roll", err)
			}
			res.Status, res.IsAutoKey, res.CurrentKeys, res.LumasReward = StatusSuccess, true, keys, reward
			return nil
		}

		dropID := store.NewID()
		expires := store.At(now.Add(dropLifetime))
		if _, err := tx.ExecContext(ctx, `INSERT INTO "ActiveDrop" ("id", "groupId", "userId", "characterId", "createdAt", "expiresAt") VALUES (?, ?, ?, ?, ?, ?)`,
			dropID, in.GroupID, in.UserID, c.ID, store.At(now), expires); err != nil {
			return storeErr("cannot create drop", err)
		}
		percent := 0.01 + math.Pow(e.rng.Float64(), 2)*0.09
		lumaValue := min(max(int64(math.Floor(float64(view.Lumas)*percent)), 1), 100)
		if _, err := tx.ExecContext(ctx, `INSERT INTO "LumaDrop" ("id", "groupId", "characterId", "lumaValue", "expiresAt") VALUES (?, ?, ?, ?, ?)`,
			dropID, in.GroupID, c.ID, lumaValue, store.At(now.Add(lumaDropLifetime))); err != nil {
			return storeErr("cannot create luma drop", err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE "Member" SET "rollsAvailable" = "rollsAvailable" - 1 WHERE "id" = ?`, m.ID); err != nil {
			return storeErr("cannot spend roll", err)
		}
		res.Status, res.DropID, res.ExpiresAt, res.LumaValue = StatusSuccess, dropID, expires.Millis(), lumaValue
		res.SnipeProtectionAt = now.Add(time.Duration(g.SnipeTimer) * time.Second).UnixMilli()
		return nil
	})
	return res, err
}

// pickWished returns a random wishlist entry of the group when the wishlist roll
// succeeds; every wish counts, so a character many members want is likelier.
func (e *Engine) pickWished(ctx context.Context, tx *sql.Tx, groupID string, m store.Member) (int64, bool, error) {
	chance := 0.03 + float64(m.BadgeSilver)*0.01
	if m.BadgeSilver >= 4 {
		chance = 0.03 + 0.05
	}
	if e.rng.Float64() >= chance {
		return 0, false, nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT w."characterId" FROM "Wishlist" w JOIN "Member" m ON m."id" = w."memberId" WHERE m."groupId" = ?`, groupID)
	if err != nil {
		return 0, false, storeErr("cannot read wishlists", err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return 0, false, storeErr("cannot read wishlists", err)
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return 0, false, rows.Err()
	}
	return ids[e.rng.IntN(len(ids))], true, rows.Err()
}

type DropInput struct {
	UserGroup
	DropID string `json:"drop_id"`
}

type ClaimResult struct {
	Status          string `json:"status"`
	CharacterID     int64  `json:"character_id,omitempty"`
	KeysTotal       int64  `json:"keys_total,omitempty"`
	ResetAt         int64  `json:"reset_at,omitempty"`
	TimeRemainingMs int64  `json:"time_remaining_ms,omitempty"`
}

// readDrop returns a live drop of the group. Expired drops are deleted; drops of
// another group are treated as missing (D7).
func readDrop(ctx context.Context, tx *sql.Tx, dropID, groupID string, now time.Time) (store.ActiveDrop, bool, error) {
	d, err := store.ScanActiveDrop(tx.QueryRowContext(ctx, `SELECT `+store.ActiveDropColumns+` FROM "ActiveDrop" WHERE "id" = ?`, dropID))
	if errors.Is(err, sql.ErrNoRows) {
		return d, false, nil
	}
	if err != nil {
		return d, false, storeErr("cannot read drop", err)
	}
	if d.ExpiresAt.Before(now) {
		if _, err := tx.ExecContext(ctx, `DELETE FROM "ActiveDrop" WHERE "id" = ?`, dropID); err != nil {
			return d, false, storeErr("cannot delete expired drop", err)
		}
		return d, false, nil
	}
	return d, d.GroupID == groupID, nil
}

// Claim marries the character of a drop. Other players must wait for the snipe
// protection (group snipe timer, from the roll) before taking someone else's drop.
// The claim cooldown is the group claim timer minus 10% per emerald level.
// The whole claim is one immediate transaction: concurrent claims of the same
// drop produce exactly one SUCCESS.
func (e *Engine) Claim(ctx context.Context, in DropInput) (ClaimResult, error) {
	if err := requireIDs(in.UserID, in.GroupID, in.DropID); err != nil {
		return ClaimResult{}, err
	}
	now := e.now()
	var res ClaimResult
	err := e.tx(ctx, func(tx *sql.Tx) error {
		d, live, err := readDrop(ctx, tx, in.DropID, in.GroupID, now)
		if err != nil {
			return err
		}
		if !live {
			res.Status = StatusExpiredOrClaimed
			return nil
		}
		g, _, err := readGroup(ctx, tx, in.GroupID)
		if err != nil {
			return err
		}
		protectedUntil := d.CreatedAt.Add(time.Duration(g.SnipeTimer) * time.Second)
		if d.UserID != in.UserID && now.Before(protectedUntil) {
			res = ClaimResult{Status: StatusSnipeProtected, TimeRemainingMs: protectedUntil.Sub(now).Milliseconds()}
			return nil
		}

		h, ownerID, owned, err := groupOwner(ctx, tx, in.GroupID, d.CharacterID)
		if err != nil {
			return err
		}
		if owned {
			if ownerID != in.UserID || d.UserID != in.UserID {
				res.Status = StatusAlreadyOwnedInGroup
				return nil
			}
			if _, err := tx.ExecContext(ctx, `UPDATE "Harem" SET "keys" = "keys" + 1 WHERE "id" = ?`, h.ID); err != nil {
				return storeErr("cannot add key", err)
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM "ActiveDrop" WHERE "id" = ?`, d.ID); err != nil {
				return storeErr("cannot delete drop", err)
			}
			res = ClaimResult{Status: StatusKeyAdded, CharacterID: d.CharacterID, KeysTotal: h.Keys + 1}
			return nil
		}

		m, g, err := ensureMember(ctx, tx, in.UserID, in.GroupID, now)
		if err != nil {
			return err
		}
		if m.NextClaimReset.After(now) {
			res = ClaimResult{Status: StatusOnCooldown, ResetAt: m.NextClaimReset.Millis()}
			return nil
		}
		reduction := 0.1 * float64(min(m.BadgeEmerald, 4))
		minutes := int64(math.Floor(float64(g.ClaimTimer) * (1 - reduction)))
		next := store.At(now.Add(time.Duration(minutes) * time.Minute))
		if _, err := tx.ExecContext(ctx, `INSERT INTO "Harem" ("id", "memberId", "characterId", "claimedAt") VALUES (?, ?, ?, ?)`,
			store.NewID(), m.ID, d.CharacterID, store.At(now)); err != nil {
			return storeErr("cannot claim character", err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE "Member" SET "nextClaimReset" = ? WHERE "id" = ?`, next, m.ID); err != nil {
			return storeErr("cannot start claim cooldown", err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM "ActiveDrop" WHERE "id" = ?`, d.ID); err != nil {
			return storeErr("cannot delete drop", err)
		}
		res = ClaimResult{Status: StatusSuccess, CharacterID: d.CharacterID}
		return nil
	})
	return res, err
}

type LumaReactResult struct {
	Status        string `json:"status"`
	AmountGranted int64  `json:"amount_granted,omitempty"` // always > 0 on SUCCESS
}

// LumaReact collects the luma reaction created with a drop. Anyone in the
// group may take it, once, within 4 hours.
func (e *Engine) LumaReact(ctx context.Context, in DropInput) (LumaReactResult, error) {
	if err := requireIDs(in.UserID, in.GroupID, in.DropID); err != nil {
		return LumaReactResult{}, err
	}
	now := e.now()
	var res LumaReactResult
	err := e.tx(ctx, func(tx *sql.Tx) error {
		d, err := store.ScanLumaDrop(tx.QueryRowContext(ctx, `SELECT `+store.LumaDropColumns+` FROM "LumaDrop" WHERE "id" = ?`, in.DropID))
		if errors.Is(err, sql.ErrNoRows) {
			res.Status = StatusExpiredOrClaimed
			return nil
		}
		if err != nil {
			return storeErr("cannot read luma drop", err)
		}
		if d.ExpiresAt.Before(now) {
			if _, err := tx.ExecContext(ctx, `DELETE FROM "LumaDrop" WHERE "id" = ?`, d.ID); err != nil {
				return storeErr("cannot delete expired luma drop", err)
			}
			res.Status = StatusExpiredOrClaimed
			return nil
		}
		if d.GroupID != in.GroupID {
			res.Status = StatusExpiredOrClaimed // D7
			return nil
		}
		m, _, err := ensureMember(ctx, tx, in.UserID, in.GroupID, now)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE "Member" SET "lumas" = "lumas" + ? WHERE "id" = ?`, d.LumaValue, m.ID); err != nil {
			return storeErr("cannot grant lumas", err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM "LumaDrop" WHERE "id" = ?`, d.ID); err != nil {
			return storeErr("cannot delete luma drop", err)
		}
		res = LumaReactResult{Status: StatusSuccess, AmountGranted: d.LumaValue}
		return nil
	})
	return res, err
}

type ExpireResult struct {
	Status           string `json:"status"`
	DropsExpired     int64  `json:"drops_expired"`
	LumaDropsExpired int64  `json:"luma_drops_expired"`
}

// ExpireDrops deletes every expired drop and luma reaction. Expiry is compared
// in Go, not in SQL: the column mixes integer and text timestamps, and SQLite
// orders every integer before every text value.
func (e *Engine) ExpireDrops(ctx context.Context) (ExpireResult, error) {
	now := e.now()
	res := ExpireResult{Status: StatusSuccess}
	err := e.tx(ctx, func(tx *sql.Tx) error {
		for _, t := range []struct {
			table string
			count *int64
		}{{"ActiveDrop", &res.DropsExpired}, {"LumaDrop", &res.LumaDropsExpired}} {
			rows, err := tx.QueryContext(ctx, `SELECT "id", "expiresAt" FROM "`+t.table+`"`)
			if err != nil {
				return storeErr("cannot read drops", err)
			}
			var expired []string
			for rows.Next() {
				var id string
				var at store.Time
				if err := rows.Scan(&id, &at); err != nil {
					rows.Close()
					return storeErr("cannot read drops", err)
				}
				if at.Before(now) {
					expired = append(expired, id)
				}
			}
			rows.Close()
			for _, id := range expired {
				if _, err := tx.ExecContext(ctx, `DELETE FROM "`+t.table+`" WHERE "id" = ?`, id); err != nil {
					return storeErr("cannot delete drop", err)
				}
			}
			*t.count = int64(len(expired))
		}
		return nil
	})
	return res, err
}

// ExpireDrop removes one drop before its time (the original expireDrop), for
// example when the message showing it is deleted. Its luma reaction stays.
func (e *Engine) ExpireDrop(ctx context.Context, dropID string) (StatusResult, error) {
	if dropID == "" {
		return StatusResult{}, serrors.New(serrors.CodeInvalidInput, "drop_id is required")
	}
	res, err := e.db.ExecContext(ctx, `DELETE FROM "ActiveDrop" WHERE "id" = ?`, dropID)
	if err != nil {
		return StatusResult{}, storeErr("cannot delete drop", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return StatusResult{Status: StatusNotFound}, nil
	}
	return StatusResult{Status: StatusSuccess}, nil
}

// prefixed qualifies a column list with a table alias.
func prefixed(alias, columns string) string {
	parts := strings.Split(columns, ",")
	for i, p := range parts {
		parts[i] = alias + "." + strings.TrimSpace(p)
	}
	return strings.Join(parts, ", ")
}
