#!/usr/bin/env python3
"""Assemble and verify exactly one qualified multi-platform preview. No publishing."""
import argparse
import hashlib
import importlib.util
import json
from pathlib import Path
import re
import shutil
import stat
import zipfile

ROOT = Path(__file__).resolve().parents[1]
TAG = "v0.1.0-preview.6"
VERSION = TAG[1:]
APK = f"MeDrop-{VERSION}-debug.apk"
ANDROID_PROV = "android-preview-provenance.json"
ANDROID_REPORT = "android-preview-verification.txt"
PROVENANCE = "release-provenance.json"
SUMS = "SHA256SUMS"
LIMIT = 512 << 20


def module(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    result = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(result)
    return result


cli = module("cli", ROOT / "packaging/build-rc-cli.py")
desktop = module("desktop", ROOT / "packaging/build-rc-desktop.py")
android = module("android_preview", ROOT / "mobile/android/preview-artifact.py")
CLI = cli.TARGETS
DESKTOP = ("linux-amd64", "linux-arm64", "darwin-amd64", "darwin-arm64", "windows-amd64")


def require(ok, message):
    if not ok:
        raise ValueError(message)


def sha(path):
    require(path.is_file() and not path.is_symlink() and 0 < path.stat().st_size <= LIMIT, f"invalid asset: {path.name}")
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def archive_name(kind, target):
    prefix = "device-share" if kind == "cli" else "device-share-desktop"
    suffix = ".tar.gz" if kind == "cli" and target.startswith("linux-") else ".zip"
    return f"{prefix}-{VERSION}-{target}{suffix}"


ARCHIVES = {archive_name("cli", t): ("cli", t) for t in CLI} | {
    archive_name("desktop", t): ("desktop", t) for t in DESKTOP}
PAYLOAD = tuple(sorted((*ARCHIVES, APK, ANDROID_PROV, ANDROID_REPORT, "install.sh")))
ASSETS = tuple(sorted((*PAYLOAD, PROVENANCE, SUMS)))


def checksum_text(directory):
    return "".join(f"{sha(directory / name)}  {name}\n" for name in sorted((*PAYLOAD, PROVENANCE)))


def check_desktop(path, stem, target):
    suffix = ".exe" if target.startswith("windows-") else ""
    executables = {desktop.output_files(target)[0], *(f"bin/{cmd}{suffix}" for cmd in cli.COMMANDS)}
    expected = executables | set(desktop.output_files(target)) | {"LICENSE", "SECURITY.md", "DESKTOP-README.md"}
    with zipfile.ZipFile(path) as bundle:
        members = bundle.infolist()
        require(len(members) == len(expected), "unexpected desktop entry count")
        seen = set()
        total = 0
        for entry in members:
            require(entry.filename.startswith(stem + "/"), "incorrect desktop root")
            name = entry.filename[len(stem) + 1:]
            mode = entry.external_attr >> 16
            total += entry.file_size
            require(name in expected and name not in seen and entry.create_system == 3
                    and stat.S_ISREG(mode) and not entry.flag_bits & 1
                    and 0 < entry.file_size <= cli.MAX_MEMBER and total <= cli.MAX_TOTAL, "unexpected desktop archive member")
            seen.add(name)
            with bundle.open(entry) as stream:
                if name in executables:
                    require(mode & stat.S_IXUSR, "desktop executable bit missing")
                    cli.check_binary(stream.read(4122), target)
                while stream.read(1 << 20):
                    pass
        require(seen == expected, "incomplete desktop archive")


def source_record(directory, kind, target, sha_value, tree):
    name = archive_name(kind, target)
    path = directory / name
    sidecar = directory / (name + ".sha256")
    expected = {name, sidecar.name, "SOURCE.json"}
    require(directory.is_dir() and not directory.is_symlink() and set(p.name for p in directory.iterdir()) == expected, "unexpected builder stage")
    actual = sha(path)
    sha(sidecar)
    record_path = directory / "SOURCE.json"
    sha(record_path)
    require(sidecar.read_bytes() == f"{actual}  {name}\n".encode("ascii"), "checksum mismatch")
    record = json.loads(record_path.read_text())
    require(record["schema"] == 1 and record["commit"] == sha_value and record["tree"] == tree
            and record["target"] == target and record["archive"] == name and record["sha256"] == actual, "builder provenance mismatch")
    if kind == "cli":
        require(record["native_cli_version_smoke"] is (target != "windows-arm64"), "unexpected CLI native version smoke result")
        stem = name[:-7] if target.startswith("linux-") else name[:-4]
        cli.check_archive(path, stem, target)
    else:
        require(record["companion_cli"] == list(cli.COMMANDS) and record["native_cli_version_smoke"] is True
                and record["native_launch_tested"] is False
                and record["native_cli_loopback_smoke"] is target.startswith("linux-"), "unexpected desktop qualification")
        check_desktop(path, name[:-4], target)
    return path, record


def assemble(downloads, destination, commit, tree, installer):
    validate_revision(commit, tree)
    stages = {f"{kind}-{commit}-{target}" for kind, target in ARCHIVES.values()} | {f"android-preview-{commit}"}
    require(downloads.is_dir() and not downloads.is_symlink() and set(p.name for p in downloads.iterdir()) == stages,
            "wrong or incomplete workflow artifact set")
    android_dir = downloads / f"android-preview-{commit}"
    require(android_dir.is_dir() and not android_dir.is_symlink(), "invalid Android stage")
    android.verify(android_dir, TAG, commit)
    require(not destination.exists() and not destination.is_symlink(), "use fresh destination")
    destination.mkdir(mode=0o700)
    records = {}
    for name, (kind, target) in sorted(ARCHIVES.items()):
        path, record = source_record(downloads / f"{kind}-{commit}-{target}", kind, target, commit, tree)
        shutil.copyfile(path, destination / name)
        records[name] = record
    for name in (APK, ANDROID_PROV, ANDROID_REPORT):
        sha(android_dir / name)
        shutil.copyfile(android_dir / name, destination / name)
    sha(installer)
    shutil.copyfile(installer, destination / "install.sh")
    manifest = {
        "schema": 1, "tag": TAG, "commit": commit, "tree": tree,
        "archives": records,
        "android": json.loads((destination / ANDROID_PROV).read_text()),
        "assets": {name: {"sha256": sha(destination / name), "bytes": (destination / name).stat().st_size} for name in PAYLOAD},
        "qualification": "Portable preview assets, not production signing or physical device acceptance.",
    }
    (destination / PROVENANCE).write_text(json.dumps(manifest, sort_keys=True, indent=2) + "\n")
    (destination / SUMS).write_text(checksum_text(destination))
    verify(destination, commit, tree)


def validate_revision(commit, tree):
    require(re.fullmatch("[0-9a-f]{40}", commit) and re.fullmatch("[0-9a-f]{40}", tree), "invalid exact source identity")


def verify(directory, commit, tree):
    validate_revision(commit, tree)
    require(directory.is_dir() and not directory.is_symlink() and set(p.name for p in directory.iterdir()) == set(ASSETS), "unexpected release assets")
    for name in ASSETS:
        sha(directory / name)
    require((directory / SUMS).read_text() == checksum_text(directory), "central checksum inventory mismatch")
    data = json.loads((directory / PROVENANCE).read_text())
    require(data["schema"] == 1 and data["tag"] == TAG and data["commit"] == commit and data["tree"] == tree,
            "release source mismatch")
    require(set(data["archives"]) == set(ARCHIVES) and set(data["assets"]) == set(PAYLOAD), "incomplete provenance records")
    for name in PAYLOAD:
        require(data["assets"][name] == {"sha256": sha(directory / name), "bytes": (directory / name).stat().st_size}, f"asset mismatch: {name}")
    for name, (kind, target) in ARCHIVES.items():
        record = data["archives"][name]
        require(record["commit"] == commit and record["tree"] == tree and record["target"] == target
                and record["archive"] == name and record["sha256"] == data["assets"][name]["sha256"], "archive provenance mismatch")
    apk = data["android"]
    require(apk == json.loads((directory / ANDROID_PROV).read_text()) and apk["source_commit"] == commit and apk["tag"] == TAG
            and apk["apk"] == APK and apk["version_code"] == 6 and apk["version_name"] == VERSION
            and apk["native_launch"] == android.NATIVE_REQUIRED
            and apk["apk_sha256"] == data["assets"][APK]["sha256"], "Android provenance mismatch")
    android.validate_paired_evidence(apk.get("paired_transfer"), apk["apk_sha256"], TAG)
    print(f"Verified {len(ASSETS)} exact preview assets at {commit}")


def notes(directory, commit, tree, repo, run, output):
    verify(directory, commit, tree)
    require(repo.lower() == "moneytosms/medrop" and re.fullmatch("[0-9]+", run), "invalid release source")
    record = json.loads((directory / PROVENANCE).read_text())
    native = record["android"]["native_launch"]
    output.write_text(f"""# MeDrop 0.1.0-preview.6 — multi-platform test build

A portable testing prerelease, not a production-signed stable V1.

## What changed

- Android and desktop now open on a device-first workspace. One Find devices action, a unified list of paired, nearby and unverified Tailscale devices, tap to Pair or Share, and separate receiving controls. Pairing, Send, Activity, Inbox and Settings remain distinct flows.
- Choose an assigned private Wi-Fi or VPN address to start receiving, rather than editing a bind address in an everyday send flow. Desktop can show unpaired Tailscale address hints from the local Tailscale CLI. A hint does not prove reachability or that MeDrop is installed, and never grants trust. Android cannot read the separate VPN app's peer inventory directly. Pair one MeDrop computer and explicitly grant access to its session-scoped Tailscale suggestions, then select it as the Android source. QR, private IP and MagicDNS remain alternatives. Both devices must still verify fingerprints.

- Faster queue wake-up and indexed SQLite receipt persistence. Controlled loopback measurements: 1 KiB median 467 to 17 ms, 1,000 small files 7.82 to 2.56 s, and 100 MiB 1.49 to 0.89 s. These are not physical LAN or VPN speed claims. See [combined benchmark evidence](https://github.com/{repo}/blob/{commit}/benchmarks/COMBINED-PERFORMANCE.md).

## Build and qualification

- Source: `{commit}`; exact CI: https://github.com/{repo}/actions/runs/{run}
- Android universal debug APK: Android 8.0+, code 6, version {VERSION}. CI debug certificates may differ from earlier previews, so an in-place upgrade cannot be promised. A reinstall deletes private app data; use disposable data and preserve important files outside the app.
- Android native launch: {native}
- Retains the Android receive-time fixes for seccomp chmod and hard-link publication failures using descriptor-based metadata and API-gated atomic no-replace publication. APK minimum SDK is 26 (Android 8.0); new native receiving is disabled on Android 8–10 and requires Android 11+ with the supported public no-replace primitive. Native send on older versions is not emulator-qualified here. Android explicit overwrite/replace is unavailable; no destination is silently replaced. The paired native test verifies text in both directions, explicit Copy/Paste without submitting, mutual fingerprint trust and loopback binding, incoming 4,099-byte binary receipt, exact persisted queue/inbox counts with no extra jobs, and stable process on the exact API35 hosted x86_64 emulator. The same exact APK gate also verifies SAF Save As to a new target, picker cancellation without submission, file selection without submission, and a byte-exact 2,050-byte outbound binary transfer after explicit Send. The native driver also verifies a user-selected private listener, a temporary private QR claim listener closed on Back without losing the transfer listener, Stop closure, no unauthorized trust/jobs/inbox, and restoration of loopback without changing the device fingerprint. The native smoke also exercises the paired-source Tailscale grant, untrusted candidate review and revocation using a synthetic roster over an actual pinned connection. Physical phones and independent LAN/VPN remain unverified.
- Desktop ZIPs: Linux x64/ARM64, macOS Intel/Apple Silicon, Windows x64. Each includes its matching four CLI/daemon binaries in `bin/`; start the daemon explicitly. No automatic network exposure, service installation, production signature or notarization is included. Linux needs GTK3/WebKitGTK 4.1 and Windows needs WebView2.
- CLI archives: Linux, macOS and Windows x64/ARM64. Windows ARM64 is cross-compiled and architecture-checked, not native-smoked. All other CLI targets, plus desktop companion CLI, execute the version smoke on their native runner. Both Linux desktop companion packages also run the real two-daemon loopback transfer/sync smoke and check GUI runtime linkage, not GUI launch.
- Curl-based CLI installer: read the [installation guide](https://github.com/{repo}/tree/{commit}) and verify `SHA256SUMS`. The installer does not start a daemon or configure autostart.

The complete digest and source inventory is in `SHA256SUMS` and `release-provenance.json`. Android metadata and signature/16 KiB alignment evidence are separately supplied. Portable builds, exact Core CI, host checks and the recorded emulator check do not establish physical-device or native desktop GUI acceptance. See the [V1 implementation map](https://github.com/{repo}/blob/{commit}/docs/V1-IMPLEMENTATION-MAP.md) and [landing page](https://moneytosms.github.io/MeDrop/).

Loopback is the default. Choose a private reachable IP only when needed, verify full fingerprints independently before pairing, and use synthetic data when testing.
""", encoding="utf-8")


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("command", choices=("assemble", "verify", "notes", "names"))
    p.add_argument("args", nargs="*")
    a = p.parse_args()
    if a.command == "names":
        require(not a.args, "names takes no arguments")
        print("\n".join(ASSETS))
    elif a.command == "assemble":
        downloads, dest, commit, tree, installer = a.args
        assemble(Path(downloads), Path(dest), commit, tree, Path(installer))
    elif a.command == "verify":
        dest, commit, tree = a.args
        verify(Path(dest), commit, tree)
    else:
        dest, commit, tree, repo, run, output = a.args
        notes(Path(dest), commit, tree, repo, run, Path(output))


if __name__ == "__main__":
    main()
