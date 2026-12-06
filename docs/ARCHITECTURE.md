<h1 align="center">Architecture and Protocol</h1>

<p align="center">
  <a href="../README.md"><img src="https://img.shields.io/badge/README-1e1e2e?style=flat-square&logo=github&logoColor=cdd6f4" alt="README" /></a>
  <a href="ARCHITECTURE.md"><img src="https://img.shields.io/badge/Architecture-89b4fa?style=flat-square&logo=readthedocs&logoColor=181825" alt="Architecture" /></a>
  <a href="ERROR_CODES.md"><img src="https://img.shields.io/badge/Error_Codes-1e1e2e?style=flat-square&logo=data:image/svg%2bxml;base64,PHN2ZyB4bWxucz0iaHR0cDovL3d3dy53My5vcmcvMjAwMC9zdmciIHdpZHRoPSIyNCIgaGVpZ2h0PSIyNCIgdmlld0JveD0iMCAwIDI0IDI0IiBmaWxsPSJub25lIiBzdHJva2U9IiNmMzhiYTgiIHN0cm9rZS13aWR0aD0iMiIgc3Ryb2tlLWxpbmVjYXA9InJvdW5kIiBzdHJva2UtbGluZWpvaW49InJvdW5kIj48cGF0aCBkPSJNMjIgMTdhMiAyIDAgMCAxLTIgMkg2LjgyOGEyIDIgMCAwIDAtMS40MTQuNTg2bC0yLjIwMiAyLjIwMkEuNzEuNzEgMCAwIDEgMiAyMS4yODZWNWEyIDIgMCAwIDEgMi0yaDE2YTIgMiAwIDAgMSAyIDJ6Ii8+PHBhdGggZD0iTTEyIDE1aC4wMSIvPjxwYXRoIGQ9Ik0xMiA3djQiLz48L3N2Zz4=" alt="Error Codes" /></a>
</p>

---

## Table of Contents

<div align="center">

