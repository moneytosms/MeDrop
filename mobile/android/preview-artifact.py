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
            "v0.1.0-preview.3": ("MeDrop-0.1.0-preview.3-debug.apk", 3),
            "v0.1.0-preview.4": ("MeDrop-0.1.0-preview.4-debug.apk", 4),
            "v0.1.0-preview.5": ("MeDrop-0.1.0-preview.5-debug.apk", 5),
            "v0.1.0-preview.6": ("MeDrop-0.1.0-preview.6-debug.apk", 6),
            "v0.1.0-preview.7": ("MeDrop-0.1.0-preview.7-debug.apk", 7)}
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



PAIRED_REQUIRED_FLAGS = {
    "lifecycle_restart", "loopback_only", "verified_loopback_bind", "host_forward_loopback_only",
    "one_sided_no_trust", "explicit_mutual_pin", "explicit_copy", "clipboard_paste_no_submission", "stable_process", "persisted_no_extra_jobs",
}
# Preview.7 is the first with one Receiving switch on the home screen.
PAIRED_HOME_FLAGS = {"home_receiving_private_only"}
PAIRED_REQUIRED_DIGESTS = {
    "text_android_to_host_sha256": "4583a6a2fd2e17d86dd84eb705a37404ec192a4602d13919f0ba3d85d1218864",
    "text_host_to_android_sha256": "83985ae59a870c4fb7e686bffe27dfddf41ee655fb38863ccaa406a125791b3e",
    "small_file_to_android_sha256": "02edb75d3daaef8bab768e445ef094d3b601d0941de5e9720e851a42f4781866",
}


PAIRED_PICKER_FLAGS = {
    "saf_export_new_target", "picker_cancel_no_submission", "picker_selection_no_submission",
}
PAIRED_PICKER_DIGESTS = {
    "saf_export_sha256": PAIRED_REQUIRED_DIGESTS["small_file_to_android_sha256"],
    "small_file_from_android_sha256": "9b7f2bc2d0527234d7c71e8fcc82d82bf2b7bc588cec0161879cd9e545f61aed",
}
PAIRED_TAGS = ("v0.1.0-preview.4", "v0.1.0-preview.5", "v0.1.0-preview.6", "v0.1.0-preview.7")
NATIVE_REQUIRED_TAGS = ("v0.1.0-preview.3", *PAIRED_TAGS)


def unique_evidence_fields(pairs):
    result = {}
    for key, value in pairs:
        require(key not in result, "Duplicate paired emulator evidence field")
        result[key] = value
    return result


def validate_paired_evidence(proof, apk_sha, tag="v0.1.0-preview.4"):
    require(tag in PAIRED_TAGS, "Unsupported paired emulator evidence tag")
    require(isinstance(proof, dict), "Preview requires actual paired emulator evidence")
    require(type(proof.get("schema")) is int and proof.get("schema") == 1 and proof.get("apk_sha256") == apk_sha,
            "Paired emulator evidence does not identify the exact staged APK")
    require(all(proof.get(key) is True for key in PAIRED_REQUIRED_FLAGS),
            "Paired emulator evidence missing an actual mandatory safety/runtime check")
    require(all(proof.get(key) == value for key, value in PAIRED_REQUIRED_DIGESTS.items()),
            "Paired emulator synthetic payload digest mismatch")
    # Preview.4's exact gate did not include the picker checks; its
    # historical provenance contract is unchanged. Preview.5 requires both
    # actual system-picker workflows on the same exact released APK.
    home_required = tag == "v0.1.0-preview.7"
    if home_required:
        require(all(proof.get(key) is True for key in PAIRED_HOME_FLAGS),
                "Paired emulator evidence missing the home Receiving check")
    pickers_required = tag in ("v0.1.0-preview.5", "v0.1.0-preview.6", "v0.1.0-preview.7")
    if pickers_required:
        require(all(proof.get(key) is True for key in PAIRED_PICKER_FLAGS),
                "Paired emulator evidence missing required SAF/picker safety checks")
        require(all(proof.get(key) == value for key, value in PAIRED_PICKER_DIGESTS.items()),
                "Paired emulator SAF/picker payload digest mismatch")
    else:
        require(proof.get("saf_export_sha256") is None, "Unexpected SAF evidence; not enabled in exact release gate")
        require(proof.get("small_file_from_android_sha256") is None, "Unexpected outbound file evidence; not enabled in exact release gate")
    require(type(proof.get("persisted_jobs")) is int and proof["persisted_jobs"] == (2 if pickers_required else 1)
            and type(proof.get("persisted_inbox")) is int and proof["persisted_inbox"] == 2,
            "Persisted paired queue and inbox count mismatch")
    expected = {"schema", "apk_sha256", "saf_export_sha256", "small_file_from_android_sha256", "persisted_jobs", "persisted_inbox"} | PAIRED_REQUIRED_FLAGS | set(PAIRED_REQUIRED_DIGESTS)
    if pickers_required:
        expected |= PAIRED_PICKER_FLAGS
    if home_required:
        expected |= PAIRED_HOME_FLAGS
    require(set(proof) == expected, "Unexpected/incomplete paired emulator evidence fields")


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


