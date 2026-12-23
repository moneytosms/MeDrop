#!/usr/bin/env bash
# Explicitly select a disposable test emulator/phone. No data is cleared.
set -euo pipefail
if [[ $# != 2 ]]; then
  echo "usage: $0 TEST_DEVICE_SERIAL DEBUG_APK" >&2
  exit 2
fi
serial=$1 apk=$2
[[ -r "$apk" && "$apk" = *.apk ]] || { echo "APK not readable" >&2; exit 2; }
command -v adb >/dev/null
adb -s "$serial" get-state | grep -qx device
printf 'Install and launch the debug build on test device %s? [y/N] ' "$serial"
read -r confirm
[[ "$confirm" == y ]] || exit 2
adb -s "$serial" shell getprop ro.build.version.sdk
adb -s "$serial" install -r "$apk"
adb -s "$serial" shell am start -W -n dev.deviceshare.android/.MainActivity   | tee /dev/stderr | grep -q 'Status: ok'
adb -s "$serial" shell pidof dev.deviceshare.android >/dev/null
cat <<'PLAN'
Launch passed. Manually verify using synthetic data only:
1. Start the engine. On Android 13+, deny the optional notification request
   and verify the engine still works. Repeat on a fresh test profile with grant.
2. Pair both ways with a test peer using independently verified fingerprints.
3. Queue a synthetic document while the peer is offline, pause it, restart
   the engine, bring the peer online, and verify it remains paused.
4. Resume. Compare the received file's SHA-256 to the source.
5. Send one test document back; Save as with SAF and compare SHA-256.
6. Send synthetic text via another app's share sheet, then stop the engine.
7. Open Pair a device > Enter details or import QR > Import an existing QR or card > Scan QR with camera. Deny CAMERA first and verify PNG
   and text paths still work; then grant, scan a disposable pairing card, rotate
   the device, press Home while scanning and verify the camera indicator turns
   off. Confirm the scan fills the unverified preview and still needs the full
   fingerprint checkbox and Trust verified peer.
8. With a matching daemon, change conflict policy, default/per-device folder
   (including a rejected non-app path), and preserve options. Verify values
   survive Refresh and an existing-name conflict follows the chosen policy.
9. Queue a file while the peer is offline and verify Clear staged files keeps
   it. Deliver a file, then check that automatic cleanup or Clear staged files
   removes only completed copies and reports errors.
10. Enable Advertise on a private LAN/VPN listener and verify it appears to a
    separate discovery client as an untrusted hint; verify loopback never
    advertises and Stop removes the registration.
11. Add the Quick Settings tile. With notifications denied, tap it to start and
    stop; verify state/label, refusal reporting, and that it never starts after
    a reboot unless opt-in is enabled.
12. Enable Start sharing when this device boots (confirm disclosure), reboot a
    disposable device once, and record whether Android started or refused the
    service. Disable the opt-in and verify a later reboot does not start it.
13. With TalkBack, check notices, device tiles, permission chips, switches,
    checkboxes, the camera viewfinder label and dialogs.
Record SDK, peer OS, route, APK digest, timings, and exact observed results.
PLAN
