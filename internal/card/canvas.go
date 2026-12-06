// Package card is a minimal 2D canvas that mirrors the subset of node-canvas
// (cairo) behaviour the card templates use, so ported templates keep their look.
package card

import (
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"image"
	"image/draw"
	"math"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/vector"
)

type Op int

const (
	OpSourceOver Op = iota
	OpScreen
	OpColorDodge
)

// Color is non-premultiplied, components in 0..1.
type Color struct{ R, G, B, A float64 }

func MustColor(s string) Color {
	c, err := ParseColor(s)
	if err != nil {
		panic(err)
	}
	return c
}

// ParseColor accepts "#rrggbb" and "rgba(r, g, b, a)".
func ParseColor(s string) (Color, error) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "#") && len(s) == 7 {
		v, err := strconv.ParseUint(s[1:], 16, 32)
		if err != nil {
			return Color{}, err
		}
		return Color{float64(v>>16&255) / 255, float64(v>>8&255) / 255, float64(v&255) / 255, 1}, nil
	}
	if strings.HasPrefix(s, "rgba(") && strings.HasSuffix(s, ")") {
		parts := strings.Split(s[5:len(s)-1], ",")
		if len(parts) == 4 {
			var f [4]float64
			for i, p := range parts {
				v, err := strconv.ParseFloat(strings.TrimSpace(p), 64)
				if err != nil {
					return Color{}, err
				}
				f[i] = v
			}
			return Color{f[0] / 255, f[1] / 255, f[2] / 255, f[3]}, nil
		}
	}
	return Color{}, fmt.Errorf("unsupported color %q", s)
}

type pt struct{ x, y float64 }

type matrix struct{ a, b, c, d, e, f float64 }

func (m matrix) apply(x, y float64) pt {
	return pt{m.a*x + m.c*y + m.e, m.b*x + m.d*y + m.f}
}

// Gradient is a linear gradient in user space, resolved against the transform at fill time.
type Gradient struct {
	x0, y0, x1, y1 float64
	stops          []stop
}

type stop struct {
	t float64
	c Color
}

func (g *Gradient) AddColorStop(t float64, c string) {
	g.stops = append(g.stops, stop{t, MustColor(c)})
}

// mask is an 8-bit coverage buffer placed at (x0,y0) in device space; a nil
// buffer means full coverage.
type mask struct {
	x0, y0, w, h int
	a            []uint8
}

func (m *mask) at(x, y int) uint8 {
	x -= m.x0
	y -= m.y0
	if x < 0 || y < 0 || x >= m.w || y >= m.h {
		return 0
	}
	return m.a[y*m.w+x]
}

type state struct {
	m           matrix
	fill        any // Color or *Gradient
	stroke      any
	lineWidth   float64
	shadowColor Color
	shadowBlur  int
	op          Op
	clip        *mask
	font        Font
	align       string
	baseline    string
}

type subpath struct {
	pts    []pt
	closed bool
}

// Canvas holds premultiplied RGBA float pixels.
type Canvas struct {
	W, H  int
	Pix   []float32
	st    state
	stack []state
	path  []subpath
	z     vector.Rasterizer
	buf   sfnt.Buffer

	// scratch buffers reused across operations to keep allocations flat
	maskBuf  []uint8
	alphaImg image.Alpha
	blurSAT  []int32
	shiftSrc []float32
	shiftPad []float32
	shiftOut []float32
	rowBuf   []float32
}

// grow returns s resized to n zeroed elements, reallocating only when it must.
func grow[T any](s *[]T, n int) []T {
	if cap(*s) < n {
		*s = make([]T, n)
	} else {
		*s = (*s)[:n]
		clear(*s)
	}
	return *s
}

func NewCanvas(w, h int) *Canvas {
	c := &Canvas{W: w, H: h, Pix: make([]float32, w*h*4)}
	c.st = state{m: matrix{a: 1, d: 1}, fill: Color{0, 0, 0, 1}, stroke: Color{0, 0, 0, 1}, lineWidth: 1, align: "start", baseline: "alphabetic"}
	return c
}

