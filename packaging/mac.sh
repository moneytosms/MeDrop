#!/usr/bin/env bash
# Build MeDrop.app (with Helpers/), MeDrop-mac-<arch>.zip and MeDrop-mac-<arch>.dmg.
# Never launches the app window.
set -euo pipefail

if [[ $# -ne 3 ]]; then
  echo "usage: $0 VERSION arm64|intel OUTPUT_DIR" >&2
  exit 2
fi

version=$1
label=$2
out=$3

if [[ ! "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+([.-][0-9A-Za-z.-]+)?$ ]]; then
  echo "invalid version: $version" >&2
  exit 2
fi

case "$label" in
  arm64) goarch=arm64 ;;
  intel) goarch=amd64 ;;
  *) echo "unsupported Mac arch: $label (expected arm64 or intel)" >&2; exit 2 ;;
esac

root=$(cd "$(dirname "$0")/.." && pwd -P)
desktop="$root/apps/desktop"
wails_version=v2.17.4
commands=(share shared share-lan share-pair)

mkdir -p -- "$out"
out=$(cd -- "$out" && pwd -P)
tmp=$(mktemp -d "${TMPDIR:-/tmp}/medrop-mac.XXXXXX")
trap 'rm -rf -- "$tmp"' EXIT

export GOTELEMETRY=off
export GOENV=off
export GOWORK=off
export npm_config_audit=false
export npm_config_fund=false

wails=${WAILS_BIN:-}
if [[ -z "$wails" ]]; then
  GOBIN="$tmp/bin" go install "github.com/wailsapp/wails/v2/cmd/wails@$wails_version"
  wails="$tmp/bin/wails"
fi

(cd "$desktop/frontend" && npm ci && npm run build)
(
  cd "$desktop"
  CGO_ENABLED=1 "$wails" build -platform "darwin/$goarch" -s -skipbindings -nosyncgomod -m -trimpath -ldflags "-X main.desktopVersion=$version"
)

app_src="$desktop/build/bin/MeDrop.app"
test -d "$app_src"

stage="$tmp/stage"
dmg_stage="$tmp/dmg"
mkdir -p "$stage" "$dmg_stage"
app="$stage/MeDrop.app"
ditto "$app_src" "$app"

plist="$app/Contents/Info.plist"
plutil -replace CFBundleShortVersionString -string "$version" "$plist"
plutil -replace CFBundleVersion -string "$version" "$plist"

bundle_id=$(plutil -extract CFBundleIdentifier raw "$plist")
bundle_exe=$(plutil -extract CFBundleExecutable raw "$plist")
test "$bundle_id" = "dev.deviceshare.desktop"
test "$bundle_exe" = "MeDrop"
test -x "$app/Contents/MacOS/MeDrop"
head -c 4 "$app/Contents/Resources/iconfile.icns" | grep -q '^icns$'

helpers="$app/Contents/Helpers"
mkdir -p "$helpers"
for cmd in "${commands[@]}"; do
  (
    cd "$root"
    if [[ "$cmd" == share ]]; then
      CGO_ENABLED=0 GOOS=darwin GOARCH="$goarch" GOAMD64=v1 GOARM64=v8.0 \
        go build -mod=readonly -trimpath -buildvcs=false \
        -ldflags "-s -w -X main.releaseVersion=$version" \
        -o "$helpers/$cmd" "./cmd/$cmd"
    else
      CGO_ENABLED=0 GOOS=darwin GOARCH="$goarch" GOAMD64=v1 GOARM64=v8.0 \
        go build -mod=readonly -trimpath -buildvcs=false \
        -o "$helpers/$cmd" "./cmd/$cmd"
    fi
  )
  chmod 755 "$helpers/$cmd"
done

codesign --force --deep -s - "$app"
codesign --verify --deep --strict "$app"
# Share menu extension; signs itself and re-signs the app around it.
bash "$root/scripts/build-macos-share-extension.sh" "$app"

zip_out="$out/MeDrop-mac-$label.zip"
rm -f -- "$zip_out"
ditto -c -k --norsrc --keepParent "$app" "$zip_out"

dmg_out="$out/MeDrop-mac-$label.dmg"
rm -f -- "$dmg_out"
ditto "$app" "$dmg_stage/MeDrop.app"
ln -s /Applications "$dmg_stage/Applications"
hdiutil create -volname "MeDrop" -srcfolder "$dmg_stage" -ov -format UDZO "$dmg_out"

echo "Built:"
echo "  $zip_out"
echo "  $dmg_out"
