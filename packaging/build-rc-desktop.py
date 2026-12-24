#!/usr/bin/env python3
"""Build and stage an unsigned native Wails test artifact; never launch it."""
import argparse
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import plistlib
import shutil
import stat
import subprocess
import tempfile
import sys
from zipfile import ZipFile, ZipInfo, ZIP_DEFLATED

ROOT = Path(__file__).resolve().parents[1]
DESKTOP = ROOT / "apps/desktop"
GO = "1.26.12"
NODE = "24.23.0"
NPM = "11.21.3"
WAILS = "v2.17.4"
PREVIEW_VERSIONS = ("0.1.0-preview.2", "0.1.0-preview.3", "0.1.0-preview.4", "0.1.0-preview.5", "0.1.0-preview.6", "0.1.0-preview.7")
MAX_FILE = 256 << 20

# Share exact source pin and platform executable header checks with CLI staging.
_spec = importlib.util.spec_from_file_location("rc_cli", Path(__file__).with_name("build-rc-cli.py"))
cli = importlib.util.module_from_spec(_spec)
_spec.loader.exec_module(cli)


def output_files(target):
    system = target.split("-")[0]
    if system == "darwin":
        return ("MeDrop.app/Contents/MacOS/device-share-desktop",
                "MeDrop.app/Contents/Info.plist",
                "MeDrop.app/Contents/Resources/iconfile.icns",
                # Wails signs the app ad hoc. Without this seal macOS calls it damaged.
                "MeDrop.app/Contents/_CodeSignature/CodeResources")
    return ("device-share-desktop.exe" if system == "windows" else "device-share-desktop",)


def inspect_bundle(directory, target):
    expected = set(output_files(target))
    folders = {str(Path(name).parent).replace(os.sep, "/") for name in expected}
    folders |= {str(parent).replace(os.sep, "/") for name in expected for parent in Path(name).parents}
    folders.discard(".")
    if directory.is_symlink() or not directory.is_dir() or getattr(directory.lstat(), "st_file_attributes", 0) & 0x400:
        raise ValueError("missing ordinary native build directory")
    seen = set()
    for item in directory.rglob("*"):
        rel = item.relative_to(directory).as_posix()
        info = item.lstat()
        mode = info.st_mode
        if getattr(info, "st_file_attributes", 0) & 0x400:
            raise ValueError(f"unexpected reparse point: {rel}")
        if stat.S_ISDIR(mode) and rel in folders:
            continue
        if rel not in expected or not stat.S_ISREG(mode) or not 0 < item.stat().st_size <= MAX_FILE:
            raise ValueError(f"unexpected desktop build entry: {rel}")
        seen.add(rel)
    if seen != expected:
        raise ValueError("native desktop output has missing entries")
    exe = directory / output_files(target)[0]
    with exe.open("rb") as stream:
        cli.check_binary(stream.read(4122), target)
    if target.startswith("darwin-"):
        plist = directory / "MeDrop.app/Contents/Info.plist"
        if plist.stat().st_size > 65536:
            raise ValueError("oversized app Info.plist")
        info = plistlib.loads(plist.read_bytes())
        expected_metadata = {"CFBundleExecutable": exe.name, "CFBundlePackageType": "APPL",
                             "CFBundleIconFile": "iconfile", "CFBundleName": "MeDrop",
                             "CFBundleDisplayName": "MeDrop", "CFBundleIdentifier": "com.wails.Device Share"}
        if any(info.get(key) != value for key, value in expected_metadata.items()):
            raise ValueError("unexpected app bundle metadata")
        icon = directory / "MeDrop.app/Contents/Resources/iconfile.icns"
        with icon.open("rb") as stream:
            if stream.read(4) != b"icns":
                raise ValueError("invalid ICNS app icon")
    return exe