func (c *Canvas) Save() { c.stack = append(c.stack, c.st) }
func (c *Canvas) Restore() {
	if n := len(c.stack); n > 0 {
		c.st = c.stack[n-1]
		c.stack = c.stack[:n-1]
	}
}

func (c *Canvas) Translate(x, y float64) {
	c.st.m.e += c.st.m.a*x + c.st.m.c*y
	c.st.m.f += c.st.m.b*x + c.st.m.d*y
}

func (c *Canvas) SetFill(v any)            { c.st.fill = normPaint(v) }
func (c *Canvas) SetStroke(v any)          { c.st.stroke = normPaint(v) }
func (c *Canvas) SetLineWidth(w float64)   { c.st.lineWidth = w }
func (c *Canvas) SetShadowColor(s string)  { c.st.shadowColor = MustColor(s) }
func (c *Canvas) SetShadowBlur(b float64)  { c.st.shadowBlur = int(b) } // node-canvas stores an int
func (c *Canvas) SetComposite(op Op)       { c.st.op = op }
func (c *Canvas) SetFont(f Font)           { c.st.font = f }
func (c *Canvas) SetTextAlign(a string)    { c.st.align = a }
func (c *Canvas) SetTextBaseline(b string) { c.st.baseline = b }
func (c *Canvas) CreateLinearGradient(x0, y0, x1, y1 float64) *Gradient {
	return &Gradient{x0: x0, y0: y0, x1: x1, y1: y1}
}

func normPaint(v any) any {
	if s, ok := v.(string); ok {
		return MustColor(s)
	}
	return v
}

// ---- path building (points stored in device space, like cairo) ----

func (c *Canvas) BeginPath() { c.path = c.path[:0] }

func (c *Canvas) MoveTo(x, y float64) {
	c.path = append(c.path, subpath{pts: []pt{c.st.m.apply(x, y)}})
}

func (c *Canvas) lineToDev(p pt) {
	if len(c.path) == 0 {
		c.path = append(c.path, subpath{pts: []pt{p}})
		return
	}
	sp := &c.path[len(c.path)-1]
	if sp.closed {
		c.path = append(c.path, subpath{pts: []pt{sp.pts[0], p}})
		return
	}
	sp.pts = append(sp.pts, p)
}

func (c *Canvas) LineTo(x, y float64) { c.lineToDev(c.st.m.apply(x, y)) }

func (c *Canvas) QuadraticCurveTo(cpx, cpy, x, y float64) {
	if len(c.path) == 0 {
		c.MoveTo(cpx, cpy)
	}
	sp := c.path[len(c.path)-1]
	p0 := sp.pts[len(sp.pts)-1]
	p1, p2 := c.st.m.apply(cpx, cpy), c.st.m.apply(x, y)
	n := flatSteps(math.Hypot(p0.x-2*p1.x+p2.x, p0.y-2*p1.y+p2.y) / 4)
	for i := 1; i <= n; i++ {
		t := float64(i) / float64(n)
		u := 1 - t
		c.lineToDev(pt{u*u*p0.x + 2*u*t*p1.x + t*t*p2.x, u*u*p0.y + 2*u*t*p1.y + t*t*p2.y})
	}
}

// Arc supports clockwise arcs only (all the templates need).
func (c *Canvas) Arc(x, y, r, a0, a1 float64) {
	sweep := a1 - a0
	n := int(math.Ceil(math.Abs(sweep) / (2 * math.Acos(1-tolerance/math.Max(r, tolerance)))))
	if n < 4 {
		n = 4
	}
	for i := 0; i <= n; i++ {
		a := a0 + sweep*float64(i)/float64(n)
		c.lineToDev(c.st.m.apply(x+r*math.Cos(a), y+r*math.Sin(a)))
	}
}

func (c *Canvas) ClosePath() {
	if len(c.path) > 0 {
		c.path[len(c.path)-1].closed = true
	}
}

func (c *Canvas) Rect(x, y, w, h float64) {
	c.MoveTo(x, y)
	c.LineTo(x+w, y)
	c.LineTo(x+w, y+h)
	c.LineTo(x, y+h)
	c.ClosePath()
}

