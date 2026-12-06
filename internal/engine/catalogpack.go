package engine

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"strings"

	serrors "github.com/Irithell/hoshie/internal/errors"
	"github.com/Irithell/hoshie/internal/store"
)

// A catalog pack is JSON Lines: a manifest line, one character per line (by id),
// and an end line with the count and the sha256 of the character lines, so a
// truncated or edited pack is refused. Callers gzip it. botLikes is game data of
// each database and never travels.

const (
	PackFormat  = "hoshie-catalog"
	PackVersion = 1
	// maxPackLine bounds one character line (the longest description in the
	// production catalog is ~15 KB).
	maxPackLine = 4 << 20
)

type PackManifest struct {
	Format    string         `json:"format"`
	Version   int            `json:"version"`
	CreatedAt int64          `json:"created_at"` // epoch ms
	Filters   *SearchFilters `json:"filters,omitempty"`
}

type packEnd struct {
	Count  int64  `json:"count"`
	SHA256 string `json:"sha256"`
}

// PackCharacter is a catalog row as packs carry it; nil fields are NULL.
type PackCharacter struct {
	ID                 int64   `json:"id"`
	NameFull           string  `json:"name_full"`
	NameFirst          *string `json:"name_first,omitempty"`
	NameMiddle         *string `json:"name_middle,omitempty"`
	NameLast           *string `json:"name_last,omitempty"`
	NameNative         *string `json:"name_native,omitempty"`
	NameUserPreferred  *string `json:"name_user_preferred,omitempty"`
	AlternativeNames   *string `json:"alternative_names,omitempty"`
	AlternativeSpoiler *string `json:"alternative_spoiler,omitempty"`
	Description        *string `json:"description,omitempty"`
	Gender             *string `json:"gender,omitempty"`
	Age                *string `json:"age,omitempty"`
	BloodType          *string `json:"blood_type,omitempty"`
	SiteURL            *string `json:"site_url,omitempty"`
	Favourites         int64   `json:"favourites"`
	Rarity             string  `json:"rarity"`
	ImageLarge         *string `json:"image_large,omitempty"`
	ImageMedium        *string `json:"image_medium,omitempty"`
	DobDay             *int64  `json:"dob_day,omitempty"`
	DobMonth           *int64  `json:"dob_month,omitempty"`
	DobYear            *int64  `json:"dob_year,omitempty"`
	MainMedia          *string `json:"main_media,omitempty"`
	AllMedia           *string `json:"all_media,omitempty"`
	CreatedAt          int64   `json:"created_at"`
	UpdatedAt          int64   `json:"updated_at"`
}

func ns(v sql.NullString) *string {
	if !v.Valid {
		return nil
	}
	return &v.String
}

func ni(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	return &v.Int64
}

func packOf(c store.Character) PackCharacter {
	return PackCharacter{ID: c.ID, NameFull: c.NameFull, NameFirst: ns(c.NameFirst), NameMiddle: ns(c.NameMiddle),
		NameLast: ns(c.NameLast), NameNative: ns(c.NameNative), NameUserPreferred: ns(c.NameUserPreferred),
		AlternativeNames: ns(c.AlternativeNames), AlternativeSpoiler: ns(c.AlternativeSpoiler), Description: ns(c.Description),
		Gender: ns(c.Gender), Age: ns(c.Age), BloodType: ns(c.BloodType), SiteURL: ns(c.SiteURL), Favourites: c.Favourites,
		Rarity: c.Rarity, ImageLarge: ns(c.ImageLarge), ImageMedium: ns(c.ImageMedium), DobDay: ni(c.DobDay),
		DobMonth: ni(c.DobMonth), DobYear: ni(c.DobYear), MainMedia: ns(c.MainMedia), AllMedia: ns(c.AllMedia),
		CreatedAt: c.CreatedAt.Millis(), UpdatedAt: c.UpdatedAt.Millis()}
}

