#!/usr/bin/env python3
"""Build unsigned portable macOS/Windows CLI archives; never publish or install."""
import argparse
import hashlib
import os
from pathlib import Path
import re
import subprocess
import tempfile
from zipfile import ZIP_DEFLATED, ZipFile, ZipInfo

ROOT = Path(__file__).resolve().parents[1]
COMMANDS = ("share", "shared", "share-lan", "share-pair")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("version")
    parser.add_argument("target", choices=("darwin-amd64", "darwin-arm64", "windows-amd64", "windows-arm64"))
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._-]{0,63}", args.version):
        parser.error("invalid release version")
    args.output.mkdir(parents=True, exist_ok=True)
    stem = f"device-share-{args.version}-{args.target}"
    os_name, arch = args.target.split("-")
    suffix = ".exe" if os_name == "windows" else ""
    env = dict(os.environ, GOOS=os_name, GOARCH=arch, CGO_ENABLED="0", GOAMD64="v1",
               GOARM64="v8.0", GOENV="off", GOWORK="off", GOFLAGS="")
    with tempfile.TemporaryDirectory(prefix="portable-", dir=args.output) as tmp:
        tmp = Path(tmp).resolve()
        archive = tmp / (stem + ".zip")
        with ZipFile(archive, "w", compression=ZIP_DEFLATED, compresslevel=9) as out:
            def add(name, data, mode=0o644):
                entry = ZipInfo(stem + "/" + name, (2026, 1, 1, 0, 0, 0))
                entry.create_system = 3
                entry.external_attr = (0o100000 | mode) << 16
                out.writestr(entry, data, compress_type=ZIP_DEFLATED, compresslevel=9)
            modules = []
            for cmd in COMMANDS:
                name = cmd + suffix
                binary = tmp / name
                flags = [f"-ldflags=-X main.releaseVersion={args.version}"] if cmd == "share" and args.version in ("0.1.0-preview.2", "0.1.0-preview.3", "0.1.0-preview.4", "0.1.0-preview.5", "0.1.0-preview.6", "0.1.0-preview.7") else []
                subprocess.run(["go", "build", "-mod=readonly", "-trimpath", "-buildvcs=false",
                                *flags, "-o", binary, "./cmd/" + cmd], cwd=ROOT, env=env, check=True)
                modules.append(subprocess.check_output(["go", "version", "-m", name], cwd=tmp))
                add("bin/" + name, binary.read_bytes(), mode=0o755)
            for doc in ("LICENSE", "README.md", "SECURITY.md"):
                add(doc, (ROOT / doc).read_bytes())
            if os_name == "darwin":
                service = ROOT / "packaging/macos/dev.deviceshare.daemon.plist"
                add(service.name, service.read_bytes())
            elif os_name == "windows":
                for source, name in (("user-startup.py", "user-startup.py"), ("README.md", "WINDOWS-STARTUP.md")):
                    add(name, (ROOT / "packaging/windows" / source).read_bytes())
            add("GO-MODULES.txt", b"".join(modules))
            add("GO-TOOLCHAIN.txt", subprocess.check_output(["go", "version"]))
        with ZipFile(archive) as package:
            if package.testzip():
                raise RuntimeError("archive verification failed")
        with archive.open("rb") as stream:
            checksum = hashlib.file_digest(stream, "sha256").hexdigest()
        sums = tmp / (archive.name + ".sha256")
        sums.write_bytes(f"{checksum}  {archive.name}\n".encode("ascii"))
        os.replace(archive, args.output / archive.name)
        os.replace(sums, args.output / sums.name)
        print(args.output / archive.name)


if __name__ == "__main__":
    main()