const tolerance = 0.1 // cairo's default flattening tolerance

func flatSteps(dev float64) int {
	n := int(math.Ceil(math.Sqrt(dev / tolerance)))
	if n < 1 {
		return 1
	}
	return n
}

// ---- rasterization ----

func bounds(polys [][]pt) (x1, y1, x2, y2 float64) {
	x1, y1, x2, y2 = math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, p := range polys {
		for _, q := range p {
			x1, y1 = math.Min(x1, q.x), math.Min(y1, q.y)
			x2, y2 = math.Max(x2, q.x), math.Max(y2, q.y)
		}
	}
	return
}

// raster fills polys (nonzero) into a mask covering their bounds, clipped to [0,w)x[0,h)
// after shifting by (dx,dy).
// The returned mask aliases scratch memory unless keep is set.
func (c *Canvas) raster(polys [][]pt, dx, dy float64, w, h int, keep bool) *mask {
	x1, y1, x2, y2 := bounds(polys)
	if math.IsInf(x1, 0) {
		return nil
	}
	ix0 := max(int(math.Floor(x1+dx)), 0)
	iy0 := max(int(math.Floor(y1+dy)), 0)
	ix1 := min(int(math.Ceil(x2+dx)), w)
	iy1 := min(int(math.Ceil(y2+dy)), h)
	if ix1 <= ix0 || iy1 <= iy0 {
		return nil
	}
	mw, mh := ix1-ix0, iy1-iy0
	c.z.Reset(mw, mh)
	c.z.DrawOp = draw.Src
	ox, oy := dx-float64(ix0), dy-float64(iy0)
	for _, p := range polys {
		if len(p) < 2 {
			continue
		}
		c.z.MoveTo(float32(p[0].x+ox), float32(p[0].y+oy))
		for _, q := range p[1:] {
			c.z.LineTo(float32(q.x+ox), float32(q.y+oy))
		}
		c.z.ClosePath()
	}
	var px []uint8
	if keep {
		px = make([]uint8, mw*mh)
	} else {
		px = grow(&c.maskBuf, mw*mh)
	}
	c.alphaImg = image.Alpha{Pix: px, Stride: mw, Rect: image.Rect(0, 0, mw, mh)}
	c.z.Draw(&c.alphaImg, c.alphaImg.Rect, image.Opaque, image.Point{})
	return &mask{ix0, iy0, mw, mh, px}
}

func (c *Canvas) fillPolys() [][]pt {
	out := make([][]pt, 0, len(c.path))
	for _, sp := range c.path {
		out = append(out, sp.pts)
	}
	return out
}

// strokePolys outlines each subpath as a closed ring with miter joins.
// shortcut: open subpaths are stroked as if closed and miterLimit is ignored;
// the cyberpunk template only strokes closed shapes and full circles. Add caps/bevels for new templates.
func (c *Canvas) strokePolys() [][]pt {
	h := c.st.lineWidth / 2
	var out [][]pt
	for _, sp := range c.path {
		p := dedupe(sp.pts)
		if len(p) < 2 {
			continue
		}
		outer, inner := offsetRing(p, h), offsetRing(p, -h)
		for i, j := 0, len(inner)-1; i < j; i, j = i+1, j-1 {
			inner[i], inner[j] = inner[j], inner[i]
		}
		out = append(out, outer, inner)
	}
	return out
}

func dedupe(p []pt) []pt {
	out := []pt{p[0]}
	for _, q := range p[1:] {
		l := out[len(out)-1]
		if math.Abs(q.x-l.x) > 1e-9 || math.Abs(q.y-l.y) > 1e-9 {
			out = append(out, q)
		}
	}
	if len(out) > 2 {
		f, l := out[0], out[len(out)-1]
		if math.Abs(f.x-l.x) < 1e-9 && math.Abs(f.y-l.y) < 1e-9 {
			out = out[:len(out)-1]
		}
	}
	return out
}

