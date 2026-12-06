// Command hoshie runs the game operations on its database, renders character
// cards and manages the font pack.
package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Irithell/hoshie/internal/avatar"
	"github.com/Irithell/hoshie/internal/card"
	"github.com/Irithell/hoshie/internal/config"
	serrors "github.com/Irithell/hoshie/internal/errors"
	"github.com/Irithell/hoshie/internal/fontset"
	"github.com/Irithell/hoshie/internal/netclient"
	"github.com/Irithell/hoshie/internal/pak"
	"github.com/Irithell/hoshie/internal/store"
)

// Build metadata variables injected via -ldflags.
var (
	version = "dev"
	commit  = "unknown"
	builtAt = "unknown"
)

const (
	// WarnNativeOmitted reports that no available font covers the native name, so the card left that line out.
	WarnNativeOmitted = "WARN_NATIVE_OMITTED"
	// WarnGlyphsMissing reports characters of the name, media or favourites that no font covers;
	// the card was drawn without them.
	WarnGlyphsMissing = "WARN_GLYPHS_MISSING"
)

type cliResponse struct {
	OK       bool           `json:"ok"`
	Data     any            `json:"data,omitempty"`
	Warnings []warning      `json:"warnings,omitempty"`
	Error    *cliErrorEntry `json:"error,omitempty"`
}

type warning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type cliErrorEntry struct {
	Code    serrors.Code `json:"code"`
	Message string       `json:"message"`
}

func main() {
	if len(os.Args) < 2 {
		printHelp(os.Stdout)
		return
	}

	subcommand := os.Args[1]
	args := os.Args[2:]
	cfg := config.Default()

	var err error
	switch subcommand {
	case "help", "--help", "-h":
		printHelp(os.Stdout)
		return
	case "version", "--version", "-v":
		err = runVersion(&cfg, args, os.Stdout)
	case "doctor":
		err = runDoctor(&cfg, args, os.Stdout)
	case "card":
		err = runCard(&cfg, args, os.Stdin, os.Stdout)
	case "pak":
		err = runPak(&cfg, args, os.Stdout)
	case "exec":
		err = runExec(&cfg, args, os.Stdin, os.Stdout)
	case "db":
		err = runDB(&cfg, args, os.Stdin, os.Stdout)
	case "catalog":
		err = runCatalog(&cfg, args, os.Stdin, os.Stdout)
	case "worker":
		err = runWorker(&cfg, args, os.Stdin, os.Stdout)
	case "update":
		err = runUpdate(&cfg, args, os.Stdout)
	default:
		err = serrors.New(serrors.CodeInvalidRequest, fmt.Sprintf("unknown subcommand: %s", subcommand))
	}

	if err != nil {
		writeJSON(os.Stdout, cliResponse{
			OK: false,
			Error: &cliErrorEntry{
				Code:    serrors.ExtractCode(err),
				Message: err.Error(),
			},
		}, cfg.Pretty)
		os.Exit(1)
	}
}

