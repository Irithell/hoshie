# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.1.0] - 2026-12-06

### Added

- Game engine with 44 operations (`hoshie exec`): roll, claim, luma reactions, daily, harem, favorites, custom images and aliases, wishlist, likes, divorce, gifts and trades, shop and forge, group settings, series disable and anti-disable, roll limits, timer resets, user clean and restore, `thanos`, `bites_the_dust`, stats and searches.
- Every write is one transaction, so concurrent requests can never pass the roll limit, a cooldown or a balance.
- `hoshie worker`: JSON Lines service over `stdin`/`stdout` with parallel game operations, a separate render queue (`ERR_QUEUE_FULL` when full), periodic drop expiry, per-request timeouts and graceful shutdown.
- `hoshie card`: animated character cards (260×380, 3 s, 15 fps) as mp4, webp, gif, png or raw rgba, from flags, JSON or the catalog (`--character`).
- Font fallback per character: embedded Latin fonts, `hoshie-fonts.pak` (Noto Serif JP subset, SIL OFL 1.1) and system fonts.
- Catalog tools: `catalog export` and `import` packs, `catalog template` and `add` for custom characters, `catalog stats` and `catalog check-images`.
- `hoshie db check`, `backup`, `init` and `migrate` (upgrades a database from an earlier version after a backup, in one transaction), `hoshie pak inspect` and `build`, `hoshie doctor` and `hoshie version`.
- `install.sh` and `hoshie update`, both verifying `checksums.sha256` before installing anything.
- Downloads work on Android/Termux: DNS fallback (`HOSHIE_DNS`, `$PREFIX/etc/resolv.conf`, public servers) when `/etc/resolv.conf` is missing, IPv4 first, and one retry with the CA bundle files when the system roots are not found.
- Release binaries for linux-amd64, linux-arm64, android-arm64 (Termux), windows-amd64 and darwin-arm64, plus `hoshie-fonts.pak` and `install.sh`.
- Standardized error catalog (`ERR_*`, `WARN_*`) and documentation (`README.md`, `ARCHITECTURE.md`, `ERROR_CODES.md`).

[Unreleased]: https://github.com/Irithell/hoshie/compare/v0.1.0...HEAD
[0.1.0]: https://github.com/Irithell/hoshie/releases/tag/v0.1.0
