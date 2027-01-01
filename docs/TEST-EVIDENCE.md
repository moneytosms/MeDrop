# Verification evidence

This log distinguishes locally executed checks from CI configuration. Require a
real receiver and an observed inbox file before calling a transfer verified.
Cross-compilation is build verification only, not runtime coverage.

Each entry keeps its original scope. An entry is not a claim about a newer
source revision.

## Passed on Linux x86-64 with Go 1.25.5

- Built `./cmd/share` and `./cmd/shared`, then ran
  `python3 tests/smoke.py --cli PATH_TO_CLI --daemon PATH_TO_DAEMON`.
  The harness started two real processes on ephemeral loopback addresses,
  verified that an unauthenticated local request got HTTP 403, paired both
  certificate identities via CLI, sent a 2 MiB file and compared the actual
  received bytes, delivered text in reverse, exercised local sync dry-run and
  apply without deleting the receiver-only file, stopped both processes,
  restarted both with existing state, and observed delivery of a persisted
  queued file. The 2 MiB case took 1.165 s from enqueue through test-side byte
  comparison in this single run; that is not a throughput benchmark.
- Parsed the macOS LaunchAgent example with Python `plistlib` and parsed the
  workflow YAML. `systemd-analyze --user verify` accepted the Linux sample
  with its executable path replaced by the verified temporary daemon binary.
  These are syntax/configuration checks, not native service or hosted CI runs.

- `go test ./...` exited 0: browser and private HTTPS/upload tests, client
  authorization checks, compatibility argument checks, core peer/restart/resume
  tests, discovery policy tests, local sync including block reuse, terminal
  client tests, and host-side mobile bindings. Root Go test scope does not
  include the separate desktop Go module.

- Go vet and the race-enabled root-module Go test suite both exited 0.
- Core CLI and daemon cross-compiled for Linux arm64 and macOS arm64 (not executed there).

## Phones without a shared network, 2027-01-01

Two Android 15 emulators with simulated Wi-Fi, the release APK, by script. The card was
read from a screenshot and handed to the other phone by a test hook that is not in the code.

- No shared network: the second phone joined the first one's Wi-Fi Direct group, both
  showed the same digits about 12 s after the scan, and they paired.
- The same two, paired, with Wi-Fi networks forgotten: connected again within 9 s, with no
  digits. A 200 KB picture then reached Downloads in 0.21 s.
- **A phone without MeDrop** with no network: the other phone, MeDrop closed, joined with
  the name and password from the first code, loaded the page (HTTP 200), and the sender moved on to the second code.
- On a shared Wi-Fi, 100 pictures of 20 KB took 0.8 s to send and 3.5 to 4.7 s until the last
  was in Downloads. All 100 had matching SHA-256.
- With a shared Wi-Fi they paired over it in 4 s and opened no link.

- A touch, simulated by swapping the real NFC payloads through files: both showed the card,
  paired after **Connect** on each within 3 s, touched again without a question, and
  **Not now** ended it on both.

Not verified: NFC, the animation and the touch spot on a real phone, Wi-Fi Direct between
real models, college Wi-Fi, scan speed with a real camera, and an iPhone joining the link.

## Not established by this smoke

Physical LAN, WireGuard, Windows/macOS native runtime, Android app packaging
and real-device behavior, and real cross-network browser interoperability
are not tested by two loopback daemons. A proper user acceptance run is still
needed on each supported platform and interface. Test keys and fixture files
were temporary and are not included.

## Additional cross-platform build and desktop bridge evidence

- The CLI/daemon cross-compiled for Windows x86-64 and macOS ARM64 as well as
  Linux ARM64. Those binaries were not executed on the target systems.
- The production React frontend built with strict TypeScript checks and
  Vite. A Wails Windows x86-64 production cross-build produced a PE32+
  executable; native GUI launch was not tested.
- The desktop bridge race run passed three cases, including a live test against
  two Linux daemon processes. It paired the two peers, transferred exact UTF-8
  text, read it through the confined inbox, and revoked the peer.
- A clean extraction of a source ZIP passed core `go test ./...` and
  `go vet ./...` with dependencies pre-cached and the module proxy disabled.
- Built the Go Mobile AAR with Go 1.26.12, Corretto JDK 21, Android SDK
  35 and NDK r27c. The archive contains Java bindings plus native
  `libgojni.so` for ARMv7, ARM64, x86 and x86-64. The host mobile bridge
  tests also passed a real authenticated transfer between daemon instances.
  An AAR build by itself does not establish APK or phone behavior.
- Attempted Android Gradle 8.11.1 debug APK build after successfully producing
  the AAR. The Gradle JVM failed to reach the Maven repositories
  (`java.net.SocketException: Network is unreachable` while resolving the
  Android Gradle Plugin 8.9.1). APK assembly, Kotlin compilation and
  physical-device use are therefore not verified.

## Native remote sync (loopback)

Rebuilt both Linux binaries with cached Go dependencies and the module proxy
disabled. `tests/smoke.py --native-sync` passed with real processes and CLI:
pre-grant denial, non-mutating preview, exact receiver bytes, no deletion of
unrelated files, zero literal bytes for unchanged data, parallel requests,
and denial after revoking the grant. A shifted 2,097,176-byte fixture sent
24 literal bytes by CLI accounting, excluding framing, signatures and TLS.
This is local functional evidence, not WAN performance or a platform-wide
runtime claim.

After remote sync was added, cached local `go vet ./...` and
`go test -race ./...` both passed again on Linux.

## Continued V1 validation

- `go vet ./...` and `go test -race ./...` passed again after native
  sync, watcher, QR, Android parser and binary stream changes.
- Fresh CLI and daemon binaries passed `tests/smoke.py --native-sync`
  on Linux. Receiver verified all bytes of a 2 MiB shifted file whose
  update used only 24 literal bytes; this excludes framing and TLS bytes.
  Before-grant/revoked denial, no writes on preview, atomic per-file
  concurrent writes and preservation of unrelated files passed.
- In a separate live watcher step, resuming an opt-in watch caused a
  receiver update without a client sync call; metadata reported success
  and removal persisted. Core race tests also verified that paused state
  survives restart and that failure applies bounded retry backoff.
- A real binary stdin submission containing NUL and non-UTF-8 bytes
  arrived byte-exact; spool cleanup after durable completion and discard
  of a terminal queue entry did not delete the receiver's copy.
- Exported PNG and pairing-card text from a real daemon. The decoder
  matched the daemon's address and full fingerprint and did not create
  trust. Pasted-card API tests passed. Neither a native camera scan nor
  live Tailscale provider status was exercised.
- Wails bridge race tests passed (including paired transfer and an
  explicit local daemon launch), and the refreshed Windows production
  cross-build and React production bundle passed. Native tray/UI remains
  unverified. An optional Linux AppIndicator helper passed syntax,
  help and invalid argument checks only.
- Retried the APK build with official repositories and an isolated
  cache. Android Gradle Plugin resolution still failed before Kotlin
  compilation. Android NSD and Compose need APK and phone validation.
