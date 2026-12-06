package engine

import (
	"context"
	"database/sql"
	"errors"
	"time"

	serrors "github.com/Irithell/hoshie/internal/errors"
	"github.com/Irithell/hoshie/internal/store"
)

// Business outcomes shared by several operations. They are successful responses
// (ok: true) that the caller shows to the player.
const (
	StatusSuccess           = "SUCCESS"
	StatusOnCooldown        = "ON_COOLDOWN"
	StatusInsufficientFunds = "INSUFFICIENT_FUNDS"
	StatusNotFound          = "NOT_FOUND"
)

// UserGroup identifies a player in a group.
type UserGroup struct {
	UserID  string `json:"user_id"`
	GroupID string `json:"group_id"`
}

type DailyResult struct {
	Status        string `json:"status"`
	AmountGranted int64  `json:"amount_granted,omitempty"` // always > 0 on SUCCESS
	ResetAt       int64  `json:"reset_at"`                 // epoch ms of the next daily
}

// Daily grants 150 lumas plus 25 per tower floor, refills the rolls and starts
// the daily cooldown (group daily timer, in hours).
func (e *Engine) Daily(ctx context.Context, in UserGroup) (DailyResult, error) {
	if err := requireIDs(in.UserID, in.GroupID); err != nil {
		return DailyResult{}, err
	}
	now := e.now()
	var res DailyResult
	err := e.tx(ctx, func(tx *sql.Tx) error {
		m, g, err := ensureMember(ctx, tx, in.UserID, in.GroupID, now)
		if err != nil {
			return err
		}
		if m.NextDailyReset.After(now) {
			res = DailyResult{Status: StatusOnCooldown, ResetAt: m.NextDailyReset.Millis()}
			return nil
		}
		reward := 150 + m.TowerFloors*25
		next := store.At(now.Add(time.Duration(g.DailyTimer) * time.Hour))
		_, err = tx.ExecContext(ctx, `UPDATE "Member" SET "lumas" = "lumas" + ?, "rollsAvailable" = ?, "nextDailyReset" = ? WHERE "id" = ?`,
			reward, maxRolls(g, m), next, m.ID)
		if err != nil {
			return storeErr("cannot grant daily", err)
		}
		res = DailyResult{Status: StatusSuccess, AmountGranted: reward, ResetAt: next.Millis()}
		return nil
	})
	return res, err
}

type TimersResult struct {
	Status         string `json:"status"`
	NextRollReset  int64  `json:"next_roll_reset"`
	NextClaimReset int64  `json:"next_claim_reset"`
	NextDailyReset int64  `json:"next_daily_reset"`
	RollsAvailable int64  `json:"rolls_available"`
}

// Timers reports the member's cooldowns as stored. A player who never played gets
// what a new member would have, and nothing is written (R2).
func (e *Engine) Timers(ctx context.Context, in UserGroup) (TimersResult, error) {
	if err := requireIDs(in.UserID, in.GroupID); err != nil {
		return TimersResult{}, err
	}
	m, _, err := readMember(ctx, e.db, in.UserID, in.GroupID, e.now())
	if err != nil {
		return TimersResult{}, err
	}
	return TimersResult{
		Status:         StatusSuccess,
		NextRollReset:  m.NextRollReset.Millis(),
		NextClaimReset: m.NextClaimReset.Millis(),
		NextDailyReset: m.NextDailyReset.Millis(),
		RollsAvailable: m.RollsAvailable,
	}, nil
}

type Badges struct {
	Bronze   int64 `json:"bronze"`
	Silver   int64 `json:"silver"`
	Gold     int64 `json:"gold"`
	Sapphire int64 `json:"sapphire"`
	Ruby     int64 `json:"ruby"`
	Emerald  int64 `json:"emerald"`
}

func badgesOf(m store.Member) Badges {
	return Badges{m.BadgeBronze, m.BadgeSilver, m.BadgeGold, m.BadgeSapphire, m.BadgeRuby, m.BadgeEmerald}
}

// CharacterRef is the short form of a character in responses.
type CharacterRef struct {
	ID       int64  `json:"id"`
	NameFull string `json:"name_full"`
}

