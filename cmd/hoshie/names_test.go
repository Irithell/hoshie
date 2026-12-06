package main

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// smallCaps are letters NFKC keeps as they are, used to write words that look like plain text.
var smallCaps = strings.NewReplacer("ᴀ", "a", "ʙ", "b", "ᴄ", "c", "ᴅ", "d", "ᴇ", "e", "ꜰ", "f", "ɢ", "g", "ʜ", "h", "ɪ", "i",
	"ᴊ", "j", "ᴋ", "k", "ʟ", "l", "ᴍ", "m", "ɴ", "n", "ᴏ", "o", "ᴘ", "p", "ǫ", "q", "ʀ", "r", "ꜱ", "s", "ᴛ", "t", "ᴜ", "u",
	"ᴠ", "v", "ᴡ", "w", "ʏ", "y", "ᴢ", "z")

// plain lowers text written with styled Unicode letters (math alphabets, small capitals, fullwidth, accents or
// invisible characters in between) to the ASCII a reader sees. Binary files are only lowered.
func plain(b []byte) []byte {
	if !utf8.Valid(b) {
		return bytes.ToLower(b)
	}
	s := strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Cf, r) || r == '\u00ad' {
			return -1
		}
		return r
	}, norm.NFKD.String(string(b)))
	return []byte(strings.ToLower(smallCaps.Replace(norm.NFKC.String(s))))
}

// TestNoOldNames keeps the names the project used before it was renamed out of every file of the repository,
// fonts and other binaries included, also when written with styled Unicode letters. The old currency name may only
// appear where the migration reads the old columns. The words are split so this file does not match itself.
func TestNoOldNames(t *testing.T) {
	project := []byte("mu" + "dae")
	currency := []byte("kak" + "era")
	migration := map[string]bool{
		"internal/store/migrate.go":             true,
		"internal/store/migrate_test.go":        true,
		"internal/store/testdata/schema-v1.sql": true,
	}
	root := "../.."
	seen := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if rel == ".git" || rel == "dist" {
				return filepath.SkipDir
			}
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		seen++
		lower := plain(append([]byte(rel+"\n"), b...))
		if bytes.Contains(lower, project) {
			t.Errorf("%s: contains the old project name", rel)
		}
		if bytes.Contains(lower, currency) && !migration[rel] {
			t.Errorf("%s: contains the old currency name (allowed only in the migration)", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if seen < 50 {
		t.Fatalf("only %d files checked: wrong root?", seen)
	}
}
