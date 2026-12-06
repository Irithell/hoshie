<h1 align="center">Error Codes</h1>

<p align="center">
  <a href="../README.md"><img src="https://img.shields.io/badge/README-1e1e2e?style=flat-square&logo=github&logoColor=cdd6f4" alt="README" /></a>
  <a href="ARCHITECTURE.md"><img src="https://img.shields.io/badge/Architecture-1e1e2e?style=flat-square&logo=readthedocs&logoColor=89b4fa" alt="Architecture" /></a>
  <a href="ERROR_CODES.md"><img src="https://img.shields.io/badge/Error_Codes-f38ba8?style=flat-square&logo=data:image/svg%2bxml;base64,PHN2ZyB4bWxucz0iaHR0cDovL3d3dy53My5vcmcvMjAwMC9zdmciIHdpZHRoPSIyNCIgaGVpZ2h0PSIyNCIgdmlld0JveD0iMCAwIDI0IDI0IiBmaWxsPSJub25lIiBzdHJva2U9IiNmMzhiYTgiIHN0cm9rZS13aWR0aD0iMiIgc3Ryb2tlLWxpbmVjYXA9InJvdW5kIiBzdHJva2UtbGluZWpvaW49InJvdW5kIj48cGF0aCBkPSJNMjIgMTdhMiAyIDAgMCAxLTIgMkg2LjgyOGEyIDIgMCAwIDAtMS40MTQuNTg2bC0yLjIwMiAyLjIwMkEuNzEuNzEgMCAwIDEgMiAyMS4yODZWNWEyIDIgMCAwIDEgMi0yaDE2YTIgMiAwIDAgMSAyIDJ6Ii8+PHBhdGggZD0iTTEyIDE1aC4wMSIvPjxwYXRoIGQ9Ik0xMiA3djQiLz48L3N2Zz4=" alt="Error Codes" /></a>
</p>

---

Every failure is reported as a JSON object with `ok: false` and an `error` object that has a `code` and a `message`. The `message` always starts with the code, followed by details.

```json
{
  "ok": false,
  "error": {
    "code": "ERR_INVALID_INPUT",
    "message": "ERR_INVALID_INPUT: character 1 is not in the database"
  }
}
```

