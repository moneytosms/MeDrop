# Android

The Compose client uses a Go Mobile AAR built from `mobile/bindings`.
The AAR calls the same Go daemon and authenticated loopback control API as
the desktop CLI. It does not implement a second wire protocol. Android uses
its private app data for identity, queue and incoming data. Backups and
platform cleartext traffic are disabled. Use a personal device and bind only
to a trusted private interface; loopback is the default.

## Build

Install a **JDK** (not just a Java runtime), Gradle 8.11.1, Android SDK
platform 35, build tools 35.0.0 and NDK r27c. The core requires Go 1.25+;
the reproducible Android binding build below uses Go 1.26.12 and a
matching pinned Go Mobile tool pair.

```sh
go install golang.org/x/mobile/cmd/gomobile@v0.0.0-20261210021432-8278c22f72ca
go install golang.org/x/mobile/cmd/gobind@v0.0.0-20261210021432-8278c22f72ca
```

Configure `ANDROID_HOME`, ensure the binaries are on PATH and run from the
repository root. Use standard Go module verification: the build temporarily
adds the matching Go Mobile binding module without changing the core lockfiles:

```sh
./mobile/build-android.sh
```

The debug APK path is `mobile/android/app/build/outputs/apk/debug/app-debug.apk`.
No release signing credentials are included. AARs, APKs and local SDK paths
are intentionally not in source control.

