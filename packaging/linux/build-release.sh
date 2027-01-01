#!/bin/sh
# Build a reproducible Linux CLI/daemon release with GNU tar and gzip.
set -eu
if [ "$#" -ne 3 ]; then
    echo "usage: $0 VERSION amd64|arm64 OUTPUT_DIR" >&2
    exit 2
fi
version=$1
arch=$2
case "$version" in
    ""|[!0-9A-Za-z]*|*[!0-9A-Za-z._-]*) echo "invalid release version" >&2; exit 2;;
esac
case "$arch" in
    amd64|arm64) ;;
    *) echo "unsupported Linux architecture" >&2; exit 2;;
esac

export LC_ALL=C TZ=UTC
umask 022
mkdir -p -- "$3"
output=$(cd -- "$3" && pwd -P)
root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd -P)
stage=$(mktemp -d -- "$output/.device-share-build.XXXXXXXX")
trap 'rm -rf -- "$stage"' EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
stem="device-share-$version-linux-$arch"
bundle="$stage/$stem"
mkdir -p -- "$bundle/bin"
cd -- "$root"

export CGO_ENABLED=0 GOOS=linux GOARCH="$arch" GOWORK=off GOENV=off GOFLAGS=
export GOAMD64=v1 GOARM64=v8.0
# No local checkout timestamps, source paths, or mutable module metadata.
for cmd in share shared share-lan share-pair; do
    if [ "$cmd" = share ] && { [ "$version" = 0.1.0-preview.2 ] || [ "$version" = 0.1.0-preview.3 ] || [ "$version" = 0.1.0-preview.4 ] || [ "$version" = 0.1.0-preview.5 ] || [ "$version" = 0.1.0-preview.6 ] || [ "$version" = 0.1.0-preview.7 ]; }; then
        go build -mod=readonly -trimpath -buildvcs=false "-ldflags=-s -w -X main.releaseVersion=$version" -o "$bundle/bin/$cmd" "./cmd/$cmd"
    else
        go build -mod=readonly -trimpath -buildvcs=false -o "$bundle/bin/$cmd" "./cmd/$cmd"
    fi
    chmod 755 "$bundle/bin/$cmd"
    (cd -- "$bundle" && go version -m "bin/$cmd")
done > "$bundle/GO-MODULES.txt"
go version > "$bundle/GO-TOOLCHAIN.txt"
install -m 644 LICENSE README.md SECURITY.md "$bundle/"
install -m 644 packaging/linux/device-share.service "$bundle/"
install -m 755 packaging/linux/user-service.py "$bundle/"
tar --sort=name --format=ustar --mtime='UTC 1970-01-01' --owner=0 --group=0 --numeric-owner \
    -C "$stage" -cf "$stage/$stem.tar" "$stem"
gzip -n -9 < "$stage/$stem.tar" > "$stage/$stem.tar.gz"
(cd -- "$stage" && sha256sum "$stem.tar.gz" > "$stem.tar.gz.sha256")
mv -- "$stage/$stem.tar.gz" "$output/$stem.tar.gz"
mv -- "$stage/$stem.tar.gz.sha256" "$output/$stem.tar.gz.sha256"
printf '%s\n' "$output/$stem.tar.gz"
