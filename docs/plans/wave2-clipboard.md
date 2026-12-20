# Task: Rich clipboard formats, opt-in auto clipboard sync, loop/duplicate/sensitivity control, disabled-by-default history

## Context
You are an OpenCode worker on the medrop ("Device Share") repo at the branch/worktree given to you. Read `AGENTS.md` (or the repo copy in your worktree), `SPEC.md` clipboard sections, `SECURITY.md`, and the ACTUAL existing code first: `internal/core/clipboard_offer.go`, `internal/core/core.go` (send/receive handling for `text`/`url`/`clipboard` kinds and control routes), `cmd/share/main.go` `clip`/`text`/`url` handlers, `apps/desktop/backend.go` + `frontend/src/main.tsx` clipboard UI, and existing tests. Documentation may lag the code — verify everything. Other workers may work in other areas; stay inside your ownership list.

## Ownership (only edit these)
- `internal/core/clipboard_offer.go`, new `internal/core/clipboard*.go`, new tests `internal/core/clipboard*_test.go`
- New package `internal/clipboard/**` (capture/parse/classify/sanitize/history logic, OS clipboard adapters behind interfaces)
- `internal/core/core.go` (ONLY: minimal additions for new `/v1/clipboard/...` and clipboard config routes and initialization/shutdown hooks; avoid restructuring unrelated code)
- `internal/core/store*.go` / `config*.go` ONLY if strictly required to add clipboard config fields or persistence after reading the post-merge implementation; prefer keeping clipboard storage/history in its own table or JSON in the store with a clean additive API.
- `cmd/share/clip*.go` (new files; do NOT edit `cmd/share/main.go` — the coordinator wires CLI in the next wave; keep existing helpers/packages compatible)
- `docs/DEPENDENCIES.md` (if adding a vetted dependency; prefer no new dependency for OS clipboard if command adapters suffice, but if you add one it must be cross-platform safe and permissive-licensed; no telemetry/cloud).
Do NOT edit `internal/syncplan/**`, `internal/paircard/**`, `internal/browser/**`, `internal/tui/**`, `apps/**`, `mobile/**`, `cmd/share/main.go`, or root docs other than `docs/DEPENDENCIES.md`. If desktop/mobile UI changes are needed, document exact API contract in your report for a later wave.

## Requirements (verify current gaps first)
1. **Rich clipboard formats**:
   - Extend the clipboard offer/send model (backward compatible with existing plain-text offers) to support at least: plain text, HTML (with strict sanitization or at least bounded/safe metadata handling — never render unsanitized HTML in UI; treat as untrusted data), URLs (validated http/https/mailto? bounded, canonicalized enough for display), image/screenshot payloads (bounded max payload, e.g. configured max ≤ a few MiB, explicit accept/download flow), and file references (paths/metadata only; never auto-open or auto-execute; receiver must explicitly request/save with safe confinement; no automatic file read/exfiltration by default).
   - Keep all current limits/defaults safe: existing text 64 KiB offer limit remains for offers unless config explicitly raises within hard cap; validate UTF-8, no control/bidi tricks beyond existing checks; reject malformed payloads. Enforce hard max payload limits both on control API and peer wire protocol (body size limits, streaming bounded reads).
   - One-time, explicit acceptance semantics remain: offers are never persisted or auto-read from OS clipboard by the daemon unless the user explicitly enables auto-sync (see 2). Offers carry kind/format/size/digest, expire (existing lease), can be cancelled, stale-safe.
   - Tests for each format (text, html, url, image bytes, file refs), size/boundary/invalid inputs, cross-peer wire behavior with real loopback daemons (client TLS, paired peers), and backward compatibility with old text-only clients (old clients ignore unknown fields / new daemon handles old payloads).
