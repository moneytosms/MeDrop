"""Synthetic inventory verification checks; no Android or publication."""
import importlib.util
import json
from pathlib import Path
import tempfile
import unittest

spec = importlib.util.spec_from_file_location("preview_artifact", Path(__file__).with_name("preview-artifact.py"))
preview = importlib.util.module_from_spec(spec)
spec.loader.exec_module(preview)
SHA = "a" * 40


class PreviewInventoryTests(unittest.TestCase):
    def setUp(self):
        self.scratch = tempfile.TemporaryDirectory()
        self.addCleanup(self.scratch.cleanup)
        root = Path(self.scratch.name)
        self.out = root / "assets"
        self.out.mkdir()
        (self.out / preview.APK).write_bytes(b"synthetic apk bytes")
        (self.out / preview.REPORT).write_text("synthetic report")
        self.native = root / "native.txt"
        self.native.write_text(preview.NATIVE_STATUS[1])

    def stage(self):
        preview.stage(self.out, preview.TAG, SHA, "b" * 64, self.native)

    def test_exact_inventory(self):
        self.stage()
        preview.verify(self.out, preview.TAG, SHA)

    def test_notes_preserve_markdown_and_qualification(self):
        self.stage()
        notes = Path(self.scratch.name) / "notes.md"
        preview.release_notes(self.out, preview.TAG, SHA, "moneytosms/MeDrop", "123", notes)
        body = notes.read_text()
        self.assertIn("`dev.deviceshare.android`", body)
        self.assertIn(f"`{SHA}`", body)
        self.assertIn(f"`{preview.APK}`", body)
        self.assertIn("debug-signed testing APK", body)
        self.assertIn("Not run: hosted KVM unavailable", body)
        self.assertIn("**not completed**", body)

    def test_preview2_version_and_preview1_remain_separate(self):
        old = self.out / preview.APK
        tag = "v0.1.0-preview.2"
        new, code = preview.VERSIONS[tag]
        old.rename(self.out / new)
        preview.stage(self.out, tag, SHA, "b" * 64, self.native)
        preview.verify(self.out, tag, SHA)
        data = json.loads((self.out / preview.PROVENANCE).read_text())
        self.assertEqual(data["version_code"], 2)
        self.assertEqual(data["version_name"], "0.1.0-preview.2")
        with self.assertRaises(ValueError):
            preview.verify(self.out, preview.TAG, SHA)

    def test_preview3_requires_native_engine_qualification(self):
        tag = "v0.1.0-preview.3"
        new, code = preview.VERSIONS[tag]
        (self.out / preview.APK).rename(self.out / new)
        for native in preview.NATIVE_STATUS[:-1]:
            self.native.write_text(native)
            with self.assertRaisesRegex(ValueError, "requires successful actual native"):
                preview.stage(self.out, tag, SHA, "b" * 64, self.native)
        self.native.write_text(preview.NATIVE_REQUIRED)
        preview.stage(self.out, tag, SHA, "b" * 64, self.native)
        preview.verify(self.out, tag, SHA)
        data = json.loads((self.out / preview.PROVENANCE).read_text())
        self.assertEqual((data["version_code"], data["version_name"]), (3, "0.1.0-preview.3"))
        data["native_launch"] = preview.NATIVE_STATUS[1]
        (self.out / preview.PROVENANCE).write_text(json.dumps(data))
        (self.out / preview.SUMS).write_text(preview.expected_checksum_text(self.out, tag))
        with self.assertRaisesRegex(ValueError, "requires successful actual native"):
            preview.verify(self.out, tag, SHA)

    def test_preview4_requires_exact_paired_runtime_evidence(self):
        tag = "v0.1.0-preview.4"
        new, code = preview.VERSIONS[tag]
        (self.out / preview.APK).rename(self.out / new)
        self.native.write_text(preview.NATIVE_REQUIRED)
        paired_file = Path(self.scratch.name) / "paired.json"
        proof = {"schema": 1, "apk_sha256": preview.digest(self.out / new),
                 **dict.fromkeys(preview.PAIRED_REQUIRED_FLAGS, True), **preview.PAIRED_REQUIRED_DIGESTS,
                 "saf_export_sha256": None, "small_file_from_android_sha256": None,
                 "persisted_jobs": 1, "persisted_inbox": 2}
        with self.assertRaisesRegex(ValueError, "requires actual paired emulator evidence"):
            preview.stage(self.out, tag, SHA, "b" * 64, self.native)
        paired_file.write_text('{"schema":1,"schema":1}')
        with self.assertRaisesRegex(ValueError, "Duplicate paired emulator evidence field"):
            preview.stage(self.out, tag, SHA, "b" * 64, self.native, paired_file)
        for key, bad in (("schema", True), ("lifecycle_restart", False), ("loopback_only", False), ("one_sided_no_trust", False),
                         ("explicit_mutual_pin", False), ("explicit_copy", False), ("clipboard_paste_no_submission", False),
                         ("stable_process", False), ("persisted_no_extra_jobs", False), ("persisted_jobs", True), ("persisted_jobs", 2), ("persisted_inbox", 3), ("apk_sha256", "0" * 64), ("text_android_to_host_sha256", "0" * 64),
                         ("text_host_to_android_sha256", "0" * 64), ("small_file_to_android_sha256", "0" * 64),
                         ("saf_export_sha256", "0" * 64), ("small_file_from_android_sha256", "0" * 64), ("unrequested_field", True)):
            with self.subTest(key=key):
                paired_file.write_text(json.dumps({**proof, key: bad}))
                with self.assertRaises(ValueError):
                    preview.stage(self.out, tag, SHA, "b" * 64, self.native, paired_file)
        paired_file.write_text(json.dumps(proof))
        preview.stage(self.out, tag, SHA, "b" * 64, self.native, paired_file)
        preview.verify(self.out, tag, SHA)
        data = json.loads((self.out / preview.PROVENANCE).read_text())
        self.assertEqual((data["version_code"], data["version_name"]), (4, "0.1.0-preview.4"))
        self.assertEqual(data["paired_transfer"], proof)
        data["paired_transfer"]["one_sided_no_trust"] = False
        (self.out / preview.PROVENANCE).write_text(json.dumps(data))
        (self.out / preview.SUMS).write_text(preview.expected_checksum_text(self.out, tag))
        with self.assertRaises(ValueError):
            preview.verify(self.out, tag, SHA)

    def test_preview5_requires_actual_picker_and_export_workflows(self):
        tag = "v0.1.0-preview.5"
        name, code = preview.VERSIONS[tag]
        (self.out / preview.APK).rename(self.out / name)
        self.native.write_text(preview.NATIVE_REQUIRED)
        paired_file = Path(self.scratch.name) / "paired.json"
        old_proof = {"schema": 1, "apk_sha256": preview.digest(self.out / name),
                     **dict.fromkeys(preview.PAIRED_REQUIRED_FLAGS, True), **preview.PAIRED_REQUIRED_DIGESTS,
                     "saf_export_sha256": None, "small_file_from_android_sha256": None,
                     "persisted_jobs": 1, "persisted_inbox": 2}
        paired_file.write_text(json.dumps(old_proof))
        with self.assertRaisesRegex(ValueError, "required SAF/picker"):
            preview.stage(self.out, tag, SHA, "b" * 64, self.native, paired_file)
        proof = {**old_proof, **preview.PAIRED_PICKER_DIGESTS,
                 **dict.fromkeys(preview.PAIRED_PICKER_FLAGS, True), "persisted_jobs": 2}
        for key in (*preview.PAIRED_PICKER_FLAGS, *preview.PAIRED_PICKER_DIGESTS):
            with self.subTest(omitted=key):
                paired_file.write_text(json.dumps({k: v for k, v in proof.items() if k != key}))
                with self.assertRaises(ValueError):
                    preview.stage(self.out, tag, SHA, "b" * 64, self.native, paired_file)
        for key, bad in [(key, False) for key in preview.PAIRED_PICKER_FLAGS] + [
                (key, "0" * 64) for key in preview.PAIRED_PICKER_DIGESTS] + [
                ("persisted_jobs", 1), ("persisted_jobs", True), ("persisted_inbox", 3),
                ("apk_sha256", "f" * 64), ("explicit_mutual_pin", False)]:
            with self.subTest(invalid=key):
                paired_file.write_text(json.dumps({**proof, key: bad}))
                with self.assertRaises(ValueError):
                    preview.stage(self.out, tag, SHA, "b" * 64, self.native, paired_file)
        paired_file.write_text(json.dumps(proof))
        preview.stage(self.out, tag, SHA, "b" * 64, self.native, paired_file)
        preview.verify(self.out, tag, SHA)
        data = json.loads((self.out / preview.PROVENANCE).read_text())
        self.assertEqual((data["version_code"], data["version_name"]), (5, "0.1.0-preview.5"))
        self.assertEqual(data["paired_transfer"], proof)
        # No historical asset or weaker Preview.4 evidence can qualify a
        # Preview.5 release even with correctly recomputed checksums.
        with self.assertRaises(ValueError):
            preview.verify(self.out, "v0.1.0-preview.4", SHA)
        data["paired_transfer"] = old_proof
        (self.out / preview.PROVENANCE).write_text(json.dumps(data))
        (self.out / preview.SUMS).write_text(preview.expected_checksum_text(self.out, tag))
        with self.assertRaises(ValueError):
            preview.verify(self.out, tag, SHA)

    def test_preview6_requires_actual_picker_and_export_workflows(self):
        tag = "v0.1.0-preview.6"
        name, code = preview.VERSIONS[tag]
        (self.out / preview.APK).rename(self.out / name)
        self.native.write_text(preview.NATIVE_REQUIRED)
        paired_file = Path(self.scratch.name) / "paired.json"
        old_proof = {"schema": 1, "apk_sha256": preview.digest(self.out / name),
                     **dict.fromkeys(preview.PAIRED_REQUIRED_FLAGS, True), **preview.PAIRED_REQUIRED_DIGESTS,
                     "saf_export_sha256": None, "small_file_from_android_sha256": None,
                     "persisted_jobs": 1, "persisted_inbox": 2}
        paired_file.write_text(json.dumps(old_proof))
        with self.assertRaisesRegex(ValueError, "required SAF/picker"):
            preview.stage(self.out, tag, SHA, "b" * 64, self.native, paired_file)
        proof = {**old_proof, **preview.PAIRED_PICKER_DIGESTS,
                 **dict.fromkeys(preview.PAIRED_PICKER_FLAGS, True), "persisted_jobs": 2}
        for key in (*preview.PAIRED_PICKER_FLAGS, *preview.PAIRED_PICKER_DIGESTS):
            with self.subTest(omitted=key):
                paired_file.write_text(json.dumps({k: v for k, v in proof.items() if k != key}))
                with self.assertRaises(ValueError):
                    preview.stage(self.out, tag, SHA, "b" * 64, self.native, paired_file)
        for key, bad in [(key, False) for key in preview.PAIRED_PICKER_FLAGS] + [
                (key, "0" * 64) for key in preview.PAIRED_PICKER_DIGESTS] + [
                ("persisted_jobs", 1), ("persisted_jobs", True), ("persisted_inbox", 3),
                ("apk_sha256", "f" * 64), ("explicit_mutual_pin", False)]:
            with self.subTest(invalid=key):
                paired_file.write_text(json.dumps({**proof, key: bad}))
                with self.assertRaises(ValueError):
                    preview.stage(self.out, tag, SHA, "b" * 64, self.native, paired_file)
        paired_file.write_text(json.dumps(proof))
        preview.stage(self.out, tag, SHA, "b" * 64, self.native, paired_file)
        preview.verify(self.out, tag, SHA)
        data = json.loads((self.out / preview.PROVENANCE).read_text())
        self.assertEqual((data["version_code"], data["version_name"]), (6, "0.1.0-preview.6"))
        self.assertEqual(data["paired_transfer"], proof)
        # No historical asset or weaker Preview.4 evidence can qualify a
        # Preview.6 release even with correctly recomputed checksums.
        with self.assertRaises(ValueError):
            preview.verify(self.out, "v0.1.0-preview.4", SHA)
        data["paired_transfer"] = old_proof
        (self.out / preview.PROVENANCE).write_text(json.dumps(data))
        (self.out / preview.SUMS).write_text(preview.expected_checksum_text(self.out, tag))
        with self.assertRaises(ValueError):
            preview.verify(self.out, tag, SHA)

    def test_preview7_requires_actual_picker_and_export_workflows(self):
        tag = "v0.1.0-preview.7"
        name, code = preview.VERSIONS[tag]
        (self.out / preview.APK).rename(self.out / name)
        self.native.write_text(preview.NATIVE_REQUIRED)
        paired_file = Path(self.scratch.name) / "paired.json"
        old_proof = {"schema": 1, "apk_sha256": preview.digest(self.out / name),
                     **dict.fromkeys(preview.PAIRED_REQUIRED_FLAGS, True), **preview.PAIRED_REQUIRED_DIGESTS,
                     "saf_export_sha256": None, "small_file_from_android_sha256": None,
                     "persisted_jobs": 1, "persisted_inbox": 2}
        paired_file.write_text(json.dumps(old_proof))
        with self.assertRaisesRegex(ValueError, "home Receiving"):
            preview.stage(self.out, tag, SHA, "b" * 64, self.native, paired_file)
        proof = {**old_proof, **preview.PAIRED_PICKER_DIGESTS,
                 **dict.fromkeys(preview.PAIRED_PICKER_FLAGS | preview.PAIRED_HOME_FLAGS, True), "persisted_jobs": 2}
        for key in (*preview.PAIRED_HOME_FLAGS, *preview.PAIRED_PICKER_FLAGS, *preview.PAIRED_PICKER_DIGESTS):
            with self.subTest(omitted=key):
                paired_file.write_text(json.dumps({k: v for k, v in proof.items() if k != key}))
                with self.assertRaises(ValueError):
                    preview.stage(self.out, tag, SHA, "b" * 64, self.native, paired_file)
        for key, bad in [(key, False) for key in preview.PAIRED_PICKER_FLAGS] + [
                (key, "0" * 64) for key in preview.PAIRED_PICKER_DIGESTS] + [
                ("persisted_jobs", 1), ("persisted_jobs", True), ("persisted_inbox", 3),
                ("apk_sha256", "f" * 64), ("explicit_mutual_pin", False)]:
            with self.subTest(invalid=key):
                paired_file.write_text(json.dumps({**proof, key: bad}))
                with self.assertRaises(ValueError):
                    preview.stage(self.out, tag, SHA, "b" * 64, self.native, paired_file)
        paired_file.write_text(json.dumps(proof))
        preview.stage(self.out, tag, SHA, "b" * 64, self.native, paired_file)
        preview.verify(self.out, tag, SHA)
        data = json.loads((self.out / preview.PROVENANCE).read_text())
        self.assertEqual((data["version_code"], data["version_name"]), (7, "0.1.0-preview.7"))
        self.assertEqual(data["paired_transfer"], proof)
        # No historical asset or weaker Preview.4 evidence can qualify a
        # Preview.7 release even with correctly recomputed checksums.
        with self.assertRaises(ValueError):
            preview.verify(self.out, "v0.1.0-preview.4", SHA)
        data["paired_transfer"] = old_proof
        (self.out / preview.PROVENANCE).write_text(json.dumps(data))
        (self.out / preview.SUMS).write_text(preview.expected_checksum_text(self.out, tag))
        with self.assertRaises(ValueError):
            preview.verify(self.out, tag, SHA)

    def test_native_status_not_fabricated(self):
        self.native.write_text("Unqualified real phone pass")
        with self.assertRaises(ValueError):
            self.stage()

    def test_reject_changed_apk(self):
        self.stage()
        (self.out / preview.APK).write_bytes(b"changed")
        with self.assertRaises(ValueError):
            preview.verify(self.out, preview.TAG, SHA)

    def test_reject_wrong_source_or_tag(self):
        self.stage()
        for tag, sha in ((preview.TAG, "c" * 40), ("v1.0.0", SHA)):
            with self.subTest(tag=tag, sha=sha), self.assertRaises(ValueError):
                preview.verify(self.out, tag, sha)

    def test_reject_extra_or_symlink_asset(self):
        self.stage()
        extra = self.out / "unrequested.bin"
        extra.write_bytes(b"x")
        with self.assertRaises(ValueError):
            preview.verify(self.out, preview.TAG, SHA)
        extra.unlink()
        old = self.out / preview.APK
        backup = Path(self.scratch.name) / "backup"
        old.rename(backup)
        old.symlink_to(backup)
        with self.assertRaises(ValueError):
            preview.verify(self.out, preview.TAG, SHA)

    def test_reject_version_or_signing_metadata_change(self):
        self.stage()
        path = self.out / preview.PROVENANCE
        data = json.loads(path.read_text())
        data["signature"] = "signed stable release"
        path.write_text(json.dumps(data))
        (self.out / preview.SUMS).write_text(preview.expected_checksum_text(self.out))
        with self.assertRaises(ValueError):
            preview.verify(self.out, preview.TAG, SHA)


if __name__ == "__main__":
    unittest.main()