- Rebuilt the AAR again from the updated project using `mobile/build-android.sh
  --aar-only`. ZIP validation passed, all four native ABIs were present,
  and the generated Java binding included `inspectPairCard`. This does
  not override the unresolved APK/real-device gate.

## Extended cloud verification

- Ran `scripts/check.sh` with Go 1.25.5 and cached modules, module proxy
  disabled. This runs vet, race tests, IPv4 native-sync smoke, and HTTPS
  browser-share protocol tests against freshly built Linux binaries.
- Ran the same native-sync smoke over IPv6 loopback (IPv6 peer sockets, not
  just IPv6 string parsing). It again verified the exact 2 MiB receive,
  restart recovery, grants, delta reuse, and watch updates. Scoped IPv6
  endpoint formatting and mismatched discovery interface rejection have
  separate tests. There was no routable IPv6 interface or virtual network
  administration on this cloud computer for live link-local discovery.
- Held a queued transfer through an actual daemon restart under the race
  detector; after restoring the peer the payload stayed undelivered while
  paused and arrived byte-exact after explicit resume. The active worker
  honours cancellation during hashing and transport.
- Direct CLI checks exercised actual two-daemon text delivery, plain and
  JSON inbox retrieval, and the missing-key exit code. A real PTY opened
  the live TUI inbox and quit with exit zero. The folder picker and all
  queue controls were not exercised via the PTY in that check.
- The public browser-share CLI served byte-exact download and range
  responses, rejected an untrusted test cert and cross-origin upload,
  accepted a form upload over a trusted local TLS connection, and refused
  a second use of the same upload link. These were real local sockets.
  The optional `tests/browser_share.py --browser PATH` also drove the real
  Chromium file input and clicked through form submission, checking exact
  resulting bytes and the receipt. This reproduced a real form rejection
  under the previous no-referrer policy; same-origin referrers fixed it
  without accepting cross-origin requests.
- The React desktop bundle passed a real headless Chrome interaction test
  using a mock native bridge. Separately the Go bridge race tests used
  real Linux daemons for clipboard delivery, safe inbox readback and
  discard. The Windows x64 executable was cross-built, not executed.

- Two Linux amd64 binary packages built from one frozen source snapshot
  were byte-identical. SHA-256 verification, extraction, and native-sync
  smoke using the extracted binaries all passed. No user systemd manager
  was running, so service install and autostart were not exercised.
- Extended Linux loopback smoke verified independent SHA-256 equality for
  1, 100 and 256 MiB payloads. Daemon peak RSS was 10.3 MiB sender / 11.0
  MiB receiver; other cloud builds were running. See [benchmark
  context](../BENCHMARKS.md).
- Rebuilt the Android Go Mobile AAR after discovering that its previous ELF
  files used 4 KiB alignment. ZIP validation passed and every ELF LOAD segment
  on all four supported ABIs reports 16 KiB alignment (`0x4000` with
  `readelf -lW`). The host Go Mobile bridge also verified identity, pairing
  and the offline queue survive session restart. Neither alignment nor the
  host bridge is Android runtime evidence.
- Gradle 8.11.1 with a full JDK 21 and SDK 35 ran
  `:app:assembleDebug` successfully: all 35 actions executed, including
  Kotlin/Compose compilation, resource linking, dex merging, native
  library packaging and APK assembly. The APK archive passed ZIP
  integrity, SHA-256
  `a1ba2d7c574f9edd92c6c5a93d098ddb94ea910a5a0c4f98b24289cc7f5bfe50`.
  This was a debug build, not a device run or a release signing result.
  APK Signature Scheme v2 verification passed with the debug signer.
  `zipalign -c -P 16 -v 4` passed; every packaged JNI ELF's LOAD segments
  retained 16 KiB alignment. Manifest inspection verified the launcher,
  min SDK 26 and target SDK 35, and all four intended ABIs.

## Dec 20 cloud continuation

- A fresh Go build ran the two-daemon CLI smoke over IPv4 and IPv6 loopback.
  Per-job expiration was set, cleared, set again, and survived an actual
  sender restart. The expired payload was not delivered when the peer came
  back; discarding its record left the original source untouched. Queue
  deadline boundaries and rollback on a failed metadata save also passed.
- The desktop bridge repeated a real two-daemon transfer with a synthetic
  clipboard. Focused forwarding started from a baseline and delivered one
  safe copy; duplicate, oversized and recognizable private-key inputs did
  not enqueue copies. A stale destination fingerprint was rejected. This
  did not read a user's clipboard or exercise native OS clipboard runtime.
- Linux tray launch/controller tests passed with literal argument handling
  and child-process cleanup. macOS AppKit and Windows WinForms tray helpers
  are implementation-only here; native tray APIs were not exercised.
- Remaining physical-device, native UI and installer acceptance is not
  covered here. None of those tests was ticked off on the basis of a Linux
  loopback run.
- The clean local Go validation script passed (vet, full root-module race
  suite, IPv4 smoke, HTTPS protocol smoke). A separate IPv6 smoke passed.
  Chromium desktop interaction testing used the mocked Wails bridge.
- The repeated authenticated loopback benchmark recorded five workloads,
  three runs each. All 15 transfers passed independent SHA-256 checks.
  The report includes raw samples, median/range, high-water RSS and binary
  hashes. No LAN/VPN throughput or p95 claim is made from these samples.
- The Windows x64 portable archive cross-built on Linux and passed ZIP and
  SHA-256 validation. The macOS LaunchAgent template parsed. Native startup,
  installation and product signing are still separate checklist rows.
- A controlled real TCP interruption test cut the synthetic direct TLS stream
  after 2 MiB of sender ciphertext (end-to-end TLS was not terminated).
  Before retry the receiver had at least 1,708,032 staged bytes and had
  published nothing. It then received the exact 8 MiB fixture in 3.487 s
  from cutoff to inbox observation, with 6,319,094 sender ciphertext bytes
  forwarded after the cutoff. Less than the original 8 MiB was resent
  including TLS overhead. This was loopback, not a real LAN/VPN link loss.
- Android gained an explicit notification permission action and queue
  pause/resume controls. Current Go Mobile host race tests and a mocked ADB
  invocation of the disposable-device smoke harness passed. The updated Go Mobile AAR passed ZIP integrity and all four ABIs again
  had 16 KiB-aligned ELF segments. The Dec 19 APK does not cover these changes; mark this revision build-pending until the
  integrated Android build completes, and leave hardware cases unchecked.

## Dec 20 next V1 batch

- A fresh CLI/daemon pair verified that an ordinary directory send omits
  dot-prefixed descendants and `share send --include-hidden` includes them.
  Explicit individual dotfiles still work; symlinks remain rejected. This
  option is about dot-prefix names, not Windows hidden attributes.
- `python3 tests/linux_user_service.py` exercised the installer against
  isolated user config and a synthetic user manager. Installation performed
  only daemon reload, not enable or start. Duplicate installs and removing
  unmanaged/symlinked units were rejected. Uninstall preserved state.
  This host cannot start a real user systemd session, and the current
  `systemd-analyze` invocation failed because `/run/systemd` is read-only.
