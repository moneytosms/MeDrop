#!/usr/bin/env bash
# Build MeDrop-linux-<arch>.AppImage using system GTK 3 and WebKitGTK 4.1.
set -euo pipefail

if [[ $# -ne 3 ]]; then
  echo "usage: $0 VERSION x64|arm64 OUTPUT_DIR" >&2
  exit 2
fi

version=$1
label=$2
out=$3

if [[ ! "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+([.-][0-9A-Za-z.-]+)?$ ]]; then
  echo "invalid version: $version" >&2
  exit 2
fi

APPIMAGETOOL_VERSION=1.9.1
RUNTIME_VERSION=20251108

case "$label" in
  x64)
    goarch=amd64
    apparch=x86_64
    appimagetool_sha256=ed4ce84f0d9caff66f50bcca6ff6f35aae54ce8135408b3fa33abfc3cb384eb0
    runtime_sha256=2fca8b443c92510f1483a883f60061ad09b46b978b2631c807cd873a47ec260d
    ;;
  arm64)
    goarch=arm64
    apparch=aarch64
    appimagetool_sha256=f0837e7448a0c1e4e650a93bb3e85802546e60654ef287576f46c71c126a9158
    runtime_sha256=00cbdfcf917cc6c0ff6d3347d59e0ca1f7f45a6df1a428a0d6d8a78664d87444
    ;;
  *)
    echo "unsupported Linux arch: $label (expected x64 or arm64)" >&2
    exit 2
    ;;
esac

root=$(cd "$(dirname "$0")/.." && pwd -P)
desktop="$root/apps/desktop"
wails_version=v2.17.4
commands=(share shared share-lan share-pair)

mkdir -p -- "$out"
out=$(cd -- "$out" && pwd -P)
tmp=$(mktemp -d "${TMPDIR:-/tmp}/medrop-linux.XXXXXX")
trap 'rm -rf -- "$tmp"' EXIT

export GOTELEMETRY=off
export GOENV=off
export GOWORK=off
export npm_config_audit=false
export npm_config_fund=false

appimagetool="$tmp/appimagetool-$apparch.AppImage"
runtime="$tmp/runtime-$apparch"

curl -fsSL --retry 2 -o "$appimagetool" \
  "https://github.com/AppImage/appimagetool/releases/download/$APPIMAGETOOL_VERSION/appimagetool-$apparch.AppImage"
printf '%s  %s\n' "$appimagetool_sha256" "$appimagetool" | sha256sum --check --strict
chmod 755 "$appimagetool"

curl -fsSL --retry 2 -o "$runtime" \
  "https://github.com/AppImage/type2-runtime/releases/download/$RUNTIME_VERSION/runtime-$apparch"
printf '%s  %s\n' "$runtime_sha256" "$runtime" | sha256sum --check --strict

wails=${WAILS_BIN:-}
if [[ -z "$wails" ]]; then
  GOBIN="$tmp/bin" go install "github.com/wailsapp/wails/v2/cmd/wails@$wails_version"
  wails="$tmp/bin/wails"
fi

(cd "$desktop/frontend" && npm ci && npm run build)
(
  cd "$desktop"
  CGO_ENABLED=1 "$wails" build -platform "linux/$goarch" -tags webkit2_41 -s -skipbindings -nosyncgomod -m -trimpath -ldflags "-X main.desktopVersion=$version"
)

exe="$desktop/build/bin/MeDrop"
test -x "$exe"

appdir="$tmp/MeDrop.AppDir"
mkdir -p "$appdir/usr/bin/bin" "$appdir/usr/share/applications" "$appdir/usr/share/icons/hicolor/512x512/apps"

install -m 755 "$exe" "$appdir/usr/bin/MeDrop"
# bundledDaemonPath expects DESKTOP-README.md and SECURITY.md alongside bin/.
install -m 644 "$desktop/README.md" "$appdir/usr/bin/DESKTOP-README.md"
install -m 644 "$root/SECURITY.md" "$appdir/usr/bin/SECURITY.md"

for cmd in "${commands[@]}"; do
  (
    cd "$root"
    if [[ "$cmd" == share ]]; then
      CGO_ENABLED=0 GOOS=linux GOARCH="$goarch" GOAMD64=v1 GOARM64=v8.0 \
        go build -mod=readonly -trimpath -buildvcs=false \
        -ldflags "-s -w -X main.releaseVersion=$version" \
        -o "$appdir/usr/bin/bin/$cmd" "./cmd/$cmd"
    else
      CGO_ENABLED=0 GOOS=linux GOARCH="$goarch" GOAMD64=v1 GOARM64=v8.0 \
        go build -mod=readonly -trimpath -buildvcs=false \
        -o "$appdir/usr/bin/bin/$cmd" "./cmd/$cmd"
    fi
  )
  chmod 755 "$appdir/usr/bin/bin/$cmd"
done

install -m 644 "$desktop/build/icon-full.png" "$appdir/medrop.png"
install -m 644 "$desktop/build/icon-full.png" "$appdir/usr/share/icons/hicolor/512x512/apps/medrop.png"

cat > "$appdir/medrop.desktop" <<'EOF'
[Desktop Entry]
Type=Application
Name=MeDrop
Exec=MeDrop
Icon=medrop
Terminal=false
Categories=Network;FileTransfer;Utility;
EOF
install -m 644 "$appdir/medrop.desktop" "$appdir/usr/share/applications/medrop.desktop"

cat > "$appdir/AppRun" <<'EOF'
#!/bin/sh
set -eu
HERE=$(dirname "$(readlink -f "$0")")
has_lib() {
    name=$1
    for ldc in ldconfig /sbin/ldconfig /usr/sbin/ldconfig; do
        if command -v "$ldc" >/dev/null 2>&1 && "$ldc" -p 2>/dev/null | grep -Fq "$name"; then
            return 0
        fi
    done
    for dir in /usr/lib /usr/lib64 /lib /lib64 /usr/lib/x86_64-linux-gnu /usr/lib/aarch64-linux-gnu; do
        if [ -e "$dir/$name" ]; then
            return 0
        fi
    done
    return 1
}
missing=0
has_lib libgtk-3.so.0 || missing=1
has_lib libwebkit2gtk-4.1.so.0 || missing=1
if [ "$missing" -ne 0 ]; then
    cat >&2 <<'MSG'
MeDrop needs GTK 3 and WebKitGTK 4.1 from your system.
Install them, then run MeDrop again:
  Debian / Ubuntu (apt):   sudo apt install libgtk-3-0 libwebkit2gtk-4.1-0
  Fedora / RHEL (dnf):     sudo dnf install gtk3 webkit2gtk4.1
  Arch Linux (pacman):     sudo pacman -S gtk3 webkit2gtk-4.1
MSG
    exit 1
fi
exec "$HERE/usr/bin/MeDrop" "$@"
EOF
chmod 755 "$appdir/AppRun"

out_file="$out/MeDrop-linux-$label.AppImage"
rm -f -- "$out_file"
APPIMAGE_EXTRACT_AND_RUN=1 ARCH="$apparch" "$appimagetool" --runtime-file "$runtime" "$appdir" "$out_file"
chmod 755 "$out_file"
echo "Built: $out_file"
