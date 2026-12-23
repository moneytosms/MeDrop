# Delivery plans

Status record for the work waves. Specs are the source of truth for scope.

- Wave 1: merged on `main` (core SQLite store + keychain identity + `/v1/config`, sync `.gitignore`/delete/metadata, desktop sync/diagnostics/clipboard/history, Android camera QR/config/staged cleanup/Quick Settings/NSD/boot opt-in).
- Wave 2: partially landed. Manual clipboard offers and history, one-time pairing, and temporary browser sharing are available in the paths listed below. There is no provenance-safe installed automatic clipboard watcher.
- Wave 3: partially landed. CLI and terminal support covers daemon, configuration, pairing, transfers, and explicit sync controls. A terminal dry-run is a preview, not a promise that a later write would apply the same plan.

## Evidence and remaining boundaries

Use the linked specs for acceptance, not the number of merged PRs. See
[test evidence](../TEST-EVIDENCE.md) for the distinction between automated
checks, local runtime tests, and physical-device verification.

- Android private pairing cards can be pasted or scanned locally into a draft.
  Inspection, connection, and trust remain separate. The CLI can inspect
  pasted card text offline and export a private offer to a new QR image;
  neither operation connects to a peer or changes trust.
- The desktop can preview literal text or review a verified PNG's size and
  dimensions. Pulling consumes the one-time offer, and the normal clipboard
  history settings apply. A separate native Save exports to a new file without
  replacing an existing one. Installed native dialogs are not verified by mock
  WebView and paired Linux daemon tests.
- Android can explicitly offer a locally selected PNG to a reviewed trusted
  peer. It can also preview a PNG or bounded literal text from a pinned peer
  and export a PNG through a separate system picker. Hosted APK and host tests
  do not verify the installed picker, camera, or rotation. The earlier optional
  hosted native run stopped before the emulator booted.
- The CLI and terminal UI can check and explicitly accept literal text or
  decline an exact pinned clipboard offer. A stale confirmation cannot consume
  a replacement, and reviewed actions never fall back to legacy pull. The TUI
  shows a bounded escaped preview only on request. Both terminal interfaces
  support a separate reviewed copy of the checked offer to a Linux Wayland
  writer after explicit confirmation. Unavailable writer preflight does not
  consume the offer; an unconfirmed write after acceptance does not permit
  replay. Hosted synthetic writer tests do not prove an installed clipboard.
- Browser sharing shows the deadline when known and keeps native links and
  forms usable without JavaScript. All upload responses other than the active
  GET form use `no-referrer`. The active form uses `same-origin` to preserve
  a valid native submission Origin; the receiver still rejects invalid or
  cross-origin Origin headers and enforces its size limits.
- Reviewed clipboard resume rechecks the saved peer and fingerprint and only
  changes the saved pause preference. The internal synthetic policy now checks
  metadata, known origin, revision and current consent before accessing a
  bounded payload, and rechecks consent before dispatch. These tests do not
  establish installed OS provenance; portable automatic capture stays
  unavailable without a trustworthy source. Legacy opt-in desktop foreground
  forwarding is not that watcher. The terminal policy view supports narrow
  viewport scrolling and prevents an unseen resume confirmation.
- Terminal receiving grants are scoped. Creating a paused watch does not
  synchronize anything until a separate resume. Local Linux terminal tests do
  not verify cross-device LAN or VPN behavior.
- The CLI and terminal UI can check whether one destination name is absent
  under a pinned grant. The result is a point-in-time observation, not permission
  to write. A separate reviewed create on supported Linux devices freezes one
  file up to 16 MiB and reviews the fingerprint, grant revision, name, size,
  and digest before confirmation. It creates only a new root-level filename
  and does not apply a bulk dry-run, replace, or delete files. Android, macOS,
  and Windows are not supported by this create path.
