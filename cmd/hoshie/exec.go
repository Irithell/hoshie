package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"

	"github.com/Irithell/hoshie/internal/config"
	"github.com/Irithell/hoshie/internal/engine"
	serrors "github.com/Irithell/hoshie/internal/errors"
	"github.com/Irithell/hoshie/internal/store"
)

// maxParamsBytes bounds the JSON an operation reads.
const maxParamsBytes = 1 << 20

// engineOptions lets tests fix the clock and the dice; the binary never sets it,
// so no flag can steer a roll.
var engineOptions []engine.Option

// operation runs one engine call from its JSON parameters.
type operation struct {
	summary string
	run     func(ctx context.Context, e *engine.Engine, params []byte) (any, error)
}

// op adapts an engine method to an operation: params decode strictly into In.
func op[In, Out any](summary string, method func(*engine.Engine) func(context.Context, In) (Out, error)) operation {
	return operation{summary: summary, run: func(ctx context.Context, e *engine.Engine, params []byte) (any, error) {
		var in In
		dec := json.NewDecoder(bytes.NewReader(params))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil {
			return nil, serrors.Wrap(serrors.CodeInvalidRequest, "invalid params", err)
		}
		if dec.More() {
			return nil, serrors.New(serrors.CodeInvalidRequest, "invalid params: more than one JSON value")
		}
		return method(e)(ctx, in)
	}}
}

type noInput struct{}

type dropIDInput struct {
	DropID string `json:"drop_id"`
}

