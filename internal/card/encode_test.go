package card

import (
	"bytes"
	"context"
	"image/gif"
	"image/png"
	"os/exec"
	"testing"
	"time"

	serrors "github.com/Irithell/hoshie/internal/errors"
)

func testAnimation(t *testing.T) *Animation {
	t.Helper()
	f, err := DefaultFonts()
	if err != nil {
		t.Fatal(err)
	}
	return RenderCyberpunk(f, Params{ID: 1, Name: "Test", Native: "テスト", Fav: "1", RarityColor: "#42a5f5", Tag: "Series"}, 2)
}

func TestRenderCyberpunk_FramesAndNativeOmitted(t *testing.T) {
	a := testAnimation(t)
	if a.W != 260 || a.H != 380 || a.FPS != 15 || len(a.Frames) != 45 {
		t.Fatalf("unexpected animation shape: %dx%d@%d, %d frames", a.W, a.H, a.FPS, len(a.Frames))
	}
	for i, fr := range a.Frames {
		if len(fr) != a.W*a.H*4 {
			t.Fatalf("frame %d has %d bytes", i, len(fr))
		}
	}
	if !a.NativeOmitted {
		t.Error("embedded fonts have no kana, the native line should be reported as omitted")
	}
}

func TestParseFormat(t *testing.T) {
	for _, s := range []string{"mp4", "WEBP", "gif", "png", "rgba"} {
		if _, err := ParseFormat(s); err != nil {
			t.Errorf("ParseFormat(%q): %v", s, err)
		}
	}
	_, err := ParseFormat("avi")
	if serrors.ExtractCode(err) != serrors.CodeUnsupportedFormat {
		t.Fatalf("ParseFormat(avi) = %v", err)
	}
}

func TestEncode_PureGo(t *testing.T) {
	a := testAnimation(t)
	ctx := context.Background()

	b, err := Encode(ctx, a, FormatPNG, "")
	if err != nil {
		t.Fatal(err)
	}
	if img, err := png.Decode(bytes.NewReader(b)); err != nil || img.Bounds().Dx() != 260 {
		t.Fatalf("png: %v", err)
	}

	b, err = Encode(ctx, a, FormatGIF, "")
	if err != nil {
		t.Fatal(err)
	}
	if g, err := gif.DecodeAll(bytes.NewReader(b)); err != nil || len(g.Image) != 45 {
		t.Fatalf("gif: %v", err)
	}

	b, err = Encode(ctx, a, FormatRGBA, "")
	if err != nil || len(b) != 45*260*380*4 {
		t.Fatalf("rgba: %d bytes, %v", len(b), err)
	}
}

func TestEncode_FFmpegMissing(t *testing.T) {
	_, err := Encode(context.Background(), testAnimation(t), FormatMP4, "/nonexistent/ffmpeg")
	if got := serrors.ExtractCode(err); got != serrors.CodeDependencyMissing {
		t.Fatalf("expected %s, got %s (%v)", serrors.CodeDependencyMissing, got, err)
	}
}

func TestEncode_FFmpeg(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not installed")
	}
	a := testAnimation(t)
	b, err := Encode(context.Background(), a, FormatMP4, ffmpeg)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) < 1000 || !bytes.Contains(b[:64], []byte("ftyp")) {
		t.Fatalf("output does not look like MP4 (%d bytes)", len(b))
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	time.Sleep(time.Millisecond)
	_, err = Encode(ctx, a, FormatMP4, ffmpeg)
	if got := serrors.ExtractCode(err); got != serrors.CodeProcessTimeout {
		t.Fatalf("expected %s, got %s (%v)", serrors.CodeProcessTimeout, got, err)
	}
}

func TestRenderCyberpunk_ReportsMissing(t *testing.T) {
	f, _ := DefaultFonts()
	a := RenderCyberpunk(f, Params{Name: "쿤 Khun ★", Native: "", Fav: "1", RarityColor: "#ce93d8", Tag: "Tower"}, 1)
	if len(a.Missing) != 1 || a.Missing[0] != '쿤' {
		t.Fatalf("Missing = %q, want [쿤]", a.Missing)
	}
	if a.NativeOmitted {
		t.Error("an empty native name is not an omission")
	}
}
