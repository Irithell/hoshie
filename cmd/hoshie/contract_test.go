package main

import (
	"context"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Irithell/hoshie/internal/engine"
	"github.com/Irithell/hoshie/internal/store"
)

// Contract tests: the scenarios of the earlier engine's src/tests/cli-1..12.ts, which only
// print their results, replayed through `hoshie exec` with exact expectations. The
// clock is fixed and every random number is scripted, so each value below follows
// from the game rules alone.

const (
	cGroup    = "120363123456789012@g.us"
	cUser     = "5515998361316@s.whatsapp.net"
	cReceiver = "5511888888888@s.whatsapp.net"
)

var ct0 = time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)

// Catalog of the contract tests. Lumas with no keys: Naruto 2350, Asuka 1931,
// Rei 230, Shinji 140, Hinata 15. Popularity order (the draw pools): 4, 1, 2, 3, 5;
// wa = [1 3 5], ha = [4 2], m = [4 1 2 3 5].
const contractCatalog = `INSERT INTO "Character" ("id", "nameFull", "nameNative", "gender", "mainMedia", "favourites", "rarity", "imageLarge", "updatedAt") VALUES
	(1, 'Asuka Langley Souryuu', '惣流・アスカ・ラングレー', 'Female', 'Shin Seiki Evangelion', 14317, 'Mythic', NULL, 0),
	(2, 'Shinji Ikari', '碇シンジ', 'Male', 'Shin Seiki Evangelion', 900, 'Rare', NULL, 0),
	(3, 'Rei Ayanami', '綾波レイ', 'Female', 'Shin Seiki Evangelion', 800, 'Epic', NULL, 0),
	(4, 'Naruto Uzumaki', 'うずまきナルト', 'Male', 'Naruto', 20000, 'Legendary', NULL, 0),
	(5, 'Hinata Hyuuga', '日向ヒナタ', 'Female', 'Naruto', 50, 'Common', NULL, 0)`

// script hands out planned random numbers and records the size of every IntN
// pool; drawing an unplanned number fails the test.
type script struct {
	t      *testing.T
	floats []float64
	ints   []int
	sizes  []int
}

func (s *script) Float64() float64 {
	if len(s.floats) == 0 {
		s.t.Errorf("unplanned Float64")
		return 0
	}
	f := s.floats[0]
	s.floats = s.floats[1:]
	return f
}

func (s *script) IntN(n int) int {
	s.sizes = append(s.sizes, n)
	if len(s.ints) == 0 {
		s.t.Errorf("unplanned IntN(%d)", n)
		return 0
	}
	i := s.ints[0]
	s.ints = s.ints[1:]
	if i >= n {
		s.t.Errorf("planned %d for IntN(%d)", i, n)
		return 0
	}
	return i
}

// plan queues random numbers and clears the recorded pool sizes.
func (s *script) plan(floats []float64, ints ...int) {
	s.floats, s.ints, s.sizes = floats, ints, nil
}

// done fails when planned numbers were not used.
func (s *script) done() {
	s.t.Helper()
	if len(s.floats) > 0 || len(s.ints) > 0 {
		s.t.Errorf("planned numbers left unused: floats %v ints %v", s.floats, s.ints)
	}
}

type contract struct {
	*execEnv
	rng *script
	now time.Time
}

func newContract(t *testing.T) *contract {
	t.Helper()
	c := &contract{execEnv: newExecEnv(t), rng: &script{t: t}, now: ct0}
	engineOptions = []engine.Option{engine.WithClock(func() time.Time { return c.now }), engine.WithRand(c.rng)}
	t.Cleanup(func() { engineOptions = nil })
	c.sql(contractCatalog)
	return c
}