func offsetRing(p []pt, d float64) []pt {
	n := len(p)
	out := make([]pt, n)
	for i := range p {
		a, b, cc := p[(i+n-1)%n], p[i], p[(i+1)%n]
		n1 := normal(a, b)
		n2 := normal(b, cc)
		// intersection of the two offset lines (miter)
		mx, my := n1.x+n2.x, n1.y+n2.y
		dot := 1 + n1.x*n2.x + n1.y*n2.y
		if dot < 1e-6 {
			out[i] = pt{b.x + n1.x*d, b.y + n1.y*d}
			continue
		}
		out[i] = pt{b.x + mx*d/dot, b.y + my*d/dot}
	}
	return out
}

func normal(a, b pt) pt {
	dx, dy := b.x-a.x, b.y-a.y
	l := math.Hypot(dx, dy)
	if l == 0 {
		return pt{}
	}
	return pt{-dy / l, dx / l}
}

// ---- drawing ----

func (c *Canvas) Fill()   { c.paintPolys(c.fillPolys(), c.st.fill) }
func (c *Canvas) Stroke() { c.paintPolys(c.strokePolys(), c.st.stroke) }

func (c *Canvas) FillRect(x, y, w, h float64) {
	saved := c.path
	c.path = nil
	c.Rect(x, y, w, h)
	c.Fill()
	c.path = saved
}

func (c *Canvas) Clip() {
	m := c.raster(c.fillPolys(), 0, 0, c.W, c.H, true)
	if m == nil {
		m = &mask{}
	}
	if old := c.st.clip; old != nil {
		nm := &mask{m.x0, m.y0, m.w, m.h, make([]uint8, len(m.a))}
		for y := 0; y < m.h; y++ {
			for x := 0; x < m.w; x++ {
				i := y*m.w + x
				nm.a[i] = mul8(m.a[i], old.at(x+m.x0, y+m.y0))
			}
		}
		m = nm
	}
	c.st.clip = m
}

func mul8(a, b uint8) uint8 {
	t := uint32(a)*uint32(b) + 0x80
	return uint8(((t >> 8) + t) >> 8)
}

func (c *Canvas) hasShadow() bool { return c.st.shadowColor.A > 0 && c.st.shadowBlur > 0 }

func (c *Canvas) paintPolys(polys [][]pt, paint any) {
	if c.hasShadow() {
		c.shadow(polys)
	}
	m := c.raster(polys, 0, 0, c.W, c.H, false)
	if m == nil {
		return
	}
	c.composite(m, c.paintSampler(paint))
}

// sampler returns premultiplied RGBA for n pixels of row y starting at x0. It may fill
// buf (len >= 4n) or return a slice of its own memory.
type sampler func(y, x0, n int, buf []float32) []float32

func (c *Canvas) paintSampler(p any) sampler {
	switch v := p.(type) {
	case Color:
		r, g, b, a := float32(v.R*v.A), float32(v.G*v.A), float32(v.B*v.A), float32(v.A)
		return func(_, _, n int, buf []float32) []float32 {
			for i := 0; i < n*4; i += 4 {
				buf[i], buf[i+1], buf[i+2], buf[i+3] = r, g, b, a
			}
			return buf
		}
	case *Gradient:
		return c.gradientSampler(v)
	}
	panic(fmt.Sprintf("unsupported paint %T", p))
}

const gradLUT = 4096

func (c *Canvas) gradientSampler(g *Gradient) sampler {
	// premultiplied colour table along t in [0,1]; error stays below 1/4096 of a stop span
	lut := make([]float32, (gradLUT+1)*4)
	for i := 0; i <= gradLUT; i++ {
		col := g.at(float64(i) / gradLUT)
		lut[i*4], lut[i*4+1], lut[i*4+2], lut[i*4+3] = float32(col.R*col.A), float32(col.G*col.A), float32(col.B*col.A), float32(col.A)
	}
	m := c.st.m
	det := m.a*m.d - m.b*m.c
	dx, dy := g.x1-g.x0, g.y1-g.y0
	l2 := dx*dx + dy*dy
	tAt := func(x, y float64) float64 {
		// device pixel centre back to user space
		px, py := x+0.5-m.e, y+0.5-m.f
		ux := (m.d*px - m.c*py) / det
		uy := (-m.b*px + m.a*py) / det
		return ((ux-g.x0)*dx + (uy-g.y0)*dy) / l2
	}
	step := tAt(1, 0) - tAt(0, 0)
	return func(y, x0, n int, buf []float32) []float32 {
		t := tAt(float64(x0), float64(y))
		for i := 0; i < n*4; i += 4 {
			k := int(math.Round(min(max(t, 0), 1) * gradLUT))
			copy(buf[i:i+4], lut[k*4:k*4+4])
			t += step
		}
		return buf
	}
}

