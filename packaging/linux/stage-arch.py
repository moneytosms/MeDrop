#!/usr/bin/env python3
"""Stage a review-only Arch binary PKGBUILD from verified Linux tarballs."""
import argparse
import hashlib
import os
from pathlib import Path
import re
import struct
import tarfile

COMMANDS = ("share", "shared", "share-lan", "share-pair")
REPO = "https://github.com/moneytosms/MeDrop"
VERSION = re.compile(r"[0-9][A-Za-z0-9._-]{0,63}\Z")
TAG = re.compile(r"[A-Za-z0-9][A-Za-z0-9._-]{0,63}\Z")
MAX_ENTRY = 256 * 1024 * 1024
MAX_TOTAL = 1024 * 1024 * 1024


def validate(directory, version, arch):
    stem = f"device-share-{version}-linux-{arch}"
    archive = directory / (stem + ".tar.gz")
    sidecar = directory / (archive.name + ".sha256")
    if archive.is_symlink() or sidecar.is_symlink() or not archive.is_file() or not sidecar.is_file():
        raise ValueError(f"{arch}: missing ordinary release files")
    if archive.stat().st_size > MAX_TOTAL or sidecar.stat().st_size > 256:
        raise ValueError(f"{arch}: release files too large")
    binaries = {f"{stem}/bin/{cmd}" for cmd in COMMANDS}
    docs = {
        f"{stem}/{name}"
        for name in ("LICENSE", "README.md", "SECURITY.md", "GO-MODULES.txt", "GO-TOOLCHAIN.txt",
                     "device-share.service", "user-service.py")
    }
    folders = {stem, stem + "/bin"}
    expected = binaries | docs | folders
    with archive.open("rb") as stream:
        before = os.fstat(stream.fileno())
        digest = hashlib.file_digest(stream, "sha256").hexdigest()
        if sidecar.read_bytes() != f"{digest}  {archive.name}\n".encode("ascii"):
            raise ValueError(f"{arch}: checksum mismatch")
        stream.seek(0)
        seen = set()
        total = 0
        with tarfile.open(fileobj=stream, mode="r|gz") as package:
            for member in package:
                name = member.name
                if name not in expected or name in seen:
                    raise ValueError(f"{arch}: unexpected archive member")
                seen.add(name)
                if name in folders:
                    if not member.isdir() or member.size != 0:
                        raise ValueError(f"{arch}: invalid archive directory")
                    continue
                total += member.size
                if not member.isfile() or member.size < 1 or member.size > MAX_ENTRY or total > MAX_TOTAL:
                    raise ValueError(f"{arch}: invalid archive file")
                if name in binaries:
                    with package.extractfile(member) as binary:
                        header = binary.read(20)
                    if len(header) != 20 or header[:6] != b"\x7fELF\x02\x01" or not member.mode & 0o100:
                        raise ValueError(f"{arch}: invalid executable")
                    kind, machine = struct.unpack_from("<HH", header, 16)
                    if kind not in (2, 3) or machine != {"amd64": 62, "arm64": 183}[arch]:
                        raise ValueError(f"{arch}: wrong ELF architecture")
        if seen != expected:
            raise ValueError(f"{arch}: missing archive entries")
        after = os.fstat(stream.fileno())
        if ((before.st_size, before.st_mtime_ns, before.st_ctime_ns)
                != (after.st_size, after.st_mtime_ns, after.st_ctime_ns)
                or not os.path.samestat(after, archive.stat())):
            raise ValueError(f"{arch}: archive changed during validation")
    return digest


def render(version, tag, hashes):
    pkgver = version.replace("-", "_")
    base = f"{REPO}/releases/download/{tag}"
    return f"""# Review-only generated definition; verify final assets before use.
pkgname=device-share-bin
pkgver={pkgver}
pkgrel=1
_releasever='{version}'
pkgdesc='Local-first device sharing command-line tools and daemon'
arch=('x86_64' 'aarch64')
url='{REPO}'
license=('MIT')
provides=('device-share')
conflicts=('device-share')
options=('!strip' '!debug')
source_x86_64=('{base}/device-share-{version}-linux-amd64.tar.gz')
source_aarch64=('{base}/device-share-{version}-linux-arm64.tar.gz')
sha256sums_x86_64=('{hashes["amd64"]}')
sha256sums_aarch64=('{hashes["arm64"]}')

package() {{
    local target cmd
    case "$CARCH" in
        x86_64) target=amd64 ;;
        aarch64) target=arm64 ;;
        *) return 1 ;;
    esac
    local src="$srcdir/device-share-${{_releasever}}-linux-$target"
    local doc="$pkgdir/usr/share/doc/$pkgname"
    for cmd in share shared share-lan share-pair; do
        install -Dm755 "$src/bin/$cmd" "$pkgdir/usr/bin/$cmd"
    done
    install -Dm644 "$src/LICENSE" "$pkgdir/usr/share/licenses/$pkgname/LICENSE"
    for cmd in README.md SECURITY.md GO-MODULES.txt GO-TOOLCHAIN.txt user-service.py; do
        install -Dm644 "$src/$cmd" "$doc/$cmd"
    done
    # Documentation-only template; not an active systemd unit or startup hook.
    sed 's|%h/.local/bin/shared|/usr/bin/shared|' "$src/device-share.service" > "$doc/device-share.service.example"
}}
"""


def stage(version, tag, archive_directory, output):
    if not VERSION.fullmatch(version) or not TAG.fullmatch(tag):
        raise ValueError("provide a safe version and exact release tag")
    hashes = {arch: validate(archive_directory, version, arch) for arch in ("amd64", "arm64")}
    output.mkdir(parents=True, exist_ok=False)
    with (output / "PKGBUILD").open("x", encoding="utf-8", newline="\n") as recipe:
        recipe.write(render(version, tag, hashes))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("version")
    parser.add_argument("tag")
    parser.add_argument("archives", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    try:
        stage(args.version, args.tag, args.archives, args.output)
    except (OSError, ValueError, tarfile.TarError) as exc:
        parser.error(str(exc))
    print(f"Staged review-only Arch recipe: {args.output / 'PKGBUILD'}")


if __name__ == "__main__":
    main()