func printHelp(w io.Writer) {
	fmt.Fprintf(w, `
hoshie - character gacha engine and card renderer
Version: %s (%s/%s)

USAGE:
    hoshie <COMMAND> [FLAGS] [ARGS...]

COMMANDS:
    exec <op> [--params <file | ->]      Run a game operation (JSON in, JSON out)
    exec --list                          List the operations
    db check                             Check the database and count its rows
    db backup <file>                     Copy the database to a new file
    db init [--catalog <pack>]           Create a new database, optionally with a catalog pack
    db migrate                           Upgrade a database from an earlier version (backs it up first)
    catalog export [flags] --out <pack>  Write characters to a pack (- for stdout)
    catalog import <pack> [flags]        Add new and update changed characters from a pack
    catalog template                     Print the contract of a new character, with an example
    catalog add --params <file | ->      Add one character or a list (all or none)
    catalog stats [filters] [--top <n>]  Counts by pool, rarity, gender, series; images; duplicates
    catalog check-images [filters]       Check card image links (--sample 200 | --all, --concurrency 4, --out)
    worker  [flags]                      Serve requests as JSON lines on stdin/stdout
    card    [flags] --out <path>         Render a character card
    doctor  [flags]                      Check ffmpeg, output formats and fonts
    pak inspect <file>                   Validate a font pack and list its contents
    pak build [flags] --out <path>       Build a font pack
    update [--check]                     Update the binary and the font pack to the latest release
    version                              Print version information as JSON
    help                                 Print this help message

CARD FLAGS:
    --character <id>          Read the card fields of this character from the database (--db)
    --params <file | ->       Card fields as JSON (id, name, native, favourites, rarity, media, avatar)
    --id <n>                  Character ID shown on the badge
    --name <text>             Character name (required)
    --native <text>           Native name; left out when no font covers it
    --favourites <n>          Favourites count
    --rarity <name>           common, rare, epic, legendary or mythic (default: common)
    --media <text>            Series name
    --avatar <path | url>     Character image (PNG, JPEG, GIF or WebP)
    --format <fmt>            mp4, webp, gif, png or rgba (default: mp4)
    --out <path>              Output file (required)
    Flags override the fields read from --params or --character.

CATALOG FLAGS:
    --gender <g> --rarity <r> --media <m>  export only matching characters
    --filters <json>          any search_list filter (gender, rarity, main_media, name_full, id, favourites,
                              bot_likes, lumas ranges), e.g. '{"gender":"Female","favourites":{"min":100}}'
    --dry-run                 import: report what would change, write nothing
    --no-backup               import: skip the backup made next to the database before writing

WORKER FLAGS:
    --concurrency <n>         Game requests handled at once (default: CPU count); env HOSHIE_CONCURRENCY
    --render-concurrency <n>  Cards rendered at once (default: 2); env HOSHIE_RENDER_CONCURRENCY
    --render-queue <n>        Cards waiting for a render before ERR_QUEUE_FULL (default: 32); env HOSHIE_RENDER_QUEUE
    --max-line-bytes <n>      Longest request line (default: 1048576); env HOSHIE_MAX_LINE_BYTES
    --shutdown-timeout-ms <ms> Wait for running requests after SIGINT/SIGTERM, 0 waits indefinitely
                              (default: 10000); env HOSHIE_SHUTDOWN_TIMEOUT_MS
    --expire-interval-ms <ms> Delete expired drops at start and every interval, 0 never
                              (default: 300000); env HOSHIE_EXPIRE_INTERVAL_MS
    Each line is {"id","op","params"}: op is an exec operation, card, ping or version.

PAK BUILD FLAGS:
    --name <name>             Pack name (default: hoshie-fonts)
    --version <v>             Pack version (required)
    --font <role=path>        Font to include, repeatable (for example cjk-jp=NotoSerifJP.otf)
    --license <path>          License file to include, repeatable

COMMON FLAGS:
    --db <path>               Game database (exec, db, card --character); env HOSHIE_DB_PATH
    --ffmpeg <path>           Path to ffmpeg, used for mp4 and webp (default: ffmpeg)
    --font-pak <path>         Font pack (default: %s next to the executable)
    --no-system-fonts         Do not fall back to fonts installed on the system
    --workers <n>             Frames rendered in parallel (default: CPU count)
    --avatar-timeout-ms <ms>  Avatar download timeout, 0 for unlimited (default: 10000)
    --max-avatar-bytes <n>    Max avatar size in bytes (default: 10485760)
    --timeout-ms <ms>         ffmpeg, exec and per-request worker timeout, 0 for unlimited (default: 30000)
    --pretty                  Pretty-print JSON output

EXAMPLES:
    hoshie card --name "Asuka Langley Souryuu" --rarity mythic --avatar ./asuka.png --out asuka.mp4
    hoshie card --params character.json --format png --out card.png
    echo '{"user_id":"u1","group_id":"g1","type":"wa"}' | hoshie exec roll --params - --db waifu.db
    hoshie card --character 1234 --db waifu.db --out card.mp4
    hoshie doctor --pretty
    hoshie pak inspect hoshie-fonts.pak
`, version, runtime.GOOS, runtime.GOARCH, pak.DefaultFontsName)
}

