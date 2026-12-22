#!/bin/sh
# Produce an unsigned, rootless-to-build, Debian CLI/daemon package. Installing
# or starting services is deliberately not part of this script.
set -eu
if [ "$#" -ne 3 ]; then
    echo "usage: $0 VERSION amd64|arm64 OUTPUT_DIR" >&2
    exit 2
fi
version=$1
arch=$2
case "$version" in
    ""|[!0-9]*|*[!0-9A-Za-z.+~-]*) echo "invalid Debian version" >&2; exit 2;;
esac
if [ "${#version}" -gt 64 ] || ! dpkg --validate-version "$version"; then
    echo "invalid Debian version" >&2
    exit 2
fi
case "$arch" in
    amd64|arm64) ;;
    *) echo "unsupported Debian architecture" >&2; exit 2;;
esac
export LC_ALL=C TZ=UTC SOURCE_DATE_EPOCH=0
umask 022
mkdir -p -- "$3"
output=$(cd -- "$3" && pwd -P)
root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd -P)
stage=$(mktemp -d -- "$output/.device-share-deb.XXXXXXXX")
trap 'rm -rf -- "$stage"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
stem="device-share_${version}_${arch}.deb"
package="$stage/package"
doc="$package/usr/share/doc/device-share"
mkdir -p -- "$package/DEBIAN" "$package/usr/bin" "$doc"
cd -- "$root"

export CGO_ENABLED=0 GOOS=linux GOARCH="$arch" GOWORK=off GOENV=off GOFLAGS=
export GOAMD64=v1 GOARM64=v8.0
for cmd in share shared share-lan share-pair; do
    go build -mod=readonly -trimpath -buildvcs=false -o "$package/usr/bin/$cmd" "./cmd/$cmd"
    chmod 755 "$package/usr/bin/$cmd"
    (cd -- "$package/usr" && go version -m "bin/$cmd")
done > "$doc/GO-MODULES.txt"
go version > "$doc/GO-TOOLCHAIN.txt"
install -m 644 LICENSE "$doc/copyright"
install -m 644 README.md SECURITY.md "$doc/"
install -m 644 packaging/linux/README.md "$doc/PACKAGING.md"
# This is documentation only, not an installed systemd unit. The individual
# user decides whether to install their own service.
sed 's|%h/.local/bin/shared|/usr/bin/shared|' packaging/linux/device-share.service > "$doc/device-share.service.example"
install -m 644 packaging/linux/user-service.py "$doc/user-service.py"
cat > "$package/DEBIAN/control" <<CONTROL
Package: device-share
Version: $version
Section: utils
Priority: optional
Architecture: $arch
Maintainer: Device Share contributors
Homepage: https://github.com/moneytosms/MeDrop
Description: Local-first device sharing command-line tools and daemon
 Share files and messages between explicitly trusted devices over IP.
 This package contains the CLI and daemon only; it does not install,
 enable, or start a service or modify user state.
CONTROL
# All paths have deterministic timestamps and ownership, without fakeroot or
# root. Use xz and a single compression thread for reproducible builds.
find "$package" -exec touch -h -d '@0' '{}' +
dpkg-deb --root-owner-group --uniform-compression --threads-max=1 -Zxz -z9 \
    --build "$package" "$stage/$stem"
(cd -- "$stage" && sha256sum "$stem" > "$stem.sha256")
mv -- "$stage/$stem" "$output/$stem"
mv -- "$stage/$stem.sha256" "$output/$stem.sha256"
printf '%s\n' "$output/$stem"