// at interpolates non-premultiplied stops, like pixman's gradient walker.
func (g *Gradient) at(t float64) Color {
	s := g.stops
	if t <= s[0].t {
		return s[0].c
	}
	for i := 1; i < len(s); i++ {
		if t <= s[i].t {
			a, b := s[i-1], s[i]
			f := (t - a.t) / (b.t - a.t)
			return Color{a.c.R + (b.c.R-a.c.R)*f, a.c.G + (b.c.G-a.c.G)*f, a.c.B + (b.c.B-a.c.B)*f, a.c.A + (b.c.A-a.c.A)*f}
		}
	}
	return s[len(s)-1].c
}

// composite blends src through coverage m and the clip with the current operator.
func (c *Canvas) composite(m *mask, src sampler) {
	clip := c.st.clip
	op := c.st.op
	buf := grow(&c.rowBuf, m.w*4)
	for y := 0; y < m.h; y++ {
		dy := y + m.y0
		var covRow, clipRow []uint8
		if m.a != nil {
			covRow = m.a[y*m.w : (y+1)*m.w]
		}
		clipX := 0
		if clip != nil {
			cy := dy - clip.y0
			if cy < 0 || cy >= clip.h {
				continue
			}
			clipRow = clip.a[cy*clip.w : (cy+1)*clip.w]
			clipX = clip.x0 - m.x0
		}
		s := src(dy, m.x0, m.w, buf)
		pix := c.Pix[(dy*c.W+m.x0)*4 : (dy*c.W+m.x0+m.w)*4]
		for x := range m.w {
			k := float32(1)
			if covRow != nil {
				cov := covRow[x]
				if cov == 0 {
					continue
				}
				k = float32(cov) * (1.0 / 255)
			}
			if clipRow != nil {
				cx := x - clipX
				if cx < 0 || cx >= len(clipRow) || clipRow[cx] == 0 {
					continue
				}
				k *= float32(clipRow[cx]) * (1.0 / 255)
			}
			sp := s[x*4 : x*4+4 : x*4+4]
			sr, sg, sb, sa := sp[0]*k, sp[1]*k, sp[2]*k, sp[3]*k
			p := pix[x*4 : x*4+4 : x*4+4]
			switch op {
			case OpSourceOver:
				ia := 1 - sa
				p[0] = sr + p[0]*ia
				p[1] = sg + p[1]*ia
				p[2] = sb + p[2]*ia
				p[3] = sa + p[3]*ia
			case OpScreen:
				// separable blend; the destination is always opaque in our templates
				p[0] += sr * (1 - p[0])
				p[1] += sg * (1 - p[1])
				p[2] += sb * (1 - p[2])
			case OpColorDodge:
				if sa > 0 {
					p[0] = dodge(p[0], sr, sa)
					p[1] = dodge(p[1], sg, sa)
					p[2] = dodge(p[2], sb, sa)
				}
			}
		}
	}
}

// dodge is the PDF color-dodge blend over an opaque destination (pixman semantics).
func dodge(d, s, sa float32) float32 {
	var b float32
	switch sc := s / sa; {
	case d == 0:
		b = 0
	case sc >= 1:
		b = 1
	default:
		b = min(1, d/(1-sc))
	}
	return sa*b + d*(1-sa)
}

// ---- shadows (port of node-canvas Context2d::shadow + blur) ----

