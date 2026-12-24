#!/usr/bin/env python3
"""Build a pinned-source, unsigned CLI test artifact into a new directory."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import shutil
import stat
import struct
import subprocess
import sys
import tarfile
import tempfile
import zipfile

ROOT = Path(__file__).resolve().parents[1]
COMMANDS = ("share", "shared", "share-lan", "share-pair")
TARGETS = tuple(f"{system}-{arch}" for system in ("linux", "darwin", "windows") for arch in ("amd64", "arm64"))
MAX_MEMBER = 256 << 20
MAX_TOTAL = 1 << 30


def git(*args):
    return subprocess.check_output(["git", *args], cwd=ROOT, text=True).strip()


def source_tree(commit):
    if not re.fullmatch(r"[0-9a-f]{40}", commit) or git("rev-parse", "HEAD") != commit:
        raise ValueError("select the exact checked-out source commit SHA")
    if git("status", "--porcelain", "--untracked-files=all"):
        raise ValueError("source checkout must be clean")
    return git("rev-parse", "HEAD^{tree}")


def target_host():
    system = platform.system().lower()
    arch = {"aarch64": "arm64", "arm64": "arm64", "amd64": "amd64", "x86_64": "amd64"}.get(platform.machine().lower())
    return f"{system}-{arch}"


def archive_layout(stem, target):
    system = target.split("-")[0]
    suffix = ".exe" if system == "windows" else ""
    binaries = {f"{stem}/bin/{c}{suffix}" for c in COMMANDS}
    docs = {"LICENSE", "README.md", "SECURITY.md", "GO-MODULES.txt", "GO-TOOLCHAIN.txt"}
    if system == "linux":
        docs.update(("device-share.service", "user-service.py"))
    elif system == "darwin":
        docs.add("dev.deviceshare.daemon.plist")
    else:
        # The merged Windows portable builder includes these exact two files.
        docs.update(("user-startup.py", "WINDOWS-STARTUP.md"))
    return binaries, binaries | {f"{stem}/{doc}" for doc in docs}


def check_binary(header, target):
    system, arch = target.split("-")
    if system == "linux":
        valid = (len(header) >= 20 and header[:6] == b"\x7fELF\x02\x01"
                 and struct.unpack_from("<H", header, 16)[0] in (2, 3)
                 and struct.unpack_from("<H", header, 18)[0] == {"amd64": 62, "arm64": 183}[arch])
    elif system == "darwin":
        valid = (len(header) >= 16 and struct.unpack_from("<II", header) == (0xFEEDFACF, {"amd64": 0x01000007, "arm64": 0x0100000C}[arch])
                 and struct.unpack_from("<I", header, 12)[0] == 2)
    else:
        offset = struct.unpack_from("<I", header, 60)[0] if len(header) >= 64 else 0
        valid = (header[:2] == b"MZ" and 64 <= offset <= 4096 and len(header) >= offset + 26
                 and header[offset:offset+4] == b"PE\0\0"
                 and struct.unpack_from("<H", header, offset+4)[0] == {"amd64": 0x8664, "arm64": 0xAA64}[arch]
                 and struct.unpack_from("<H", header, offset+22)[0] & 0x2002 == 2
                 and struct.unpack_from("<H", header, offset+24)[0] == 0x20B)
    if not valid:
        raise ValueError("unexpected executable format or architecture")


def check_archive(path, stem, target, native_binary=None):
    sidecar = path.with_name(path.name + ".sha256")
    if any(p.is_symlink() or not p.is_file() for p in (path, sidecar)) or path.stat().st_size > MAX_TOTAL or sidecar.stat().st_size > 256:
        raise ValueError("missing or oversized artifact")
    with path.open("rb") as stream:
        digest = hashlib.file_digest(stream, "sha256").hexdigest()
    if sidecar.read_bytes() != f"{digest}  {path.name}\n".encode("ascii"):
        raise ValueError("checksum mismatch")
    binaries, expected = archive_layout(stem, target)
    share_path = f"{stem}/bin/share" + (".exe" if target.startswith("windows-") else "")
    total = 0
    seen = set()
    folders = {stem, f"{stem}/bin"} if target.startswith("linux-") else set()

    def validate_file(name, size, mode, is_file, stream):
        nonlocal total
        if not is_file or name not in expected or name in seen or not 0 < size <= MAX_MEMBER:
            raise ValueError("invalid or unexpected archive member")
        seen.add(name)
        total += size
        if total > MAX_TOTAL:
            raise ValueError("archive expands beyond allowed size")
        if name in binaries:
            if not mode & stat.S_IXUSR:
                raise ValueError("non-executable binary")
            header = stream.read(4122)
            check_binary(header, target)
            if native_binary and name == share_path:
                with native_binary.open("xb") as dest:
                    dest.write(header)
                    shutil.copyfileobj(stream, dest, 1 << 20)
                native_binary.chmod(0o700)
                return
        # Consume each bounded member; ZIP CRC and gzip/TAR decoding errors fail.
        while stream.read(1 << 20):
            pass

    if target.startswith("linux-"):
        with tarfile.open(path, "r|gz") as package:
            for member in package:
                if member.name in folders:
                    if member.name in seen or not member.isdir() or member.size:
                        raise ValueError("unexpected archive directory")
                    seen.add(member.name)
                    continue
                if member.name not in expected or not member.isfile() or member.size > MAX_MEMBER:
                    raise ValueError("unexpected TAR member")
                with package.extractfile(member) as stream:
                    validate_file(member.name, member.size, member.mode, member.isfile(), stream)
    else:
        with zipfile.ZipFile(path) as package:
            if len(package.infolist()) != len(expected):
                raise ValueError("unexpected ZIP entry count")
            for member in package.infolist():
                mode = member.external_attr >> 16
                if member.filename not in expected or member.create_system != 3 or member.flag_bits & 1 or not stat.S_ISREG(mode) or member.file_size > MAX_MEMBER:
                    raise ValueError("unexpected ZIP member")
                with package.open(member) as stream:
                    validate_file(member.filename, member.file_size, mode, True, stream)
    if seen != expected | folders:
        raise ValueError("archive entries do not match the expected exact layout")
    return digest


def build(commit, target, output, version=None):
    tree = source_tree(commit)
    if target not in TARGETS:
        raise ValueError("unsupported target")
    output = output.resolve()
    if output.is_relative_to(ROOT) or output.exists():
        raise ValueError("select a new stage directory outside source checkout")
    output.mkdir(mode=0o700, parents=False, exist_ok=False)
    version = version or "rc-" + commit
    if version != "rc-" + commit and version not in ("0.1.0-preview.2", "0.1.0-preview.3", "0.1.0-preview.4", "0.1.0-preview.5", "0.1.0-preview.6", "0.1.0-preview.7"):
        raise ValueError("unsupported named preview version")
    stem = f"device-share-{version}-{target}"
    if target.startswith("linux-"):
        subprocess.run([str(ROOT / "packaging/linux/build-release.sh"), version, target.split("-")[1], str(output)], cwd=ROOT, check=True)
        archive = output / (stem + ".tar.gz")
    else:
        subprocess.run([sys.executable, str(ROOT / "packaging/build-portable.py"), version, target, str(output)], cwd=ROOT, check=True)
        archive = output / (stem + ".zip")
    sidecar = archive.with_name(archive.name + ".sha256")
    if set(output.iterdir()) != {archive, sidecar}:
        raise ValueError("unexpected file in release stage")
    # Run only the just-built share executable, never any downloaded payload.
    native = target == target_host()
    with tempfile.TemporaryDirectory(prefix="rc-cli-smoke-") as tmp:
        exe = Path(tmp) / ("share.exe" if target.startswith("windows-") else "share")
        digest = check_archive(archive, stem, target, exe if native else None)
        if native:
            result = subprocess.check_output([str(exe), "version"], text=True, timeout=20, cwd=tmp).strip()
            print(result)
            if version in ("0.1.0-preview.2", "0.1.0-preview.3", "0.1.0-preview.4", "0.1.0-preview.5", "0.1.0-preview.6", "0.1.0-preview.7") and result != version:
                raise ValueError("CLI version does not match the preview artifact")
    if source_tree(commit) != tree:
        raise ValueError("source changed during build")
    record = {"schema": 1, "commit": commit, "tree": tree, "target": target, "archive": archive.name,
              "sha256": digest, "go_toolchain": subprocess.check_output(["go", "version"], text=True).strip(),
              "native_cli_version_smoke": native, "kind": "unsigned CLI test artifact; not an installer or SBOM"}
    (output / "SOURCE.json").write_text(json.dumps(record, sort_keys=True, indent=2) + "\n", encoding="utf-8", newline="\n")
    print(archive)
    return archive


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("commit", help="exact 40-character checked-out commit SHA")
    parser.add_argument("target", choices=TARGETS)
    parser.add_argument("output", type=Path, help="new directory outside checkout (parent must exist)")
    parser.add_argument("--version", choices=("0.1.0-preview.2", "0.1.0-preview.3", "0.1.0-preview.4", "0.1.0-preview.5", "0.1.0-preview.6", "0.1.0-preview.7"), help="explicit named preview, otherwise commit RC")
    args = parser.parse_args()
    build(args.commit, args.target, args.output, args.version)


if __name__ == "__main__":
    main()
