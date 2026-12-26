#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
root=$(pwd)
aar_only=false
release=false
emulator=false
abis=""
while [ "$#" -gt 0 ]; do
    case "$1" in
        --aar-only) aar_only=true ;;
        --release) release=true ;;
        --emulator) emulator=true ;;
        --abis)
            shift
            [ "$#" -gt 0 ] || { echo "usage: $0 [--aar-only | --release] [--emulator | --abis LIST]" >&2; exit 2; }
            abis="$1"
            ;;
        *) echo "usage: $0 [--aar-only | --release] [--emulator | --abis LIST]" >&2; exit 2 ;;
    esac
    shift
done
if [ "$aar_only" = true ] && [ "$release" = true ]; then
    echo "usage: $0 [--aar-only | --release] [--emulator | --abis LIST]" >&2
    exit 2
fi
if [ "$emulator" = true ] && [ -n "$abis" ]; then
    echo "usage: choose either --emulator or --abis, not both" >&2
    exit 2
fi
if [ "$emulator" = true ]; then
    abis="x86_64"
elif [ -z "$abis" ]; then
    if [ "$release" = true ]; then
        abis="arm64-v8a,armeabi-v7a"
    else
        abis="arm64-v8a,armeabi-v7a,x86_64"
    fi
fi

# Map Android ABIs to gomobile -target entries.
targets=""
old_ifs=$IFS
IFS=','
for abi in $abis; do
    abi=$(printf '%s' "$abi" | tr -d ' ')
    case "$abi" in
        arm64-v8a) t="android/arm64" ;;
        armeabi-v7a) t="android/arm" ;;
        x86_64) t="android/amd64" ;;
        x86) t="android/386" ;;
        *) echo "Unsupported Android ABI: $abi" >&2; exit 2 ;;
    esac
    if [ -z "$targets" ]; then
        targets="$t"
    else
        targets="$targets,$t"
    fi
done
IFS=$old_ifs
[ -n "$targets" ] || { echo "No Android ABIs specified" >&2; exit 2; }

: "${ANDROID_HOME:?Set ANDROID_HOME to an Android SDK with platform 35 and a supported NDK.}"
mobile_bin=$(command -v gomobile) || { echo "Install and initialize Go Mobile first." >&2; exit 1; }
if [ "$aar_only" = false ]; then command -v gradle >/dev/null || { echo "Install Gradle 8.11.1." >&2; exit 1; }; fi
mobile_version=$(go version -m "$mobile_bin" | awk '$1 == "mod" && $2 == "golang.org/x/mobile" { print $3; exit }')
case "$mobile_version" in
    v*) ;;
    *) echo "Install gomobile from an explicit golang.org/x/mobile module revision." >&2; exit 1 ;;
esac
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
trap 'exit 130' HUP INT TERM
mkdir -p "$tmp/mobile" "$root/mobile/android/app/libs"
cp "$root/go.mod" "$root/go.sum" "$tmp/"
cp -R "$root/internal" "$tmp/"
cp -R "$root/mobile/bindings" "$tmp/mobile/"
(
    cd "$tmp"
    # Match the library revision to gomobile without altering the shared go.mod.
    go get "golang.org/x/mobile/bind@$mobile_version"
    # Strip Go symbol table and DWARF debug info (-s -w) and local build paths
    # (-trimpath). Go build metadata (.go.buildinfo) and JNI dynamic symbols
    # (.dynsym) are preserved. NDK r27 otherwise links the JNI library at 4 KiB,
    # which can fail to load on Android devices configured with 16 KiB pages.
    gomobile bind -target="$targets" -androidapi 26 -trimpath \
        '-ldflags=-s -w -extldflags=-Wl,-z,max-page-size=16384,-z,common-page-size=16384' \
        -o "$tmp/bindings.aar" ./mobile/bindings
)
cp "$tmp/bindings.aar" "$root/mobile/android/app/libs/bindings.aar"
if [ "$aar_only" = false ]; then
    if [ "$release" = true ]; then
        gradle -p "$root/mobile/android" --no-daemon -PdeviceShareAbis="$abis" :app:assembleRelease
    else
        gradle -p "$root/mobile/android" --no-daemon -PdeviceShareAbis="$abis" :app:assembleDebug
    fi
fi