// args are the catalog columns of p in packColumns order.
func (p PackCharacter) args() []any {
	return []any{p.NameFull, p.NameFirst, p.NameMiddle, p.NameLast, p.NameNative, p.NameUserPreferred, p.AlternativeNames,
		p.AlternativeSpoiler, p.Description, p.Gender, p.Age, p.BloodType, p.SiteURL, p.Favourites, p.Rarity,
		p.ImageLarge, p.ImageMedium, p.DobDay, p.DobMonth, p.DobYear, p.MainMedia, p.AllMedia}
}

var packColumns = []string{"nameFull", "nameFirst", "nameMiddle", "nameLast", "nameNative", "nameUserPreferred",
	"alternativeNames", "alternativeSpoiler", "description", "gender", "age", "bloodType", "siteUrl", "favourites",
	"rarity", "imageLarge", "imageMedium", "dobDay", "dobMonth", "dobYear", "mainMedia", "allMedia"}

type ExportResult struct {
	Status     string `json:"status"`
	Characters int64  `json:"characters"`
	SHA256     string `json:"sha256"`
}

// ExportCatalog writes the characters matching filters as a pack to w.
func (e *Engine) ExportCatalog(ctx context.Context, filters SearchFilters, w io.Writer) (ExportResult, error) {
	if filters.Unowned {
		return ExportResult{}, serrors.New(serrors.CodeInvalidInput, "unowned depends on a group and cannot select an export")
	}
	bw := bufio.NewWriterSize(w, 1<<16)
	var f *SearchFilters
	if filters != (SearchFilters{}) {
		f = &filters
	}
	m, _ := json.Marshal(PackManifest{Format: PackFormat, Version: PackVersion, CreatedAt: e.now().UnixMilli(), Filters: f})
	bw.Write(append(m, '\n'))

	where, args := SearchInput{Filters: filters}.where()
	rows, err := e.db.QueryContext(ctx, `SELECT `+prefixed("c", store.CharacterColumns)+` FROM "Character" c`+where+` ORDER BY c."id"`, args...)
	if err != nil {
		return ExportResult{}, storeErr("cannot read the catalog", err)
	}
	defer rows.Close()
	h := sha256.New()
	res := ExportResult{Status: StatusSuccess}
	for rows.Next() {
		c, err := store.ScanCharacter(rows)
		if err != nil {
			return res, storeErr("cannot read the catalog", err)
		}
		line, _ := json.Marshal(packOf(c))
		line = append(line, '\n')
		h.Write(line)
		if _, err := bw.Write(line); err != nil {
			return res, serrors.Wrap(serrors.CodeOutputIO, "cannot write the pack", err)
		}
		res.Characters++
	}
	if err := rows.Err(); err != nil {
		return res, storeErr("cannot read the catalog", err)
	}
	res.SHA256 = hex.EncodeToString(h.Sum(nil))
	end, _ := json.Marshal(map[string]packEnd{"end": {Count: res.Characters, SHA256: res.SHA256}})
	bw.Write(append(end, '\n'))
	if err := bw.Flush(); err != nil {
		return res, serrors.Wrap(serrors.CodeOutputIO, "cannot write the pack", err)
	}
	return res, nil
}

// packReader reads a pack line by line, checking the manifest and the end line.
type packReader struct {
	sc       *bufio.Scanner
	h        hash.Hash
	count    int64
	Manifest PackManifest
	done     bool
}

func newPackReader(r io.Reader) (*packReader, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), maxPackLine)
	pr := &packReader{sc: sc, h: sha256.New()}
	if !sc.Scan() {
		return nil, packErr("empty pack", sc.Err())
	}
	if err := strictUnmarshal(sc.Bytes(), &pr.Manifest); err != nil || pr.Manifest.Format != PackFormat {
		return nil, packErr("not a hoshie catalog pack", err)
	}
	if pr.Manifest.Version != PackVersion {
		return nil, serrors.New(serrors.CodeInvalidInput, fmt.Sprintf("pack version %d is not supported (this build reads %d)", pr.Manifest.Version, PackVersion))
	}
	return pr, nil
}