// sql changes the database directly, as the Node scenarios do through Prisma.
func (c *contract) sql(query string, args ...any) {
	c.t.Helper()
	s, err := store.Open(context.Background(), c.path, store.Options{})
	if err != nil {
		c.t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.DB().Exec(query, args...); err != nil {
		c.t.Fatalf("%s: %v", query, err)
	}
}

func (c *contract) scalar(query string, args ...any) any {
	c.t.Helper()
	s, err := store.Open(context.Background(), c.path, store.Options{})
	if err != nil {
		c.t.Fatal(err)
	}
	defer s.Close()
	var v any
	if err := s.DB().QueryRow(query, args...).Scan(&v); err != nil {
		c.t.Fatalf("%s: %v", query, err)
	}
	return v
}

// own puts characters in a player's harem, creating the player (through daily's R1).
func (c *contract) own(user string, keys int64, ids ...int64) {
	c.t.Helper()
	c.ensure(user)
	for _, id := range ids {
		c.sql(`INSERT INTO "Harem" ("id", "memberId", "characterId", "keys", "claimedAt")
			VALUES (?, (SELECT "id" FROM "Member" WHERE "userId" = ? AND "groupId" = ?), ?, ?, ?)`, store.NewID(), user, cGroup, id, keys, ct0.UnixMilli())
	}
}

// ensure creates the player with a new member's values.
func (c *contract) ensure(user string) {
	c.t.Helper()
	c.sql(`INSERT INTO "Group" ("id", "createdAt") VALUES (?, 0) ON CONFLICT DO NOTHING`, cGroup)
	c.sql(`INSERT INTO "User" ("id", "createdAt") VALUES (?, 0) ON CONFLICT DO NOTHING`, user)
	c.sql(`INSERT INTO "Member" ("id", "userId", "groupId", "rollsAvailable", "nextRollReset", "nextClaimReset", "nextDailyReset")
		VALUES (?, ?, ?, 10, 0, 0, 0) ON CONFLICT DO NOTHING`, store.NewID(), user, cGroup)
}

func (c *contract) member(user, set string, args ...any) {
	c.t.Helper()
	c.ensure(user)
	c.sql(`UPDATE "Member" SET `+set+` WHERE "userId" = ? AND "groupId" = ?`, append(args, user, cGroup)...)
}

// at reads a value by a dotted path ("character.id", "items.0.final_cost").
func at(v any, path string) any {
	for _, k := range strings.Split(path, ".") {
		switch x := v.(type) {
		case map[string]any:
			v = x[k]
		case []any:
			i, err := strconv.Atoi(k)
			if err != nil || i >= len(x) {
				return nil
			}
			v = x[i]
		default:
			return nil
		}
	}
	return v
}

// expect checks dotted paths of an operation's data. Numbers are compared as
// JSON numbers, so 150 matches 150.0.
func (c *contract) expect(op string, data map[string]any, want map[string]any) {
	c.t.Helper()
	for path, w := range want {
		got := at(data, path)
		switch wv := w.(type) {
		case int:
			w = float64(wv)
		case int64:
			w = float64(wv)
		case time.Time:
			w = float64(wv.UnixMilli())
		case []int64:
			f := make([]any, len(wv))
			for i, x := range wv {
				f[i] = float64(x)
			}
			w = f
		}
		if !reflect.DeepEqual(got, w) {
			c.t.Errorf("%s: %s = %v, want %v", op, path, got, w)
		}
	}
}

// run executes an operation and checks its data.
func (c *contract) run(op, params string, want map[string]any) map[string]any {
	c.t.Helper()
	data := c.exec(op, params)
	c.expect(op, data, want)
	return data
}

func ids(data map[string]any, list, key string) []int64 {
	var out []int64
	for _, x := range at(data, list).([]any) {
		out = append(out, int64(at(x, key).(float64)))
	}
	return out
}

const ugU = `"user_id":"` + cUser + `","group_id":"` + cGroup + `"`
const gG = `"group_id":"` + cGroup + `"`

func TestContract(t *testing.T) {
	t.Run("cli-1 core: daily, roll, claim, expire, profile", func(t *testing.T) {
		c := newContract(t)
		c.run("daily", `{`+ugU+`}`, map[string]any{"status": "SUCCESS", "amount_granted": 150, "reset_at": ct0.Add(20 * time.Hour)})

		c.rng.plan([]float64{0.99, 0.5}, 0) // no wish; first waifu; reaction 1% + 0.25×9%
		r := c.run("roll", `{`+ugU+`,"type":"wa"}`, map[string]any{
			"status": "SUCCESS", "character.id": 1, "character.lumas": 1931, "rolls_left": 9, "is_wished": false,
			"next_roll_reset": ct0.Add(60 * time.Minute), "expires_at": ct0.Add(5 * time.Minute),
			"snipe_protection_at": ct0.Add(8 * time.Second), "luma_value": 62, // floor(1931 × 0.0325)
		})
		c.rng.done()
		if !reflect.DeepEqual(c.rng.sizes, []int{3}) {
			t.Fatalf("waifu pool sizes %v, want [3]", c.rng.sizes)
		}
		c.run("claim", `{`+ugU+`,"drop_id":"`+r["drop_id"].(string)+`"}`, map[string]any{"status": "SUCCESS", "character_id": 1})

		c.rng.plan([]float64{0.99, 0}, 1) // second husbando: Shinji; minimum reaction
		r = c.run("roll", `{`+ugU+`,"type":"ha"}`, map[string]any{"status": "SUCCESS", "character.id": 2, "rolls_left": 8, "luma_value": 1})
		c.rng.done()
		c.run("expire_drop", `{"drop_id":"`+r["drop_id"].(string)+`"}`, map[string]any{"status": "SUCCESS"})
		c.run("expire_drop", `{"drop_id":"`+r["drop_id"].(string)+`"}`, map[string]any{"status": "NOT_FOUND"})

		c.run("profile", `{`+ugU+`}`, map[string]any{"status": "SUCCESS", "lumas": 150, "rolls_available": 8, "harem_count": 1, "first_marry": nil})
		c.run("timers", `{`+ugU+`}`, map[string]any{"next_claim_reset": ct0.Add(180 * time.Minute), "next_daily_reset": ct0.Add(20 * time.Hour)})
		if n := c.scalar(`SELECT count(*) FROM "ActiveDrop"`); n != int64(0) {
			t.Fatalf("%v drops left", n)
		}
		if n := c.scalar(`SELECT count(*) FROM "LumaDrop"`); n != int64(2) { // reactions outlive their drops (4 h), as in the original
			t.Fatalf("%v luma reactions left, want 2", n)
		}
	})

	t.Run("cli-2 social: harem, custom image, give, purchase", func(t *testing.T) {
		c := newContract(t)
		c.own(cUser, 2, 1)
		c.member(cUser, `"lumas" = 150`)
		h := c.run("harem", `{`+ugU+`,"page":1}`, map[string]any{"status": "SUCCESS", "total_characters": 1, "characters.0.id": 1, "characters.0.keys": 2, "characters.0.luma_value": 2027}) // floor(1931 × 1.05)
		_ = h
		c.run("set_custom_image", `{`+ugU+`,"character_id":1,"image_url":"https://i.imgur.com/example.png"}`, map[string]any{"status": "SUCCESS"})
		c.run("harem", `{`+ugU+`}`, map[string]any{"characters.0.custom_image": "https://i.imgur.com/example.png"})
		c.run("give_character", `{`+gG+`,"sender_id":"`+cUser+`","receiver_id":"`+cReceiver+`","character_id":1}`, map[string]any{"status": "SUCCESS"})
		ugR := `"user_id":"` + cReceiver + `","group_id":"` + cGroup + `"`
		c.run("harem", `{`+ugR+`}`, map[string]any{"total_characters": 1, "characters.0.id": 1, "characters.0.keys": 0, "characters.0.custom_image": nil})
		c.run("timers", `{`+ugR+`}`, map[string]any{"next_claim_reset": ct0.Add(180 * time.Minute)})
		c.run("harem", `{`+ugU+`}`, map[string]any{"total_characters": 0})

		c.run("purchase", `{`+ugU+`,"type":"bronze"}`, map[string]any{"status": "INSUFFICIENT_FUNDS", "new_balance": nil})
		c.member(cUser, `"lumas" = 1500`)
		c.run("purchase", `{`+ugU+`,"type":"bronze"}`, map[string]any{"status": "SUCCESS", "new_balance": 500, "new_level": 1})
	})

	t.Run("cli-3 admin: gamemode, limroul, disable, stats, thanos", func(t *testing.T) {
		c := newContract(t)
		c.own(cUser, 0, 1, 2, 3)
		c.own(cReceiver, 0, 4)
		c.member(cUser, `"lumas" = 100`)
		c.run("admin_settings", `{`+gG+`,"gamemode":2}`, map[string]any{"status": "SUCCESS"})
		c.run("limroul", `{`+gG+`,"waifu":50,"husbando":50,"mixed":50}`, map[string]any{"status": "SUCCESS"})
		c.run("disable_series", `{`+gG+`,"series":"Naruto"}`, map[string]any{"status": "SUCCESS"})
		c.run("group_state", `{`+gG+`}`, map[string]any{"settings.gamemode": 2, "settings.limroul_waifu": 50, "settings.limroul_both": 50,
			"disabled_total": 1, "disabled.N.0": "Naruto", "general_total": 1, "general.S.0": "Shin Seiki Evangelion"})

		// the draw respects them: no Hinata (Naruto) among the waifus
		c.rng.plan([]float64{0.99, 0.5}, 1)
		c.run("roll", `{"user_id":"roller","group_id":"`+cGroup+`","type":"wa"}`, map[string]any{"character.id": 3})
		c.rng.done()
		if !reflect.DeepEqual(c.rng.sizes, []int{2}) {
			t.Fatalf("waifu pool with Naruto disabled has sizes %v, want [2]", c.rng.sizes)
		}

		st := c.run("stats", `{`+gG+`,"limit":5}`, map[string]any{"status": "SUCCESS",
			"group_stats.total_members": 3, "group_stats.total_claimed_characters": 4, "group_stats.total_lumas_liquid": 100,
			"group_stats.total_lumas_harem": 4651, "group_stats.total_lumas_circulating": 4751,
			"top_lumas.0.user_id": cUser, "top_lumas.0.value": 2401, "top_lumas.1.user_id": cReceiver, "top_lumas.1.value": 2350,
		})
		if got := ids(st, "most_valuable", "character_id"); fmt.Sprint(got) != "[4 1 3 2]" {
			t.Fatalf("most valuable %v", got)
		}

		// Fisher-Yates over [1 2 3 4] (member order, then id) with j = 0, 0, 0 → [2 3 4 1]; half goes
		c.rng.plan(nil, 0, 0, 0)
		c.run("thanos", `{`+gG+`}`, map[string]any{"status": "SUCCESS", "characters_removed": 2})
		c.rng.done()
		c.run("stats", `{`+gG+`,"limit":5}`, map[string]any{"group_stats.total_claimed_characters": 2, "group_stats.total_lumas_harem": 4281,
			"top_lumas.0.user_id": cReceiver, "top_lumas.1.user_id": cUser, "top_lumas.1.value": 2031})
		if n := c.scalar(`SELECT count(*) FROM "HaremBackup" WHERE "reason" = 'THANOS' AND "characterId" IN (2, 3)`); n != int64(2) {
			t.Fatalf("thanos backups: %v", n)
		}
	})

	t.Run("cli-4 new features: timers settings, daily, roll, lumas react twice", func(t *testing.T) {
		c := newContract(t)
		c.member(cUser, `"rollsAvailable" = 10, "nextRollReset" = 0, "nextClaimReset" = 0, "nextDailyReset" = 0`)
		c.run("admin_settings", `{`+gG+`,"roll_reset_timer":45,"daily_timer":18,"claim_timer":120}`, map[string]any{"status": "SUCCESS"})
		c.run("daily", `{`+ugU+`}`, map[string]any{"status": "SUCCESS", "amount_granted": 150, "reset_at": ct0.Add(18 * time.Hour)})
		c.run("daily", `{`+ugU+`}`, map[string]any{"status": "ON_COOLDOWN", "reset_at": ct0.Add(18 * time.Hour)})

		c.rng.plan([]float64{0.99, 0.9}, 0) // Naruto; 1% + 0.81×9% = 8.29% of 2350 = 194, capped at 100
		r := c.run("roll", `{`+ugU+`,"type":"m"}`, map[string]any{"status": "SUCCESS", "character.id": 4, "luma_value": 100,
			"rolls_left": 9, "next_roll_reset": ct0.Add(45 * time.Minute)})
		c.rng.done()
		drop := `"drop_id":"` + r["drop_id"].(string) + `"`
		c.run("luma_react", `{`+ugU+`,`+drop+`}`, map[string]any{"status": "SUCCESS", "amount_granted": 100})
		c.run("luma_react", `{`+ugU+`,`+drop+`}`, map[string]any{"status": "EXPIRED_OR_CLAIMED"})
		c.run("profile", `{`+ugU+`}`, map[string]any{"lumas": 250, "rolls_available": 9})

		// 2 hours later the claim of the drop is gone (5 minutes) but a new roll still waits for the reset
		c.now = ct0.Add(2 * time.Hour)
		c.run("claim", `{`+ugU+`,`+drop+`}`, map[string]any{"status": "EXPIRED_OR_CLAIMED"})
	})

	t.Run("cli-5 new features 2: ruby to max, emerald discount, tower, claim, divorce half", func(t *testing.T) {
		c := newContract(t)
		c.member(cUser, `"lumas" = 150000, "rollsAvailable" = 10, "nextRollReset" = 0, "nextClaimReset" = 0, "nextDailyReset" = 0`)
		for i, bal := range []int{145000, 135000, 120000, 100000} {
			c.run("purchase", `{`+ugU+`,"type":"ruby"}`, map[string]any{"status": "SUCCESS", "new_level": i + 1, "new_balance": bal})
		}
		c.run("purchase", `{`+ugU+`,"type":"ruby"}`, map[string]any{"status": "MAX_LEVEL"})
		c.run("purchase", `{`+ugU+`,"type":"emerald"}`, map[string]any{"status": "SUCCESS", "new_level": 1, "new_balance": 95500}) // 6000 × 0.75
		c.run("purchase", `{`+ugU+`,"type":"tower"}`, map[string]any{"status": "SUCCESS", "new_level": 1, "new_balance": 90500})   // no discount on the tower

		c.rng.plan([]float64{0.99, 0.5}, 1) // Asuka
		r := c.run("roll", `{`+ugU+`,"type":"m"}`, map[string]any{"character.id": 1})
		c.rng.done()
		c.run("claim", `{`+ugU+`,"drop_id":"`+r["drop_id"].(string)+`"}`, map[string]any{"status": "SUCCESS"})
		c.run("timers", `{`+ugU+`}`, map[string]any{"next_claim_reset": ct0.Add(162 * time.Minute)}) // emerald 1: floor(180 × 0.9)

		c.own(cUser, 0, 3, 5)
		// harem [1 3 5] by id; Fisher-Yates with j = 0, 0 → [3 5 1]; ceil(3/2) = 2 go: 230/2 + 15/2 = 122
		c.rng.plan(nil, 0, 0)
		c.run("divorce", `{`+ugU+`,"mode":"half"}`, map[string]any{"status": "SUCCESS", "characters_divorced": 2, "lumas_earned": 122})
		c.rng.done()
		c.run("profile", `{`+ugU+`}`, map[string]any{"lumas": 90622, "harem_count": 1, "badges.ruby": 4, "badges.emerald": 1, "tower_floors": 1})
	})

	t.Run("cli-6 info: shop", func(t *testing.T) {
		c := newContract(t)
		c.member(cUser, `"lumas" = 777, "badgeRuby" = 4, "badgeBronze" = 2, "towerFloors" = 3`)
		c.run("shop", `{`+ugU+`}`, map[string]any{"status": "SUCCESS", "user_balance": 777, "has_ruby_discount": true,
			"items.0.type": "bronze", "items.0.current_level": 2, "items.0.raw_cost": 3000, "items.0.final_cost": 2250,
			"items.4.type": "ruby", "items.4.current_level": 4, "items.4.final_cost": 0,
			"items.6.type": "tower", "items.6.final_cost": 8000, "items.6.current_bonuses.daily_lumas_bonus": 75, "items.6.current_bonuses.extra_rolls_limit": 1,
			"items.7.type": "loot", "items.7.final_cost": 1000})
		c.run("shop", `{"user_id":"nobody","group_id":"`+cGroup+`"}`, map[string]any{"user_balance": 0, "items.0.final_cost": 1000})
	})

	t.Run("cli-7 endgame: forge lumas and tower, auto key", func(t *testing.T) {
		c := newContract(t)
		c.own(cUser, 2, 1)
		c.member(cUser, `"lumas" = 50000, "lumaScraps" = 35, "rollsAvailable" = 10, "nextRollReset" = 0`)
		c.run("forge", `{`+ugU+`,"type":"lumas"}`, map[string]any{"status": "SUCCESS", "scraps_spent": 1, "scraps_remaining": 34, "lumas_earned": 100})
		c.run("forge", `{`+ugU+`,"type":"tower"}`, map[string]any{"status": "SUCCESS", "scraps_spent": 15, "scraps_remaining": 19, "new_tower_level": 1})

		c.rng.plan([]float64{0.99}, 0) // Asuka, already owned with 2 keys: no drop, no reaction draw
		c.run("roll", `{`+ugU+`,"type":"wa"}`, map[string]any{"status": "SUCCESS", "is_auto_key": true, "current_keys": 3,
			"lumas_reward": 1110, "drop_id": nil}) // floor(1931 × 1.15) = 2220, half from 3 keys
		c.rng.done()
		c.run("profile", `{`+ugU+`}`, map[string]any{"lumas": 51210, "luma_scraps": 19, "tower_floors": 1, "rolls_available": 9})

		c.sql(`UPDATE "Harem" SET "keys" = 5`)
		c.rng.plan([]float64{0.99}, 0)
		c.run("roll", `{`+ugU+`,"type":"wa"}`, map[string]any{"current_keys": 6, "lumas_reward": 2510}) // floor(1931 × 1.3): full value from 6 keys
		c.rng.done()

		c.member(cUser, `"lumaScraps" = 14`)
		c.run("forge", `{`+ugU+`,"type":"tower"}`, map[string]any{"status": "INSUFFICIENT_SCRAPS"})
		c.member(cUser, `"lumas" = 5000`)
		c.rng.plan(nil, 6)
		c.run("purchase", `{`+ugU+`,"type":"loot"}`, map[string]any{"status": "SUCCESS", "scraps_earned": 7, "new_balance": 4000})
		c.rng.done()
	})

	t.Run("cli-8 forge info", func(t *testing.T) {
		c := newContract(t)
		c.member(cUser, `"lumaScraps" = 19`)
		c.run("forge_overview", `{`+ugU+`}`, map[string]any{"status": "SUCCESS", "user_scraps": 19,
			"items.0.type": "lumas", "items.0.cost_in_scraps": 1, "items.1.type": "tower", "items.1.cost_in_scraps": 15})
	})

	t.Run("cli-9 timers", func(t *testing.T) {
		c := newContract(t)
		c.member(cUser, `"rollsAvailable" = 4, "nextRollReset" = ?, "nextClaimReset" = '2026-12-04T13:00:00.000+00:00', "nextDailyReset" = '2026-12-05 00:00:00'`, ct0.Add(30*time.Minute).UnixMilli())
		c.run("timers", `{`+ugU+`}`, map[string]any{"status": "SUCCESS", "rolls_available": 4, // the three stored date encodings
			"next_roll_reset": ct0.Add(30 * time.Minute), "next_claim_reset": ct0.Add(time.Hour), "next_daily_reset": ct0.Add(12 * time.Hour)})
		c.run("timers", `{"user_id":"nobody","group_id":"`+cGroup+`"}`, map[string]any{"rolls_available": 10, "next_roll_reset": ct0})
	})

	t.Run("cli-10 stats: raw members, raw harem, wishlist metrics, group state", func(t *testing.T) {
		c := newContract(t)
		c.own(cUser, 3, 1, 3)
		c.own(cReceiver, 0, 4)
		c.run("wishlist_add", `{`+ugU+`,"character_id":5}`, map[string]any{"status": "SUCCESS", "count": 1, "limit": 10})
		c.run("wishlist_add", `{"user_id":"`+cReceiver+`","group_id":"`+cGroup+`","character_id":5}`, map[string]any{"status": "SUCCESS"})
		c.run("raw_members", `{`+gG+`}`, map[string]any{"members.0.user_id": cUser, "members.0.harem_count": 2, "members.0.wishlist_count": 1,
			"members.1.user_id": cReceiver, "members.1.harem_count": 1})
		rh := c.run("raw_harem", `{`+gG+`}`, map[string]any{"harems.0.keys": 3, "harems.0.rarity": "Mythic", "harems.2.user_id": cReceiver})
		if got := ids(rh, "harems", "character_id"); fmt.Sprint(got) != "[1 3 4]" {
			t.Fatalf("raw harem %v", got)
		}
		c.run("wishlist_metrics", `{`+gG+`}`, map[string]any{"metrics.0.character_id": 5, "metrics.0.local_wish_count": 2, "metrics.0.global_wish_count": 2})
		c.run("group_state", `{`+gG+`}`, map[string]any{"settings.rolls_limit": 10, "settings.claim_timer": 180, "general_total": 2,
			"general.N.0": "Naruto", "general.S.0": "Shin Seiki Evangelion", "disabled_total": 0})
	})

	t.Run("cli-11 reset timers", func(t *testing.T) {
		c := newContract(t)
		c.member(cUser, `"rollsAvailable" = 0, "towerFloors" = 4, "nextRollReset" = ?, "nextClaimReset" = ?, "nextDailyReset" = ?`,
			ct0.Add(time.Hour).UnixMilli(), ct0.Add(time.Hour).UnixMilli(), ct0.Add(time.Hour).UnixMilli())
		c.run("reset_timers", `{`+gG+`,"target_user_id":"`+cUser+`","rolls":true,"claim":true,"daily":true}`, map[string]any{
			"status": "SUCCESS", "rolls_reset": true, "claim_reset": true, "daily_reset": true, "rolls_available": 12}) // 10 + 4 floors / 2
		c.run("timers", `{`+ugU+`}`, map[string]any{"rolls_available": 12, "next_roll_reset": 0, "next_claim_reset": 0, "next_daily_reset": 0})
		c.run("daily", `{`+ugU+`}`, map[string]any{"status": "SUCCESS", "amount_granted": 250}) // 150 + 4 × 25
	})

	t.Run("cli-12 search", func(t *testing.T) {
		c := newContract(t)
		c.own(cUser, 0, 1)
		c.sql(`UPDATE "Character" SET "botLikes" = 2 WHERE "id" = 2`) // Shinji: 140 + 20 = 160
		list := func(params string, want string) {
			t.Helper()
			data := c.exec("search_list", `{`+gG+`,`+params+`}`)
			got := "NOT_FOUND"
			if data["status"] == "SUCCESS" {
				got = fmt.Sprint(ids(data, "characters", "id"))
			}
			if got != want {
				t.Errorf("search_list %s: %s, want %s", params, got, want)
			}
		}
		list(`"query":"Naruto"`, "[4 5]")
		list(`"filters":{"main_media":"evangelion","gender":"Female","rarity":"Mythic"},"order_by":"favourites","page_size":5`, "[1]")
		list(`"filters":{"id":{"min":1,"max":3},"bot_likes":{"min":1},"gender":"Male"},"order_by":"bot_likes","order_direction":"asc"`, "[2]")
		list(`"filters":{"lumas":{"min":100,"max":2000}},"order_by":"lumas","order_direction":"desc","page":2,"page_size":2`, "[2]")
		list(`"order_by":"lumas","page_size":5`, "[4 1 3 2 5]")
		list(`"filters":{"gender":"Male"},"order_by":"lumas"`, "[4 2]")
		list(`"filters":{"unowned":true},"order_by":"lumas"`, "[4 3 2 5]")
		list(`"query":"zzz"`, "NOT_FOUND")
		c.run("search", `{`+gG+`,"filters":{"id":{"min":1,"max":1}}}`, map[string]any{"status": "SUCCESS", "character.id": 1,
			"character.name_native": "惣流・アスカ・ラングレー", "owner_id": cUser})
		c.run("top_harems", `{`+gG+`,"limit":10}`, map[string]any{"harems.0.user_id": cUser, "harems.0.harem_size": 1, "harems.0.total_luma_value": 1931})
	})
}
