# Delivery plans

Status record for the work waves. Specs are the source of truth for scope.

- Wave 1: merged on `main` (core SQLite store + keychain identity + `/v1/config`, sync `.gitignore`/delete/metadata, desktop sync/diagnostics/clipboard/history, Android camera QR/config/staged cleanup/Quick Settings/NSD/boot opt-in).
- Wave 2: partially landed. Manual clipboard offers and history, one-time pairing, and temporary browser sharing are available in the paths listed below. There is no provenance-safe installed automatic clipboard watcher.
- Wave 3: partially landed. CLI and terminal support covers daemon, configuration, pairing, transfers, and explicit sync controls. A terminal dry-run is a preview, not a promise that a later write would apply the same plan.

## Evidence and remaining boundaries

Use the linked specs for acceptance, not the number of merged PRs. The rows below don't distinguish source, hosted builds, local runtime checks, and physical-device runs on their own. See [test evidence](../TEST-EVIDENCE.md) for that distinction.

- An Android private pairing card can be pasted or read locally by the camera. Both inputs only fill a draft; inspection, connection, and the manual trust decision are separate. Hosted checks built and verified its debug APK; that does not prove a pairing session on a phone or a physical camera scan.
- The desktop can preview supported text offers, show saved local history on request, and use native selection plus confirmation for one-time file requests. Mocked WebView tests and paired Linux daemon tests are not tests of the installed native dialogs on every OS.
- Terminal receiving grants are scoped and create-only, watch removal is explicit, and creating a paused watch does not synchronize anything until a separate resume. Disposable paired Linux PTY checks are not cross-device LAN/VPN evidence.
- Terminal clipboard pulls consume a one-time offer from the explicitly selected paired fingerprint. They can show a short escaped preview only after another deliberate reveal and do not write to the system clipboard. Local history can be enabled or disabled independently.
- Browser file and upload pages show a real session deadline when one is known and keep their no-JavaScript links and form. The upload page deliberately uses a same-origin referrer policy rather than cross-origin referrers because a stricter policy can make the browser send a null Origin. The receiver continues to check the real permitted origin on submission.
- Android can preview a one-time PNG or bounded literal text from a pinned peer. Saving a PNG is a separate system document-picker action. An APK build and host tests are not proof of the picker, rotation, or device behavior. The disposable emulator PNG driver and optional hosted native-launch check have not run on Android.
- Native automatic clipboard capture must remain unavailable wherever a trustworthy source cannot be confirmed. Desktop’s legacy, explicitly started foreground text forwarding is not a provenance-safe Wave 2 watcher. Manual sharing and the disabled-by-default local history are separate from native watching.
- The CLI and terminal UI can check whether one destination name is absent under a pinned grant. This is a point-in-time metadata check, not permission to write.
- A separate reviewed create is available on supported Linux devices. It freezes one file up to 16 MiB, shows the full recipient fingerprint, grant revision, name, size and digest, and requires a distinct confirmation. It creates only a new root-level filename; it does not apply a bulk dry-run, replace existing files, or delete anything. Android, macOS and Windows are not supported by this create path.
- The Linux CLI and terminal UI also review batches of two to eight new
  root-level files, up to 16 MiB total. The review freezes the approved bytes,
  then creates files in order without replacing existing names. It stops at
  the first unconfirmed result and distinguishes confirmed files, the
  uncertain file, and files not attempted. It does not roll back or replay.
- When available, the Result ID can confirm an earlier creation even after a lost reply or receiver restart. Lookup is read-only. A missing, expired or unavailable receipt means the outcome is unknown, not that the file did not arrive. Neither wave is a release claim.

## Wave 2 specs

- [wave2-clipboard.md](wave2-clipboard.md) — rich clipboard formats, opt-in auto sync, loop/duplicate/sensitivity control, disabled-by-default history.
- [wave2-pairing.md](wave2-pairing.md) — one-time pairing codes, QR pairing display and scan for desktop, core pairing protocol.
- [wave2-browser.md](wave2-browser.md) — browser sharing of text and URLs, cross-device receive UX.

## Wave 3 spec

- [wave3-cli-tui.md](wave3-cli-tui.md) — CLI/TUI parity for config, trust, networks, transfers, receive, clip, pair, sync, share, doctor, completion, TUI panels.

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
