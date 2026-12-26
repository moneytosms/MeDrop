"""Host-only validation of synthetic native-paired driver selectors/proof fixtures."""
import hashlib
import importlib.util
import sqlite3
import tempfile
from pathlib import Path
import unittest
import xml.etree.ElementTree as ET

spec = importlib.util.spec_from_file_location("paired", Path(__file__).with_name("smoke-native-paired.py"))
paired = importlib.util.module_from_spec(spec)
spec.loader.exec_module(paired)


def node(parent, package=paired.PACKAGE, text="", clickable=False, enabled=True, scrollable=False):
    return ET.SubElement(parent, "node", {
        "package": package,
        "text": text,
        "clickable": str(clickable).lower(),
        "enabled": str(enabled).lower(),
        "scrollable": str(scrollable).lower(),
        "bounds": "[10,10][100,100]",
    })


class PairedSmokeTests(unittest.TestCase):
    def test_private_reader_debug_uses_run_as_only(self):
        calls = []

        def fake_adb(*parts, timeout=None):
            calls.append(parts)
            return b"uid=10123(u0_a123)\n"

        reader = paired.PrivateReader(fake_adb, "emulator-5554")
        self.assertTrue(reader.ensure_ready().startswith(b"uid="))
        self.assertFalse(reader.using_root)
        self.assertEqual(calls, [("exec-out", "run-as", paired.PACKAGE, "id")])

    def test_private_reader_release_falls_back_to_root_only_on_emulator(self):
        calls = []
        restarted = []

        def fake_adb(*parts, timeout=None):
            calls.append(parts)
            if parts[:2] == ("exec-out", "run-as"):
                return b"run-as: package not debuggable: dev.deviceshare.android\n"
            if parts == ("root",):
                return b"restarting adbd as root\n"
            if parts == ("wait-for-device",):
                return b""
            if parts == ("shell", "getprop", "sys.boot_completed"):
                return b"1\n"
            if parts == ("exec-out", "id"):
                return b"uid=0(root)\n"
            if parts[:2] == ("exec-out", "head"):
                return b"SQLite format 3\x00"
            raise AssertionError(f"unexpected adb call: {parts}")

        reader = paired.PrivateReader(fake_adb, "emulator-5554", on_restart=lambda: restarted.append(True))
        self.assertEqual(reader.ensure_ready(), b"uid=0(root)\n")
        self.assertTrue(reader.using_root)
        self.assertEqual(restarted, [True])
        data = reader.run("head", "-c", "16", "files/engine/metadata.db")
        self.assertTrue(data.startswith(b"SQLite format 3\x00"))
        self.assertEqual(
            calls[-1],
            ("exec-out", "head", "-c", "16", f"/data/data/{paired.PACKAGE}/files/engine/metadata.db"),
        )

    def test_private_reader_refuses_root_on_real_device(self):
        calls = []

        def fake_adb(*parts, timeout=None):
            calls.append(parts)
            return b"run-as: package not debuggable: dev.deviceshare.android\n"

        reader = paired.PrivateReader(fake_adb, "R5CR1234567")
        with self.assertRaisesRegex(RuntimeError, "emulator-\\*"):
            reader.ensure_ready()
        self.assertFalse(any(c[0] == "root" for c in calls))

    def test_private_card_claim_stays_on_exact_selected_address(self):
        from urllib.parse import urlencode
        endpoint = "10.0.2.15:49821"
        pin = "a" * 64
        values = {
            "v": "3", "name": "synthetic", "addr": endpoint, "sha256": pin,
            "code": "not-a-real-pairing-code", "exp": "42", "claim_addr": "10.0.2.15:12345",
        }

        def wire(fields):
            return "deviceshare://pair?" + urlencode(fields)

        self.assertEqual(paired.private_card_claim_port(wire(values), endpoint, pin), 12345)
        for wrong in ("127.0.0.1:12345", "8.8.8.8:12345", "10.0.2.15:0", "10.0.2.15:49821",
                      "10.0.2.16:12345", "10.0.2.15:65536"):
            with self.subTest(wrong=wrong), self.assertRaises(RuntimeError) as err:
                paired.private_card_claim_port(wire(dict(values, claim_addr=wrong)), endpoint, pin)
            self.assertNotIn(values["code"], str(err.exception))
        with self.assertRaises(RuntimeError):
            paired.private_card_claim_port(wire(values), endpoint, "b" * 64)

    def test_fixture_paths_pin_and_name(self):
        pin = "a" * 64
        prefix = f"files/engine/inbox/{pin}/" + "b" * 64 + "-0/"
        text = prefix + "text.txt"
        binary = prefix + paired.INCOMING_FILE
        raw = (text + "\n" + binary + "\n").encode()
        self.assertEqual(paired.validated_receipt_path(raw, "text.txt", pin), text)
        self.assertEqual(paired.validated_receipt_path(raw, paired.INCOMING_FILE, pin), binary)
        raw_root = (f"/data/data/{paired.PACKAGE}/{text}\n").encode()
        self.assertEqual(paired.validated_receipt_path(raw_root, "text.txt", pin), text)
        self.assertIsNone(paired.validated_receipt_path(b"", paired.INCOMING_FILE, pin))
        for bad in [raw + text.encode() + b"\n", raw.replace(pin.encode(), b"c" * 64), b"../text.txt\n"]:
            with self.assertRaises(RuntimeError):
                paired.validated_receipt_path(bad, "text.txt", pin)

    def test_receipt_specific_action_never_other_row(self):
        tree = ET.Element("hierarchy")
        scroll = node(tree, scrollable=True)
        text = node(scroll)
        node(text, text="text.txt")
        old = node(text, clickable=True)
        node(old, text="Save as…")
        binary = node(scroll)
        node(binary, text=paired.INCOMING_FILE)
        desired = node(binary, clickable=True)
        node(desired, text="Save as…")
        self.assertIs(paired.receipt_action(tree, paired.INCOMING_FILE, "Save as…"), desired)
        binary.remove(desired)
        self.assertIsNone(paired.receipt_action(tree, paired.INCOMING_FILE, "Save as…"))
        self.assertIs(paired.receipt_action(tree, "text.txt", "Save as…"), old)

    def test_system_picker_exact_package_and_unambiguous_action(self):
        tree = ET.Element("hierarchy")
        node(tree, text="Save", clickable=True)
        node(tree, package="other.provider", text="Save", clickable=True)
        self.assertIsNone(paired.saf_control(tree, ("Save", "SAVE")))
        for package in paired.SAF_PACKAGES:
            a = node(tree, package=package, clickable=True)
            node(a, package=package, text="Save")
            self.assertIs(paired.saf_control(tree, ("Save", "SAVE")), a)
            duplicate = node(tree, package=package, text="Save", clickable=True)
            with self.assertRaises(RuntimeError):
                paired.saf_control(tree, ("Save", "SAVE"))
            tree.remove(duplicate)
            tree.remove(a)

    def test_evidence_requires_actual_runtime_flags_and_exact_digests(self):
        proof = {key: True for key in (
            "verified_loopback_bind", "loopback_only", "host_forward_loopback_only",
            "one_sided_no_trust", "explicit_mutual_pin", "explicit_copy",
            "clipboard_paste_no_submission", "stable_process", "lifecycle_restart",
            "persisted_no_extra_jobs", "home_receiving_private_only",
            "downloads_autosave_verified", "private_copy_deleted", "deleted_file_pruned",
        )}
        proof.update(schema=1, apk_sha256="c" * 64, small_file_from_android_sha256=None, persisted_jobs=1, persisted_inbox=2)
        for key, fixture in (("text_android_to_host_sha256", paired.TO_HOST),
                             ("text_host_to_android_sha256", paired.TO_GUEST),
                             ("small_file_to_android_sha256", paired.INCOMING_BYTES)):
            proof[key] = hashlib.sha256(fixture).hexdigest()
        paired.validate_evidence(proof, original_lifecycle=True, saf=False, outbound_file=False)
        for key in ("downloads_autosave_verified", "private_copy_deleted", "deleted_file_pruned",
                    "text_android_to_host_sha256", "small_file_to_android_sha256",
                    "stable_process", "loopback_only", "persisted_jobs", "persisted_inbox"):
            modified = dict(proof)
            modified.pop(key)
            with self.assertRaises(RuntimeError):
                paired.validate_evidence(modified, original_lifecycle=True, saf=False, outbound_file=False)
        with self.assertRaises(RuntimeError):
            paired.validate_evidence(proof, original_lifecycle=True, saf=False, outbound_file=True)

    def test_stopped_synthetic_sqlite_snapshot_detects_hidden_job(self):
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp) / "metadata.db"
            with sqlite3.connect(path) as db:
                db.execute("CREATE TABLE jobs(id TEXT PRIMARY KEY, status TEXT)")
                db.execute("CREATE TABLE inbox(id TEXT PRIMARY KEY)")
                db.execute("INSERT INTO jobs VALUES ('fixture','complete')")
                db.executemany("INSERT INTO inbox VALUES (?)", [("text",), ("file",)])
            self.assertEqual(paired.inspect_synthetic_metadata(path, 1, 2), (1, 2))
            with sqlite3.connect(path) as db:
                db.execute("INSERT INTO jobs VALUES ('unexpected','queued')")
            with self.assertRaises(RuntimeError):
                paired.inspect_synthetic_metadata(path, 1, 2)
            with self.assertRaises(RuntimeError):
                paired.inspect_synthetic_metadata(path, 2, 2)

    def test_stopped_private_qr_snapshot_rejects_implicit_trust(self):
        with tempfile.TemporaryDirectory() as temp:
            path = Path(temp) / "metadata.db"
            with sqlite3.connect(path) as db:
                db.execute("CREATE TABLE jobs(id TEXT PRIMARY KEY, status TEXT)")
                db.execute("CREATE TABLE inbox(id TEXT PRIMARY KEY)")
                db.execute("CREATE TABLE peers(name TEXT PRIMARY KEY)")
            self.assertEqual(paired.inspect_synthetic_metadata(path, 0, 0, 0), (0, 0))
            with sqlite3.connect(path) as db:
                db.execute("INSERT INTO peers VALUES ('unexpected')")
            with self.assertRaisesRegex(RuntimeError, "unexpected trusted peer"):
                paired.inspect_synthetic_metadata(path, 0, 0, 0)

    def test_stopped_synthetic_sqlite_snapshot_reads_wal(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            origin = root / "origin.db"
            db = sqlite3.connect(origin)
            try:
                db.execute("PRAGMA journal_mode=WAL")
                db.execute("PRAGMA wal_autocheckpoint=0")
                db.execute("CREATE TABLE jobs(id TEXT PRIMARY KEY, status TEXT)")
                db.execute("CREATE TABLE inbox(id TEXT PRIMARY KEY)")
                db.execute("INSERT INTO jobs VALUES ('fixture','complete')")
                db.executemany("INSERT INTO inbox VALUES (?)", [("text",), ("file",)])
                db.commit()
                snapshot = root / "metadata.db"
                snapshot.write_bytes(origin.read_bytes())
                wal = Path(str(origin) + "-wal").read_bytes()
                self.assertTrue(wal)
                Path(str(snapshot) + "-wal").write_bytes(wal)
                self.assertEqual(paired.inspect_synthetic_metadata(snapshot, 1, 2), (1, 2))
                Path(str(snapshot) + "-wal").unlink()
                with self.assertRaises((RuntimeError, sqlite3.Error)):
                    paired.inspect_synthetic_metadata(snapshot, 1, 2)
            finally:
                db.close()

    def test_binary_fixture_is_small_deterministic_non_text(self):
        self.assertEqual(len(paired.INCOMING_BYTES), 4099)
        self.assertEqual(len(paired.OUTGOING_BYTES), 2050)
        self.assertIn(b"\x00", paired.INCOMING_BYTES)
        self.assertIn(b"\xff", paired.INCOMING_BYTES)
        self.assertNotEqual(hashlib.sha256(paired.INCOMING_BYTES).digest(),
                            hashlib.sha256(paired.OUTGOING_BYTES).digest())


if __name__ == "__main__":
    unittest.main()
