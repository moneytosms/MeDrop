#!/usr/bin/env bash
# Used only on fresh GitHub-hosted emulators; never a local phone.
set -euo pipefail
if [[ $# != 2 || ! -f $1 || ! $2 =~ ^[0-9a-f]{64}$ ]]; then
  echo 'usage: ci-native-launch.sh APK EXPECTED_SHA256' >&2
  exit 2
fi
apk=$1
sha=$2
printf '%s  %s\n' "$sha" "$apk" | sha256sum --check --strict
export LC_ALL=C.UTF-8
export ANDROID_AVD_HOME
ANDROID_AVD_HOME=$(mktemp -d "${RUNNER_TEMP:?}/device-share-avd.XXXXXX")
export ANDROID_USER_HOME="$ANDROID_AVD_HOME/user"
mkdir -p "$ANDROID_USER_HOME"
unset ANDROID_SERIAL ADB_SERVER_SOCKET ANDROID_ADB_SERVER_ADDRESS ANDROID_ADB_SERVER_PORT
adb="$ANDROID_HOME/platform-tools/adb"
emulator="$ANDROID_HOME/emulator/emulator"
sdk="$ANDROID_HOME/cmdline-tools/latest/bin/sdkmanager"
avd="$ANDROID_HOME/cmdline-tools/latest/bin/avdmanager"
serial=emulator-5554
name=device-share-native-launch-api35
image='system-images;android-35;google_apis;x86_64'
cleanup() {
  status=$?
  if [[ -n ${emu_pid:-} ]]; then
    kill "$emu_pid" 2>/dev/null || true
    timeout 10 tail --pid="$emu_pid" -f /dev/null || true
  fi
  if [[ "$status" != 0 && -f "$ANDROID_AVD_HOME/emulator.log" ]]; then
    echo "Emulator synthetic host diagnostics:" >&2
    tail -n 50 "$ANDROID_AVD_HOME/emulator.log" >&2
  fi
  rm -rf -- "$ANDROID_AVD_HOME"
}
trap cleanup EXIT
test "$RUNNER_ENVIRONMENT" = github-hosted
# GitHub-hosted Linux supports hardware-accelerated Android, but
# /dev/kvm may initially lack runner access. Apply the documented
# udev rule only to this ephemeral hosted runner, never a user machine.
# https://github.blog/changelog/2024-04-02-github-actions-hardware-accelerated-android-virtualization-now-available/
if [[ -c /dev/kvm && ( ! -r /dev/kvm || ! -w /dev/kvm ) ]]; then
  echo 'KVM device present; enabling documented runner access'
  echo 'KERNEL=="kvm", GROUP="kvm", MODE="0666", OPTIONS+="static_node=kvm"' | sudo tee /etc/udev/rules.d/99-kvm4all.rules >/dev/null
  sudo udevadm control --reload-rules
  sudo udevadm trigger --name-match=kvm
  sudo udevadm settle --timeout=10
fi
"$sdk" --sdk_root="$ANDROID_HOME" --install emulator platform-tools "$image" </dev/null
accel=off
boot_timeout=600
if [[ -c /dev/kvm && -r /dev/kvm && -w /dev/kvm ]] && "$emulator" -accel-check; then
  accel=on
  boot_timeout=180
else
  echo 'Hardware acceleration unavailable; trying bounded software emulation, not skipping runtime verification.'
fi
echo "Android emulator acceleration=$accel, boot timeout=$boot_timeout seconds"
attached=$(timeout 10 "$adb" devices | awk 'NR>1 && NF')
test -z "$attached"
printf 'no\n' | "$avd" create avd -n "$name" -k "$image"
"$emulator" -avd "$name" -port 5554 -no-window -noaudio -no-boot-anim -no-snapshot -wipe-data -gpu swiftshader_indirect -accel "$accel" -cores 2 -memory 2048 >"$ANDROID_AVD_HOME/emulator.log" 2>&1 &
emu_pid=$!
timeout 1500 python3 mobile/android/smoke-native-launch.py --adb "$adb" --serial "$serial" --avd "$name" --apk "$apk" --sha256 "$sha" --boot-timeout "$boot_timeout"

