package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Irithell/hoshie/internal/config"
	serrors "github.com/Irithell/hoshie/internal/errors"
)

// testConfig returns a config that never touches the system fonts, so results do
// not depend on the machine running the tests.
func testConfig() config.Config {
	cfg := config.Default()
	cfg.SystemFonts = false
	cfg.FontPak = ""
	cfg.Workers = 2
	return cfg
}

func decode(t *testing.T, out *bytes.Buffer) cliResponse {
	t.Helper()
	var resp struct {
		cliResponse
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatalf("invalid JSON output %q: %v", out.String(), err)
	}
	resp.cliResponse.Data = resp.Data
	return resp.cliResponse
}

func wantCode(t *testing.T, err error, code serrors.Code) {
	t.Helper()
	if err == nil {
		t.Fatalf("expected %s, got nil", code)
	}
	if got := serrors.ExtractCode(err); got != code {
		t.Fatalf("expected %s, got %s (%v)", code, got, err)
	}
}

func TestRunCard_PNGFromFlags(t *testing.T) {
	cfg := testConfig()
	outPath := filepath.Join(t.TempDir(), "card.png")
	var out bytes.Buffer
	err := runCard(&cfg, []string{"--name", "Asuka", "--rarity", "Mythic", "--favourites", "14317", "--format", "png", "--out", outPath}, nil, &out)
	if err != nil {
		t.Fatal(err)
	}
	resp := decode(t, &out)
	data := resp.Data.(map[string]any)
	if !resp.OK || data["format"] != "png" || data["frames"] != float64(1) || data["width"] != float64(260) {
		t.Fatalf("unexpected response: %s", out.String())
	}
	b, err := os.ReadFile(outPath)
	if err != nil || !bytes.HasPrefix(b, []byte("\x89PNG")) {
		t.Fatalf("output is not a PNG: %v", err)
	}
	if data["bytes"] != float64(len(b)) {
		t.Fatalf("bytes = %v, file has %d", data["bytes"], len(b))
	}
	if info, _ := os.Stat(outPath); runtime.GOOS != "windows" && info.Mode().Perm() != 0o644 {
		t.Fatalf("output mode = %v, want 0644", info.Mode().Perm())
	}
	if leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(outPath), ".hoshie-*")); len(leftovers) != 0 {
		t.Fatalf("temporary files left behind: %v", leftovers)
	}
}

func TestRunCard_ParamsFileWithFlagOverride(t *testing.T) {
	cfg := testConfig()
	dir := t.TempDir()
	params := filepath.Join(dir, "c.json")
	os.WriteFile(params, []byte(`{"id":7,"name":"From File","rarity":"epic","media":"Series"}`), 0o644)
	outPath := filepath.Join(dir, "c.rgba")
	var out bytes.Buffer
	if err := runCard(&cfg, []string{"--params", params, "--name", "From Flag", "--format", "rgba", "--out", outPath}, nil, &out); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(outPath)
	if err != nil || info.Size() != 45*260*380*4 {
		t.Fatalf("rgba output: %v, %d bytes", err, info.Size())
	}
}

func TestRunCard_ParamsFromStdin(t *testing.T) {
	cfg := testConfig()
	outPath := filepath.Join(t.TempDir(), "c.png")
	var out bytes.Buffer
	stdin := strings.NewReader(`{"name":"Stdin","rarity":"rare"}`)
	if err := runCard(&cfg, []string{"--params", "-", "--format", "png", "--out", outPath}, stdin, &out); err != nil {
		t.Fatal(err)
	}
}

func TestRunCard_NativeOmittedWarning(t *testing.T) {
	cfg := testConfig()
	var out bytes.Buffer
	err := runCard(&cfg, []string{"--name", "Kana", "--native", "テスト", "--format", "png", "--out", filepath.Join(t.TempDir(), "k.png")}, nil, &out)
	if err != nil {
		t.Fatal(err)
	}
	resp := decode(t, &out)
	if len(resp.Warnings) != 1 || resp.Warnings[0].Code != WarnNativeOmitted {
		t.Fatalf("expected %s, got %s", WarnNativeOmitted, out.String())
	}
}

func TestRunCard_GlyphsMissingWarning(t *testing.T) {
	cfg := testConfig()
	var out bytes.Buffer
	err := runCard(&cfg, []string{"--name", "쿤 Khun ★", "--format", "png", "--out", filepath.Join(t.TempDir(), "k.png")}, nil, &out)
	if err != nil {
		t.Fatal(err)
	}
	resp := decode(t, &out)
	if len(resp.Warnings) != 1 || resp.Warnings[0].Code != WarnGlyphsMissing || !strings.Contains(resp.Warnings[0].Message, "U+CFE4") {
		t.Fatalf("expected %s naming U+CFE4, got %s", WarnGlyphsMissing, out.String())
	}
}

