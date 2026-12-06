package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Irithell/hoshie/internal/card"
	"github.com/Irithell/hoshie/internal/config"
	"github.com/Irithell/hoshie/internal/engine"
	serrors "github.com/Irithell/hoshie/internal/errors"
	"github.com/Irithell/hoshie/internal/fontset"
	"github.com/Irithell/hoshie/internal/store"
)

// The worker protocol follows sonik's: one JSON request per line on stdin, one
// JSON response per line on stdout, matched by id, handled concurrently.

type workerRequest struct {
	ID     string          `json:"id"`
	Op     string          `json:"op"`
	Params json.RawMessage `json:"params"`
}

type workerResponse struct {
	ID       string         `json:"id,omitempty"`
	OK       bool           `json:"ok"`
	Data     any            `json:"data,omitempty"`
	Warnings []warning      `json:"warnings,omitempty"`
	Error    *cliErrorEntry `json:"error,omitempty"`
}

func errorResponse(id string, err error) workerResponse {
	return workerResponse{ID: id, Error: &cliErrorEntry{Code: serrors.ExtractCode(err), Message: err.Error()}}
}

// worker holds what every request shares: the database, the engine (with its
// catalog) and the fonts, opened once.
type worker struct {
	cfg    *config.Config
	store  *store.Store
	engine *engine.Engine

	cards        atomic.Int64 // cards running or waiting for a render slot
	rendering    atomic.Int64 // cards rendering now
	maxRendering atomic.Int64 // most cards ever rendering at once
	lastExpire   atomic.Pointer[expireStatus]

	fontsOnce sync.Once
	fonts     *card.Fonts
	fontsRep  fontset.Report
	fontsErr  error
}

func (w *worker) loadFonts() (*card.Fonts, fontset.Report, error) {
	w.fontsOnce.Do(func() {
		w.fonts, w.fontsRep, w.fontsErr = fontset.Load(fontset.Options{Pak: w.cfg.FontPak, NoSystem: !w.cfg.SystemFonts})
	})
	return w.fonts, w.fontsRep, w.fontsErr
}

// expireStatus is the last periodic expiry, reported by ping.
type expireStatus struct {
	At               int64  `json:"at"` // epoch ms
	DropsExpired     int64  `json:"drops_expired"`
	LumaDropsExpired int64  `json:"luma_drops_expired"`
	Error            string `json:"error,omitempty"`
}

// expireLoop deletes expired drops now and every cfg.ExpireInterval until stop;
// a run already started finishes (it is one short transaction).
func (w *worker) expireLoop(ctx context.Context, stop <-chan struct{}) {
	if w.cfg.ExpireInterval <= 0 {
		return
	}
	t := time.NewTicker(w.cfg.ExpireInterval)
	defer t.Stop()
	for {
		r, err := w.engine.ExpireDrops(ctx)
		st := &expireStatus{At: time.Now().UnixMilli(), DropsExpired: r.DropsExpired, LumaDropsExpired: r.LumaDropsExpired}
		if err != nil {
			st.Error = err.Error()
		}
		w.lastExpire.Store(st)
		select {
		case <-t.C:
		case <-stop:
			return
		}
	}
}

// handle runs one request within the per-request timeout.
func (w *worker) handle(ctx context.Context, req workerRequest) workerResponse {
	if w.cfg.ProcessTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, w.cfg.ProcessTimeout)
		defer cancel()
	}
	params := []byte(req.Params)
	if len(bytes.TrimSpace(params)) == 0 || string(bytes.TrimSpace(params)) == "null" {
		params = []byte("{}")
	}
	var data any
	var warnings []warning
	var err error
	switch req.Op {
	case "ping":
		running := w.rendering.Load()
		data = map[string]any{"pong": true, "cards_rendering": running, "cards_queued": max(w.cards.Load()-running, 0),
			"last_expire": w.lastExpire.Load()}
	case "version":
		data = versionPayload()
	case "card":
		data, warnings, err = w.card(ctx, params)
	case "":
		err = serrors.New(serrors.CodeInvalidRequest, "op is required")
	default:
		o, ok := operations[req.Op]
		if !ok {
			err = serrors.New(serrors.CodeUnknownOp, fmt.Sprintf("unknown operation %q", req.Op))
			break
		}
		data, err = o.run(ctx, w.engine, params)
	}
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			err = serrors.Wrap(serrors.CodeProcessTimeout, req.Op+" did not finish in time", err)
		} else if errors.Is(ctx.Err(), context.Canceled) {
			err = serrors.Wrap(serrors.CodeShuttingDown, "worker is shutting down", err)
		}
		return errorResponse(req.ID, err)
	}
	return workerResponse{ID: req.ID, OK: true, Data: data, Warnings: warnings}
}

