package engine

import (
	"context"
	"database/sql"

	"github.com/Irithell/hoshie/internal/store"
)

// Reasons stored with harem backups.
const (
	backupClean  = "CLEAN"
	backupThanos = "THANOS"
	backupBTD    = "BTD"
)

// backupAndDelete moves harem entries of a group to HaremBackup, keeping the
// member id so restore_user finds them.
func backupAndDelete(ctx context.Context, tx *sql.Tx, groupID, reason string, entries []store.Harem, now store.Time) error {
	for _, h := range entries {
		if _, err := tx.ExecContext(ctx, `INSERT INTO "HaremBackup" ("id", "memberId", "groupId", "characterId", "customImage", "alias", "keys", "deletedAt", "reason")
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, store.NewID(), h.MemberID, groupID, h.CharacterID, h.CustomImage, h.Alias, h.Keys, now, reason); err != nil {
			return storeErr("cannot back up harem", err)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM "Harem" WHERE "id" = ?`, h.ID); err != nil {
			return storeErr("cannot delete harem", err)
		}
	}
	return nil
}

// groupHarem returns every harem entry of the group, by member (storage order)
// and character id.
func groupHarem(ctx context.Context, q querier, groupID string) ([]ownedEntry, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+prefixed("h", store.HaremColumns)+`, `+prefixed("c", store.CharacterColumns)+`
		FROM "Harem" h JOIN "Member" m ON m."id" = h."memberId" JOIN "Character" c ON c."id" = h."characterId"
		WHERE m."groupId" = ? ORDER BY m."rowid", h."characterId"`, groupID)
	if err != nil {
		return nil, storeErr("cannot read harems", err)
	}
	defer rows.Close()
	var out []ownedEntry
	for rows.Next() {
		var o ownedEntry
		if err := rows.Scan(append(o.h.Dest(), o.c.Dest()...)...); err != nil {
			return nil, storeErr("cannot read harems", err)
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

type PurgeResult struct {
	Status             string `json:"status"`
	CharactersRemoved  int64  `json:"characters_removed"`
	LumasGenerated     *int64 `json:"lumas_generated,omitempty"` // bites_the_dust
	CharactersRestored *int64 `json:"characters_restored,omitempty"`
	CharactersSkipped  *int64 `json:"characters_skipped,omitempty"` // restore: now owned by someone else
}

// CleanUser resets a player of the group to a new member: the harem goes to the
// backups (reason CLEAN), the wishlist is deleted, and lumas, scraps, badges,
// tower and timers start over. The member row stays, so restore_user finds the
// backups (decision D6; the original deleted it and restoring never worked).
// A player who never played is NOT_FOUND (R5).
func (e *Engine) CleanUser(ctx context.Context, in TargetInput) (PurgeResult, error) {
	if err := requireIDs(in.GroupID, in.TargetUserID); err != nil {
		return PurgeResult{}, err
	}
	now := e.now()
	res := PurgeResult{Status: StatusNotFound}
	err := e.tx(ctx, func(tx *sql.Tx) error {
		m, exists, err := readMember(ctx, tx, in.TargetUserID, in.GroupID, now)
		if err != nil || !exists {
			return err
		}
		g, _, err := readGroup(ctx, tx, in.GroupID)
		if err != nil {
			return err
		}
		harem, err := readHarem(ctx, tx, m.ID)
		if err != nil {
			return err
		}
		entries := make([]store.Harem, len(harem))
		for i, o := range harem {
			entries[i] = o.h
		}
		if err := backupAndDelete(ctx, tx, in.GroupID, backupClean, entries, store.At(now)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM "Wishlist" WHERE "memberId" = ?`, m.ID); err != nil {
			return storeErr("cannot delete wishlist", err)
		}
		t := store.At(now)
		if _, err := tx.ExecContext(ctx, `UPDATE "Member" SET "lumas" = 0, "lumaScraps" = 0, "towerFloors" = 0,
			"badgeBronze" = 0, "badgeSilver" = 0, "badgeGold" = 0, "badgeSapphire" = 0, "badgeRuby" = 0, "badgeEmerald" = 0,
			"rollsAvailable" = ?, "nextRollReset" = ?, "nextClaimReset" = ?, "nextDailyReset" = ? WHERE "id" = ?`,
			g.RollsLimit, t, t, t, m.ID); err != nil {
			return storeErr("cannot reset member", err)
		}
		res = PurgeResult{Status: StatusSuccess, CharactersRemoved: int64(len(entries))}
		return nil
	})
	return res, err
}

// Thanos removes half the characters of the group, picked at random with an
// unbiased shuffle (D9), to the backups (reason THANOS).
func (e *Engine) Thanos(ctx context.Context, in GroupInput) (PurgeResult, error) {
	if err := requireGroup(in.GroupID); err != nil {
		return PurgeResult{}, err
	}
	now := e.now()
	var res PurgeResult
	err := e.tx(ctx, func(tx *sql.Tx) error {
		all, err := groupHarem(ctx, tx, in.GroupID)
		if err != nil {
			return err
		}
		for i := len(all) - 1; i > 0; i-- {
			j := e.rng.IntN(i + 1)
			all[i], all[j] = all[j], all[i]
		}
		chosen := all[:(len(all)+1)/2]
		entries := make([]store.Harem, len(chosen))
		for i, o := range chosen {
			entries[i] = o.h
		}
		if err := backupAndDelete(ctx, tx, in.GroupID, backupThanos, entries, store.At(now)); err != nil {
			return err
		}
		res = PurgeResult{Status: StatusSuccess, CharactersRemoved: int64(len(entries))}
		return nil
	})
	return res, err
}

type BitesTheDustInput struct {
	GroupID string `json:"group_id"`
	Requiem bool   `json:"requiem,omitempty"` // pay the value but keep the harems
}

// BitesTheDust pays every member the full value (with keys) of their harem and
// removes every character of the group to the backups (reason BTD). With
// requiem the harems are kept, as in the original.
func (e *Engine) BitesTheDust(ctx context.Context, in BitesTheDustInput) (PurgeResult, error) {
	if err := requireGroup(in.GroupID); err != nil {
		return PurgeResult{}, err
	}
	now := e.now()
	var res PurgeResult
	err := e.tx(ctx, func(tx *sql.Tx) error {
		all, err := groupHarem(ctx, tx, in.GroupID)
		if err != nil {
			return err
		}
		var total int64
		perMember := map[string]int64{}
		var order []string
		entries := make([]store.Harem, len(all))
		for i, o := range all {
			if _, seen := perMember[o.h.MemberID]; !seen {
				order = append(order, o.h.MemberID)
			}
			v := o.lumas()
			perMember[o.h.MemberID] += v
			total += v
			entries[i] = o.h
		}
		for _, id := range order {
			if _, err := tx.ExecContext(ctx, `UPDATE "Member" SET "lumas" = "lumas" + ? WHERE "id" = ?`, perMember[id], id); err != nil {
				return storeErr("cannot pay harem value", err)
			}
		}
		removed := int64(0)
		if !in.Requiem {
			if err := backupAndDelete(ctx, tx, in.GroupID, backupBTD, entries, store.At(now)); err != nil {
				return err
			}
			removed = int64(len(entries))
		}
		res = PurgeResult{Status: StatusSuccess, CharactersRemoved: removed, LumasGenerated: &total}
		return nil
	})
	return res, err
}

// RestoreUser gives back the player's backed-up characters of the group (from
// clean_user, thanos or bites_the_dust). A character someone else owns now is
// skipped, and its backup is dropped, as in the original. A player who never
// played is NOT_FOUND (R5).
func (e *Engine) RestoreUser(ctx context.Context, in TargetInput) (PurgeResult, error) {
	if err := requireIDs(in.GroupID, in.TargetUserID); err != nil {
		return PurgeResult{}, err
	}
	now := e.now()
	res := PurgeResult{Status: StatusNotFound}
	err := e.tx(ctx, func(tx *sql.Tx) error {
		id, exists, err := memberID(ctx, tx, in.TargetUserID, in.GroupID)
		if err != nil || !exists {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT `+store.HaremBackupColumns+` FROM "HaremBackup" WHERE "memberId" = ? AND "groupId" = ? ORDER BY "rowid"`, id, in.GroupID)
		if err != nil {
			return storeErr("cannot read backups", err)
		}
		var backups []store.HaremBackup
		for rows.Next() {
			b, err := store.ScanHaremBackup(rows)
			if err != nil {
				rows.Close()
				return storeErr("cannot read backups", err)
			}
			backups = append(backups, b)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return storeErr("cannot read backups", err)
		}
		var restored, skipped int64
		for _, b := range backups {
			_, _, owned, err := groupOwner(ctx, tx, in.GroupID, b.CharacterID)
			if err != nil {
				return err
			}
			if owned {
				skipped++
			} else {
				if _, err := tx.ExecContext(ctx, `INSERT INTO "Harem" ("id", "memberId", "characterId", "customImage", "alias", "keys", "claimedAt")
					VALUES (?, ?, ?, ?, ?, ?, ?)`, store.NewID(), id, b.CharacterID, b.CustomImage, b.Alias, b.Keys, store.At(now)); err != nil {
					return storeErr("cannot restore character", err)
				}
				restored++
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM "HaremBackup" WHERE "id" = ?`, b.ID); err != nil {
				return storeErr("cannot drop backup", err)
			}
		}
		res = PurgeResult{Status: StatusSuccess, CharactersRestored: &restored, CharactersSkipped: &skipped}
		return nil
	})
	return res, err
}