- Reviewed Linux batches create two to eight new root-level files, up to 16 MiB
  total. They stop on the first unconfirmed result and distinguish confirmed
  files, the uncertain file, and files not attempted. Batch create is not
  atomic and cannot roll back or replay. Explicit dismissal of an idle
  reviewed batch releases the exact local reservation and attempts a bounded
  pinned peer release; an unreachable or older peer expires normally. It
  cannot interrupt an active item, undo files, or confirm remote release.
  Generic reviewed replacement of an existing file under concurrent external
  writers is not available.
- When available, the Result ID can confirm an earlier creation even after a
  lost reply or receiver restart. Lookup is read-only. A missing, expired, or
  unavailable receipt means the outcome is unknown, not that the file did not
  arrive. Neither wave is a release claim.

## Strict acceptance snapshot (Dec 22, 2026)

Count complete checklist rows equally, not PRs, lines of code, elapsed work
or release readiness. The checklists below are templates, not completed
checkboxes.

| Wave | Fully met rows | Status |
| --- | ---: | --- |
| 2 | 24 of 30 (80%) | Optional native automatic capture, installed pairing and the literal all-response referrer requirement remain open. |
| 3 | 13 of 15 (87%) | Full terminal parity and holistic mode/resize/error verification remain open, including the limits on reviewed sync Apply. |

Wave 2's three automatic-capture rows have synthetic policy evidence only;
real source-app provenance is not proven by clipboard sequence counters or
foreground-app guesses. The two desktop camera rows have production-browser
QR and synthetic camera coverage, but installed Wails permission/track
lifecycle acceptance is separate. The active upload form's header exception
is deliberate: removing it breaks the strict native POST Origin check.
Wave 3 supports bounded reviewed create-only files/batches; ordinary shared
folders with uncooperative external writers do not provide an atomic
compare-and-replace contract. Do not substitute an unchecked replacement
or disable a safety guard to complete a row.

Physical phone, installed native picker/camera/clipboard and independent
LAN/VPN acceptance are separate from the cloud-verified coding batch.

## Wave 2 specs

- [wave2-clipboard.md](wave2-clipboard.md) — rich clipboard formats, opt-in auto sync, loop/duplicate/sensitivity control, disabled-by-default history.
- [wave2-pairing.md](wave2-pairing.md) — one-time pairing codes, QR pairing display and scan for desktop, core pairing protocol.
- [wave2-browser.md](wave2-browser.md) — browser sharing of text and URLs, cross-device receive UX.

## Wave 3 spec

- [wave3-cli-tui.md](wave3-cli-tui.md) — CLI/TUI parity for config, trust, networks, transfers, receive, clip, pair, sync, share, doctor, completion, TUI panels.

## Future performance experiments

- [transfer-performance-protocol.md](transfer-performance-protocol.md) — measured
  next steps for authenticated transport reuse, HTTP/2, bounded manifests,
  adaptive streaming/compression, route diagnostics and optional QUIC. These
  are implementation proposals, not shipped capabilities.

## Wave 2 verification checklist

Use this list to check a finished Wave 2 PR. The linked specs give the exact contract and limits.

### Clipboard (`wave2-clipboard.md`)

- [ ] Backward-compatible clipboard offers cover plain text, HTML, URLs, image payloads and file references, each with bounded size and digest.
- [ ] Malformed, oversized or invalid payloads are rejected on both the control API and the peer wire.
- [ ] Offers stay one-time and explicit. Auto sync is off by default.
- [ ] `GET/POST /v1/config` exposes clipboard fields. Nested partial updates validate and clamp them, and reject invalid input with 400 and no partial change.
- [ ] Auto sync runs only when enabled and not paused, uses injectable OS adapters, and reports tool-missing as unavailable.
- [ ] Loop echo, duplicates, rapid changes and excluded apps/sensitive content are suppressed.
- [ ] Auto sync never sends to untrusted or revoked peers. Policy and target selection are documented.
- [ ] `POST /v1/clipboard/auto` supports pause, resume and status.
- [ ] History is off by default. When enabled it is bounded by count, TTL and payload, and survives restart.
- [ ] `GET /v1/clipboard/history`, `DELETE /v1/clipboard/history` and `DELETE /v1/clipboard/history/<id>` work on loopback with auth.
- [ ] Sensitive-looking entries are excluded from history. Content is not logged.
- [ ] Race tests pass: `go test -race ./internal/core/... ./internal/clipboard/...`.

