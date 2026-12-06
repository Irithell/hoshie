package card

import (
	"testing"

	"golang.org/x/image/font/sfnt"
)

func TestCovers(t *testing.T) {
	f, err := DefaultFonts()
	if err != nil {
		t.Fatal(err)
	}
	c := NewCanvas(10, 10)
	c.SetFont(Font{Faces: f.Serif, Size: 10})
	if !c.Covers("Asuka ♥ Ōtsutsuki") {
		t.Error("embedded fonts should cover latin, macrons and ♥")
	}
	if c.Covers("惣流") {
		t.Error("embedded fonts have no CJK")
	}
}

func TestCoversUsesFallback(t *testing.T) {
	f, _ := DefaultFonts()
	c := NewCanvas(10, 10)
	asked := 0
	c.SetFont(Font{Faces: f.Serif, Size: 10, Fallback: func(r rune) *sfnt.Font { asked++; return f.Serif[0] }})
	if c.Covers("惣") || asked == 0 {
		t.Error("fallback not consulted, or a font without the glyph counted as coverage")
	}
}

func TestMissing_SymbolsEmbeddedHangulNot(t *testing.T) {
	f, err := DefaultFonts()
	if err != nil {
		t.Fatal(err)
	}
	c := NewCanvas(40, 20)
	c.SetFont(Font{Faces: f.SansBold, Size: 16})
	if m := c.Missing("★ STAR ♪ → ✿ ❤ ☆"); len(m) != 0 {
		t.Fatalf("embedded symbol fonts should cover these, missing %q", m)
	}
	if m := c.Missing("쿤 쿤 A"); len(m) != 1 || m[0] != '쿤' {
		t.Fatalf("Missing = %q, want [쿤]", m)
	}
}

func TestFillText_SkipsUncoveredRunes(t *testing.T) {
	f, _ := DefaultFonts()
	c := NewCanvas(40, 20)
	c.SetFont(Font{Faces: f.Sans, Size: 16})
	c.SetFill("#ffffff")
	c.FillText("쿤", 2, 16)
	for _, v := range c.Pix {
		if v != 0 {
			t.Fatal("an uncovered rune was drawn (likely as an empty box)")
		}
	}
}