// operations is every game operation `hoshie exec` runs, by name.
var operations = map[string]operation{
	// member and economy
	"daily": op("Claim the daily lumas and refill the rolls", func(e *engine.Engine) func(context.Context, engine.UserGroup) (engine.DailyResult, error) {
		return e.Daily
	}),
	"timers": op("Show the player's cooldowns", func(e *engine.Engine) func(context.Context, engine.UserGroup) (engine.TimersResult, error) {
		return e.Timers
	}),
	"profile": op("Show balances, badges and favourite character", func(e *engine.Engine) func(context.Context, engine.UserGroup) (engine.ProfileResult, error) {
		return e.Profile
	}),
	"give_lumas": op("Give lumas to another player", func(e *engine.Engine) func(context.Context, engine.GiveLumasInput) (engine.StatusResult, error) {
		return e.GiveLumas
	}),
	"shop": op("List badges, tower and loot with prices", func(e *engine.Engine) func(context.Context, engine.UserGroup) (engine.ShopResult, error) {
		return e.Shop
	}),
	"purchase": op("Buy a badge level, a tower floor or loot", func(e *engine.Engine) func(context.Context, engine.PurchaseInput) (engine.PurchaseResult, error) {
		return e.Purchase
	}),
	"forge_overview": op("Show scraps and what the forge makes", func(e *engine.Engine) func(context.Context, engine.UserGroup) (engine.ForgeOverviewResult, error) {
		return e.ForgeOverview
	}),
	"forge": op("Turn scraps into lumas or a tower floor", func(e *engine.Engine) func(context.Context, engine.ForgeInput) (engine.ForgeResult, error) {
		return e.Forge
	}),
	// roll and claim
	"roll": op("Spend a roll and draw a character", func(e *engine.Engine) func(context.Context, engine.RollInput) (engine.RollResult, error) {
		return e.Roll
	}),
	"claim": op("Claim the character of a drop", func(e *engine.Engine) func(context.Context, engine.DropInput) (engine.ClaimResult, error) {
		return e.Claim
	}),
	"luma_react": op("Collect the luma reaction of a drop", func(e *engine.Engine) func(context.Context, engine.DropInput) (engine.LumaReactResult, error) {
		return e.LumaReact
	}),
	"expire_drops": op("Delete every expired drop and luma reaction", func(e *engine.Engine) func(context.Context, noInput) (engine.ExpireResult, error) {
		return func(ctx context.Context, _ noInput) (engine.ExpireResult, error) { return e.ExpireDrops(ctx) }
	}),
	"expire_drop": op("Delete one drop (its luma reaction stays until it expires)", func(e *engine.Engine) func(context.Context, dropIDInput) (engine.StatusResult, error) {
		return func(ctx context.Context, in dropIDInput) (engine.StatusResult, error) {
			return e.ExpireDrop(ctx, in.DropID)
		}
	}),
	// harem and social
	"harem": op("List the player's characters, 15 per page", func(e *engine.Engine) func(context.Context, engine.HaremInput) (engine.HaremResult, error) {
		return e.Harem
	}),
	"set_favorite": op("Mark a harem character as favourite", func(e *engine.Engine) func(context.Context, engine.SetFavoriteInput) (engine.CharacterResult, error) {
		return e.SetFavorite
	}),
	"set_custom_image": op("Change the image of an owned character", func(e *engine.Engine) func(context.Context, engine.CustomImageInput) (engine.StatusResult, error) {
		return e.SetCustomImage
	}),
	"set_alias": op("Change the name an owned character is shown with", func(e *engine.Engine) func(context.Context, engine.AliasInput) (engine.StatusResult, error) {
		return e.SetAlias
	}),
	"wishlist_add": op("Wish a character", func(e *engine.Engine) func(context.Context, engine.CharacterInput) (engine.WishlistAddResult, error) {
		return e.WishlistAdd
	}),
	"wishlist_remove": op("Remove a wish", func(e *engine.Engine) func(context.Context, engine.CharacterInput) (engine.StatusResult, error) {
		return e.WishlistRemove
	}),
	"wishlist_list": op("List the player's wishes", func(e *engine.Engine) func(context.Context, engine.UserGroup) (engine.WishlistResult, error) {
		return e.WishlistList
	}),
	"like": op("Like a character once per group", func(e *engine.Engine) func(context.Context, engine.CharacterInput) (engine.LikeResult, error) {
		return e.Like
	}),
	"divorce": op("Release characters for half their value", func(e *engine.Engine) func(context.Context, engine.DivorceInput) (engine.DivorceResult, error) {
		return e.Divorce
	}),
	"give_character": op("Give an owned character to another player", func(e *engine.Engine) func(context.Context, engine.GiveCharacterInput) (engine.StatusResult, error) {
		return e.GiveCharacter
	}),
	"trade": op("Swap characters and lumas between two players", func(e *engine.Engine) func(context.Context, engine.TradeInput) (engine.TradeResult, error) {
		return e.Trade
	}),
	// group administration
	"admin_settings": op("Change the group's limits and timers", func(e *engine.Engine) func(context.Context, engine.SettingsInput) (engine.StatusResult, error) {
		return e.AdminSettings
	}),
	"limroul": op("Limit each pool to its most popular characters (gamemode 2)", func(e *engine.Engine) func(context.Context, engine.LimroulInput) (engine.StatusResult, error) {
		return e.Limroul
	}),
	"disable_series": op("Remove a series from the group's draws", func(e *engine.Engine) func(context.Context, engine.SeriesInput) (engine.StatusResult, error) {
		return e.DisableSeries
	}),
	"enable_series": op("Undo disable_series", func(e *engine.Engine) func(context.Context, engine.SeriesInput) (engine.StatusResult, error) {
		return e.EnableSeries
	}),
	"anti_disable": op("Keep a series in the draws even when disabled", func(e *engine.Engine) func(context.Context, engine.SeriesInput) (engine.StatusResult, error) {
		return e.AntiDisable
	}),
	"remove_anti_disable": op("Undo anti_disable", func(e *engine.Engine) func(context.Context, engine.SeriesInput) (engine.StatusResult, error) {
		return e.RemoveAntiDisable
	}),
	"reset_timers": op("Make a player's cooldowns available now", func(e *engine.Engine) func(context.Context, engine.ResetTimersInput) (engine.ResetTimersResult, error) {
		return e.ResetTimers
	}),
	"add_custom_character": op("Add a character to the catalog", func(e *engine.Engine) func(context.Context, engine.AddCharacterInput) (engine.CharacterResult, error) {
		return e.AddCustomCharacter
	}),
	"clean_user": op("Reset a player, backing up the harem", func(e *engine.Engine) func(context.Context, engine.TargetInput) (engine.PurgeResult, error) {
		return e.CleanUser
	}),
	"thanos": op("Remove half the characters of the group", func(e *engine.Engine) func(context.Context, engine.GroupInput) (engine.PurgeResult, error) {
		return e.Thanos
	}),
	"bites_the_dust": op("Pay every harem's value and wipe the harems", func(e *engine.Engine) func(context.Context, engine.BitesTheDustInput) (engine.PurgeResult, error) {
		return e.BitesTheDust
	}),
	"restore_user": op("Give back a player's backed-up characters", func(e *engine.Engine) func(context.Context, engine.TargetInput) (engine.PurgeResult, error) {
		return e.RestoreUser
	}),
	// queries
	"stats": op("Group totals and rankings", func(e *engine.Engine) func(context.Context, engine.TopInput) (engine.StatsResult, error) {
		return e.Stats
	}),
	"top_harems": op("Members ranked by harem value", func(e *engine.Engine) func(context.Context, engine.TopInput) (engine.TopHaremsResult, error) {
		return e.TopHarems
	}),
	"raw_members": op("Every member of the group", func(e *engine.Engine) func(context.Context, engine.GroupInput) (engine.RawMembersResult, error) {
		return e.RawMembers
	}),
	"raw_harem": op("Every claimed character of the group", func(e *engine.Engine) func(context.Context, engine.GroupInput) (engine.RawHaremResult, error) {
		return e.RawHarem
	}),
	"wishlist_metrics": op("Wish counts per character", func(e *engine.Engine) func(context.Context, engine.GroupInput) (engine.WishlistMetricsResult, error) {
		return e.WishlistMetrics
	}),
	"group_state": op("Group settings and series by initial", func(e *engine.Engine) func(context.Context, engine.GroupInput) (engine.GroupStateResult, error) {
		return e.GroupState
	}),
	"search": op("First character matching a query and filters", func(e *engine.Engine) func(context.Context, engine.SearchInput) (engine.SearchResult, error) {
		return e.Search
	}),
	"search_list": op("Page through characters matching a query and filters", func(e *engine.Engine) func(context.Context, engine.SearchInput) (engine.SearchListResult, error) {
		return e.SearchList
	}),
}

