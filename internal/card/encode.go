package card

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"io"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"

	serrors "github.com/Irithell/hoshie/internal/errors"
)

// Format is an output encoding for an [Animation].
type Format string

const (
	FormatMP4  Format = "mp4"  // H.264; how WhatsApp plays animated images
	FormatWebP Format = "webp" // animated WebP, for stickers
	FormatGIF  Format = "gif"  // animated GIF, pure Go
	FormatPNG  Format = "png"  // first frame only, pure Go
	FormatRGBA Format = "rgba" // every frame as raw straight RGBA, concatenated
)

// Formats lists every supported format.
var Formats = []Format{FormatMP4, FormatWebP, FormatGIF, FormatPNG, FormatRGBA}

// ParseFormat validates a format name.
func ParseFormat(s string) (Format, error) {
	for _, f := range Formats {
		if string(f) == strings.ToLower(s) {
			return f, nil
		}
	}
	return "", serrors.New(serrors.CodeUnsupportedFormat, fmt.Sprintf("unsupported format %q (want mp4, webp, gif, png or rgba)", s))
}

// NeedsFFmpeg reports whether encoding f runs ffmpeg.
func (f Format) NeedsFFmpeg() bool { return f == FormatMP4 || f == FormatWebP }

// FFmpegEncoder returns the ffmpeg encoder f relies on, or "" when it needs none.
func (f Format) FFmpegEncoder() string {
	switch f {
	case FormatMP4:
		return "libx264"
	case FormatWebP:
		return "libwebp_anim"
	}
	return ""
}

// Encode encodes a in format f. ffmpegPath is only used for formats that need it.
func Encode(ctx context.Context, a *Animation, f Format, ffmpegPath string) ([]byte, error) {
	switch f {
	case FormatPNG:
		var b bytes.Buffer
		if err := png.Encode(&b, rgbaImage(a.W, a.H, a.Frames[0])); err != nil {
			return nil, serrors.Wrap(serrors.CodeEncodeFailed, "png encoding failed", err)
		}
		return b.Bytes(), nil
	case FormatGIF:
		return encodeGIF(a)
	case FormatRGBA:
		return bytes.Join(a.Frames, nil), nil
	case FormatMP4, FormatWebP:
		return encodeFFmpeg(ctx, a, f, ffmpegPath)
	}
	return nil, serrors.New(serrors.CodeUnsupportedFormat, fmt.Sprintf("unsupported format %q", f))
}

func rgbaImage(w, h int, px []uint8) *image.RGBA {
	return &image.RGBA{Pix: px, Stride: w * 4, Rect: image.Rect(0, 0, w, h)}
}

// encodeGIF uses one median-cut palette for the whole animation and no dithering:
// dither noise defeats LZW and multiplied the file size in tests.
func encodeGIF(a *Animation) ([]byte, error) {
	pal := medianCut(a.Frames, 256)
	// nearest-colour lookup on a 5-bit-per-channel grid instead of a 256-entry search per pixel
	var lut [32 * 32 * 32]uint8
	for i := range lut {
		lut[i] = uint8(pal.Index(color.RGBA{uint8(i>>10) << 3, uint8(i>>5&31) << 3, uint8(i&31) << 3, 255}))
	}
	g := &gif.GIF{LoopCount: 0}
	delay := 100 / a.FPS
	for _, f := range a.Frames {
		pm := image.NewPaletted(image.Rect(0, 0, a.W, a.H), pal)
		for i := range pm.Pix {
			p := f[i*4:]
			pm.Pix[i] = lut[int(p[0]>>3)<<10|int(p[1]>>3)<<5|int(p[2]>>3)]
		}
		g.Image = append(g.Image, pm)
		g.Delay = append(g.Delay, delay)
	}
	var b bytes.Buffer
	if err := gif.EncodeAll(&b, g); err != nil {
		return nil, serrors.Wrap(serrors.CodeEncodeFailed, "gif encoding failed", err)
	}
	return b.Bytes(), nil
}

