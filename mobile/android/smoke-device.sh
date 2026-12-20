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
Record SDK, peer OS, route, APK digest, timings, and exact observed results.
PLAN
