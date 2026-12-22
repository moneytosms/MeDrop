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
native Wails camera or OS clipboard. The Android Go host bindings passed vet
and tests; the native Kotlin/APK build must pass the hosted Android job.
The Debian amd64 checker built two byte-identical packages, checked the
SHA-256 sidecar and exact allowed content, and ran the extracted CLI. It did
not install a package or enable a system service.

## Important remaining V1 limitations

- A native OS-wide automatic clipboard watcher with reliable original-app
  provenance is not available. Explicit app-owned text-source and reviewed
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
  native APK compilation and real phone execution still need verification.
  Permanent delete-content, holistic native tray/shortcut parity and certain
  advanced cross-client workflows are not presented as implemented.
- A complete full-product source/spec audit still includes outstanding
  engineering and release work. See [delivery plans](plans/README.md) for
  strict wave criteria and [hardware validation](V1-HARDWARE.md). Green
  automated tests do not establish physical-device, security-audit,
  independent-network or signed-release readiness.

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
