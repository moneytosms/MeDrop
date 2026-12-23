# First Android preview: v0.1.0-preview.1

This is the historical first-APK record. For current Android, desktop and
terminal packages, see the [preview.2 download guide](DOWNLOADS.md).

**Status: testing preview. Not stable V1, independently audited, or a Play Store
release.** The [release entry](https://github.com/moneytosms/MeDrop/releases/tag/v0.1.0-preview.1)
is the download and checksum source for this historical preview. The
[project site](https://moneytosms.github.io/MeDrop/),
[usage guide](USAGE.md) and [testing guide](TESTING.md) describe the preview
workflow. Use only disposable or replaceable data on private networks.

## Included

- Native Android Compose app with a peer-first interface, selected destination,
  composer, transfer queue and inbox. Device discovery and identity
  verification are separate. Camera/QR/text pairing tools, native document
  selection and share intents use the shared Go engine.
- Manual device-to-device files, notes, clipboard offers and explicit saves;
  queued transfers can wait for the intended trusted peer to become reachable.
  Receiving permissions, per-peer approval policies and exact review prevent
  unapproved trust or silent file replacement.
- Preview user interface refinements across Android, desktop, terminal and
  temporary browser shares; consistent light/dark palette and responsive
  controls. Desktop, CLI, TUI and optional browser tools ship as source unless
  a separately verified binary is explicitly listed in the release assets.
- Optional bounded discovery, private pairing offers, queue control, scoped
  clipboard/source inbox, reviewed forwarding and favorites/groups. Native
  one-way sync and explicit SCP/rsync compatibility are CLI capabilities;
  full advanced Android parity is not claimed.

## Distribution

The packaged first preview target is Android 8.0+ (minSdk 26, target SDK 35
in the last verified product build). The release APK is a test/debug-signed
artifact. Do not treat its signing identity as a production key, or assume
future releases can update over it. Verify the artifact SHA-256 against the
release's checksum and check the exact release source revision. The release app version is `0.1.0-preview.1`, version code 1, and the APK is
`MeDrop-0.1.0-preview.1-debug.apk`. Check `SHA256SUMS` and
`android-preview-provenance.json` from the release assets.

For upgrade testing, compare both the signing certificate and package
identifier. Uninstalling for a changed signing identity loses app-private
identity, trust, staged files, queue and inbox; export important data before
doing so and explicitly re-pair after reinstall. No production signing
credentials are distributed.

## Validation record

The pre-release product UI integration landed at
`85e7fa69023e29c56dda122b0fd31174d603cc4e`. Exact hosted
[Core CI](https://github.com/moneytosms/MeDrop/actions/runs/51251674483) and
[Android APK CI](https://github.com/moneytosms/MeDrop/actions/runs/51251674450)
both passed (six Core jobs plus the APK job). Individual UI checks and
the Dec 23 full exact-source host `scripts/check.sh` (exit 0), and
combined Go/race and paired-loopback software checks are listed in
[TESTING.md](TESTING.md). This historical source evidence does not by itself
identify any later published APK's exact bytes. The release entry must state
the actual artifact provenance and checksum.

Remaining work includes actual phone and installed desktop sessions,
independent private LAN/VPN and browser TLS interoperability, real
SAF/camera/tile/background/boot/rotation/16 KiB page runtime,
filesystem and architecture coverage, and a wider security review.
Engineering still needed includes provenance-safe ambient OS clipboard capture
(with no universal secret detector), ordinary concurrent-writer-safe existing
file replacement in sync, complete native/TUI parity, richer interface and
route choices, native key lifecycle, release signing and package qualification.
See [the implementation map](V1-IMPLEMENTATION-MAP.md) rather than treating
preview distribution as specification completion.

## Maintainer first-public-preview release checklist

Mark these gates with the actual release run IDs, artifact checksums and
source commit in the GitHub release entry. Do not assume a box passed merely
because the checklist exists.

- [ ] Freeze release source on reviewed main and record immutable commit/tag.
- [ ] Confirm exact relevant hosted checks green and local tests complete;
      qualify any unchanged source scope separately when docs-only files
      differ. No required check may be bypassed.
- [ ] Build APK from that identified source using documented pinned toolchain.
      Confirm artifact has expected package/launcher/version, ABI set,
      signature validity and required ZIP/native ELF alignment.
- [ ] Compute SHA-256 of the exact published APK and provide a checksum
      asset. Preserve build provenance; no secrets, local configuration,
      identity keys, SDKs or debug state in the release.
- [ ] State debug/preview signing in release notes, and any native/physical
      testing not performed. Do not market as stable V1.
- [ ] Publish a GitHub **pre-release** tag with APK and its checksum(s);
      verify the download and exact checksum against published assets
      after publication.
- [ ] Verify landing page, usage/testing guides and release links are live,
      including on a narrow phone viewport.
- [ ] Keep hardware acceptance open. Record reports from volunteers as
      separate evidence; never fill in untested results.

Production signing, native installers and stable V1 gates remain separate
and must not be bypassed to ship a preview.
