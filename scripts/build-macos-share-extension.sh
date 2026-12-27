#!/usr/bin/env bash
# Build MeDropShareExtension.appex with Command Line Tools (no Xcode), embed it
# in MeDrop.app/Contents/PlugIns, sign the extension with its sandbox
# entitlements, and re-sign the app ad hoc without stripping those entitlements.
set -euo pipefail

usage() {
  echo "usage: $0 PATH_TO_MEDROP_APP [--arch arm64|x86_64|amd64|intel] [--min-os VERSION]" >&2
  exit 2
}

if [[ $# -lt 1 ]]; then
  usage
fi

app=$1
shift

arch_arg=""
min_os_arg=""
while [[ $# -gt 0 ]]; do
  case "$1" in
    --arch)
      [[ $# -ge 2 ]] || usage
      arch_arg=$2
      shift 2
      ;;
    --min-os)
      [[ $# -ge 2 ]] || usage
      min_os_arg=$2
      shift 2
      ;;
    *)
      usage
      ;;
  esac
done

if [[ ! -d "$app" || "$app" != *.app ]]; then
  echo "expected an existing .app bundle path: $app" >&2
  exit 2
fi

app=$(cd -- "$app" && pwd -P)
app_plist="$app/Contents/Info.plist"
test -f "$app_plist"

bundle_id=$(plutil -extract CFBundleIdentifier raw "$app_plist")
bundle_exe=$(plutil -extract CFBundleExecutable raw "$app_plist")
short_ver=$(plutil -extract CFBundleShortVersionString raw "$app_plist")
bundle_ver=$(plutil -extract CFBundleVersion raw "$app_plist")
app_bin="$app/Contents/MacOS/$bundle_exe"
test "$bundle_id" = "dev.deviceshare.desktop"
test -x "$app_bin"

if [[ -n "$arch_arg" ]]; then
  case "$arch_arg" in
    arm64) swift_arch=arm64 ;;
    intel|amd64|x86_64) swift_arch=x86_64 ;;
    *) echo "unsupported arch: $arch_arg" >&2; exit 2 ;;
  esac
else
  swift_arch=$(lipo -archs "$app_bin")
  case "$swift_arch" in
    arm64|x86_64) ;;
    *) echo "expected single-arch arm64 or x86_64 app binary, got: $swift_arch" >&2; exit 2 ;;
  esac
fi

if [[ -n "$min_os_arg" ]]; then
  min_os=$min_os_arg
else
  min_os=$(plutil -extract LSMinimumSystemVersion raw "$app_plist" 2>/dev/null || echo "10.13.0")
fi

if [[ ! "$min_os" =~ ^[0-9]+\.[0-9]+(\.[0-9]+)?$ ]]; then
  echo "invalid minimum macOS version: $min_os" >&2
  exit 2
fi

major_os=${min_os%%.*}
if [[ "$swift_arch" == arm64 && "$major_os" -lt 11 ]]; then
  min_os="11.0"
fi

target_min_os=$min_os
if [[ "$target_min_os" =~ ^([0-9]+\.[0-9]+)\.0$ ]]; then
  target_min_os="${BASH_REMATCH[1]}"
fi

root=$(cd "$(dirname "$0")/.." && pwd -P)
ext_src="$root/packaging/macos/share-extension"
ext_swift="$ext_src/ShareViewController.swift"
ext_plist_src="$ext_src/Info.plist"
ext_entitlements="$ext_src/entitlements.plist"
test -f "$ext_swift"
plutil -lint "$ext_plist_src" >/dev/null
plutil -lint "$ext_entitlements" >/dev/null

tmp=$(mktemp -d "${TMPDIR:-/tmp}/medrop-share-ext.XXXXXX")
trap 'rm -rf -- "$tmp"' EXIT

stage_appex="$tmp/MeDropShareExtension.appex"
mkdir -p "$stage_appex/Contents/MacOS"

sdk=$(xcrun --show-sdk-path)
swiftc \
  -sdk "$sdk" \
  -target "${swift_arch}-apple-macos${target_min_os}" \
  -module-name MeDropShareExtension \
  -parse-as-library \
  -application-extension \
  -O \
  -framework AppKit \
  -framework Foundation \
  -Xlinker -e -Xlinker _NSExtensionMain \
  -o "$stage_appex/Contents/MacOS/MeDropShareExtension" \
  "$ext_swift"
chmod 755 "$stage_appex/Contents/MacOS/MeDropShareExtension"

built_arch=$(lipo -archs "$stage_appex/Contents/MacOS/MeDropShareExtension")
test "$built_arch" = "$swift_arch"

cp "$ext_plist_src" "$stage_appex/Contents/Info.plist"
plutil -replace CFBundleShortVersionString -string "$short_ver" "$stage_appex/Contents/Info.plist"
plutil -replace CFBundleVersion -string "$bundle_ver" "$stage_appex/Contents/Info.plist"
plutil -replace LSMinimumSystemVersion -string "$min_os" "$stage_appex/Contents/Info.plist"
plutil -lint "$stage_appex/Contents/Info.plist" >/dev/null

plugins="$app/Contents/PlugIns"
dest="$plugins/MeDropShareExtension.appex"
mkdir -p "$plugins"
rm -rf -- "$dest"
ditto "$stage_appex" "$dest"

# Sign inside-out: keep app-sandbox entitlements on the .appex and avoid
# --deep on the outer app so those entitlements (and Helpers/) stay intact.
codesign --force -s - --entitlements "$ext_entitlements" "$dest"
codesign --force -s - "$app"

codesign --verify --strict "$dest"
codesign --verify --deep --strict "$app"
sandbox=$(codesign -d --entitlements - --xml "$dest" 2>/dev/null | plutil -extract 'com\.apple\.security\.app-sandbox' raw -)
test "$sandbox" = "true"
test "$(plutil -extract NSExtension.NSExtensionPointIdentifier raw "$dest/Contents/Info.plist")" = "com.apple.share-services"

echo "Embedded and signed $dest ($swift_arch, macOS $min_os+)"
