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
Android URI grants. Staged outbound files are retained; there is no automatic
cleanup yet. There is no background clipboard access or accessibility
permission. Starting the engine from the visible app starts an Android dataSync
foreground service. Android can stop it for OS time limits or resource policy;
it is not a guarantee of always-on receiving. Native discovery interoperability, per-peer receiving folders, Keystore-backed identity, and real-device interoperability
are not verified or provided by this slice.

Android 13+ may hide the service notification from the notification shade
without notification permission. Use Stop in the visible app or the Android
active-apps task manager. The app does not start the service at boot.

Find nearby devices performs a 12-second Android DNS-SD search for
`_deviceshare._tcp`. Listed names and addresses are untrusted hints only;
choosing a candidate clears the fingerprint field. Verify the full fingerprint
separately before granting trust. Manual addresses remain available across
subnets and VPNs. Android does not advertise itself through this picker.

In **Pair a device**, choose an exported QR PNG from Files (up to 4 MiB,
1024 × 1024) or paste pairing card text. The PNG is decoded locally using
[ZXing Core](https://github.com/zxing/zxing/tree/zxing-3.5.4/core), without
camera access or a QR service. Both inputs use the shared Go parser. **Use
these details** fills the form without trusting the peer. Compare the full
fingerprint through a trusted channel, then explicitly confirm and tap **Trust
verified peer**. There is no in-app camera scanner.

Run `sh mobile/android/check-qr-host.sh /path/to/core-3.5.4.jar` with JDK 17+
and Go for host checks against a real terminal export. This does not exercise
Android Files, BitmapFactory, Compose, or Activity recreation.

### One-time clipboard text

Choose a trusted device and open **One-time clipboard sharing**. To offer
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
displayed text. Clipboard images and background clipboard sync are not
implemented on Android.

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
