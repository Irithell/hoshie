// Package avatar loads a character image from a local path or an http(s) URL.
package avatar

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/gif"  // register decoder
	_ "image/jpeg" // register decoder
	_ "image/png"  // register decoder
	"io"
	"net/http"
	"os"
	"strings"

	serrors "github.com/Irithell/hoshie/internal/errors"
	_ "golang.org/x/image/webp" // register decoder
)

// MaxDimension bounds width and height before decoding, so a small file that
// declares a huge image cannot exhaust memory.
const MaxDimension = 2048

// IsURL reports whether src is fetched over the network.
func IsURL(src string) bool {
	return strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://")
}

// Load reads and decodes src. Inputs larger than maxBytes are rejected.
func Load(ctx context.Context, client *http.Client, src string, maxBytes int64) (image.Image, error) {
	var data []byte
	var err error
	if IsURL(src) {
		data, err = fetch(ctx, client, src, maxBytes)
	} else {
		data, err = readFile(src, maxBytes)
	}
	if err != nil {
		return nil, err
	}
	return decode(data)
}

func fetch(ctx context.Context, client *http.Client, url string, maxBytes int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, serrors.Wrap(serrors.CodeInvalidInput, "invalid avatar URL", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, serrors.Wrap(serrors.CodeProcessTimeout, "avatar download timed out", err)
		}
		return nil, serrors.Wrap(serrors.CodeAvatarUnavailable, "cannot download avatar", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, serrors.New(serrors.CodeAvatarUnavailable, fmt.Sprintf("avatar download returned HTTP %d", resp.StatusCode))
	}
	if resp.ContentLength > maxBytes {
		return nil, serrors.New(serrors.CodeAvatarInvalid, fmt.Sprintf("avatar is %d bytes, limit is %d", resp.ContentLength, maxBytes))
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		if ctx.Err() != nil {
			return nil, serrors.Wrap(serrors.CodeProcessTimeout, "avatar download timed out", err)
		}
		return nil, serrors.Wrap(serrors.CodeAvatarUnavailable, "cannot download avatar", err)
	}
	if int64(len(data)) > maxBytes {
		return nil, serrors.New(serrors.CodeAvatarInvalid, fmt.Sprintf("avatar exceeds the %d byte limit", maxBytes))
	}
	return data, nil
}

func readFile(path string, maxBytes int64) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, serrors.Wrap(serrors.CodeAvatarUnavailable, "cannot read avatar", err)
	}
	if info.IsDir() {
		return nil, serrors.New(serrors.CodeAvatarUnavailable, fmt.Sprintf("avatar path is a directory: %s", path))
	}
	if info.Size() > maxBytes {
		return nil, serrors.New(serrors.CodeAvatarInvalid, fmt.Sprintf("avatar is %d bytes, limit is %d", info.Size(), maxBytes))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, serrors.Wrap(serrors.CodeAvatarUnavailable, "cannot read avatar", err)
	}
	return data, nil
}

func decode(data []byte) (image.Image, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, serrors.Wrap(serrors.CodeAvatarInvalid, "avatar is not a PNG, JPEG, GIF or WebP image", err)
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > MaxDimension || cfg.Height > MaxDimension {
		return nil, serrors.New(serrors.CodeAvatarInvalid, fmt.Sprintf("avatar is %dx%d, limit is %dx%d", cfg.Width, cfg.Height, MaxDimension, MaxDimension))
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, serrors.Wrap(serrors.CodeAvatarInvalid, "cannot decode avatar", err)
	}
	return img, nil
}
