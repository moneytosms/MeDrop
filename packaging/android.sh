#!/usr/bin/env bash
# Build and verify MeDrop-android.apk (release build type).
# Never prints signing secrets; deletes any temporary keystore on exit.
set -euo pipefail

EXPECTED_CERT_SHA256=c9cdf0dd14cd3e2ffba4b2021df4f843a978430559302a30228e88f4871d8366

usage() {
  echo "usage: $0 VERSION OUTPUT_DIR [--throwaway-key] [--abis LIST]" >&2
  exit 2
}

throwaway=false
abis="arm64-v8a,armeabi-v7a"
version=""
out=""
while [[ $# -gt 0 ]]; do
  case "$1" in
    --throwaway-key) throwaway=true ;;
    --abis)
      shift
      [[ $# -gt 0 ]] || usage
      abis=$1
      ;;
    -*) usage ;;
    *)
      if [[ -z "$version" ]]; then
        version=$1
      elif [[ -z "$out" ]]; then
        out=$1
      else
        usage
      fi
      ;;
  esac
  shift
done
[[ -n "$version" && -n "$out" ]] || usage

if [[ ! "$version" =~ ^([0-9]+)\.([0-9]+)\.([0-9]+)$ ]]; then
  echo "invalid version: $version (expected MAJOR.MINOR.PATCH)" >&2
  exit 2
fi
major=$((10#${BASH_REMATCH[1]}))
minor=$((10#${BASH_REMATCH[2]}))
patch=$((10#${BASH_REMATCH[3]}))
if (( minor > 99 || patch > 99 )); then
  echo "Android versionCode requires minor and patch <= 99 (got $version)" >&2
  exit 2
fi
version_code=$(( major * 10000 + minor * 100 + patch ))
if (( version_code < 1 )); then
  echo "Android versionCode must be >= 1 (got $version_code for $version)" >&2
  exit 2
fi

: "${ANDROID_HOME:?Set ANDROID_HOME to the Android SDK}"
root=$(cd "$(dirname "$0")/.." && pwd -P)
mkdir -p -- "$out"
out=$(cd -- "$out" && pwd -P)
tmp=$(mktemp -d "${TMPDIR:-/tmp}/medrop-android.XXXXXX")
cleanup() {
  rm -rf -- "$tmp"
}
trap cleanup EXIT

if [[ "$throwaway" == true ]]; then
  ks="$tmp/throwaway.p12"
  pw=$(openssl rand -hex 24)
  keytool -genkeypair -noprompt \
    -storetype PKCS12 -keystore "$ks" -storepass "$pw" \
    -alias medrop -keypass "$pw" \
    -keyalg RSA -keysize 2048 -validity 30 \
    -dname "CN=MeDrop CI Throwaway"
  export ANDROID_KEYSTORE_FILE="$ks"
  export ANDROID_KEYSTORE_PASSWORD="$pw"
else
  : "${ANDROID_KEYSTORE_FILE:?Set ANDROID_KEYSTORE_FILE}"
  : "${ANDROID_KEYSTORE_PASSWORD:?Set ANDROID_KEYSTORE_PASSWORD}"
  test -f "$ANDROID_KEYSTORE_FILE"
fi

ORG_GRADLE_PROJECT_deviceShareVersionCode="$version_code" \
ORG_GRADLE_PROJECT_deviceShareVersionName="$version" \
  "$root/mobile/build-android.sh" --release --abis "$abis"

apk="$root/mobile/android/app/build/outputs/apk/release/app-release.apk"
test -f "$apk"

"$root/mobile/android/verify-apk.sh" --abis "$abis" "$apk"

apksigner="$ANDROID_HOME/build-tools/${ANDROID_BUILD_TOOLS_VERSION:-35.0.0}/apksigner"
cert_out=$("$apksigner" verify --print-certs "$apk")
cert_sha=$(printf '%s\n' "$cert_out" | awk '/certificate SHA-256 digest:/ { print tolower($NF); exit }')
test -n "$cert_sha"
if [[ "$throwaway" == false ]]; then
  if [[ "$cert_sha" != "$EXPECTED_CERT_SHA256" ]]; then
    echo "Android signing certificate SHA-256 mismatch: got $cert_sha, want $EXPECTED_CERT_SHA256" >&2
    exit 1
  fi
  echo "Verified permanent Android release certificate SHA-256."
else
  echo "Verified throwaway CI Android signing certificate ($cert_sha)."
fi

cp -- "$apk" "$out/MeDrop-android.apk"
echo "Built: $out/MeDrop-android.apk"
