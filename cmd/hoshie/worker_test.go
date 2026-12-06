package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Irithell/hoshie/internal/engine"
	serrors "github.com/Irithell/hoshie/internal/errors"
	"github.com/Irithell/hoshie/internal/store"
)

// liveWorker runs the worker loop over pipes, as a client process would see it.
type liveWorker struct {
	t      *testing.T
	in     *io.PipeWriter
	mu     sync.Mutex
	resps  map[string]workerResponseJSON
	anon   []workerResponseJSON // responses without id (malformed lines)
	cond   *sync.Cond
	done   chan struct{}
	code   int
	err    error
	stop   context.CancelFunc
	cancel context.CancelFunc
}

type workerResponseJSON struct {
	ID       string         `json:"id"`
	OK       bool           `json:"ok"`
	Data     map[string]any `json:"data"`
	Warnings []warning      `json:"warnings"`
	Error    *cliErrorEntry `json:"error"`
}

func startWorker(t *testing.T, env *execEnv, tweak func(*worker)) *liveWorker {
	t.Helper()
	s, err := store.Open(context.Background(), env.path, store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	cfg := env.cfg
	w := &worker{cfg: &cfg, store: s, engine: engine.New(s, engineOptions...)}
	if tweak != nil {
		tweak(w)
	}
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	stopCtx, stop := context.WithCancel(context.Background())
	hardCtx, cancel := context.WithCancel(context.Background())
	lw := &liveWorker{t: t, in: inW, resps: map[string]workerResponseJSON{}, done: make(chan struct{}), stop: stop, cancel: cancel}
	lw.cond = sync.NewCond(&lw.mu)
	go func() {
		lw.code, lw.err = runWorkerLoop(stopCtx, hardCtx, cancel, inR, outW, w)
		outW.Close()
	}()
	go func() {
		defer close(lw.done)
		sc := bufio.NewScanner(outR)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			var r workerResponseJSON
			if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
				t.Errorf("response is not JSON: %q", sc.Text())
				continue
			}
			lw.mu.Lock()
			if r.ID == "" {
				lw.anon = append(lw.anon, r)
			} else {
				if _, dup := lw.resps[r.ID]; dup {
					t.Errorf("two responses for id %s", r.ID)
				}
				lw.resps[r.ID] = r
			}
			lw.cond.Broadcast()
			lw.mu.Unlock()
		}
		lw.mu.Lock()
		lw.cond.Broadcast()
		lw.mu.Unlock()
	}()
	t.Cleanup(func() { inW.Close(); cancel(); stop() })
	return lw
}

func (lw *liveWorker) send(id, op, params string) {
	lw.t.Helper()
	line := fmt.Sprintf(`{"id":%q,"op":%q,"params":%s}`+"\n", id, op, params)
	if _, err := io.WriteString(lw.in, line); err != nil {
		lw.t.Fatal(err)
	}
}

// wait blocks until the response for id arrives (or the output closes).
func (lw *liveWorker) wait(id string) workerResponseJSON {
	lw.t.Helper()
	lw.mu.Lock()
	defer lw.mu.Unlock()
	for {
		if r, ok := lw.resps[id]; ok {
			return r
		}
		select {
		case <-lw.done:
			lw.t.Fatalf("no response for %s", id)
		default:
		}
		lw.cond.Wait()
	}
}

func (lw *liveWorker) call(id, op, params string) workerResponseJSON {
	lw.t.Helper()
	lw.send(id, op, params)
	return lw.wait(id)
}

func (lw *liveWorker) ok(id, op, params, status string) map[string]any {
	lw.t.Helper()
	r := lw.call(id, op, params)
	if !r.OK || (status != "" && r.Data["status"] != status) {
		lw.t.Fatalf("%s %s: ok=%v data=%v error=%v, want %s", id, op, r.OK, r.Data, r.Error, status)
	}
	return r.Data
}

// finish closes stdin and waits for the loop to exit.
func (lw *liveWorker) finish() {
	lw.in.Close()
	<-lw.done
}

