package card

import (
	"math"
	"slices"

	"golang.org/x/image/font"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// Font is a fallback chain (first face that has the glyph wins) at a pixel size.
// Fallback, when set, is asked for runes no face in the chain covers.
type Font struct {
	Faces    []*sfnt.Font
	Size     float64
	Fallback func(rune) *sfnt.Font
}

type glyph struct {
	f  *sfnt.Font
	gi sfnt.GlyphIndex
	x  float64
}

func (f Font) ppem() fixed.Int26_6 { return fixed.Int26_6(math.Round(f.Size * 64)) }

func (f Font) pick(b *sfnt.Buffer, r rune) (*sfnt.Font, sfnt.GlyphIndex) {
	for _, face := range f.Faces {
		if gi, err := face.GlyphIndex(b, r); err == nil && gi != 0 {
			return face, gi
		}
	}
	if f.Fallback != nil {
		if face := f.Fallback(r); face != nil {
			if gi, err := face.GlyphIndex(b, r); err == nil && gi != 0 {
				return face, gi
			}
		}
	}
	return f.Faces[0], 0
}

// Covers reports whether every rune of s has a glyph in the current font.
func (c *Canvas) Covers(s string) bool {
	return len(c.Missing(s)) == 0
}

// Missing returns the distinct runes of s that no face in the current font covers.
// FillText leaves them out instead of drawing an empty box.
func (c *Canvas) Missing(s string) []rune {
	var out []rune
	for _, r := range s {
		if r == ' ' || slices.Contains(out, r) {
			continue
		}
		if _, gi := c.st.font.pick(&c.buf, r); gi == 0 {
			out = append(out, r)
		}
	}
	return out
}

// layout positions glyphs with advances rounded to whole pixels (pango with hint metrics on).
func (f Font) layout(b *sfnt.Buffer, s string) ([]glyph, float64) {
	var gs []glyph
	x := 0.0
	ppem := f.ppem()
	var prev *glyph
	for _, r := range s {
		face, gi := f.pick(b, r)
		if gi == 0 && r != ' ' {
			continue // no font has it: skip rather than draw .notdef
		}
		if prev != nil && prev.f == face {
			if k, err := face.Kern(b, prev.gi, gi, ppem, font.HintingNone); err == nil {
				x += float64(k) / 64
			}
		}
		gs = append(gs, glyph{face, gi, x})
		adv, err := face.GlyphAdvance(b, gi, ppem, font.HintingNone)
		if err == nil {
			x += float64(adv) / 64
		}
		prev = &gs[len(gs)-1]
	}
	return gs, x
}

func (f Font) metrics(b *sfnt.Buffer) (asc, desc float64) {
	m, err := f.Faces[0].Metrics(b, f.ppem(), font.HintingNone)
	if err != nil {
		return f.Size * 0.8, f.Size * 0.2
	}
	return math.Round(float64(m.Ascent) / 64), math.Round(float64(m.Descent) / 64)
}

func (c *Canvas) MeasureText(s string) float64 {
	_, w := c.st.font.layout(&c.buf, s)
	return w
}

func (c *Canvas) FillText(s string, x, y float64) {
	f := c.st.font
	gs, w := f.layout(&c.buf, s)
	pw := int(math.Round(w))
	switch c.st.align {
	case "center":
		x -= float64(pw / 2) // integer division, as node-canvas does with pixel extents
	case "right", "end":
		x -= float64(pw)
	}
	asc, desc := f.metrics(&c.buf)
	switch c.st.baseline {
	case "middle":
		y = y - (asc+desc)/2 + asc
	case "top":
		y += asc
	case "bottom":
		y -= desc
	}
	var polys [][]pt
	ppem := f.ppem()
	for _, g := range gs {
		segs, err := g.f.LoadGlyph(&c.buf, g.gi, ppem, nil)
		if err != nil {
			continue
		}
		ox, oy := x+g.x, y
		var cur []pt
		var last pt
		add := func(p pt) { cur = append(cur, c.st.m.apply(p.x, p.y)); last = p }
		fp := func(p fixed.Point26_6) pt { return pt{ox + float64(p.X)/64, oy + float64(p.Y)/64} }
		for _, s := range segs {
			switch s.Op {
			case sfnt.SegmentOpMoveTo:
				if len(cur) > 1 {
					polys = append(polys, cur)
				}
				cur = nil
				add(fp(s.Args[0]))
			case sfnt.SegmentOpLineTo:
				add(fp(s.Args[0]))
			case sfnt.SegmentOpQuadTo:
				p0, p1, p2 := last, fp(s.Args[0]), fp(s.Args[1])
				n := flatSteps(math.Hypot(p0.x-2*p1.x+p2.x, p0.y-2*p1.y+p2.y) / 4)
				for i := 1; i <= n; i++ {
					t := float64(i) / float64(n)
					u := 1 - t
					add(pt{u*u*p0.x + 2*u*t*p1.x + t*t*p2.x, u*u*p0.y + 2*u*t*p1.y + t*t*p2.y})
				}
			case sfnt.SegmentOpCubeTo:
				p0, p1, p2, p3 := last, fp(s.Args[0]), fp(s.Args[1]), fp(s.Args[2])
				d := math.Max(math.Hypot(p0.x-2*p1.x+p2.x, p0.y-2*p1.y+p2.y), math.Hypot(p1.x-2*p2.x+p3.x, p1.y-2*p2.y+p3.y)) * 0.75
				n := flatSteps(d)
				for i := 1; i <= n; i++ {
					t := float64(i) / float64(n)
					u := 1 - t
					add(pt{
						u*u*u*p0.x + 3*u*u*t*p1.x + 3*u*t*t*p2.x + t*t*t*p3.x,
						u*u*u*p0.y + 3*u*u*t*p1.y + 3*u*t*t*p2.y + t*t*t*p3.y,
					})
				}
			}
		}
		if len(cur) > 1 {
			polys = append(polys, cur)
		}
	}
	c.paintPolys(polys, c.st.fill)
}
