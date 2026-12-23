# Testing the first preview

[Usage guide](USAGE.md) · [Release notes](RELEASE-PREVIEW.md) · [V1 hardware matrix](V1-HARDWARE.md)

The first Android APK is a **testing preview**, not stable V1. Build checks
establish compilation, package integrity and architecture alignment.
Host tests can establish real byte delivery between isolated local processes.
Neither proves that Android installed and ran on every phone, nor that a
physical LAN or VPN works. Report only what you actually exercised.

## 1. Existing evidence

The last integrated product revision before first-preview release
documentation and packaging work was
[`85e7fa69023e29c56dda122b0fd31174d603cc4e`](https://github.com/moneytosms/MeDrop/commit/85e7fa69023e29c56dda122b0fd31174d603cc4e).
The exact-main [Core run](https://github.com/moneytosms/MeDrop/actions/runs/51251674483)
passed six jobs: Go verify on Linux/macOS/Windows, portable package jobs on
macOS/Windows, and desktop Windows build including frontend browser checks.
The exact-main [Android run](https://github.com/moneytosms/MeDrop/actions/runs/51251674450)
passed the debug APK job. The Android workflow exercises host smoke-driver
fixtures, Go bindings, Java clipboard PNG integrity and QR decoding, builds a
debug APK, and checks its signature, metadata, native ABI/ELF and zip alignment.
The optional native emulator launch is a separate manually enabled path;
a passing ordinary build job is not evidence of that path or a physical install.

| Verification | Result and boundary |
|---|---|
| Core and hosted APK on the revision above | Passed; links above. |
| **Dec 23, 2026 exact-source host check** | On Linux amd64, Go 1.26.12, fetched revision `85e7fa6` tree `af3926fd27af961d0c2f315e6b69293c7aae503e`, `./scripts/check.sh` exited 0. Full vet/races/build, real paired daemon sync and interrupted 8 MiB resume, native CLI/TUI, TLS browser, group/route/clipboard offers and 17 Android host tests passed. One explicit skip: synthetic local clipboard-writer success path (private AF_UNIX unavailable); unavailable-writer and pasted-confirmation negative guards passed. No actual phone/independent physical network evidence. |
| Combined four-UI predicted source tree `af3926fd27af961d0c2f315e6b69293c7aae503e` | Go vet, full Go tests, TUI/browser races and all five real paired PTY loopback journeys passed; separate local integration result, not a device install. |
| Desktop UI [PR #266](https://github.com/moneytosms/MeDrop/pull/266) | TypeScript/Vite; portable bridge/helper races and mocked Chromium smoke; local test uses an extended polling timeout. Wails physical install and native picker/tray/camera remain unqualified. |
| Android UI [PR #265](https://github.com/moneytosms/MeDrop/pull/265) | Go vet/tests, 17/17 Android host driver tests including real host loopback fixture, then hosted APK build. Compose native rendering still needs device testing. |
| Terminal UI [PR #267](https://github.com/moneytosms/MeDrop/pull/267) | Go vet/tests, real terminal at 80×24, 40×12 and 24×12; selection, refresh, guide and trust retention. |
| Browser UI [PR #264](https://github.com/moneytosms/MeDrop/pull/264) | Real Chromium at 320 px, light/dark, keyboard, TLS upload/download hashes and one-use handling; no independent-device TLS qualification. |
| Physical phones, native desktop runtime, LAN/VPN and platform security | Pending unless a separate hardware report records the exact build, device and outcome. |

Preview 2 had a confirmed Android cold-launch crash. The combined fix
candidate [Android API 35 emulator run](https://github.com/moneytosms/MeDrop/actions/runs/51314006122/job/158520186117)
passed cold launch, engine start/stop/restart, navigation and safety controls.
This is a separate native emulator test, not physical phone acceptance;
use the final release provenance to identify the exact released APK.

The exact published Preview 3 APK (SHA-256
`6daf9d8641b354418801fac5b3a46e1599585c503d3fded4cc0065ea12dac023`)
passed launch, UI pin pairing and a hash-verified Android-to-host text transfer
in the [API 35 x86_64 emulator diagnostic job](https://github.com/moneytosms/MeDrop/actions/runs/51327531627/job/158566100327). Host-to-Android text receive reproduced a fatal SIGSYS
(filesystem permission syscall), so Preview 3 inbound acceptance was blocked.
This historical crash was addressed in the combined Preview 4 candidate.
The [API 35 x86_64 paired native gate](https://github.com/moneytosms/MeDrop/actions/runs/51337375245/job/158599625018)
passed cold launch, engine restart and stable process, mutual pin-verified
pairing with one-sided trust rejection, loopback and both directions of text,
exact incoming 4099-byte binary, and explicit clipboard copy/paste with no
automatic submit. This is emulator evidence, not physical device acceptance
or confirmation of every file workflow. Separate fresh API 35 emulator tests
on the same candidate passed [SAF export](https://github.com/moneytosms/MeDrop/actions/runs/51340078061/job/158608807889)
(exact received/exported 4099-byte binary digest) and [outbound file picker](https://github.com/moneytosms/MeDrop/actions/runs/51340078061/job/158608808355)
(exact sent 2050-byte binary digest), including cancellation/no auto-submit
safeguards. These optional candidate tests are not proof on the final released
APK. Android 8+ can install/send; native
receiving requires Android 11+ (API 30), and Android explicit overwrite is
unsupported. Use disposable test data and preserve existing app-private state.

The [sixth candidate](RC-STATUS.md) and [historical evidence log](TEST-EVIDENCE.md)
preserve earlier exact-revision evidence. They are not substitutes for the
release tag's checks. The published
[preview release](https://github.com/moneytosms/MeDrop/releases/tag/v0.1.0-preview.4)
must identify the exact APK source revision and checksum; check that artifact
rather than assuming it is identical to an earlier workflow output.
The [V1 implementation map](V1-IMPLEMENTATION-MAP.md) describes open
engineering work in addition to test gaps.

## 2. Safe preparation

Use two devices you own on a private isolated LAN or a private VPN you control.
Use a fresh test profile or disposable phone/emulator and fresh state directory.
Do not run an unsigned or debug preview on sensitive everyday data. Keep
advertising, boot startup and clipboard history off until explicitly needed;
do not enable deletes/overwrites or use production sync roots. Never publish
a peer listener or control port to the internet.

Keep fingerprints, tokens, private cards, system clipboard contents and
real network addresses out of reports. Use generated fixtures and a dedicated
receiving folder. Example Unix/Python fixtures in a new empty test folder:

```sh
mkdir -p medrop-fixtures
cd medrop-fixtures
printf 'MeDrop preview fixture\n' > note.txt
python3 - <<'PY'
from pathlib import Path
fixtures = Path('nested')
fixtures.mkdir(exist_ok=True)
(fixtures / 'sample-മലയാളം.txt').write_text('synthetic only\n', encoding='utf-8')
with Path('fixture-4mib.bin').open('wb') as out:
    block = bytes(range(256)) * 4096
    for _ in range(4):
        out.write(block)
PY
```

Record independent digests of the sent file and the actual received/exported
file. Linux: `sha256sum FILE`; macOS: `shasum -a 256 FILE`;
Windows: `Get-FileHash -Algorithm SHA256 FILE`. A progress bar, filename,
queue entry or success toast alone is not proof of exact byte delivery.

## 3. First phone + computer acceptance (about 20 minutes)

For the full bidirectional test use Android 11+ (API 30). On Android 8–10,
verify receiving is unavailable and only test sending. Install the verified
APK on the disposable Android profile as in the
[usage guide](USAGE.md). Build and run the matching computer daemon with a
fresh state directory. Start both on their actual intended private IPv4
addresses, manually compare fingerprints and pair both ways. For the first
pass, use Files and Text permissions only; add clipboard permission when
testing that feature.

Mark each row PASS, FAIL, BLOCKED or NOT RUN per tested route/device. All
begin as **NOT RUN** for physical acceptance.

| Test | Action | Expected |
|---|---|---|
| 01 Install/launch | Compare APK hash; install once on fresh profile; open MeDrop. | App launches; no peers, no payload queued and blank trust controls disabled. |
| 02 Layout | System light/dark, portrait, landscape and enlarged text. Navigate Devices, Compose, Transfers, Received; open keyboard. | Readable names, status and destination; controls reachable; no silent selection change or draft loss. |
| 03 Manual pair | Confirm both full fingerprints on independent displays; first cancel the draft, then pair both ways. | Cancel grants no trust; selected permissions and exact peer are preserved. |
| 04 Untrusted routing | Discovery without trusting; try a normal send to an unpaired alias. | No trust or content delivery induced by discovery. |
| 05 File A→B | Android Choose files; select a synthetic file; verify target; queue. | Only explicit queue sends; actual computer inbox file SHA-256 matches. |
| 06 File B→A | CLI send; on phone inspect Received; Save as into a new local test document. | Export hash matches source; no automatic execution. |
| 07 Text/URL | Send literal text in both directions. Share sheet prefill then Clear draft before repeat and explicit queue. | No data sent on prefill/cancel; saved or copied text exact. No URL automatically opened. |
| 08 Rejection/collision | Queue one item to a paired manually-approved receiver. Decline; repeat with approve. Re-send existing filename in dedicated folder, default Reject. | Pending preview metadata only; no bytes arrive before approval; decline blocks. Existing sentinel digest unchanged; no silent overwrite. |
| 09 Offline/restart | Stop the recipient engine; queue synthetic file; pause it, restart sender with same app data, then resume and restart recipient. | Queue and identity persist; paused item stays paused; resume eventually delivers exact bytes. |
| 10 Interrupted large send | On a separate 300 MiB fixture, disconnect intended test route mid-transfer and reconnect. | Exact SHA-256 after retry; to claim byte-resume, separately record verified offset/bytes. |
| 11 Picker cancellation | Cancel Android file picker and Save as picker; check queue/inbox; repeat while sharing a draft. | No new job or auto-send; no success for canceled export. |
| 12 Clipboard | Allow clipboard from chosen peer only. Offer text, pull once; repeat pull; explicitly copy synthetic text. For PNG preview then cancel Save PNG…, make a fresh offer and save. | One-time semantics: no ambient capture/write; cancel saves nothing; explicit saved PNG digest matches; no unrelated clipboard read. |
| 13 QR/camera | Import standard and private QR, inspect without connecting; cancel. Deny CAMERA once, then grant if desired and scan; leave foreground. | No automatic trust; manual entry and PNG remain; scanning stops when leaving app. |
| 14 Revoke/block | Revoke reviewed trust; ensure queued sends cannot transmit to untrusted peer. If available test block then separate unblock. | Revocation rejects delivery; unblock alone never restores trust. Explicit re-pair required. |
| 15 Background/permissions | Deny then grant notification permission, stop/start through tile, opt in to boot only on disposable phone; test rotation and OS background limits. | Service respects OS refusal/timeouts, no guarantee of always-on sharing, no automatic trust. Boot stays opt-in. |
| 16 Inbox receipts | Archive/restore and reviewed forward of a synthetic item to third paired test peer. | Visibility changes are reversible; original bytes remain; forwarded digest matches. |
| 17 Receiving policy | Select Reject, then Rename only if testing a separate sentinel safely. Review per-peer receive policy and metadata options separately. | Explicit reviewed settings; no unapproved file replacement or unintended location. |
| 18 Stale source/selection | Change renderer/picker state or peer between preview and action, then try stale action; repeat with deliberately re-paired name/new fingerprint. | Stale review fails; data does not go to a new identity under the same name. |

Stop both engines at the end. Turn off optional advertising and boot startup.
Archive the redacted report and only remove your own synthetic files. Do not
clear everyday app data to reset a test.

## 4. Extend to an explicit route and platform matrix

Repeat the core manual pairing/send/receive/restart workflow for Wi-Fi LAN,
wired LAN where possible, and an owned private WireGuard or Tailscale route.
For a two-route setup, record the actual chosen endpoint and any observed
retry/fallback. Do not claim route performance from one local connection.

| Target | Additional tests |
|---|---|
| Android 8+ hardware (representative API levels, including 13/15+) | Actual APK install, architecture, `adb shell getconf PAGE_SIZE` if explicitly using adb, background restrictions, camera/SAF, share sheet, rotation, stale picker, file-provider collision. |
| Native macOS, Windows, Linux installed UI | Wails runtime, native file chooser cancel, clipboard literal copy, drag/drop, OS key store, closing GUI without stopping engine, optional camera and tray/session shortcuts. |
| Terminal / headless | Real terminals at normal and narrow dimensions, no OS clipboard fallback over SSH, manual network diagnosis, exact-pinned source and file review. |
| Browser on a different private device | Trusted certificate matching private IP, handle wrong/untrusted cert by stopping, download hash, limited download and expired links; independent upload token, max 64 MiB, no automatic execute. |
| One-way sync (two CLI peers) | Disposable sender/receiver trees, grant, preview no writes, apply hashes, destination-only sentinel survives default sync, revoke and deny further writes. Reviewed guarded new-name publication only on supported filesystems. |
| Optional SCP / rsync | Explicit own SSH config and host-key checking, dry run where supported, intended confined destination; actual digest after transfer. |

See [V1 hardware acceptance](V1-HARDWARE.md) for further benchmark,
interface and filesystem coverage. Do not infer a hardware result from
compilation, a test double, an emulator or an independent test on a different
commit. Automatic OS-wide provenance-safe clipboard capture and atomic digest
compare-and-replace for ordinary existing-file sync are open engineering gaps,
not just missing hardware results.

## 5. Developer / repeatable tests

On a clean checkout of the exact release tag, with the pinned or documented
toolchains and dependencies:

```sh
go version
go vet ./...
go test ./...
go test -race ./...
./scripts/check.sh
```

`scripts/check.sh` runs root Go vet/races/build and isolated real loopback
CLI/daemon, browser, restart, peer book, route fallback, clipboard offer and
Linux terminal tests; it asserts actual outcomes. It also uses host Android
driver tests. On Linux, install Python dependencies needed by the paired
terminal fixtures. For the focused paired TUI journeys:

```sh
bash tests/rc/run.sh
```

Follow [Desktop developer checks](../apps/desktop/README.md) for separate
Wails module/TypeScript, mock Chromium and native bridge testing: root Go
tests do not cover the separate desktop module.

### APK verification and Android native smoke

Build locally as described in [Android build](../mobile/README.md#build).
To independently check an APK with Android SDK build-tools 35.0.0 and
host readelf/unzip/sha256sum:

```sh
ANDROID_HOME=/path/to/android-sdk ./mobile/android/verify-apk.sh /path/to/app-debug.apk
```

Check the printed signature, package and zip/native ELF alignment. Verify the
SHA-256 independently against the published checksum; this does not test
installation or native behavior. APK 16 KiB alignment is not proof of a
physical 16 KiB runtime pass.

The [Android CI workflow](../.github/workflows/android-check.yml) has a
separate optional native-launch smoke dispatch on a fresh emulator. Consult
[Android emulator instructions](../mobile/README.md#repeatable-local-emulator-smoke)
for an explicitly chosen disposable AVD and the operator-driven two-way
fixture. The test requires local ADB, matching APK digest and a debug build;
it refuses a pre-existing app package. Do not give it a personal device.
For a physical disposable device the interactive
`bash mobile/android/smoke-device.sh TEST_DEVICE_SERIAL DEBUG_APK`
requires operator consent before installation or launch, and prints manual
checks. These harnesses do not replace the physical route matrix.

Host smoke-driver cases alone (no Android runtime):

```sh
go build -buildvcs=false -o /tmp/medrop-share ./cmd/share
go build -buildvcs=false -o /tmp/medrop-shared ./cmd/shared
SMOKE_CLI=/tmp/medrop-share SMOKE_DAEMON=/tmp/medrop-shared \
  PYTHONDONTWRITEBYTECODE=1 python3 -m unittest discover -v \
  -s mobile/android -p 'test_smoke_emulator.py'
```

Use temporary binaries and state paths unique to your run, and clean up only
your own fixtures. On Windows, adapt executable and temporary paths.

## 6. Submit a useful report

Copy this template. Report a single failure per issue, with exact source
revision and APK checksum. For ordinary defects, use
[GitHub issues](https://github.com/moneytosms/MeDrop/issues); security
vulnerabilities should follow the separate [security reporting path](../SECURITY.md).

```text
Preview tag / source commit:
APK SHA-256 / package version / architecture:
Tester/date:
Phone model (no serial) / Android version / page size if measured:
Peer OS/architecture and exact source:
Filesystem and document provider:
Route category (private LAN, private VPN, wired; no real addresses):
Test IDs:
Expected behavior:
Actual behavior:
Result: PASS / FAIL / BLOCKED / NOT RUN
Minimal reproduction:
Synthetic source and received SHA-256:
Collision sentinel before/after SHA-256 (if applicable):
Redacted timing/error details:
```

Do not attach daemon state, peer fingerprints, private capability URLs,
tokens, QR cards, OS clipboard contents, user identifiers or raw personal
logs. Report measured throughput or resume statistics only with an actual
repeatable workload and method, not a progress estimate. See
[BENCHMARKS.md](../BENCHMARKS.md).