// shadow draws the blurred shadow of polys. Shadow colors are solid, so only the
// alpha plane is blurred and the colour is applied while compositing (node-canvas
// blurs all 4 premultiplied channels; the difference is under 1/255 per channel).
func (c *Canvas) shadow(polys [][]pt) {
	x1, y1, x2, y2 := bounds(polys)
	if math.IsInf(x1, 0) {
		return
	}
	pad := c.st.shadowBlur * 2
	sw, sh := int(x2-x1+float64(2*pad)), int(y2-y1+float64(2*pad))
	sc := c.st.shadowColor
	key := shadowKey(polys, x1, y1, sw, sh, c.st.shadowBlur, to8(sc.A))
	buf := shadows.get(key)
	if buf == nil {
		m := c.raster(polys, float64(pad)-x1, float64(pad)-y1, sw, sh, false)
		if m == nil {
			return
		}
		a8 := to8(sc.A)
		buf = make([]uint8, sw*sh)
		for y := 0; y < m.h; y++ {
			row := buf[(y+m.y0)*sw+m.x0:]
			for x, cov := range m.a[y*m.w : (y+1)*m.w] {
				row[x] = mul8(a8, cov)
			}
		}
		boxBlur(buf, sw, sh, c.st.shadowBlur, &c.blurSAT)
		shadows.put(key, buf)
	}
	c.paintAlpha(buf, sw, sh, x1-float64(pad)+1, y1-float64(pad)+1, sc)
}

// The blurred shadow plane depends only on the shape relative to its bounds, the
// blur and the shadow alpha, never on position or colour: the card glow repeats
// across frames and cards, so it is computed once per blur value.
type shadowCache struct {
	mu sync.Mutex
	m  map[uint64][]uint8
}

var shadows = shadowCache{m: map[uint64][]uint8{}}

func (s *shadowCache) get(k uint64) []uint8 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.m[k]
}

func (s *shadowCache) put(k uint64, v []uint8) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.m) >= 256 { // shortcut: drop everything when full; make it an LRU if templates ever use many distinct shadows
		clear(s.m)
	}
	s.m[k] = v
}

func shadowKey(polys [][]pt, x1, y1 float64, sw, sh, blur int, a uint8) uint64 {
	h := fnv.New64a()
	var b [8]byte
	put := func(v int64) {
		binary.LittleEndian.PutUint64(b[:], uint64(v))
		h.Write(b[:])
	}
	put(int64(sw))
	put(int64(sh))
	put(int64(blur))
	put(int64(a))
	for _, p := range polys {
		put(int64(len(p)))
		for _, q := range p {
			put(int64(math.Round((q.x - x1) * 256))) // cairo keeps paths in 24.8 fixed point
			put(int64(math.Round((q.y - y1) * 256)))
		}
	}
	return h.Sum64()
}

func to8(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return uint8(v*255 + 0.5)
}

// boxBlur is Steve Hanov's 3-pass box blur exactly as node-canvas runs it, on one plane.
func boxBlur(pix []uint8, w, h, radius int, sat *[]int32) {
	radius = int(float32(radius)*0.57735 + 0.5)
	if radius < 1 || w <= 2*radius || h <= 2*radius {
		return
	}
	mul := 1.0 / float64((radius*2)*(radius*2))
	pre := grow(sat, w*h)
	for it := 0; it < 3; it++ {
		// summed-area table
		var run int32
		for x := 0; x < w; x++ {
			run += int32(pix[x])
			pre[x] = run
		}
		for y := 1; y < h; y++ {
			run = 0
			row, prev := pre[y*w:(y+1)*w], pre[(y-1)*w:y*w]
			src := pix[y*w : (y+1)*w]
			for x := range row {
				run += int32(src[x])
				row[x] = prev[x] + run
			}
		}
		for y := radius; y < h-radius; y++ {
			top, bot := pre[(y-radius)*w:], pre[(y+radius)*w:]
			out := pix[y*w:]
			for x := radius; x < w-radius; x++ {
				l, r := x-radius, x+radius
				tot := bot[r] + top[l] - bot[l] - top[r]
				out[x] = uint8(float64(tot) * mul)
			}
		}
	}
}

