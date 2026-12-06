package engine

import (
	"context"
	"database/sql"
	"strings"
	"time"

	serrors "github.com/Irithell/hoshie/internal/errors"
	"github.com/Irithell/hoshie/internal/store"
)

const (
	StatusAlreadyOwned = "ALREADY_OWNED"
	StatusInvalidSide  = "INVALID_SIDE"
)

type DivorceInput struct {
	UserGroup
	CharacterID int64  `json:"character_id,omitempty"` // one character, or
	Mode        string `json:"mode,omitempty"`         // all, half, rarity or gender
	Filter      string `json:"filter,omitempty"`       // the rarity or gender, for those modes
}

type DivorceResult struct {
	Status             string         `json:"status"`
	LumasEarned        int64          `json:"lumas_earned"`
	CharactersDivorced int64          `json:"characters_divorced"`
	Character          *CharacterView `json:"character,omitempty"` // when divorcing one
}

// Divorce releases characters for half their lumas value (with keys). Nothing
// to divorce, or a player who never played, is NOT_FOUND (R3). The half mode
// picks with an unbiased shuffle (decision D9).
func (e *Engine) Divorce(ctx context.Context, in DivorceInput) (DivorceResult, error) {
	if err := requireIDs(in.UserID, in.GroupID); err != nil {
		return DivorceResult{}, err
	}
	mode, filter := strings.ToLower(in.Mode), strings.ToLower(strings.TrimSpace(in.Filter))
	switch {
	case in.CharacterID != 0 && mode != "":
		return DivorceResult{}, serrors.New(serrors.CodeInvalidInput, "give character_id or mode, not both")
	case in.CharacterID == 0 && mode == "":
		return DivorceResult{}, serrors.New(serrors.CodeInvalidInput, "character_id or mode is required")
	case mode != "" && mode != "all" && mode != "half" && mode != "rarity" && mode != "gender":
		return DivorceResult{}, serrors.New(serrors.CodeInvalidInput, "mode must be all, half, rarity or gender")
	case (mode == "rarity" || mode == "gender") && filter == "":
		// the original divorced the whole harem here (problem 16)
		return DivorceResult{}, serrors.New(serrors.CodeInvalidInput, "filter is required for mode "+mode)
	}

	res := DivorceResult{Status: StatusNotFound}
	err := e.tx(ctx, func(tx *sql.Tx) error {
		id, exists, err := memberID(ctx, tx, in.UserID, in.GroupID)
		if err != nil || !exists {
			return err
		}
		var chosen []ownedEntry
		if in.CharacterID != 0 {
			o, ok, err := readOwned(ctx, tx, id, in.CharacterID)
			if err != nil || !ok {
				return err
			}
			chosen = []ownedEntry{o}
		} else {
			harem, err := readHarem(ctx, tx, id)
			if err != nil {
				return err
			}
			chosen = e.divorceSelection(harem, mode, filter)
		}
		if len(chosen) == 0 {
			return nil
		}
		var earned int64
		for _, o := range chosen {
			earned += o.lumas() / 2
			if _, err := tx.ExecContext(ctx, `DELETE FROM "Harem" WHERE "id" = ?`, o.h.ID); err != nil {
				return storeErr("cannot divorce", err)
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE "Member" SET "lumas" = "lumas" + ? WHERE "id" = ?`, earned, id); err != nil {
			return storeErr("cannot divorce", err)
		}
		res = DivorceResult{Status: StatusSuccess, LumasEarned: earned, CharactersDivorced: int64(len(chosen))}
		if in.CharacterID != 0 {
			view := viewOf(chosen[0].c)
			res.Character = &view
		}
		return nil
	})
	return res, err
}

func (e *Engine) divorceSelection(harem []ownedEntry, mode, filter string) []ownedEntry {
	switch mode {
	case "half":
		for i := len(harem) - 1; i > 0; i-- { // Fisher-Yates
			j := e.rng.IntN(i + 1)
			harem[i], harem[j] = harem[j], harem[i]
		}
		return harem[:(len(harem)+1)/2]
	case "rarity", "gender":
		var out []ownedEntry
		for _, o := range harem {
			v := o.c.Rarity
			if mode == "gender" {
				v = o.c.Gender.String
			}
			if strings.ToLower(v) == filter {
				out = append(out, o)
			}
		}
		return out
	}
	return harem
}

type GiveCharacterInput struct {
	GroupID     string `json:"group_id"`
	SenderID    string `json:"sender_id"`
	ReceiverID  string `json:"receiver_id"`
	CharacterID int64  `json:"character_id"`
}

// GiveCharacter moves an owned character to another player of the group, who is
// created when missing (R1). The character arrives without keys, alias, custom
// image or favourite mark, and the receiver's claim goes on cooldown (the group
// claim timer, with no emerald discount; none at emerald 4), as in the original.
func (e *Engine) GiveCharacter(ctx context.Context, in GiveCharacterInput) (StatusResult, error) {
	if err := requireIDs(in.SenderID, in.ReceiverID, in.GroupID); err != nil {
		return StatusResult{}, err
	}
	if in.CharacterID == 0 {
		return StatusResult{}, serrors.New(serrors.CodeInvalidInput, "character_id is required")
	}
	if in.SenderID == in.ReceiverID {
		return StatusResult{}, serrors.New(serrors.CodeInvalidInput, "sender and receiver must be different")
	}
	now := e.now()
	res := StatusResult{Status: StatusNotFound}
	err := e.tx(ctx, func(tx *sql.Tx) error {
		senderID, exists, err := memberID(ctx, tx, in.SenderID, in.GroupID)
		if err != nil || !exists {
			return err
		}
		o, ok, err := readOwned(ctx, tx, senderID, in.CharacterID)
		if err != nil || !ok {
			return err
		}
		receiver, g, err := ensureMember(ctx, tx, in.ReceiverID, in.GroupID, now)
		if err != nil {
			return err
		}
		if _, owns, err := readOwned(ctx, tx, receiver.ID, in.CharacterID); err != nil || owns {
			res.Status = StatusAlreadyOwned
			return err
		}
		if err := moveCharacter(ctx, tx, o.h.ID, receiver.ID); err != nil {
			return err
		}
		if receiver.BadgeEmerald < 4 {
			next := store.At(now.Add(time.Duration(g.ClaimTimer) * time.Minute))
			if _, err := tx.ExecContext(ctx, `UPDATE "Member" SET "nextClaimReset" = ? WHERE "id" = ?`, next, receiver.ID); err != nil {
				return storeErr("cannot start claim cooldown", err)
			}
		}
		res.Status = StatusSuccess
		return nil
	})
	return res, err
}

// moveCharacter gives a harem entry to another member, reset as a new claim.
func moveCharacter(ctx context.Context, tx *sql.Tx, haremID, toMemberID string) error {
	_, err := tx.ExecContext(ctx, `UPDATE "Harem" SET "memberId" = ?, "customImage" = NULL, "alias" = NULL,
		"isFavorite" = 0, "keys" = 0 WHERE "id" = ?`, toMemberID, haremID)
	if err != nil {
		return storeErr("cannot move character", err)
	}
	return nil
}

// TradeSide is what one player gives in a trade: a character, lumas, or both.
type TradeSide struct {
	UserID      string `json:"user_id"`
	CharacterID int64  `json:"character_id,omitempty"`
	Lumas       int64  `json:"lumas,omitempty"`
}

type TradeInput struct {
	GroupID string    `json:"group_id"`
	SideA   TradeSide `json:"side_a"`
	SideB   TradeSide `json:"side_b"`
}

type TradeResult struct {
	Status string `json:"status"`
	Side   string `json:"side,omitempty"` // a or b, on INVALID_SIDE and ALREADY_OWNED
}

// Trade swaps what each side gives, atomically. Both players are created when
// missing (R1); a side that does not own its character or lacks the lumas is
// INVALID_SIDE, and receiving a character one already owns is ALREADY_OWNED.
// The same player on both sides, negative lumas and an empty trade are invalid
// input (decision D8: the original duplicated or took lumas there).
func (e *Engine) Trade(ctx context.Context, in TradeInput) (TradeResult, error) {
	if err := requireIDs(in.GroupID, in.SideA.UserID, in.SideB.UserID); err != nil {
		return TradeResult{}, err
	}
	a, b := in.SideA, in.SideB
	switch {
	case a.UserID == b.UserID:
		return TradeResult{}, serrors.New(serrors.CodeInvalidInput, "the two sides must be different players")
	case a.Lumas < 0 || b.Lumas < 0:
		return TradeResult{}, serrors.New(serrors.CodeInvalidInput, "lumas must be 0 or more")
	case a.CharacterID == 0 && a.Lumas == 0 && b.CharacterID == 0 && b.Lumas == 0:
		return TradeResult{}, serrors.New(serrors.CodeInvalidInput, "the trade is empty")
	}
	now := e.now()
	var res TradeResult
	err := e.tx(ctx, func(tx *sql.Tx) error {
		ma, _, err := ensureMember(ctx, tx, a.UserID, in.GroupID, now)
		if err != nil {
			return err
		}
		mb, _, err := ensureMember(ctx, tx, b.UserID, in.GroupID, now)
		if err != nil {
			return err
		}
		type side struct {
			name   string
			give   TradeSide
			member store.Member
			entry  ownedEntry
		}
		sides := []*side{{name: "a", give: a, member: ma}, {name: "b", give: b, member: mb}}
		for _, s := range sides {
			if s.give.CharacterID != 0 {
				o, ok, err := readOwned(ctx, tx, s.member.ID, s.give.CharacterID)
				if err != nil {
					return err
				}
				if !ok {
					res = TradeResult{Status: StatusInvalidSide, Side: s.name}
					return nil
				}
				s.entry = o
			}
			if s.member.Lumas < s.give.Lumas {
				res = TradeResult{Status: StatusInvalidSide, Side: s.name}
				return nil
			}
		}
		for i, s := range sides {
			other := sides[1-i]
			if s.give.CharacterID == 0 {
				continue
			}
			if _, owns, err := readOwned(ctx, tx, other.member.ID, s.give.CharacterID); err != nil || owns {
				res = TradeResult{Status: StatusAlreadyOwned, Side: other.name}
				return err
			}
		}
		for i, s := range sides {
			other := sides[1-i]
			if s.give.CharacterID != 0 {
				if err := moveCharacter(ctx, tx, s.entry.h.ID, other.member.ID); err != nil {
					return err
				}
			}
			if delta := other.give.Lumas - s.give.Lumas; delta != 0 {
				if _, err := tx.ExecContext(ctx, `UPDATE "Member" SET "lumas" = "lumas" + ? WHERE "id" = ?`, delta, s.member.ID); err != nil {
					return storeErr("cannot transfer lumas", err)
				}
			}
		}
		res.Status = StatusSuccess
		return nil
	})
	return res, err
}