type ProfileResult struct {
	Status         string        `json:"status"`
	Lumas          int64         `json:"lumas"`
	LumaScraps     int64         `json:"luma_scraps"`
	TowerFloors    int64         `json:"tower_floors"`
	RollsAvailable int64         `json:"rolls_available"`
	Badges         Badges        `json:"badges"`
	FirstMarry     *CharacterRef `json:"first_marry"`
	HaremCount     int64         `json:"harem_count"`
}

// Profile reports the member's balances, badges, favourite character and harem
// size. A player who never played gets a new member's values (R2).
func (e *Engine) Profile(ctx context.Context, in UserGroup) (ProfileResult, error) {
	if err := requireIDs(in.UserID, in.GroupID); err != nil {
		return ProfileResult{}, err
	}
	m, exists, err := readMember(ctx, e.db, in.UserID, in.GroupID, e.now())
	if err != nil {
		return ProfileResult{}, err
	}
	res := ProfileResult{
		Status:         StatusSuccess,
		Lumas:          m.Lumas,
		LumaScraps:     m.LumaScraps,
		TowerFloors:    m.TowerFloors,
		RollsAvailable: m.RollsAvailable,
		Badges:         badgesOf(m),
	}
	if !exists {
		return res, nil
	}
	if err := e.db.QueryRowContext(ctx, `SELECT count(*) FROM "Harem" WHERE "memberId" = ?`, m.ID).Scan(&res.HaremCount); err != nil {
		return res, storeErr("cannot read harem", err)
	}
	var fav CharacterRef
	err = e.db.QueryRowContext(ctx, `SELECT c."id", c."nameFull" FROM "Harem" h JOIN "Character" c ON c."id" = h."characterId"
		WHERE h."memberId" = ? AND h."isFavorite" = 1 LIMIT 1`, m.ID).Scan(&fav.ID, &fav.NameFull)
	switch {
	case err == nil:
		res.FirstMarry = &fav
	case !errors.Is(err, sql.ErrNoRows):
		return res, storeErr("cannot read favourite", err)
	}
	return res, nil
}

type GiveLumasInput struct {
	GroupID    string `json:"group_id"`
	SenderID   string `json:"sender_id"`
	ReceiverID string `json:"receiver_id"`
	Amount     int64  `json:"amount"`
}

type StatusResult struct {
	Status string `json:"status"`
}

// GiveLumas moves lumas between two members. The balance check and both updates
// run in one transaction, so concurrent gifts can neither overdraw the sender
// nor lose lumas (the original read the balances outside the transaction).
func (e *Engine) GiveLumas(ctx context.Context, in GiveLumasInput) (StatusResult, error) {
	if err := requireIDs(in.SenderID, in.ReceiverID, in.GroupID); err != nil {
		return StatusResult{}, err
	}
	if in.Amount <= 0 {
		return StatusResult{}, serrors.New(serrors.CodeInvalidInput, "amount must be > 0")
	}
	if in.SenderID == in.ReceiverID {
		return StatusResult{}, serrors.New(serrors.CodeInvalidInput, "sender and receiver must be different")
	}
	now := e.now()
	var res StatusResult
	err := e.tx(ctx, func(tx *sql.Tx) error {
		sender, exists, err := readMember(ctx, tx, in.SenderID, in.GroupID, now)
		if err != nil {
			return err
		}
		if !exists || sender.Lumas < in.Amount {
			res.Status = StatusInsufficientFunds // R3
			return nil
		}
		receiver, _, err := ensureMember(ctx, tx, in.ReceiverID, in.GroupID, now)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE "Member" SET "lumas" = "lumas" - ? WHERE "id" = ?`, in.Amount, sender.ID); err != nil {
			return storeErr("cannot transfer lumas", err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE "Member" SET "lumas" = "lumas" + ? WHERE "id" = ?`, in.Amount, receiver.ID); err != nil {
			return storeErr("cannot transfer lumas", err)
		}
		res.Status = StatusSuccess
		return nil
	})
	return res, err
}