// cardRequest is the card op: the fields of hoshie card (or a character_id whose
// catalog fields the other fields override), the format and the output file.
type cardRequest struct {
	cardInput
	CharacterID int64  `json:"character_id"`
	Format      string `json:"format"`
	Out         string `json:"out"`
}

func decodeStrict(params []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(params))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return serrors.Wrap(serrors.CodeInvalidRequest, "invalid params", err)
	}
	if dec.More() {
		return serrors.New(serrors.CodeInvalidRequest, "invalid params: more than one JSON value")
	}
	return nil
}

func (w *worker) card(ctx context.Context, params []byte) (any, []warning, error) {
	var req cardRequest
	if err := decodeStrict(params, &req); err != nil {
		return nil, nil, err
	}
	if req.CharacterID < 0 {
		return nil, nil, serrors.New(serrors.CodeInvalidInput, "character_id must be a character id")
	}
	if req.CharacterID != 0 {
		base, err := characterCard(ctx, w.store, req.CharacterID)
		if err != nil {
			return nil, nil, err
		}
		req.cardInput = base
		_ = decodeStrict(params, &req) // fields given in params override the catalog's
	}
	if req.Out == "" {
		return nil, nil, serrors.New(serrors.CodeInvalidRequest, "out is required")
	}
	if req.Format == "" {
		req.Format = string(card.FormatMP4)
	}
	f, err := card.ParseFormat(req.Format)
	if err != nil {
		return nil, nil, err
	}
	if err := req.cardInput.validate(); err != nil {
		return nil, nil, err
	}
	fonts, rep, err := w.loadFonts()
	if err != nil {
		return nil, nil, err
	}
	n := w.rendering.Add(1)
	defer w.rendering.Add(-1)
	for m := w.maxRendering.Load(); n > m && !w.maxRendering.CompareAndSwap(m, n); m = w.maxRendering.Load() {
	}
	data, warnings, err := renderCard(w.cfg, fonts, rep, req.cardInput, f, req.Out)
	return data, warnings, err
}

// runWorker: hoshie worker [flags]. The database must exist (as for exec).
func runWorker(cfg *config.Config, args []string, stdin io.Reader, stdout io.Writer) error {
	fs := flag.NewFlagSet("worker", flag.ContinueOnError)
	fs.IntVar(&cfg.Concurrency, "concurrency", cfg.Concurrency, "")
	fs.IntVar(&cfg.RenderConcurrency, "render-concurrency", cfg.RenderConcurrency, "")
	fs.IntVar(&cfg.RenderQueue, "render-queue", cfg.RenderQueue, "")
	fs.Int64Var(&cfg.MaxLineBytes, "max-line-bytes", cfg.MaxLineBytes, "")
	fs.Var((*msDurationValue)(&cfg.ShutdownTimeout), "shutdown-timeout-ms", "")
	fs.Var((*msDurationValue)(&cfg.ExpireInterval), "expire-interval-ms", "")
	if err := parseFlags(fs, cfg, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return serrors.New(serrors.CodeInvalidRequest, fmt.Sprintf("unexpected argument: %s", fs.Arg(0)))
	}
	s, err := openStore(context.Background(), cfg, false)
	if err != nil {
		return err
	}
	defer s.Close()
	w := &worker{cfg: cfg, store: s, engine: engine.New(s, engineOptions...)}

	stopReading, cancelRead := context.WithCancel(context.Background())
	defer cancelRead()
	hardCtx, hardCancel := context.WithCancel(context.Background())
	defer hardCancel()
	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)
	go func() { // first signal stops reading, second one forces the shutdown
		select {
		case <-sigCh:
			cancelRead()
		case <-hardCtx.Done():
			return
		}
		select {
		case <-sigCh:
			hardCancel()
		case <-hardCtx.Done():
		}
	}()

	code, err := runWorkerLoop(stopReading, hardCtx, hardCancel, stdin, stdout, w)
	if err != nil {
		return err
	}
	if code != 0 {
		os.Exit(code)
	}
	return nil
}

type readLineResult struct {
	line    string
	tooLong bool
	err     error
}