// next returns the next character; ok is false after the end line, which is
// verified against what was read.
func (pr *packReader) next() (PackCharacter, bool, error) {
	var c PackCharacter
	if pr.done || !pr.sc.Scan() {
		return c, false, packErr("pack ends without its end line (truncated?)", pr.sc.Err())
	}
	line := pr.sc.Bytes()
	if len(line) > 6 && string(line[:6]) == `{"end"` {
		var end map[string]packEnd
		if err := strictUnmarshal(line, &end); err != nil {
			return c, false, packErr("invalid end line", err)
		}
		e := end["end"]
		if e.Count != pr.count || e.SHA256 != hex.EncodeToString(pr.h.Sum(nil)) {
			return c, false, serrors.New(serrors.CodeInvalidInput, fmt.Sprintf("pack content does not match its end line (%d characters read, %d declared): edited or corrupted", pr.count, e.Count))
		}
		if pr.sc.Scan() {
			return c, false, serrors.New(serrors.CodeInvalidInput, "data after the end line")
		}
		pr.done = true
		return c, false, nil
	}
	pr.h.Write(line)
	pr.h.Write([]byte{'\n'})
	pr.count++
	if err := strictUnmarshal(line, &c); err != nil {
		return c, false, packErr(fmt.Sprintf("invalid character on line %d", pr.count+1), err)
	}
	if c.ID <= 0 || c.NameFull == "" || rarities[strings.ToLower(c.Rarity)] != c.Rarity {
		return c, false, serrors.New(serrors.CodeInvalidInput, fmt.Sprintf("character on line %d needs id > 0, name_full and a rarity (Common, Rare, Epic, Legendary, Mythic)", pr.count+1))
	}
	return c, true, nil
}