2. **Opt-in auto clipboard sync** (default OFF; exploit-safe):
   - Config additions under `/v1/config` (merge into existing config shape from the core worker; preserve unknown/other fields):
     ```json
     "clipboard": {
       "auto_sync": false,
       "sync_images": false,
       "sync_html": false,
       "sync_file_refs": false,
       "max_payload_bytes": 65536,
       "history_enabled": false,
       "history_limit": 20,
       "history_ttl_seconds": 86400,
       "excluded_apps": [],
       "paused": false
     }
     ```
     `GET /v1/config` returns the effective values; `POST /v1/config` accepts partial nested updates with validation (clamp/validate max payload within hard cap e.g. ≤ 8 MiB; history_limit bounded ≤ 200; TTL bounded; booleans; excluded_apps strings bounded). Invalid values → 400, no partial mutation. Preserve existing routes/behavior.
   - Auto sync engine (daemon-side or package invoked by daemon): only when `auto_sync` true and not `paused`, monitor OS clipboard through an injectable clipboard adapter (command-based adapters for macOS pbpaste/osascript, Linux wl-paste/xclip, Windows PowerShell; tests MUST use fake adapter and never touch the real user clipboard). Poll interval sensible (e.g. 500–1000ms, bounded); no shell expansion; strict timeouts; handle tool missing as "unavailable" status without crashing.
   - Loop suppression: never re-send content received via clipboard sync (track recently applied/applied-from-peer digests + source markers, self-write guard); duplicate suppression: ignore consecutive identical content (digest history), coalesce rapid changes; track per-peer last sync and suppress echoes. Sensitive/password-manager exclusion: honor `excluded_apps` (where OS provides source app/process info; otherwise document best-effort detection), detect and skip password/secret-like content heuristics only as defense-in-depth (do not claim DLP), explicit opt-out; never persist secrets in logs/history when history disabled; pause/resume control API `POST /v1/clipboard/auto` (e.g. `{action:"pause"|"resume"|"status"}` or similar documented contract) returning status; respects revoked peers; when no peer configured or only explicit target? Design must keep explicit user control and no broadcast to all peers by default — document exact policy (e.g. auto-sync to explicitly selected/favorited peers only or requires `cliptarget` selection; never silently send to untrusted peers; verifies trust/pin).
   - Max payload: truncate/skip per policy, never exceed configured/hard cap; report skip reason in status/metrics.
   - Tests: loop echo suppression across two daemons/fake transports, duplicate suppression, pause/resume, max payload, excluded apps, images gated by `sync_images`, history disabled does not store, revoked peer not sent, race tests with fake adapter.
3. **Configurable clipboard history (disabled by default)**:
   - Only stored when `history_enabled` true. Bounded by count + TTL + payload max; stored via the SQLite store (or its own encrypted-at-rest? plain SQLite with 0600 file acceptable, clearly documented; no logging of contents). Never auto-store when disabled. Provide control API:
     - `GET /v1/clipboard/history` → list entries (id, kind, preview/text bounded, size, digest, timestamp, source/peer, pinned? etc.), `DELETE /v1/clipboard/history` (clear), `DELETE /v1/clipboard/history/<id>` (single delete) — all local loopback authenticated.
     - entries for sensitive-looking content excluded from history; images stored as blobs bounded.
   - Tests: disabled default, enable + persist across daemon restart, clear/delete, TTL/limit eviction, payload bounds, no history for skipped sensitive/duplicate noise, concurrency/race.
4. **CLI/other surface support hooks**: add functions/types in a new file (e.g. `cmd/share/clipboard_extra.go`) that the coordinator can call later? Better: implement `internal/client` helper methods (if useful) and document exact CLI/desktop endpoints. Do NOT edit `cmd/share/main.go`.
5. **Verify**: `go vet ./...`, `go test ./...`, `go test -race ./internal/core/... ./internal/clipboard/...`, plus targeted tests. Fix failures caused by your changes. Commit on the current branch. Do not push/fetch.

## Deliverable / final report
Report: files changed, exact config/API/wire contract (routes, JSON shapes, status codes, defaults/limits), auto-sync policy and threat considerations, test commands + results, new deps/licenses, and CLI/desktop wiring notes (exact functions/routes).
