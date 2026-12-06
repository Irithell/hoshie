package main

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/Irithell/hoshie/internal/avatar"
	"github.com/Irithell/hoshie/internal/config"
	"github.com/Irithell/hoshie/internal/engine"
	serrors "github.com/Irithell/hoshie/internal/errors"
	"github.com/Irithell/hoshie/internal/netclient"
	"github.com/Irithell/hoshie/internal/store"
)

// runCatalog: hoshie catalog export|import.
func runCatalog(cfg *config.Config, args []string, stdin io.Reader, out io.Writer) error {
	if len(args) == 0 {
		return serrors.New(serrors.CodeInvalidRequest, "catalog needs a subcommand: export, import, template, add, stats or check-images")
	}
	switch args[0] {
	case "template":
		return runCatalogTemplate(cfg, args[1:], out)
	case "add":
		return runCatalogAdd(cfg, args[1:], stdin, out)
	case "stats":
		return runCatalogStats(cfg, args[1:], out)
	case "check-images":
		return runCatalogCheckImages(cfg, args[1:], out)
	case "export":
		return runCatalogExport(cfg, args[1:], out)
	case "import":
		return runCatalogImport(cfg, args[1:], stdin, out)
	}
	return serrors.New(serrors.CodeInvalidRequest, fmt.Sprintf("unknown catalog subcommand: %s", args[0]))
}

func runCatalogExport(cfg *config.Config, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("catalog export", flag.ContinueOnError)
	outPath := fs.String("out", "", "")
	filters := bindFilterFlags(fs)
	if err := parseFlags(fs, cfg, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return serrors.New(serrors.CodeInvalidRequest, fmt.Sprintf("unexpected argument: %s", fs.Arg(0)))
	}
	if *outPath == "" {
		return serrors.New(serrors.CodeInvalidRequest, "--out is required (- for stdout)")
	}
	f, err := filters()
	if err != nil {
		return err
	}

	ctx := context.Background() // catalog maintenance is not bounded by the per-operation timeout
	s, err := openStore(ctx, cfg, false)
	if err != nil {
		return err
	}
	defer s.Close()
	start := time.Now()

	w, commit, err := createOutput(*outPath)
	if err != nil {
		return err
	}
	gz := gzip.NewWriter(w)
	res, err := engine.New(s).ExportCatalog(ctx, f, gz)
	if err == nil {
		err = gz.Close()
	}
	if err = commit(err); err != nil {
		return err
	}
	data := map[string]any{"status": res.Status, "characters": res.Characters, "sha256": res.SHA256, "out": *outPath,
		"elapsed_ms": time.Since(start).Milliseconds()}
	if *outPath != "-" {
		if info, err := os.Stat(*outPath); err == nil {
			data["bytes"] = info.Size()
		}
		writeJSON(out, cliResponse{OK: true, Data: data}, cfg.Pretty)
	}
	return nil
}

// createOutput opens path for writing (stdout for "-") through a temporary
// file renamed on success, so a failed export leaves no partial pack.
func createOutput(path string) (io.Writer, func(error) error, error) {
	if path == "-" {
		bw := bufio.NewWriter(os.Stdout)
		return bw, func(err error) error {
			if err != nil {
				return err
			}
			return bw.Flush()
		}, nil
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".hoshie-*.tmp")
	if err != nil {
		return nil, nil, serrors.Wrap(serrors.CodeOutputIO, "cannot write output", err)
	}
	commit := func(err error) error {
		if err == nil {
			err = tmp.Chmod(0o644)
		}
		if cerr := tmp.Close(); err == nil {
			err = cerr
		}
		if err == nil {
			err = os.Rename(tmp.Name(), path)
		}
		if err != nil {
			os.Remove(tmp.Name())
			var app *serrors.AppError
			if !errors.As(err, &app) {
				err = serrors.Wrap(serrors.CodeOutputIO, "cannot write output", err)
			}
		}
		return err
	}
	return tmp, commit, nil
}

// openPack reads a pack file ("-" for stdin), gzipped or plain JSON Lines.
func openPack(path string, stdin io.Reader) (io.Reader, func(), error) {
	var r io.Reader = stdin
	closeFn := func() {}
	if path != "-" {
		f, err := os.Open(path)
		if err != nil {
			return nil, nil, serrors.Wrap(serrors.CodeInvalidInput, "cannot read the pack", err)
		}
		r, closeFn = f, func() { f.Close() }
	}
	br := bufio.NewReader(r)
	if magic, _ := br.Peek(2); len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, err := gzip.NewReader(br)
		if err != nil {
			closeFn()
			return nil, nil, serrors.Wrap(serrors.CodeInvalidInput, "invalid gzip in the pack", err)
		}
		return gz, closeFn, nil
	}
	return br, closeFn, nil
}

