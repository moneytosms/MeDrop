#!/usr/bin/env bash
# Read-only artifact checks; does not install or run the app.
set -euo pipefail
abis="arm64-v8a,armeabi-v7a"
apk=""
while [[ $# -gt 0 ]]; do
  case "$1" in
    --abis)
      shift
      [[ $# -gt 0 ]] || { echo "usage: ANDROID_HOME=SDK $0 [--abis LIST] APP.apk" >&2; exit 2; }
      abis=$1
      ;;
    -*)
      echo "usage: ANDROID_HOME=SDK $0 [--abis LIST] APP.apk" >&2
      exit 2
      ;;
    *)
      [[ -z "$apk" ]] || { echo "usage: ANDROID_HOME=SDK $0 [--abis LIST] APP.apk" >&2; exit 2; }
      apk=$1
      ;;
  esac
  shift
done
if [[ -z "$apk" || ! -r "$apk" ]]; then
  echo "usage: ANDROID_HOME=SDK $0 [--abis LIST] APP.apk" >&2
  exit 2
fi
: "${ANDROID_HOME:?Set ANDROID_HOME to the Android SDK}"
tools="$ANDROID_HOME/build-tools/${ANDROID_BUILD_TOOLS_VERSION:-35.0.0}"
for cmd in apksigner zipalign aapt; do
  [[ -x "$tools/$cmd" ]] || { echo "Missing $tools/$cmd" >&2; exit 2; }
done
command -v readelf >/dev/null
command -v go >/dev/null # require actual JNI Go build metadata, not just ELF headers
command -v python3 >/dev/null
"$tools/apksigner" verify --verbose "$apk"
"$tools/zipalign" -c -P 16 4 "$apk"
unzip -tq "$apk"
badging=$("$tools/aapt" dump badging "$apk")
grep -Fq "package: name='dev.deviceshare.android'" <<<"$badging" || { echo "Unexpected package name in badging" >&2; exit 1; }
grep -Fxq "sdkVersion:'26'" <<<"$badging" || { echo "Unexpected sdkVersion in badging" >&2; exit 1; }
grep -Fxq "targetSdkVersion:'35'" <<<"$badging" || { echo "Unexpected targetSdkVersion in badging" >&2; exit 1; }
grep -Fq "launchable-activity: name='dev.deviceshare.android.MainActivity'" <<<"$badging" || { echo "Missing MainActivity launchable-activity" >&2; exit 1; }
# Validate the actual compiled launcher identity, not only source XML.
grep -Fxq "application-label:'MeDrop'" <<<"$badging" || { echo "Unexpected application-label in badging" >&2; exit 1; }
icon_path=$(sed -n "s/^application: label='MeDrop' icon='\([^']*\)'.*/\1/p" <<<"$badging")
# AGP optimizeReleaseResources shortens resource paths (e.g. res/Ab.xml) in
# release APKs, while debug APKs keep res/*/ic_medrop_launcher.xml.
if [[ "$icon_path" != res/*/ic_medrop_launcher.xml && ! "$icon_path" =~ ^res/[^/]+\.xml$ ]]; then
  echo "Unexpected launcher icon path in APK badging: '$icon_path'" >&2
  exit 1
fi
members=$(unzip -Z1 "$apk")
grep -Fxq "$icon_path" <<<"$members" || { echo "Launcher icon entry missing from APK: '$icon_path'" >&2; exit 1; }
# Resource-table names are stable even if AAPT chooses a different implicit
# version qualifier in the archive (the minimum Android API is already 26).
# --values is required so aapt prints the resolved file path (e.g. "res/ZJ.xml").
resources=$("$tools/aapt" dump --values resources "$apk")
for resource in mipmap/ic_medrop_launcher drawable/ic_medrop_mark \
  drawable/ic_medrop_foreground drawable/ic_medrop_monochrome drawable/ic_medrop_status; do
  grep -Fq "dev.deviceshare.android:$resource" <<<"$resources" || { echo "Missing resource in APK table: dev.deviceshare.android:$resource" >&2; exit 1; }
done
# Confirm mipmap/ic_medrop_launcher actually resolves to the badging icon path.
if ! awk -v icon="$icon_path" '
  /resource 0x[0-9a-f]+ dev\.deviceshare\.android:mipmap\/ic_medrop_launcher/ { in_res=1; next }
  in_res && /^[[:space:]]*(spec )?resource / { in_res=0 }
  in_res && index($0, "\"" icon "\"") { found=1; exit }
  END { exit !found }
' <<<"$resources"; then
  echo "mipmap/ic_medrop_launcher does not resolve to '$icon_path'" >&2
  exit 1
fi
echo "MeDrop launcher label, icon and native vector resources verified."
# APK must ship the exact upstream SQLite driver license from source.
license_member=assets/licenses/go-sqlite3-LICENSE.md
[[ "$(grep -Fxc "$license_member" <<<"$members")" == 1 ]]
unzip -p "$apk" "$license_member" | cmp - "$(dirname "$0")/app/src/main/assets/licenses/go-sqlite3-LICENSE.md"
echo "Embedded Android native SQLite driver license verified."

IFS=',' read -r -a expected_abis <<<"$abis"
for i in "${!expected_abis[@]}"; do
  expected_abis[$i]=$(printf '%s' "${expected_abis[$i]}" | tr -d ' ')
done
actual_abis=$(printf '%s\n' "$members" | awk -F/ '/^lib\/[^/]+\// { print $2 }' | sort -u)
want_sorted=$(printf '%s\n' "${expected_abis[@]}" | sort -u)
if [[ "$actual_abis" != "$want_sorted" ]]; then
  echo "Unexpected ABI set in APK:" >&2
  echo "  want: $(tr '\n' ' ' <<<"$want_sorted")" >&2
  echo "  got:  $(tr '\n' ' ' <<<"$actual_abis")" >&2
  exit 1
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
for abi in "${expected_abis[@]}"; do
  unzip -p "$apk" "lib/$abi/libgojni.so" >"$tmp/libgojni.so"
  case "$abi" in
    arm64-v8a) goarch=arm64 ;;
    armeabi-v7a) goarch=arm ;;
    x86) goarch=386 ;;
    x86_64) goarch=amd64 ;;
    *) echo "Unsupported ABI: $abi" >&2; exit 2 ;;
  esac
  build_info=$(go version -m "$tmp/libgojni.so")
  grep -Fxq $'\tbuild\tGOOS=android' <<<"$build_info"
  grep -Fxq $'\tbuild\tCGO_ENABLED=1' <<<"$build_info"
  grep -Fxq $'\tbuild\tGOARCH='"$goarch" <<<"$build_info"
  grep -Fq $'\tdep\tgithub.com/mattn/go-sqlite3\tv1.14.55\t' <<<"$build_info"
  if grep -Fq $'\tdep\tmodernc.org/' <<<"$build_info"; then
    echo "$abi: forbidden modernc Linux libc/SQLite dependency linked into Android" >&2
    exit 1
  fi
  echo "$abi: Android native SQLite dependency and build metadata verified."
  # API30's public Bionic atomic no-replace rename is dynamically gated.
  symbols=$(readelf --dyn-syms -W "$tmp/libgojni.so")
  grep -Fq android_get_device_api_level <<<"$symbols"
  grep -Fq dlsym <<<"$symbols"
  if grep -Eq 'UND.*renameat2' <<<"$symbols"; then
    echo "$abi: direct renameat2 reference could prevent old Android startup" >&2
    exit 1
  fi
  echo "$abi: API-gated Bionic no-replace publication metadata verified."
  readelf -lW "$tmp/libgojni.so" | awk -v abi="$abi" '
    $1=="LOAD" { n++; if ($NF!="0x4000") bad=1 }
    END { if (!n || bad) exit 1; printf "%s: %d ELF LOAD segments aligned to 16 KiB\n", abi, n }
  '
done

python3 - "$apk" <<'PY'
import os, sys, zipfile
p = sys.argv[1]
total_file = os.path.getsize(p)
with zipfile.ZipFile(p) as z:
    groups = {}
    for info in z.infolist():
        n = info.filename
        if n.startswith("lib/"):
            k = "/".join(n.split("/")[:2])
        elif n.endswith(".dex"):
            k = "dex"
        elif n.startswith("res/") or n == "resources.arsc":
            k = "res+arsc"
        elif n.startswith("assets/"):
            k = "assets"
        elif n.startswith("META-INF/"):
            k = "META-INF"
        else:
            k = "other"
        raw, comp, cnt, meth = groups.get(k, (0, 0, 0, set()))
        meth.add(info.compress_type)
        groups[k] = (raw + info.file_size, comp + info.compress_size, cnt + 1, meth)
    print(f"APK size breakdown: {total_file:,} bytes ({total_file / 1024 / 1024:.2f} MiB)")
    for k, (raw, comp, cnt, meth) in sorted(groups.items(), key=lambda x: -x[1][1]):
        print(f"  {k:20s} files={cnt:4d} raw={raw:11,} comp={comp:11,} methods={sorted(meth)}")
    for prof in ("assets/dexopt/baseline.prof", "assets/dexopt/baseline.profm"):
        try:
            info = z.getinfo(prof)
            print(f"  profile: {prof} size={info.file_size:,} bytes")
        except KeyError:
            print(f"  profile: {prof} missing")
PY

sha256sum "$apk"
echo "APK artifact checks passed (not device runtime)."