// paintAlpha composites a blurred alpha plane tinted with col at a (possibly fractional) offset.
func (c *Canvas) paintAlpha(buf []uint8, sw, sh int, ox, oy float64, col Color) {
	f := grow(&c.shiftSrc, len(buf))
	for i, v := range buf {
		f[i] = float32(v) * (1.0 / 255)
	}
	m, alpha := c.shifted(f, 1, sw, sh, ox, oy)
	if m == nil {
		return
	}
	r, g, b := float32(col.R), float32(col.G), float32(col.B)
	c.composite(m, func(y, x0, n int, buf []float32) []float32 {
		row := alpha[(y-m.y0)*m.w+x0-m.x0:]
		for i, a := range row[:n] {
			buf[i*4], buf[i*4+1], buf[i*4+2], buf[i*4+3] = r*a, g*a, b*a, a
		}
		return buf
	})
}

// ---- images ----

// Image is a premultiplied float surface.
type Image struct {
	W, H int
	Pix  []float32

	scaled *Image // last resample result, reused across frames
}

func ImageFrom(src image.Image) *Image {
	b := src.Bounds()
	im := &Image{W: b.Dx(), H: b.Dy(), Pix: make([]float32, b.Dx()*b.Dy()*4)}
	for y := 0; y < im.H; y++ {
		for x := 0; x < im.W; x++ {
			r, g, bb, a := src.At(b.Min.X+x, b.Min.Y+y).RGBA() // already premultiplied
			i := (y*im.W + x) * 4
			im.Pix[i], im.Pix[i+1], im.Pix[i+2], im.Pix[i+3] = float32(r)/65535, float32(g)/65535, float32(bb)/65535, float32(a)/65535
		}
	}
	return im
}

// DrawImage scales img to dw x dh with cairo's FILTER_GOOD box kernel
// (reflect edges), then paints it at (dx, dy) with bilinear subpixel placement.
// shortcut: shadows on images are not drawn; no template uses them yet.
func (c *Canvas) DrawImage(img *Image, dx, dy, dw, dh float64) {
	tmp := img.prescale(int(math.Round(dw)), int(math.Round(dh)))
	p := c.st.m.apply(dx, dy)
	m, px := c.shifted(tmp.Pix, 4, tmp.W, tmp.H, p.x, p.y)
	if m == nil {
		return
	}
	c.composite(m, func(y, x0, n int, _ []float32) []float32 {
		i := ((y-m.y0)*m.w + x0 - m.x0) * 4
		return px[i : i+n*4]
	})
}

// shifted places an n-channel float surface at a fractional device offset with
// bilinear sampling (cairo FILTER_GOOD at scale 1) and transparent edges. All pixels
// share one fractional offset, so the weights are constant. Returns a full-coverage
// mask over the affected area and the resampled pixels in that area.
func (c *Canvas) shifted(src []float32, n, sw, sh int, ox, oy float64) (*mask, []float32) {
	cw, ch := c.W, c.H
	fx0, fy0 := math.Floor(ox), math.Floor(oy)
	m := &mask{x0: max(int(fx0), 0), y0: max(int(fy0), 0)}
	m.w = min(int(fx0)+sw+1, cw) - m.x0
	m.h = min(int(fy0)+sh+1, ch) - m.y0
	if m.w <= 0 || m.h <= 0 {
		return nil, nil
	}
	// source sample point for device x is x-ox; taps at floor and floor+1
	wx, wy := ox-fx0, oy-fy0 // weight of the left/top tap is wx/wy
	if wx == 0 {
		wx = 1
	}
	if wy == 0 {
		wy = 1
	}
	// 1px transparent border so the taps never need bounds checks
	pw := sw + 2
	pad := grow(&c.shiftPad, pw*(sh+2)*n)
	for y := 0; y < sh; y++ {
		copy(pad[((y+1)*pw+1)*n:], src[y*sw*n:(y+1)*sw*n])
	}
	w00, w10, w01, w11 := float32(wx*wy), float32((1-wx)*wy), float32(wx*(1-wy)), float32((1-wx)*(1-wy))
	out := grow(&c.shiftOut, m.w*m.h*n)
	for y := 0; y < m.h; y++ {
		sy := y + m.y0 - int(fy0)
		if wy != 1 {
			sy--
		}
		for x := 0; x < m.w; x++ {
			sx := x + m.x0 - int(fx0)
			if wx != 1 {
				sx--
			}
			sx, sy := min(max(sx, -1), sw), min(max(sy, -1), sh) // clamp onto the zero border
			i0 := ((sy+1)*pw + sx + 1) * n
			i1 := i0 + pw*n
			o := (y*m.w + x) * n
			if sx+1 > sw || sy+1 > sh {
				continue // beyond the border: fully transparent
			}
			for k := 0; k < n; k++ {
				out[o+k] = pad[i0+k]*w00 + pad[i0+n+k]*w10 + pad[i1+k]*w01 + pad[i1+n+k]*w11
			}
		}
	}
	return m, out
}

