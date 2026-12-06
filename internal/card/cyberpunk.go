package card

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/image/font/sfnt"
)

// Fonts used by the cyberpunk template (CSS generic families of the original).
type Fonts struct {
	MonoBold, Mono, SansBold, Sans, Serif []*sfnt.Font

	// Fallback is consulted for runes none of the chains cover (e.g. system fonts).
	Fallback func(rune) *sfnt.Font
}

// Params are the fields drawn on a card.
type Params struct {
	ID          int
	Name        string
	Native      string
	Fav         string
	Avatar      *Image // nil = no image
	RarityColor string
	Tag         string
}

const (
	cpW, cpH         = 260, 380
	cpCardW, cpCardH = 190, 300
	cpFPS            = 15
	cpFrames         = cpFPS * 3
)

func cyberpunkPath(c *Canvas, x, y, w, h, cut float64) {
	c.BeginPath()
	c.MoveTo(x, y)
	c.LineTo(x+w-cut, y)
	c.LineTo(x+w, y+cut)
	c.LineTo(x+w, y+h)
	c.LineTo(x+cut, y+h)
	c.LineTo(x, y+h-cut)
	c.ClosePath()
}

// CyberpunkFrame draws frame `frame` of the original template.ts, op for op.
func CyberpunkFrame(c *Canvas, f *Fonts, p Params, frame int) {
	const tau = math.Pi * 2
	font := func(chain []*sfnt.Font, size float64) Font {
		return Font{Faces: chain, Size: size, Fallback: f.Fallback}
	}
	rc := p.RarityColor

	cX := float64(cpW-cpCardW) / 2
	cY := float64(cpH-cpCardH) / 2
	const cut = 14.0
	t := float64(frame) / cpFrames
	floatY := math.Sin(t*tau) * 5
	glowPulse := 25 + math.Sin(t*tau)*15

	c.SetComposite(OpSourceOver)
	c.SetFill("#080810")
	c.FillRect(0, 0, cpW, cpH)

	c.Save()
	c.Translate(0, floatY)

	c.Save()
	c.SetShadowColor(rc)
	c.SetShadowBlur(glowPulse)
	cyberpunkPath(c, cX, cY, cpCardW, cpCardH, cut)
	c.SetFill("#030310")
	c.Fill()
	c.Restore()

	c.Save()
	cyberpunkPath(c, cX, cY, cpCardW, cpCardH, cut)
	c.Clip()

	const imgHeight = 210.0
	if p.Avatar != nil {
		c.DrawImage(p.Avatar, cX, cY, cpCardW, imgHeight)
	}

	c.Save()
	idText := "#" + strconv.Itoa(p.ID)
	c.SetFont(font(f.MonoBold, 11))
	badgeW := c.MeasureText(idText) + 16
	const badgeH = 22.0
	c.BeginPath()
	c.MoveTo(cX, cY)
	c.LineTo(cX+badgeW, cY)
	c.QuadraticCurveTo(cX+badgeW, cY+badgeH, cX+badgeW-10, cY+badgeH)
	c.LineTo(cX, cY+badgeH)
	c.ClosePath()
	c.SetFill("rgba(8, 8, 16, 0.9)")
	c.Fill()
	c.SetLineWidth(1.5)
	c.SetStroke(rc)
	c.Stroke()
	c.SetFill(rc)
	c.SetTextAlign("center")
	c.SetTextBaseline("middle")
	c.FillText(idText, cX+badgeW/2-2, cY+badgeH/2+1)
	c.Restore()

	fade := c.CreateLinearGradient(0, cY+140, 0, cY+imgHeight)
	fade.AddColorStop(0, "rgba(3, 3, 16, 0)")
	fade.AddColorStop(1, "#030310")
	c.SetFill(fade)
	c.FillRect(cX, cY+140, cpCardW, 70)

	c.SetFill("rgba(0, 0, 0, 0.2)")
	for yOff := 0.0; yOff < cpCardH; yOff += 4 {
		c.FillRect(cX, cY+yOff, cpCardW, 2)
	}

	c.Save()
	c.SetShadowColor(rc)
	c.SetShadowBlur(12)
	c.SetFill(rc)
	c.FillRect(cX, cY+imgHeight, cpCardW, 2)
	c.Restore()

	const gemR = 11.0
	gemX := cX + cpCardW - gemR - 6
	gemY := cY + gemR + 6
	c.BeginPath()
	c.Arc(gemX, gemY, gemR, 0, tau)
	c.SetFill("#1a1a24")
	c.Fill()
	c.SetLineWidth(1)
	c.SetStroke(rc)
	c.Stroke()
	c.Save()
	c.BeginPath()
	c.Arc(gemX, gemY, 4, 0, tau)
	c.SetFill(rc)
	c.SetShadowColor(rc)
	c.SetShadowBlur(6)
	c.Fill()
	c.Restore()

	textBaseY := cY + imgHeight + 20
	c.SetFill(rc)
	c.SetFont(font(f.Mono, 10))
	c.SetTextAlign("left")
	c.FillText(strings.ToUpper(p.Tag), cX+12, textBaseY)
	c.SetFill("#ffffff")
	c.SetFont(font(f.SansBold, 16))
	c.SetShadowColor(rc)
	c.SetShadowBlur(8)
	c.FillText(strings.ToUpper(p.Name), cX+12, textBaseY+20)
	c.SetShadowBlur(0)

	statusY := textBaseY + 42
	c.SetFill("#cccccc")
	c.SetFont(font(f.Sans, 11))
	c.FillText("♥ "+p.Fav, cX+12, statusY)
	c.SetTextAlign("right")
	c.SetFill("#888888")
	c.SetFont(font(f.Serif, 10))
	if c.Covers(p.Native) { // no font for the script: leave the line out rather than draw boxes
		c.FillText(p.Native, cX+cpCardW-12, statusY)
	}
	c.Restore()

	c.Save()
	c.Translate(cX, cY)
	cyberpunkPath(c, 0, 0, cpCardW, cpCardH, cut)
	c.Clip()

	sweepX := t*(cpCardW*3) - cpCardW
	foil := c.CreateLinearGradient(sweepX, 0, sweepX+cpCardW*0.8, cpCardH)
	switch rc {
	case "#ff6b9d":
		c.SetComposite(OpColorDodge)
		foil.AddColorStop(0, "rgba(255, 107, 157, 0)")
		foil.AddColorStop(0.2, "rgba(255, 20, 80, 0.25)")
		foil.AddColorStop(0.4, "rgba(200, 0, 255, 0.3)")
		foil.AddColorStop(0.5, "rgba(255, 255, 255, 0.55)")
		foil.AddColorStop(0.6, "rgba(255, 107, 157, 0.3)")
		foil.AddColorStop(0.8, "rgba(255, 20, 80, 0.2)")
		foil.AddColorStop(1, "rgba(255, 107, 157, 0)")
	case "#ffd740":
		c.SetComposite(OpScreen)
		foil.AddColorStop(0, "rgba(255, 215, 64, 0)")
		foil.AddColorStop(0.35, "rgba(255, 215, 64, 0.15)")
		foil.AddColorStop(0.5, "rgba(255, 255, 255, 0.4)")
		foil.AddColorStop(0.65, "rgba(255, 215, 64, 0.15)")
		foil.AddColorStop(1, "rgba(255, 215, 64, 0)")
	case "#ce93d8":
		c.SetComposite(OpScreen)
		foil.AddColorStop(0, "rgba(206, 147, 216, 0)")
		foil.AddColorStop(0.4, "rgba(206, 147, 216, 0.2)")
		foil.AddColorStop(0.5, "rgba(255, 255, 255, 0.45)")
		foil.AddColorStop(0.6, "rgba(206, 147, 216, 0.2)")
		foil.AddColorStop(1, "rgba(206, 147, 216, 0)")
	case "#42a5f5":
		c.SetComposite(OpScreen)
		foil.AddColorStop(0, "rgba(66, 165, 245, 0)")
		foil.AddColorStop(0.4, "rgba(66, 165, 245, 0.15)")
		foil.AddColorStop(0.5, "rgba(255, 255, 255, 0.35)")
		foil.AddColorStop(0.6, "rgba(66, 165, 245, 0.15)")
		foil.AddColorStop(1, "rgba(66, 165, 245, 0)")
	default:
		c.SetComposite(OpScreen)
		foil.AddColorStop(0, "rgba(255, 255, 255, 0)")
		foil.AddColorStop(0.5, "rgba(255, 255, 255, 0.15)")
		foil.AddColorStop(1, "rgba(255, 255, 255, 0)")
	}
	c.SetFill(foil)
	c.FillRect(0, 0, cpCardW, cpCardH)
	c.Restore()
	c.SetComposite(OpSourceOver)
	c.SetLineWidth(1)
	c.SetStroke(rc)
	cyberpunkPath(c, cX, cY, cpCardW, cpCardH, cut)
	c.Stroke()
	c.Restore()
}

