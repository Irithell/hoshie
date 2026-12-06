#!/bin/sh
set -eu

# Builds the release assets into dist/: one hoshie binary per platform, the font
# pack, install.sh, and checksums.sha256.
# Usage: scripts/build_release.sh [version]
# Environment: SKIP_TESTS=1 skips go vet and go test.

cd "$(dirname "$0")/.."

VERSION="${1:-$(git describe --tags --always --dirty 2>/dev/null || printf 'dev')}"
COMMIT="$(git rev-parse --short HEAD 2>/dev/null || printf 'unknown')"
BUILT_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
LDFLAGS="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.builtAt=${BUILT_AT}"
TARGETS="linux/amd64 linux/arm64 android/arm64 windows/amd64 darwin/arm64"

if [ "${SKIP_TESTS:-0}" != "1" ]; then
  go vet ./...
  go test ./...
fi

rm -rf dist
mkdir -p dist

for target in $TARGETS; do
  goos="${target%/*}"
  goarch="${target#*/}"
  out="dist/hoshie-${goos}-${goarch}"
  if [ "$goos" = "windows" ]; then
    out="${out}.exe"
  fi
  CGO_ENABLED=0 GOOS="$goos" GOARCH="$goarch" go build -trimpath -ldflags="$LDFLAGS" -o "$out" ./cmd/hoshie
  printf 'built %s\n' "$out"
done

go run ./cmd/hoshie pak build \
  --out dist/hoshie-fonts.pak \
  --name hoshie-fonts \
  --version "$VERSION" \
  --font cjk-jp=assets/pak/NotoSerifJP-Regular-jis.otf \
  --license assets/pak/NotoSerifJP-Regular-jis-OFL.txt >/dev/null
printf 'built dist/hoshie-fonts.pak\n'

compute_sha256() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$@"
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$@"
  else
    printf 'Neither sha256sum nor shasum found\n' >&2
    exit 1
  fi
}

cp install.sh dist/install.sh
(cd dist && compute_sha256 hoshie-* install.sh > checksums.sha256)
printf 'wrote dist/checksums.sha256 (%s)\n' "$VERSION"
