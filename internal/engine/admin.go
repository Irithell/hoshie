package engine

import (
	"context"
	"database/sql"
	"strings"
	"time"

	serrors "github.com/Irithell/hoshie/internal/errors"
	"github.com/Irithell/hoshie/internal/store"
)

const StatusAlreadyExists = "ALREADY_EXISTS"

// GroupInput identifies a group.
type GroupInput struct {
	GroupID string `json:"group_id"`
}

type SettingsInput struct {
	GroupID        string `json:"group_id"`
	RollsLimit     *int64 `json:"rolls_limit,omitempty"`
	RollResetTimer *int64 `json:"roll_reset_timer,omitempty"` // minutes
	DailyTimer     *int64 `json:"daily_timer,omitempty"`      // hours
	ClaimTimer     *int64 `json:"claim_timer,omitempty"`      // minutes
	SnipeTimer     *int64 `json:"snipe_timer,omitempty"`      // seconds
	Gamemode       *int64 `json:"gamemode,omitempty"`         // 1 normal, 2 limited by limroul
}

// AdminSettings changes the group settings given; the others keep their values.
// A group nobody configured yet is created with the defaults first (R4; the
// original answered NOT_FOUND). Negative values are invalid input (D4).
func (e *Engine) AdminSettings(ctx context.Context, in SettingsInput) (StatusResult, error) {
	set := []struct {
		column string
		value  *int64
	}{
		{"rollsLimit", in.RollsLimit}, {"rollResetTimer", in.RollResetTimer}, {"dailyTimer", in.DailyTimer},
		{"claimTimer", in.ClaimTimer}, {"snipeTimer", in.SnipeTimer}, {"gamemode", in.Gamemode},
	}
	if in.Gamemode != nil && *in.Gamemode != 1 && *in.Gamemode != 2 {
		return StatusResult{}, serrors.New(serrors.CodeInvalidInput, "gamemode must be 1 or 2")
	}
	return e.updateGroup(ctx, in.GroupID, set)
}

type LimroulInput struct {
	GroupID  string `json:"group_id"`
	Waifu    *int64 `json:"waifu,omitempty"`    // most popular characters a wa roll draws from in gamemode 2; 0 = all
	Husbando *int64 `json:"husbando,omitempty"` // same for ha
	Mixed    *int64 `json:"mixed,omitempty"`    // same for m
}

// Limroul sets how many of the most popular characters each pool keeps in
// gamemode 2. The group is created when missing (R4; the original threw).
func (e *Engine) Limroul(ctx context.Context, in LimroulInput) (StatusResult, error) {
	return e.updateGroup(ctx, in.GroupID, []struct {
		column string
		value  *int64
	}{{"limroulWaifu", in.Waifu}, {"limroulHusbando", in.Husbando}, {"limroulBoth", in.Mixed}})
}

