#!/bin/sh
# Offline tests for install.sh: curl and uname are stubbed, downloads come from a fixture directory.
# Usage: scripts/test_install.sh [path/to/install.sh]
set -eu

SCRIPT="$(cd "$(dirname "${1:-$(dirname "$0")/../install.sh}")" && pwd)/$(basename "${1:-install.sh}")"
[ -f "$SCRIPT" ] || { printf 'test_install.sh: %s not found\n' "$SCRIPT" >&2; exit 2; }

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
fails=0
pass() { printf '  ok    %s\n' "$1"; }
# fail <message> [run name]: also prints that run's output and install directory, to debug CI failures.
fail() {
  printf '  FAIL  %s\n' "$1"
  fails=$((fails + 1))
  if [ -n "${2:-}" ]; then
    sed 's/^/        /' "$work/$2.log" 2>/dev/null || true
    find "$work/$2" 2>/dev/null | sed 's/^/        /' || true
  fi
}

# Fixtures: fake binaries print their own name, the pack is plain text, checksums cover everything.
release="$work/release"
mkdir -p "$release"
for a in linux-amd64 linux-arm64 android-arm64 darwin-arm64; do
  printf '#!/bin/sh\necho hoshie-%s\n' "$a" > "$release/hoshie-$a"
done
printf 'pak\n' > "$release/hoshie-fonts.pak"
if command -v sha256sum >/dev/null 2>&1; then sum() { sha256sum "$@"; }; else sum() { shasum -a 256 "$@"; }; fi
(cd "$release" && sum hoshie-* > checksums.sha256)

# Stubs: curl copies <release>/<basename of the URL> to -o; uname answers from UNAME_S / UNAME_M / UNAME_O.
stubs="$work/stubs"
mkdir -p "$stubs"
cat > "$stubs/curl" <<'EOF'
#!/bin/sh
out=""; url=""
while [ $# -gt 0 ]; do
  case "$1" in -o) out="$2"; shift ;; -*) ;; *) url="$1" ;; esac
  shift
done
src="$FIXTURES/${url##*/}"
[ -f "$src" ] || exit 22
cp "$src" "$out"
EOF
cat > "$stubs/uname" <<'EOF'
#!/bin/sh
case "$1" in -s) echo "$UNAME_S" ;; -m) echo "$UNAME_M" ;; -o) echo "${UNAME_O:-GNU/Linux}" ;; esac
EOF
chmod +x "$stubs/curl" "$stubs/uname"

# run <name> <uname -s> <uname -m> [VAR=value ...]: runs install.sh into $work/<name>, output in $work/<name>.log.
# Variables go as arguments: in some POSIX shells (bash 3.2 on macOS) VAR=x in front of a function call stays set.
run() {
  name="$1" s="$2" m="$3"
  shift 3
  env PATH="$stubs:$PATH" FIXTURES="$release" UNAME_S="$s" UNAME_M="$m" HOME="$work/home-$name" \
    HOSHIE_INSTALL_DIR="$work/$name" "$@" sh "$SCRIPT" > "$work/$name.log" 2>&1
}
installed() { [ "$("$work/$1/hoshie")" = "hoshie-$2" ] && [ "$(cat "$work/$1/hoshie-fonts.pak")" = pak ]; }

printf '==> install.sh\n'

if run linux Linux x86_64 && installed linux linux-amd64; then pass "linux amd64 installs the binary and the pack"; else fail "linux amd64 install"; fi
if run arm Linux aarch64 && installed arm linux-arm64; then pass "linux arm64"; else fail "linux arm64"; fi
if run mac Darwin arm64 && installed mac darwin-arm64; then pass "darwin arm64"; else fail "darwin arm64"; fi

mkdir -p "$work/prefix/bin"
# Termux: uname -o says Android and no install directory is given, so $PREFIX/bin is used.
if run termux Linux aarch64 UNAME_O=Android PREFIX="$work/prefix" HOSHIE_INSTALL_DIR= &&
  [ "$("$work/prefix/bin/hoshie")" = hoshie-android-arm64 ]; then
  pass "Termux gets android-arm64 in \$PREFIX/bin"
else fail "Termux install" termux; fi

if run home Linux x86_64 HOSHIE_INSTALL_DIR= && [ -x "$work/home-home/.local/bin/hoshie" ]; then pass "default directory is ~/.local/bin"; else fail "default directory"; fi

if ! run macintel Darwin x86_64 && grep -q 'no release binary for darwin-amd64' "$work/macintel.log"; then pass "darwin amd64 is refused"; else fail "darwin amd64 should be refused"; fi
if ! run bsd FreeBSD amd64 && grep -q 'unsupported OS: FreeBSD' "$work/bsd.log" && ! grep -q Downloading "$work/bsd.log"; then pass "unknown OS is refused before downloading"; else fail "unknown OS"; fi
if ! run riscv Linux riscv64 && grep -q 'unsupported architecture' "$work/riscv.log" && ! grep -q Downloading "$work/riscv.log"; then pass "unknown architecture is refused before downloading"; else fail "unknown architecture"; fi

# A failed install keeps what was there.
bad="$work/bad"
cp -r "$release" "$bad"
printf 'tampered\n' >> "$bad/hoshie-linux-amd64"
mkdir -p "$work/keep"
printf 'old\n' > "$work/keep/hoshie"
printf 'oldpak\n' > "$work/keep/hoshie-fonts.pak"
if ! run keep Linux x86_64 FIXTURES="$bad" && grep -q 'checksum mismatch for hoshie-linux-amd64' "$work/keep.log" &&
  [ "$(cat "$work/keep/hoshie")" = old ] && [ "$(cat "$work/keep/hoshie-fonts.pak")" = oldpak ]; then
  pass "checksum mismatch fails and keeps the installed files"
else fail "checksum mismatch"; fi

nopak="$work/nopak"
cp -r "$release" "$nopak"
rm "$nopak/hoshie-fonts.pak"
if ! run nopak Linux x86_64 FIXTURES="$nopak" && grep -q 'could not download hoshie-fonts.pak' "$work/nopak.log" && [ ! -e "$work/nopak/hoshie" ]; then
  pass "missing pack fails without installing the binary"
else fail "missing pack"; fi

nosum="$work/nosum"
cp -r "$release" "$nosum"
grep -v 'hoshie-fonts.pak' "$release/checksums.sha256" > "$nosum/checksums.sha256"
if ! run nosum Linux x86_64 FIXTURES="$nosum" && grep -q 'no checksum for hoshie-fonts.pak' "$work/nosum.log" && [ ! -e "$work/nosum/hoshie" ]; then
  pass "pack missing from checksums.sha256 is refused"
else fail "pack missing from checksums"; fi

if run again Linux x86_64 && run again Linux x86_64 && installed again linux-amd64 && [ -z "$(find "$work/again" -name '.*.new')" ]; then
  pass "reinstall over an existing install, no temporary files left"
else fail "reinstall" again; fi

if [ "$fails" -ne 0 ]; then
  printf '%s install.sh tests failed\n' "$fails"
  exit 1
fi
printf 'all install.sh tests passed\n'