type msDurationValue time.Duration

func (m *msDurationValue) String() string {
	return strconv.Itoa(int(time.Duration(*m) / time.Millisecond))
}

func (m *msDurationValue) Set(val string) error {
	ms, err := strconv.Atoi(val)
	if err != nil {
		return err
	}
	*m = msDurationValue(time.Duration(ms) * time.Millisecond)
	return nil
}

func bindCommonFlags(fs *flag.FlagSet, cfg *config.Config) {
	fs.StringVar(&cfg.FFmpegPath, "ffmpeg", cfg.FFmpegPath, "")
	fs.StringVar(&cfg.FontPak, "font-pak", cfg.FontPak, "")
	fs.StringVar(&cfg.DBPath, "db", cfg.DBPath, "")
	fs.BoolFunc("no-system-fonts", "", func(v string) error {
		off, err := strconv.ParseBool(v)
		cfg.SystemFonts = !off
		return err
	})
	fs.IntVar(&cfg.Workers, "workers", cfg.Workers, "")
	fs.Var((*msDurationValue)(&cfg.AvatarTimeout), "avatar-timeout-ms", "")
	fs.Int64Var(&cfg.MaxAvatarBytes, "max-avatar-bytes", cfg.MaxAvatarBytes, "")
	fs.Var((*msDurationValue)(&cfg.ProcessTimeout), "timeout-ms", "")
	fs.BoolVar(&cfg.Pretty, "pretty", cfg.Pretty, "")
}

// parseFlags binds the common flags, parses args and validates the result.
func parseFlags(fs *flag.FlagSet, cfg *config.Config, args []string) error {
	fs.SetOutput(io.Discard)
	bindCommonFlags(fs, cfg)
	if err := fs.Parse(args); err != nil {
		return serrors.Wrap(serrors.CodeInvalidRequest, "invalid "+fs.Name()+" flags", err)
	}
	if err := cfg.Validate(); err != nil {
		return serrors.Wrap(serrors.CodeInvalidConfig, "invalid configuration", err)
	}
	return nil
}

func withTimeout(d time.Duration) (context.Context, context.CancelFunc) {
	if d <= 0 {
		return context.WithCancel(context.Background())
	}
	return context.WithTimeout(context.Background(), d)
}

func runVersion(cfg *config.Config, args []string, out io.Writer) error {
	if err := parseFlags(flag.NewFlagSet("version", flag.ContinueOnError), cfg, args); err != nil {
		return err
	}
	writeJSON(out, cliResponse{OK: true, Data: versionPayload()}, cfg.Pretty)
	return nil
}

func versionPayload() map[string]any {
	return map[string]any{
		"version":    version,
		"commit":     commit,
		"built_at":   builtAt,
		"go_version": runtime.Version(),
		"os":         runtime.GOOS,
		"arch":       runtime.GOARCH,
		"pak_format": pak.Format,
	}
}

func runDoctor(cfg *config.Config, args []string, out io.Writer) error {
	if err := parseFlags(flag.NewFlagSet("doctor", flag.ContinueOnError), cfg, args); err != nil {
		return err
	}
	writeJSON(out, cliResponse{OK: true, Data: inspectDoctor(cfg)}, cfg.Pretty)
	return nil
}

