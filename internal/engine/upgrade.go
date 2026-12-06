package engine

import (
	"context"
	"database/sql"
	"fmt"
	"math"

	serrors "github.com/Irithell/hoshie/internal/errors"
	"github.com/Irithell/hoshie/internal/store"
)

const (
	StatusMaxLevel           = "MAX_LEVEL"
	StatusInsufficientScraps = "INSUFFICIENT_SCRAPS"
)

// badges in shop order, with their costs per level (0→1 … 3→4) and the bonuses the
// shop advertises per level. Only some bonuses are applied by the game rules (the
// rest are advertised by the original too; see decision D1 of phase 2).
var badges = []struct {
	name    string
	column  string
	field   func(store.Member) int64
	costs   [4]int64
	bonuses [5]map[string]int64
}{
	{"bronze", "badgeBronze", func(m store.Member) int64 { return m.BadgeBronze }, [4]int64{1000, 2000, 3000, 4000},
		[5]map[string]int64{{"wishlist_slots": 0}, {"wishlist_slots": 1}, {"wishlist_slots": 2}, {"wishlist_slots": 3}, {"wishlist_slots": 4}}},
	{"silver", "badgeSilver", func(m store.Member) int64 { return m.BadgeSilver }, [4]int64{2000, 4000, 6000, 8000},
		[5]map[string]int64{
			{"wishlist_spawn_bonus_percent": 0, "lumas_bonus_percent": 0}, {"wishlist_spawn_bonus_percent": 1, "lumas_bonus_percent": 0},
			{"wishlist_spawn_bonus_percent": 2, "lumas_bonus_percent": 0}, {"wishlist_spawn_bonus_percent": 3, "lumas_bonus_percent": 0},
			{"wishlist_spawn_bonus_percent": 5, "lumas_bonus_percent": 5}}},
	{"gold", "badgeGold", func(m store.Member) int64 { return m.BadgeGold }, [4]int64{3000, 6000, 9000, 12000},
		[5]map[string]int64{
			{"reaction_cost_reduction_percent": 0, "reaction_value_bonus_percent": 0}, {"reaction_cost_reduction_percent": 10, "reaction_value_bonus_percent": 0},
			{"reaction_cost_reduction_percent": 20, "reaction_value_bonus_percent": 0}, {"reaction_cost_reduction_percent": 30, "reaction_value_bonus_percent": 0},
			{"reaction_cost_reduction_percent": 40, "reaction_value_bonus_percent": 10}}},
	{"sapphire", "badgeSapphire", func(m store.Member) int64 { return m.BadgeSapphire }, [4]int64{4000, 8000, 12000, 16000},
		[5]map[string]int64{{"crystal_upgrade_level": 0}, {"crystal_upgrade_level": 1}, {"crystal_upgrade_level": 2}, {"crystal_upgrade_level": 3}, {"crystal_upgrade_level": 4}}},
	{"ruby", "badgeRuby", func(m store.Member) int64 { return m.BadgeRuby }, [4]int64{5000, 10000, 15000, 20000},
		[5]map[string]int64{{"upgrade_discount_percent": 0}, {"upgrade_discount_percent": 5}, {"upgrade_discount_percent": 10}, {"upgrade_discount_percent": 15}, {"upgrade_discount_percent": 25}}},
	{"emerald", "badgeEmerald", func(m store.Member) int64 { return m.BadgeEmerald }, [4]int64{6000, 12000, 18000, 24000},
		[5]map[string]int64{{"claim_timer_reduction_percent": 0}, {"claim_timer_reduction_percent": 10}, {"claim_timer_reduction_percent": 20}, {"claim_timer_reduction_percent": 30}, {"claim_timer_reduction_percent": 40}}},
}

const (
	maxBadgeLevel = 4
	lootCost      = 1000
)

// badgeCost applies the ruby discount: 25% off every badge once ruby reaches level 4.
func badgeCost(raw int64, m store.Member) int64 {
	if m.BadgeRuby >= maxBadgeLevel {
		return int64(math.Floor(float64(raw) * 0.75))
	}
	return raw
}

func towerCost(m store.Member) int64 { return 5000 + m.TowerFloors*1000 }

func ptr[T any](v T) *T { return &v }

type ShopItem struct {
	Type             string           `json:"type"`
	CurrentLevel     int64            `json:"current_level"`
	MaxLevel         int64            `json:"max_level"`
	RawCost          int64            `json:"raw_cost"`
	FinalCost        int64            `json:"final_cost"`
	CurrentBonuses   map[string]int64 `json:"current_bonuses"`
	NextLevelBonuses map[string]int64 `json:"next_level_bonuses"`
}

