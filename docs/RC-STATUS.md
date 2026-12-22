# V1 combined validation: sixth candidate

This is a testable integration candidate, not a stable release or a claim
that every requirement in [SPEC.md](../SPEC.md) is complete. The sixth
candidate's product changes were integrated as focused reviewed PRs into
`main`, retaining newer main validation and safety protections rather than
replacing main with the historical candidate tree.

## Exact source and verification

- Tested main: `bb73b045644b83a214789124989f7c71fe016213`, tree `9fd56df6dc27f84f720c0ce7a5821a856505f5e8`.
- Hosted [Core checks](https://github.com/moneytosms/MeDrop/actions/runs/51115500439)
  and [Android debug APK checks](https://github.com/moneytosms/MeDrop/actions/runs/51114224321):
  all six Core jobs passed on the tested main revision. The Android debug APK job passed on exact product main `3ea2e9dbb3dd0085b3ceb50d015581781a84cb03`; the only intervening files are seven `tests/rc/` fixtures, outside the Android workflow inputs.
- Exact-main host checks: Go 1.26.12 Linux amd64, `go vet ./...` and `go test ./...` passed (core 46.225 s, TUI 6.408 s, Android Go bindings 9.453 s). Full race tests for `./cmd/share`, `./internal/tui`, `./internal/client`, `./mobile/bindings` passed (8.442 s, 13.823 s, 3.265 s, 32.000 s respectively).
- Exact-main paired loopback PTY fixtures: `./tests/rc/run.sh` passed all five fixtures (exit 0), including exact text/HTML/PNG and metadata-only file-reference delivery, frozen file after source mutation, fail-closed private listener, no-overwrite alternate copy, exact dismissal/forward with original retained, metadata-only incoming approval and byte-exact delivery, non-consuming rich preflight, guarded group staleness and queue expiry.

The historical sixth branch `27ac7a57f4ec024a38d5baf12bc1e617805dcefa`
(tree `0707ada9f6f8cee7ce51509fd1614cc4968d8ffd`) passed its own
[Core](https://github.com/moneytosms/MeDrop/actions/runs/50997171192)
and [Android](https://github.com/moneytosms/MeDrop/actions/runs/50997171206)
checks. Earlier integrated host and cross-build evidence is retained in
[TEST-EVIDENCE.md](TEST-EVIDENCE.md); these are not interchangeable with
the exact-main checks above.

A predicted final combined tree `9fd56df6dc27f84f720c0ce7a5821a856505f5e8`
passed all five synthetic paired-loopback terminal fixtures before the
final focused merges. This is separate from the actual-main run.

## Landed product scope

- Persistent identity, explicit bilateral pairing, local one-time offers
  and private pairing cards; no trust from a discovery hint. Exact-pin
  blocking, revocation, separately reviewed unblock and explicit re-pair.
- Generic IP transfer, bounded opt-in LAN discovery hints, reviewed pinned
  reachability and peer device-info diagnostics, scoped outbound CIDR policy,
  offline queue with verified snapshots, bounded small-message lane and
  network-change retry hints.
- Explicit per-item receiving review, per-device approval policy, typed
  clipboard offers and requests, generation-checked rich acceptance,
  configured retention/history, reviewed local writer, opt-in app-owned
  source delivery with volatile inbox; no ambient OS-wide watcher.
- CLI/TUI reviewed inbox dismissal, forwarding and reversible receipt
  archive/restore. Dismiss/archive hides receipt metadata, not payload
  bytes; forwarding independently verifies content and queues a new copy.
- Terminal device and group management, reviewed group/ad-hoc file sends,
  pairing QR export, explicit approval, rich clipboard and source controls,
  browser sharing including reviewed private HTTPS and held-root upload,
  sync preview, paused watch and guarded create/alternate-name conflict copy.
- Desktop reviewed native picker and source controls, per-device receive
  policy, inbox operations, multi-target send, QR image import and optional
  Linux scanner, optional tray and session shortcut controls.
- Android typed clipboard, pinned device book, private source staging,
  per-device policy, app inbox and history, reviewed forward/archive and
  sender-side file request approval, QR and tile/foreground controls.
- Unsigned CLI and desktop staging tooling, reproducible Debian packaging,
  checksum-reviewed package-manager manifest stagers, deterministic RC
  inventory. These do not publish, install, sign, register autostart or
  constitute a complete dependency inventory.

All reviewed delivery and storage flows retain the guardrails: authenticated
pins, no auto-trust, loopback by default, no execution, no silent overwrite,
explicit confirmation and safe handling of stale or ambiguous results.
A queue receipt is not proof of delivery.

## Engineering limitations (not merely device tests)

- Original-source provenance for an OS-wide native automatic clipboard
  watcher cannot reliably be established on the supported platforms. Manual
  and explicit app-owned delivery are implemented; the portable ambient
  watcher remains unavailable. No universal secret detector is claimed.
- Ordinary synchronization's conditional updates are not atomic digest
  compare-and-replace against concurrent external writers. Reviewed create
  and alternate-name copy only create new names using supported filesystem
  primitives. Linux and narrowly supported Darwin APFS paths are distinct;
  Windows guarded create remains disabled. The Windows feasibility fixture
  does not enable it. Unsupported filesystems fail closed.
- More complete cross-platform discovery/interface policy, native key
  lifecycle, compatibility workflows, full reviewed sync plan semantics,
  permanent inbox record/content deletion and advanced client parity still
  need engineering. No blanket TUI or native parity claim.
- Reproducible release assets, full resolved dependency/license inventory,
  independent security review, documented performance targets and
  release signing/packaging qualification are unfinished.

## Platform acceptance still required

Use a fresh state directory and synthetic inbox on each device. Follow the
[README](../README.md) and [hardware checklist](V1-HARDWARE.md). Record the
exact revision, artifact hash, OS, architecture, route and filesystem.

- Independent devices on LAN/Wi-Fi/private VPN and multiple interfaces:
  multicast, IPv6, route changes, reconnect/retry, resume, receiving policy,
  queue persistence, trust changes and byte-verified transfer/sync.
- Native installed desktop: Wails window, picker, clipboard write, optional
  camera, tray, session shortcut, file-manager handoff, OS key storage,
  startup/stop and accessibility.
- Real Android: camera, SAF permissions, picker cancellation, share sheet,
  foreground/boot/tile lifecycle, background limits, rotation and actual ABI
  and memory-page compatibility.
- Private browser TLS/upload from another device and SSH/rsync
  interoperability; native package install/uninstall and signing.

Hosted APK, cross-compilation, mocked UI and paired loopback checks are
useful distinct evidence, but no replacement for these physical tests.

## Measured performance boundary

The [benchmarks](../BENCHMARKS.md) include reproducible small host scenarios.
On the exact final product source `3ea2e9dbb3dd0085b3ceb50d015581781a84cb03`
(tree `5cf57da05acd7bd487bea5a2119063609ee2776f`, Linux amd64,
Go 1.26.12, `go build -buildvcs=false -trimpath ./cmd/shared`),
the daemon SHA-256 was
`74f86af20650aa13c1ba4efd7f99366a1e5884fede5eedbe0a010684a0610275`.
Three 4 MiB gated bulk transfers and distinct pinned-recipient 256-byte
messages passed all six independent payload hashes. Each small message
arrived before the bulk gate released. Median observed arrival was
678.86 ms (437.07–840.13 ms range). A 16 × 4 KiB corpus passed all receipt
hashes in 1.159 s. Raw records: [queue fairness](../benchmarks/queue-fairness-final-main3ea2e9.json)
and [small corpus](../benchmarks/small-corpus-final-main3ea2e9.json).
Historical runs remain in the benchmark directory; timings are not a
comparative performance claim. These are small synthetic loopback tests
with local polling and an artificial gate, not physical throughput,
p95, or large-corpus measurements.

The [implementation map](V1-IMPLEMENTATION-MAP.md) separates feature
implementation from acceptance. The [plans](plans/README.md) retain strict
wave acceptance criteria. No signed release or release tag is implied by
this validation candidate.
