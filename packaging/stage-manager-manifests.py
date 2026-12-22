#!/usr/bin/env python3
"""Stage hash-pinned Homebrew Cask and Scoop manifests from portable ZIPs.

No downloads, installation, signing or publication. Produce definitions for
review only after actual release archives are available.
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import stat
import struct
from zipfile import BadZipFile, ZipFile

COMMANDS = ("share", "shared", "share-lan", "share-pair")
TARGETS = ("darwin-amd64", "darwin-arm64", "windows-amd64", "windows-arm64")
REPOSITORY = "https://github.com/moneytosms/MeDrop"
VERSION = re.compile(r"[0-9][A-Za-z0-9._-]{0,63}\Z")
TAG = re.compile(r"[A-Za-z0-9][A-Za-z0-9._-]{0,63}\Z")
MAX_ENTRY = 256 * 1024 * 1024
MAX_TOTAL = 1024 * 1024 * 1024


def binary_matches(archive, name, target):
    os_name, arch = target.split("-")
    with archive.open(name) as stream:
        if os_name == "darwin":
            header = stream.read(16)
            if len(header) != 16:
                return False
            magic, cpu, _, kind = struct.unpack("<IIII", header)
            return (
                magic == 0xFEEDFACF
                and cpu == {"amd64": 0x01000007, "arm64": 0x0100000C}[arch]
                and kind == 2  # MH_EXECUTE
            )
        header = stream.read(64)
        if len(header) != 64 or header[:2] != b"MZ":
            return False
        offset = struct.unpack_from("<I", header, 60)[0]
        if not 64 <= offset <= 4096:
            return False
        stream.seek(offset)
        pe = stream.read(26)
        if len(pe) != 26 or pe[:4] != b"PE\0\0":
            return False
        machine = struct.unpack_from("<H", pe, 4)[0]
        flags = struct.unpack_from("<H", pe, 22)[0]
        magic = struct.unpack_from("<H", pe, 24)[0]
        return (
            machine == {"amd64": 0x8664, "arm64": 0xAA64}[arch]
            and flags & 0x0002 != 0  # executable image
            and flags & 0x2000 == 0  # not DLL
            and magic == 0x20B  # PE32+
        )


def validate_archive(directory, version, target):
    stem = f"device-share-{version}-{target}"
    path = directory / (stem + ".zip")
    sidecar = directory / (path.name + ".sha256")
    if path.is_symlink() or sidecar.is_symlink():
        raise ValueError(f"{target}: select regular release files")
    if not path.is_file() or not sidecar.is_file() or path.stat().st_size > MAX_TOTAL:
        raise ValueError(f"{target}: missing or oversized release archive")
    suffix = ".exe" if target.startswith("windows-") else ""
    binaries = {f"{stem}/bin/{cmd}{suffix}" for cmd in COMMANDS}
    docs = {f"{stem}/{name}" for name in ("LICENSE", "README.md", "SECURITY.md", "GO-MODULES.txt", "GO-TOOLCHAIN.txt")}
    if target.startswith("darwin-"):
        docs.add(f"{stem}/dev.deviceshare.daemon.plist")
    if target.startswith("windows-"):
        docs |= {f"{stem}/user-startup.py", f"{stem}/WINDOWS-STARTUP.md"}
    expected = binaries | docs
    with path.open("rb") as stream:
        before = os.fstat(stream.fileno())
        digest = hashlib.file_digest(stream, "sha256").hexdigest()
        if sidecar.stat().st_size > 256 or sidecar.read_bytes() != f"{digest}  {path.name}\n".encode("ascii"):
            raise ValueError(f"{target}: checksum sidecar disagrees with archive")
        stream.seek(0)
        with ZipFile(stream) as archive:
            entries = archive.infolist()
            if len(entries) != len(expected) or {entry.filename for entry in entries} != expected:
                raise ValueError(f"{target}: unexpected or missing ZIP entries")
            total = 0
            for entry in entries:
                mode = entry.external_attr >> 16
                total += entry.file_size
                if (entry.create_system != 3 or not stat.S_ISREG(mode)
                        or entry.file_size > MAX_ENTRY or total > MAX_TOTAL
                        or entry.flag_bits & 1):
                    raise ValueError(f"{target}: unexpected ZIP entry metadata")
                if entry.filename in binaries and (not mode & stat.S_IXUSR or not binary_matches(archive, entry.filename, target)):
                    raise ValueError(f"{target}: wrong binary architecture or format")
            if archive.testzip() is not None:
                raise ValueError(f"{target}: ZIP CRC check failed")
        after = os.fstat(stream.fileno())
        current = path.stat()
        if ((before.st_size, before.st_mtime_ns, before.st_ctime_ns)
                != (after.st_size, after.st_mtime_ns, after.st_ctime_ns)
                or not os.path.samestat(after, current)):
            raise ValueError(f"{target}: release archive changed during validation")
    return digest


def manifests(version, tag, hashes):
    release = f"{REPOSITORY}/releases/download/{tag}"
    # Neither manager definition contains a service or startup stanza.
    cask = [
        'cask "device-share" do',
        '  arch arm: "arm64", intel: "amd64"',
        '',
        f'  version "{version}"',
        f'  sha256 arm: "{hashes["darwin-arm64"]}",',
        f'         intel: "{hashes["darwin-amd64"]}"',
        '',
        f'  url "{release}/device-share-#{{version}}-darwin-#{{arch}}.zip"',
        '  name "Device Share CLI"',
        '  desc "Local-first device sharing command-line tools and daemon"',
        f'  homepage "{REPOSITORY}"',
        '',
        '  depends_on :macos',
        '',
    ]
    for cmd in COMMANDS:
        cask.append(f'  binary "device-share-#{{version}}-darwin-#{{arch}}/bin/{cmd}"')
    cask += ['', '  caveats "No daemon or startup service is enabled. Stop any manually started service before uninstalling."', 'end', '']

    scoop = {
        "version": version,
        "description": "Local-first device sharing command-line tools and daemon",
        "homepage": REPOSITORY,
        "license": "MIT",
        "architecture": {
            label: {
                "url": f"{release}/device-share-{version}-{target}.zip",
                "hash": hashes[target],
                "extract_dir": f"device-share-{version}-{target}",
            }
            for label, target in (("64bit", "windows-amd64"), ("arm64", "windows-arm64"))
        },
        "bin": [f"bin/{cmd}.exe" for cmd in COMMANDS],
        "notes": "No daemon or startup service is enabled. Stop any manually started service before uninstalling.",
    }
    return "\n".join(cask), json.dumps(scoop, indent=2) + "\n"


def stage(version, tag, directory, output):
    if not VERSION.fullmatch(version) or not TAG.fullmatch(tag):
        raise ValueError("provide a safe release version and exact release tag")
    hashes = {
        target: validate_archive(directory, version, target)
        for target in TARGETS
    }
    cask, scoop = manifests(version, tag, hashes)
    # Definitions are staged into a new directory to avoid replacing an
    # already reviewed manifest.
    output.mkdir(parents=True, exist_ok=False)
    with (output / "device-share.rb").open("x", encoding="utf-8", newline="\n") as stream:
        stream.write(cask)
    with (output / "device-share.json").open("x", encoding="utf-8", newline="\n") as stream:
        stream.write(scoop)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("version")
    parser.add_argument("tag", help="exact GitHub release tag, such as v0.1.0")
    parser.add_argument("archives", type=Path, help="directory containing four ZIP archives and SHA-256 sidecars")
    parser.add_argument("output", type=Path, help="new directory for review-only definitions")
    args = parser.parse_args()
    try:
        stage(args.version, args.tag, args.archives, args.output)
    except (OSError, ValueError, BadZipFile, RuntimeError, NotImplementedError) as exc:
        parser.error(str(exc))
    print(f"Staged review-only manifests: {args.output}")


if __name__ == "__main__":
    main()
