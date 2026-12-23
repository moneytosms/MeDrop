#!/usr/bin/env python3
"""Create/check the explicit preview asset inventory, without network writes."""
import hashlib
import json
from pathlib import Path
import re
import sys

TAG = "v0.1.0-preview.1"
APK = "MeDrop-0.1.0-preview.1-debug.apk"
PROVENANCE = "android-preview-provenance.json"
REPORT = "android-preview-verification.txt"
SUMS = "SHA256SUMS"
VERSIONS = {TAG: (APK, 1), "v0.1.0-preview.2": ("MeDrop-0.1.0-preview.2-debug.apk", 2),
            "v0.1.0-preview.3": ("MeDrop-0.1.0-preview.3-debug.apk", 3)}
PAYLOADS = (APK, PROVENANCE, REPORT)

def payloads(tag):
    return (VERSIONS[tag][0], PROVENANCE, REPORT)
NATIVE_REQUIRED = 'Passed: API 35 x86_64 fresh hosted emulator launch, stable process, default loopback engine start/stop/restart, no trusted devices, navigation and disabled empty send/blank trust smoke (not paired transfer or real-device testing).'
NATIVE_STATUS = (
    "Passed: API 35 fresh hosted emulator launch, navigation, disabled empty send and blank pairing trust smoke (not paired transfer or real-device testing).",
    "Not run: hosted KVM unavailable; native launch and physical Android tests remain pending.",
    "Not run: hosted emulator launch smoke disabled; physical Android tests remain pending.",
    NATIVE_REQUIRED,
)


def require(condition, reason):
    if not condition:
        raise ValueError(reason)


def digest(path):
    require(path.is_file() and not path.is_symlink(), f"Not a regular asset: {path.name}")
    result = hashlib.sha256()
    with path.open("rb") as stream:
        for block in iter(lambda: stream.read(1024 * 1024), b""):
            result.update(block)
    return result.hexdigest()


def validate_request(tag, sha):
    require(tag in VERSIONS, "Unsupported preview tag")
    require(re.fullmatch(r"[0-9a-f]{40}", sha), "Expected exact source commit SHA")


def expected_checksum_text(root, tag=TAG):
    return "".join(f"{digest(root / name)}  {name}\n" for name in payloads(tag))


def stage(root, tag, sha, cert, native_file):
    validate_request(tag, sha)
    require(re.fullmatch(r"[0-9a-fA-F]{64}", cert), "Invalid signing certificate digest")
    apk, version_code = VERSIONS[tag]
    require(set(p.name for p in root.iterdir()) == {apk, REPORT}, "Unexpected staging file")
    native = native_file.read_text(encoding="utf-8").strip()
    require(native in NATIVE_STATUS, "Unexpected native test result")
    if tag == "v0.1.0-preview.3":
        require(native == NATIVE_REQUIRED, "Preview.3 requires successful actual native runtime qualification")
    data = {
        "schema": 1,
        "source_commit": sha,
        "tag": tag,
        "apk": apk,
        "apk_sha256": digest(root / apk),
        "package": "dev.deviceshare.android",
        "version_name": tag.removeprefix("v"),
        "version_code": version_code,
        "min_sdk": 26,
        "target_sdk": 35,
        "abi": ["arm64-v8a", "armeabi-v7a", "x86", "x86_64"],
        "signature": "debug (CI-generated, not production signing)",
        "certificate_sha256": cert.lower(),
        "native_launch": native,
        "physical_devices": "Not verified",
    }
    (root / PROVENANCE).write_text(json.dumps(data, indent=2) + "\n", encoding="utf-8")
    (root / SUMS).write_text(expected_checksum_text(root, tag), encoding="utf-8")
    verify(root, tag, sha)


