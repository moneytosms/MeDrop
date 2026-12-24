#!/bin/sh
# Install the four unsigned preview CLI binaries only. Never starts a daemon.
# Download this script to a file and review it before running.
set -eu
export LC_ALL=C
umask 077

VERSION=0.1.0-preview.6
TAG=v$VERSION
BASE_URL=https://github.com/moneytosms/MeDrop/releases/download/$TAG
commands="share shared share-lan share-pair"

die() { printf 'MeDrop: %s\n' "$*" >&2; exit 1; }

usage() {
    cat <<'USAGE'
MeDrop 0.1.0-preview.6 CLI installer (unsigned testing preview)
Usage: sh install.sh [--bin-dir ABSOLUTE_DIRECTORY]
Installs share, shared, share-lan and share-pair on Linux/macOS amd64/arm64.
Default: ~/.local/bin; use a separate --bin-dir if any destination conflicts.
No sudo, daemon launch, login startup, PATH edits, trust or state changes.
An existing identical executable is kept. Other existing files or links
are refused; there is no force/overwrite mode. Verify the publisher and
release checksum independently before running any installed binary.
USAGE
}

case "${1-}" in
    -h|--help) [ "$#" -eq 1 ] || die "unexpected arguments"; usage; exit 0 ;;
esac

[ "$(id -u)" -ne 0 ] || die "do not run as root or with sudo"
case "$#" in
    0) [ -n "${HOME:-}" ] || die "HOME is not set; select --bin-dir"
       bin_dir=$HOME/.local/bin ;;
    2) [ "$1" = "--bin-dir" ] || die "unknown option: $1"; bin_dir=$2 ;;
    *) usage >&2; exit 2 ;;