In CLI mode an error makes the process exit with status 1. In worker mode the failing request receives a response with `ok: false`, the same `error` object, and its `id`; the worker keeps running. See [Worker Protocol](ARCHITECTURE.md#worker-protocol).

---

## Table of Contents

<div align="center">

[![Error Code Reference](https://img.shields.io/badge/Error_Code_Reference-1e1e2e?style=for-the-badge&labelColor=f38ba8&color=181825)](#error-code-reference)
[![Warnings](https://img.shields.io/badge/Warnings-1e1e2e?style=for-the-badge&labelColor=f9e2af&color=181825)](#warnings)
[![Game Statuses Are Not Errors](https://img.shields.io/badge/Game_Statuses_Are_Not_Errors-1e1e2e?style=for-the-badge&labelColor=89b4fa&color=181825)](#game-statuses-are-not-errors)

</div>

---

## Error Code Reference

| Code | Category | Cause | What to Check |
| :--- | :--- | :--- | :--- |
| `ERR_INVALID_CONFIG` | Configuration | A flag or `HOSHIE_*` value is invalid, `--font-pak` points to a missing file, or no database was given | Compare the values passed through flags and environment variables with the Configuration table in the [README](../README.md#configuration). Commands that use the database need `--db` or `HOSHIE_DB_PATH`. |
| `ERR_INVALID_REQUEST` | Input | Unknown command, flag or subcommand; missing `--out`; extra argument; invalid JSON or an unknown field in the input of an operation; `db init` on an existing file. Also the code of any unexpected error | Check the command against `hoshie help`, and the JSON fields against the operations table in the [README](../README.md#game-operations-exec). Field names are `snake_case`. |
| `ERR_INVALID_INPUT` | Input | A value is outside its rule: empty id, negative amount, unknown mode or sort key, card field out of range, character not in the database, worker line over `--max-line-bytes`, invalid catalog pack | The message names the field and the rule. For packs, export them again with `hoshie catalog export`. |
| `ERR_UNKNOWN_OP` | Input | The operation does not exist (`exec` or `worker`) | List the operations with `hoshie exec --list`. Worker-only operations are `card`, `ping` and `version`. |
| `ERR_UNSUPPORTED_FORMAT` | Input | `--format` is not one of `mp4`, `webp`, `gif`, `png`, `rgba` | Use one of the listed formats; `hoshie doctor` shows which ones work on this machine. |
| `ERR_AVATAR_UNAVAILABLE` | Input | The avatar file does not exist, the server answered a status other than 200, or the network failed | Open the URL or path yourself. On Termux, see the DNS and CA notes in [Install](../README.md#quick-install). |
| `ERR_AVATAR_INVALID` | Input | The avatar is not a PNG, JPEG, GIF or WebP image, or is larger than `--max-avatar-bytes` or 2048×2048 | Convert or resize the image, or raise `--max-avatar-bytes`. |
| `ERR_STORE_IO` | Storage | The database does not exist or cannot be read or written, the disk failed, or a backup target already exists | Check the path, its permissions and free space. `exec` and `worker` never create a database: use `hoshie db init`. |
| `ERR_STORE_INCOMPATIBLE` | Storage | The file is not a hoshie database, its schema is newer than the binary, or it is from an earlier version | For an earlier version, run `hoshie db migrate` (it writes a backup first). For a newer schema, update hoshie. |
| `ERR_STORE_LOCKED` | Storage | Another process kept the database busy for more than 5 s | Look for a long `catalog import` or another tool holding a write transaction; retry. |
| `ERR_QUEUE_FULL` | Processing | The worker already has `--render-concurrency` cards rendering and `--render-queue` waiting | Retry later, or raise `--render-queue` above the largest burst of cards the bot sends. |
| `ERR_SHUTTING_DOWN` | Processing | The worker received `SIGINT` or `SIGTERM` before the request ran, or the request passed `--shutdown-timeout-ms` | Resend the request to a running worker. |
| `ERR_PROCESS_TIMEOUT` | Processing | The avatar download, `ffmpeg`, an `exec` operation or a worker request took longer than allowed | Raise `--timeout-ms` or `--avatar-timeout-ms` (0 disables them), or check why the server or disk is slow. |
| `ERR_ENCODE_FAILED` | Processing | The encoder failed | Run `hoshie doctor`; the message carries the encoder's output. |
| `ERR_OUTPUT_IO` | Processing | The output file could not be written | Check that the directory of `--out` exists and is writable. |
| `ERR_DEPENDENCY_MISSING` | Environment | `ffmpeg` was not found, or it lacks the encoder of the format (`libx264` for mp4, `libwebp_anim` for webp) | Install `ffmpeg` (see [Install](../README.md#prerequisites)) or set `--ffmpeg`; gif and png need no `ffmpeg`. |
| `ERR_PAK_INVALID` | Environment | The `.pak` is corrupted, of a newer format, or holds a font that cannot be read | Download `hoshie-fonts.pak` again, or update hoshie when the format is newer. `hoshie pak inspect` shows what is wrong. |
| `ERR_FONTS_INVALID` | Environment | A font given to `hoshie pak build` cannot be read | Check the file is an OpenType or TrueType font (or collection). |
| `ERR_UPDATE_FAILED` | Environment | `hoshie update` could not download or verify the release (network, HTTP status, checksum mismatch, unknown platform), or could not replace the installed files | The installed version is kept. Retry; on Termux see the DNS and CA notes in [Install](../README.md#quick-install). |

## Warnings

Warnings come in `warnings` next to `ok: true`; the command still succeeded.

| Code | Cause | What to Check |
| :--- | :--- | :--- |
| `WARN_NATIVE_OMITTED` | No font covers the native name, so the line was left out of the card | Install `hoshie-fonts.pak` next to the binary, or a system font for that script. |
| `WARN_GLYPHS_MISSING` | Some characters of the name, series or favourites have no font and were skipped; the message lists them | Same as above. |
| `WARN_POSSIBLE_DUPLICATE` | `catalog add`: the new character has the name and main series of an existing one | Check whether the character already exists before keeping both. |

## Game Statuses Are Not Errors

Results of the game itself, such as `OUT_OF_ROLLS`, `ON_COOLDOWN`, `ALREADY_OWNED_IN_GROUP` or `INSUFFICIENT_FUNDS`, come in `data.status` with `ok: true`. The operations table in the [README](../README.md#game-operations-exec) lists the statuses of each operation. `ok: false` always means a misuse or a system failure.