### Pairing (`wave2-pairing.md`)

- [ ] A daemon can create a one-time pairing offer with a short unambiguous code, TTL, cancel, and rate limit.
- [ ] Claim is atomic, constant-time, single-use and expires. Full codes are not logged.
- [ ] A matching code never grants trust. Trust still needs explicit `POST /v1/peers` with the full fingerprint.
- [ ] Pair card v1 stays compatible. Any v2/extension fields parse safely and old parsers do not trust them.
- [ ] Desktop can show a pairing QR, code and expiry, and enter a card by text, PNG image or live camera.
- [ ] Camera permission failure falls back to image or text input. Camera tracks stop on unmount.
- [ ] QR decoding is local, with no network or telemetry, and the dependency license is recorded.
- [ ] Tests cover expiry, concurrent claim, invalid codes, no auto-trust and paircard round-trip/fuzz.
- [ ] `go vet ./...`, `go test ./...`, `go test -race ./internal/paircard/... ./internal/core/...` and desktop tests pass.

### Browser (`wave2-browser.md`)

- [ ] Browser sharing can expose text and URLs, with files when present. Existing file behavior stays intact.
- [ ] Text and URLs are escaped safely. URL schemes are allowlisted. No script or data injection.
- [ ] Payload sizes are bounded. Existing 64 MiB upload cap and token TTL stay in place.
- [ ] Headers include `nosniff`, CSP, `no-store` and `no-referrer`.
- [ ] Pages work at 360px width, show expiry clearly, and keep a no-JS fallback.
- [ ] Expired or invalid tokens give clear, non-leaky errors. Existing token checks are not weakened.
- [ ] HTTPS QR export and the download-attempt cap still work.
- [ ] Tests cover XSS vectors, scheme rejection, size limits, headers, token expiry, upload/download and concurrency.
- [ ] `go test -race ./internal/browser/...` passes.

## Wave 3 verification checklist

### CLI/TUI (`wave3-cli-tui.md`)

- [ ] `daemon start|stop|status` works safely and binds loopback unless told otherwise.
- [ ] `config show|get|set` maps to `/v1/config`, supports partial updates and surfaces validation errors.
- [ ] `trust` covers list, revoke, favorite/unfavorite and groups without changing trust rules.
- [ ] `networks` reports daemon, interfaces, discovery hints and peer endpoints.
- [ ] `transfers` lists and controls queue/inbox items. `history` covers clipboard history and handles the disabled state.
- [ ] `receive` handles inbox and clipboard offers. It only writes the OS clipboard on explicit user action.
- [ ] `clip` covers rich formats, auto sync status/pause/resume and history.
- [ ] `pair` covers QR/code flows and keeps manual pairing. It never auto-trusts a scanned card.
- [ ] `sync` wires `--gitignore`, `--delete`, `--preserve-times`, `--preserve-permissions` and `--allow-delete`.
- [ ] `share` wires `--text` and `--url` while keeping single-file behavior.
- [ ] `doctor` stays JSON-compatible and reports clipboard tools, sync delete support and config validity.
- [ ] `completion` includes new commands and flags. Help and usage text are updated.
- [ ] TUI has device search plus networks, sync, clipboard, settings and queue/history panels with clear keys and help.
- [ ] TUI tests cover each new mode, resize, daemon errors and escaping of untrusted labels.
- [ ] `go vet ./...`, `go test ./...` and `go test -race ./cmd/share/... ./internal/tui/... ./internal/client/...` pass.