The binding build enables 16 KiB ELF alignment with NDK r27. Before release,
check the `LOAD` segments in each packaged `libgojni.so` with NDK
`llvm-readelf -lW` (`Align` must be at least `0x4000`), and check APK
entry alignment with SDK build-tools `zipalign -c -P 16 -v 4 app-debug.apk`.
These are build checks, not a substitute for testing on a device whose
`adb shell getconf PAGE_SIZE` reports `16384`. See the
[Android page-size guide](https://developer.android.com/guide/practices/page-sizes).


## Interface

The app opens on the home screen. On first run it asks **Receive files here?**
with **Turn on** or **Not now**. The screen then shows **My devices**,
**People**, **Nearby** and **Received**. Tap a person to send Files, a folder or
text. **Turn on receiving** and pairing sit on the same screen.

Pairing starts from a **Nearby** device, **Scan its code** or **Show my code**.
Both phones show the same six-digit code. **Yes, it’s mine** saves the device
without asking again. **Yes, it’s someone else’s** asks before every transfer.
Accept and Decline cover a whole transfer. Nearby devices come from the engine's
scan when announcements do not arrive, and from Android's local network service
browsing while Home is visible and the local-network permission is granted.
Neither grants trust.

The Android 17 **Local network** permission (`ACCESS_LOCAL_NETWORK`) gates
turning on Receiving and nearby pairing. Without it, the app asks first.

### Older screens (Settings → Advanced)

The Preview 5 screens (Devices, Compose, Transfers, Received, Settings) are under
**Settings → Advanced**. They are not the default, and their behaviour is
unchanged.


The Android app opens on **Devices**, with discovered unpaired hints in a separate
Nearby group. Tap a paired device to enter its focused send screen. **Compose**,
**Transfers**, and **Received** are independent pages; tap **Settings** for the
connection and receiving settings. A file shared from another app returns to
the device picker without a preselected recipient.

**Pair a device** (older screens) opens a dedicated method chooser. **Scan QR** recognizes
both identity QR formats and the time-limited private QR. A legacy local-only
offer previews the identity but cannot be redeemed remotely. On a private
Wi-Fi or VPN listener, **Pair with a private QR** can display a new temporary
QR. Manual addresses and saved card imports remain available. Pairing reviews are cleared when
leaving the pairing screen, and closing a private QR flow cancels its listener.
Trust still requires independent full-fingerprint comparison on both devices.

From **Devices**, **Receive on Wi-Fi or VPN** suggests actual assigned private
interface addresses. Choosing one explicitly starts only that listener; Cancel
does nothing. For Tailscale, if Android exposes its CGNAT or ULA interface
address, it may appear in this chooser. The Android client cannot read another
VPN app's peer inventory, so add remote Tailscale peers with a private QR, IP
address or MagicDNS name and port. LAN discovery runs automatically for a short
time when entering Devices; it never grants trust. mDNS advertising remains
optional and is not enabled merely by choosing a VPN address.

On a physical device, check both system themes, narrow portrait display and
enlarged system text. Confirm long names and trust labels remain readable,
the keyboard leaves space for the draft, file and pairing routes stay separate,
and moving between pages never changes a draft's pinned recipient. Verify
leaving a review, QR expiry, and native share/file pickers separately. The
standard Android CI captures synthetic screens and performs the actual native
paired smoke; those checks do not verify behavior on a physical phone.

## Verify on a phone

1. Start the Android engine on the phone's private IP and port. Start the
   desktop daemon on the desktop's private IP and port. Pair bilaterally using
   the verified full fingerprints from both devices (not mDNS names).
2. Use Choose documents or share a file from another Android app; select the
   trusted peer and queue. Verify the desktop bytes. Share text via Android's
   share sheet and verify receipt by the desktop.
3. Send a file and text back to Android. Refresh and use Save as or Copy
   respectively; verify bytes or text. Stop and restart the engine using the
   same app data and check that trust and the persisted queue remain.

Picking a file is explicit. Providers' document content is staged in
app-private storage so offline queue entries do not depend on temporary
Android URI grants. Staged outbound copies are cleaned automatically after
delivery, on engine start and when the queue becomes idle (7-day age limit,
512 MiB total budget, keep the 25 newest completed entries, and a 10-minute
minimum age so in-flight picker results are never touched). **Clear staged
files** in the queue section asks for confirmation and clears non-kept entries
older than 60 seconds. Files referenced by queued, active, paused, failed or
cancelled jobs are always kept because failed/cancelled jobs can be retried.
Cleanup refuses symlinks and entries outside the app-private `outbox` folder;
refused entries are reported in its result summary. There is no background
clipboard access or accessibility permission.

Starting the engine from the visible app starts an Android dataSync foreground
service. Android can stop it for OS time limits or resource policy; it is not a
guarantee of always-on receiving. Optional **Start sharing when this device
boots** is off by default and shown only in **Connection settings**. Turning it
on shows a disclosure that Android 15+ may refuse a dataSync start from boot,
and may stop the service for time or battery policy; the app records a refusal
and never bypasses those restrictions. The receiver manifest declares
`RECEIVE_BOOT_COMPLETED` and a non-exported `BootReceiver`.

A **Quick Settings** tile (API 26+) starts or stops the same foreground service
on an explicit tile tap. It reads the saved listen address and device name,
updates its state from the running engine, and reports when Android refuses the
start; it does not bypass background-start rules or notification permission.
Android 13+ may hide the service notification without notification permission;
the tile shows a Toast reminder and transfers still work.

CameraX scanning, the Quick Settings tile, boot opt-in, NSD registration and
`/v1/config` interoperability with a matching core build require a native
Android build and real-device or emulator checks; they are not verified by the
host-only tests in this slice. Keystore-backed identity is also not integrated.

Find nearby devices performs a 12-second Android DNS-SD search for
`_deviceshare._tcp`. Listed names and addresses are untrusted hints only;
choosing a candidate clears the fingerprint field. Verify the full fingerprint
separately before granting trust. Manual addresses remain available across
subnets and VPNs.

Optional **Advertise this device on the local network** in **Connection
settings** is off by default. When enabled and sharing is running on an explicit
private LAN address (never loopback, wildcard, link-local, CGNAT or public), the
foreground service registers `_deviceshare._tcp` with Android NSD using the
device name and saved listen port. It unregisters on stop, timeout or failure;
loopback-only listeners do not advertise. Advertised names are untrusted hints
and grant no trust.

In **Pair a device → Enter details or import QR → Import an existing QR or card**, choose an exported QR PNG from Files (up to 4 MiB,
1024 × 1024), paste pairing card text, or use **Scan QR with camera**. Camera
scanning asks for the runtime CAMERA permission, shows a CameraX preview, and
decodes Y-plane QR frames locally with
[ZXing Core](https://github.com/zxing/zxing/tree/zxing-3.5.4/core) (no Google
Play services or remote decoder). It maps decoded text to the same canonical
pair-card parser (`InspectPairCard`), stops the camera when the scanner closes,
the app leaves the foreground or the Activity is destroyed, and never
auto-trusts. Denied permission or camera failure leaves PNG and manual text
paths available. The PNG also decodes locally. **Use these details** fills the
form without trusting the peer. Compare the full fingerprint through a trusted
channel, then explicitly confirm and tap **Trust verified peer**.

### Private pairing on Android

A private pairing card differs from a standard device QR. On both devices,
start sharing on an explicit reachable private address. Under **Settings → Advanced**, open
**Pair a device → Pair with a private QR**. Tap **Show my one-time QR** on the
issuing device, then **Scan QR** on the receiving phone; a local
preview appears. The private pairing screen also supports **Scan private pairing QR**. To import a saved private QR PNG, use the advanced import route.
Keep cards off public channels and use them before their deadline.

Importing or scanning alone does not connect or trust a peer. For imported or
pasted text, use **Inspect card without connecting** to review it locally. **Connect using this private card** is a
separate step that contacts the other device; connecting does not trust it.
Compare the full fingerprint with the other device through a trusted channel
before granting trust and receiving permissions. Cancel or wait for expiry if
you are unsure. Camera permission is optional; the PNG and text paths still work
without it.

To check the local flow on a disposable Android device, start with an empty peer
list and a fresh test card:

1. Open the private PNG picker and go back without selecting. No card should be
   filled. Pick the fresh private QR PNG and confirm that it fills only a draft.
2. Inspect without connecting. Compare the displayed fingerprint to the test
   fixture. Cancel without pressing Connect and check that the draft, peers,
   queue and inbox remain unchanged apart from clearing the draft.
3. Repeat with the camera. Deny CAMERA once and verify that the PNG and text
   options remain available. With permission, scan a fresh card, leave the app
   and return, and verify that the camera stopped and no trust was added.
4. On two test devices only, exercise Connect and the separate trust decision.
   Check that a connection never grants peer permissions by itself. Record the
   Android versions, network and device model for this separate check.

The hosted APK and JVM QR checks do not run these Android UI or device steps.

### Receiving settings

While sharing, **Receiving settings** loads the shared daemon's `GET /v1/config`
and saves partial updates through `POST /v1/config` using the bindings'
validated `Session.GetConfig` / `Session.UpdateConfig` methods. Available
controls:

- Conflict policy for an existing destination name: **Reject** (default) or
  **Rename** (distinct name), **Skip** (keep existing) or **Compare**
  (reuse identical content or save a distinct copy). Android does not support
  replacing existing files safely in this build. A previously saved Overwrite
  policy (called `replace` in the shared engine) remains visible and unchanged;
  select a supported policy explicitly before saving.
  Existing destinations are not overwritten.
- Native file and text receiving requires Android 11 (API 30) or newer.
  Android 8–10 (API 26–29) can still send; this build refuses incoming file
  and text transfers rather than publishing unsafely. Saved inbox receipts
  remain available for review and export.
- Optional default receiving folder and per-device receiving folder.
- Preserve modification times and preserve permissions (both default off).

Android validates folder paths before saving: leave empty for the engine
default, or enter an absolute path inside this app's private storage. Android
SAF document trees are not filesystem folders and are not supported for
receiving in this build. Other paths are rejected with a visible message;
empty fields keep the engine default. The form loads the daemon's returned
values and only sends the fields when the user presses a Save button, reporting
daemon errors. If the embedded engine predates `/v1/config`, the section reports
that receiving settings are unavailable.

Run `sh mobile/android/check-qr-host.sh /path/to/core-3.5.4.jar` with JDK 17+
and Go for host checks against a real terminal export and a synthetic private
card, including camera Y-plane decoding with padded rows and interleaved pixels. This does not exercise
Android Files, BitmapFactory, CameraX, Compose, or Activity recreation.

### One-time clipboard text and PNG

Choose a trusted device and open **More actions → One-time clipboard sharing**. To offer
text, type or explicitly paste it into the composer, choose **Offer composer
text** and confirm the named recipient. This does not queue a transfer or
offer any selected documents. Only that device can retrieve the current
offer once within one minute. The offer stays in the engine's memory and
does not become a clipboard history entry or an Inbox item. A new offer
replaces the previous one. **Cancel offer** only cancels the displayed
receipt and cannot recall text already retrieved.

**Pull offered text** requires Clipboard receive permission for that peer.
It first shows a foreground-only literal preview; **Copy full text** is a
separate action. Closing the preview or leaving the app discards the
displayed text.

For a compatible peer's one-time PNG offer, use **Preview offered PNG or
text**, then **Save PNG…** to explicitly create a document through the system
picker. Previewing alone does not save a file or write to the system clipboard.
Android does not implement background clipboard sync.

### Device acceptance

Run `bash mobile/android/smoke-device.sh TEST_DEVICE_SERIAL DEBUG_APK` on
a disposable test emulator or phone. It asks before installing or launching
anything, asserts launcher startup and prints the remaining manual checks.
A debug APK build alone does not verify SAF, the share sheet, notifications
or foreground-service behavior on real hardware.

Android 13+ notification permission is an explicit in-app choice. Denying it
does not opt you out of transfers. Pause/Resume updates the shared daemon
queue, so a paused job stays paused across engine restart; resuming may need
a retry if the previously active connection is still closing.

Run `ANDROID_HOME=/path/to/android-sdk ./mobile/android/verify-apk.sh PATH_TO_APK`
from the repository root to check its signature, ZIP/ELF alignment, package and
launcher metadata, and SHA-256. The script expects Android build-tools 35.0.0
and host `readelf`, `unzip`, and `sha256sum`. This does not check installation or
runtime. For that, use the separate disposable-device smoke harness.

The pairing form shows the stored fingerprint and current incoming permissions
when its name matches an already trusted peer. This is distinct from edited
form values. Changing a permission clears the verification checkbox, so review
the final choices again before applying them.

Android manual pairing only creates a new alias. Use **Permissions** on a
trusted device to change which content it may send without replacing its
saved routes. **Revoke** shows the saved fingerprint and requires a second
confirmation. Both actions fail if the alias no longer matches that exact
fingerprint; refresh and review the current peer before retrying. These
controls require a matching shared daemon.

### Physical Android acceptance

Use a spare phone or disposable test profile with no existing app data and
a separate test peer on an isolated, trusted LAN. Do not replace an existing
install, clear app data, use a personal clipboard or file, or pick a cloud
document provider. Record the commit and verified debug APK SHA-256 before
installation. Use synthetic names and time-limited offers. Leave boot startup
and advertising off and start networking on a private address only when needed.

| Check | Expected result |
| --- | --- |
| Launch | Open **Pair a device → Enter details or import QR** with blank fields. **Trust verified peer** stays disabled and no peer is added. |
| Private QR draft | Cancel **Choose private QR PNG**, then import a fresh synthetic card. It fills only a draft. Use **Inspect card without connecting**, then cancel without connecting. Peer records, queue, and inbox stay unchanged. Repeat separately with **Scan private pairing QR** if testing camera; leaving the app stops scanning. |
| PNG preview and cancel | Separately pair the two test devices by comparing their full fingerprints and enable Clipboard for the chosen peer. On the peer, offer a synthetic PNG with `share clip offer-png PHONE_ALIAS ./fixture.png` and note its byte length and SHA-256. On Android, select that peer, open **More actions → One-time clipboard sharing**, then **Preview offered PNG or text**. The verified dimensions and size appear, but no file is saved. Tap **Save PNG…**, then cancel the picker. No new file, queue or inbox entry should appear. |
| Explicit local save | Make a fresh PNG offer, preview it, and save to a new test filename in local Downloads. Compare the exported SHA-256 to the fixture. For collision coverage, repeat with a disposable same-name sentinel and never approve replacement. Confirm the sentinel's digest is unchanged. If the provider instead creates a numbered sibling, compare the sibling to the fixture. |
| Stale picker | With a fresh offer and **Save PNG…** open, rotate the phone and verify the Activity actually recreated; otherwise mark this check not run. Complete the picker under a new test name. No PNG bytes should be written and no success should appear. The provider may leave an empty document; record it separately. A fresh offer in the foreground should still save normally. |

Record each check as pass, fail, or not run. Include commit, APK SHA-256,
date, phone model, Android version, document provider, network type, fixture
and exported SHA-256, and sentinel SHA-256 before and after. Omit serials,
fingerprints, keys, private card text, and raw UI dumps. Stop the two test
engines and remove only your synthetic fixtures. APK alignment alone does
not establish a device's page size. An APK build, host suites, or an emulator
attempt that cannot reach KVM is not a physical-device pass.

### Repeatable local emulator smoke

The interactive driver uses the exact debug APK and a fresh, explicitly
selected disposable Android Studio AVD. Use a standard AOSP API 35 phone
image with the Files app and local Downloads picker (no Play sign-in needed).
Unlock it and use the default **local** ADB
server. Do not use a remote runner, real phone or everyday app profile.
The driver refuses a pre-existing Device Share package. It installs only
after you type the matching AVD name; the installed app and its synthetic
private data remain afterward for inspection. Use a fresh AVD to repeat.

Build `./cmd/share` and `./cmd/shared` locally. Before installing, verify
the APK built from this checkout using
`ANDROID_HOME=/path/to/sdk ./mobile/android/verify-apk.sh /absolute/path/app-debug.apk`.
That checks the package, signature and alignment. Use its exact SHA-256 below;
the runtime driver requires a debuggable build for the read-only metadata checks:

```sh
python3 mobile/android/smoke-emulator.py \
  --serial emulator-5554 --avd YOUR_DISPOSABLE_AVD \
  --apk /absolute/path/app-debug.apk --sha256 EXPECTED_SHA256 \
  --daemon /absolute/path/shared --cli /absolute/path/share
```

To exercise the private QR PNG picker before the ordinary transfer steps, build
the synthetic fixture generator with
`go build -o /absolute/path/privateqr ./mobile/android/testdata/privateqr` and
add `--private-qr-generator /absolute/path/privateqr` to the command. Use only
the generator from this checkout. It creates a fresh one-minute test card.
Confirm the displayed draft, inspection and cancellation prompts without
pressing Connect. The driver checks that the disposable app's peer list, queue,
and inbox stay unchanged; it does not dump the screen, confirm a connection,
or exercise the camera.

The host daemon and guest app each listen on their own IPv4 loopback.
For Android → host, the app uses Android Emulator’s
[`10.0.2.2` alias](https://developer.android.com/studio/run/emulator-networking-address);
the return path is a temporary port forward on the selected AVD through
the local ADB server. Do not run ADB in all-interface listening mode. The
driver removes the forward, host state, and uniquely named public Downloads
fixtures, including on an ordinary failure. A killed interpreter/device
disconnect can interrupt cleanup; remove any remaining smoke-only forwarding
or files manually.

The driver prompts an operator to use the real Compose UI, document picker,
system share sheet and Save as picker. It automatically checks the exact
APK digest, startup, persisted synthetic pin and permissions, no queue or
delivery from picker cancellation, share prefill, or **Clear draft**, exact native delivery
for both send paths, and a byte-exact explicit SAF export of the return
file. A bounded, read-only `run-as` read inspects only the debug emulator
app's synthetic queue and inbox metadata. The operator checks UI labels,
focus/navigation and disabled states; the script does not automate touch
gestures or assert rendering. This is not real-phone, TalkBack, battery,
background, Android 15 timeout, multiple-file, 16 KiB physical-device,
or LAN discovery evidence. The emulator alias and ADB forwarding exercise
one controlled local route in each direction, not mDNS, cross-subnet routing,
VPN routing, or physical network throughput.

Host-only driver tests (no Android runtime) are available via
`PYTHONDONTWRITEBYTECODE=1 python3 -m unittest discover -s mobile/android -p 'test_smoke_emulator.py'`.
Set `SMOKE_DAEMON` and `SMOKE_CLI` to absolute paths to additionally test
that two real isolated loopback daemons can exchange the synthetic fixture.

Inbox Save as binds the selected receipt while the Android picker is open
and verifies length and SHA-256 before opening the returned output URI.
In a disposable emulator, add two receipts with the same visible name;
rotate the activity while saving the first, and compare the exported digest.
Cancel a picker and then save the second; its digest must match the second
receipt. A changed or unavailable source must not be written. A document
provider may leave the empty document it created through the picker, or a
partial document on write failure; the app does not silently delete it or the
original transfer.

### Local favorites and groups

Open **Manage favorites and groups** and explicitly load the trusted device
book. Only paired identities are shown. Favorite changes review the full
fingerprint; group edits review previous and proposed membership and all pins
before confirmation. These are local shortcuts, not changes to trust,
permissions or transfers. Stale reviewed group membership is rejected;
favorite changes are idempotent pinned add/remove operations. Reload before
repeating an uncertain change. Native Android interaction still needs device testing.

### Scoped application-source inbox

Open **Application-source inbox**, inspect the status, and review enabling one
paired sender. Explicitly designated application text can arrive into one
volatile slot while the engine is running; newer items replace old ones and
expire within 60 seconds. Consent is off after engine restart. Closing the
panel does not pause it: explicitly review Pause to stop consent and clear
the slot. Read reveals only a bounded escaped excerpt from the exact reviewed
generation and digest. Clear acts on that generation only. This does not
capture or write the Android OS clipboard, persist text, record history or
poll automatically. Native Android interaction remains unverified on devices.
