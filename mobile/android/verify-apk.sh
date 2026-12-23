#!/usr/bin/env bash
# Read-only artifact checks; does not install or run the app.
set -euo pipefail
if [[ $# != 1 || ! -r "$1" ]]; then
  echo "usage: ANDROID_HOME=SDK $0 APP.apk" >&2
  exit 2
fi
: "${ANDROID_HOME:?Set ANDROID_HOME to the Android SDK}"
tools="$ANDROID_HOME/build-tools/${ANDROID_BUILD_TOOLS_VERSION:-35.0.0}"
apk=$1
for cmd in apksigner zipalign aapt; do
  [[ -x "$tools/$cmd" ]] || { echo "Missing $tools/$cmd" >&2; exit 2; }
done
command -v readelf >/dev/null
"$tools/apksigner" verify --verbose "$apk"
"$tools/zipalign" -c -P 16 4 "$apk"
unzip -tq "$apk"
badging=$("$tools/aapt" dump badging "$apk")
grep -Fq "package: name='dev.deviceshare.android'" <<<"$badging"
grep -Fxq "sdkVersion:'26'" <<<"$badging"
grep -Fxq "targetSdkVersion:'35'" <<<"$badging"
grep -Fq "launchable-activity: name='dev.deviceshare.android.MainActivity'" <<<"$badging"
# Validate the actual compiled launcher identity, not only source XML.
grep -Fxq "application-label:'MeDrop'" <<<"$badging"
icon_path=$(sed -n "s/^application: label='MeDrop' icon='\([^']*\)'.*/\1/p" <<<"$badging")
[[ "$icon_path" == res/*/ic_medrop_launcher.xml ]]
members=$(unzip -Z1 "$apk")
grep -Fxq "$icon_path" <<<"$members"
# Resource-table names are stable even if AAPT chooses a different implicit
# version qualifier in the archive (the minimum Android API is already 26).
resources=$("$tools/aapt" dump resources "$apk")
for resource in mipmap/ic_medrop_launcher drawable/ic_medrop_mark \
  drawable/ic_medrop_foreground drawable/ic_medrop_monochrome drawable/ic_medrop_status; do
  grep -Fq "dev.deviceshare.android:$resource" <<<"$resources"
done
echo "MeDrop launcher label, icon and native vector resources verified."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
for abi in arm64-v8a armeabi-v7a x86 x86_64; do
  unzip -p "$apk" "lib/$abi/libgojni.so" >"$tmp/libgojni.so"
  readelf -lW "$tmp/libgojni.so" | awk -v abi="$abi" '
    $1=="LOAD" { n++; if ($NF!="0x4000") bad=1 }
    END { if (!n || bad) exit 1; printf "%s: %d ELF LOAD segments aligned to 16 KiB\n", abi, n }
  '
done
sha256sum "$apk"
echo "APK artifact checks passed (not device runtime)."
