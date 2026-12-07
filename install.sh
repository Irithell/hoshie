#!/bin/sh
# Installs the latest hoshie release: the binary for this platform and hoshie-fonts.pak, side by side.
# Usage: curl -fsSL https://github.com/Irithell/hoshie/releases/latest/download/install.sh | sh
# Environment:
#   HOSHIE_INSTALL_DIR=<dir>   install here (default: $PREFIX/bin on Termux, else ~/.local/bin)
#   HOSHIE_RELEASE_URL=<url>   download from here instead of the latest GitHub release
set -eu

REPO="Irithell/hoshie"
BASE_URL="${HOSHIE_RELEASE_URL:-https://github.com/${REPO}/releases/latest/download}"
PAK="hoshie-fonts.pak"

fail() {
  printf 'install.sh: %s\n' "$1" >&2
  exit 1
}

is_termux() {
  [ "$(uname -o 2>/dev/null || true)" = Android ] || case "${PREFIX:-}" in *com.termux*) true ;; *) false ;; esac
}

detect_os() {
  if is_termux; then
    echo android
    return
  fi
  case "$(uname -s | tr '[:upper:]' '[:lower:]')" in
    linux*) echo linux ;;
    darwin*) echo darwin ;;
    *) fail "unsupported OS: $(uname -s) (on Windows download the .exe from https://github.com/${REPO}/releases)" ;;
  esac
}

detect_arch() {
  case "$(uname -m)" in
    x86_64 | amd64) echo amd64 ;;
    aarch64 | arm64) echo arm64 ;;
    *) fail "unsupported architecture: $(uname -m)" ;;
  esac
}

install_dir() {
  if [ -n "${HOSHIE_INSTALL_DIR:-}" ]; then
    echo "$HOSHIE_INSTALL_DIR"
  elif is_termux && [ -n "${PREFIX:-}" ]; then
    echo "$PREFIX/bin"
  else
    echo "$HOME/.local/bin"
  fi
}

sha256() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$1" | awk '{print $1}'
  else
    fail "sha256sum or shasum is required to verify the download"
  fi
}

verify() {
  want="$(awk -v f="$2" 'NF >= 2 && $NF == f {print $1; exit}' "$tmp/checksums.sha256")"
  [ -n "$want" ] || fail "no checksum for $2 in checksums.sha256"
  got="$(sha256 "$1")"
  [ "$got" = "$want" ] || fail "checksum mismatch for $2: expected $want, got $got"
}

os="$(detect_os)"
arch="$(detect_arch)"
asset="hoshie-$os-$arch"
case "$asset" in
  hoshie-darwin-amd64 | hoshie-android-amd64) fail "no release binary for ${asset#hoshie-}" ;;
esac
command -v curl >/dev/null 2>&1 || fail "curl is required"
dir="$(install_dir)"

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
trap 'exit 1' INT TERM

printf 'Downloading %s and %s...\n' "$asset" "$PAK"
curl -fsSL "$BASE_URL/checksums.sha256" -o "$tmp/checksums.sha256" || fail "could not download checksums.sha256"
curl -fsSL "$BASE_URL/$asset" -o "$tmp/$asset" || fail "could not download $asset"
curl -fsSL "$BASE_URL/$PAK" -o "$tmp/$PAK" || fail "could not download $PAK"
verify "$tmp/$asset" "$asset"
verify "$tmp/$PAK" "$PAK"

mkdir -p "$dir"
# Copy next to the target first, then rename: an interrupted install never leaves a half-written file.
cp "$tmp/$PAK" "$dir/.$PAK.new"
cp "$tmp/$asset" "$dir/.hoshie.new"
chmod 755 "$dir/.hoshie.new"
mv -f "$dir/.$PAK.new" "$dir/$PAK"
mv -f "$dir/.hoshie.new" "$dir/hoshie"

printf 'Installed hoshie and %s in %s\n' "$PAK" "$dir"
"$dir/hoshie" version 2>/dev/null || true
case ":$PATH:" in
  *":$dir:"*) ;;
  # shellcheck disable=SC2016 # $PATH is printed for the user to paste, not expanded here
  *) printf 'Add %s to your PATH:\n  export PATH="%s:$PATH"\n' "$dir" "$dir" ;;
esac
if ! command -v ffmpeg >/dev/null 2>&1; then
  printf 'ffmpeg not found: mp4 and webp cards need it (gif and png do not). Check with: hoshie doctor\n'
fi
