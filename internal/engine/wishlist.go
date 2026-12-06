package engine

import (
	"context"
	"database/sql"
	"sort"

	serrors "github.com/Irithell/hoshie/internal/errors"
	"github.com/Irithell/hoshie/internal/store"
)

const (
	StatusLimitReached  = "LIMIT_REACHED"
	StatusAlreadyWished = "ALREADY_WISHED"
	StatusAlreadyLiked  = "ALREADY_LIKED"
)

type CharacterInput struct {
	UserGroup
	CharacterID int64 `json:"character_id"`
}

func (in CharacterInput) validate() error {
	if err := requireIDs(in.UserID, in.GroupID); err != nil {
		return err
	}
	if in.CharacterID == 0 {
		return serrors.New(serrors.CodeInvalidInput, "character_id is required")
	}
	return nil
}

type WishlistAddResult struct {
	Status string `json:"status"`
	Count  int64  `json:"count"` // wishes after the operation
	Limit  int64  `json:"limit"`
}

// wishlistLimit is 10 plus 2 per bronze level. The shop advertises +1 per level;
// the original applies +2, and the port keeps it (decision D1).
func wishlistLimit(m store.Member) int64 { return 10 + 2*m.BadgeBronze }

// WishlistAdd wishes a character, creating the member when missing (R1).
func (e *Engine) WishlistAdd(ctx context.Context, in CharacterInput) (WishlistAddResult, error) {
	if err := in.validate(); err != nil {
		return WishlistAddResult{}, err
	}
	now := e.now()
	var res WishlistAddResult
	err := e.tx(ctx, func(tx *sql.Tx) error {
		m, _, err := ensureMember(ctx, tx, in.UserID, in.GroupID, now)
		if err != nil {
			return err
		}
		res.Limit = wishlistLimit(m)
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM "Wishlist" WHERE "memberId" = ?`, m.ID).Scan(&res.Count); err != nil {
			return storeErr("cannot read wishlist", err)
		}
		if res.Count >= res.Limit {
			res.Status = StatusLimitReached
			return nil
		}
		if _, ok, err := readCharacter(ctx, tx, in.CharacterID); err != nil || !ok {
			res.Status = StatusNotFound
			return err
		}
		r, err := tx.ExecContext(ctx, `INSERT INTO "Wishlist" ("id", "memberId", "characterId", "createdAt") VALUES (?, ?, ?, ?)
			ON CONFLICT ("memberId", "characterId") DO NOTHING`, store.NewID(), m.ID, in.CharacterID, store.At(now))
		if err != nil {
			return storeErr("cannot add wish", err)
		}
		if n, _ := r.RowsAffected(); n == 0 {
			res.Status = StatusAlreadyWished
			return nil
		}
		res.Status, res.Count = StatusSuccess, res.Count+1
		return nil
	})
	return res, err
}

// WishlistRemove removes a wish; a wish that does not exist is NOT_FOUND (R3).
func (e *Engine) WishlistRemove(ctx context.Context, in CharacterInput) (StatusResult, error) {
	if err := in.validate(); err != nil {
		return StatusResult{}, err
	}
	res := StatusResult{Status: StatusNotFound}
	err := e.tx(ctx, func(tx *sql.Tx) error {
		r, err := tx.ExecContext(ctx, `DELETE FROM "Wishlist" WHERE "characterId" = ? AND "memberId" =
			(SELECT "id" FROM "Member" WHERE "userId" = ? AND "groupId" = ?)`, in.CharacterID, in.UserID, in.GroupID)
		if err != nil {
			return storeErr("cannot remove wish", err)
		}
		if n, _ := r.RowsAffected(); n == 1 {
			res.Status = StatusSuccess
		}
		return nil
	})
	return res, err
}

type WishlistResult struct {
	Status     string          `json:"status"`
	Characters []CharacterView `json:"characters"`
}

// WishlistList returns the member's wishes, oldest first; empty for a player who
// never played (R2). Dates are compared in Go: the stored ones mix formats.
func (e *Engine) WishlistList(ctx context.Context, in UserGroup) (WishlistResult, error) {
	if err := requireIDs(in.UserID, in.GroupID); err != nil {
		return WishlistResult{}, err
	}
	rows, err := e.db.QueryContext(ctx, `SELECT w."createdAt", `+prefixed("c", store.CharacterColumns)+`
		FROM "Wishlist" w JOIN "Member" m ON m."id" = w."memberId" JOIN "Character" c ON c."id" = w."characterId"
		WHERE m."userId" = ? AND m."groupId" = ? ORDER BY w."rowid"`, in.UserID, in.GroupID)
	if err != nil {
		return WishlistResult{}, storeErr("cannot read wishlist", err)
	}
	defer rows.Close()
	type wish struct {
		at store.Time
		c  store.Character
	}
	var wishes []wish
	for rows.Next() {
		var w wish
		if err := rows.Scan(append([]any{&w.at}, w.c.Dest()...)...); err != nil {
			return WishlistResult{}, storeErr("cannot read wishlist", err)
		}
		wishes = append(wishes, w)
	}
	if err := rows.Err(); err != nil {
		return WishlistResult{}, storeErr("cannot read wishlist", err)
	}
	sort.SliceStable(wishes, func(i, j int) bool { return wishes[i].at.Before(wishes[j].at.Time) })
	res := WishlistResult{Status: StatusSuccess, Characters: make([]CharacterView, 0, len(wishes))}
	for _, w := range wishes {
		res.Characters = append(res.Characters, viewOf(w.c))
	}
	return res, nil
}

type LikeResult struct {
	Status        string         `json:"status"`
	Character     *CharacterView `json:"character,omitempty"`
	TotalBotLikes int64          `json:"total_bot_likes,omitempty"`
}

// Like adds one like of the player in the group to a character, once. Likes
// raise the character's lumas value for every group. The player is created when
// missing (R1). The catalog order of the draw (which also counts likes) is not
// refreshed, as in the original cache.
func (e *Engine) Like(ctx context.Context, in CharacterInput) (LikeResult, error) {
	if err := in.validate(); err != nil {
		return LikeResult{}, err
	}
	now := e.now()
	var res LikeResult
	err := e.tx(ctx, func(tx *sql.Tx) error {
		if _, ok, err := readCharacter(ctx, tx, in.CharacterID); err != nil || !ok {
			res.Status = StatusNotFound
			return err
		}
		if _, _, err := ensureMember(ctx, tx, in.UserID, in.GroupID, now); err != nil {
			return err
		}
		r, err := tx.ExecContext(ctx, `INSERT INTO "Like" ("id", "userId", "groupId", "characterId", "createdAt") VALUES (?, ?, ?, ?, ?)
			ON CONFLICT ("userId", "characterId", "groupId") DO NOTHING`, store.NewID(), in.UserID, in.GroupID, in.CharacterID, store.At(now))
		if err != nil {
			return storeErr("cannot add like", err)
		}
		if n, _ := r.RowsAffected(); n == 0 {
			res.Status = StatusAlreadyLiked
			return nil
		}
		if _, err := tx.ExecContext(ctx, `UPDATE "Character" SET "botLikes" = "botLikes" + 1 WHERE "id" = ?`, in.CharacterID); err != nil {
			return storeErr("cannot add like", err)
		}
		c, _, err := readCharacter(ctx, tx, in.CharacterID)
		if err != nil {
			return err
		}
		view := viewOf(c)
		res = LikeResult{Status: StatusSuccess, Character: &view, TotalBotLikes: c.BotLikes}
		return nil
	})
	return res, err
}