func TestWorker_Session(t *testing.T) {
	env := newExecEnv(t)
	w := startWorker(t, env, nil)
	if r := w.ok("p", "ping", `null`, ""); r["pong"] != true {
		t.Fatal(r)
	}
	if r := w.ok("v", "version", `{}`, ""); r["version"] == nil {
		t.Fatal(r)
	}
	w.ok("c1", "add_custom_character", `{"name_full":"Asuka","gender":"Female","main_media":"Evangelion","rarity":"Mythic"}`, "SUCCESS")
	w.ok("c2", "add_custom_character", `{"name_full":"Rei","gender":"Female","main_media":"Evangelion","rarity":"Epic"}`, "SUCCESS")
	const ug = `"user_id":"u1","group_id":"g1"`
	w.ok("d", "daily", `{`+ug+`}`, "SUCCESS")
	roll := w.ok("r", "roll", `{`+ug+`,"type":"wa"}`, "SUCCESS")
	drop := roll["drop_id"].(string)
	char := roll["character"].(map[string]any)["id"].(float64)
	w.ok("cl", "claim", `{`+ug+`,"drop_id":"`+drop+`"}`, "SUCCESS")
	if h := w.ok("h", "harem", `{`+ug+`}`, "SUCCESS"); h["total_characters"].(float64) != 1 {
		t.Fatal(h)
	}

	out := filepath.Join(t.TempDir(), "card.png")
	c := w.ok("card", "card", fmt.Sprintf(`{"character_id":%d,"name":"Override","format":"png","out":%q}`, int64(char), out), "")
	if c["path"] != out || c["format"] != "png" {
		t.Fatal(c)
	}
	if info, err := os.Stat(out); err != nil || info.Size() != int64(c["bytes"].(float64)) {
		t.Fatal("card file", err)
	}
	w.finish()
	if w.code != 0 || w.err != nil {
		t.Fatalf("exit %d %v", w.code, w.err)
	}
}

func TestWorker_BadRequestsKeepItRunning(t *testing.T) {
	env := newExecEnv(t)
	w := startWorker(t, env, func(w *worker) { w.cfg.MaxLineBytes = 200 })
	io.WriteString(w.in, "not json\n")
	io.WriteString(w.in, `{"id":"big","op":"ping","params":{"x":"`+strings.Repeat("x", 300)+`"}}`+"\n")
	io.WriteString(w.in, "\n   \n")
	cases := map[string]struct {
		op, params string
		code       serrors.Code
	}{
		"unknown":  {"nope", `{}`, serrors.CodeUnknownOp},
		"no-op":    {"", `{}`, serrors.CodeInvalidRequest},
		"field":    {"daily", `{"userId":"u"}`, serrors.CodeInvalidRequest},
		"input":    {"daily", `{"user_id":"","group_id":"g"}`, serrors.CodeInvalidInput},
		"card-out": {"card", `{"name":"x"}`, serrors.CodeInvalidRequest},
		"card-db":  {"card", `{"character_id":42,"out":"x.png"}`, serrors.CodeInvalidInput},
	}
	for id, c := range cases {
		r := w.call(id, c.op, c.params)
		if r.OK || r.Error == nil || r.Error.Code != c.code {
			t.Errorf("%s: %+v, want %s", id, r, c.code)
		}
	}
	w.ok("alive", "ping", `{}`, "")
	w.mu.Lock()
	codes := []serrors.Code{}
	for _, r := range w.anon {
		codes = append(codes, r.Error.Code)
	}
	w.mu.Unlock()
	if fmt.Sprint(codes) != "[ERR_INVALID_REQUEST ERR_INVALID_INPUT]" {
		t.Fatalf("malformed lines answered %v", codes)
	}
	w.finish()
}

func TestWorker_ConcurrentRequestsAndEOF(t *testing.T) {
	env := newExecEnv(t)
	w := startWorker(t, env, func(w *worker) { w.cfg.Concurrency = 4 })
	const n = 40
	for i := range n { // all written before any answer is read: EOF must still drain them
		w.send(fmt.Sprint("d", i), "daily", fmt.Sprintf(`{"user_id":"u%d","group_id":"g1"}`, i))
	}
	w.finish()
	if w.code != 0 || w.err != nil {
		t.Fatalf("exit %d %v", w.code, w.err)
	}
	for i := range n {
		if r := w.resps[fmt.Sprint("d", i)]; !r.OK || r.Data["status"] != "SUCCESS" {
			t.Fatalf("d%d: %+v", i, r)
		}
	}
	var members int
	s, _ := store.Open(context.Background(), env.path, store.Options{})
	s.DB().QueryRow(`SELECT count(*) FROM "Member"`).Scan(&members)
	s.Close()
	if members != n {
		t.Fatalf("%d members, want %d", members, n)
	}
}

