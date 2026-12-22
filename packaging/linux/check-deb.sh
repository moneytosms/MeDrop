#!/bin/sh
# Check native package structure and reproducibility without installing it.
set -eu
if [ "$#" -ne 1 ]; then
    echo "usage: $0 amd64|arm64" >&2
    exit 2
fi
arch=$1
case "$arch" in
    amd64|arm64) ;;
    *) echo "unsupported Debian architecture" >&2; exit 2;;
esac
here=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
stage=$(mktemp -d)
trap 'rm -rf -- "$stage"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
version='0.1.0~test'
stem="device-share_${version}_${arch}.deb"
if "$here/build-deb.sh" "1:0.1.0" "$arch" "$stage/invalid" >/dev/null 2>&1; then
    echo "unexpected acceptance of invalid version" >&2; exit 1
fi
[ ! -e "$stage/invalid" ]
"$here/build-deb.sh" "$version" "$arch" "$stage/first"
"$here/build-deb.sh" "$version" "$arch" "$stage/second"
cmp -- "$stage/first/$stem" "$stage/second/$stem"
(cd -- "$stage/first" && sha256sum -c "$stem.sha256")
deb="$stage/first/$stem"
[ "$(dpkg-deb -f "$deb" Package)" = device-share ]
[ "$(dpkg-deb -f "$deb" Version)" = "$version" ]
[ "$(dpkg-deb -f "$deb" Architecture)" = "$arch" ]
dpkg-deb -e "$deb" "$stage/control"
test "$(find "$stage/control" -type f)" = "$stage/control/control"
dpkg-deb -x "$deb" "$stage/files"
cd -- "$stage/files"
# Fixed allowlist: reject accidental active services, generated state, other
# third-party executable files, and any unexpected links or special files.
test -z "$(find . ! -type d ! -type f)"
actual=$(LC_ALL=C find . -type f -printf '%P\n' | LC_ALL=C sort)
expected='usr/bin/share
usr/bin/share-lan
usr/bin/share-pair
usr/bin/shared
usr/share/doc/device-share/GO-MODULES.txt
usr/share/doc/device-share/GO-TOOLCHAIN.txt
usr/share/doc/device-share/PACKAGING.md
usr/share/doc/device-share/README.md
usr/share/doc/device-share/SECURITY.md
usr/share/doc/device-share/copyright
usr/share/doc/device-share/device-share.service.example
usr/share/doc/device-share/user-service.py'
test "$actual" = "$expected"
for cmd in share shared share-lan share-pair; do
    test -x "usr/bin/$cmd"
done
grep -F -- '--listen=127.0.0.1:47101' usr/share/doc/device-share/device-share.service.example
if [ "$arch" = "$(dpkg --print-architecture)" ]; then
    usr/bin/share version
else
    printf 'Cross-build only (%s); native execution not attempted.\n' "$arch"
fi
printf 'Verified reproducible %s package, checksum and exact safe payload.\n' "$arch"