def stage_bundle(directory, target, stage, commit, tree, versions, version=None, companion=None, companion_loopback=False):
    exe = inspect_bundle(directory, target)
    if version is not None and version not in PREVIEW_VERSIONS:
        raise ValueError("unsupported named preview version")
    stem = f"device-share-desktop-{version or ('rc-' + commit)}-{target}"
    archive = stage / (stem + ".zip")
    docs = {"LICENSE": ROOT / "LICENSE", "SECURITY.md": ROOT / "SECURITY.md", "DESKTOP-README.md": DESKTOP / "README.md"}
    files = {name: directory / name for name in output_files(target)} | docs
    executables = {exe}
    if companion is not None:
        suffix = ".exe" if target.startswith("windows-") else ""
        expected = {cmd + suffix for cmd in cli.COMMANDS}
        if companion.is_symlink() or not companion.is_dir() or set(p.name for p in companion.iterdir()) != expected:
            raise ValueError("unexpected companion CLI directory")
        for name in expected:
            path = companion / name
            if path.is_symlink() or not path.is_file() or not 0 < path.stat().st_size <= MAX_FILE:
                raise ValueError("invalid companion CLI file")
            with path.open("rb") as source:
                cli.check_binary(source.read(4122), target)
            files[f"bin/{name}"] = path
            executables.add(path)
    if version is not None and companion is None:
        raise ValueError("named preview desktop archive requires matching CLI companions")
    # No source tree, embedded runtime state, WebView bootstrapper or installer.
    with ZipFile(archive, "x", compression=ZIP_DEFLATED, compresslevel=9) as out:
        for name, path in sorted(files.items()):
            entry = ZipInfo(f"{stem}/{name}", (2026, 1, 1, 0, 0, 0))
            entry.create_system = 3
            entry.external_attr = (stat.S_IFREG | (0o755 if path in executables else 0o644)) << 16
            entry.compress_type = ZIP_DEFLATED
            with path.open("rb") as source, out.open(entry, "w") as dest:
                shutil.copyfileobj(source, dest, 1 << 20)
    with ZipFile(archive) as package:
        expected = {f"{stem}/{name}" for name in files}
        if {entry.filename for entry in package.infolist()} != expected or package.testzip() is not None:
            raise ValueError("desktop archive failed verification")
    with archive.open("rb") as stream:
        digest = hashlib.file_digest(stream, "sha256").hexdigest()
    archive.with_name(archive.name + ".sha256").write_bytes(f"{digest}  {archive.name}\n".encode("ascii"))
    record = {"schema": 1, "commit": commit, "tree": tree, "target": target, "archive": archive.name,
              "sha256": digest, "toolchains": versions, "native_launch_tested": False,
              "kind": "native-built unsigned desktop test archive; no installer; not maintainer-signed"}
    if companion is not None:
        record["companion_cli"] = list(cli.COMMANDS)
        record["native_cli_version_smoke"] = True
        record["native_cli_loopback_smoke"] = companion_loopback
        record["kind"] = "portable native-built desktop preview with matching CLI; not maintainer-signed; no installer"
    (stage / "SOURCE.json").write_text(json.dumps(record, sort_keys=True, indent=2) + "\n", encoding="utf-8", newline="\n")
    return archive


def tool_version(args, env):
    return subprocess.check_output(args, cwd=ROOT, env=env, text=True).strip()


def qualify_linux_companion(exe, companion, cwd):
    linkage = subprocess.check_output(["ldd", str(exe)], text=True)
    if "not found" in linkage:
        raise ValueError("unresolved native desktop runtime library")
    subprocess.run([sys.executable, str(ROOT / "tests/smoke.py"),
                    "--native-sync", "--cli", str(companion / "share"),
                    "--daemon", str(companion / "shared")], cwd=cwd,
                   env=dict(os.environ, DEVICE_SHARE_IDENTITY_BACKEND="file"),
                   check=True, timeout=180)