func runCatalogImport(cfg *config.Config, args []string, stdin io.Reader, out io.Writer) error {
	fs := flag.NewFlagSet("catalog import", flag.ContinueOnError)
	dryRun := fs.Bool("dry-run", false, "")
	noBackup := fs.Bool("no-backup", false, "")
	if err := parseFlags(fs, cfg, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return serrors.New(serrors.CodeInvalidRequest, "catalog import takes exactly one pack (- for stdin)")
	}
	ctx := context.Background() // catalog maintenance is not bounded by the per-operation timeout
	s, err := openStore(ctx, cfg, false)
	if err != nil {
		return err
	}
	defer s.Close()
	backup := ""
	if !*noBackup {
		backup = fmt.Sprintf("%s.before-import-%s.db", s.Path(), time.Now().Format("20060102-150405"))
	}
	res, err := importPack(ctx, s, fs.Arg(0), stdin, engine.ImportOptions{DryRun: *dryRun, Backup: backup})
	if err != nil {
		return err
	}
	writeJSON(out, cliResponse{OK: true, Data: res}, cfg.Pretty)
	return nil
}

type importData struct {
	engine.ImportResult
	ElapsedMs int64 `json:"elapsed_ms"`
}

func importPack(ctx context.Context, s *store.Store, path string, stdin io.Reader, opts engine.ImportOptions) (importData, error) {
	start := time.Now()
	if path == "-" { // the import reads the pack twice (check, then apply): keep stdin in a file
		tmp, err := os.CreateTemp("", "hoshie-pack-*")
		if err != nil {
			return importData{}, serrors.Wrap(serrors.CodeOutputIO, "cannot buffer the pack from stdin", err)
		}
		defer os.Remove(tmp.Name())
		_, err = io.Copy(tmp, stdin)
		if cerr := tmp.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return importData{}, serrors.Wrap(serrors.CodeInvalidInput, "cannot read the pack from stdin", err)
		}
		path = tmp.Name()
	}
	open := func() (io.ReadCloser, error) {
		r, closeFn, err := openPack(path, nil)
		if err != nil {
			return nil, err
		}
		return readCloser{r, closeFn}, nil
	}
	res, err := engine.New(s).ImportCatalog(ctx, s, open, opts)
	if err != nil {
		return importData{}, err
	}
	return importData{ImportResult: res, ElapsedMs: time.Since(start).Milliseconds()}, nil
}

type readCloser struct {
	io.Reader
	closeFn func()
}

func (r readCloser) Close() error { r.closeFn(); return nil }

// WarnPossibleDuplicate reports an added character whose name and main series
// match an existing one (it was added anyway).
const WarnPossibleDuplicate = "WARN_POSSIBLE_DUPLICATE"

func runCatalogTemplate(cfg *config.Config, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("catalog template", flag.ContinueOnError)
	if err := parseFlags(fs, cfg, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return serrors.New(serrors.CodeInvalidRequest, fmt.Sprintf("unexpected argument: %s", fs.Arg(0)))
	}
	writeJSON(out, cliResponse{OK: true, Data: map[string]any{"fields": engine.Contract, "example": engine.ContractExample()}}, cfg.Pretty)
	return nil
}

// runCatalogAdd: hoshie catalog add --params file|- with one character or a list.
func runCatalogAdd(cfg *config.Config, args []string, stdin io.Reader, out io.Writer) error {
	fs := flag.NewFlagSet("catalog add", flag.ContinueOnError)
	paramsPath := fs.String("params", "", "")
	if err := parseFlags(fs, cfg, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return serrors.New(serrors.CodeInvalidRequest, fmt.Sprintf("unexpected argument: %s", fs.Arg(0)))
	}
	if *paramsPath == "" {
		return serrors.New(serrors.CodeInvalidRequest, "--params is required (a file or - for stdin)")
	}
	raw, err := readParams(*paramsPath, stdin)
	if err != nil {
		return err
	}
	var list []engine.AddCharacterInput
	if trimmed := strings.TrimSpace(string(raw)); strings.HasPrefix(trimmed, "[") {
		err = decodeStrict(raw, &list)
	} else {
		var one engine.AddCharacterInput
		err = decodeStrict(raw, &one)
		list = []engine.AddCharacterInput{one}
	}
	if err != nil {
		return err
	}
	ctx := context.Background()
	s, err := openStore(ctx, cfg, false)
	if err != nil {
		return err
	}
	defer s.Close()
	res, err := engine.New(s).AddCharacters(ctx, list)
	if err != nil {
		return err
	}
	var warnings []warning
	for _, d := range res.PossibleDuplicates {
		warnings = append(warnings, warning{Code: WarnPossibleDuplicate, Message: fmt.Sprintf(
			"character %d (id %d) has the name and main series of %v; added anyway", d.Index, d.ID, d.Existing)})
	}
	writeJSON(out, cliResponse{OK: true, Data: res, Warnings: warnings}, cfg.Pretty)
	return nil
}