func operationNames() []string {
	names := make([]string, 0, len(operations))
	for n := range operations {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// runExec runs one operation: hoshie exec <op> [--params file|-], or lists them
// with hoshie exec --list.
func runExec(cfg *config.Config, args []string, stdin io.Reader, out io.Writer) error {
	name := ""
	if len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		name, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet("exec", flag.ContinueOnError)
	paramsPath := fs.String("params", "", "")
	list := fs.Bool("list", false, "")
	if err := parseFlags(fs, cfg, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return serrors.New(serrors.CodeInvalidRequest, fmt.Sprintf("unexpected argument: %s", fs.Arg(0)))
	}
	if *list {
		ops := make([]map[string]string, 0, len(operations))
		for _, n := range operationNames() {
			ops = append(ops, map[string]string{"name": n, "summary": operations[n].summary})
		}
		writeJSON(out, cliResponse{OK: true, Data: map[string]any{"operations": ops}}, cfg.Pretty)
		return nil
	}
	if name == "" {
		return serrors.New(serrors.CodeInvalidRequest, "exec needs an operation; hoshie exec --list shows them")
	}
	o, ok := operations[name]
	if !ok {
		return serrors.New(serrors.CodeUnknownOp, fmt.Sprintf("unknown operation %q; hoshie exec --list shows them", name))
	}
	params := []byte("{}")
	if *paramsPath != "" {
		var err error
		if params, err = readParams(*paramsPath, stdin); err != nil {
			return err
		}
	}

	ctx, cancel := withTimeout(cfg.ProcessTimeout)
	defer cancel()
	s, err := openStore(ctx, cfg, false)
	if err != nil {
		return err
	}
	defer s.Close()
	data, err := o.run(ctx, engine.New(s, engineOptions...), params)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return serrors.Wrap(serrors.CodeProcessTimeout, name+" did not finish in time", err)
		}
		return err
	}
	writeJSON(out, cliResponse{OK: true, Data: data}, cfg.Pretty)
	return nil
}

// readParams reads the JSON parameters from a file or, for "-", from stdin.
func readParams(path string, stdin io.Reader) ([]byte, error) {
	r := stdin
	if path != "-" {
		f, err := os.Open(path)
		if err != nil {
			return nil, serrors.Wrap(serrors.CodeInvalidInput, "cannot read --params", err)
		}
		defer f.Close()
		r = f
	}
	b, err := io.ReadAll(io.LimitReader(r, maxParamsBytes+1))
	if err != nil {
		return nil, serrors.Wrap(serrors.CodeInvalidInput, "cannot read --params", err)
	}
	if len(b) > maxParamsBytes {
		return nil, serrors.New(serrors.CodeInvalidRequest, "params are larger than 1 MiB")
	}
	return b, nil
}

// openStore opens the configured database; only `db init` creates one, so a
// mistyped path never becomes an empty database.
func openStore(ctx context.Context, cfg *config.Config, create bool) (*store.Store, error) {
	if cfg.DBPath == "" {
		return nil, serrors.New(serrors.CodeInvalidConfig, "no database: pass --db or set HOSHIE_DB_PATH")
	}
	return store.Open(ctx, cfg.DBPath, store.Options{Create: create})
}
