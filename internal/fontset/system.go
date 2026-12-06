package fontset

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"golang.org/x/image/font/sfnt"
)

// system finds a font for a rune among installed fonts. Files are listed on the
// first miss and read one by one until one covers the rune; only fonts that
// matched stay in memory, and every answer (including "none") is memoised.
type system struct {
	dirs []string

	mu      sync.Mutex
	files   []string // not matched yet, most likely CJK candidates first
	listed  bool
	matched []*sfnt.Font
	memo    map[rune]*sfnt.Font
	buf     sfnt.Buffer
}

func newSystem(dirs []string) *system {
	return &system{dirs: dirs, memo: map[rune]*sfnt.Font{}}
}

func (s *system) has(f *sfnt.Font, r rune) bool {
	gi, err := f.GlyphIndex(&s.buf, r)
	return err == nil && gi != 0
}

func (s *system) find(r rune) *sfnt.Font {
	s.mu.Lock()
	defer s.mu.Unlock()
	if f, ok := s.memo[r]; ok {
		return f
	}
	f := s.search(r)
	s.memo[r] = f
	return f
}

func (s *system) search(r rune) *sfnt.Font {
	for _, f := range s.matched {
		if s.has(f, r) {
			return f
		}
	}
	if !s.listed {
		s.files = listFonts(s.dirs)
		s.listed = true
	}
	// Unmatched files stay listed (a font without this rune may cover the next one);
	// a rune no file covers costs one full scan, then the memo answers.
	for i, path := range s.files {
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		for _, f := range parseFonts(b) {
			if s.has(f, r) {
				s.matched = append(s.matched, f)
				s.files = slices.Delete(s.files, i, i+1)
				return f
			}
		}
	}
	return nil
}

var fontExts = []string{".ttf", ".otf", ".ttc", ".otc"}

// cjkHints put likely CJK fonts first so a native name is found without parsing every file.
var cjkHints = []string{"cjk", "jp", "japan", "han", "gothic", "mincho", "droidsansfallback", "hei", "song", "ming", "kr", "sc", "tc"}

func listFonts(dirs []string) []string {
	var files []string
	for _, d := range dirs {
		filepath.WalkDir(d, func(p string, e fs.DirEntry, err error) error {
			if err == nil && !e.IsDir() && slices.Contains(fontExts, strings.ToLower(filepath.Ext(p))) {
				files = append(files, p)
			}
			return nil
		})
	}
	score := func(p string) int {
		n := strings.ToLower(filepath.Base(p))
		for _, h := range cjkHints {
			if strings.Contains(n, h) {
				return 0
			}
		}
		return 1
	}
	slices.SortStableFunc(files, func(a, b string) int { return score(a) - score(b) })
	return files
}

func systemDirs() []string {
	home, _ := os.UserHomeDir()
	var dirs []string
	switch runtime.GOOS {
	case "windows":
		dirs = []string{filepath.Join(os.Getenv("WINDIR"), "Fonts"), filepath.Join(os.Getenv("LOCALAPPDATA"), "Microsoft", "Windows", "Fonts")}
	case "darwin":
		dirs = []string{"/System/Library/Fonts", "/Library/Fonts", filepath.Join(home, "Library", "Fonts")}
	default: // linux, android, bsd; Termux runs either linux or android builds
		dirs = []string{"/usr/share/fonts", "/usr/local/share/fonts", filepath.Join(home, ".local", "share", "fonts"), filepath.Join(home, ".fonts"), "/system/fonts"}
		if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
			dirs = append(dirs, filepath.Join(xdg, "fonts"))
		}
		if prefix := os.Getenv("PREFIX"); prefix != "" { // Termux
			dirs = append(dirs, filepath.Join(prefix, "share", "fonts"))
		}
	}
	return dirs
}