// TestWorker_ShutdownAnswersQueuedRequests: after the signal the running card
// finishes, queued cards get ERR_SHUTTING_DOWN and the exit code is 1.
func TestWorker_ShutdownAnswersQueuedRequests(t *testing.T) {
	env := newExecEnv(t)
	w := startWorker(t, env, func(w *worker) { w.cfg.RenderConcurrency = 1 })
	w.ok("c1", "add_custom_character", `{"name_full":"Asuka","rarity":"Mythic"}`, "SUCCESS")
	dir := t.TempDir()
	w.send("slow", "card", fmt.Sprintf(`{"character_id":1000000,"format":"gif","out":%q}`, filepath.Join(dir, "slow.gif")))
	time.Sleep(50 * time.Millisecond) // the card holds the only render slot
	for i := range 3 {
		w.send(fmt.Sprint("q", i), "card", fmt.Sprintf(`{"character_id":1000000,"format":"png","out":%q}`, filepath.Join(dir, fmt.Sprint(i, ".png"))))
	}
	time.Sleep(50 * time.Millisecond)
	w.stop() // SIGINT
	<-w.done
	if r := w.resps["slow"]; !r.OK {
		t.Fatalf("running card: %+v", r)
	}
	for i := range 3 {
		if r := w.resps[fmt.Sprint("q", i)]; r.OK || r.Error.Code != serrors.CodeShuttingDown {
			t.Fatalf("queued q%d: %+v", i, r)
		}
	}
	if w.code != 1 {
		t.Fatalf("exit code %d, want 1", w.code)
	}
}

// TestWorker_RenderQueue: game requests do not wait behind cards, at most
// RenderConcurrency cards render at once, and cards past the queue are refused.
func TestWorker_RenderQueue(t *testing.T) {
	env := newExecEnv(t)
	var wk *worker
	w := startWorker(t, env, func(w *worker) { w.cfg.Concurrency, w.cfg.RenderConcurrency, w.cfg.RenderQueue, wk = 2, 2, 3, w })
	w.ok("c1", "add_custom_character", `{"name_full":"Asuka","rarity":"Mythic"}`, "SUCCESS")
	dir := t.TempDir()
	for i := range 7 { // 2 render, 3 wait, 2 are refused
		w.send(fmt.Sprint("card", i), "card", fmt.Sprintf(`{"character_id":1000000,"format":"gif","out":%q}`, filepath.Join(dir, fmt.Sprint(i, ".gif"))))
	}
	time.Sleep(50 * time.Millisecond)
	p := w.ok("ping", "ping", `{}`, "")
	if p["cards_rendering"] != float64(2) || p["cards_queued"] != float64(3) {
		t.Fatalf("ping while busy: %v", p)
	}
	start := time.Now()
	w.ok("daily", "daily", `{"user_id":"u","group_id":"g"}`, "SUCCESS")
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("daily waited %v behind the cards", took)
	}
	w.mu.Lock()
	cardsDone := 0
	for i := range 7 {
		if r, ok := w.resps[fmt.Sprint("card", i)]; ok && r.OK {
			cardsDone++
		}
	}
	w.mu.Unlock()
	if cardsDone == 5 {
		t.Fatal("every card finished before the daily: the check would prove nothing")
	}

	ok, full := 0, 0
	for i := range 7 {
		r := w.wait(fmt.Sprint("card", i))
		switch {
		case r.OK:
			ok++
		case r.Error.Code == serrors.CodeQueueFull:
			full++
		default:
			t.Fatalf("card%d: %+v", i, r)
		}
	}
	if ok != 5 || full != 2 {
		t.Fatalf("%d cards rendered, %d refused; want 5 and 2", ok, full)
	}
	if m := wk.maxRendering.Load(); m != 2 {
		t.Fatalf("at most %d cards rendered at once, want 2", m)
	}
	if p := w.ok("ping2", "ping", `{}`, ""); p["cards_rendering"] != float64(0) || p["cards_queued"] != float64(0) {
		t.Fatalf("ping when idle: %v", p)
	}
	w.finish()
}

