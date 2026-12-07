<h1 align="center">hoshie</h1>

<p align="center">
  <a href="https://go.dev/"><img src="https://img.shields.io/badge/Go-1.27+-00ADD8?style=for-the-badge&logo=go&logoColor=white" alt="Go 1.27+" /></a>
  <a href="https://www.sqlite.org/"><img src="https://img.shields.io/badge/SQLite-pure_Go-003B57?style=for-the-badge&logo=sqlite&logoColor=white" alt="SQLite" /></a>
  <a href="https://ffmpeg.org/"><img src="https://img.shields.io/badge/FFmpeg-mp4_%7C_webp-007808?style=for-the-badge&logo=ffmpeg&logoColor=white" alt="FFmpeg" /></a>
  <a href="#usage"><img src="https://img.shields.io/badge/Interface-CLI_%7C_Worker_JSON-a6e3a1?style=for-the-badge&logo=json&logoColor=181825" alt="CLI and JSON Worker" /></a>
  <a href="#license"><img src="https://img.shields.io/badge/License-MIT-cba6f7?style=for-the-badge" alt="MIT License" /></a>
</p>

<p align="center">
  <img src="https://img.shields.io/badge/Linux-amd64%20%7C%20arm64-1e1e2e?style=flat-square&logo=linux&logoColor=FCC624" alt="Linux" />
  <img src="https://img.shields.io/badge/macOS-arm64-1e1e2e?style=flat-square&logo=apple&logoColor=white" alt="macOS" />
  <img src="https://img.shields.io/badge/Windows-amd64-1e1e2e?style=flat-square&logo=dotnet&logoColor=0078D6" alt="Windows" />
  <img src="https://img.shields.io/badge/Android-Termux_arm64-1e1e2e?style=flat-square&logo=android&logoColor=3DDC84" alt="Android Termux" />
  <img src="https://img.shields.io/badge/Runtime-Static_Binary_%7C_No_cgo-1e1e2e?style=flat-square&logo=go&logoColor=00ADD8" alt="Static binary, no cgo" />
</p>

<p align="center">
  <b>Character collection game engine and animated card renderer, as one static binary.</b>
</p>

<p align="center">
  <img src="assets/readme/common.gif" width="150" alt="Common card" />
  <img src="assets/readme/rare.gif" width="150" alt="Rare card" />
  <img src="assets/readme/epic.gif" width="150" alt="Epic card" />
  <img src="assets/readme/legendary.gif" width="150" alt="Legendary card" />
  <img src="assets/readme/mythic.gif" width="150" alt="Mythic card" />
</p>

<p align="center"><sub>One card per rarity, rendered by <code>hoshie card --format gif</code>. Characters and artwork are original examples.</sub></p>

`hoshie` runs the rules of a character collection game (rolls, claims, harems, the lumas currency, wishlists, trades, group administration) on a SQLite database and renders animated character cards. Every command prints JSON, so chat bots in any language can call it per command or keep it running as a stdio worker.

---

## Table of Contents

<div align="center">