def stage(root, tag, sha, cert, native_file, paired_file=None):
    validate_request(tag, sha)
    require(re.fullmatch(r"[0-9a-fA-F]{64}", cert), "Invalid signing certificate digest")
    apk, version_code = VERSIONS[tag]
    require(set(p.name for p in root.iterdir()) == {apk, REPORT}, "Unexpected staging file")
    native = native_file.read_text(encoding="utf-8").strip()
    require(native in NATIVE_STATUS, "Unexpected native test result")
    if tag in NATIVE_REQUIRED_TAGS:
        require(native == NATIVE_REQUIRED, "Preview requires successful actual native runtime qualification")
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
    if tag in PAIRED_TAGS:
        require(paired_file is not None and paired_file.is_file() and not paired_file.is_symlink() and paired_file.stat().st_size <= 16384,
                "Preview requires actual paired emulator evidence")
        proof = json.loads(paired_file.read_text(encoding="utf-8"), object_pairs_hook=unique_evidence_fields)
        validate_paired_evidence(proof, data["apk_sha256"], tag)
        data["paired_transfer"] = proof
    else:
        require(paired_file is None, "Unexpected paired evidence for historical preview")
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
    data = json.loads((root / PROVENANCE).read_text(encoding="utf-8"), object_pairs_hook=unique_evidence_fields)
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
    if tag in NATIVE_REQUIRED_TAGS:
        require(data["native_launch"] == NATIVE_REQUIRED, "Preview requires successful actual native runtime qualification")
    extra = {"certificate_sha256", "native_launch"}
    if tag in PAIRED_TAGS:
        validate_paired_evidence(data.get("paired_transfer"), data["apk_sha256"], tag)
        extra.add("paired_transfer")
    require(set(data) == set(expected) | extra, "Unexpected provenance keys")
    require((root / SUMS).read_text(encoding="utf-8") == expected_checksum_text(root, tag), "Checksum inventory mismatch")
    print(f"Verified preview asset inventory for {sha}: {data['apk_sha256']}")


def release_notes(root, tag, sha, repo, run_id, destination):
    verify(root, tag, sha)
    require(repo.lower() == "moneytosms/medrop", "Unexpected release repository")
    require(re.fullmatch(r"[0-9]+", run_id), "Invalid workflow run ID")
    data = json.loads((root / PROVENANCE).read_text(encoding="utf-8"), object_pairs_hook=unique_evidence_fields)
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
    if len(sys.argv) in (7, 8) and sys.argv[1] == "stage":
        _, _, root, tag, sha, cert, native, *paired = sys.argv
        stage(Path(root), tag, sha, cert, Path(native), Path(paired[0]) if paired else None)
    elif len(sys.argv) == 5 and sys.argv[1] == "verify":
        _, _, root, tag, sha = sys.argv
        verify(Path(root), tag, sha)
    elif len(sys.argv) == 8 and sys.argv[1] == "notes":
        _, _, root, tag, sha, repo, run_id, destination = sys.argv
        release_notes(Path(root), tag, sha, repo, run_id, Path(destination))
    else:
        raise SystemExit("usage: preview-artifact.py stage DIR TAG SHA CERT STATUS [PAIRED_EVIDENCE] | verify DIR TAG SHA | notes DIR TAG SHA REPO RUN_ID DEST")


if __name__ == "__main__":
    main()
