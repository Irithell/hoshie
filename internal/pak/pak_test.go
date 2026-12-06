package pak

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTemp(t *testing.T, b []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "x.pak")
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func valid() (Manifest, map[string][]byte) {
	return Manifest{Name: "hoshie-fonts", Version: "1", Fonts: []Asset{{File: "fonts/a.otf", Role: "cjk-jp"}}, Licenses: []string{"licenses/OFL.txt"}},
		map[string][]byte{"fonts/a.otf": []byte("font"), "licenses/OFL.txt": []byte("license")}
}

func TestRoundTrip(t *testing.T) {
	m, files := valid()
	var buf bytes.Buffer
	if err := Write(&buf, m, files); err != nil {
		t.Fatal(err)
	}
	p, err := Open(writeTemp(t, buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.Format != Format || p.Fonts[0].Role != "cjk-jp" {
		t.Fatalf("manifest = %+v", p.Manifest)
	}
	b, err := p.ReadFile("fonts/a.otf")
	if err != nil || string(b) != "font" {
		t.Fatalf("ReadFile = %q, %v", b, err)
	}
	var again bytes.Buffer
	Write(&again, m, files)
	if !bytes.Equal(buf.Bytes(), again.Bytes()) {
		t.Error("builds are not reproducible")
	}
}

func TestWriteRejects(t *testing.T) {
	cases := map[string]func(*Manifest, map[string][]byte){
		"missing file":    func(m *Manifest, f map[string][]byte) { delete(f, "fonts/a.otf") },
		"no license":      func(m *Manifest, f map[string][]byte) { m.Licenses = nil },
		"traversal":       func(m *Manifest, f map[string][]byte) { m.Fonts[0].File = "../a.otf"; f["../a.otf"] = nil },
		"absolute":        func(m *Manifest, f map[string][]byte) { m.Fonts[0].File = "/a.otf"; f["/a.otf"] = nil },
		"backslash":       func(m *Manifest, f map[string][]byte) { m.Fonts[0].File = `fonts\a.otf`; f[`fonts\a.otf`] = nil },
		"newer format":    func(m *Manifest, f map[string][]byte) { m.Format = Format + 1 },
		"missing version": func(m *Manifest, f map[string][]byte) { m.Version = "" },
	}
	for name, mutate := range cases {
		m, files := valid()
		mutate(&m, files)
		if err := Write(&bytes.Buffer{}, m, files); err == nil {
			t.Errorf("%s: Write accepted it", name)
		}
	}
}

// rawPak builds a zip by hand so Open's validation is tested, not Write's.
func rawPak(t *testing.T, entries map[string]string) string {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for n, c := range entries {
		f, _ := zw.Create(n)
		f.Write([]byte(c))
	}
	zw.Close()
	return writeTemp(t, buf.Bytes())
}

func TestOpenRejects(t *testing.T) {
	lic := `"licenses":["l.txt"]`
	cases := map[string]struct {
		entries map[string]string
		want    string
	}{
		"not a zip":     {nil, "zip"},
		"no manifest":   {map[string]string{"l.txt": "x"}, "not in pack"},
		"newer format":  {map[string]string{"manifest.json": `{"format":99,"name":"n","version":"1",` + lic + `}`, "l.txt": "x"}, "newer"},
		"missing asset": {map[string]string{"manifest.json": `{"format":1,"name":"n","version":"1","fonts":[{"file":"f.otf"}],` + lic + `}`, "l.txt": "x"}, "does not contain"},
		"unknown field": {map[string]string{"manifest.json": `{"format":1,"name":"n","version":"1","x":1,` + lic + `}`, "l.txt": "x"}, "unknown field"},
	}
	for name, c := range cases {
		var file string
		if c.entries == nil {
			file = writeTemp(t, []byte("not a zip"))
		} else {
			file = rawPak(t, c.entries)
		}
		_, err := Open(file)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want it to mention %q", name, err, c.want)
		}
	}
}