// dropRows inserts drops (and their luma reactions) expiring at expiresAt.
func dropRows(t *testing.T, env *execEnv, prefix string, n int, expiresAt time.Time) {
	t.Helper()
	s, err := store.Open(context.Background(), env.path, store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, q := range []string{`INSERT OR IGNORE INTO "Group" ("id", "createdAt") VALUES ('g', 0)`,
		`INSERT OR IGNORE INTO "User" ("id", "createdAt") VALUES ('u', 0)`,
		`INSERT OR IGNORE INTO "Character" ("id", "nameFull", "rarity", "updatedAt") VALUES (1, 'Asuka', 'Mythic', 0)`} {
		if _, err := s.DB().Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	for i := range n {
		id := fmt.Sprint(prefix, i)
		if _, err := s.DB().Exec(`INSERT INTO "ActiveDrop" ("id", "groupId", "userId", "characterId", "createdAt", "expiresAt") VALUES (?, 'g', 'u', 1, 0, ?)`,
			id, expiresAt.UnixMilli()); err != nil {
			t.Fatal(err)
		}
		if _, err := s.DB().Exec(`INSERT INTO "LumaDrop" ("id", "groupId", "characterId", "lumaValue", "expiresAt") VALUES (?, 'g', 1, 5, ?)`,
			id, expiresAt.UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
}

func dropCount(t *testing.T, env *execEnv) int {
	t.Helper()
	s, err := store.Open(context.Background(), env.path, store.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var n int
	s.DB().QueryRow(`SELECT (SELECT count(*) FROM "ActiveDrop") + (SELECT count(*) FROM "LumaDrop")`).Scan(&n)
	return n
}

func TestWorker_ExpiresDrops(t *testing.T) {
	env := newExecEnv(t)
	dropRows(t, env, "old", 3, time.Now().Add(-time.Hour))
	dropRows(t, env, "live", 2, time.Now().Add(time.Hour))

	w := startWorker(t, env, func(w *worker) { w.cfg.ExpireInterval = 50 * time.Millisecond })
	deadline := time.Now().Add(5 * time.Second)
	for dropCount(t, env) != 4 && time.Now().Before(deadline) { // the run at start
		time.Sleep(10 * time.Millisecond)
	}
	if n := dropCount(t, env); n != 4 {
		t.Fatalf("%d drop rows after the first run, want the 4 live ones", n)
	}
	dropRows(t, env, "later", 2, time.Now().Add(-time.Minute)) // no request: the timer must take them
	for dropCount(t, env) != 4 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := dropCount(t, env); n != 4 {
		t.Fatalf("%d drop rows, the periodic run did not delete the later ones", n)
	}
	p := w.ok("ping", "ping", `{}`, "")
	le, ok := p["last_expire"].(map[string]any)
	if !ok || le["at"] == nil || le["error"] != nil {
		t.Fatalf("ping last_expire: %v", p["last_expire"])
	}
	w.finish()
}

func TestWorker_ExpiryOffAndShutdown(t *testing.T) {
	env := newExecEnv(t)
	dropRows(t, env, "old", 2, time.Now().Add(-time.Hour))
	w := startWorker(t, env, func(w *worker) { w.cfg.ExpireInterval = 0 })
	if p := w.ok("ping", "ping", `{}`, ""); p["last_expire"] != nil {
		t.Fatalf("expiry ran with interval 0: %v", p["last_expire"])
	}
	w.finish()
	if n := dropCount(t, env); n != 4 {
		t.Fatalf("%d drop rows, want the 4 untouched", n)
	}

	// a long interval must not hold the shutdown
	w = startWorker(t, env, func(w *worker) { w.cfg.ExpireInterval = time.Hour })
	w.ok("ping", "ping", `{}`, "")
	start := time.Now()
	w.finish()
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("EOF took %v with an hourly expiry timer", took)
	}
	if n := dropCount(t, env); n != 0 {
		t.Fatalf("%d drop rows after the run at start", n)
	}
}
