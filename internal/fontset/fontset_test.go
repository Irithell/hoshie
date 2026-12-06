package fontset

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Irithell/hoshie/internal/pak"
)

func readFont(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "card", "fonts", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestSystemKeepsUnmatchedFiles(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "heart.ttf"), readFont(t, "HoshieHeart-Regular.ttf"), 0o644)
	os.WriteFile(filepath.Join(dir, "mono.ttf"), readFont(t, "NotoSansMono-Regular.ttf"), 0o644)
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("not a font"), 0o644)
	s := newSystem([]string{dir})

	if f := s.find('惣'); f != nil {
		t.Fatal("found a CJK glyph in latin fonts")
	}
	// both files missed the rune above; they must still be searchable
	if s.find('A') == nil || s.find('♥') == nil {
		t.Fatal("a file that missed an earlier rune was dropped")
	}
	os.RemoveAll(dir)
	if s.find('A') == nil {
		t.Error("answer was not memoised")
	}
}

func buildPak(t *testing.T, font []byte) string {
	t.Helper()
	var buf bytes.Buffer
	m := pak.Manifest{Name: "test", Version: "1", Fonts: []pak.Asset{{File: "fonts/x.ttf", Role: "test-role"}}, Licenses: []string{"OFL.txt"}}
	if err := pak.Write(&buf, m, map[string][]byte{"fonts/x.ttf": font, "OFL.txt": []byte("l")}); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "f.pak")
	os.WriteFile(p, buf.Bytes(), 0o644)
	return p
}

func TestLoadWithPak(t *testing.T) {
	base, _, err := Load(Options{NoSystem: true, Pak: ""})
	if err != nil {
		t.Fatal(err)
	}
	f, rep, err := Load(Options{Pak: buildPak(t, readFont(t, "NotoSerif-Regular.ttf")), NoSystem: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Serif) != len(base.Serif)+1 || rep.PakVersion != "1" || rep.PakRoles[0] != "test-role" {
		t.Fatalf("pak font not appended: %d vs %d faces, report %+v", len(f.Serif), len(base.Serif), rep)
	}
	if f.Fallback != nil || rep.SystemDirs != nil {
		t.Error("system fallback enabled despite NoSystem")
	}
	if !strings.Contains(rep.String(), "test-role") {
		t.Errorf("report %q", rep)
	}
}

func TestLoadErrors(t *testing.T) {
	if _, _, err := Load(Options{Pak: filepath.Join(t.TempDir(), "missing.pak")}); err == nil {
		t.Error("explicit missing pak accepted")
	}
	if _, _, err := Load(Options{Pak: buildPak(t, []byte("not a font"))}); err == nil {
		t.Error("pak with a broken font accepted")
	}
}

func TestLoadSystemFallback(t *testing.T) {
	dir := t.TempDir()
	f, rep, err := Load(Options{SystemDirs: []string{dir}})
	if err != nil {
		t.Fatal(err)
	}
	if f.Fallback == nil || len(rep.SystemDirs) != 1 {
		t.Fatal("system fallback not wired")
	}
	if f.Fallback('惣') != nil {
		t.Error("empty dir produced a font")
	}
}
