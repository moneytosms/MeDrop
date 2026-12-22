# V1 combined validation candidate

This is an integration candidate for exercising the currently implemented
features together, not a stable release or a claim that every requirement in
[SPEC.md](../SPEC.md) is complete. The focused product changes continue to be
reviewed and merged individually. The validation branch is not intended to be
merged as a single giant PR.

## Included implementation

- Durable, explicitly requested single-file offline snapshots with an exact
  recipient pin, expected SHA-256 commitment and existing bounded spool.
- Native per-item receiving approval (opt-in) and exact per-device manual,
  automatic or inherited policy; pending metadata does not stage unapproved
  bytes. CLI, terminal, desktop and Android controls use explicit reviews.
- Exact inbox dismissal retains the original received bytes and completed
  receipt. Managed-inbox forwarding selects a separately pinned recipient and
  queues verified original content. It never implies delivery or deletes the
  original.
- Terminal text/HTML/URL/PNG/file-reference composition, reviewed rich receive,
  checked literal clipboard copy, pairing card inspection and private issuer,
  discovery hints, exact trust/group review, alternate-name sync create and
  queue expiry.
- Desktop native offline PNG chooser, optional Linux scanner where supported,
  explicit file-manager selection handoff, approval/dismiss/forward UI and
  scoped clipboard draft source/policy. No automatic trust or ambient clipboard
  reading was introduced.
- Bounded auxiliary small-message lane for distinct pinned recipients;
  opt-in, interface-constrained Linux IPv4 managed discovery without auto-dial
  or auto-trust.
- Reproducible unsigned Debian and portable packaging helpers, checksum-pinned
  Arch/Homebrew/Scoop manifest staging. These scripts do not install or publish
  packages, start services, or sign releases.

## Second integration batch

- Explicit pinned reachability diagnostics, optional outbound CIDR restrictions,
  and reviewed saved-group or ad hoc multi-device terminal sending. The CIDR
  restrictions are per-daemon launch settings, not an OS firewall or interface
  binding; they do not change discovery trust.
- Explicit app-owned clipboard delivery to an opt-in volatile receiver inbox,
  with manual preview and copy. No OS-wide clipboard sampling or automatic
  OS clipboard writes.
- Android typed text/HTML/URL and file-reference handling, history controls,
  and sender-side file request approval with exact reviewed private snapshot,
  peer pin, expiry and SHA-256; picker preparation is separate from approval.
- CLI and terminal archive/restore of receipt metadata without deleting data.
  Terminal checked-generation PNG and reference reception rejects a stale
  offer without consuming the replacement or falling back to text.
- Opt-in desktop tray and native shortcut integration; native shortcut
  registration and OS session behavior still need installed-device testing.
- Reviewed selected-file uploads require stable handle identity and digest,
  including same-size replacement and restored-mtime mutation. These checks
  address the Windows failure found on main.
- Queue latency/corpus measurements and deterministic candidate manifest and
  checksum tooling; no complete SBOM, signed or released artifact is claimed.

## Third integration batch

- Desktop and Android reviewed multi-device file send. Exact paired device
  identities, distinct targets and per-recipient queue receipts are displayed;
  ambiguous results never trigger automatic replay. Desktop uses normal
  selected local file/folder semantics; Android stages one bounded private
  source for the selected recipients.
- Terminal application-source inbox controls (E) for explicit opt-in,
  pinned sender, exact generation read/clear and pause, with no OS writes.
- Terminal reviewed browser share (X): loopback-only literal text and URLs
  or a bounded 16 MiB reviewed private file snapshot. Explicit stop and expiry
  dispose of the temporary copy in normal operation. Larger files, QR,
  upload and explicitly configured private HTTPS remain CLI controls.
- Network-change retry hints accelerate only eligible pinned queued jobs
  after stable local address additions and concrete TCP connection failures;
  attempts, deadlines and paused/revoked state remain enforced.
- Opt-in current-user Windows startup shortcut helper, with no service,
  no elevation, no auto-start during package generation, exact managed
  ownership receipt and refusal to overwrite or remove unknown shortcuts.

Third-batch code requires fresh exact combined checks and native platform
acceptance. It extends, but does not make, a complete V1 release.

## Fourth integration additions

- Networks TUI: explicitly choose a paired device, review exact full pin
  and configured route set, and request a bounded probe. Route revision
  changes reject stale confirmation; opening Diagnostics never probes.
- Clipboard settings TUI: review and save only explicitly changed format
  preferences and bounded maximum payload. This does not enable automatic
  capture, select targets or change history/paused policies.
- [V1 implementation map](V1-IMPLEMENTATION-MAP.md) records the third exact
  source scope and concrete outstanding implementation/release tasks.
  Fourth additions extend that snapshot; the map is not a completion claim.

## Fifth integration additions

- Persisted exact-pin blocked identity state and reviewed CLI/TUI block and
  unblock. Existing receipts/files are retained, matching queued work/watches
  paused, trust removed and re-pairing remains explicit. In-flight work may
  have transferred authorized bytes before block; no retroactive erasure.
  SQLite schema v2 is fail-closed for older binaries; do not downgrade by
  replacing the metadata database.
- Android and desktop explicit receipt archive/restore, Android pinned group
  and favorite management, and opt-in application-source volatile inbox.
  No unreviewed filesystem action, no background OS capture/write, and no
  automatic trust.