- Native remote sync with `--exclude` ran through the CLI against two
  real daemons. Dry-run made no receiver writes; actual apply skipped a
  matching subtree, preserved an already-existing excluded file unchanged,
  and copied the included file. A legacy client request with no exclusions
  does not need the new field.
- Desktop Save As passed the race-enabled bridge test with a real received
  daemon inbox payload. Unit tests covered tampering, symlink inputs and
  no overwrite. Chromium exercised the rendered Save as action with a
  mocked bridge. A native chooser and native filesystem behavior still
  need target OS testing.
- The V1 batch passed fresh `go vet ./...`, root-module Go race tests,
  IPv4 and IPv6 smoke, and real loopback TCP interruption and recovery.
  Two Linux x64 archives rebuilt byte-for-byte; the extracted package's
  checksum passed and its included user-service helper rendered a
  loopback-only unit. No actual service was started during these checks.
- Before the concurrent Go transfer/sync additions, the Android bridge
  was rebuilt from the recovered version-6 source with all four ELF ABIs
  aligned to 16 KiB. The new `mobile/android/verify-apk.sh` passed against
  the known Dec 19 debug APK. This is not proof of the current final APK.
- Updated Dec 20 Android notifications and queue UI compiled from current
  Kotlin sources with an AAR rebuilt from the recovered v6 Go baseline.
  A warmed lock-isolated offline Gradle run completed `:app:assembleDebug`
  in 4m 39s. The APK is 63,003,107 bytes with SHA-256
  `2438caa5973e1fca2ca6a2e51d7a52b0799668a323c276a9ef5e0b991c16dc79`.
  V2 debug signature, ZIP integrity, 16 KiB APK and ELF alignment on
  arm64-v8a, armeabi-v7a, x86 and x86_64 passed. Binary-manifest inspection
  confirmed `POST_NOTIFICATIONS` and `FOREGROUND_SERVICE_DATA_SYNC`.
  The APK did not contain the current wake's later Go transfer/sync additions,
  was not installed, and is not a signed production release.

## Dec 20 device trust and organization

- The CLI peer book survived daemon restart, rejected unknown members,
  dropped favorites and group members on revoke (including before re-pair
  with the same fingerprint), and did not create any transfers. Race tests
  exercised stale permission edits and pinned revoke denial, plus preservation
  of current routes on a permission-only update. Graphical group management remains open. The group send path is verified
  separately below.
- A fresh real Linux terminal PTY paired a synthetic fingerprint only after
  explicit confirmation (not by Enter), set incoming permissions to deny by
  default, then saved an explicitly selected file permission and revoked only
  after a separate confirmation. These actions used disposable daemon state;
  no discovery trust or user devices were used.
- `scripts/check-parsers.sh` ran two short Go property tests with two
  workers each. Pair-card parse/encode round trips exercised 50,091
  inputs; manifest reads stayed within the authorized synthetic fixtures
  across 1,765 inputs. All passed. This is bounded defensive parser
  testing, not an independent security audit or a claim of exhaustive coverage.
- Android now shows the selected trusted device's complete saved
  fingerprint and effective incoming permissions, and validates the
  full hexadecimal fingerprint before enabling initial confirmation.
  The host bridge race test passed. Actual Android permission and revoke
  workflows remain separate device acceptance checks.
- Desktop pairing-card preview, rejection of duplicate fields, clearing
  stale confirmation on edits, and confirmed pairing were exercised in
  Chromium using a mocked native bridge. The desktop Go bridge race suite
  passed seven tests against fresh daemon binaries. Image capture, native
  WebView, and one-time pairing are not covered by this result.
- Integrated `scripts/check.sh` ran to completion with Go vet, root race
  suite, real IPv4 delivery/native sync, HTTPS browser-share protocol,
  controlled TCP interruption/resume, synthetic Linux service install
  lifecycle, peer book, and Linux terminal trust workflows. The Windows
  x64 production Wails executable cross-built; it was not natively run.
- Explicit `share send-group --yes` delivered the same independently
  verified SHA-256 payload to two separate receivers, with three real
  loopback daemons. No job was created before explicit confirmation.
  A separate failure-path test reported accepted and rejected members
  without an automatic retry or a claim of atomic fan-out.
- The Android Go Mobile AAR was rebuilt from the recovered v9 Go source,
  including the prior transfer/sync additions but not this batch's new
  peer-book and group-send changes. All four ABI ELF alignments and ZIP
  integrity passed; the current Kotlin APK rebuild is separate.