type ShopResult struct {
	Status          string     `json:"status"`
	UserBalance     int64      `json:"user_balance"`
	HasRubyDiscount bool       `json:"has_ruby_discount"`
	Items           []ShopItem `json:"items"`
}

// Shop lists the badges, the tower and the loot box with the member's prices.
// Reading the shop writes nothing (R2; the original crashed for new players).
func (e *Engine) Shop(ctx context.Context, in UserGroup) (ShopResult, error) {
	if err := requireIDs(in.UserID, in.GroupID); err != nil {
		return ShopResult{}, err
	}
	m, _, err := readMember(ctx, e.db, in.UserID, in.GroupID, e.now())
	if err != nil {
		return ShopResult{}, err
	}
	res := ShopResult{Status: StatusSuccess, UserBalance: m.Lumas, HasRubyDiscount: m.BadgeRuby >= maxBadgeLevel}
	for _, b := range badges {
		level := b.field(m)
		item := ShopItem{Type: b.name, CurrentLevel: level, MaxLevel: maxBadgeLevel, CurrentBonuses: b.bonuses[level], NextLevelBonuses: map[string]int64{}}
		if level < maxBadgeLevel {
			item.RawCost = b.costs[level]
			item.FinalCost = badgeCost(item.RawCost, m)
			item.NextLevelBonuses = b.bonuses[level+1]
		}
		res.Items = append(res.Items, item)
	}
	floors := m.TowerFloors
	res.Items = append(res.Items,
		ShopItem{Type: "tower", CurrentLevel: floors, MaxLevel: 999, RawCost: towerCost(m), FinalCost: towerCost(m),
			CurrentBonuses:   map[string]int64{"daily_lumas_bonus": floors * 25, "extra_rolls_limit": floors / 2},
			NextLevelBonuses: map[string]int64{"daily_lumas_bonus": (floors + 1) * 25, "extra_rolls_limit": (floors + 1) / 2}},
		ShopItem{Type: "loot", CurrentLevel: 0, MaxLevel: 999, RawCost: lootCost, FinalCost: lootCost,
			CurrentBonuses:   map[string]int64{"min_scraps_generated": 0, "max_scraps_generated": 0},
			NextLevelBonuses: map[string]int64{"min_scraps_generated": 1, "max_scraps_generated": 10}},
	)
	return res, nil
}

type PurchaseInput struct {
	UserGroup
	Type string `json:"type"` // a badge name, "tower" or "loot"
}

// PurchaseResult fields other than Status are set only on SUCCESS; zero is a
// valid balance, so they are pointers rather than omitempty values.
type PurchaseResult struct {
	Status       string `json:"status"`
	NewBalance   *int64 `json:"new_balance,omitempty"`
	NewLevel     *int64 `json:"new_level,omitempty"`
	ScrapsEarned *int64 `json:"scraps_earned,omitempty"`
}

// Purchase buys a badge level, a tower floor or a loot box (1–10 scraps).
// A player who never played has no lumas: INSUFFICIENT_FUNDS (R3).
func (e *Engine) Purchase(ctx context.Context, in PurchaseInput) (PurchaseResult, error) {
	if err := requireIDs(in.UserID, in.GroupID); err != nil {
		return PurchaseResult{}, err
	}
	badgeIdx := -1
	for i, b := range badges {
		if b.name == in.Type {
			badgeIdx = i
		}
	}
	if badgeIdx < 0 && in.Type != "tower" && in.Type != "loot" {
		return PurchaseResult{}, serrors.New(serrors.CodeInvalidInput, fmt.Sprintf("unknown upgrade %q (want bronze, silver, gold, sapphire, ruby, emerald, tower or loot)", in.Type))
	}

	now := e.now()
	var res PurchaseResult
	err := e.tx(ctx, func(tx *sql.Tx) error {
		m, exists, err := readMember(ctx, tx, in.UserID, in.GroupID, now)
		if err != nil {
			return err
		}
		var cost int64
		var set string
		var args []any
		var level, scraps *int64
		switch {
		case in.Type == "tower":
			cost = towerCost(m)
			set, level = `"towerFloors" = "towerFloors" + 1`, ptr(m.TowerFloors+1)
		case in.Type == "loot":
			cost = lootCost
			set = `"lumaScraps" = "lumaScraps" + ?`
		default:
			b := badges[badgeIdx]
			current := b.field(m)
			if current >= maxBadgeLevel {
				res = PurchaseResult{Status: StatusMaxLevel}
				return nil
			}
			cost = badgeCost(b.costs[current], m)
			set, level = fmt.Sprintf(`%q = %q + 1`, b.column, b.column), ptr(current+1)
		}
		if !exists || m.Lumas < cost {
			res = PurchaseResult{Status: StatusInsufficientFunds}
			return nil
		}
		if in.Type == "loot" {
			scraps = ptr(int64(e.rng.IntN(10)) + 1)
			args = []any{*scraps}
		}
		args = append([]any{cost}, append(args, m.ID)...)
		if _, err := tx.ExecContext(ctx, `UPDATE "Member" SET "lumas" = "lumas" - ?, `+set+` WHERE "id" = ?`, args...); err != nil {
			return storeErr("cannot complete purchase", err)
		}
		res = PurchaseResult{Status: StatusSuccess, NewBalance: ptr(m.Lumas - cost), NewLevel: level, ScrapsEarned: scraps}
		return nil
	})
	return res, err
}

