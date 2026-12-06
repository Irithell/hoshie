package errors

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestEveryCodeIsDocumented fails when an ERR_ or WARN_ code used in the code is missing from docs/ERROR_CODES.md.
func TestEveryCodeIsDocumented(t *testing.T) {
	doc, err := os.ReadFile("../../docs/ERROR_CODES.md")
	if err != nil {
		t.Fatal(err)
	}
	code := regexp.MustCompile(`"((?:ERR|WARN)_[A-Z_]+)"`)
	seen := map[string]bool{}
	err = filepath.WalkDir("../..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "dist" || strings.HasPrefix(d.Name(), ".")) && path != "../.." {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range code.FindAllStringSubmatch(string(src), -1) {
			seen[m[1]] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !seen[string(CodeInvalidRequest)] {
		t.Fatal("found no codes: wrong root?")
	}
	for c := range seen {
		if !strings.Contains(string(doc), "`"+c+"`") {
			t.Errorf("%s is used in the code but not documented in docs/ERROR_CODES.md", c)
		}
	}
}