// bindFilterFlags adds --gender, --rarity, --media and --filters (any
// search_list filter as JSON; the other flags override it).
func bindFilterFlags(fs *flag.FlagSet) func() (engine.SearchFilters, error) {
	filtersJSON := fs.String("filters", "", "")
	gender := fs.String("gender", "", "")
	rarity := fs.String("rarity", "", "")
	media := fs.String("media", "", "")
	return func() (engine.SearchFilters, error) {
		var f engine.SearchFilters
		if *filtersJSON != "" {
			if err := decodeStrict([]byte(*filtersJSON), &f); err != nil {
				return f, err
			}
		}
		for _, o := range []struct{ dst, v *string }{{&f.Gender, gender}, {&f.Rarity, rarity}, {&f.MainMedia, media}} {
			if *o.v != "" {
				*o.dst = *o.v
			}
		}
		return f, nil
	}
}

func runCatalogStats(cfg *config.Config, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("catalog stats", flag.ContinueOnError)
	filters := bindFilterFlags(fs)
	top := fs.Int("top", 20, "")
	if err := parseFlags(fs, cfg, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return serrors.New(serrors.CodeInvalidRequest, fmt.Sprintf("unexpected argument: %s", fs.Arg(0)))
	}
	f, err := filters()
	if err != nil {
		return err
	}
	ctx := context.Background()
	s, err := openStore(ctx, cfg, false)
	if err != nil {
		return err
	}
	defer s.Close()
	start := time.Now()
	res, err := engine.New(s).CatalogStats(ctx, f, *top)
	if err != nil {
		return err
	}
	writeJSON(out, cliResponse{OK: true, Data: map[string]any{"stats": res, "elapsed_ms": time.Since(start).Milliseconds()}}, cfg.Pretty)
	return nil
}

type checkedImage struct {
	engine.ImageTarget
	Outcome string `json:"outcome"`
	Detail  string `json:"detail,omitempty"`
}

const maxCheckConcurrency = 16

// runCatalogCheckImages checks a random sample of card images (or all with
// --all) with at most --concurrency requests at a time. It reports, never fixes.
func runCatalogCheckImages(cfg *config.Config, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("catalog check-images", flag.ContinueOnError)
	filters := bindFilterFlags(fs)
	sample := fs.Int("sample", 200, "")
	all := fs.Bool("all", false, "")
	concurrency := fs.Int("concurrency", 4, "")
	outPath := fs.String("out", "", "")
	if err := parseFlags(fs, cfg, args); err != nil {
		return err
	}
	switch {
	case fs.NArg() > 0:
		return serrors.New(serrors.CodeInvalidRequest, fmt.Sprintf("unexpected argument: %s", fs.Arg(0)))
	case *concurrency < 1 || *concurrency > maxCheckConcurrency:
		return serrors.New(serrors.CodeInvalidInput, fmt.Sprintf("--concurrency must be 1 to %d", maxCheckConcurrency))
	case !*all && *sample < 1:
		return serrors.New(serrors.CodeInvalidInput, "--sample must be 1 or more (or use --all)")
	}
	f, err := filters()
	if err != nil {
		return err
	}
	ctx := context.Background()
	s, err := openStore(ctx, cfg, false)
	if err != nil {
		return err
	}
	n := *sample
	if *all {
		n = 0
	}
	targets, err := engine.New(s).ImageTargets(ctx, f, n)
	s.Close()
	if err != nil {
		return err
	}

	start := time.Now()
	results := make([]checkedImage, len(targets))
	sem := make(chan struct{}, *concurrency)
	var wg sync.WaitGroup
	for i, t := range targets {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			c, cancel := withTimeout(cfg.AvatarTimeout)
			defer cancel()
			outcome, detail := avatar.Check(c, netclient.Shared(), t.URL)
			results[i] = checkedImage{t, outcome, detail}
		}()
	}
	wg.Wait()

	counts := map[string]int{}
	broken := []checkedImage{}
	for _, r := range results {
		counts[r.Outcome]++
		if r.Outcome != avatar.CheckOK && r.Outcome != avatar.CheckPlaceholder {
			broken = append(broken, r)
		}
	}
	data := map[string]any{"checked": len(results), "sampled": !*all, "counts": counts, "broken": broken,
		"elapsed_ms": time.Since(start).Milliseconds()}
	if *outPath != "" { // every image that is not ok, placeholders included, one per line
		w, commit, err := createOutput(*outPath)
		if err != nil {
			return err
		}
		enc := json.NewEncoder(w)
		enc.SetEscapeHTML(false)
		for _, r := range results {
			if r.Outcome != avatar.CheckOK {
				enc.Encode(r)
			}
		}
		if err := commit(nil); err != nil {
			return err
		}
		data["out"] = *outPath
	}
	writeJSON(out, cliResponse{OK: true, Data: data}, cfg.Pretty)
	return nil
}