// prescale caches the resampled image; not safe to call concurrently with a new size.
func (img *Image) prescale(tw, th int) *Image {
	if s := img.scaled; s != nil && s.W == tw && s.H == th {
		return s
	}
	img.scaled = resample(img, tw, th)
	return img.scaled
}

func resample(img *Image, tw, th int) *Image {
	wx := boxWeights(img.W, tw)
	wy := boxWeights(img.H, th)
	mid := make([]float32, tw*img.H*4)
	for y := 0; y < img.H; y++ {
		for x := 0; x < tw; x++ {
			for _, w := range wx[x] {
				si := (y*img.W + w.i) * 4
				di := (y*tw + x) * 4
				for ch := 0; ch < 4; ch++ {
					mid[di+ch] += img.Pix[si+ch] * float32(w.w)
				}
			}
		}
	}
	out := &Image{W: tw, H: th, Pix: make([]float32, tw*th*4)}
	for y := 0; y < th; y++ {
		for _, w := range wy[y] {
			for x := 0; x < tw; x++ {
				si := (w.i*tw + x) * 4
				di := (y*tw + x) * 4
				for ch := 0; ch < 4; ch++ {
					out.Pix[di+ch] += mid[si+ch] * float32(w.w)
				}
			}
		}
	}
	return out
}

type tap struct {
	i int
	w float64
}

// boxWeights: box of width max(scale,1) centred on each destination pixel,
// integrated over source pixels; scales under 4/3 collapse to width 1 (bilinear), as in cairo.
func boxWeights(src, dst int) [][]tap {
	scale := float64(src) / float64(dst)
	width := scale
	if width < 4.0/3 {
		width = 1
	}
	out := make([][]tap, dst)
	for j := range out {
		cx := (float64(j) + 0.5) * scale
		lo, hi := cx-width/2, cx+width/2
		for i := int(math.Floor(lo)); i < int(math.Ceil(hi)); i++ {
			ov := math.Min(hi, float64(i+1)) - math.Max(lo, float64(i))
			if ov <= 0 {
				continue
			}
			si := i
			if si < 0 {
				si = -si - 1
			}
			if si >= src {
				si = 2*src - si - 1
			}
			out[j] = append(out[j], tap{si, ov / width})
		}
	}
	return out
}

// RGBA returns the frame as straight-alpha 8-bit RGBA.
func (c *Canvas) RGBA() []uint8 {
	out := make([]uint8, c.W*c.H*4)
	c.RGBAInto(out)
	return out
}

func (c *Canvas) RGBAInto(out []uint8) {
	for i := 0; i < len(c.Pix); i += 4 {
		a := c.Pix[i+3]
		if a <= 0 {
			out[i], out[i+1], out[i+2], out[i+3] = 0, 0, 0, 0
			continue
		}
		out[i] = to8(float64(c.Pix[i] / a))
		out[i+1] = to8(float64(c.Pix[i+1] / a))
		out[i+2] = to8(float64(c.Pix[i+2] / a))
		out[i+3] = to8(float64(a))
	}
}