// inspectDoctor reports what this install can do. Problems are reported in the
// data instead of failing, so a broken install still gets a full diagnosis.
func inspectDoctor(cfg *config.Config) map[string]any {
	ffmpeg := map[string]any{"configured": cfg.FFmpegPath, "found": false}
	encoders := ""
	if path, err := exec.LookPath(cfg.FFmpegPath); err == nil {
		ffmpeg["found"] = true
		ffmpeg["path"] = path
		ctx, cancel := withTimeout(10 * time.Second)
		defer cancel()
		if b, err := exec.CommandContext(ctx, path, "-hide_banner", "-encoders").Output(); err == nil {
			encoders = string(b)
		}
		if b, err := exec.CommandContext(ctx, path, "-version").Output(); err == nil {
			ffmpeg["version"] = strings.SplitN(string(b), "\n", 2)[0]
		}
	} else {
		ffmpeg["error"] = err.Error()
	}

	formats := map[string]bool{}
	for _, f := range card.Formats {
		formats[string(f)] = !f.NeedsFFmpeg() || strings.Contains(encoders, " "+f.FFmpegEncoder()+" ")
	}

	fonts := map[string]any{"system_fonts": cfg.SystemFonts}
	if _, rep, err := fontset.Load(fontset.Options{Pak: cfg.FontPak, NoSystem: !cfg.SystemFonts}); err != nil {
		fonts["error"] = err.Error()
	} else {
		fonts["pak"] = nil
		if rep.Pak != "" {
			fonts["pak"] = map[string]any{"path": rep.Pak, "version": rep.PakVersion, "roles": rep.PakRoles}
		}
		var found []string
		for _, d := range rep.SystemDirs {
			if info, err := os.Stat(d); err == nil && info.IsDir() {
				found = append(found, d)
			}
		}
		fonts["system_dirs"] = found
	}

	return map[string]any{
		"version": version,
		"ffmpeg":  ffmpeg,
		"formats": formats,
		"fonts":   fonts,
		"workers": cfg.Workers,
	}
}

// cardInput is the JSON accepted by --params; the same fields exist as flags.
type cardInput struct {
	ID         int    `json:"id"`
	Name       string `json:"name"`
	Native     string `json:"native"`
	Favourites int    `json:"favourites"`
	Rarity     string `json:"rarity"`
	Media      string `json:"media"`
	Avatar     string `json:"avatar"`
}

// rarityColors are the card accents of each rarity.
var rarityColors = map[string]string{
	"common":    "#9e9e9e",
	"rare":      "#42a5f5",
	"epic":      "#ce93d8",
	"legendary": "#ffd740",
	"mythic":    "#ff6b9d",
}

const maxTextRunes = 256

func (in *cardInput) validate() error {
	in.Name = strings.TrimSpace(in.Name)
	in.Rarity = strings.ToLower(strings.TrimSpace(in.Rarity))
	if in.Rarity == "" {
		in.Rarity = "common"
	}
	switch {
	case in.Name == "":
		return serrors.New(serrors.CodeInvalidInput, "name is required")
	case in.ID < 0:
		return serrors.New(serrors.CodeInvalidInput, "id must be >= 0")
	case in.Favourites < 0:
		return serrors.New(serrors.CodeInvalidInput, "favourites must be >= 0")
	case rarityColors[in.Rarity] == "":
		return serrors.New(serrors.CodeInvalidInput, fmt.Sprintf("unknown rarity %q (want common, rare, epic, legendary or mythic)", in.Rarity))
	}
	for field, v := range map[string]string{"name": in.Name, "native": in.Native, "media": in.Media} {
		if !utf8.ValidString(v) {
			return serrors.New(serrors.CodeInvalidInput, field+" is not valid UTF-8")
		}
		if utf8.RuneCountInString(v) > maxTextRunes {
			return serrors.New(serrors.CodeInvalidInput, fmt.Sprintf("%s is longer than %d characters", field, maxTextRunes))
		}
	}
	return nil
}

// thousands formats n with "." separators, as the original cards showed favourites (14.317).
func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "." + s[i:]
	}
	return s
}

