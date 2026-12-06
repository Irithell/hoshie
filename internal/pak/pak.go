// Package pak reads and writes asset packs: a single zip file with a manifest.json
// that lists its assets (fonts today). One pack serves every platform.
package pak

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"strings"
)

// Format is the newest manifest format this build understands.
const Format = 1

// DefaultFontsName is the file name looked up next to the executable.
const DefaultFontsName = "hoshie-fonts.pak"

const (
	manifestName = "manifest.json"
	maxFileSize  = 64 << 20 // per entry, uncompressed; guards against zip bombs
)

type Manifest struct {
	Format   int      `json:"format"`
	Name     string   `json:"name"`
	Version  string   `json:"version"`
	Fonts    []Asset  `json:"fonts"`
	Licenses []string `json:"licenses"`
}

// Asset is a file in the pack. Role is informational (e.g. "cjk-jp") and shown in reports.
type Asset struct {
	File string `json:"file"`
	Role string `json:"role"`
}

type Pak struct {
	Manifest
	Path string
	zr   *zip.ReadCloser
	byN  map[string]*zip.File
}

// Open reads and validates a pack. It does not load the assets themselves.
func Open(file string) (*Pak, error) {
	zr, err := zip.OpenReader(file)
	if err != nil {
		return nil, fmt.Errorf("pak %s: %w", file, err)
	}
	p := &Pak{Path: file, zr: zr, byN: map[string]*zip.File{}}
	for _, f := range zr.File {
		p.byN[f.Name] = f
	}
	if err := p.load(); err != nil {
		zr.Close()
		return nil, fmt.Errorf("pak %s: %w", file, err)
	}
	return p, nil
}

func (p *Pak) load() error {
	b, err := p.ReadFile(manifestName)
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p.Manifest); err != nil {
		return fmt.Errorf("manifest: %w", err)
	}
	return p.Manifest.validate(func(name string) bool { _, ok := p.byN[name]; return ok })
}

func (m *Manifest) validate(exists func(string) bool) error {
	switch {
	case m.Format < 1:
		return errors.New("manifest: missing format")
	case m.Format > Format:
		return fmt.Errorf("manifest format %d is newer than this build supports (%d); update hoshie", m.Format, Format)
	case m.Name == "" || m.Version == "":
		return errors.New("manifest: name and version are required")
	case len(m.Licenses) == 0:
		return errors.New("manifest: at least one license file is required")
	}
	var names []string
	for _, a := range m.Fonts {
		names = append(names, a.File)
	}
	for _, n := range append(names, m.Licenses...) {
		if err := checkName(n); err != nil {
			return err
		}
		if !exists(n) {
			return fmt.Errorf("manifest lists %q but the pack does not contain it", n)
		}
	}
	return nil
}

// checkName rejects names that could escape the pack if a tool ever extracted it.
func checkName(n string) error {
	if n == "" || n == manifestName || path.IsAbs(n) || strings.Contains(n, `\`) || path.Clean(n) != n || strings.HasPrefix(n, "../") || n == ".." {
		return fmt.Errorf("invalid asset name %q", n)
	}
	return nil
}

// ReadFile returns an entry's contents.
func (p *Pak) ReadFile(name string) ([]byte, error) {
	f, ok := p.byN[name]
	if !ok {
		return nil, fmt.Errorf("%s: not in pack", name)
	}
	if f.UncompressedSize64 > maxFileSize {
		return nil, fmt.Errorf("%s: %d bytes exceeds the %d limit", name, f.UncompressedSize64, maxFileSize)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	defer rc.Close()
	b, err := io.ReadAll(io.LimitReader(rc, maxFileSize+1))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if len(b) > maxFileSize {
		return nil, fmt.Errorf("%s: exceeds the %d limit", name, maxFileSize)
	}
	return b, nil
}

func (p *Pak) Close() error { return p.zr.Close() }

// Write builds a pack from a manifest and the files it names.
func Write(w io.Writer, m Manifest, files map[string][]byte) error {
	if m.Format == 0 {
		m.Format = Format
	}
	if err := m.validate(func(n string) bool { _, ok := files[n]; return ok }); err != nil {
		return err
	}
	zw := zip.NewWriter(w)
	mb, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := add(zw, manifestName, mb); err != nil {
		return err
	}
	for _, a := range m.Fonts {
		if err := add(zw, a.File, files[a.File]); err != nil {
			return err
		}
	}
	for _, l := range m.Licenses {
		if err := add(zw, l, files[l]); err != nil {
			return err
		}
	}
	return zw.Close()
}

func add(zw *zip.Writer, name string, b []byte) error {
	// zero timestamp keeps builds reproducible
	f, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate})
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	return err
}