- Terminal active browser QR export and reviewed in-memory prepared private
  HTTPS identity. Loopback remains default; private binds require exact
  assigned private IP, certificate validation and explicit review. No public
  or wildcard listener. Private HTTPS acceptance on independent devices is
  pending; uploads and files larger than the bounded TUI snapshot use CLI.
- Experimental Darwin APFS-only no-overwrite guarded create, using held
  directories and exact verified unlinked source descriptor. Both CPU
  architectures cross-compile; actual native APFS tests and hosted macOS
  acceptance are required. Unsupported filesystems fail closed; no Windows
  support, existing-file compare-and-swap or unsafe fallback is implied.
- Manual exact-source unsigned CLI artifact staging workflow (no signing,
  tag, release, install or automatic dispatch). Native GUI packaging remains
  separate.

This is still an integration candidate. Fifth batch exact combined tests
and hosted CI must pass before recommending the new paths to device testers.

## Sixth integration additions

- Explicit peer device-info diagnostics in CLI/TUI: select a pinned peer,
  review its configured private numeric route and full fingerprint, and
  request bounded self-reported OS/device type/protocol capabilities.
  No automatic discovery, caching, trust changes or secret metadata.
- Terminal prepared private HTTPS includes a deliberate upload-folder opt-in.
  A held canonical local directory, separate upload capability, 64 MiB
  limit, one successful upload, strict Origin and no-overwrite rules apply.
  Stop/expiry closes the session and cancels unfinished publication. Actual
  private-device browser TLS and upload acceptance remain to be checked.
- Windows guarded create stays disabled. A separate opt-in isolated NTFS
  research fixture documents why relative held-handle primitives alone do
  not establish protection against concurrent reparse mutation.
- Manual unsigned desktop artifact staging workflow/script: native
  macOS ARM64 and Windows AMD64 runner builds with exact revision,
  pinned tooling, checksums and no release/sign/install. Local Linux
  target requirements documented; actual native artifacts are not yet
  built or verified.

Sixth batch expands implementation; this is not full spec completion.

## Verification boundary

Combined core and CLI passed Go vet, all Go tests and targeted races;
combined terminal passed Go vet, all Go tests and focused CLI/TUI/client races.
Five actual paired-loopback terminal harnesses passed, including byte-exact
text and PNG delivery after source mutation, offline card inspection and
separate trust, exact inbox dismissal and forward, group staleness, transfer
expiry and metadata-only incoming approval with paste rejection.

The desktop source passed Go race/vet, production TypeScript/Vite build,
strict local headless browser QA using real synthetic v1/v3 QR fixtures and
mock native camera/approval/clipboard, and actual paired-daemon live bridge
tests against the same integrated core. This does not verify an installed
native Wails camera or OS clipboard. The Android Go host bindings passed vet and tests. The earlier candidate
APK build passed hosted Kotlin, four ABI/16 KiB alignment and QR fixture checks;
the second integration batch must independently pass the hosted Android build.
The Debian amd64 checker built two byte-identical packages, checked the
SHA-256 sidecar and exact allowed content, and ran the extracted CLI. It did
not install a package or enable a system service.

## Important remaining V1 limitations

- A native OS-wide automatic clipboard watcher with reliable original-app
  provenance is not available. Explicit app-owned delivery and reviewed
  manual clipboard operations are supported; do not infer that a sensitive
  filter recognizes every password or secret.
- Reviewed ordinary-filesystem arbitrary in-place compare-and-replace under
  concurrent external writers is not available. The guarded Linux reviewed
  create/alternate-name conflict-copy workflow never overwrites; normal
  synchronization has its documented ordinary conditional-write limits.
- Native live camera, clipboard, global shortcuts/tray integration,
  file-manager handoff and key storage depend on platform capabilities.
  Windows/macOS clipboard writer paths are compile-tested, not verified on
  their actual GUI sessions. Linux managed discovery is constrained to an
  explicitly selected private IPv4 interface; physical multicast/VPN
  interoperability and additional platform discovery remain open.
- Android Dismiss/Forward/Save As/explicit Copy are supported in the source;
  new-batch APK compilation and real phone execution remain separate gates.
  Permanent delete-content, holistic native tray/shortcut parity and certain
  advanced cross-client workflows are not presented as implemented.
- A complete full-product source/spec audit still includes outstanding
  engineering and release work. See [delivery plans](plans/README.md) for
  strict wave criteria and [hardware validation](V1-HARDWARE.md). Green
  automated tests do not establish physical-device, security-audit,
  independent-network or signed-release readiness.

The second-batch pre-final-terminal tree `c5a9f84dace7a34e40a11e72c8ebcb0d3bc26fc0`
passed root vet and all tests, full CLI/TUI/client/Android host races, desktop
vet and portable race tests (including real paired scoped delivery), production
TypeScript/Vite and strict Chromium with fresh legacy/private QR fixtures.
Dedicated paired terminal verification of checked rich receive proved byte
exact PNG/no overwrite and stale reference preserves the replacement; archive
restore has targeted model and core tests. These are host proofs, not physical
device certification.

## Start testing

Follow the existing [README](../README.md) for daemon and CLI builds. Use a
fresh test state directory, loopback or an explicitly approved private LAN/VPN
address, and compare full fingerprints out of band. Never use a real
production inbox for destructive or conflict scenarios. For native desktop
and Android builds, follow the component README and pinned platform build
instructions. Record the source revision, OS/device, architecture, and exact
observed result for each device-side check.

The validation-only branch also runs the existing Android debug build check
on a push to that branch. It does not publish an APK or a tagged release.
