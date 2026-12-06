package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/Irithell/hoshie/internal/config"
	"github.com/Irithell/hoshie/internal/engine"
	serrors "github.com/Irithell/hoshie/internal/errors"
	"github.com/Irithell/hoshie/internal/store"
)

// runDB manages the game database: check, backup, init and migrate.
func runDB(cfg *config.Config, args []string, stdin io.Reader, out io.Writer) error {
	if len(args) == 0 {
		return serrors.New(serrors.CodeInvalidRequest, "db needs a subcommand: check, backup, init or migrate")
	}
	sub, args := args[0], args[1:]
	fs := flag.NewFlagSet("db "+sub, flag.ContinueOnError)
	catalog := fs.String("catalog", "", "") // init only
	if err := parseFlags(fs, cfg, args); err != nil {
		return err
	}
	ctx, cancel := withTimeout(cfg.ProcessTimeout)
	defer cancel()
	start := time.Now()

	switch sub {
	case "check":
		if fs.NArg() > 0 {
			return serrors.New(serrors.CodeInvalidRequest, fmt.Sprintf("unexpected argument: %s", fs.Arg(0)))
		}
		s, err := openStore(ctx, cfg, false)
		if err != nil {
			return err
		}
		defer s.Close()
		counts, err := s.Check(ctx)
		if err != nil {
			return err
		}
		writeJSON(out, cliResponse{OK: true, Data: map[string]any{
			"path": s.Path(), "schema_version": store.SchemaVersion, "rows": counts, "elapsed_ms": time.Since(start).Milliseconds(),
		}}, cfg.Pretty)
	case "backup":
		if fs.NArg() != 1 {
			return serrors.New(serrors.CodeInvalidRequest, "db backup takes exactly one destination file")
		}
		s, err := openStore(ctx, cfg, false)
		if err != nil {
			return err
		}
		defer s.Close()
		if err := s.Backup(ctx, fs.Arg(0)); err != nil {
			return err
		}
		info, err := os.Stat(fs.Arg(0))
		if err != nil {
			return serrors.Wrap(serrors.CodeStoreIO, "cannot read the backup", err)
		}
		writeJSON(out, cliResponse{OK: true, Data: map[string]any{
			"path": s.Path(), "backup": fs.Arg(0), "bytes": info.Size(), "elapsed_ms": time.Since(start).Milliseconds(),
		}}, cfg.Pretty)
	case "init":
		if fs.NArg() > 0 {
			return serrors.New(serrors.CodeInvalidRequest, fmt.Sprintf("unexpected argument: %s", fs.Arg(0)))
		}
		if cfg.DBPath == "" {
			return serrors.New(serrors.CodeInvalidConfig, "no database: pass --db or set HOSHIE_DB_PATH")
		}
		if _, err := os.Stat(cfg.DBPath); err == nil {
			return serrors.New(serrors.CodeInvalidRequest, "database already exists: "+cfg.DBPath)
		}
		s, err := openStore(ctx, cfg, true)
		if err != nil {
			return err
		}
		defer s.Close()
		data := map[string]any{"path": s.Path(), "schema_version": store.SchemaVersion}
		if *catalog != "" {
			res, err := importPack(context.Background(), s, *catalog, stdin, engine.ImportOptions{}) // not bounded by the per-operation timeout
			if err != nil {
				s.Close()
				os.Remove(s.Path()) // a database without its catalog is not what was asked for
				return err
			}
			data["catalog"] = res
		}
		data["elapsed_ms"] = time.Since(start).Milliseconds()
		writeJSON(out, cliResponse{OK: true, Data: data}, cfg.Pretty)
	case "migrate":
		if fs.NArg() > 0 {
			return serrors.New(serrors.CodeInvalidRequest, fmt.Sprintf("unexpected argument: %s", fs.Arg(0)))
		}
		if cfg.DBPath == "" {
			return serrors.New(serrors.CodeInvalidConfig, "no database: pass --db or set HOSHIE_DB_PATH")
		}
		ctx := context.Background() // the backup of a large database is not bounded by the per-operation timeout
		s, err := store.Open(ctx, cfg.DBPath, store.Options{Migrate: true})
		if err != nil {
			return err
		}
		defer s.Close()
		backup := fmt.Sprintf("%s.before-migrate-%s.db", s.Path(), time.Now().Format("20060102-150405"))
		from, err := s.Migrate(ctx, backup)
		if err != nil {
			return err
		}
		data := map[string]any{"path": s.Path(), "from_version": from, "schema_version": store.SchemaVersion, "migrated": from != store.SchemaVersion}
		if from != store.SchemaVersion {
			data["backup"] = backup
		}
		data["elapsed_ms"] = time.Since(start).Milliseconds()
		writeJSON(out, cliResponse{OK: true, Data: data}, cfg.Pretty)
	default:
		return serrors.New(serrors.CodeInvalidRequest, fmt.Sprintf("unknown db subcommand: %s", sub))
	}
	return nil
}
