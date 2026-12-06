// Package fontset assembles the fonts a card renders with: the embedded set
// first, then the fonts of a .pak addon, then (for runes nothing else covers)
// fonts installed on the system.
package fontset

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Irithell/hoshie/internal/card"
	serrors "github.com/Irithell/hoshie/internal/errors"
	"github.com/Irithell/hoshie/internal/pak"
	"golang.org/x/image/font/sfnt"
)

type Options struct {
	// Pak is an explicit addon path; it must exist. Empty searches next to the
	// executable and in the working directory for pak.DefaultFontsName.
	Pak string
	// NoSystem disables the system font fallback.
	NoSystem bool
	// SystemDirs overrides the platform's font directories.
	SystemDirs []string
}

// Report says where the fonts came from, for logs and health checks.
type Report struct {
	Pak        string // path of the addon in use, "" if none
	PakVersion string
	PakRoles   []string // e.g. ["cjk-jp"]
	SystemDirs []string // directories the fallback may scan; nil when disabled
}

func (r Report) String() string {
	s := "fonts: embedded"
	if r.Pak != "" {
		s += fmt.Sprintf(" + pak %s (v%s, %v)", r.Pak, r.PakVersion, r.PakRoles)
	}
	if r.SystemDirs != nil {
		s += " + system fallback"
	}
	return s
}

func Load(o Options) (*card.Fonts, Report, error) {
	var rep Report
	var extra []*sfnt.Font
	path, err := findPak(o.Pak)
	if err != nil {
		return nil, rep, err
	}
	if path != "" {
		p, err := pak.Open(path)
		if err != nil {
			return nil, rep, serrors.Wrap(serrors.CodePakInvalid, "cannot open font pak", err)
		}
		defer p.Close()
		for _, a := range p.Fonts {
			b, err := p.ReadFile(a.File)
			if err != nil {
				return nil, rep, serrors.Wrap(serrors.CodePakInvalid, "cannot read font pak "+path, err)
			}
			faces := parseFonts(b)
			if len(faces) == 0 {
				return nil, rep, serrors.New(serrors.CodePakInvalid, fmt.Sprintf("font pak %s: %s is not a readable font", path, a.File))
			}
			extra = append(extra, faces...)
			rep.PakRoles = append(rep.PakRoles, a.Role)
		}
		rep.Pak, rep.PakVersion = path, p.Version
	}
	f, err := card.DefaultFonts(extra...)
	if err != nil {
		return nil, rep, serrors.Wrap(serrors.CodeFontsInvalid, "cannot load embedded fonts", err)
	}
	if !o.NoSystem {
		dirs := o.SystemDirs
		if dirs == nil {
			dirs = systemDirs()
		}
		rep.SystemDirs = dirs
		f.Fallback = newSystem(dirs).find
	}
	return f, rep, nil
}

func findPak(explicit string) (string, error) {
	if explicit != "" {
		if _, err := os.Stat(explicit); err != nil {
			return "", serrors.Wrap(serrors.CodeInvalidConfig, "configured font pak is not accessible", err)
		}
		return explicit, nil
	}
	var cands []string
	if exe, err := os.Executable(); err == nil {
		cands = append(cands, filepath.Join(filepath.Dir(exe), pak.DefaultFontsName))
	}
	cands = append(cands, pak.DefaultFontsName)
	for _, c := range cands {
		if _, err := os.Stat(c); err == nil {
			return c, nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("font pak %s: %w", c, err)
		}
	}
	return "", nil
}

// CountFaces returns how many faces b holds: 1 for a font, n for a collection, 0 if unreadable.
func CountFaces(b []byte) int {
	return len(parseFonts(b))
}

// parseFonts handles single fonts and collections (.ttc/.otc, common on Android and macOS).
func parseFonts(b []byte) []*sfnt.Font {
	if f, err := sfnt.Parse(b); err == nil {
		return []*sfnt.Font{f}
	}
	c, err := sfnt.ParseCollection(b)
	if err != nil {
		return nil
	}
	var out []*sfnt.Font
	for i := range c.NumFonts() {
		if f, err := c.Font(i); err == nil {
			out = append(out, f)
		}
	}
	return out
}
