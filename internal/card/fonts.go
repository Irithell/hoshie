package card

import (
	"embed"
	"fmt"

	"golang.org/x/image/font/sfnt"
)

// Subsets of Noto (text and symbols) and Liberation Sans (renamed Hoshie Heart), SIL Open Font License 1.1
// (fonts/OFL.txt). Regenerate with scripts/subset_fonts.py.
//
//go:embed fonts/*.ttf
var embedded embed.FS

// DefaultFonts returns the embedded font set. extra faces (for example the CJK
// fonts of a font pack) are appended as the last fallback of every family.
func DefaultFonts(extra ...*sfnt.Font) (*Fonts, error) {
	load := func(name string) (*sfnt.Font, error) {
		b, err := embedded.ReadFile("fonts/" + name + ".ttf")
		if err != nil {
			return nil, err
		}
		return sfnt.Parse(b)
	}
	names := []string{
		"NotoSansMono-Bold", "NotoSansMono-Regular", "NotoSans-Bold", "NotoSans-Regular", "NotoSerif-Regular",
		"HoshieHeart-Regular", "NotoSansSymbols2-Regular", "NotoSansSymbols-Regular", "NotoSansMath-Regular",
	}
	faces := make([]*sfnt.Font, len(names))
	for i, n := range names {
		f, err := load(n)
		if err != nil {
			return nil, fmt.Errorf("embedded font %s: %w", n, err)
		}
		faces[i] = f
	}
	// ♥ first: an Arial-metric glyph, so the text after it lands where it did in node-canvas.
	// Then the symbol fonts, so ★ ♪ and friends look the same on every machine, and only
	// then the extra faces (font pack), whose own symbols would not match the card's style.
	tail := append([]*sfnt.Font{faces[5], faces[6], faces[7], faces[8]}, extra...)
	chain := func(primary *sfnt.Font) []*sfnt.Font { return append([]*sfnt.Font{primary}, tail...) }
	return &Fonts{
		MonoBold: chain(faces[0]),
		Mono:     chain(faces[1]),
		SansBold: chain(faces[2]),
		Sans:     chain(faces[3]),
		Serif:    chain(faces[4]),
	}, nil
}