func (e *Engine) updateGroup(ctx context.Context, groupID string, set []struct {
	column string
	value  *int64
}) (StatusResult, error) {
	if err := requireGroup(groupID); err != nil {
		return StatusResult{}, err
	}
	var cols []string
	var args []any
	for _, s := range set {
		if s.value == nil {
			continue
		}
		if *s.value < 0 {
			return StatusResult{}, serrors.New(serrors.CodeInvalidInput, "settings must be 0 or more")
		}
		cols = append(cols, `"`+s.column+`" = ?`)
		args = append(args, *s.value)
	}
	if len(cols) == 0 {
		return StatusResult{}, serrors.New(serrors.CodeInvalidInput, "no setting given")
	}
	now := e.now()
	err := e.tx(ctx, func(tx *sql.Tx) error {
		if _, err := ensureGroup(ctx, tx, groupID, now); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE "Group" SET `+strings.Join(cols, ", ")+` WHERE "id" = ?`, append(args, groupID)...); err != nil {
			return storeErr("cannot update group", err)
		}
		return nil
	})
	if err != nil {
		return StatusResult{}, err
	}
	return StatusResult{Status: StatusSuccess}, nil
}

func requireGroup(groupID string) error {
	if groupID == "" {
		return serrors.New(serrors.CodeInvalidInput, "group_id is required")
	}
	return nil
}

type SeriesInput struct {
	GroupID string `json:"group_id"`
	Series  string `json:"series"` // the main media, as the catalog names it
}

// DisableSeries removes a series from the group's draws.
func (e *Engine) DisableSeries(ctx context.Context, in SeriesInput) (StatusResult, error) {
	return e.addSeriesRule(ctx, "DisabledSeries", in)
}

// EnableSeries undoes DisableSeries.
func (e *Engine) EnableSeries(ctx context.Context, in SeriesInput) (StatusResult, error) {
	return e.removeSeriesRule(ctx, "DisabledSeries", in)
}

// AntiDisable keeps a series in the draws even when it is also disabled.
func (e *Engine) AntiDisable(ctx context.Context, in SeriesInput) (StatusResult, error) {
	return e.addSeriesRule(ctx, "AntiDisabled", in)
}

// RemoveAntiDisable undoes AntiDisable.
func (e *Engine) RemoveAntiDisable(ctx context.Context, in SeriesInput) (StatusResult, error) {
	return e.removeSeriesRule(ctx, "AntiDisabled", in)
}

func (in *SeriesInput) validate() error {
	in.Series = strings.TrimSpace(in.Series)
	if err := requireGroup(in.GroupID); err != nil {
		return err
	}
	if in.Series == "" {
		return serrors.New(serrors.CodeInvalidInput, "series is required")
	}
	return nil
}

// addSeriesRule adds a series to a rule table, creating the group when missing
// (R4). The draw compares series ignoring case, so a series already there in
// another case is ALREADY_EXISTS too.
func (e *Engine) addSeriesRule(ctx context.Context, table string, in SeriesInput) (StatusResult, error) {
	if err := in.validate(); err != nil {
		return StatusResult{}, err
	}
	now := e.now()
	res := StatusResult{Status: StatusAlreadyExists}
	err := e.tx(ctx, func(tx *sql.Tx) error {
		if _, err := ensureGroup(ctx, tx, in.GroupID, now); err != nil {
			return err
		}
		r, err := tx.ExecContext(ctx, `INSERT INTO "`+table+`" ("id", "groupId", "series", "createdAt")
			SELECT ?, ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM "`+table+`" WHERE "groupId" = ? AND lower("series") = lower(?))`,
			store.NewID(), in.GroupID, in.Series, store.At(now), in.GroupID, in.Series)
		if err != nil {
			return storeErr("cannot add series rule", err)
		}
		if n, _ := r.RowsAffected(); n == 1 {
			res.Status = StatusSuccess
		}
		return nil
	})
	return res, err
}

// removeSeriesRule removes a series (any case) from a rule table.
func (e *Engine) removeSeriesRule(ctx context.Context, table string, in SeriesInput) (StatusResult, error) {
	if err := in.validate(); err != nil {
		return StatusResult{}, err
	}
	res := StatusResult{Status: StatusNotFound}
	err := e.tx(ctx, func(tx *sql.Tx) error {
		r, err := tx.ExecContext(ctx, `DELETE FROM "`+table+`" WHERE "groupId" = ? AND lower("series") = lower(?)`, in.GroupID, in.Series)
		if err != nil {
			return storeErr("cannot remove series rule", err)
		}
		if n, _ := r.RowsAffected(); n > 0 {
			res.Status = StatusSuccess
		}
		return nil
	})
	return res, err
}

// TargetInput is an admin action on one player of a group.
type TargetInput struct {
	GroupID      string `json:"group_id"`
	TargetUserID string `json:"target_user_id"`
}

type ResetTimersInput struct {
	TargetInput
	Rolls bool `json:"rolls"`
	Claim bool `json:"claim"`
	Daily bool `json:"daily"`
}

type ResetTimersResult struct {
	Status         string `json:"status"`
	RollsReset     bool   `json:"rolls_reset"`
	ClaimReset     bool   `json:"claim_reset"`
	DailyReset     bool   `json:"daily_reset"`
	RollsAvailable *int64 `json:"rolls_available,omitempty"` // when rolls were reset
}

// ResetTimers makes the chosen cooldowns available now and refills the rolls.
// A player who never played is NOT_FOUND (R5).
func (e *Engine) ResetTimers(ctx context.Context, in ResetTimersInput) (ResetTimersResult, error) {
	if err := requireIDs(in.GroupID, in.TargetUserID); err != nil {
		return ResetTimersResult{}, err
	}
	if !in.Rolls && !in.Claim && !in.Daily {
		return ResetTimersResult{}, serrors.New(serrors.CodeInvalidInput, "choose rolls, claim or daily")
	}
	epoch := store.At(time.UnixMilli(0))
	res := ResetTimersResult{Status: StatusNotFound}
	err := e.tx(ctx, func(tx *sql.Tx) error {
		m, exists, err := readMember(ctx, tx, in.TargetUserID, in.GroupID, e.now())
		if err != nil || !exists {
			return err
		}
		g, _, err := readGroup(ctx, tx, in.GroupID)
		if err != nil {
			return err
		}
		res = ResetTimersResult{Status: StatusSuccess}
		var cols []string
		var args []any
		if in.Rolls {
			rolls := maxRolls(g, m)
			cols, args = append(cols, `"rollsAvailable" = ?`, `"nextRollReset" = ?`), append(args, rolls, epoch)
			res.RollsReset, res.RollsAvailable = true, &rolls
		}
		if in.Claim {
			cols, args = append(cols, `"nextClaimReset" = ?`), append(args, epoch)
			res.ClaimReset = true
		}
		if in.Daily {
			cols, args = append(cols, `"nextDailyReset" = ?`), append(args, epoch)
			res.DailyReset = true
		}
		if _, err := tx.ExecContext(ctx, `UPDATE "Member" SET `+strings.Join(cols, ", ")+` WHERE "id" = ?`, append(args, m.ID)...); err != nil {
			return storeErr("cannot reset timers", err)
		}
		return nil
	})
	return res, err
}

// Custom characters get ids from here up, as in the original.
const firstCustomID = 1_000_000

var rarities = map[string]string{"common": "Common", "rare": "Rare", "epic": "Epic", "legendary": "Legendary", "mythic": "Mythic"}