type ForgeItem struct {
	Type         string           `json:"type"`
	CostInScraps int64            `json:"cost_in_scraps"`
	Reward       map[string]int64 `json:"reward"`
}

type ForgeOverviewResult struct {
	Status     string      `json:"status"`
	UserScraps int64       `json:"user_scraps"`
	Items      []ForgeItem `json:"items"`
}

var forgeItems = []ForgeItem{
	{Type: "lumas", CostInScraps: 1, Reward: map[string]int64{"lumas_earned": 100}},
	{Type: "tower", CostInScraps: 15, Reward: map[string]int64{"tower_floors": 1}},
}

// ForgeOverview lists what scraps can be forged into. Writes nothing (R2).
func (e *Engine) ForgeOverview(ctx context.Context, in UserGroup) (ForgeOverviewResult, error) {
	if err := requireIDs(in.UserID, in.GroupID); err != nil {
		return ForgeOverviewResult{}, err
	}
	m, _, err := readMember(ctx, e.db, in.UserID, in.GroupID, e.now())
	if err != nil {
		return ForgeOverviewResult{}, err
	}
	return ForgeOverviewResult{Status: StatusSuccess, UserScraps: m.LumaScraps, Items: forgeItems}, nil
}

type ForgeInput struct {
	UserGroup
	Type string `json:"type"` // "lumas" or "tower"
}

// ForgeResult fields other than Status are set only on SUCCESS (pointers: zero
// scraps remaining is a valid answer).
type ForgeResult struct {
	Status          string `json:"status"`
	ScrapsSpent     *int64 `json:"scraps_spent,omitempty"`
	ScrapsRemaining *int64 `json:"scraps_remaining,omitempty"`
	LumasEarned     *int64 `json:"lumas_earned,omitempty"`
	NewTowerLevel   *int64 `json:"new_tower_level,omitempty"`
}

// Forge turns scraps into 100 lumas (1 scrap) or a tower floor (15 scraps).
func (e *Engine) Forge(ctx context.Context, in ForgeInput) (ForgeResult, error) {
	if err := requireIDs(in.UserID, in.GroupID); err != nil {
		return ForgeResult{}, err
	}
	var item *ForgeItem
	for i := range forgeItems {
		if forgeItems[i].Type == in.Type {
			item = &forgeItems[i]
		}
	}
	if item == nil {
		return ForgeResult{}, serrors.New(serrors.CodeInvalidInput, fmt.Sprintf("unknown forge item %q (want lumas or tower)", in.Type))
	}
	now := e.now()
	var res ForgeResult
	err := e.tx(ctx, func(tx *sql.Tx) error {
		m, exists, err := readMember(ctx, tx, in.UserID, in.GroupID, now)
		if err != nil {
			return err
		}
		if !exists || m.LumaScraps < item.CostInScraps {
			res = ForgeResult{Status: StatusInsufficientScraps} // R3
			return nil
		}
		res = ForgeResult{Status: StatusSuccess, ScrapsSpent: ptr(item.CostInScraps), ScrapsRemaining: ptr(m.LumaScraps - item.CostInScraps)}
		reward := `"lumas" = "lumas" + 100`
		res.LumasEarned = ptr(int64(100))
		if item.Type == "tower" {
			reward, res.LumasEarned, res.NewTowerLevel = `"towerFloors" = "towerFloors" + 1`, nil, ptr(m.TowerFloors+1)
		}
		_, err = tx.ExecContext(ctx, `UPDATE "Member" SET "lumaScraps" = "lumaScraps" - ?, `+reward+` WHERE "id" = ?`, item.CostInScraps, m.ID)
		if err != nil {
			return storeErr("cannot forge", err)
		}
		return nil
	})
	return res, err
}