esac
case "$bin_dir" in /*) ;; *) die "--bin-dir must be an absolute path" ;; esac
case "$bin_dir" in *:*) die "a PATH directory cannot contain a colon" ;; esac
case "$bin_dir" in *'
'*) die "invalid newline in --bin-dir" ;; esac
# A trailing slash would otherwise defeat the final-component symlink check.
while [ "$bin_dir" != "/" ] && [ "${bin_dir%/}" != "$bin_dir" ]; do
    bin_dir=${bin_dir%/}
done
[ "$bin_dir" != "/" ] || die "the filesystem root is not an install directory"
[ ! -L "$bin_dir" ] || die "refusing a symlinked install directory"

case "$(uname -s)" in
    Linux) system=linux; extension=tar.gz ;;
    Darwin) system=darwin; extension=zip ;;
    *) die "unsupported OS; use the matching portable archive from $BASE_URL" ;;
esac
case "$(uname -m)" in
    x86_64|amd64) arch=amd64 ;;
    aarch64|arm64) arch=arm64 ;;
    *) die "unsupported CPU architecture (requires amd64 or arm64)" ;;
esac

for tool in curl awk sort cmp od tr find mktemp wc ln; do
    command -v "$tool" >/dev/null 2>&1 || die "required command missing: $tool"
done
if command -v sha256sum >/dev/null 2>&1; then
    checksum() { sha256sum "$1"; }
elif command -v shasum >/dev/null 2>&1; then
    checksum() { shasum -a 256 "$1"; }
else
    die "install sha256sum or shasum before running"
fi
if [ "$system" = linux ]; then
    command -v tar >/dev/null 2>&1 || die "tar is required"
else
    command -v unzip >/dev/null 2>&1 || die "unzip is required"
fi

stem=device-share-$VERSION-$system-$arch
archive_name=$stem.$extension

mkdir -p "$bin_dir" || die "cannot create install directory"
[ ! -L "$bin_dir" ] && [ -d "$bin_dir" ] && [ -O "$bin_dir" ] && [ -w "$bin_dir" ] \
    || die "install directory must be a writable ordinary directory owned by you"
bin_dir=$(CDPATH= cd "$bin_dir" && pwd -P) || die "cannot resolve install directory"
unsafe_dir=$(find "$bin_dir" -prune \( -perm -020 -o -perm -002 \) -print) \
    || die "cannot inspect install directory permissions"
[ -z "$unsafe_dir" ] || die "install directory must not be writable by group or others"

# A private stage on the destination filesystem permits atomic no-replace
# hard-link publication. The lock covers concurrent copies of this installer.
lock=$bin_dir/.medrop-install.lock
mkdir "$lock" || die "another install or stale install lock exists: $lock"
stage=
success=false
cleanup() {
    status=$?
    trap - 0 HUP INT TERM
    if [ -n "$stage" ]; then
        if [ "$success" != true ]; then
            # Remove only names still referring to our exact staged inode.
            for cmd in $commands; do
                dest=$bin_dir/$cmd
                if [ ! -L "$dest" ] && [ -f "$stage/bin/$cmd" ] && \
                   [ "$dest" -ef "$stage/bin/$cmd" ]; then
                    rm -f "$dest" || :
                fi
            done
        fi
        rm -rf "$stage" || :
    fi
    rmdir "$lock" || :
    exit "$status"
}
trap cleanup 0
trap 'exit 129' HUP
trap 'exit 130' INT
trap 'exit 143' TERM
stage=$(mktemp -d "$bin_dir/.medrop-install.XXXXXXXX") || die "cannot create private stage"
mkdir "$stage/bin"
archive=$stage/$archive_name

fetch() {
    # Curl config is disabled; refuse non-HTTPS redirects. File size
    # and time are bounded even if the server omits Content-Length.
    max=$1; blocks=$2; file=$3; name=$4
    (
        ulimit -f "$blocks"
        curl -q --fail --silent --show-error --location --proto '=https' \
            --proto-redir '=https' --tlsv1.2 --retry 2 --connect-timeout 15 \
            --max-time 300 --max-filesize "$max" --output "$file" "$BASE_URL/$name"
    ) || die "failed to download $name from preview release $TAG"
    size=$(wc -c < "$file" | tr -d '[:space:]')
    [ "$size" -gt 0 ] && [ "$size" -le "$max" ] || die "invalid size for $name"
}

printf 'Downloading MeDrop %s CLI (%s/%s) from GitHub...\n' "$VERSION" "$system" "$arch"
fetch 1048576 2048 "$stage/SHA256SUMS" SHA256SUMS
# GNU-style exact basename only; do not pass a remote manifest to
# sha256sum -c (that could read unrelated or traversal paths).
expected=$(awk -v wanted="$archive_name" '
    $2 == wanted || $2 == "*" wanted {
        n++
        if (NF != 2 || length($1) != 64 || $1 ~ /[^0-9A-Fa-f]/) invalid=1
        dig=tolower($1)
    }
    END { if (n != 1 || invalid) exit 1; print dig }
' "$stage/SHA256SUMS") || die "missing, malformed, or duplicate checksum for $archive_name"
fetch 1073741824 2097152 "$archive" "$archive_name"
actual=$(checksum "$archive" | awk 'NR==1 {print tolower($1)}') || die "cannot compute checksum"
[ "$expected" = "$actual" ] || die "SHA-256 mismatch; no binaries installed"

# Only recognized members from the current builder layout; reject duplicates,
# paths outside the exact stem and nonordinary binary members. Never extract
# archive-controlled paths onto disk: stream four exact files to our own
# fixed staging names. Extra repository documentation is not installed.
{
    if [ "$system" = linux ]; then
        printf '%s/\n%s/bin/\n' "$stem" "$stem"
        printf '%s/device-share.service\n%s/user-service.py\n' "$stem" "$stem"
    else
        printf '%s/dev.deviceshare.daemon.plist\n' "$stem"
    fi
    for doc in LICENSE README.md SECURITY.md GO-MODULES.txt GO-TOOLCHAIN.txt; do
        printf '%s/%s\n' "$stem" "$doc"
    done
    for cmd in $commands; do printf '%s/bin/%s\n' "$stem" "$cmd"; done
} > "$stage/expected-members"
if [ "$system" = linux ]; then
    (ulimit -f 2048; tar -tzf "$archive" > "$stage/members") || die "invalid tar archive"
else
    (ulimit -f 2048; unzip -Z1 "$archive" > "$stage/members") || die "invalid ZIP archive"
fi
sort "$stage/expected-members" > "$stage/expected-sorted"
sort "$stage/members" > "$stage/actual-sorted"
cmp -s "$stage/expected-sorted" "$stage/actual-sorted" || die "unexpected or duplicate archive members"

for cmd in $commands; do
    member=$stem/bin/$cmd
    if [ "$system" = linux ]; then
        tar -tvzf "$archive" "$member" > "$stage/member-info" || die "cannot inspect $member"
        awk 'NR==1 && substr($0,1,1)=="-" {ok=1} END {exit !(ok && NR==1)}' "$stage/member-info" \
            || die "$member is not one ordinary file"
        (ulimit -f 524288; tar -xOzf "$archive" "$member" > "$stage/bin/$cmd") \
            || die "cannot safely extract $member"
    else
        unzip -Z -l "$archive" "$member" > "$stage/member-info" || die "cannot inspect $member"
        awk 'NR==1 && substr($0,1,1)=="-" {ok=1} END {exit !(ok && NR==1)}' "$stage/member-info" \
            || die "$member is not one ordinary file"
        (ulimit -f 524288; unzip -p "$archive" "$member" > "$stage/bin/$cmd") \
            || die "cannot safely extract $member"
    fi
    # Verify executable format and requested architecture, without running it.
    header=$(od -An -v -tx1 -N 20 "$stage/bin/$cmd" | tr -d '[:space:]')
    case "$system:$arch:$header" in
        linux:amd64:7f454c460201????????????????????0[23]003e00|\
        linux:arm64:7f454c460201????????????????????0[23]00b700|\
        darwin:amd64:cffaedfe07000001????????02000000????????|\
        darwin:arm64:cffaedfe0c000001????????02000000????????) ;;
        *) die "wrong executable format or architecture for $cmd" ;;
    esac
    chmod 755 "$stage/bin/$cmd"
done

# Inspect every destination before publishing any. Identical regular,
# executable files are idempotent; changed/unrelated files or links are
# never silently overwritten or unlinked.
for cmd in $commands; do
    dest=$bin_dir/$cmd
    [ ! -L "$dest" ] || die "destination is a symlink: $dest"
    if [ -e "$dest" ]; then
        [ -f "$dest" ] && [ -x "$dest" ] && cmp -s "$stage/bin/$cmd" "$dest" \
            || die "destination already exists: $dest; use a new --bin-dir"
    fi
done
for cmd in $commands; do
    dest=$bin_dir/$cmd
    [ ! -L "$dest" ] || die "destination changed: $dest"
    if [ -e "$dest" ]; then
        [ -f "$dest" ] && [ -x "$dest" ] && cmp -s "$stage/bin/$cmd" "$dest" \
            || die "destination changed: $dest"
    else
        # Pass the directory, not an ambiguous destination pathname:
        # ln computes the exact basename and fails if it now exists.
        ln "$stage/bin/$cmd" "$bin_dir" || die "cannot publish $dest without overwrite"
        [ ! -L "$dest" ] && [ "$dest" -ef "$stage/bin/$cmd" ] || die "publication changed: $dest"
    fi
done
success=true
printf '\nInstalled four CLI executables into %s\n' "$bin_dir"
case ":${PATH:-}:" in
    *:"$bin_dir":*) printf 'Directory is already on PATH.\n' ;;
    *) printf 'Add this directory to your PATH yourself, or use the absolute paths above.\n' ;;
esac
printf 'Test-signed APK and unsigned CLI are previews, not production releases.\n'
printf 'No daemon started, no services installed, no state or trust modified.\n'
printf 'After independently verifying provenance, run share --help (or invoke its installed absolute path).\n'