def verify(root, tag, sha):
    validate_request(tag, sha)
    apk, version_code = VERSIONS[tag]
    files = payloads(tag)
    require(set(p.name for p in root.iterdir()) == set(files) | {SUMS}, "Unexpected release asset set")
    for name in (*files, SUMS):
        digest(root / name)  # rejects symlinks and missing paths
    data = json.loads((root / PROVENANCE).read_text(encoding="utf-8"))
    expected = {
        "schema": 1,
        "source_commit": sha,
        "tag": tag,
        "apk": apk,
        "apk_sha256": digest(root / apk),
        "package": "dev.deviceshare.android",
        "version_name": tag.removeprefix("v"),
        "version_code": version_code,
        "min_sdk": 26,
        "target_sdk": 35,
        "abi": ["arm64-v8a", "armeabi-v7a", "x86", "x86_64"],
        "signature": "debug (CI-generated, not production signing)",
        "physical_devices": "Not verified",
    }
    for key, value in expected.items():
        require(data.get(key) == value, f"Unexpected provenance field: {key}")
    require(re.fullmatch(r"[0-9a-f]{64}", data.get("certificate_sha256", "")), "Invalid signing certificate digest")
    require(data.get("native_launch") in NATIVE_STATUS, "Unexpected native test result")
    if tag == "v0.1.0-preview.3":
        require(data["native_launch"] == NATIVE_REQUIRED, "Preview.3 requires successful actual native runtime qualification")
    require(set(data) == set(expected) | {"certificate_sha256", "native_launch"}, "Unexpected provenance keys")
    require((root / SUMS).read_text(encoding="utf-8") == expected_checksum_text(root, tag), "Checksum inventory mismatch")
    print(f"Verified preview asset inventory for {sha}: {data['apk_sha256']}")


def release_notes(root, tag, sha, repo, run_id, destination):
    verify(root, tag, sha)
    require(repo.lower() == "moneytosms/medrop", "Unexpected release repository")
    require(re.fullmatch(r"[0-9]+", run_id), "Invalid workflow run ID")
    data = json.loads((root / PROVENANCE).read_text(encoding="utf-8"))
    content = f"""# First Android preview

This is a **debug-signed testing APK**, not a production-signed stable V1.
Install only on a device or profile intended for testing. CI generates the
debug key, so future previews or the eventual production-signed build may
require a fresh install; uninstalling deletes private app data. Keep important
data outside the preview.

Android 8.0+ (min SDK 26), target SDK 35, package `dev.deviceshare.android`,
version {tag.removeprefix("v")} (code {VERSIONS[tag][1]}).

- Source commit: `{sha}`
- APK SHA-256: `{data["apk_sha256"]}`
- CI qualification: https://github.com/{repo}/actions/runs/{run_id}
- Native launch qualification: {data["native_launch"]}
- Physical Android, native desktop devices, independent LAN/VPN/multicast
  and broader V1 qualification remain **not completed**.

Download `{VERSIONS[tag][0]}` and `SHA256SUMS`, then compare the APK digest before
installing. The provenance JSON records the debug certificate hash, ABI
coverage and source. The verification report includes APK signature, package,
launcher, ZIP/ELF 16 KiB alignment and metadata checks. The exact source
passed the Core workflow, and Go vet/tests, binding tests and Android host
checks passed in the preview qualification job; these checks do not establish
real-device behavior.

## Learn and test

- [Landing page](https://moneytosms.github.io/MeDrop/)
- [README and usage](https://github.com/{repo}/tree/{sha})
- [Android guide](https://github.com/{repo}/blob/{sha}/mobile/README.md)
- [V1 implementation map](https://github.com/{repo}/blob/{sha}/docs/V1-IMPLEMENTATION-MAP.md)
- [RC status and outstanding gaps](https://github.com/{repo}/blob/{sha}/docs/RC-STATUS.md)

Loopback is the default; choose a private reachable address only when needed.
Verify full fingerprints by a trusted separate channel before pairing, and
use disposable synthetic data for testing. No production signing or Play
Store distribution is claimed.
"""
    destination.write_text(content, encoding="utf-8")


def main():
    if len(sys.argv) == 7 and sys.argv[1] == "stage":
        _, _, root, tag, sha, cert, native = sys.argv
        stage(Path(root), tag, sha, cert, Path(native))
    elif len(sys.argv) == 5 and sys.argv[1] == "verify":
        _, _, root, tag, sha = sys.argv
        verify(Path(root), tag, sha)
    elif len(sys.argv) == 8 and sys.argv[1] == "notes":
        _, _, root, tag, sha, repo, run_id, destination = sys.argv
        release_notes(Path(root), tag, sha, repo, run_id, Path(destination))
    else:
        raise SystemExit("usage: preview-artifact.py stage DIR TAG SHA CERT STATUS | verify DIR TAG SHA | notes DIR TAG SHA REPO RUN_ID DEST")


if __name__ == "__main__":
    main()