// medianCut builds a palette from every 13th pixel of every 9th frame.
func medianCut(frames [][]uint8, n int) color.Palette {
	var px [][3]uint8
	for fi := 0; fi < len(frames); fi += 9 {
		f := frames[fi]
		for i := 0; i < len(f); i += 4 * 13 {
			px = append(px, [3]uint8{f[i], f[i+1], f[i+2]})
		}
	}
	boxes := [][][3]uint8{px}
	for len(boxes) < n {
		// split the box with the widest channel range
		bi, bch, brange := -1, 0, -1
		for i, b := range boxes {
			if len(b) < 2 {
				continue
			}
			for ch := 0; ch < 3; ch++ {
				lo, hi := 255, 0
				for _, p := range b {
					lo, hi = min(lo, int(p[ch])), max(hi, int(p[ch]))
				}
				if hi-lo > brange {
					bi, bch, brange = i, ch, hi-lo
				}
			}
		}
		if bi < 0 || brange == 0 {
			break
		}
		b := boxes[bi]
		sort.Slice(b, func(i, j int) bool { return b[i][bch] < b[j][bch] })
		mid := len(b) / 2
		boxes[bi] = b[:mid]
		boxes = append(boxes, b[mid:])
	}
	pal := make(color.Palette, 0, len(boxes))
	for _, b := range boxes {
		var r, g, bb int
		for _, p := range b {
			r, g, bb = r+int(p[0]), g+int(p[1]), bb+int(p[2])
		}
		l := max(len(b), 1)
		pal = append(pal, color.RGBA{uint8(r / l), uint8(g / l), uint8(bb / l), 255})
	}
	return pal
}

// encodeFFmpeg streams the frames to ffmpeg's stdin. The output goes through a
// temporary file because MP4 faststart needs a seekable destination.
func encodeFFmpeg(ctx context.Context, a *Animation, f Format, ffmpegPath string) ([]byte, error) {
	tmp, err := os.CreateTemp("", "hoshie-card-*."+string(f))
	if err != nil {
		return nil, serrors.Wrap(serrors.CodeOutputIO, "cannot create temporary file", err)
	}
	tmp.Close()
	defer os.Remove(tmp.Name())

	args := []string{"-y", "-hide_banner", "-loglevel", "error",
		"-f", "rawvideo", "-pixel_format", "rgba", "-video_size", fmt.Sprintf("%dx%d", a.W, a.H),
		"-framerate", strconv.Itoa(a.FPS), "-i", "pipe:0", "-c:v", f.FFmpegEncoder()}
	switch f {
	case FormatMP4:
		args = append(args, "-preset", "ultrafast", "-pix_fmt", "yuv420p", "-movflags", "faststart")
	case FormatWebP:
		args = append(args, "-loop", "0", "-quality", "75")
	}
	args = append(args, "-f", string(f), tmp.Name())

	readers := make([]io.Reader, len(a.Frames))
	for i, fr := range a.Frames {
		readers[i] = bytes.NewReader(fr)
	}
	cmd := exec.CommandContext(ctx, ffmpegPath, args...)
	cmd.Stdin = io.MultiReader(readers...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		switch {
		case errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist):
			return nil, serrors.Wrap(serrors.CodeDependencyMissing, fmt.Sprintf("%s output needs ffmpeg (%s)", f, ffmpegPath), err)
		case ctx.Err() != nil:
			return nil, serrors.Wrap(serrors.CodeProcessTimeout, "ffmpeg did not finish in time", ctx.Err())
		case strings.Contains(stderr.String(), "Unknown encoder") || strings.Contains(stderr.String(), "Encoder not found"):
			return nil, serrors.New(serrors.CodeDependencyMissing, fmt.Sprintf("ffmpeg was built without %s, needed for %s", f.FFmpegEncoder(), f))
		}
		return nil, serrors.Wrap(serrors.CodeEncodeFailed, "ffmpeg failed: "+lastLine(stderr.String()), err)
	}
	out, err := os.ReadFile(tmp.Name())
	if err != nil {
		return nil, serrors.Wrap(serrors.CodeOutputIO, "cannot read ffmpeg output", err)
	}
	return out, nil
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return s[i+1:]
	}
	return s
}
