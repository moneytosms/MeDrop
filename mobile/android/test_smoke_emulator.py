"""Host-only guard/fixture tests. No ADB, Android SDK or JVM required."""
import importlib.util
import json
import os
from argparse import Namespace
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location("smoke_emulator", Path(__file__).with_name("smoke-emulator.py"))
smoke = importlib.util.module_from_spec(spec)
spec.loader.exec_module(smoke)


class EmulatorSmokeTests(unittest.TestCase):
    def test_physical_serial_rejected_before_adb(self):
        with patch.object(smoke, "output") as output, self.assertRaisesRegex(RuntimeError, "local emulator"):
            smoke.accepted(Namespace(serial="my-usb-device"))
        output.assert_not_called()

    def test_wrong_apk_digest_rejected_before_adb(self):
        with tempfile.TemporaryDirectory() as tmp, patch.object(smoke, "output") as output:
            apk = Path(tmp) / "fixture.apk"
            apk.write_bytes(b"APK test fixture")
            with self.assertRaisesRegex(RuntimeError, "does not match"):
                smoke.accepted(Namespace(serial="emulator-5554", apk=apk, sha256="a" * 64))
        output.assert_not_called()

    def test_wrong_avd_rejected_before_install(self):
        with tempfile.TemporaryDirectory() as tmp:
            apk = Path(tmp) / "fixture.apk"
            apk.write_bytes(b"APK test fixture")
            args = Namespace(serial="emulator-5554", apk=apk, sha256=smoke.digest(apk.read_bytes()),
                             daemon=Path("/bin/sh"), cli=Path("/bin/sh"), adb="adb", avd="Test")
            with patch.object(smoke, "output", side_effect=[b"device\n", b"Other\nOK\n"]) as output:
                with self.assertRaisesRegex(RuntimeError, "does not exactly match"):
                    smoke.accepted(args)
            self.assertEqual(2, output.call_count)
            self.assertEqual(("emu", "avd", "name"), output.call_args.args[-3:])

    def test_installed_app_rejected_before_consent_or_write(self):
        with tempfile.TemporaryDirectory() as tmp:
            apk = Path(tmp) / "fixture.apk"
            apk.write_bytes(b"APK test fixture")
            args = Namespace(serial="emulator-5554", apk=apk, sha256=smoke.digest(apk.read_bytes()),
                             daemon=Path("/bin/sh"), cli=Path("/bin/sh"), adb="adb", avd="Test")
            with patch.object(smoke, "output", side_effect=[
                b"device\n", b"Test\nOK\n", b"1\n", b"1\n", b"package:dev.deviceshare.android\n",
            ]) as output, patch("builtins.input") as consent:
                with self.assertRaisesRegex(RuntimeError, "already installed"):
                    smoke.accepted(args)
            self.assertEqual(5, output.call_count)
            consent.assert_not_called()

    def test_host_alias_refuses_non_loopback_and_invalid_ports(self):
        self.assertEqual(smoke.alias_for("127.0.0.1:23456"), "10.0.2.2:23456")
        for address in ("0.0.0.0:23456", "10.0.2.2:23456", "127.0.0.1:0", "127.0.0.1:65536"):
            with self.subTest(address=address), self.assertRaisesRegex(RuntimeError, "on IPv4 loopback"):
                smoke.alias_for(address)

    def test_fixtures_and_exact_bytes(self):
        cases = ["picker", "sharesheet", "export"]
        hashes = {smoke.digest(smoke.fixture_bytes(case)) for case in cases}
        self.assertEqual(3, len(hashes))
        payload = smoke.fixture_bytes("picker")
        self.assertIn(bytes(range(256)), payload)
        smoke.require_equal(payload, payload)
        with self.assertRaisesRegex(RuntimeError, "byte mismatch"):
            smoke.require_equal(payload, payload[:-1] + b"\x00")

    def test_receipt_filters_and_validates(self):
        item = {"name": "unique.bin", "sender": "guest", "size": 256, "kind": "file"}
        self.assertIsNone(smoke.expected_item([item], "wrong", "guest", 256))
        self.assertEqual(smoke.expected_item([item], "unique.bin", "guest", 256), item)
        with self.assertRaisesRegex(RuntimeError, "unexpected"):
            smoke.expected_item([item], "unique.bin", "other peer", 256)
        with self.assertRaisesRegex(RuntimeError, "duplicate"):
            smoke.expected_item([item, item], "unique.bin", "guest", 256)

    def test_cancel_requires_no_job_not_just_no_delivery(self):
        smoke.require_no_submission([], [], [])
        for inbox, queue in (([], [{"status": "queued"}]), ([{"name": "unexpected"}], [])):
            with self.assertRaisesRegex(RuntimeError, "submitted"):
                smoke.require_no_submission([], queue, inbox)

    @unittest.skipUnless(os.environ.get("SMOKE_DAEMON") and os.environ.get("SMOKE_CLI"),
                         "set SMOKE_DAEMON and SMOKE_CLI to exercise the real host harness")
    def test_real_host_fixture_daemon(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            receiver, sender = root / "host", root / "sender"

            def cli(state, *parts):
                result = subprocess.run([os.environ["SMOKE_CLI"], "--state", str(state), *parts],
                                        check=True, capture_output=True, text=True, timeout=5)
                return json.loads(result.stdout)

            daemon = os.environ["SMOKE_DAEMON"]
            with smoke.host_daemon(daemon, receiver), smoke.host_daemon(daemon, sender):
                host, guest = cli(receiver, "status"), cli(sender, "status")
                self.assertTrue(smoke.alias_for(host["address"]).startswith("10.0.2.2:"))
                self.assertNotEqual(smoke.fingerprint(host["fingerprint"]),
                                    smoke.fingerprint(guest["fingerprint"]))
                cli(receiver, "pair", smoke.ANDROID_PEER, guest["address"], guest["fingerprint"])
                cli(sender, "pair", smoke.HOST_PEER, host["address"], host["fingerprint"])
                source = root / "fixture.bin"
                payload = smoke.fixture_bytes("picker")
                source.write_bytes(payload)
                cli(sender, "send", smoke.HOST_PEER, str(source))
                item = smoke.eventually(lambda: smoke.expected_item(
                    cli(receiver, "inbox") or [], source.name, smoke.ANDROID_PEER, len(payload)),
                    "host fixture did not arrive")
                smoke.require_equal(payload, (receiver / item["path"]).read_bytes())



if __name__ == "__main__":
    unittest.main()