func runCard(cfg *config.Config, args []string, stdin io.Reader, out io.Writer) error {
	fs := flag.NewFlagSet("card", flag.ContinueOnError)
	var in cardInput
	paramsPath := fs.String("params", "", "")
	characterID := fs.Int64("character", 0, "")
	format := fs.String("format", string(card.FormatMP4), "")
	outPath := fs.String("out", "", "")
	fs.IntVar(&in.ID, "id", 0, "")
	fs.StringVar(&in.Name, "name", "", "")
	fs.StringVar(&in.Native, "native", "", "")
	fs.IntVar(&in.Favourites, "favourites", 0, "")
	fs.StringVar(&in.Rarity, "rarity", "", "")
	fs.StringVar(&in.Media, "media", "", "")
	fs.StringVar(&in.Avatar, "avatar", "", "")
	if err := parseFlags(fs, cfg, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return serrors.New(serrors.CodeInvalidRequest, fmt.Sprintf("unexpected argument: %s", fs.Arg(0)))
	}
	if *outPath == "" {
		return serrors.New(serrors.CodeInvalidRequest, "--out is required")
	}
	f, err := card.ParseFormat(*format)
	if err != nil {
		return err
	}

	switch {
	case *paramsPath != "" && *characterID != 0:
		return serrors.New(serrors.CodeInvalidRequest, "use --params or --character, not both")
	case *characterID < 0:
		return serrors.New(serrors.CodeInvalidInput, "--character must be a character id")
	case *paramsPath != "" || *characterID != 0:
		fromFlags := in
		if *paramsPath != "" {
			in, err = readCardParams(*paramsPath, stdin)
		} else {
			in, err = readCardCharacter(cfg, *characterID)
		}
		if err != nil {
			return err
		}
		fs.Visit(func(fl *flag.Flag) { overrideField(&in, fromFlags, fl.Name) })
	}
	if err := in.validate(); err != nil {
		return err
	}

	fonts, rep, err := fontset.Load(fontset.Options{Pak: cfg.FontPak, NoSystem: !cfg.SystemFonts})
	if err != nil {
		return err
	}
	data, warnings, err := renderCard(cfg, fonts, rep, in, f, *outPath)
	if err != nil {
		return err
	}
	writeJSON(out, cliResponse{OK: true, Data: data, Warnings: warnings}, cfg.Pretty)
	return nil
}