// readLineWithLimit reads one line, discarding it (tooLong) past maxLineBytes.
func readLineWithLimit(r *bufio.Reader, maxLineBytes int64) (string, bool, error) {
	var buf []byte
	exceeded := false
	for {
		frag, err := r.ReadSlice('\n')
		if !exceeded {
			if maxLineBytes > 0 && int64(len(buf))+int64(len(frag)) > maxLineBytes {
				exceeded, buf = true, nil
			} else {
				buf = append(buf, frag...)
			}
		}
		if err == nil {
			break
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if err == io.EOF {
			if len(buf) == 0 && !exceeded {
				return "", false, io.EOF
			}
			break
		}
		return "", false, err
	}
	if exceeded {
		return "", true, nil
	}
	return strings.TrimSpace(string(buf)), false, nil
}

// runWorkerLoop reads requests until EOF or stopReading, runs them with at most
// cfg.Concurrency game requests and cfg.RenderConcurrency cards at a time (cards
// beyond cfg.RenderQueue waiting get ERR_QUEUE_FULL at once, so game requests
// never wait behind renders) and writes each response as it finishes. After a
// signal it waits for running requests up to cfg.ShutdownTimeout and answers the
// rest with ERR_SHUTTING_DOWN; the exit code is 1 when any request got it.
func runWorkerLoop(stopReading, hardCtx context.Context, hardCancel context.CancelFunc, in io.Reader, out io.Writer, w *worker) (int, error) {
	bufOut := bufio.NewWriter(out)
	var outMu sync.Mutex
	write := func(r workerResponse) {
		outMu.Lock()
		writeJSON(bufOut, r, false)
		_ = bufOut.Flush()
		outMu.Unlock()
	}

	sem := make(chan struct{}, w.cfg.Concurrency)
	renderSem := make(chan struct{}, w.cfg.RenderConcurrency)
	cardLimit := int64(w.cfg.RenderConcurrency + w.cfg.RenderQueue)
	var wg sync.WaitGroup
	var shutdownFailure atomic.Bool
	shuttingDown := func(id string) {
		shutdownFailure.Store(true)
		write(errorResponse(id, serrors.New(serrors.CodeShuttingDown, "worker is shutting down")))
	}

	stopMaint := make(chan struct{})
	maintDone := make(chan struct{})
	go func() { w.expireLoop(hardCtx, stopMaint); close(maintDone) }()

	lines := make(chan readLineResult)
	go func() {
		defer close(lines)
		reader := bufio.NewReaderSize(in, 64*1024)
		for {
			line, tooLong, err := readLineWithLimit(reader, w.cfg.MaxLineBytes)
			if err == io.EOF {
				return
			}
			select {
			case lines <- readLineResult{line, tooLong, err}:
			case <-stopReading.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()

	var readErr error
	signaled := false
read:
	for {
		select {
		case <-stopReading.Done():
			signaled = true
			break read
		case res, ok := <-lines:
			if !ok {
				break read
			}
			if res.err != nil {
				readErr = serrors.Wrap(serrors.CodeInvalidRequest, "worker stdin read failed", res.err)
				break read
			}
			if res.tooLong {
				write(errorResponse("", serrors.New(serrors.CodeInvalidInput, fmt.Sprintf("request line is longer than %d bytes", w.cfg.MaxLineBytes))))
				continue
			}
			if res.line == "" {
				continue
			}
			var req workerRequest
			if err := json.Unmarshal([]byte(res.line), &req); err != nil {
				write(errorResponse("", serrors.Wrap(serrors.CodeInvalidRequest, "invalid JSON request", err)))
				continue
			}
			wg.Add(1)
			go func(r workerRequest) {
				defer wg.Done()
				if stopReading.Err() != nil {
					shuttingDown(r.ID)
					return
				}
				slot := sem
				leaveQueue := func() {}
				if r.Op == "card" {
					if w.cards.Add(1) > cardLimit {
						w.cards.Add(-1)
						write(errorResponse(r.ID, serrors.New(serrors.CodeQueueFull, fmt.Sprintf("render queue is full (%d cards)", cardLimit))))
						return
					}
					leaveQueue = func() { w.cards.Add(-1) }
					slot = renderSem
				}
				select {
				case slot <- struct{}{}:
				case <-stopReading.Done():
					leaveQueue()
					shuttingDown(r.ID)
					return
				}
				resp := w.handle(hardCtx, r)
				// Free the slot and the queue place before answering: a client that reacts to this response
				// (a ping, the next card) must already see them free.
				<-slot
				leaveQueue()
				if !resp.OK && resp.Error.Code == serrors.CodeShuttingDown {
					shutdownFailure.Store(true)
				}
				write(resp)
			}(req)
		}
	}
	if stopReading.Err() != nil {
		signaled = true
	}
	close(stopMaint)
	<-maintDone

	if signaled {
		done := make(chan struct{})
		go func() { wg.Wait(); close(done) }()
		var timeout <-chan time.Time
		if w.cfg.ShutdownTimeout > 0 {
			t := time.NewTimer(w.cfg.ShutdownTimeout)
			defer t.Stop()
			timeout = t.C
		}
		select {
		case <-done:
		case <-timeout:
			hardCancel()
			<-done
		case <-hardCtx.Done():
			<-done
		}
	} else {
		wg.Wait()
	}

	outMu.Lock()
	_ = bufOut.Flush()
	outMu.Unlock()
	if readErr != nil {
		return 1, readErr
	}
	if signaled && shutdownFailure.Load() {
		return 1, nil
	}
	return 0, nil
}
