package config

import (
	"strings"
	"testing"
	"time"
)

func TestDefault_ValuesAndEnvOverrides(t *testing.T) {
	t.Setenv("HOSHIE_FFMPEG_PATH", "/opt/ffmpeg")
	t.Setenv("HOSHIE_FONT_PAK", "/opt/hoshie-fonts.pak")
	t.Setenv("HOSHIE_SYSTEM_FONTS", "false")
	t.Setenv("HOSHIE_WORKERS", "3")
	t.Setenv("HOSHIE_AVATAR_TIMEOUT_MS", "2500")
	t.Setenv("HOSHIE_MAX_AVATAR_BYTES", "1024")
	t.Setenv("HOSHIE_PROCESS_TIMEOUT_MS", "4000")
	t.Setenv("HOSHIE_PRETTY", "true")

	cfg := Default()
	if cfg.FFmpegPath != "/opt/ffmpeg" || cfg.FontPak != "/opt/hoshie-fonts.pak" || cfg.SystemFonts {
		t.Fatalf("unexpected path overrides: %+v", cfg)
	}
	if cfg.Workers != 3 || cfg.AvatarTimeout != 2500*time.Millisecond || cfg.MaxAvatarBytes != 1024 || cfg.ProcessTimeout != 4*time.Second || !cfg.Pretty {
		t.Fatalf("unexpected numeric overrides: %+v", cfg)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected valid config, got %v", err)
	}
}

func TestDefault_InvalidEnvIsReported(t *testing.T) {
	t.Setenv("HOSHIE_WORKERS", "many")
	err := Default().Validate()
	if err == nil || !strings.Contains(err.Error(), "HOSHIE_WORKERS") {
		t.Fatalf("expected HOSHIE_WORKERS error, got %v", err)
	}
}

func TestValidate_ZeroTimeoutsAllowed(t *testing.T) {
	cfg := Default()
	cfg.AvatarTimeout = 0
	cfg.ProcessTimeout = 0
	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected zero timeouts to be valid, got %v", err)
	}
}

func TestValidate_InvalidCases(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Config)
	}{
		{"empty ffmpeg", func(c *Config) { c.FFmpegPath = "" }},
		{"zero workers", func(c *Config) { c.Workers = 0 }},
		{"negative avatar timeout", func(c *Config) { c.AvatarTimeout = -1 }},
		{"zero avatar bytes", func(c *Config) { c.MaxAvatarBytes = 0 }},
		{"negative process timeout", func(c *Config) { c.ProcessTimeout = -1 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Default()
			tc.mutate(&cfg)
			if err := cfg.Validate(); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}
