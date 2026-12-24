"""Host-only guard/fixture tests. No ADB, Android SDK or JVM required."""
import importlib.util
import json
import os
from argparse import Namespace
from contextlib import ExitStack
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import Mock, patch
from urllib.parse import urlencode

spec = importlib.util.spec_from_file_location("smoke_emulator", Path(__file__).with_name("smoke-emulator.py"))
smoke = importlib.util.module_from_spec(spec)
spec.loader.exec_module(smoke)
native_spec = importlib.util.spec_from_file_location("smoke_native_launch", Path(__file__).with_name("smoke-native-launch.py"))
native = importlib.util.module_from_spec(native_spec)
native_spec.loader.exec_module(native)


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

    def test_private_qr_fixture_requires_fresh_exact_synthetic_input(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            png = root / "private.png"
            png.write_bytes(b"\x89PNG\r\n\x1a\n")
            fields = {"v": "3", "name": "Synthetic private QR", "addr": "192.168.1.22:9876",
                      "claim_addr": "192.168.1.22:9877", "sha256": smoke.PRIVATE_PIN,
                      "code": "ABCDE-FG234", "exp": "1060"}
            card = root / "private.txt"
            card.write_text("deviceshare://pair?" + urlencode(fields), encoding="ascii")
            self.assertEqual(smoke.private_fixture(root, 1000), (png, 1060))
            for now in (900, 1060, 1061):
                with self.subTest(now=now), self.assertRaisesRegex(RuntimeError, "expired|freshly"):
                    smoke.private_fixture(root, now)
            fields["sha256"] = "b" * 64
            card.write_text("deviceshare://pair?" + urlencode(fields), encoding="ascii")
            with self.assertRaisesRegex(RuntimeError, "repository synthetic"):
                smoke.private_fixture(root, 1000)
            card.write_bytes(b"\xff")
            with self.assertRaisesRegex(RuntimeError, "^invalid synthetic private QR fixture$"):
                smoke.private_fixture(root, 1000)

    def test_private_ui_wrong_confirmation_fails(self):
        with patch("builtins.input", return_value="OTHER"), \
                self.assertRaisesRegex(RuntimeError, "operator did not confirm"):
            smoke.confirm_private_ui("DRAFT", "Test instruction")

    def test_private_qr_missing_generator_fails_before_adb(self):
        with tempfile.TemporaryDirectory() as tmp, patch.object(smoke, "output") as output:
            apk = Path(tmp) / "test.apk"
            apk.write_bytes(b"APK fixture")
            args = Namespace(serial="emulator-5554", apk=apk, sha256=smoke.digest_file(apk),
                             daemon=Path("/bin/sh"), cli=Path("/bin/sh"),
                             private_qr_generator=Path(tmp) / "missing")
            with self.assertRaisesRegex(RuntimeError, "executable repository private QR"):
                smoke.accepted(args)
            output.assert_not_called()

    def test_private_stage_uses_only_fixture_file_adb_operations(self):
        confirmations = []
        def confirm(answer, instruction):
            confirmations.append(answer)

        with tempfile.TemporaryDirectory() as tmp, ExitStack() as cleanup, \
                patch.object(smoke, "output") as output, \
                patch.object(smoke, "private_fixture", return_value=(Path(tmp) / "fixture.png", 1060)), \
                patch.object(smoke, "confirm_private_ui", side_effect=confirm), \
                patch.object(smoke, "step"), patch("builtins.print"), patch.object(smoke.time, "time", return_value=1000):
            adb = Mock()
            meta = Mock(return_value={"Peers": {}, "Queue": [], "Inbox": []})
            smoke.private_qr_stage(adb, meta, cleanup, Path(tmp), "synthetic", Path("/bin/sh"))
            self.assertEqual(confirmations, ["BACK", "DRAFT", "INSPECTED", "CLEARED"])
            self.assertEqual(meta.call_count, 5)
            output.assert_called_once()
            cleanup.close()
            self.assertEqual([args.args[:2] for args in adb.call_args_list],
                             [("shell", "test"), ("push", str(Path(tmp) / "fixture.png")), ("shell", "rm")])

    def test_private_stage_stops_when_peer_metadata_changes(self):
        with tempfile.TemporaryDirectory() as tmp, ExitStack() as cleanup, \
                patch.object(smoke, "output") as output, patch.object(smoke, "confirm_private_ui"):
            meta = Mock(side_effect=[{}, {"Peers": {"unexpected": {}}}])
            with self.assertRaisesRegex(RuntimeError, "changed peers"):
                smoke.private_qr_stage(Mock(), meta, cleanup, Path(tmp), "synthetic", Path("/bin/sh"))
            output.assert_not_called()

    def test_clipboard_png_stage_requires_exact_copy_and_preserves_sentinel(self):
        prefix = "ds-smoke-0123456789ab"
        name = f"{prefix}-clipboard.png"
        for case in ("ok", "ok-no-space", "preview-writes", "cancel-writes", "overwritten", "corrupt-copy"):
            spacing = "" if case == "ok-no-space" else " "
            copy = f"{prefix}-clipboard{spacing}(1).png"
            with self.subTest(case=case), tempfile.TemporaryDirectory() as tmp, ExitStack() as cleanup:
                directory = {}
                root = Path(tmp)
                cli = Mock(side_effect=lambda *a: [] if a == ("inbox",) else {})
                payload = smoke.clipboard_png_fixture()
                self.assertEqual(payload[:8], b"\x89PNG\r\n\x1a\n")
                self.assertEqual(payload[16:24], b"\x00\x00\x00\x01" * 2)
                issued = iter(("READY", "PREVIEW", "CANCELLED", "READY", "PREVIEW", "SAVED"))
                previews = 0

                def confirm(prompt):
                    nonlocal previews
                    result = next(issued)
                    self.assertIn(f"Type {result}", prompt)
                    if result == "PREVIEW":
                        previews += 1
                        if case == "preview-writes" and previews == 1:
                            directory[name] = payload
                    if result == "CANCELLED" and case == "cancel-writes":
                        directory[name] = payload
                    if result == "SAVED":
                        directory[copy] = payload if case != "corrupt-copy" else b"incorrect"
                        if case == "overwritten":
                            directory[name] = payload
                    return result

                def adb(*parts):
                    if parts[:3] == ("shell", "ls", "-1"):
                        return "\n".join(directory).encode()
                    if parts[0] == "push":
                        directory[Path(parts[2]).name] = Path(parts[1]).read_bytes()
                        return b""
                    if parts[0] == "pull":
                        Path(parts[2]).write_bytes(directory[Path(parts[1]).name])
                        return b""
                    self.assertEqual(parts[:4], ("shell", "rm", "-f", "--"))
                    self.assertIn(parts[4], {f"{smoke.DOWNLOADS}/{name}", smoke.shlex.quote(f"{smoke.DOWNLOADS}/{copy}")})
                    return b""

                def exercise():
                    return smoke.clipboard_png_stage(adb, cli, Mock(return_value={}), cleanup, root, prefix)

                with patch("builtins.input", side_effect=confirm), patch("builtins.print"):
                    if case in ("ok", "ok-no-space"):
                        exercise()
                        offers = [call.args for call in cli.call_args_list if call.args[:2] == ("clip", "offer-png")]
                        self.assertEqual(offers, [("clip", "offer-png", smoke.ANDROID_PEER, str(root / name))] * 2)
                    else:
                        error = "unexpected Downloads" if case.endswith("-writes") else "byte mismatch"
                        with self.assertRaisesRegex(RuntimeError, error):
                            exercise()

    def test_native_ui_probe_only_uses_exact_app_controls(self):
        pkg = native.PACKAGE
        def ui(label, *, enabled=True, package=pkg):
            return (f'<hierarchy><node package="{package}" enabled="{str(enabled).lower()}" '
                    f'clickable="true" bounds="[0,0][100,100]" text="{label}"/></hierarchy>').encode()

        for send_enabled, approved in ((False, False), (False, True), (True, False)):
            with self.subTest(unexpected_send=send_enabled, unexpected_enabling=approved):
                photos = iter([
                    ui("Receive files here?"), ui("Not now"), ui("Settings"), ui("Receiving is off"),
                    ui("Settings"), ui("Receiving"), ui("Advanced"), ui("Advanced"), ui("Settings"),
                    ui("Send"), ui("Send now", enabled=send_enabled),
                    ui("Activity"), ui("Nothing queued"), ui("Inbox"), ui("Your inbox is clear"),
                    ui("Devices"), ui("Settings"), ui("Add device"), ui("My pairing QR"),
                    ui("Enter address or import QR"), ui("Trust verified peer", enabled=approved), ui("Devices"),
                ])
                adb = Mock(side_effect=lambda *a: next(photos) if a[0] == "exec-out" else b"")
                if send_enabled:
                    with self.assertRaisesRegex(RuntimeError, "empty unpaired draft unexpectedly enabled sending"):
                        native.verify_app_ui(adb)
                elif approved:
                    with self.assertRaisesRegex(RuntimeError, "blank pairing draft permitted approval"):
                        native.verify_app_ui(adb)
                else:
                    native.verify_app_ui(adb)
                gestures = [item.args for item in adb.call_args_list if item.args[:2] == ("shell", "input")]
                self.assertEqual(gestures, [("shell", "input", "tap", "50", "50")] * (4 if send_enabled else 9 if approved else 10))
                self.assertEqual(adb.call_args.args, ("shell", "rm", "-f", "--", native.UI_FILE))
        self.assertIsNone(native.find_control(native.parse_ui(ui("Add device", package="synthetic.other")),
                                              "Add device"))
        for raw in (b"<!DOCTYPE hierarchy><hierarchy/>", b"<malformed", b"x" * (native.MAX_UI_BYTES + 1)):
            with self.assertRaisesRegex(RuntimeError, "UI hierarchy"):
                native.parse_ui(raw)

    def test_native_home_rejects_controls_from_hidden_pages(self):
        import xml.etree.ElementTree as ET
        tree = ET.Element("hierarchy")
        for label in ("Settings", "Peer name", "Text or link"):
            ET.SubElement(tree, "node", package=native.PACKAGE, enabled="true",
                          clickable="true", bounds="[0,0][100,100]", text=label)
        good = iter([
            b'<hierarchy><node package="dev.deviceshare.android" enabled="true" clickable="true" bounds="[0,0][100,100]" text="Receive files here?"/></hierarchy>',
            b'<hierarchy><node package="dev.deviceshare.android" enabled="true" clickable="true" bounds="[0,0][100,100]" text="Not now"/></hierarchy>',
            ET.tostring(tree),
        ])
        adb = Mock(side_effect=lambda *args: next(good) if args[0] == "exec-out" else b"")
        with self.assertRaisesRegex(RuntimeError, "another navigation screen"):
            native.verify_app_ui(adb)
        self.assertEqual(adb.call_args.args, ("shell", "rm", "-f", "--", native.UI_FILE))

    def test_native_engine_loopback_and_unpaired_ui_checks(self):
        import xml.etree.ElementTree as ET
        def ui(text, enabled=True):
            tree = ET.Element("hierarchy")
            ET.SubElement(tree, "node", package=native.PACKAGE, enabled=str(enabled).lower(),
                          clickable="true", bounds="[0,0][100,100]", text=text)
            return ET.tostring(tree)
        names = ["Receive files here?", "Not now", "Settings", "Receiving is off",
                 "Settings", "Receiving", "Advanced", "Advanced",
                 "Settings", "Ready to send", "Stop", "Sharing paused",
                 "Settings", "Use loopback only", "127.0.0.1:49821", "Devices",
                 "Find devices", "Ready to send", "Settings", "__need_down__",
                 "127.0.0.1:49821\n" + "a"*64, "Devices", "No devices found",
                 "Send", "Send now", "Activity", "Nothing queued", "Inbox", "Your inbox is clear",
                 "Devices", "No devices found", "Add device", "My pairing QR",
                 "Enter address or import QR", "Trust verified peer", "Devices", "Stop", "Sharing paused",
                 "Find devices", "Ready to send", "Settings", "__need_down__", "127.0.0.1:49821\n" + "a"*64,
                 "Devices", "No devices found", "Stop", "Sharing paused"]
        for changed in (False, True):
            with self.subTest(changed_identity=changed), patch.object(native.time, "sleep"):
                retry = names
                if changed:
                    index = max(i for i, n in enumerate(names) if n.startswith("127.0.0.1:49821\n"))
                    retry = names[:index] + ["127.0.0.1:49821\n" + "b"*64] * 10
                photos = iter(retry)
                down_expected = False
                swipe_count = 0
                def adb_impl(*args):
                    nonlocal down_expected, swipe_count
                    if args[0] == "exec-out":
                        self.assertFalse(down_expected, "settings below header were never revealed")
                        value = next(photos)
                        if value == "__need_down__":
                            down_expected = True
                            return (f'<hierarchy><node package="{native.PACKAGE}" scrollable="true" bounds="[0,0][100,100]"/></hierarchy>').encode()
                        return ui(value, value not in {"Send now", "Trust verified peer"})
                    if args[:3] == ("shell", "ip", "-4"):
                        return b"2: eth0    inet 10.0.2.15/24 brd 10.0.2.255 scope global eth0\n"
                    if args[0] == "shell" and "toybox nc" in args[1]:
                        return b"closed\n"
                    if args[:3] == ("shell", "input", "swipe"):
                        self.assertTrue(down_expected)
                        self.assertGreater(int(args[4]), int(args[6]), "search for settings below header must scroll down")
                        swipe_count += 1
                        down_expected = False
                    return b""
                adb = Mock(side_effect=adb_impl)
                if changed:
                    with self.assertRaisesRegex(RuntimeError, "unchanged local loopback identity after restart") as err:
                        native.verify_app_ui(adb, exercise_engine=True)
                    self.assertNotIn("b" * 64, str(err.exception))
                else:
                    native.verify_app_ui(adb, exercise_engine=True)
                self.assertEqual(swipe_count, 2)
                self.assertEqual(adb.call_args.args, ("shell", "rm", "-f", "--", native.UI_FILE))

    def test_private_ipv4s_filters_loopback_and_blocked_ifaces(self):
        sample = (
            b"1: lo    inet 127.0.0.1/8 scope host lo\n"
            b"2: eth0    inet 10.0.2.15/24 brd 10.0.2.255 scope global eth0\n"
            b"3: rmnet_data0    inet 10.1.2.3/30 scope global rmnet_data0\n"
            b"4: tun0    inet 100.88.1.2/32 scope global tun0\n"
            b"5: wlan0    inet 192.168.1.42/24 brd 192.168.1.255 scope global wlan0\n"
            b"6: wlan1    inet 203.0.113.5/24 scope global wlan1\n"
        )
        adb = Mock(return_value=sample)
        self.assertEqual(native.private_ipv4s(adb), ["10.0.2.15", "192.168.1.42"])
        self.assertEqual(native.private_ipv4s(adb, {"eth0"}), ["192.168.1.42"])

    def test_cellular_ifaces_reads_only_mobile_networks(self):
        sample = (
            b"Current Networks:\n"
            b"  NetworkAgentInfo{network{100} handle{1} ni{MOBILE[LTE] CONNECTED} lp{{InterfaceName: eth0 LinkAddresses: [ 10.0.2.15/24 ] }} nc{[ Transports: CELLULAR Capabilities: MMS&INTERNET ]}}\n"
            b"  NetworkAgentInfo{network{101} handle{2} ni{WIFI CONNECTED} lp{{InterfaceName: wlan0 LinkAddresses: [ 10.0.2.16/24 ] }} nc{[ Transports: WIFI Capabilities: INTERNET ]}}\n"
            b"  NetworkAgentInfo{network{102} handle{3} ni{VPN CONNECTED} lp{{InterfaceName: tun0 LinkAddresses: [ 100.64.0.2/32 ] }} nc{[ Transports: CELLULAR|VPN Capabilities: INTERNET ]}}\n"
        )
        self.assertEqual(native.cellular_ifaces(Mock(return_value=sample)), {"eth0"})

    def test_native_launch_requires_live_same_process_and_rejects_fatal_records(self):
        adb = Mock(side_effect=[b"unrelated crash", b"1234\n"])
        self.assertEqual(native.verify_process_alive(adb), b"1234")
        for raw in (b"Process: dev.deviceshare.android, PID: 1234\njava.lang.IllegalStateException: synthetic payload",
                    b"pid: 1234, tid: 1234, name: app >>> dev.deviceshare.android <<<"):
            with self.subTest(raw=raw), self.assertRaisesRegex(RuntimeError, "Android app crashed"):
                native.verify_process_alive(Mock(return_value=raw))
        verifier = (b"Process: dev.deviceshare.android, PID: 1234\n"
                    b"java.lang.VerifyError: Verifier rejected class dev.deviceshare.android.MainActivity: method Screen [0x123]\n"
                    b"java.lang.IllegalStateException: SECRET arbitrary payload")
        with self.assertRaisesRegex(RuntimeError, r"Verifier rejected class dev\.deviceshare\.android\.MainActivity: method Screen \[0x123\]") as err:
            native.verify_process_alive(Mock(return_value=verifier))
        self.assertNotIn("SECRET", str(err.exception))
        with self.assertRaisesRegex(RuntimeError, "restarted"):
            native.verify_process_alive(Mock(side_effect=[b"", b"2222"]), b"1111")
        with self.assertRaisesRegex(RuntimeError, "missing"):
            native.verify_process_alive(Mock(side_effect=[b"", b""]))
        with self.assertRaisesRegex(RuntimeError, "oversized"):
            native.verify_process_alive(Mock(return_value=b"X" * (native.MAX_CRASH_BYTES + 1)))

    def test_synthetic_fatal_report_only_includes_exact_app_writer(self):
        raw = (b"12-23 00:00:00.000 100 100 F AndroidRuntime: FATAL EXCEPTION: main\n"
               b"12-23 00:00:00.001 100 100 F AndroidRuntime: Process: dev.deviceshare.android, PID: 100\n"
               b"12-23 00:00:00.002 100 100 F AndroidRuntime: native error synthetic class\n"
               b"12-23 00:00:00.003 200 200 F AndroidRuntime: unrelated SECRET\n")
        go_raw = (b"12-23 00:00:00.003 100 100 E Go: panic synthetic Go failure\n"
                  b"12-23 00:00:00.004 200 200 E Go: unrelated SECRET\n")
        with patch("builtins.print") as report:
            native.report_synthetic_crash(raw, go_raw)
        messages = "\n".join(item.args[0] for item in report.call_args_list)
        self.assertIn("native error synthetic class", messages)
        self.assertIn("panic synthetic Go failure", messages)
        self.assertNotIn("SECRET", messages)

    def test_native_launch_rejects_physical_serial_and_wrong_hash_before_adb(self):
        with tempfile.TemporaryDirectory() as temp, patch.object(native.subprocess, "run") as process:
            apk = Path(temp) / "fixture.apk"
            apk.write_bytes(b"synthetic apk hash fixture")
            args = Namespace(serial="usb-physical", avd="synthetic", adb="adb", apk=apk,
                             sha256="0" * 64)
            with self.assertRaisesRegex(RuntimeError, "disposable emulator"):
                native.run(args)
            args.serial = "emulator-5554"
            with self.assertRaisesRegex(RuntimeError, "APK SHA mismatch"):
                native.run(args)
            process.assert_not_called()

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
