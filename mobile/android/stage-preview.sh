#!/usr/bin/env bash
# Stage an explicitly requested debug-signed Android preview. No publishing.
set -euo pipefail
if [[ $# != 5 && $# != 6 ]]; then
  echo "usage: $0 TAG SOURCE_SHA APK NATIVE_STATUS_FILE OUTPUT_DIR [PAIRED_EVIDENCE]" >&2
  exit 2
fi
tag=$1 source=$2 apk=$3 native_status=$4 out=$5
case "$tag" in v0.1.0-preview.1) version_code=1 ;; v0.1.0-preview.2) version_code=2 ;; v0.1.0-preview.3) version_code=3 ;; v0.1.0-preview.4) version_code=4 ;; v0.1.0-preview.5) version_code=5 ;; v0.1.0-preview.6) version_code=6 ;; v0.1.0-preview.7) version_code=7 ;; *) exit 1 ;; esac
[[ "$source" =~ ^[0-9a-f]{40}$ ]]
[[ "$(git rev-parse HEAD)" == "$source" ]]
[[ -f "$apk" && ! -L "$apk" && -f "$native_status" && ! -L "$native_status" ]]
[[ ! -e "$out" ]]
if [[ "$tag" == v0.1.0-preview.4 || "$tag" == v0.1.0-preview.5 || "$tag" == v0.1.0-preview.6 || "$tag" == v0.1.0-preview.7 ]]; then
  [[ $# == 6 ]]
  [[ -f "$6" && ! -L "$6" ]]
else
  [[ $# == 5 ]]
fi
: "${ANDROID_HOME:?Set ANDROID_HOME to the Android SDK}"
tools="$ANDROID_HOME/build-tools/${ANDROID_BUILD_TOOLS_VERSION:-35.0.0}"
apk_name="MeDrop-${tag#v}-debug.apk"
mkdir -m 700 -- "$out"
cp -- "$apk" "$out/$apk_name"
# Verify the bytes that will be staged, not a parallel copy.
"$(dirname "$0")/verify-apk.sh" "$out/$apk_name" | tee "$out/android-preview-verification.txt"
badging=$("$tools/aapt" dump badging "$out/$apk_name")
certs=$("$tools/apksigner" verify --print-certs "$out/$apk_name")
grep -Fq "versionCode='$version_code' versionName='${tag#v}'" <<<"$badging"
grep -Fxq "application-debuggable" <<<"$badging"
grep -Eq '^Signer #1 certificate DN: .*CN=Android Debug(,|$)' <<<"$certs"
cert=$(awk -F': ' '/^Signer #1 certificate SHA-256 digest: / { print $2 }' <<<"$certs")
[[ "$cert" =~ ^[[:xdigit:]]{64}$ ]]
printf '\nPackage metadata:\n%s\n\nDebug signing certificate:\n%s\n' "$badging" "$certs" >> "$out/android-preview-verification.txt"
printf '\nNative launch status:\n' >> "$out/android-preview-verification.txt"
cat -- "$native_status" >> "$out/android-preview-verification.txt"
if [[ "$tag" == v0.1.0-preview.4 || "$tag" == v0.1.0-preview.5 || "$tag" == v0.1.0-preview.6 || "$tag" == v0.1.0-preview.7 ]]; then
  printf '\nPaired native evidence:\n' >> "$out/android-preview-verification.txt"
  cat -- "$6" >> "$out/android-preview-verification.txt"
  python3 "$(dirname "$0")/preview-artifact.py" stage "$out" "$tag" "$source" "$cert" "$native_status" "$6"
else
  python3 "$(dirname "$0")/preview-artifact.py" stage "$out" "$tag" "$source" "$cert" "$native_status"
fi
