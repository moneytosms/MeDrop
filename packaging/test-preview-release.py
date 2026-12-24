#!/usr/bin/env python3
"""Exercise every required preview archive/record and fail-closed assembly."""
import importlib.util
import json
from pathlib import Path
import tempfile
import unittest

ROOT = Path(__file__).parent
def load(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module

release = load("release", ROOT / "preview-release.py")
fixtures = load("fixtures", ROOT / "test-build-rc-cli.py")
desktop = load("desktop_fixtures", ROOT / "test-build-rc-desktop.py")
COMMIT = "a" * 40
TREE = "b" * 40


class ReleaseFixture(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.downloads = self.root / "downloads"
        self.downloads.mkdir()
        self.dest = self.root / "release"
        self.installer = self.root / "install.sh"
        self.installer.write_text("#!/bin/sh\ntrue\n")
        for name, (kind, target) in release.ARCHIVES.items():
            stage = self.downloads / f"{kind}-{COMMIT}-{target}"
            stage.mkdir()
            if kind == "cli":
                stem = name[:-7] if target.startswith("linux-") else name[:-4]
                archive, _, digest = fixtures.fixture(stage, target, stem=stem)
                record = {"schema": 1, "commit": COMMIT, "tree": TREE, "target": target,
                          "archive": archive.name, "sha256": digest, "native_cli_version_smoke": target != "windows-arm64"}
                (stage / "SOURCE.json").write_text(json.dumps(record))
            else:
                native = self.root / ("bundle-" + target)
                companion = self.root / ("cli-" + target)
                native.mkdir(); companion.mkdir()
                desktop.bundle(native, target)
                suffix = ".exe" if target.startswith("windows-") else ""
                for cmd in release.cli.COMMANDS:
                    (companion / (cmd + suffix)).write_bytes(fixtures.binary(target))
                desktop.rc.stage_bundle(native, target, stage, COMMIT, TREE, {}, release.VERSION, companion, target.startswith("linux-"))
        android = self.downloads / f"android-preview-{COMMIT}"
        android.mkdir()
        (android / release.APK).write_bytes(b"synthetic APK")
        (android / release.ANDROID_REPORT).write_text("synthetic checks")
        status = self.root / "native.txt"
        status.write_text(release.android.NATIVE_REQUIRED)
        evidence = self.root / "paired.json"
        proof = {"schema": 1, "apk_sha256": release.android.digest(android / release.APK),
                 **dict.fromkeys(release.android.PAIRED_REQUIRED_FLAGS | release.android.PAIRED_HOME_FLAGS, True), **release.android.PAIRED_REQUIRED_DIGESTS,
                 **dict.fromkeys(release.android.PAIRED_PICKER_FLAGS, True), **release.android.PAIRED_PICKER_DIGESTS,
                 "persisted_jobs": 2, "persisted_inbox": 2}
        evidence.write_text(json.dumps(proof))
        release.android.stage(android, release.TAG, COMMIT, "c" * 64, status, evidence)

    def assemble(self):
        release.assemble(self.downloads, self.dest, COMMIT, TREE, self.installer)

    def test_all_seventeen_assets_and_notes(self):
        self.assemble()
        release.verify(self.dest, COMMIT, TREE)
        self.assertEqual(len(list(self.dest.iterdir())), 17)
        output = self.root / "notes.md"
        release.notes(self.dest, COMMIT, TREE, "moneytosms/MeDrop", "123", output)
        body = output.read_text()
        for text in (
                "Android universal debug APK", "Windows ARM64 CLI is cross-compiled and architecture-checked, not native-smoked",
                "One home screen", "matching code", "Files from your own devices save by themselves",
                "files from other people ask first", "Android 11+ to receive", "WebView2", "One Receiving switch", "right-click menu on desktop",
                "loopback test on one Mac", "1 GB was about 22% faster", "300 small files about 3 times faster",
                "Desktop window, right-click menus, notifications and phones were not checked by hand", "Two real devices were not checked",
                "test-signed"):
            with self.subTest(text=text):
                self.assertIn(text, body)

    def test_skipped_native_runtime_blocks_release(self):
        stage = self.downloads / f"android-preview-{COMMIT}"
        record = stage / release.ANDROID_PROV
        data = json.loads(record.read_text())
        data["native_launch"] = release.android.NATIVE_STATUS[1]
        record.write_text(json.dumps(data))
        (stage / release.android.SUMS).write_text(release.android.expected_checksum_text(stage, release.TAG))
        with self.assertRaisesRegex(ValueError, "requires successful actual native"):
            self.assemble()

    def test_paired_safety_or_inbound_failure_blocks_release(self):
        stage = self.downloads / f"android-preview-{COMMIT}"
        record = stage / release.ANDROID_PROV
        data = json.loads(record.read_text())
        data["paired_transfer"]["text_host_to_android_sha256"] = "a" * 64
        record.write_text(json.dumps(data))
        (stage / release.android.SUMS).write_text(release.android.expected_checksum_text(stage, release.TAG))
        with self.assertRaisesRegex(ValueError, "synthetic payload digest mismatch"):
            self.assemble()

    def test_picker_proof_required_for_assembly_and_download_verification(self):
        self.assemble()
        record = self.dest / release.ANDROID_PROV
        central = self.dest / release.PROVENANCE
        android = json.loads(record.read_text())
        data = json.loads(central.read_text())
        android["paired_transfer"]["picker_cancel_no_submission"] = False
        record.write_text(json.dumps(android))
        data["android"] = android
        data["assets"][release.ANDROID_PROV] = {
            "sha256": release.sha(record), "bytes": record.stat().st_size}
        central.write_text(json.dumps(data))
        (self.dest / release.SUMS).write_text(release.checksum_text(self.dest))
        with self.assertRaisesRegex(ValueError, "required SAF/picker"):
            release.verify(self.dest, COMMIT, TREE)

    def test_missing_target_blocks_release(self):
        stage = self.downloads / f"desktop-{COMMIT}-linux-arm64"
        stage.rename(self.root / "held")
        with self.assertRaises(ValueError):
            self.assemble()

    def test_wrong_source_blocks_release(self):
        record = self.downloads / f"cli-{COMMIT}-linux-amd64" / "SOURCE.json"
        data = json.loads(record.read_text())
        data["commit"] = "0" * 40
        record.write_text(json.dumps(data))
        with self.assertRaises(ValueError):
            self.assemble()

    def test_tampered_release_or_extra_file_refused(self):
        self.assemble()
        asset = self.dest / release.APK
        original = asset.read_bytes()
        asset.write_bytes(b"bad")
        with self.assertRaises(ValueError):
            release.verify(self.dest, COMMIT, TREE)
        asset.write_bytes(original)
        (self.dest / "unexpected.txt").write_bytes(b"unexpected")
        with self.assertRaises(ValueError):
            release.verify(self.dest, COMMIT, TREE)


if __name__ == "__main__":
    unittest.main()