func strictUnmarshal(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func packErr(msg string, err error) error {
	if err != nil {
		return serrors.Wrap(serrors.CodeInvalidInput, msg, err)
	}
	return serrors.New(serrors.CodeInvalidInput, msg)
}

type ImportOptions struct {
	DryRun bool
	Backup string // file to back the database up to before writing; empty for none
}

type ImportResult struct {
	Status     string       `json:"status"`
	DryRun     bool         `json:"dry_run"`
	Characters int64        `json:"characters"` // in the pack
	Added      int64        `json:"added"`
	Updated    int64        `json:"updated"`
	Unchanged  int64        `json:"unchanged"`
	Conflicts  []int64      `json:"conflicts"` // custom ids (≥ 1,000,000) that exist here as another character
	Backup     string       `json:"backup,omitempty"`
	Manifest   PackManifest `json:"manifest"`
}

// importBatch is how many characters one transaction of an import covers: a
// short write lock (a fraction of a second), so a bot writing while a large pack
// is imported does not wait past the database's busy timeout.
const importBatch = 2000

// ImportCatalog adds the pack's new characters and updates the catalog fields
// of the ones that changed. It first reads the whole pack and checks it (a
// broken pack writes nothing), then applies it in transactions of importBatch
// characters. It never deletes a character (deleting cascades into harems) and
// never touches botLikes, so an import cut short can simply be run again.
// Updated rows get updatedAt = now, which is what the worker's reload notices.
// open is called once per pass and must return the pack from its start.
func (e *Engine) ImportCatalog(ctx context.Context, s *store.Store, open func() (io.ReadCloser, error), opts ImportOptions) (ImportResult, error) {
	manifest, err := validatePack(open)
	if err != nil {
		return ImportResult{}, err
	}
	res := ImportResult{Status: StatusSuccess, DryRun: opts.DryRun, Conflicts: []int64{}, Manifest: manifest}
	if !opts.DryRun && opts.Backup != "" {
		if err := s.Backup(ctx, opts.Backup); err != nil {
			return res, err
		}
		res.Backup = opts.Backup
	}

	r, err := open()
	if err != nil {
		return res, packErr("cannot reopen the pack", err)
	}
	defer r.Close()
	pr, err := newPackReader(r)
	if err != nil {
		return res, err
	}
	now := store.At(e.now())
	cols := `"` + strings.Join(packColumns, `", "`) + `"`
	set := `"` + strings.Join(packColumns, `" = ?, "`) + `" = ?`
	insert := `INSERT INTO "Character" ("id", ` + cols + `, "botLikes", "createdAt", "updatedAt") VALUES (?, ` +
		strings.TrimSuffix(strings.Repeat("?, ", len(packColumns)), ", ") + `, 0, ?, ?)`
	update := `UPDATE "Character" SET ` + set + `, "updatedAt" = ? WHERE "id" = ?`
	wrote := false
	defer func() {
		if wrote {
			e.invalidateCatalog()
		}
	}()

	for done := false; !done; {
		err := e.tx(ctx, func(tx *sql.Tx) error {
			sel, err := tx.PrepareContext(ctx, `SELECT `+store.CharacterColumns+` FROM "Character" WHERE "id" = ?`)
			if err != nil {
				return storeErr("cannot prepare the import", err)
			}
			defer sel.Close()
			ins, err := tx.PrepareContext(ctx, insert)
			if err != nil {
				return storeErr("cannot prepare the import", err)
			}
			defer ins.Close()
			upd, err := tx.PrepareContext(ctx, update)
			if err != nil {
				return storeErr("cannot prepare the import", err)
			}
			defer upd.Close()
			for n := 0; n < importBatch; n++ {
				p, ok, err := pr.next()
				if err != nil {
					return err
				}
				if !ok {
					done = true
					return nil
				}
				res.Characters++
				cur, err := store.ScanCharacter(sel.QueryRowContext(ctx, p.ID))
				switch {
				case errors.Is(err, sql.ErrNoRows):
					res.Added++
					if !opts.DryRun {
						args := append([]any{p.ID}, p.args()...)
						if _, err := ins.ExecContext(ctx, append(args, store.FromMillis(p.CreatedAt), store.FromMillis(p.UpdatedAt))...); err != nil {
							return storeErr(fmt.Sprintf("cannot add character %d", p.ID), err)
						}
					}
				case err != nil:
					return storeErr("cannot read the catalog", err)
				case p.ID >= firstCustomID && cur.NameFull != p.NameFull:
					res.Conflicts = append(res.Conflicts, p.ID)
				default:
					old := packOf(cur)
					old.CreatedAt, old.UpdatedAt = p.CreatedAt, p.UpdatedAt
					if equalPack(old, p) {
						res.Unchanged++
						continue
					}
					res.Updated++
					if !opts.DryRun {
						if _, err := upd.ExecContext(ctx, append(p.args(), now, p.ID)...); err != nil {
							return storeErr(fmt.Sprintf("cannot update character %d", p.ID), err)
						}
					}
				}
			}
			return nil
		})
		if err != nil {
			return res, err
		}
		wrote = wrote || (!opts.DryRun && res.Added+res.Updated > 0)
	}
	return res, nil
}

// validatePack reads a whole pack and checks every line and the end line,
// writing nothing.
func validatePack(open func() (io.ReadCloser, error)) (PackManifest, error) {
	r, err := open()
	if err != nil {
		return PackManifest{}, packErr("cannot read the pack", err)
	}
	defer r.Close()
	pr, err := newPackReader(r)
	if err != nil {
		return PackManifest{}, err
	}
	for {
		_, ok, err := pr.next()
		if err != nil {
			return pr.Manifest, err
		}
		if !ok {
			return pr.Manifest, nil
		}
	}
}

// equalPack compares two characters field by field (pointers by value).
func equalPack(a, b PackCharacter) bool {
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	return string(ja) == string(jb)
}