[![Overview](https://img.shields.io/badge/Overview-1e1e2e?style=for-the-badge&labelColor=89b4fa&color=181825)](#overview)
[![Concepts](https://img.shields.io/badge/Concepts-1e1e2e?style=for-the-badge&labelColor=b4befe&color=181825)](#concepts)
[![Quick Start](https://img.shields.io/badge/Quick_Start-1e1e2e?style=for-the-badge&labelColor=cba6f7&color=181825)](#quick-start)
[![Install](https://img.shields.io/badge/Install-1e1e2e?style=for-the-badge&labelColor=a6e3a1&color=181825)](#install)
[![Usage](https://img.shields.io/badge/Usage-1e1e2e?style=for-the-badge&labelColor=f9e2af&color=181825)](#usage)
[![Using It From a Bot](https://img.shields.io/badge/Using_It_From_a_Bot-1e1e2e?style=for-the-badge&labelColor=fab387&color=181825)](#using-it-from-a-bot)
[![Output Reference](https://img.shields.io/badge/Output_Reference-1e1e2e?style=for-the-badge&labelColor=f38ba8&color=181825)](#output-reference)
[![Documentation](https://img.shields.io/badge/Documentation-1e1e2e?style=for-the-badge&labelColor=74c7ec&color=181825)](#documentation)
[![Contributing](https://img.shields.io/badge/Contributing-1e1e2e?style=for-the-badge&labelColor=94e2d5&color=181825)](#contributing)
[![License](https://img.shields.io/badge/License-1e1e2e?style=for-the-badge&labelColor=cdd6f4&color=181825)](#license)

</div>

---

## Overview

`hoshie` keeps a whole game in one SQLite file: the character catalog, the groups, every player's harem, balance, timers and wishlist. A bot sends one JSON request per player command and shows the JSON answer; cards are rendered on request as short animations.

Typical uses:

- Running a collection game in WhatsApp, Discord or Telegram groups without writing the game rules in the bot.
- Rendering animated character cards (mp4, webp, gif) or still images (png) from the catalog or from your own fields.
- Maintaining a character catalog: exporting and importing packs, adding custom characters, checking image links.

What it does:

- **Game engine.** 44 operations: roll and claim drops, luma reactions, daily, harem pages, favorites, custom images and aliases, wishlists, likes, divorces, gifts and trades, shop and forge, group settings, series enable and disable, roll limits, timer resets, stats and searches.
- **Cards.** A 260×380 card animated for 3 s at 15 fps, with the character's image, name, native name, series, rarity frame and favourites.
- **Fonts.** Latin fonts are embedded; Japanese names come from `hoshie-fonts.pak` (Noto Serif JP subset); anything else falls back to the system fonts, character by character.
- **No runtime.** Pure Go without cgo: one binary per platform. Only mp4 and webp cards need `ffmpeg`.

## Concepts

| Term | Meaning |
| :--- | :--- |
| Group | A chat group. Settings (rolls per reset, timers, game mode, roll limits, disabled series) are per group. |
| Player | A user inside a group. The same user has a separate balance, harem and timers in each group. |
| Catalog | The characters that can be rolled. Ids below 1,000,000 are AniList ids; custom characters start at 1,000,000. |
| Roll | `wa` (waifus), `ha` (husbandos) or `m` (both). Each roll spends one of the player's rolls and shows one character. |
| Drop | The character shown by a roll. Anyone in the group can claim it until it expires; the roller is protected for a few seconds (snipe protection). |
| Claim | Taking a drop into your harem. Claims have their own cooldown. |
| Lumas | The currency. Earned from daily rewards, luma reactions, divorces and trades; spent in the shop and in trades. |
| Luma reaction | A small reward attached to every drop, which one player of the group can collect. |
| Keys | Extra value earned by rolling a character you already own. |
| Catalog pack | A gzipped JSON Lines file with characters, used to share or update catalogs between databases. |
| Font pack | `hoshie-fonts.pak`: the fonts the binary does not embed, installed next to it. |

## Quick Start

Requires a release binary next to `hoshie-fonts.pak` (see [Install](#install)) and a catalog pack.

```bash
hoshie db init --db waifu.db --catalog characters.pack
echo '{"user_id":"u1","group_id":"g1","type":"wa"}' | hoshie exec roll --params - --db waifu.db
hoshie card --db waifu.db --character 88 --out card.mp4
```

The first command creates the database with the catalog. The second rolls for player `u1` in group `g1` and prints the drop (`data.drop_id`, `data.character`). The third renders the card of character `88`.

---

## Install

### Prerequisites

- `ffmpeg` with `libx264` (mp4) or `libwebp_anim` (webp) for animated cards, in `PATH` or configured via `--ffmpeg` / `HOSHIE_FFMPEG_PATH`. gif, png and rgba cards need nothing.
- Go `1.27+`, only to build from source.

Install `ffmpeg` for your platform:

| Platform | Package Manager / Source | Command |
| :--- | :--- | :--- |
| ![Debian](https://img.shields.io/badge/Debian%20%2F%20Ubuntu-A81D33?style=flat-square&logo=debian&logoColor=white) | `apt` | `sudo apt install ffmpeg` |
| ![Arch](https://img.shields.io/badge/Arch_Linux-1793D1?style=flat-square&logo=archlinux&logoColor=white) | `pacman` | `sudo pacman -S ffmpeg` |
| ![Fedora](https://img.shields.io/badge/Fedora%20%2F%20RHEL-51A2DA?style=flat-square&logo=fedora&logoColor=white) | `dnf` (RPM Fusion) | `sudo dnf install ffmpeg` |
| ![Alpine](https://img.shields.io/badge/Alpine_Linux-0D597F?style=flat-square&logo=alpinelinux&logoColor=white) | `apk` | `apk add --no-cache ffmpeg` |
| ![macOS](https://img.shields.io/badge/macOS-000000?style=flat-square&logo=apple&logoColor=white) | `brew` | `brew install ffmpeg` |
| ![Android Termux](https://img.shields.io/badge/Android_Termux-3DDC84?style=flat-square&logo=android&logoColor=181825) | `pkg` | `pkg install ffmpeg` |
| ![Windows](https://img.shields.io/badge/Windows-0078D6?style=flat-square&logo=dotnet&logoColor=white) | `scoop` / `winget` | `scoop install ffmpeg` or `winget install Gyan.FFmpeg` |

Check what the binary finds:

```bash
hoshie doctor --pretty
```

### Quick Install

Linux, macOS, and Android / Termux:

```bash
curl -fsSL https://github.com/Irithell/hoshie/releases/latest/download/install.sh | sh
```

The installer detects your OS and architecture (Termux gets the Android build), downloads the binary and `hoshie-fonts.pak`, verifies both SHA-256 checksums, and installs them side by side in `$PREFIX/bin` on Termux or `~/.local/bin` (`HOSHIE_INSTALL_DIR` chooses another directory). If anything fails, an existing install is left as it was.

On Windows, download `hoshie-windows-amd64.exe` and `hoshie-fonts.pak` from the [releases page](https://github.com/Irithell/hoshie/releases) into the same folder.

> **Self-update:** `hoshie update` compares the installed binary and font pack with the checksums of the latest release and downloads only what changed. Every file is verified before any installed file is replaced, so a failed download keeps the installed version. `hoshie update --check` only reports (`up_to_date`, `stale`). It never touches databases. On Windows the running `.exe` is moved aside to `hoshie.exe.old`, removed by the next update.

> **Downloads on Android / Termux:** on systems where `/etc/resolv.conf` does not exist, every download (`update`, avatar URLs, `catalog check-images`) resolves names through `HOSHIE_DNS` (comma-separated `host[:port]`), then `$PREFIX/etc/resolv.conf`, then `1.1.1.1` and `8.8.8.8`, connecting over IPv4 first. If the system CA roots do not verify a server, the request is retried once with `$PREFIX/etc/tls/cert.pem` or `/system/etc/security/cacerts` (or set `SSL_CERT_FILE`).

> **Platforms:** the darwin-arm64 and android-arm64 builds pass CI but have not been run on a real Mac or phone yet; please report what you find.

### Build

Native build:

```bash
go build -o bin/hoshie ./cmd/hoshie
```

Build with embedded release metadata (`version`, `commit`, `builtAt`):

```bash
go build -ldflags "-s -w -X main.version=v0.1.0 -X main.commit=$(git rev-parse --short HEAD) -X main.builtAt=$(date -u +%Y-%m-%dT%H:%M:%SZ)" -o bin/hoshie ./cmd/hoshie
```

Every release asset (all platforms, the font pack and `checksums.sha256`) into `dist/`:

```bash
scripts/build_release.sh v0.1.0
```

Static cross-compilation targets:

```bash
CGO_ENABLED=0 GOOS=linux   GOARCH=amd64 go build -o bin/hoshie-linux-amd64 ./cmd/hoshie
CGO_ENABLED=0 GOOS=linux   GOARCH=arm64 go build -o bin/hoshie-linux-arm64 ./cmd/hoshie
CGO_ENABLED=0 GOOS=android GOARCH=arm64 go build -o bin/hoshie-android-arm64 ./cmd/hoshie
CGO_ENABLED=0 GOOS=darwin  GOARCH=arm64 go build -o bin/hoshie-darwin-arm64 ./cmd/hoshie
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o bin/hoshie-windows-amd64.exe ./cmd/hoshie
```

The binary looks for `hoshie-fonts.pak` next to itself (or `--font-pak`); without it, cards still render with the embedded and system fonts.

---

## Usage

### Synopsis

```text
hoshie exec <op> [flags] [--params <file | ->]
hoshie exec --list
hoshie worker [flags]
hoshie card [flags] (--name <text> | --params <file | -> | --character <id>) --out <path>
hoshie db check | backup <file> | init [--catalog <pack>] | migrate   [--db <path>]
hoshie catalog export [filters] --out <pack | ->
hoshie catalog import <pack> [--dry-run] [--no-backup]
hoshie catalog template
hoshie catalog add --params <file | ->
hoshie catalog stats [filters] [--top <n>]
hoshie catalog check-images [filters] [--sample <n> | --all] [--concurrency <n>] [--out <file>]
hoshie pak inspect <file>
hoshie pak build [flags] --out <path>
hoshie doctor [flags]
hoshie update [--check]
hoshie version
hoshie help
```

Every command prints one JSON object on `stdout`:

```json
{ "ok": true, "data": { … }, "warnings": [ { "code": "WARN_…", "message": "…" } ] }
{ "ok": false, "error": { "code": "ERR_…", "message": "ERR_…: details" } }
```

### Configuration

Setting `--timeout-ms`, `--avatar-timeout-ms` or `--shutdown-timeout-ms` to 0 disables that limit. An invalid flag or environment value is `ERR_INVALID_CONFIG`, never ignored.

| Flag | Environment Variable | Default | Description |
| :--- | :--- | :--- | :--- |
| `--db` | `HOSHIE_DB_PATH` | — | Game database; required by `exec`, `db`, `worker`, `catalog` and `card --character` |
| `--concurrency` | `HOSHIE_CONCURRENCY` | CPU count | Worker game operations handled at once |
| `--render-concurrency` | `HOSHIE_RENDER_CONCURRENCY` | 2 | Worker cards rendered at once |
| `--render-queue` | `HOSHIE_RENDER_QUEUE` | 32 | Worker cards waiting for a render slot; past that a card gets `ERR_QUEUE_FULL` at once |
| `--expire-interval-ms` | `HOSHIE_EXPIRE_INTERVAL_MS` | 300000 | Worker deletes expired drops at start and at this interval; 0 never |
| `--max-line-bytes` | `HOSHIE_MAX_LINE_BYTES` | 1048576 | Longest worker request line |
| `--shutdown-timeout-ms` | `HOSHIE_SHUTDOWN_TIMEOUT_MS` | 10000 | Worker wait for running requests after `SIGINT` or `SIGTERM`; 0 waits indefinitely |
| `--ffmpeg` | `HOSHIE_FFMPEG_PATH` | `ffmpeg` | `ffmpeg` binary used for mp4 and webp cards |
| `--font-pak` | `HOSHIE_FONT_PAK` | `hoshie-fonts.pak` next to the executable | Font pack; must exist when set |
| `--no-system-fonts` | `HOSHIE_SYSTEM_FONTS=false` | system fallback on | Do not fall back to fonts installed on the system |
| `--workers` | `HOSHIE_WORKERS` | CPU count | Card frames rendered in parallel |
| `--avatar-timeout-ms` | `HOSHIE_AVATAR_TIMEOUT_MS` | 10000 | Avatar download timeout |
| `--max-avatar-bytes` | `HOSHIE_MAX_AVATAR_BYTES` | 10485760 | Largest avatar accepted |
| `--timeout-ms` | `HOSHIE_PROCESS_TIMEOUT_MS` | 30000 | Limit of `ffmpeg`, of each `exec` operation and of each worker request |
| `--pretty` | `HOSHIE_PRETTY` | false | Pretty-print CLI JSON output; ignored in `worker` mode |
| — | `HOSHIE_DNS` | — | DNS servers used only where `/etc/resolv.conf` is missing (Termux) |
| — | `HOSHIE_RELEASE_URL` | latest GitHub release | Where `install.sh` and `hoshie update` download from (a mirror holding the release files) |

### Game Operations (`exec`)

```bash
echo '{"user_id":"u1","group_id":"g1","type":"wa"}' | hoshie exec roll --params - --db waifu.db
hoshie exec harem --params request.json      # with HOSHIE_DB_PATH set
hoshie exec expire_drops                     # no --params: the input is {}
```

Input is one JSON object (up to 1 MiB) in `snake_case`; unknown fields or invalid JSON are `ERR_INVALID_REQUEST`. Dates in the output are epoch milliseconds. Game results (out of rolls, on cooldown, already owned) are `ok: true` with a `data.status`; `ok: false` means misuse or a system error. `exec` never creates a database.

`ug` = `user_id` + `group_id`. Every operation can answer `SUCCESS`; the table lists the other statuses.

| Group | Operation | Input | Other statuses |
| :--- | :--- | :--- | :--- |
| Economy | `daily` | ug | `ON_COOLDOWN` |
| | `timers`, `profile`, `shop`, `forge_overview` | ug | — |
| | `give_lumas` | `group_id`, `sender_id`, `receiver_id`, `amount` | `INSUFFICIENT_FUNDS` |
| | `purchase` | ug, `type` (`bronze` … `emerald`, `tower`, `loot`) | `INSUFFICIENT_FUNDS`, `MAX_LEVEL` |
| | `forge` | ug, `type` (`lumas`, `tower`) | `INSUFFICIENT_SCRAPS` |
| Roll | `roll` | ug, `type` (`wa`, `ha`, `m`) | `OUT_OF_ROLLS`, `POOL_EMPTY` |
| | `claim` | ug, `drop_id` | `EXPIRED_OR_CLAIMED`, `SNIPE_PROTECTED`, `ON_COOLDOWN`, `ALREADY_OWNED_IN_GROUP`, `KEY_ADDED` |
| | `luma_react` | ug, `drop_id` | `EXPIRED_OR_CLAIMED` |
| | `expire_drops` / `expire_drop` | — / `drop_id` | — / `NOT_FOUND` |
| Harem | `harem` | ug, `page`, `gender` (`w`, `h`), `sort_by` (`date`, `lumas`, `keys`) | — |
| | `set_favorite` | ug, `character_id` or `name` | `NOT_FOUND` |
| | `set_custom_image`, `set_alias` | ug, `character_id`, `image_url` / `alias` | `NOT_FOUND` |
| | `wishlist_add` / `wishlist_remove` / `wishlist_list` | ug, `character_id` | `LIMIT_REACHED`, `ALREADY_WISHED`, `NOT_FOUND` |
| | `like` | ug, `character_id` | `ALREADY_LIKED`, `NOT_FOUND` |
| | `divorce` | ug, `character_id` or `mode` (`all`, `half`, `rarity`, `gender`) + `filter` | `NOT_FOUND` |
| | `give_character` | `group_id`, `sender_id`, `receiver_id`, `character_id` | `NOT_FOUND`, `ALREADY_OWNED` |
| | `trade` | `group_id`, `side_a`, `side_b` (`user_id`, `character_id`, `lumas`) | `INVALID_SIDE`, `ALREADY_OWNED` |
| Admin | `admin_settings` | `group_id` + `rolls_limit`, `roll_reset_timer`, `daily_timer`, `claim_timer`, `snipe_timer`, `gamemode` | — |
| | `limroul` | `group_id` + `waifu`, `husbando`, `mixed` | — |
| | `disable_series`, `anti_disable` / `enable_series`, `remove_anti_disable` | `group_id`, `series` | `ALREADY_EXISTS` / `NOT_FOUND` |
| | `reset_timers` | `group_id`, `target_user_id`, `rolls` / `claim` / `daily` | `NOT_FOUND` |
| | `clean_user`, `restore_user` | `group_id`, `target_user_id` | `NOT_FOUND` |
| | `thanos`, `bites_the_dust` | `group_id` (`requiem`) | — |
| | `add_custom_character` | catalog fields (see `hoshie catalog template`) | — |
| Queries | `stats`, `top_harems` | `group_id`, `limit` | — |
| | `raw_members`, `raw_harem`, `wishlist_metrics`, `group_state` | `group_id` | — |
| | `search` / `search_list` | `group_id`, `query`, `filters` (+ `order_by`, `order_direction`, `page`, `page_size`) | `NOT_FOUND` |

`filters`: `name_full`, `main_media` (contains), `gender`, `rarity`, ranges `id`, `favourites`, `bot_likes` and `lumas` (`{"min":…,"max":…}`), and `unowned`. `hoshie exec --list` prints every operation with a one-line summary.

`roll` does not render: it returns the character and the drop; render the card with `card`.

### Cards

```bash
hoshie card --name "Rem" --native "レム" --media "Re:Zero" --rarity legendary --favourites 14317 \
  --avatar https://example.com/rem.png --out rem.mp4
hoshie card --db waifu.db --character 88 --format webp --out card.webp
hoshie card --params card.json --out card.png
```

| Flag / JSON field | Rule |
| :--- | :--- |
| `--name` / `name` | required, up to 256 characters |
| `--native` / `native` | left out of the card if no font covers it (`WARN_NATIVE_OMITTED`) |
| `--id` / `id` | ≥ 0, shown on the badge |
| `--favourites` / `favourites` | ≥ 0, shown as `14.317` |
| `--rarity` / `rarity` | `common` (default), `rare`, `epic`, `legendary`, `mythic` |
| `--media` / `media` | series name (default `Unknown`) |
| `--avatar` / `avatar` | path or http(s) URL; PNG, JPEG, GIF or WebP, up to 2048×2048 |
| `--format` | `mp4` (default), `webp`, `gif`, `png` (first frame), `rgba` (raw frames) |
| `--out` | required; written to a temporary file and renamed |

`--character <id>` with `--db` reads the fields from the catalog; flags override them. Unknown JSON fields are rejected.

### Persistent Worker Mode

```bash
hoshie worker --db waifu.db --render-queue 64
```

```json
{"id":"1","op":"roll","params":{"user_id":"u1","group_id":"g1","type":"wa"}}
{"id":"1","ok":true,"data":{"status":"SUCCESS","drop_id":"…","character":{…},…}}
{"id":"2","op":"card","params":{"character_id":88,"format":"mp4","out":"/tmp/88.mp4"}}
```

The worker reads one JSON request per line from `stdin` and writes one JSON response per line to `stdout`. `op` is any `exec` operation with the same `params`, or `card`, `ping` or `version`. The database, the catalog and the fonts load once, so only the first roll pays for loading the catalog.

Requests run concurrently and **responses are not in request order**: send a unique `id` with every request, match responses by `id`, and wait for the response a request depends on (a `claim` needs the `drop_id` of its `roll`). Game operations run on up to `--concurrency` goroutines and never wait behind cards; cards have their own queue of `--render-concurrency` renders and `--render-queue` waiting. A line longer than `--max-line-bytes` gets `ERR_INVALID_INPUT` and invalid JSON gets `ERR_INVALID_REQUEST`; the worker keeps reading. Expired drops are deleted at start and every `--expire-interval-ms`.

On `stdin` EOF the worker finishes the requests it already read and exits 0. On the first `SIGINT` or `SIGTERM` it stops reading, lets running requests finish up to `--shutdown-timeout-ms`, answers `ERR_SHUTTING_DOWN` to the rest and exits 1 if any request got it. A second signal exits at once.

See [Architecture and Protocol](docs/ARCHITECTURE.md#worker-protocol) for the details.

### Catalog

```bash
hoshie catalog export --db waifu.db --gender Female --out waifus.pack
hoshie db init --db friend.db --catalog waifus.pack
hoshie catalog import --db friend.db --dry-run more.pack   # what would change
hoshie catalog import --db friend.db more.pack             # safe while a bot runs
hoshie catalog template | jq .data.example > new.json      # contract of a new character
hoshie catalog add --db waifu.db --params new.json
hoshie catalog stats --db waifu.db --top 20
hoshie catalog check-images --db waifu.db --sample 200
```

A pack is gzipped JSON Lines: a manifest, one character per line, and an end line with the count and a SHA-256. `import` validates the whole pack first, backs up the database next to it, adds new characters and updates changed ones; it never deletes characters or touches the game data, and a running worker reloads the catalog. `check-images` only reports; fix images with `import`.

### Database

| Command | What it does |
| :--- | :--- |
| `hoshie db check` | Opens the database, checks the schema and counts the rows of every table |
| `hoshie db backup <file>` | Writes a consistent copy (`VACUUM INTO`); refuses an existing file |
| `hoshie db init [--catalog <pack>]` | Creates a new database, optionally with a catalog; refuses an existing file |
| `hoshie db migrate` | Upgrades a database from an earlier version after writing a backup next to it, in one transaction |

Every other command refuses a database from an earlier version without changing it, and its error says to run `hoshie db migrate`.

### Environment Check (`doctor`)

```bash
hoshie doctor --pretty
```

| Field | Meaning |
| :--- | :--- |
| `ffmpeg` | `configured` path, whether it was `found`, its resolved `path` and `version` |
| `formats` | Which card formats work here (`mp4` and `webp` need `ffmpeg` with the right encoder) |
| `fonts.pak` | The font pack in use: `path`, `version` and `roles` (omitted when there is none) |
| `fonts.system_fonts`, `fonts.system_dirs` | Whether the system fallback is on, and where system fonts are searched |
| `workers` | Frames rendered in parallel |
| `version` | Version of the binary |

### Error Output

```json
{
  "ok": false,
  "error": {
    "code": "ERR_STORE_IO",
    "message": "ERR_STORE_IO: database not found: /data/waifu.db"
  }
}
```

The `message` always starts with the error code. In CLI mode an error makes the process exit with status 1. In worker mode the failing request receives a response with `ok: false` and the same `error` object, together with its `id`. See [Error Codes](docs/ERROR_CODES.md) for every code and what to check.

---

## Using It From a Bot

Start one worker per database and keep it for the life of the bot:

```ts
const worker = spawn('hoshie', ['worker', '--db', 'data/hoshie.db', '--render-queue', '256']);
// write {"id","op","params"} lines to worker.stdin, read lines from worker.stdout, match by id
```

- Send the `roll`, then a `card` with the returned `character.id` and an `out` path; read the file and delete it.
- A roll command that shows several characters at once can send all its cards together; raise `--render-queue` above the largest burst.
- If the worker exits, fail the pending requests and start a new one on the next call.
- Close `stdin` on shutdown: the worker finishes the requests in flight and exits.

---

## Output Reference

### `roll` Fields

| Field | Type | Description |
| :--- | :--- | :--- |
| `status` | `string` | `SUCCESS`, `OUT_OF_ROLLS` or `POOL_EMPTY` |
| `character` | `object` | The rolled character: `id`, `name_full`, `name_native`, `gender`, `favourites`, `bot_likes`, `rarity`, `main_media`, `image_large`, `lumas` (its value) |
| `drop_id` | `string` | Id to pass to `claim` and `luma_react`; absent when no drop was created |
| `expires_at`, `snipe_protection_at` | `int` | Epoch ms when the drop expires, and until when only the roller can claim it |
| `luma_value` | `int` | Lumas of the drop's luma reaction |
| `rolls_left`, `next_roll_reset` | `int` | Rolls the player still has, and when they refill (epoch ms) |
| `is_wished` | `bool` | Someone in the group has the character on their wishlist |
| `is_auto_key` | `bool` | The roller already owns the character: a key was added instead of a drop |

### `card` Fields

| Field | Type | Description |
| :--- | :--- | :--- |
| `path` | `string` | The file written |
| `format` | `string` | `mp4`, `webp`, `gif`, `png` or `rgba` |
| `bytes` | `int` | Size of the file |
| `width`, `height` | `int` | 260 × 380 |
| `frames`, `fps`, `duration_ms` | `int` | 45 frames at 15 fps (3000 ms); 1 frame for `png` |
| `fonts` | `string` | Which fonts were available: embedded, the pack (with its version) and the system fallback |
| `elapsed_ms` | `int` | Render and encode time |

### Worker `ping` Fields

| Field | Type | Description |
| :--- | :--- | :--- |
| `pong` | `bool` | Always `true` |
| `cards_rendering`, `cards_queued` | `int` | Cards being rendered and waiting for a slot |
| `last_expire` | `object \| null` | Last drop expiry: `at`, `drops_expired`, `luma_drops_expired`, `error` |

---

## Documentation

| Document | Scope |
| :--- | :--- |
| [![Architecture and Protocol](https://img.shields.io/badge/Architecture_and_Protocol-1e1e2e?style=flat-square&logo=readthedocs&logoColor=89b4fa)](docs/ARCHITECTURE.md) | Package layout, database, engine, worker protocol, card rendering, `.pak` format |
| [![Error Codes](https://img.shields.io/badge/Error_Codes-1e1e2e?style=flat-square&logo=data:image/svg%2bxml;base64,PHN2ZyB4bWxucz0iaHR0cDovL3d3dy53My5vcmcvMjAwMC9zdmciIHdpZHRoPSIyNCIgaGVpZ2h0PSIyNCIgdmlld0JveD0iMCAwIDI0IDI0IiBmaWxsPSJub25lIiBzdHJva2U9IiNmMzhiYTgiIHN0cm9rZS13aWR0aD0iMiIgc3Ryb2tlLWxpbmVjYXA9InJvdW5kIiBzdHJva2UtbGluZWpvaW49InJvdW5kIj48cGF0aCBkPSJNMjIgMTdhMiAyIDAgMCAxLTIgMkg2LjgyOGEyIDIgMCAwIDAtMS40MTQuNTg2bC0yLjIwMiAyLjIwMkEuNzEuNzEgMCAwIDEgMiAyMS4yODZWNWEyIDIgMCAwIDEgMi0yaDE2YTIgMiAwIDAgMSAyIDJ6Ii8+PHBhdGggZD0iTTEyIDE1aC4wMSIvPjxwYXRoIGQ9Ik0xMiA3djQiLz48L3N2Zz4=)](docs/ERROR_CODES.md) | Every error and warning code, its cause, and what to check |
| [![Changelog](https://img.shields.io/badge/Changelog-1e1e2e?style=flat-square&logo=readthedocs&logoColor=94e2d5)](CHANGELOG.md) | Release notes |

## Contributing

1. Run `gofmt -w .` and `go vet ./...`.
2. Run the tests with the race detector: `go test -race ./...`. The mp4 and webp tests need `ffmpeg` and are skipped without it.
3. Installer tests: `scripts/test_install.sh` tests `install.sh` offline against stubbed `curl` and `uname`.
4. The font subsets in `internal/card/fonts` and `assets/pak` are generated by `scripts/subset_fonts.py` (needs `fontTools`).
5. Open an issue or pull request describing the change and its test coverage.

## License

MIT, see [LICENSE](LICENSE). The fonts embedded in the binary and inside `hoshie-fonts.pak` are subsets of Noto and Liberation Sans under the SIL Open Font License 1.1; their license files travel with them (`hoshie pak inspect hoshie-fonts.pak`).