def build(commit, target, stage, version=None):
    tree = cli.source_tree(commit)
    if target != cli.target_host() or target not in cli.TARGETS:
        raise ValueError("desktop staging requires the native target OS and CPU")
    stage = stage.resolve()
    if stage.is_relative_to(ROOT) or stage.exists():
        raise ValueError("select a new stage directory outside source checkout")
    # Fresh disposable checkout only; do not clean or reuse previous builds.
    for rel in ("build/bin", "frontend/node_modules", "frontend/dist", "frontend/wailsjs"):
        candidate = DESKTOP / rel
        if candidate.exists() or candidate.is_symlink():
            raise ValueError(f"use a fresh checkout without {rel}")
    system = target.split("-")[0]
    env = dict(os.environ, GOTELEMETRY="off", GOTOOLCHAIN="local", GOENV="off", GOWORK="off", GOFLAGS="-mod=readonly",
               CGO_ENABLED="0" if system == "windows" else "1", npm_config_audit="false", npm_config_fund="false")
    env.pop("GOOS", None)
    env.pop("GOARCH", None)
    npm = shutil.which("npm.cmd" if system == "windows" else "npm")
    if not npm:
        raise ValueError("missing pinned npm from Node distribution")
    versions = {"go": tool_version(["go", "version"], env), "node": tool_version(["node", "--version"], env),
                "npm": tool_version([npm, "--version"], env), "wails": WAILS}
    if versions["go"] != f"go version go{GO} {target.replace('-', '/')}" or versions["node"] != "v" + NODE or versions["npm"] != NPM:
        raise ValueError("exact native Go/Node/npm toolchains required; see RC-DESKTOP.md")
    # Record native toolchain versions, but don't install any OS prerequisites.
    if system == "linux":
        versions["gtk"] = tool_version(["pkg-config", "--modversion", "gtk+-3.0"], env)
        versions["webkit"] = tool_version(["pkg-config", "--modversion", "webkit2gtk-4.1"], env)
        versions["cc"] = tool_version(["cc", "--version"], env).splitlines()[0]
    elif system == "darwin":
        versions["xcode"] = tool_version(["xcodebuild", "-version"], env)
    if version is not None and version not in PREVIEW_VERSIONS:
        raise ValueError("unsupported named preview version")
    stage.mkdir(mode=0o700, parents=False, exist_ok=False)
    with tempfile.TemporaryDirectory(prefix="wails-cli-") as tools:
        # Build CLI in private temp directory, never install it into user's PATH.
        install_env = dict(env, GOBIN=tools, GOFLAGS="")
        subprocess.run(["go", "install", f"github.com/wailsapp/wails/v2/cmd/wails@{WAILS}"], cwd=ROOT, env=install_env, check=True)
        wails = Path(tools) / ("wails.exe" if system == "windows" else "wails")
        # Run the existing locked production frontend pipeline explicitly.
        subprocess.run([npm, "ci"], cwd=DESKTOP / "frontend", env=env, check=True)
        subprocess.run([npm, "run", "build"], cwd=DESKTOP / "frontend", env=env, check=True)
        cmd = [str(wails), "build", "-platform", target.replace("-", "/"), "-s", "-skipbindings", "-nosyncgomod", "-m", "-trimpath"]
        if system == "linux":
            cmd += ["-tags", "webkit2_41"]
        elif system == "windows":
            # Missing WebView2 should report an error; never download at runtime.
            cmd += ["-webview2", "error"]
        subprocess.run(cmd, cwd=DESKTOP, env=env, check=True)
        if cli.source_tree(commit) != tree:
            raise ValueError("tracked source changed during desktop build")
        companion = None
        companion_loopback = False
        if version is not None:
            companion = Path(tools) / "companion"
            companion.mkdir()
            suffix = ".exe" if system == "windows" else ""
            cli_env = dict(env, CGO_ENABLED="0", GOOS=system, GOARCH=target.split("-")[1], GOAMD64="v1", GOARM64="v8.0")
            for command in cli.COMMANDS:
                out = companion / (command + suffix)
                flags = [f"-ldflags=-X main.releaseVersion={version}"] if command == "share" else []
                subprocess.run(["go", "build", "-mod=readonly", "-trimpath", "-buildvcs=false", *flags, "-o", str(out), "./cmd/" + command],
                               cwd=ROOT, env=cli_env, check=True)
            result = subprocess.check_output([str(companion / ("share" + suffix)), "version"], text=True, cwd=tools, timeout=20).strip()
            print(result)
            if result != version:
                raise ValueError("desktop companion CLI version mismatch")
            if system == "linux":
                # Check the native Wails binary's actual dynamic library
                # resolution and run the real paired CLI/daemon smoke against
                # the exact binaries we will bundle. No GUI is launched.
                exe = inspect_bundle(DESKTOP / "build/bin", target)
                qualify_linux_companion(exe, companion, tools)
                companion_loopback = True
        if cli.source_tree(commit) != tree:
            raise ValueError("tracked source changed during companion build")
        archive = stage_bundle(DESKTOP / "build/bin", target, stage, commit, tree, versions, version, companion, companion_loopback)
    print(archive)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("commit")
    parser.add_argument("target", choices=cli.TARGETS)
    parser.add_argument("output", type=Path)
    parser.add_argument("--version", choices=PREVIEW_VERSIONS, help="explicit named preview bundles matching CLI")
    args = parser.parse_args()
    build(args.commit, args.target, args.output, args.version)


if __name__ == "__main__":
    main()
