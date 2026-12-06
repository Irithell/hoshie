package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/Irithell/hoshie/internal/config"
	serrors "github.com/Irithell/hoshie/internal/errors"
)

// execEnv runs subcommands against one database, as separate invocations would.
type execEnv struct {
	t    *testing.T
	cfg  config.Config
	ran  map[string]bool
	path string
}

func newExecEnv(t *testing.T) *execEnv {
	t.Helper()
	env := &execEnv{t: t, cfg: testConfig(), ran: map[string]bool{}, path: filepath.Join(t.TempDir(), "game.db")}
	env.cfg.DBPath = env.path
	var out bytes.Buffer
	if err := runDB(&env.cfg, []string{"init"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	return env
}

// exec runs an operation with params on stdin and returns its data.
func (env *execEnv) exec(op, params string) map[string]any {
	env.t.Helper()
	cfg := env.cfg
	var out bytes.Buffer
	if err := runExec(&cfg, []string{op, "--params", "-"}, strings.NewReader(params), &out); err != nil {
		env.t.Fatalf("%s %s: %v", op, params, err)
	}
	resp := decode(env.t, &out)
	if !resp.OK {
		env.t.Fatalf("%s: %s", op, out.String())
	}
	env.ran[op] = true
	return resp.Data.(map[string]any)
}

// status runs an operation and checks its business status.
func (env *execEnv) status(op, params, want string) map[string]any {
	env.t.Helper()
	data := env.exec(op, params)
	if data["status"] != want {
		env.t.Fatalf("%s %s: status %v, want %s (%v)", op, params, data["status"], want, data)
	}
	return data
}

func (env *execEnv) fail(args []string, stdin string, code serrors.Code) {
	env.t.Helper()
	cfg := env.cfg
	var out bytes.Buffer
	wantCode(env.t, runExec(&cfg, args, strings.NewReader(stdin), &out), code)
}

// TestExec_EveryOperation plays a session through the CLI layer: every
// operation of the table runs at least once against a fresh database.
func TestExec_EveryOperation(t *testing.T) {
	env := newExecEnv(t)
	const ug = `"user_id":"u1","group_id":"g1"`
	for _, c := range []string{
		`{"name_full":"Asuka","gender":"Female","main_media":"Evangelion","rarity":"Mythic"}`,
		`{"name_full":"Shinji","gender":"Male","main_media":"Evangelion","rarity":"Rare"}`,
		`{"name_full":"Rei","gender":"Female","main_media":"Evangelion","rarity":"Epic","bot_likes":1}`,
	} {
		env.status("add_custom_character", c, "SUCCESS")
	}

	env.status("daily", `{`+ug+`}`, "SUCCESS")
	env.status("timers", `{`+ug+`}`, "SUCCESS")
	env.status("profile", `{`+ug+`}`, "SUCCESS")
	env.status("shop", `{`+ug+`}`, "SUCCESS")
	env.status("purchase", `{`+ug+`,"type":"tower"}`, "INSUFFICIENT_FUNDS")
	env.status("forge_overview", `{`+ug+`}`, "SUCCESS")
	env.status("forge", `{`+ug+`,"type":"lumas"}`, "INSUFFICIENT_SCRAPS")

	roll := env.status("roll", `{`+ug+`,"type":"m"}`, "SUCCESS")
	drop, _ := roll["drop_id"].(string)
	char := roll["character"].(map[string]any)["id"].(float64)
	env.status("luma_react", `{`+ug+`,"drop_id":"`+drop+`"}`, "SUCCESS")
	env.status("claim", `{`+ug+`,"drop_id":"`+drop+`"}`, "SUCCESS")
	env.status("expire_drop", `{"drop_id":"`+drop+`"}`, "NOT_FOUND")
	env.exec("expire_drops", `{}`)

	id := func(v float64) string { b, _ := json.Marshal(v); return string(b) }
	h := env.status("harem", `{`+ug+`}`, "SUCCESS")
	if h["total_characters"].(float64) != 1 {
		t.Fatalf("harem after claim: %v", h)
	}
	env.status("set_favorite", `{`+ug+`,"character_id":`+id(char)+`}`, "SUCCESS")
	env.status("set_custom_image", `{`+ug+`,"character_id":`+id(char)+`,"image_url":"https://example.test/a.png"}`, "SUCCESS")
	env.status("set_alias", `{`+ug+`,"character_id":`+id(char)+`,"alias":"Mine"}`, "SUCCESS")
	env.status("wishlist_add", `{`+ug+`,"character_id":1000001}`, "SUCCESS")
	env.status("wishlist_list", `{`+ug+`}`, "SUCCESS")
	env.status("wishlist_remove", `{`+ug+`,"character_id":1000001}`, "SUCCESS")
	env.status("like", `{`+ug+`,"character_id":1000002}`, "SUCCESS")
	env.status("give_lumas", `{"group_id":"g1","sender_id":"u1","receiver_id":"u2","amount":10}`, "SUCCESS")
	env.status("give_character", `{"group_id":"g1","sender_id":"u1","receiver_id":"u2","character_id":`+id(char)+`}`, "SUCCESS")
	env.status("trade", `{"group_id":"g1","side_a":{"user_id":"u2","character_id":`+id(char)+`},"side_b":{"user_id":"u1","lumas":5}}`, "SUCCESS")
	env.status("divorce", `{`+ug+`,"character_id":`+id(char)+`}`, "SUCCESS")

	const g = `"group_id":"g1"`
	env.status("admin_settings", `{`+g+`,"rolls_limit":12}`, "SUCCESS")
	env.status("limroul", `{`+g+`,"waifu":10}`, "SUCCESS")
	env.status("disable_series", `{`+g+`,"series":"Evangelion"}`, "SUCCESS")
	env.status("anti_disable", `{`+g+`,"series":"Evangelion"}`, "SUCCESS")
	env.status("remove_anti_disable", `{`+g+`,"series":"evangelion"}`, "SUCCESS")
	env.status("enable_series", `{`+g+`,"series":"evangelion"}`, "SUCCESS")
	env.status("reset_timers", `{`+g+`,"target_user_id":"u1","rolls":true}`, "SUCCESS")
	env.status("thanos", `{`+g+`}`, "SUCCESS")
	env.status("bites_the_dust", `{`+g+`,"requiem":true}`, "SUCCESS")
	env.status("clean_user", `{`+g+`,"target_user_id":"u1"}`, "SUCCESS")
	env.status("restore_user", `{`+g+`,"target_user_id":"u1"}`, "SUCCESS")
	env.status("stats", `{`+g+`}`, "SUCCESS")
	env.status("top_harems", `{`+g+`,"limit":3}`, "SUCCESS")
	env.status("raw_members", `{`+g+`}`, "SUCCESS")
	env.status("raw_harem", `{`+g+`}`, "SUCCESS")
	env.status("wishlist_metrics", `{`+g+`}`, "SUCCESS")
	env.status("group_state", `{`+g+`}`, "SUCCESS")
	if s := env.status("search", `{`+g+`,"query":"rei"}`, "SUCCESS"); s["character"].(map[string]any)["id"].(float64) != 1000002 {
		t.Fatalf("search: %v", s)
	}
	env.status("search_list", `{`+g+`,"filters":{"gender":"female"},"order_by":"lumas"}`, "SUCCESS")

	var missing []string
	for _, n := range operationNames() {
		if !env.ran[n] {
			missing = append(missing, n)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("operations never run: %v", missing)
	}

	// the database the session left behind checks and backs up
	var out bytes.Buffer
	if err := runDB(&env.cfg, []string{"check"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	if rows := decode(t, &out).Data.(map[string]any)["rows"].(map[string]any); rows["Character"].(float64) != 3 || rows["Member"].(float64) != 2 {
		t.Fatalf("check: %v", rows)
	}
	backup := filepath.Join(t.TempDir(), "copy.db")
	out.Reset()
	if err := runDB(&env.cfg, []string{"backup", backup}, nil, &out); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(backup); err != nil || info.Size() == 0 {
		t.Fatal("backup not written", err)
	}
}

func TestExec_List(t *testing.T) {
	cfg := testConfig()
	cfg.DBPath = "" // listing needs no database
	var out bytes.Buffer
	if err := runExec(&cfg, []string{"--list"}, nil, &out); err != nil {
		t.Fatal(err)
	}
	ops := decode(t, &out).Data.(map[string]any)["operations"].([]any)
	var names []string
	for _, o := range ops {
		names = append(names, o.(map[string]any)["name"].(string))
		if o.(map[string]any)["summary"] == "" {
			t.Fatalf("%v has no summary", o)
		}
	}
	if len(names) != 44 || !sort.StringsAreSorted(names) {
		t.Fatalf("%d operations: %v", len(names), names)
	}
}

func TestExec_Errors(t *testing.T) {
	env := newExecEnv(t)
	params := filepath.Join(t.TempDir(), "p.json")
	os.WriteFile(params, []byte(`{"user_id":"u","group_id":"g"}`), 0o644)

	env.fail([]string{"nope"}, "", serrors.CodeUnknownOp)
	env.fail([]string{}, "", serrors.CodeInvalidRequest)
	env.fail([]string{"daily", "--params", "-"}, `{"userId":"u","group_id":"g"}`, serrors.CodeInvalidRequest) // unknown field
	env.fail([]string{"daily", "--params", "-"}, `{"user_id":`, serrors.CodeInvalidRequest)
	env.fail([]string{"daily", "--params", "-"}, `{"user_id":"u","group_id":"g"} {}`, serrors.CodeInvalidRequest)
	env.fail([]string{"daily", "--params", "-"}, `{"user_id":"","group_id":"g"}`, serrors.CodeInvalidInput)
	env.fail([]string{"daily"}, "", serrors.CodeInvalidInput) // no params: {} has no ids
	env.fail([]string{"daily", "--params", "-"}, `{"user_id":"u","group_id":"g","pad":"`+strings.Repeat("x", maxParamsBytes)+`"}`, serrors.CodeInvalidRequest)
	env.fail([]string{"daily", "--params", filepath.Join(t.TempDir(), "missing.json")}, "", serrors.CodeInvalidInput)
	env.fail([]string{"daily", "extra"}, "", serrors.CodeInvalidRequest)

	var out bytes.Buffer
	cfg := env.cfg
	if err := runExec(&cfg, []string{"daily", "--params", params}, nil, &out); err != nil {
		t.Fatal("params from a file:", err)
	}

	env.cfg.DBPath = ""
	env.fail([]string{"daily", "--params", params}, "", serrors.CodeInvalidConfig)
	env.cfg.DBPath = filepath.Join(t.TempDir(), "typo.db")
	env.fail([]string{"daily", "--params", params}, "", serrors.CodeStoreIO)
	if _, err := os.Stat(env.cfg.DBPath); err == nil {
		t.Fatal("exec created a database at a mistyped path")
	}

	cfg = env.cfg
	cfg.DBPath = env.path
	wantCode(t, runDB(&cfg, []string{"init"}, nil, &out), serrors.CodeInvalidRequest) // exists
	wantCode(t, runDB(&cfg, []string{"backup"}, nil, &out), serrors.CodeInvalidRequest)
	wantCode(t, runDB(&cfg, []string{"backup", env.path}, nil, &out), serrors.CodeStoreIO) // would overwrite
	wantCode(t, runDB(&cfg, []string{"vacuum"}, nil, &out), serrors.CodeInvalidRequest)
	wantCode(t, runDB(&cfg, nil, nil, &out), serrors.CodeInvalidRequest)
}

func TestRunCard_FromDatabase(t *testing.T) {
	env := newExecEnv(t)
	env.status("add_custom_character", `{"name_full":"Asuka Langley","main_media":"Evangelion","rarity":"Legendary"}`, "SUCCESS")
	dir := t.TempDir()

	var out bytes.Buffer
	cfg := env.cfg
	if err := runCard(&cfg, []string{"--character", "1000000", "--format", "png", "--out", filepath.Join(dir, "a.png")}, nil, &out); err != nil {
		t.Fatal(err)
	}
	if !decode(t, &out).OK {
		t.Fatal(out.String())
	}
	// flags still override the database fields
	out.Reset()
	if err := runCard(&cfg, []string{"--character", "1000000", "--name", "Other", "--format", "png", "--out", filepath.Join(dir, "b.png")}, nil, &out); err != nil {
		t.Fatal(err)
	}
	a, _ := os.ReadFile(filepath.Join(dir, "a.png"))
	b, _ := os.ReadFile(filepath.Join(dir, "b.png"))
	if bytes.Equal(a, b) {
		t.Fatal("--name did not override the database name")
	}

	wantCode(t, runCard(&cfg, []string{"--character", "42", "--format", "png", "--out", filepath.Join(dir, "c.png")}, nil, &out), serrors.CodeInvalidInput)
	wantCode(t, runCard(&cfg, []string{"--character", "1000000", "--params", "-", "--out", filepath.Join(dir, "c.png")}, strings.NewReader("{}"), &out), serrors.CodeInvalidRequest)
	cfg.DBPath = ""
	wantCode(t, runCard(&cfg, []string{"--character", "1000000", "--out", filepath.Join(dir, "c.png")}, nil, &out), serrors.CodeInvalidConfig)
}