func TestRunCard_Errors(t *testing.T) {
	dir := t.TempDir()
	badParams := filepath.Join(dir, "bad.json")
	os.WriteFile(badParams, []byte(`{"name":"x","colour":"red"}`), 0o644)
	out := filepath.Join(dir, "o.png")
	cases := []struct {
		name string
		args []string
		code serrors.Code
	}{
		{"missing out", []string{"--name", "x"}, serrors.CodeInvalidRequest},
		{"missing name", []string{"--out", out}, serrors.CodeInvalidInput},
		{"blank name", []string{"--name", "  ", "--out", out}, serrors.CodeInvalidInput},
		{"unknown rarity", []string{"--name", "x", "--rarity", "ultra", "--out", out}, serrors.CodeInvalidInput},
		{"negative favourites", []string{"--name", "x", "--favourites", "-1", "--out", out}, serrors.CodeInvalidInput},
		{"long name", []string{"--name", strings.Repeat("a", maxTextRunes+1), "--out", out}, serrors.CodeInvalidInput},
		{"unsupported format", []string{"--name", "x", "--format", "avi", "--out", out}, serrors.CodeUnsupportedFormat},
		{"unknown params field", []string{"--params", badParams, "--out", out}, serrors.CodeInvalidInput},
		{"missing params file", []string{"--params", filepath.Join(dir, "none.json"), "--out", out}, serrors.CodeInvalidInput},
		{"missing avatar", []string{"--name", "x", "--avatar", filepath.Join(dir, "none.png"), "--format", "png", "--out", out}, serrors.CodeAvatarUnavailable},
		{"missing output dir", []string{"--name", "x", "--format", "png", "--out", filepath.Join(dir, "no", "o.png")}, serrors.CodeOutputIO},
		{"missing ffmpeg", []string{"--name", "x", "--ffmpeg", "/nonexistent/ffmpeg", "--out", filepath.Join(dir, "o.mp4")}, serrors.CodeDependencyMissing},
		{"missing font pak", []string{"--name", "x", "--font-pak", filepath.Join(dir, "none.pak"), "--format", "png", "--out", out}, serrors.CodeInvalidConfig},
		{"unknown flag", []string{"--colour", "red"}, serrors.CodeInvalidRequest},
		{"positional argument", []string{"--name", "x", "--out", out, "extra"}, serrors.CodeInvalidRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testConfig()
			wantCode(t, runCard(&cfg, tc.args, nil, &bytes.Buffer{}), tc.code)
		})
	}
}

func TestPak_BuildInspectAndUse(t *testing.T) {
	dir := t.TempDir()
	license := filepath.Join(dir, "OFL.txt")
	os.WriteFile(license, []byte("license"), 0o644)
	font := filepath.Join("..", "..", "internal", "card", "fonts", "NotoSerif-Regular.ttf")
	pakPath := filepath.Join(dir, "fonts.pak")

	cfg := testConfig()
	var out bytes.Buffer
	if err := runPak(&cfg, []string{"build", "--out", pakPath, "--version", "1.0.0", "--font", "test=" + font, "--license", license}, &out); err != nil {
		t.Fatal(err)
	}

	out.Reset()
	if err := runPak(&cfg, []string{"inspect", pakPath}, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"faces":1`) || !strings.Contains(out.String(), `"version":"1.0.0"`) {
		t.Fatalf("unexpected inspect output: %s", out.String())
	}

	out.Reset()
	if err := runCard(&cfg, []string{"--name", "x", "--font-pak", pakPath, "--format", "png", "--out", filepath.Join(dir, "c.png")}, nil, &out); err != nil {
		t.Fatal(err)
	}
	quoted, _ := json.Marshal("pak " + pakPath) // the output is JSON: Windows backslashes come escaped
	if !strings.Contains(out.String(), strings.Trim(string(quoted), `"`)) {
		t.Fatalf("card did not use the pack: %s", out.String())
	}
}

func TestPak_Errors(t *testing.T) {
	dir := t.TempDir()
	notFont := filepath.Join(dir, "x.ttf")
	os.WriteFile(notFont, []byte("nope"), 0o644)
	notPak := filepath.Join(dir, "x.pak")
	os.WriteFile(notPak, []byte("nope"), 0o644)
	cases := []struct {
		name string
		args []string
		code serrors.Code
	}{
		{"no subcommand", nil, serrors.CodeInvalidRequest},
		{"unknown subcommand", []string{"merge"}, serrors.CodeInvalidRequest},
		{"inspect without file", []string{"inspect"}, serrors.CodeInvalidRequest},
		{"inspect invalid pak", []string{"inspect", notPak}, serrors.CodePakInvalid},
		{"build without out", []string{"build", "--version", "1"}, serrors.CodeInvalidRequest},
		{"build bad font spec", []string{"build", "--out", filepath.Join(dir, "o.pak"), "--version", "1", "--font", "noequals"}, serrors.CodeInvalidRequest},
		{"build unreadable font", []string{"build", "--out", filepath.Join(dir, "o.pak"), "--version", "1", "--font", "r=" + notFont}, serrors.CodeFontsInvalid},
		{"build without license", []string{"build", "--out", filepath.Join(dir, "o.pak"), "--version", "1"}, serrors.CodeInvalidInput},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testConfig()
			wantCode(t, runPak(&cfg, tc.args, &bytes.Buffer{}), tc.code)
		})
	}
}

func TestVersionAndDoctor(t *testing.T) {
	cfg := testConfig()
	var out bytes.Buffer
	if err := runVersion(&cfg, nil, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"pak_format":1`) {
		t.Fatalf("version: %s", out.String())
	}

	out.Reset()
	cfg.FFmpegPath = "/nonexistent/ffmpeg"
	if err := runDoctor(&cfg, nil, &out); err != nil {
		t.Fatal(err)
	}
	resp := decode(t, &out)
	formats := resp.Data.(map[string]any)["formats"].(map[string]any)
	if formats["png"] != true || formats["mp4"] != false {
		t.Fatalf("doctor formats without ffmpeg: %v", formats)
	}
}

func TestThousands(t *testing.T) {
	for n, want := range map[int]string{0: "0", 999: "999", 1000: "1.000", 14317: "14.317", 1234567: "1.234.567"} {
		if got := thousands(n); got != want {
			t.Errorf("thousands(%d) = %q, want %q", n, got, want)
		}
	}
}