- Dec 20 14:32 IST: the updated Android trust and permissions UI built
  in an isolated, offline Gradle run with the recovered v9 Go transfer/sync
  sources (before this batch's peer-book/group additions). Debug APK size:
  63,108,707 bytes. SHA-256:
  `71e699e86ab11ea311226f19b28192393a1b2bbde1de765fb9c819ba695941ab`.
  The reusable verifier passed v2 signature, archive integrity, application
  metadata, and APK/ELF 16 KiB alignment on all four ABIs. This verifies a
  debug artifact only, not Android permission dialogs, runtime, or signing
  for release.

## Dec 20 explicit clipboard and pinned-client batch

- A fresh, three-daemon CLI test started with a reachable IPv4 candidate
  holding a different certificate identity. No payload reached that device.
  The authenticated transfer used the intended IPv6 alternate; both
  independently hashed payloads matched. After sender restart the newly
  preferred route and persistent peer identity were retained. All hosts
  were synthetic loopback processes, not real LAN or VPN interfaces.
- Focused race tests checked stale desktop favorite writes and removals:
  those are rejected when the current alias has a different fingerprint.
  No favorite operation authorizes a transfer.
- Native peer sync consumed a bounded, sender-only ignore file alongside
  a command-line exclusion. Real CLI dry-run and apply preserved existing
  excluded recipient files. Receiver grants/no-delete remained independent;
  hidden paths are still denied remotely.
- Android host binding race tests passed a current live pinned-control
  regression: duplicate add failed, permission-only editing preserved the
  route, stale edits/revokes failed, and exact-pin revoke succeeded. The
  native screens were not exercised on a phone.
- A fresh three-daemon CLI test delivered a memory-only clipboard snapshot
  to the designated trusted peer once. A different trusted peer, replay,
  and revoke/re-pair could not retrieve it. Oversized text was rejected,
  and no snapshot text appeared in the disposable inbox, queue, or state
  files. Deterministic race tests covered expiry and incoming clipboard
  permission. These were synthetic inputs, not anyone's OS clipboard.
- Desktop production bundle and Chromium mock-bridge smoke passed for saved
  favorites/groups, exact-pin favorite changes, explicitly confirmed text
  offers, and a literal pull preview that makes no OS clipboard write.
  Desktop Go bridge race tests and Windows x64 production cross-build
  also passed. Native desktop session behavior remains unverified.
- The integrated root `scripts/check.sh` passed with the new clipboard
  and route-fallback harnesses as well as the existing transfer, sync,
  PTY, group, browser, Linux service, vet and Go race checks.
- Dec 20 15:33 IST: the updated Android pinned pairing, permission-only
  edits and explicit pinned revoke screens compiled in a lock-isolated,
  offline `:app:assembleDebug` (35 executed actions, 3m 1s).
  APK: 63,314,659 bytes; SHA-256
  `350709c6c537129f8a76d4b21bde978ef172c2b2a75bef3f3bcd09a35082ceb4`.
  Two verifier runs confirmed debug v2 signature, metadata, ZIP integrity
  and APK/ELF 16 KiB alignment on all four ABIs. The embedded engine used
  the v12 checkpoint with the clipboard-offer core snapshot; the last
  test/docs refinements and CLI-only ignore-file feature are not claims
  for this APK. Not installed; no Android runtime or release signing claim.

## AirDrop-inspired sharing flow (Dec 20)

- Desktop React source rebuilt under strict TypeScript and Vite, then
  exercised with headless Chromium at 400 × 760 and 1280 × 900 using a
  synthetic Wails bridge. Follow-up runs also passed at 320 × 700 and in
  dark mode at 400 × 760. The smoke checked visible selection, trust vs.
  reachability wording, narrow layouts without horizontal overflow, pinned
  sharing actions and literal rendering. The two layouts were also visually
  reviewed. The real backend was separately exercised with disposable
  daemon processes on Linux; Windows x86-64 production Wails cross-build
  produced PE32+, not a native runtime result.
- Temporary browser receiving keeps the direct attachment and byte range
  behavior. The optional receive screen displays metadata and offers a
  separate Download action. Fresh CLI tests covered the direct link, preview,
  invalid token, trusted certificate, origin checks and exact single-use
  upload. Real Chromium at 320 px populated the browser file input and
  submitted it through the temporary HTTPS page; the
  receiver file matched byte-for-byte. No physical network was involved.
- The CLI clipboard offer now returns a receipt. Focused race tests and
  three real daemons verified cancel-before-pull, denial for stale and
  malformed receipts, one-time consumption, designated sender/recipient
  checks, revocation and no persisted clipboard text. Cancelling is not
  equivalent to recalling content already consumed.
- `scripts/check.sh` passed vet, race tests, fresh CLI and daemon builds,
  resume/route fallback, group send, browser and terminal smoke, and exact
  verified files including native delta sync and offline restart. This is
  Linux/cloud evidence, not a physical device or target-platform matrix.
- The expanded Linux PTY integration test exercised `p → receiver → f`,
  fixture selection and explicit Enter between two real mutually pinned
  loopback daemons. The sender queue and receiver inbox stayed empty before
  confirmation. Exactly one receiver entry then matched all 65,792 binary
  bytes. Pairing confirmation, deny-default permissions, explicit permission
  save and confirmed revoke passed again. Narrow and no-color rendering
  also have Go unit coverage, not a cross-terminal compatibility claim.
- Desktop one-time clipboard cancellation retains just the latest receipt in
  view memory. Wails bridge unit tests verified the exact receipt and handling
  of affirmative, inactive and invalid results. The 400 × 760 and 1280 × 900
  Chromium tests also verified replacing an offer and not claiming cancellation
  when the daemon says the last offer is inactive. This does not recall text
  that a peer previously pulled. No native WebView ran.

To repeat the desktop browser checks, build `apps/desktop/frontend` with
`npm run build`. In that directory run
`BROWSER=/path/to/chromium bash tests/run-browser-smoke.sh --window-size=400,760`
and repeat with `--window-size=1280,900`. Use a Chromium instance dedicated to
test fixtures. The Android and native screens need their own checks, see
[mobile/README.md](../mobile/README.md) and [apps/desktop/README.md](../apps/desktop/README.md).

### Android device-first debug build

Built a fresh Go Mobile AAR from the current checkout, then ran offline
Gradle 8.11.1 `:app:assembleDebug` with JDK 21 and SDK 35. All 35 tasks ran
and assembly succeeded in 2m 15s. On Dec 20 at 16:01 IST the debug APK
was 63,334,571 bytes, SHA-256
`e03bfc54c4e84a082490258ca245cd2b2095cce529ff88ca575a2bcdf867f525`.
`mobile/android/verify-apk.sh` passed ZIP integrity, debug signing v2,
manifest checks, and 16 KiB package and ELF alignment on arm64-v8a,
armeabi-v7a, x86 and x86_64. The device tiles and file/text actions were
compiled; the APK was not installed, rendered or exercised on a phone or
emulator. TalkBack, native sharing, SAF and physical connectivity remain
separate acceptance tasks.

## Live transfer progress and receipt separation (Dec 20)

The progress object appears only during an active send and is never used for
resume or persisted. Race tests check phase, zero-size streams, a resumed
offset that does not count toward current speed, an ETA that expires after a
stall, acknowledged file boundaries, and late reads from obsolete attempts.

With freshly built CLI and daemon binaries, the extended
`tests/interrupted_transfer.py` forced a TCP cut between two real pinned
local peers, resumed through an opaque throttled relay, and read the live
queue through the normal CLI. One run retained 2,080,768 bytes and observed
6,307,840 tentative streamed bytes including that offset, zero acknowledged
bytes, and a positive rate and ETA during the stream. The harness held back
the peer response after the destination file verified byte-for-byte at
8,388,608 bytes: the sender still reported `sending` / `awaiting_receipt`,
with zero acknowledged bytes and no rate or ETA. Only releasing the
response produced `complete`; progress was absent on both queued and
completed records. The intentionally throttled timing is test-fixture
behavior, not a speed benchmark.

Terminal presentation tests verified transient states, absent-progress
compatibility, and stable selected-job identity during refresh. A fresh real
PTY send to two mutually pinned loopback peers delivered all 65,792 bytes
again. The active progress labels were asserted in Go tests, not the PTY.

Desktop Chromium checks with the synthetic Wails bridge passed at 400 × 760
and 1280 × 900. They verified absent/invalid data, all progress phases, separate
peer confirmation, estimates below 100% while sending, and retention of the
chosen device during background refresh. Native Wails runtime is still separate.

An operator-assisted emulator smoke driver now lives in
`mobile/android/smoke-emulator.py`. It requires an explicitly matched,
disposable local AVD, a fresh install with an exact debug APK digest, and
temporary synthetic fixtures. The driver checks persisted queue state around
picker cancellation, share-sheet prefill and Clear draft, verifies native
delivery from each entry point, and compares the reverse-direction explicit
SAF export. It does not execute UI gestures. The operator checks labels and
selection. The cloud environment has no runnable emulator, ADB target, KVM
or binder system device; these are harness capabilities, not executed APK
runtime evidence. See [mobile/README.md](../mobile/README.md) for the commands
and the emulator-versus-hardware limits.

All nine host-only emulator-driver checks passed with fresh Linux binaries,
including a synthetic payload sent and received by two real isolated pinned
daemons through the driver helpers. This covered guardrails, fixture shape,
exact byte comparison and metadata assertions. It did not run ADB, the
Compose surface, the OS share sheet, or SAF on Android.

The integrated `scripts/check.sh` rerun passed Go vet, the root race suite,
fresh CLI/daemon builds, Linux loopback workflows, and all nine emulator
host tests. One competing build run had timed out in the pre-existing
`TestRealPeer` sync probe's 2-second client budget. The correctness-only
test now allows up to 10 seconds per request under load, without changing
production timeouts or test assertions. Three focused race-enabled reruns
of that case passed.

A follow-up desktop bridge run used two freshly built, real Linux daemons.
It verified that explicit text and clipboard sends carry the selected exact
peer identity, reject a stale selection without creating a queue entry, and
accept the current verified selection. The bridge now binds file submissions
in the same path. Native desktop WebView behavior remains untested.
The final desktop source in this batch also cross-built for Windows x86-64
with the production tag and produced a PE32+ executable. Native execution
and Windows shell integration were not tested.

## Inbox export and desktop QR preview (Dec 20)

- Historical interrupted Android build recovered by an isolated rebuild of
  the frozen v16 source ZIP (SHA-256
  `a5625019700d7ac5e571afa4ff1d58f1e1b3c2e84331e8c57f34f340d7f18632`).
  Fresh Go Mobile AAR; Gradle 8.11.1 offline debug build in 1m 49s,
  35 tasks executed. The 63,421,443-byte APK SHA-256 was
  `574723da3988e1507eddf8f1463ee24c18ea357bbddc3d02baad1f96deefa656`.
  APK verification passed version 2 debug signing, manifest, ZIP and
  16 KiB package/ELF alignment across all four ABIs. This is pre-inbox-change
  build evidence, not an installed app or native behavior check.
- The Linux CLI now saves a verified copy from the exact transfer receipt.
  The real two-daemon test exported a binary fixture and compared all bytes
  with the original and receiver copy. It refused an existing destination,
  unknown key, symlinked parent and a same-size digest mismatch. Failed
  attempts did not leave a staging file or replace the prior export. The
  destination needs a filesystem that supports hard links. No cross-OS
  filesystem behavior was asserted.
- Desktop PNG QR preview uses a pinned, bundled offline decoder and the
  authenticated daemon's canonical pairing-card parser. A true QR PNG
  generated by the project CLI for a disposable real loopback daemon was
  decoded in Chromium at 400 × 760 and 1280 × 900 with a mocked Wails
  bridge. Tests also rejected a non-PNG file, reset old confirmation, and
  showed no trust mutation from preview. A separate request against the real
  daemon verified the canonical response and denied unauthenticated access.
  The production bundle carries the decoder license, and a Windows x86-64
  production cross-build produced a PE32+ executable. Native picker,
  desktop WebView, and camera scanning remain untested.
- Android Save as now retains the selected receipt while the system picker
  is open and rechecks size and digest before opening the returned document.
  The same source descriptor is used for both verification and copy, and the
  activity rejects overlapping export pickers. Native rotation and SAF
  behavior still require a disposable emulator or phone run.

The final desktop Go race suite also passed a real two-daemon bridge run:
the Wails Go method returned the intended canonical preview, rejected a
duplicate field, and left the peer list empty until explicit pairing.

The integrated Linux `scripts/check.sh` again exited zero on the final
source (Go vet/race, real loopback workflows, device-first PTY delivery and
nine host-only Android harness tests). The revised CLI also cross-built for
Windows x86-64 as PE32+; no Windows runtime check was performed.

The revised Android Save as and canonical preview code were included in a
second fresh-AAR offline debug build from the latest source. Its APK was
63,423,099 bytes, SHA-256
`16f3318a8927230ed77d75f9c1eeb72ba7a18d5bf40cf115391bb56e9dec2941`.
It passed debug signature v2, manifest, ZIP integrity, package 16 KiB
alignment and ELF alignment on all four ABIs. This supersedes the v16 build
result for the Android source in this checkpoint. Neither APK was installed
or run; Android SAF, rotation, emulator and physical-device checks are open.

### Android offline QR PNG import

A fresh host check compiled the production ZXing decoder helper with Java 17
language compatibility, decoded an actual `share-pair export` PNG from a
disposable live daemon, and matched the printed card text byte for byte.
It checked the 4 MiB boundary, rejected an oversized image and dimension,
invalid signature and truncated header, and rejected a blank image and
inconsistent pixel count. No Android SAF picker, BitmapFactory, Compose
interaction, or camera run is claimed by this host test.

The full Linux regression script passed again, including Go vet/race,
the verified file/clipboard/browser/native sync loopback flows, terminal
device-first send and trust flows, and the nine host-only Android tests.

The fresh offline Android build succeeded with 36 executed tasks. The debug APK
was 63723850 bytes, SHA-256
`8077bc40a46e6b08400492d109369cfc5bd2c6df1ffdaf040a5696d72bbf5fd9`.
APK signature v2, manifest, ZIP integrity and 16 KiB native alignment passed
on all four ABIs; both ZXing notices were present. Installation and runtime
verification remain open.

### One-time clipboard parity

The mobile Go bridge race test used two running loopback daemons. Typed
offer/pull accepted only the selected fingerprint, pull respected receive
permission, and the exact Unicode text arrived once. Replayed pulls,
cancelled offers and stale cancellation receipts were rejected without adding
an inbox item. The CLI integration remained green against three disposable
daemons. Full Linux regression passed after the PTY harness was updated
to respond to the terminal startup probes instead of waiting on a timeout
observed under build contention.

Android adds an explicit confirmation and shows the pull as a foreground
preview before any OS clipboard write. The native clipboard, notification,
picker and lifecycle paths still require the physical acceptance steps. The
repeatable offer/pull benchmark is recorded separately in BENCHMARKS.md.

The production Vite bundle passed Chromium checks at 400 × 760 and
1280 × 900 with a mocked Wails bridge and a real Go-generated QR fixture.
The clipboard check asserted that a pull displays literal markup and makes
no clipboard write before the explicit Copy action; Copy passed the exact
text to the bridge. The browser harness now waits in real time over its
disposable localhost-only DevTools server: the virtual-clock run could
finish before decoding the fixture. Separate live Linux Go bridge race tests
passed, and the new desktop bundle cross-built for Windows x86-64 as PE32+.
No native Windows session was run.

The fresh Android AAR and offline debug APK build passed (36 tasks). APK
size: 63821570 bytes. SHA-256:
`5eae38a666ed39d1079d9cd0c0e53d54daee48eca465b5a63e6b0c4413721f95`.
The debug signature, package and ZIP metadata, and 16 KiB alignment checks
passed across all four Android ABIs. No phone or emulator installation ran.

### Private HTTPS browser download QR

The real CLI exported a PNG for its HTTPS receive screen. ZXing decoded
the PNG to the exact printed download capability plus `?view=1`, not
the separate upload URL. On Linux the PNG had mode 0600. A second share
request targeting the same PNG failed without publishing a link, changing
the file, or leaving a temporary image. Plain HTTP and a TLS certificate
without the listen IP SAN were rejected before publication. The trusted
loopback client viewed the intended file and downloaded the exact bytes.
A separate real Chromium upload from the system file-input control matched
the fixture. This does not verify a phone camera or a route between devices.

The revised CLI cross-built for Windows x86-64; its filesystem behavior was
not exercised on Windows. No APK rebuild was needed for this CLI/browser-only
change.

The final Linux regression script exited zero, including Go vet/race,
real transfer and browser smoke tests, terminal PTY, and nine Android host tests.

### One-use HTTPS downloads

With an attempt limit of two, six concurrent real HTTPS requests yielded
exactly two byte-for-byte downloads and four HTTP 410 responses. Before
that race, visiting the receive page, checking file metadata, and sending
rejected range, conditional, and prefetch requests left both attempts
available. In a separate one-attempt share, a reader closed after reading
one byte; the next request was denied. This exercises client-side early
close, not a physical network interruption.

Headless Chromium at 320 px loaded the one-attempt receive page, clicked the
Download button, wrote the exact fixture, and left the download allowance exhausted.
The ordinary unlimited link still supported a byte range, and the separate
Chromium upload path passed. The tests used disposable loopback state and a
fixture certificate. No cross-device browser, mobile camera, or public host
was used, and no APK was rebuilt for this CLI/browser-only change.

The final Linux script passed Go vet/race and all user-flow regressions,
including six-way TLS download concurrency, native transfer/resume, PTY,
and nine Android host tests.

## Wave 2 and Wave 3 follow-up verification (Dec 21–22, 2026)

- [#119](https://github.com/moneytosms/MeDrop/pull/119) verified exact file
  delivery into the selected per-peer receiving folder through a Linux
  terminal and paired local daemons. Clearing the setting left the delivered
  file in place. The same batch verified the Android pinned PNG/text bridge
  with running Go sessions. Desktop history clearing passed host bridge tests
  and Chromium tests of a production frontend using a mocked Wails bridge.
  The installed desktop confirmation dialog was not exercised.
- [#120](https://github.com/moneytosms/MeDrop/pull/120) added Android foreground
  preview and explicit PNG export to a new system document. The host integrity
  tests covered exact bytes, changed bytes, and invalid size/digest. Android
  CI built and verified the debug APK, including Kotlin and generated bindings.
  This does not prove actual picker interaction or export behavior.
- [#123](https://github.com/moneytosms/MeDrop/pull/123) added the operator-guided
  disposable emulator PNG stage for preview, cancel, exact export comparison,
  and same-name preservation. [#126](https://github.com/moneytosms/MeDrop/pull/126)
  added the separate optional hosted native-launch and blank-trust check.
  The combined host suite passed 17 tests with fresh local binaries and
  synthetic data. Neither the operator-guided emulator stage nor the hosted
  native-launch option has been run on an emulator.
- [#123](https://github.com/moneytosms/MeDrop/pull/123),
  [#126](https://github.com/moneytosms/MeDrop/pull/126), and
  [#127](https://github.com/moneytosms/MeDrop/pull/127) exercised the
  single-name destination check through paired Linux daemon, CLI and
  terminal UI flows. The absent-name case reported metadata without adding a
  queue item or destination file; an existing file stayed unchanged. There
  is no source-content verification, reservation, transfer, or reviewed Apply
  in this check. Physical LAN/VPN and native macOS/Windows interaction are
  not established by these Linux tests.

- [#129](https://github.com/moneytosms/MeDrop/pull/129) exercised a real
  Chromium upload form at 360 px. A 413 response left the inbox empty;
  deliberately returning to the form and choosing a smaller file saved
  exactly one file with the expected bytes.
- [#148](https://github.com/moneytosms/MeDrop/pull/148) exercised the native
  upload form from a built CLI over loopback TLS in Chromium at 360 px. An
  invalid submission did not show sending status. On a valid submission,
  the status appeared and the Send button was disabled while waiting for
  confirmation. With JavaScript enabled or disabled, the server returned
  201 and saved exactly one file with the expected bytes.
- On main commit `c45a880b7e1530601719ea890f943a7ec10f75f9`, a separate
  built-CLI loopback TLS Chromium run at 360 px displayed multiline literal
  text without overflow. Both Copy actions passed the exact displayed
  content to a deliberately denied clipboard mock and showed the manual
  fallback; no real clipboard was read or written. The second loopback
  origin received no request until the explicit Open click, and that
  request carried no Referer header. With JavaScript disabled, the text
  remained selectable, the Open link remained available, and the Copy
  controls stayed hidden. The optional attachment link was present but
  was not downloaded in this run. Neither browser run used physical
  devices or verified cross-device networking.
- [#130](https://github.com/moneytosms/MeDrop/pull/130) verified on two
  paired Linux daemons that an old grant revision cannot revoke its
  replacement, and removing the current grant leaves files intact.
  CLI/TUI contract tests cover a missing reviewed endpoint without falling
  back to name-only removal.
- [#131](https://github.com/moneytosms/MeDrop/pull/131) verified exact
  one-entry history deletion through the Linux desktop bridge. Cancel
  preserved both entries, and confirmation did not change the neighboring
  entry or clipboard configuration. The production UI was tested with a
  mocked Wails bridge, not an installed native dialog.
- [#132](https://github.com/moneytosms/MeDrop/pull/132) exercised one-file
  Apply in the Linux CLI and TUI using real PTYs and two local daemons.
  Pasted confirmation and cancellation wrote nothing; explicit confirmation
  sent the frozen bytes even after the original source changed. Receiver
  tests covered no-replace and stale grant/root rejection. This is not bulk
  Apply or a cross-device test. [#133](https://github.com/moneytosms/MeDrop/pull/133)
  verified platform selection and cross-built the Android arm64 Go bindings
  with reviewed create disabled; it did not build or install a new APK.
- [#134](https://github.com/moneytosms/MeDrop/pull/134) exercised the read-only
  receipt lookup after a dropped reply and receiver restart. It confirmed
  historical creation without retransmitting; canceled and revoked results
  remained unknown. A positive receipt is not current file presence. A
  missing receipt cannot resolve the interval between file publication and
  receipt commit.

- [#135](https://github.com/moneytosms/MeDrop/pull/135) exercised the terminal
  dry-run file list with two local Linux daemons. It showed create, update
  and unchanged estimates and scrolled to a nested relative path without
  modifying a file or a transfer queue.
- [#136](https://github.com/moneytosms/MeDrop/pull/136) exercised the terminal
  display of manual clipboard protocol limits versus a lower configured local
  limit. The Linux terminal test did not read clipboard contents or change
  configuration or queues. It does not establish native watcher support.

- [#137](https://github.com/moneytosms/MeDrop/pull/137) linked an eligible
  preview row to a fresh create review. On two local Linux daemons, choosing
  a row and preparing it wrote nothing. A destination file that appeared
  after preview was refused and preserved. The separate, unpasted Create
  confirmation sent only the verified bytes.

- [#139](https://github.com/moneytosms/MeDrop/pull/139) and
  [#140](https://github.com/moneytosms/MeDrop/pull/140) exercised reviewed
  create-only batches through the Linux CLI and terminal UI with paired
  local daemons. Decline and pasted confirmation wrote nothing. A collision
  preserved the existing destination, retained the already confirmed
  first create, and left the remaining file unsent. This is not a
  cross-network or whole-plan Apply test.
- The [test-only Android run](https://github.com/moneytosms/MeDrop/actions/runs/50894353929)
  built and verified its debug APK. The native step stopped before boot
  because the hosted runner could not access KVM. The draft was closed
  unmerged; native launch, blank pairing and actual device behavior are
  not verified by that run.
- The [test-only macOS probe](https://github.com/moneytosms/MeDrop/actions/runs/50894415539)
  passed on a hosted machine for exclusive publication and the required
  file and directory flushes. The draft was closed unmerged. Production
  reviewed creation has not been enabled on macOS. The prototype alone
  does not prove safe named staging in the presence of extended ACLs, or
  installed app behavior and power-loss recovery.

Open acceptance: installed Android clipboard preview and document export,
rotation or stale picker callbacks, camera, physical Android, installed
desktop dialogs and clipboard behavior, and cross-device LAN/VPN. The
clipboard tests do not establish provenance-safe native automatic capture.

To start the narrow Android launch check, open
[Android build checks](https://github.com/moneytosms/MeDrop/actions/workflows/android-check.yml)
with repository workflow access and manually run the workflow on
`main` with `native_launch` enabled. This is a separate opt-in smoke:
a green run would verify native install/launch and that a blank pairing draft
cannot grant trust, not clipboard export, camera, or physical-device behavior.


### Dec 22 reviewed terminal and desktop continuation

- [#165](https://github.com/moneytosms/MeDrop/pull/165),
  [#167](https://github.com/moneytosms/MeDrop/pull/167),
  [#168](https://github.com/moneytosms/MeDrop/pull/168) and
  [#170](https://github.com/moneytosms/MeDrop/pull/170) exercised exact
  one-entry history removal, pinned receiving-folder review, exact pending
  file-request dismissal, and settings receipt validation. Real paired
  Linux PTYs verified that pasted or stale confirmation does not remove a
  replacement; folder clearing preserved existing files. A mismatched
  settings receipt leaves the draft unconfirmed (including false vs absent).
- [#166](https://github.com/moneytosms/MeDrop/pull/166) and
  [#172](https://github.com/moneytosms/MeDrop/pull/172) continuously check
  the production desktop frontend in hosted Chromium using required real
  v1 and synthetic v3 QR image/text fixtures. Synthetic camera input fills
  a draft and stops the track, while Connect and Trust remain separate.
  No installed Wails camera permission or physical camera claim follows.
- [#169](https://github.com/moneytosms/MeDrop/pull/169) retains same-origin
  only for the active native upload form and no-referrer for success/error
  responses. Real Chromium at 360px with scripts disabled verified 413
  rejection, explicit retry, 201 and exact delivered bytes. Strict Origin,
  one-use behavior and CSP remain unchanged.
- [#171](https://github.com/moneytosms/MeDrop/pull/171) exercises the
  metadata-first synthetic clipboard session against paired loopback
  daemons. Ineligible, baseline, unknown, excluded and sensitive observations
  do not materialize content; policy/pin rechecks prevent stale publication.
  A revoke overlapping an already-started bounded read is not instantaneous
  read cancellation. No installed native watcher was enabled.
- [#173](https://github.com/moneytosms/MeDrop/pull/173) and
  [#174](https://github.com/moneytosms/MeDrop/pull/174) verified more than
  six successive review dismissals through paired CLI PTYs, without
  exhausting four idle reservation slots. In-flight tests leave active
  items unchanged, and collision testing retained the prior confirmed
  create and preserved the destination file. No rollback or replay.
- [#175](https://github.com/moneytosms/MeDrop/pull/175) tests scrolling at
  48x8, narrow and one-line views, full reviewed pin after resize, and
  no daemon call on scroll or blind confirmation.
- [#176](https://github.com/moneytosms/MeDrop/pull/176) adds the
  packaged Linux `tests/clipboard_reviewed_copy.py --require-writer`
  check. Actual paired CLI/TUI verified stale confirmation preserves
  the replacement, pasted approval is inert, and an unavailable local
  writer does not consume the offer. Hosted Linux used a private Unix
  socket and fixed synthetic writer and compared the literal stdin bytes.
  The local sandbox could not create AF_UNIX, so its success subcase was
  skipped there; hosted execution required it. No OS clipboard was read
  or written in these fixtures.
- [#177](https://github.com/moneytosms/MeDrop/pull/177) upgrades the
  desktop development-only toolchain Vite and esbuild to address
  confirmed development-server advisories. Fresh npm audit reported
  zero known findings, the production asset hashes were unchanged,
  and desktop backend and Chromium QR checks passed. This is not a
  claim that all security flaws are absent.

A combined Linux source batch passed `go vet ./...`, `go test ./...`,
`go test -race ./...` and the project integration check script. The
packaged smoke exercised exact 2 MiB transfer, interrupted 8 MiB recovery,
sync delta and no-overwrite, queue and group behavior, browser loopback
TLS, terminal PTY, and 17 Android host tests. These are loopback/software
checks, not physical networking, camera or mobile runtime acceptance.

## Simple sharing, desktop home screen (Dec 24, 2026)

Source `feat/simple-sharing` at `ae93906`, macOS arm64, Go 1.27.4. Temporary
files went under `~/.cache/medrop-tmp` (`TMPDIR`). These checks are software
checks on one Mac with loopback daemons, not two-device network tests.

- `go test -count=1 -v -run 'TestReceivingIsOneSwitch|TestOnlyPrivateNetworksAreUsed|TestHomeWaitsForAChange|TestAbout|TestLyingAbout|TestScan|TestAskingAStranger|TestMatchingCode|TestPairingCanBe|TestPairingByScanned|TestStrangers|TestPairCode|TestReachable|TestOneAccept|TestDecline|TestGrantAdmits|TestLargeFile|TestTail|TestOlderReceiver|TestSourceChanged|TestReceiptFor|TestDamaged|TestSendableName|TestFolderSend|TestHomeScreenReports' ./internal/core/`:
  32 tests passed, `ok` in 16.8 s. Covered: the one Receiving switch and
  private-only addresses, the home long poll, `about` and its rate limit, the
  pairing code and refusals, stranger limits, the Nearby scan, parallel folder
  sends, the tail digest with older receivers, one approval per transfer, odd
  names and skipped links.
- `go test -count=1 -v ./internal/discovery/`: 13 tests passed, `ok` in
  0.36 s, including the bounded /24 host list and the private-only check.
- `npm ci && npm run build` in `apps/desktop/frontend`: build succeeded.
  `npx tsc --noEmit` there exited 0.
- `go test -count=1 -v -run 'TestTurningOnSavesToDownloadsOnce|TestShowReceivedOnlyRevealsListedFiles' ./`
  in `apps/desktop`: 2 tests passed. This needs the frontend build first.
- `BROWSER="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" bash tests/run-browser-smoke.sh`
  in `apps/desktop/frontend`: exit 0, printed `data-qa="pass"` for the home and
  bridge fixtures. This runs in a browser against fixtures, not in the native app window.

Not run: `./scripts/check.sh`, the full `go test ./internal/core` suite and
its race run, and the Python integration scripts. Docs changed in this pass
were checked against the code by reading and by `rg`; no speed numbers were measured.

Not verified:

- Discovery between two real devices: announcements, the Nearby scan and
  Tailscale suggestions on a real Wi-Fi or tailnet.
- Receiving on public Wi-Fi, and on a Tailscale interface, on hardware.
- Pairing between the desktop app on this source and Android.
- Right-click menus in a real Finder, Explorer or Linux file manager.
- Android on a real phone, including the Android 17 local-network permission.

## Merged simple sharing, 8a109a4 (Dec 24, 2026)

macOS arm64 with Go 1.27.4, one Mac, loopback daemons. Scratch binaries and
`TMPDIR` were under `~/.cache/medrop-tmp`.

- `go test -race -count=1 -v -timeout 40m ./internal/core/`: 196 top-level
  tests, 194 passed, exit 1 after 50 s. The two failures are
  `TestDarwinGuardedCreateFDCloneNoOverwrite` and
  `TestDarwinGuardedCreatePairedGrantAndCollision`, both listed as failing on
  macOS before this work. The second reports status 501 for a reviewed create on
  this filesystem. `TestLocalCreateBatchBrokerPinnedForwardingAndAmbiguousStop`,
  also listed as a flake before, passed in this run.
- Built `cmd/share` and `cmd/shared` at `8a109a4`, then ran each script with
  `--cli` and `--daemon` pointing at those binaries. All exited 0:
  - `tests/smoke.py --native-sync`: local authorization, bilateral pairing,
    verified file, reverse text, sync dry-run and apply, offline queue across
    restart, inbox export and refusals, remote sync grants and revocation.
  - `tests/group_delivery.py`: confirmed group send, byte-exact on both daemons.
  - `tests/route_fallback.py`: exact pinned identity on an alternate route; no
    delivery to a different peer.
  - `tests/clipboard_offer.py`: pinned one-time offers, opt-in history, PNG save
    without overwrite; no OS clipboard access.
  - `tests/peer_book.py`: favorites and groups, unknown-peer rejection,
    revoke and re-pair cleanup, no auto-send.
  - `tests/browser_share.py`: limited preview, concurrency cap, one-use upload,
    origin checks.
  - `tests/interrupted_transfer.py`: real TCP disconnect and resume to exact
    8 MiB. This is a functional check, not a timed benchmark.
  - `tests/tui_trust_pty.py`: device-first PTY send to a pinned second daemon,
    pairing confirmation, permission save and revoke.
- GitHub Actions run `51554123375` ("Android build checks", workflow dispatch)
  completed with conclusion `success` at `959110e`, which is in this branch.
- The benchmark table in [BENCHMARKS.md](../BENCHMARKS.md#simple-sharing-rework-one-mac-dec-24)
  comes from a separate single-Mac run and was not repeated in this pass.

Not verified at `8a109a4`:

- Two real devices: discovery (announcements, the Nearby scan, Tailscale
  suggestions), pairing between Android and the desktop app, and transfers
  over a real Wi-Fi or tailnet.
- Android on a real phone, including the Android 17 local-network permission.
- The Android background watcher (`TransferService.kt`, through `HomeQuiet`) on
  a phone. Only its Go binding has a test.
- A person using `share tui` and the Android home by hand. The PTY scripts above drive the terminal, not a person.
- Right-click menus in a real Finder, Explorer or Linux file manager.

## 1.5.0 (Dec 27, 2026)

Speed: [SPEED.md](SPEED.md), both ends on one Linux laptop.

- Go tests with the race detector on macOS. One test,
  `TestSharedTailscaleGrantedPinnedNoTrustMutation`, failed once under the load
  of the full run and passed 120 times on its own.
- 1.1.0 and 1.5.0 engines sent to each other in both directions, including
  resume, folders and approval.

Not verified for 1.5.0: a real Android phone, two real computers, Windows by
hand, sending over the internet, the LocalSend apps and a power cut.

## 1.1.0 (Dec 26, 2026)

Numbers are from single machines on the day, not guarantees.

Between two real computers (a Mac on a Linux laptop's hotspot, both also on one
tailnet, isolated engines):

- Each computer listed the other exactly once. The Linux laptop, whose firewall
  drops everything arriving from the hotspot, saw the Mac 0.1 s after its window
  opened and 2.7 s after the Mac's engine started. The Mac saw the laptop over
  the tailnet at once when its window opened, and 4.9 s after a start.
- After receiving was turned off or MeDrop was quit, the device was gone in 4 to
  16 s.
- Pairing started on the firewalled laptop, then 3 KB and 30 MB both ways,
  intact. The connection stayed inside the Wi-Fi.

Between different networks (this home network and GitHub runners in their data
centers, real public helper servers, the connection layer only):

- Routers that keep one outside port: 21 of 21 connected in 2.3 to 7.8 s, up to
  100 MB each way with matching SHA-256.
- Strict routers, with a new port for each destination: 0 of 4. The file waits.
- Speed: 0.3 to 2.2 MB/s from the Mac's crowded Wi-Fi, mostly 11 to 16 MB/s
  from a wired laptop.

Android, on emulators only (x86-64, Android 15):

- The shipped APK is 16.9 MB, 1.0.0 was 103.5 MB. Cold start 170 to 176 ms
  (median), 1.0.0 took 188 to 194 ms on the same emulator.
- CI installs the shrunk APK, connects it to a real engine and compares the
  SHA-256 of files sent both ways.
- By a script on the same APK: a declined send, a receiver that leaves during a
  16 MB file and returns, no network, sharing a picture, three files and text
  from another app, sharing to a device that is away, the page for phones without
  MeDrop in both directions, LocalSend in both directions and declined, text at
  200%, and an update over 1.0.0 that keeps devices and received items.

On a Windows runner, bytes accepted from a device were counted after it was
removed, blocked, or receiving was turned off: no more in 9 of 9 cases.

Not verified for 1.1.0:

- Tap to send on real phones, with a second phone or a sticker. The steps are in
  [the checklist](../mobile/android/NFC-PHONE-CHECKLIST.md).
- A real Android phone, a phone on mobile data, and IPv6.
- Android 17's local network permission.
- The whole app between two different networks.
- Sending to and from the LocalSend apps themselves.
- The shared clipboard with a person copying in real apps.
- Windows and Linux desktops by hand, notifications, and right-click menus.
