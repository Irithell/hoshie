package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/Irithell/hoshie/internal/config"
	serrors "github.com/Irithell/hoshie/internal/errors"
	"github.com/Irithell/hoshie/internal/netclient"
)

const (
	releaseURL     = "https://github.com/Irithell/hoshie/releases/latest/download"
	fontPakName    = "hoshie-fonts.pak"
	maxUpdateBytes = 256 << 20
)

// updateFile is one release asset and where it is installed.
type updateFile struct {
	Asset string `json:"asset"`
	Path  string `json:"path"`
	want  string
}

func runUpdate(cfg *config.Config, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	check := fs.Bool("check", false, "")
	if err := parseFlags(fs, cfg, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return serrors.New(serrors.CodeInvalidRequest, "unexpected update argument: "+fs.Arg(0))
	}
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		return serrors.Wrap(serrors.CodeUpdateFailed, "cannot locate the hoshie executable", err)
	}
	base := releaseURL
	if v := os.Getenv("HOSHIE_RELEASE_URL"); v != "" {
		base = strings.TrimRight(v, "/")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	data, err := update(ctx, netclient.Shared(), base, exe, runtime.GOOS, runtime.GOARCH, *check)
	if err != nil {
		return err
	}
	writeJSON(out, cliResponse{OK: true, Data: data}, cfg.Pretty)
	return nil
}

// update brings the executable exe and the font pack next to it to the release at base. Every changed file is
// downloaded and verified before any installed file is replaced; on failure the installed files stay as they were.
func update(ctx context.Context, client *http.Client, base, exe, goos, goarch string, checkOnly bool) (map[string]any, error) {
	asset := "hoshie-" + goos + "-" + goarch
	if goos == "windows" {
		asset += ".exe"
		_ = os.Remove(exe + ".old") // left by the previous update: a running .exe cannot be deleted
	}
	sums, err := download(ctx, client, base+"/checksums.sha256", 1<<20)
	if err != nil {
		return nil, err
	}
	want := parseChecksums(sums)
	files := []*updateFile{{Asset: asset, Path: exe}, {Asset: fontPakName, Path: filepath.Join(filepath.Dir(exe), fontPakName)}}
	var stale []*updateFile
	for _, f := range files {
		if f.want = want[f.Asset]; f.want == "" {
			return nil, serrors.New(serrors.CodeUpdateFailed, "the release has no checksum for "+f.Asset)
		}
		if have, _ := fileSHA256(f.Path); have != f.want {
			stale = append(stale, f)
		}
	}
	data := map[string]any{"version": version, "path": exe, "up_to_date": len(stale) == 0}
	if checkOnly || len(stale) == 0 {
		data["stale"] = assetNames(stale)
		return data, nil
	}

	tmps := make([]string, len(stale))
	defer func() {
		for _, t := range tmps {
			if t != "" {
				_ = os.Remove(t)
			}
		}
	}()
	for i, f := range stale {
		body, err := download(ctx, client, base+"/"+f.Asset, maxUpdateBytes)
		if err != nil {
			return nil, err
		}
		if got := sha256Hex(body); got != f.want {
			return nil, serrors.New(serrors.CodeUpdateFailed, fmt.Sprintf("checksum mismatch for %s: expected %s, got %s", f.Asset, f.want, got))
		}
		mode := os.FileMode(0o644)
		if f.Path == exe {
			mode = 0o755
		}
		if tmps[i], err = writeTemp(filepath.Dir(f.Path), body, mode); err != nil {
			return nil, serrors.Wrap(serrors.CodeUpdateFailed, "cannot write the update next to "+f.Path, err)
		}
	}
	// The pack goes first: a new pack works with the old binary, the reverse is not guaranteed.
	for i := len(stale) - 1; i >= 0; i-- {
		if err := replaceFile(tmps[i], stale[i].Path, goos == "windows" && stale[i].Path == exe); err != nil {
			return nil, serrors.Wrap(serrors.CodeUpdateFailed, "cannot replace "+stale[i].Path, err)
		}
		tmps[i] = ""
	}
	data["updated"] = assetNames(stale)
	data["previous_version"] = version
	delete(data, "version")
	data["up_to_date"] = true
	if v := installedVersion(ctx, exe); v != "" {
		data["version"] = v
	}
	return data, nil
}

func download(ctx context.Context, client *http.Client, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, serrors.Wrap(serrors.CodeUpdateFailed, "invalid release URL", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, serrors.Wrap(serrors.CodeUpdateFailed, "cannot download "+url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, serrors.New(serrors.CodeUpdateFailed, fmt.Sprintf("cannot download %s: HTTP %d", url, resp.StatusCode))
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, serrors.Wrap(serrors.CodeUpdateFailed, "cannot download "+url, err)
	}
	if int64(len(body)) > limit {
		return nil, serrors.New(serrors.CodeUpdateFailed, url+" is larger than expected")
	}
	return body, nil
}

// parseChecksums reads "<sha256>  <file>" lines (sha256sum format, optional '*' before binary file names).
func parseChecksums(b []byte) map[string]string {
	m := map[string]string{}
	sc := bufio.NewScanner(strings.NewReader(string(b)))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && len(f[0]) == 64 {
			m[strings.TrimPrefix(f[1], "*")] = strings.ToLower(f[0])
		}
	}
	return m
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func writeTemp(dir string, body []byte, mode os.FileMode) (string, error) {
	f, err := os.CreateTemp(dir, ".hoshie-update-*")
	if err != nil {
		return "", err
	}
	_, err = f.Write(body)
	if err == nil {
		err = f.Chmod(mode)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// replaceFile renames tmp over path. A running Windows executable cannot be overwritten but can be renamed, so
// it is moved to <path>.old first (removed by the next update) and moved back if the rename fails.
func replaceFile(tmp, path string, runningWindowsExe bool) error {
	if !runningWindowsExe {
		return os.Rename(tmp, path)
	}
	old := path + ".old"
	_ = os.Remove(old)
	if err := os.Rename(path, old); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Rename(old, path)
		return err
	}
	return nil
}

func assetNames(fs []*updateFile) []string {
	names := make([]string, 0, len(fs))
	for _, f := range fs {
		names = append(names, f.Asset)
	}
	return names
}

// installedVersion asks the newly installed binary for its version; "" if it cannot run here.
func installedVersion(ctx context.Context, exe string) string {
	out, err := exec.CommandContext(ctx, exe, "version").Output()
	if err != nil {
		return ""
	}
	var r struct {
		Data struct {
			Version string `json:"version"`
		} `json:"data"`
	}
	if json.Unmarshal(out, &r) != nil {
		return ""
	}
	return r.Data.Version
}