// Animation is a rendered card: straight-RGBA frames of W x H played at FPS.
type Animation struct {
	W, H, FPS int
	Frames    [][]uint8
	// NativeOmitted is true when no font covers the native name, so its line was left out.
	NativeOmitted bool
	// Missing lists characters of the name, media or favourites that no font covers;
	// they were left out of the drawn text.
	Missing []rune
}

// RenderCyberpunk renders all frames of the cyberpunk card using up to workers goroutines.
func RenderCyberpunk(f *Fonts, p Params, workers int) *Animation {
	if p.Avatar != nil {
		p.Avatar.prescale(cpCardW, 210) // shared read-only by the workers below
	}
	a := &Animation{W: cpW, H: cpH, FPS: cpFPS, Frames: make([][]uint8, cpFrames)}
	probe := NewCanvas(1, 1)
	for _, t := range []struct {
		chain []*sfnt.Font
		text  string
	}{
		{f.SansBold, strings.ToUpper(p.Name)},
		{f.Mono, strings.ToUpper(p.Tag)},
		{f.Sans, "♥ " + p.Fav},
	} {
		probe.SetFont(Font{Faces: t.chain, Size: 10, Fallback: f.Fallback})
		for _, r := range probe.Missing(t.text) {
			if !slices.Contains(a.Missing, r) {
				a.Missing = append(a.Missing, r)
			}
		}
	}
	probe.SetFont(Font{Faces: f.Serif, Size: 10, Fallback: f.Fallback})
	a.NativeOmitted = !probe.Covers(p.Native)

	workers = max(1, min(workers, cpFrames))
	var wg sync.WaitGroup
	next := make(chan int, cpFrames)
	for i := range a.Frames {
		next <- i
	}
	close(next)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := NewCanvas(cpW, cpH)
			for i := range next {
				clear(c.Pix)
				CyberpunkFrame(c, f, p, i)
				a.Frames[i] = c.RGBA()
			}
		}()
	}
	wg.Wait()
	return a
}
