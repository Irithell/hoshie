// Package config loads and validates runtime parameters for hoshie.
package config

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"time"
)

// Config holds dependency paths, font sources, the game database and resource limits.
// A zero AvatarTimeout or ProcessTimeout disables that limit.
type Config struct {
	FFmpegPath     string
	FontPak        string // explicit font pack path; empty searches next to the executable
	DBPath         string // game database used by exec, db and card --character
	SystemFonts    bool   // allow falling back to fonts installed on the system
	Workers        int
	AvatarTimeout  time.Duration
	MaxAvatarBytes int64
	ProcessTimeout time.Duration
	Pretty         bool
	// worker
	Concurrency       int           // game requests handled at once
	RenderConcurrency int           // cards rendered at once
	RenderQueue       int           // cards waiting for a render slot before ERR_QUEUE_FULL
	MaxLineBytes      int64         // longest request line
	ShutdownTimeout   time.Duration // wait for running requests after SIGINT/SIGTERM; 0 waits indefinitely
	ExpireInterval    time.Duration // how often the worker deletes expired drops; 0 never
	envErr            error
}

// Default returns a Config populated from environment variables and default values.
func Default() Config {
	workers := runtime.NumCPU()
	if workers < 1 {
		workers = 1
	}

	var env envReader
	cfg := Config{
		FFmpegPath:     env.str("HOSHIE_FFMPEG_PATH", "ffmpeg"),
		FontPak:        env.str("HOSHIE_FONT_PAK", ""),
		DBPath:         env.str("HOSHIE_DB_PATH", ""),
		SystemFonts:    env.boolean("HOSHIE_SYSTEM_FONTS", true),
		Workers:        env.integer("HOSHIE_WORKERS", workers),
		AvatarTimeout:  time.Duration(env.integer("HOSHIE_AVATAR_TIMEOUT_MS", 10000)) * time.Millisecond,
		MaxAvatarBytes: int64(env.integer("HOSHIE_MAX_AVATAR_BYTES", 10*1024*1024)),
		ProcessTimeout: time.Duration(env.integer("HOSHIE_PROCESS_TIMEOUT_MS", 30000)) * time.Millisecond,
		Pretty:         env.boolean("HOSHIE_PRETTY", false),

		Concurrency:       env.integer("HOSHIE_CONCURRENCY", workers),
		RenderConcurrency: env.integer("HOSHIE_RENDER_CONCURRENCY", 2),
		RenderQueue:       env.integer("HOSHIE_RENDER_QUEUE", 32),
		MaxLineBytes:      int64(env.integer("HOSHIE_MAX_LINE_BYTES", 1<<20)),
		ShutdownTimeout:   time.Duration(env.integer("HOSHIE_SHUTDOWN_TIMEOUT_MS", 10000)) * time.Millisecond,
		ExpireInterval:    time.Duration(env.integer("HOSHIE_EXPIRE_INTERVAL_MS", 300000)) * time.Millisecond,
	}
	cfg.envErr = env.err
	return cfg
}

// Validate checks that all fields in c satisfy minimum required bounds.
func (c Config) Validate() error {
	if c.envErr != nil {
		return c.envErr
	}
	if c.FFmpegPath == "" {
		return fmt.Errorf("ffmpeg_path must not be empty")
	}
	if c.Workers < 1 {
		return fmt.Errorf("workers must be >= 1")
	}
	if c.AvatarTimeout < 0 {
		return fmt.Errorf("avatar_timeout must be >= 0")
	}
	if c.MaxAvatarBytes < 1 {
		return fmt.Errorf("max_avatar_bytes must be >= 1")
	}
	if c.ProcessTimeout < 0 {
		return fmt.Errorf("process_timeout must be >= 0")
	}
	if c.Concurrency < 1 {
		return fmt.Errorf("concurrency must be >= 1")
	}
	if c.RenderConcurrency < 1 {
		return fmt.Errorf("render_concurrency must be >= 1")
	}
	if c.RenderQueue < 0 {
		return fmt.Errorf("render_queue must be >= 0")
	}
	if c.MaxLineBytes < 1 {
		return fmt.Errorf("max_line_bytes must be >= 1")
	}
	if c.ShutdownTimeout < 0 {
		return fmt.Errorf("shutdown_timeout must be >= 0")
	}
	if c.ExpireInterval < 0 {
		return fmt.Errorf("expire_interval must be >= 0")
	}
	return nil
}

// envReader reads typed environment variables and keeps the first parse error,
// so an invalid value is reported by Validate instead of being silently ignored.
type envReader struct {
	err error
}

func (r *envReader) str(key, fallback string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return fallback
}

func (r *envReader) integer(key string, fallback int) int {
	val := os.Getenv(key)
	if val == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(val)
	if err != nil {
		r.fail(key, val)
		return fallback
	}
	return parsed
}

func (r *envReader) boolean(key string, fallback bool) bool {
	val := os.Getenv(key)
	if val == "" {
		return fallback
	}
	parsed, err := strconv.ParseBool(val)
	if err != nil {
		r.fail(key, val)
		return fallback
	}
	return parsed
}

func (r *envReader) fail(key, val string) {
	if r.err == nil {
		r.err = fmt.Errorf("invalid %s: %q", key, val)
	}
}