func readCardParams(path string, stdin io.Reader) (cardInput, error) {
	var in cardInput
	var r io.Reader
	if path == "-" {
		r = stdin
	} else {
		f, err := os.Open(path)
		if err != nil {
			return in, serrors.Wrap(serrors.CodeInvalidInput, "cannot read --params", err)
		}
		defer f.Close()
		r = f
	}
	dec := json.NewDecoder(io.LimitReader(r, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return in, serrors.Wrap(serrors.CodeInvalidInput, "invalid --params JSON", err)
	}
	return in, nil
}

// readCardCharacter reads the card fields of a catalog character.
func readCardCharacter(cfg *config.Config, id int64) (cardInput, error) {
	ctx, cancel := withTimeout(cfg.ProcessTimeout)
	defer cancel()
	s, err := openStore(ctx, cfg, false)
	if err != nil {
		return cardInput{}, err
	}
	defer s.Close()
	return characterCard(ctx, s, id)
}

// characterCard reads the card fields of a catalog character from an open store.
func characterCard(ctx context.Context, s *store.Store, id int64) (cardInput, error) {
	c, err := store.ScanCharacter(s.DB().QueryRowContext(ctx, `SELECT `+store.CharacterColumns+` FROM "Character" WHERE "id" = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return cardInput{}, serrors.New(serrors.CodeInvalidInput, fmt.Sprintf("character %d is not in the database", id))
	}
	if err != nil {
		return cardInput{}, serrors.Wrap(serrors.CodeStoreIO, "cannot read character", err)
	}
	return cardInput{ID: int(c.ID), Name: c.NameFull, Native: c.NameNative.String, Favourites: int(c.Favourites),
		Rarity: c.Rarity, Media: c.MainMedia.String, Avatar: c.ImageLarge.String}, nil
}

// overrideField copies the field behind flag name from src into dst.
func overrideField(dst *cardInput, src cardInput, name string) {
	switch name {
	case "id":
		dst.ID = src.ID
	case "name":
		dst.Name = src.Name
	case "native":
		dst.Native = src.Native
	case "favourites":
		dst.Favourites = src.Favourites
	case "rarity":
		dst.Rarity = src.Rarity
	case "media":
		dst.Media = src.Media
	case "avatar":
		dst.Avatar = src.Avatar
	}
}

func renderCard(cfg *config.Config, fonts *card.Fonts, rep fontset.Report, in cardInput, f card.Format, outPath string) (map[string]any, []warning, error) {
	start := time.Now()

	p := card.Params{
		ID:          in.ID,
		Name:        in.Name,
		Native:      in.Native,
		Fav:         thousands(in.Favourites),
		RarityColor: rarityColors[in.Rarity],
		Tag:         in.Media,
	}
	if p.Tag == "" {
		p.Tag = "Unknown"
	}
	if in.Avatar != "" {
		ctx, cancel := withTimeout(cfg.AvatarTimeout)
		img, err := avatar.Load(ctx, netclient.Shared(), in.Avatar, cfg.MaxAvatarBytes)
		cancel()
		if err != nil {
			return nil, nil, err
		}
		p.Avatar = card.ImageFrom(img)
	}

	anim := card.RenderCyberpunk(fonts, p, cfg.Workers)
	ctx, cancel := withTimeout(cfg.ProcessTimeout)
	defer cancel()
	encoded, err := card.Encode(ctx, anim, f, cfg.FFmpegPath)
	if err != nil {
		return nil, nil, err
	}
	if err := writeFileAtomic(outPath, encoded); err != nil {
		return nil, nil, err
	}

	var warnings []warning
	if anim.NativeOmitted && in.Native != "" {
		warnings = append(warnings, warning{Code: WarnNativeOmitted, Message: "no available font covers the native name; install the font pack or a system font for that script"})
	}
	if len(anim.Missing) > 0 {
		warnings = append(warnings, warning{Code: WarnGlyphsMissing, Message: "no available font covers " + describeRunes(anim.Missing) + "; they were left out"})
	}
	frames := len(anim.Frames)
	if f == card.FormatPNG {
		frames = 1
	}
	return map[string]any{
		"path":        outPath,
		"format":      string(f),
		"bytes":       len(encoded),
		"width":       anim.W,
		"height":      anim.H,
		"frames":      frames,
		"fps":         anim.FPS,
		"duration_ms": frames * 1000 / anim.FPS,
		"fonts":       rep.String(),
		"elapsed_ms":  time.Since(start).Milliseconds(),
	}, warnings, nil
}

// describeRunes lists runes as "쿤 (U+CFE4), ..." for warning messages.
func describeRunes(rs []rune) string {
	parts := make([]string, 0, len(rs))
	for _, r := range rs {
		parts = append(parts, fmt.Sprintf("%c (U+%04X)", r, r))
	}
	return strings.Join(parts, ", ")
}

// writeFileAtomic writes through a temporary file in the same directory, so a
// reader never sees a half-written card.
func writeFileAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".hoshie-*.tmp")
	if err != nil {
		return serrors.Wrap(serrors.CodeOutputIO, "cannot write output", err)
	}
	name := tmp.Name()
	perr := tmp.Chmod(0o644) // CreateTemp makes 0600 files; outputs are meant to be shared
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if err := firstErr(perr, werr, cerr); err != nil {
		os.Remove(name)
		return serrors.Wrap(serrors.CodeOutputIO, "cannot write output", err)
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return serrors.Wrap(serrors.CodeOutputIO, "cannot write output", err)
	}
	return nil
}

func firstErr(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

type listValue []string

func (l *listValue) String() string     { return strings.Join(*l, ",") }
func (l *listValue) Set(v string) error { *l = append(*l, v); return nil }

func runPak(cfg *config.Config, args []string, out io.Writer) error {
	if len(args) == 0 {
		return serrors.New(serrors.CodeInvalidRequest, "pak needs a subcommand: inspect or build")
	}
	switch args[0] {
	case "inspect":
		return runPakInspect(cfg, args[1:], out)
	case "build":
		return runPakBuild(cfg, args[1:], out)
	}
	return serrors.New(serrors.CodeInvalidRequest, fmt.Sprintf("unknown pak subcommand: %s", args[0]))
}

func runPakInspect(cfg *config.Config, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("pak inspect", flag.ContinueOnError)
	if err := parseFlags(fs, cfg, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return serrors.New(serrors.CodeInvalidRequest, "pak inspect takes exactly one file")
	}
	p, err := pak.Open(fs.Arg(0))
	if err != nil {
		return serrors.Wrap(serrors.CodePakInvalid, "invalid font pak", err)
	}
	defer p.Close()

	fonts := make([]map[string]any, 0, len(p.Fonts))
	for _, a := range p.Fonts {
		b, err := p.ReadFile(a.File)
		if err != nil {
			return serrors.Wrap(serrors.CodePakInvalid, "invalid font pak", err)
		}
		faces := fontset.CountFaces(b)
		if faces == 0 {
			return serrors.New(serrors.CodePakInvalid, fmt.Sprintf("%s is not a readable font", a.File))
		}
		fonts = append(fonts, map[string]any{"file": a.File, "role": a.Role, "bytes": len(b), "faces": faces})
	}
	writeJSON(out, cliResponse{OK: true, Data: map[string]any{
		"path":     p.Path,
		"name":     p.Name,
		"version":  p.Version,
		"format":   p.Format,
		"fonts":    fonts,
		"licenses": p.Licenses,
	}}, cfg.Pretty)
	return nil
}

func runPakBuild(cfg *config.Config, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("pak build", flag.ContinueOnError)
	outPath := fs.String("out", "", "")
	name := fs.String("name", "hoshie-fonts", "")
	ver := fs.String("version", "", "")
	var fonts, licenses listValue
	fs.Var(&fonts, "font", "")
	fs.Var(&licenses, "license", "")
	if err := parseFlags(fs, cfg, args); err != nil {
		return err
	}
	if *outPath == "" {
		return serrors.New(serrors.CodeInvalidRequest, "--out is required")
	}

	m := pak.Manifest{Name: *name, Version: *ver}
	files := map[string][]byte{}
	for _, spec := range fonts {
		role, path, ok := strings.Cut(spec, "=")
		if !ok || role == "" || path == "" {
			return serrors.New(serrors.CodeInvalidRequest, fmt.Sprintf("--font %q: want role=path", spec))
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return serrors.Wrap(serrors.CodeInvalidInput, "cannot read font", err)
		}
		if fontset.CountFaces(b) == 0 {
			return serrors.New(serrors.CodeFontsInvalid, fmt.Sprintf("%s is not a readable font", path))
		}
		entry := "fonts/" + filepath.Base(path)
		files[entry] = b
		m.Fonts = append(m.Fonts, pak.Asset{File: entry, Role: role})
	}
	for _, path := range licenses {
		b, err := os.ReadFile(path)
		if err != nil {
			return serrors.Wrap(serrors.CodeInvalidInput, "cannot read license", err)
		}
		entry := "licenses/" + filepath.Base(path)
		files[entry] = b
		m.Licenses = append(m.Licenses, entry)
	}

	var buf bytes.Buffer
	if err := pak.Write(&buf, m, files); err != nil {
		return serrors.Wrap(serrors.CodeInvalidInput, "cannot build font pak", err)
	}
	if err := writeFileAtomic(*outPath, buf.Bytes()); err != nil {
		return err
	}
	writeJSON(out, cliResponse{OK: true, Data: map[string]any{
		"path":     *outPath,
		"bytes":    buf.Len(),
		"name":     m.Name,
		"version":  m.Version,
		"fonts":    len(m.Fonts),
		"licenses": len(m.Licenses),
	}}, cfg.Pretty)
	return nil
}

func writeJSON(w io.Writer, v any, pretty bool) {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if pretty {
		enc.SetIndent("", "  ")
	}
	_ = enc.Encode(v)
}
