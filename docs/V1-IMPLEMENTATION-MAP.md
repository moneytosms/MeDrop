# V1 implementation map: sixth validation candidate

This map describes the integrated candidate tested at
`bb73b045644b83a214789124989f7c71fe016213`, tree `9fd56df6dc27f84f720c0ce7a5821a856505f5e8`. It is not a
declaration of full specification completion. Exact hosted and host evidence
is recorded in [RC-STATUS.md](RC-STATUS.md). The historical sixth branch
and predicted overlay checks are separate evidence.

## SPEC §§4–26

| Section | Implementation visible in sixth candidate | Remaining engineering / qualification |
|---|---|---|
| §4 Platforms | One Go engine; CLI, Bubble Tea TUI, Wails/React desktop, Compose/Go Mobile Android and optional browser UI. Hosted Linux/macOS/Windows core/desktop build and Android APK checks. | Native install/runtime and complete hardware/architecture matrix, WSL/ARM/NAS qualification. Future platforms remain future. |
| §5 Stack | TLS 1.3, authenticated loopback control, SQLite, OS keyring with protected fallback, Go streaming, context cancellation and strong hashes. | Adaptive compression/buffer tuning, full release dependency inventory and operational logging. QUIC remains optional research; proposed tooling names are not refactor requirements. |
| §6 Networking | Generic IP; optional Tailscale hints, manual endpoints, cached route fallback, opt-in scoped Linux IPv4 discovery, terminal untrusted hints, explicit reviewed pinned reachability and device-info diagnostics, optional outbound CIDR restriction, connectivity retry hints. | CIDR restriction is not an OS firewall/interface binding. Broader interface selection and discovery adapters, passive route optimization and capability negotiation need work. Physical multicast, IPv6, VPN and route failover still require acceptance. |
| §7 Identity/trust | Persistent certificate pin, explicit bilateral pairing, local one-time offers/private cards/QR, pinned group/favorite/receive permissions, durable blocked identity, reviewed block/unblock, explicit re-pair. Peer OS/device/protocol details may be fetched separately by explicit pinned diagnostics. | More granular permissions, richer durable device inventory and cross-platform key lifecycle. Do not infer trust from discovery or remote metadata. |
| §8 Daemon | Persistent daemon lock/state, authenticated local control, queue and watch jobs, manual/opt-in user startup support, user-session GUI integrations. | Native service install/start/stop behavior, full session integration, further native lifecycle qualification. Compatibility subprocesses remain explicit jobs. |
| §9 Sharing | Streaming file/folder/stdin, explicit hidden-file option, progress, offline immutable single-file snapshots, per-device approval and reviewed native multi-recipient send. | Broader content/multi-target parity, destination conflicts, metadata previews and native picker/file-manager validation. |
| §10 Clipboard | Typed text/HTML/URL/PNG/file-ref, explicit generation-checked rich offers, history, reviewed file requests, explicit app-owned source delivery and volatile inbox, manual checked local writers. | Ambient OS-wide provenance-safe capture is a real engineering gap; no universal secret detector. Native rich-format and multi-recipient clipboard parity incomplete. No invasive Android accessibility workaround. |
| §11 Sync | One-way scoped grants, dry-run, ignore, shifted-block reuse, explicit delete/metadata flags, paused watches, reviewed guarded create/alternate-name copy. Narrow Darwin APFS implementation and Windows test-only feasibility documentation. | Ordinary updates not atomic digest compare-and-replace under concurrent external writers. Safe full-plan review/apply, broader filesystem support and failure accounting need engineering. Windows guarded create disabled. |
| §12 Queue | Persistent reference/explicit snapshot, priority/pause/resume/retry/expiry/cancel, verified progress, bounded distinct-recipient small-message lane, network-change retry. | General concurrency/batching, broader snapshot options and configurable per-job policy/default UI. No central store or unlimited retry. |
| §13 Compatibility | Explicit SCP/SFTP and rsync adapters, tokenized browser file/text/URL, QR, expiry/one-use, separate upload capability, private HTTPS. Reviewed terminal browser share, native QR export and held-root upload. | Broader GUI/TUI compatibility and browser feature parity; physical independent-device TLS and SSH/rsync interoperability. Croc remains evaluation unless meaningful need. |
| §14 Desktop | Device-first GUI, reviewed file-manager selection, drop/send, per-peer receive review, inbox dismiss/forward/archive/restore, multi-target file send, clipboard and source inbox, native QR/optional Linux camera, tray/session shortcut, settings/diagnostics/sync. | Native camera support and installed picker/tray/clipboard/session/accessibility qualification. Full guarded sync, browser/compat and saved-group semantics differ across interfaces. |
| §15 Android | Shared bindings, Compose, camera/QR/SAF/share intents, pin-reviewed device book and groups, foreground/boot/tile, typed clipboard/history/source inbox and pinned staged send, inbox approve/dismiss/forward/archive/restore. | Native key lifecycle (do not assume Android Keystore), complete advanced sync/browser/settings parity, real camera/SAF/background/rotation/page-size runtime qualification. |
| §16 CLI | Device, pair/trust, queue, inbox, receive review, clipboard/source, sync/watch, browser, diagnostics, daemon and fanout; JSON, stdin and completion. | Audit global defaults/logging/exit semantics, dynamic completions and ergonomic destination selection. |
| §17 TUI | Practical keyboard-first coverage of discovery/pin/peer/device-info, reviewed trust/fanout, pair cards and issuer, typed composer, rich receive, checked source/history policy, inbox archive/dismiss/forward, approval, queue expiry, watches/grants/sync preview/guarded create, browser sharing/QR/private HTTPS upload. | Full CLI parity is not claimed: compatibility subprocesses, broad sync preview-to-apply, additional browser large-source options and full typed multi-target fanout need review. Native SSH/viewport/accessibility acceptance. |
| §18 Inbox | Exact managed Save As/copy, pinned forward, dismiss/archive/restore visibility metadata; native review controls across clients. | Permanent record/content deletion needs explicit replay-safe semantics and independent confined filesystem checks. Open/reveal and notifications parity. |
| §19 Security | TLS pins, separate local token, explicit trust/permission, no execution or silent overwrite, bounded path/metadata, strict SSH/browser origin and capability checks, reviewed source identity/digest. | Independent threat/security review; wider fuzz/resource/path race matrix; portable storage/interface guarantees. Green tests are not a security audit. |
| §20 Performance | Bounded streams, resume/backoff/delta sync, auxiliary small-message lane; synthetic verified measurements. | Adaptive buffers/compression, connection reuse, general job scheduling and measured device/network targets. No guaranteed latency or throughput claim. |
| §21 Benchmarks | Small loopback queue-fairness and corpus measurements, earlier idle/clipboard/delta host fixtures. See [benchmark protocol](../BENCHMARKS.md) and revision-qualified RC status. | Large corpus/10k, physical networks, repeated throughput/latency, CPU/RSS/loss and competing tool comparisons need actual recorded measurements. |
| §22 Design | Device-first shared interaction model, themes, compact keyboard UI, explicit reviewed interaction steps. | Physical usability/contrast/responsiveness/accessibility tests and consistent feature discoverability. |
| §23 Architecture | Shared transfer engine, explicit component ownership and local control interface. | Comprehensive versioned protocol/schema/test-vector and updated developer/user documentation. |
| §24 Tests | Go unit/race tests, paired daemon and PTY fixtures, desktop production/Chromium/live bridge and Android host/APK checks. See exact final evidence in RC status. | More adversarial resource/disk-full/reparse/fuzz and reliability tests, independent security review and physical-device matrix. |
| §25 Milestones | Substantial M0–M8 source scope; focused sixth integration landed. | Unfinished engineering and physical/release qualification prevent all-or-nothing milestone closure or percentage based only on merged PRs. |
| §26 Distribution | Unsigned CLI/desktop staging, Debian reproducibility, manager manifest stagers, Windows user shortcut helper, deterministic partial inventory/checksum tooling. | Signed/notarized assets and real platform install/uninstall, GUI installer/package coverage, resolved SBOM/license inventory and release approval. No stable release or signing done. |

## Acceptance order

1. Verify the exact candidate revision and check evidence recorded in
   [RC-STATUS.md](RC-STATUS.md).
2. Exercise the [hardware checklist](V1-HARDWARE.md) on actual paired
   devices using synthetic data; record OS, architecture, filesystem,
   route, revision and artifact digest. Keep physical failures distinct
   from build/test failures.
3. Complete the engineering gaps above without weakening trust, source
   provenance, path confinement or no-overwrite rules. Measure performance
   using actual recorded runs and comparable workloads.
4. Approve distribution, native install, signing and independent security
   review separately before a stable release.

See [SPEC.md](../SPEC.md), [plans](plans/README.md),
[TEST-EVIDENCE.md](TEST-EVIDENCE.md) and [BENCHMARKS.md](../BENCHMARKS.md).