[![Package Layout](https://img.shields.io/badge/Package_Layout-1e1e2e?style=for-the-badge&labelColor=89b4fa&color=181825)](#package-layout)
[![Database](https://img.shields.io/badge/Database-1e1e2e?style=for-the-badge&labelColor=b4befe&color=181825)](#database)
[![Engine](https://img.shields.io/badge/Engine-1e1e2e?style=for-the-badge&labelColor=cba6f7&color=181825)](#engine)
[![Worker Protocol](https://img.shields.io/badge/Worker_Protocol-1e1e2e?style=for-the-badge&labelColor=a6e3a1&color=181825)](#worker-protocol)
[![Card Rendering](https://img.shields.io/badge/Card_Rendering-1e1e2e?style=for-the-badge&labelColor=f9e2af&color=181825)](#card-rendering)
[![Fonts and Packs](https://img.shields.io/badge/Fonts_and_Packs-1e1e2e?style=for-the-badge&labelColor=fab387&color=181825)](#fonts-and-the-pak-format)
[![Releases and Updates](https://img.shields.io/badge/Releases_and_Updates-1e1e2e?style=for-the-badge&labelColor=f38ba8&color=181825)](#releases-and-updates)

</div>

---

Terms such as group, player, roll, drop, claim and lumas are defined in [Concepts](../README.md#concepts).

## Package Layout

```text
cmd/hoshie/          CLI entry point: commands, flag parsing, JSON envelope, worker loop, update
internal/config/    flags + HOSHIE_* environment, validation (ERR_INVALID_CONFIG)
internal/errors/    error codes and AppError
internal/store/     SQLite: open, schema check, migrations (user_version), ids, time format
internal/engine/    game rules: rolls, claims, economy, harem, trades, admin, stats, search, catalog
internal/card/      2D canvas, cyberpunk card frame, text layout, encoders (gif/png/rgba native, mp4/webp via ffmpeg)
internal/avatar/    image loading from a path or http(s) with size, type and timeout limits
internal/netclient/ the HTTP client of every download: DNS fallback without /etc/resolv.conf, CA bundle retry
internal/fontset/   embedded fonts + font pack + system fonts, per-character fallback
internal/pak/       reads and writes .pak asset packs
```

Every command answers with the same envelope: `{"ok", "data", "warnings"}` or `{"ok": false, "error"}`.
Errors are `AppError` values with a code (see [ERROR_CODES.md](ERROR_CODES.md)); anything else is reported as
`ERR_INVALID_REQUEST`.

## Database

- One SQLite file, opened with `modernc.org/sqlite` (pure Go, no cgo).
- Pragmas: `journal_mode=WAL`, `synchronous=NORMAL`, `foreign_keys=1`, `busy_timeout=5000`; write
  transactions start with `BEGIN IMMEDIATE`, so a busy database waits up to 5 s and then fails with
  `ERR_STORE_LOCKED` instead of deadlocking.
- The schema is version 2 (`user_version = 2`). `hoshie db init` creates it; `hoshie db migrate` upgrades a database
  from an earlier version after writing a backup next to it, in one transaction. An older or newer `user_version`
  than the binary knows is `ERR_STORE_INCOMPATIBLE`; opening never changes the file.
- Ids are UUIDs as text; dates are read in every encoding found in older databases (ISO text, epoch numbers and
  SQLite's `CURRENT_TIMESTAMP`) and returned as epoch milliseconds.
- `exec` and `worker` never create a database: a missing file is `ERR_STORE_IO`.

## Engine

- One `Engine` per open database. It keeps the catalog pools (`wa`, `ha`, `m`) in memory and checks
  `PRAGMA data_version` before a roll: when another process changed the catalog (for example a
  `catalog import` while the bot runs), the pools reload in the background and rolls keep the old ones until
  then.
- Every write is one transaction. Limits (roll count, claim cooldown, balances) are checked and updated inside it, so
  concurrent requests cannot pass them.
- Missing users, members or groups follow fixed rules: a player's own write creates what is missing, a read
  answers like a new member without writing, and an action on another player who does not exist is `NOT_FOUND`.
- Business outcomes are statuses inside `ok: true`; `ok: false` only means misuse or a system failure.

## Worker Protocol

`hoshie worker` reads one JSON request per line on stdin and writes one response per line on stdout.

```json
{"id":"7","op":"claim","params":{"user_id":"u1","group_id":"g1","drop_id":"…"}}
{"id":"7","ok":true,"data":{"status":"SUCCESS",…},"warnings":[]}
```

- `op`: any `exec` operation, `card`, `ping` (queue sizes and the last drop expiry) or `version`.
- Game operations run on up to `--concurrency` goroutines. Cards go to a separate queue:
  `--render-concurrency` rendering and `--render-queue` waiting; a card that finds the queue full gets
  `ERR_QUEUE_FULL` immediately. A slow card never delays a roll.
- Responses are written as soon as each request finishes, so they are **not in request order**. Clients match
  them by `id`.
- `card` takes the `hoshie card` fields or a `character_id` (fields sent with it override the catalog), plus
  `format` and `out`. The worker writes the file; the response has its path and size.
- A background loop runs `expire_drops` at start and every `--expire-interval-ms`.
- Limits: `--max-line-bytes` per line (`ERR_INVALID_INPUT`), `--timeout-ms` per request
  (`ERR_PROCESS_TIMEOUT`). A malformed line gets an error response and the loop continues.
- Shutdown: EOF finishes the requests already read and exits 0. The first `SIGINT`/`SIGTERM` stops reading,
  waits up to `--shutdown-timeout-ms`, answers `ERR_SHUTTING_DOWN` to whatever did not run and exits 1 if any
  did not; a second signal exits at once.

## Card Rendering

1. Fields come from flags, JSON or the catalog (`--character`), then are validated.
2. The avatar is loaded from a path or URL (PNG, JPEG, GIF, WebP; size, dimension and time limits).
3. 45 frames (3 s at 15 fps) of the 260×380 cyberpunk frame are drawn in parallel on `--workers` goroutines:
   rarity colours, animated border, avatar, name, native name, series and favourites.
4. Encoding: gif (median-cut palette), png (first frame) and rgba are native; mp4 (`libx264`) and webp
   (`libwebp_anim`) pipe the frames to `ffmpeg`, limited by `--timeout-ms`.
5. The output is written to a temporary file and renamed, so a reader never sees a partial card.

Text that no font covers is skipped with `WARN_GLYPHS_MISSING`; a native name that cannot be drawn at all is
dropped with `WARN_NATIVE_OMITTED`.

## Fonts and the `.pak` Format

Fonts are tried per character in this order: the card's primary font, the heart symbol font, the fonts in the
pack, then the system fonts (unless `--no-system-fonts`).

The pack is looked up at `--font-pak` / `HOSHIE_FONT_PAK` (must exist), then `hoshie-fonts.pak` next to the
executable, then in the working directory. Without a pack the card still renders with the embedded and system
fonts.

A `.pak` is a zip file:

```
manifest.json
fonts/<file>.otf|.ttf|.ttc
licenses/<file>.txt
```

```json
{
  "format": 1,
  "name": "hoshie-fonts",
  "version": "0.1.0",
  "fonts": [{ "file": "fonts/NotoSerifJP-Regular-jis.otf", "role": "cjk-jp" }],
  "licenses": ["licenses/NotoSerifJP-Regular-jis-OFL.txt"]
}
```

- `format` above the one the binary knows, unknown manifest fields, absolute paths, `..`, backslashes and
  entries over 64 MB are rejected (`ERR_PAK_INVALID`).
- Every font must parse as sfnt (collections included) and at least one license file must exist.
- The release pack holds Noto Serif JP subset to kana and JIS X 0208 (`scripts/subset_fonts.py`).
- `hoshie pak build --font <role>=<file> --license <file> --out <pak>` builds one; `hoshie pak inspect` validates
  and lists it.

## Releases and Updates

`scripts/build_release.sh [version]` runs `go vet` and `go test`, builds every platform with `CGO_ENABLED=0`, builds `hoshie-fonts.pak`, copies `install.sh` and writes `checksums.sha256` (binaries, pack and installer) into `dist/`. The version defaults to `git describe`.

Pushing a `v*` tag runs `.github/workflows/release.yml`: vet and race tests, `build_release.sh` with the tag, then a GitHub release titled `<tag> - <subject of the annotated tag>` whose notes are the tag's section of `CHANGELOG.md` (the workflow fails if the section is missing). Tags with a `-` (such as `v0.2.0-rc1`) are published as pre-releases.

`install.sh` and `hoshie update` download from the latest GitHub release (or `HOSHIE_RELEASE_URL`): the platform binary, the font pack and `checksums.sha256`. Both refuse files whose checksum does not match, and install the binary and the pack in the same directory, because the binary looks for the pack next to itself. `hoshie update` compares checksums instead of versions, downloads only the files that changed, verifies all of them before replacing anything, and renames the new files over the old ones, so the installed version stays if anything fails.
