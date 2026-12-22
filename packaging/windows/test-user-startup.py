#!/usr/bin/env python3
"""Synthetic startup contract tests; never touch Windows registry or login state."""
import contextlib
from dataclasses import asdict
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest import mock
from zipfile import ZipFile

spec = importlib.util.spec_from_file_location("user_startup", Path(__file__).with_name("user-startup.py"))
startup = importlib.util.module_from_spec(spec)
sys.modules[spec.name] = startup
spec.loader.exec_module(startup)

DAEMON = r"C:\Program Files\Device Share\bin\shared.exe"
STATE = r"C:\Users\Sample Name\AppData\Roaming\device-share"
NAME = 'Desk & Lab "One" \\'
EXPECTED = startup.render_spec(DAEMON, STATE, NAME)


def parse_windows_args(command):
    """Independent synthetic parser for the documented CRT quoting rules."""
    args, index = [], 0
    while index < len(command):
        while index < len(command) and command[index] in " \t":
            index += 1
        if index == len(command):
            break
        out, quoted = [], False
        while index < len(command):
            if command[index] in " \t" and not quoted:
                break
            backslashes = 0
            while index < len(command) and command[index] == "\\":
                backslashes += 1
                index += 1
            if index < len(command) and command[index] == '"':
                out.append("\\" * (backslashes // 2))
                if backslashes % 2:
                    out.append('"')
                else:
                    quoted = not quoted
                index += 1
            else:
                out.append("\\" * backslashes)
                if index < len(command) and (quoted or command[index] not in " \t"):
                    out.append(command[index])
                    index += 1
        args.append("".join(out))
    return args


class SyntheticBackend:
    """Ordinary temporary fixture files, not real .lnk or Windows API calls."""

    def __init__(self, folder):
        self.folder = folder
        self.calls = []
        self.publish_race = False
        self.inspect_race = False

    def startup(self):
        return self.folder

    def validate_install(self, expected, state):
        self.calls.append("validate")
        if expected != EXPECTED or state != STATE:
            raise ValueError("unexpected fixture path")

    def create(self, path, expected):
        self.calls.append("create")
        if self.folder in path.parents:
            raise AssertionError("staged shortcut was put inside live Startup")
        path.write_bytes(json.dumps(asdict(expected)).encode())
        return asdict(expected)

    @contextlib.contextmanager
    def locked(self, path, deleting=False):
        self.calls.append("lock-delete" if deleting else "lock-read")
        before = startup.ordinary(path, False)
        data = path.read_bytes()
        backend = self
        class Lease:
            requested = False
            def request_delete(self):
                if backend.inspect_race and path.name == startup.SHORTCUT:
                    moved = backend.folder.parent / "saved-original"
                    path.rename(moved)
                    path.write_bytes(b"unexpected replacement")
                if not deleting or not os.path.samestat(before, path.lstat()) or path.read_bytes() != self.data:
                    raise RuntimeError("synthetic exact-object deletion denied")
                backend.calls.append("request-delete")
                self.requested = True
        lease = Lease()
        lease.data = data
        yield lease
        if lease.requested:
            if not os.path.samestat(before, path.lstat()) or path.read_bytes() != data:
                raise RuntimeError("synthetic object changed")
            path.unlink()

    def publish(self, staged, destination):
        self.calls.append("publish")
        if self.publish_race and destination.name == startup.SHORTCUT:
            destination.write_bytes(b"concurrent original")
        os.link(staged, destination)


class StartupTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.folder = self.root / "Startup"
        self.folder.mkdir()
        self.backend = SyntheticBackend(self.folder)
        self.link = self.folder / startup.SHORTCUT
        self.receipt = self.folder.parent / startup.RECEIPT
        self.private = self.root / "private-state"
        self.private.mkdir()
        (self.private / "identity").write_bytes(b"untouched synthetic state")

    def test_render_and_quoting(self):
        self.assertEqual(EXPECTED.target_path, DAEMON)
        self.assertEqual(EXPECTED.working_directory, r"C:\Program Files\Device Share\bin")
        self.assertEqual(parse_windows_args(EXPECTED.arguments),
                         ["--state=" + STATE, "--name=" + NAME, "--listen=127.0.0.1:47101"])
        result = subprocess.run([sys.executable, str(Path(startup.__file__)), "render",
                                 "--daemon", DAEMON, "--state", STATE, "--name", NAME],
                                capture_output=True, check=True, text=True, timeout=5)
        self.assertEqual(json.loads(result.stdout), asdict(EXPECTED))
        self.assertFalse(self.link.exists())
        self.assertEqual(self.backend.calls, [])
        unicode_spec = startup.render_spec(r"C:\Users\Å & Test\shared.exe",
                                          r"C:\Users\Å & Test\Private State", "വീട്")
        self.assertEqual(parse_windows_args(unicode_spec.arguments),
                         [r"--state=C:\Users\Å & Test\Private State", "--name=വീട്", "--listen=" + startup.LISTEN])

    def test_no_unsafe_paths_or_names(self):
        for path in (r"shared.exe", r"C:shared.exe", r"\\server\share\shared.exe",
                     r"\\?\C:\bin\shared.exe", r"C:\bin\..\shared.exe", r"C:\CON\shared.exe",
                     r"C:\bin.\shared.exe", r"C:\%TEMP%\shared.exe", "C:\\bad\nshared.exe",
                     r"C:\bin\other.exe"):
            with self.subTest(path=path):
                with self.assertRaises(ValueError):
                    startup.render_spec(path, STATE, NAME)
        for name in ("", "x\n", "%TEMP%", "x" * 101):
            with self.assertRaises(ValueError):
                startup.render_spec(DAEMON, STATE, name)
        with self.assertRaises(ValueError):
            startup.render_spec(DAEMON, "C:\\", NAME)

    def test_install_status_uninstall_only_exact_managed_shortcut(self):
        other = self.folder / "Other startup.lnk"
        other.write_bytes(b"unrelated")
        self.assertEqual(startup.install(self.backend, EXPECTED, STATE), self.link)
        self.assertEqual(json.loads(self.link.read_bytes()), asdict(EXPECTED))
        self.assertEqual(self.backend.calls, ["validate", "create", "publish", "publish"])
        self.assertTrue(self.receipt.is_file())
        self.assertEqual(startup.inspect_or_uninstall(self.backend, EXPECTED, False), self.link)
        changed = startup.render_spec(DAEMON, STATE, "Different Name")
        with self.assertRaises(ValueError):
            startup.inspect_or_uninstall(self.backend, changed, True)
        self.assertTrue(self.link.exists())
        self.assertNotIn("request-delete", self.backend.calls)
        self.assertEqual(startup.inspect_or_uninstall(self.backend, EXPECTED, True), self.link)
        self.assertFalse(self.link.exists())
        self.assertFalse(self.receipt.exists())
        self.assertEqual(other.read_bytes(), b"unrelated")
        self.assertEqual((self.private / "identity").read_bytes(), b"untouched synthetic state")
        self.assertIn("request-delete", self.backend.calls)

    def test_install_never_overwrites_existing_or_concurrent_entry(self):
        self.link.write_bytes(b"existing user link")
        with self.assertRaises(FileExistsError):
            startup.install(self.backend, EXPECTED, STATE)
        self.assertEqual(self.link.read_bytes(), b"existing user link")
        self.assertNotIn("create", self.backend.calls)
        self.link.unlink()
        self.backend.publish_race = True
        with self.assertRaises(RuntimeError):
            startup.install(self.backend, EXPECTED, STATE)
        self.assertEqual(self.link.read_bytes(), b"concurrent original")
        self.assertTrue(self.receipt.exists())
        with self.assertRaises(ValueError):
            startup.inspect_or_uninstall(self.backend, EXPECTED, True)
        self.assertEqual(self.link.read_bytes(), b"concurrent original")

    def test_receipt_protects_foreign_changed_shortcut_and_exact_orphan(self):
        self.link.write_bytes(b"foreign link")
        with self.assertRaises(ValueError):
            startup.inspect_or_uninstall(self.backend, EXPECTED, True)
        self.assertEqual(self.link.read_bytes(), b"foreign link")
        self.link.unlink()
        startup.install(self.backend, EXPECTED, STATE)
        self.link.write_bytes(b"changed link")
        with self.assertRaises(ValueError):
            startup.inspect_or_uninstall(self.backend, EXPECTED, True)
        self.assertEqual(self.link.read_bytes(), b"changed link")
        self.assertTrue(self.receipt.exists())
        # Deliberately remove the foreign/changed shortcut in the synthetic
        # fixture; explicit uninstall may clear the exact orphan receipt.
        self.link.unlink()
        startup.inspect_or_uninstall(self.backend, EXPECTED, True)
        self.assertFalse(self.receipt.exists())

    def test_uninstall_never_falls_back_to_path_deletion(self):
        startup.install(self.backend, EXPECTED, STATE)
        self.backend.inspect_race = True
        with self.assertRaises(RuntimeError):
            startup.inspect_or_uninstall(self.backend, EXPECTED, True)
        self.assertEqual(self.link.read_bytes(), b"unexpected replacement")
        self.assertTrue((self.root / "saved-original").is_file())
        self.assertTrue(self.receipt.exists())

    def test_portable_builder_includes_helper_without_executing_it(self):
        builder_path = Path(startup.__file__).parents[1] / "build-portable.py"
        module_spec = importlib.util.spec_from_file_location("portable_builder", builder_path)
        builder = importlib.util.module_from_spec(module_spec)
        module_spec.loader.exec_module(builder)

        def fake_go_build(argv, **kwargs):
            self.assertEqual(argv[:2], ["go", "build"])
            Path(argv[argv.index("-o") + 1]).write_bytes(b"synthetic binary")
            return subprocess.CompletedProcess(argv, 0)

        for target in ("windows-amd64", "darwin-arm64"):
            output = self.root / target
            with mock.patch.object(sys, "argv", [str(builder_path), "0.1.0", target, str(output)]), \
                    mock.patch.object(builder.subprocess, "run", side_effect=fake_go_build) as builds, \
                    mock.patch.object(builder.subprocess, "check_output", return_value=b"synthetic Go metadata"):
                builder.main()
                self.assertEqual(builds.call_count, 4)
            stem = f"device-share-0.1.0-{target}"
            with ZipFile(output / (stem + ".zip")) as package:
                if target.startswith("windows"):
                    self.assertEqual(package.read(stem + "/user-startup.py"), Path(startup.__file__).read_bytes())
                    self.assertEqual(package.read(stem + "/WINDOWS-STARTUP.md"),
                                     Path(startup.__file__).with_name("README.md").read_bytes())
                else:
                    self.assertNotIn(stem + "/user-startup.py", package.namelist())
                    self.assertNotIn(stem + "/WINDOWS-STARTUP.md", package.namelist())
        self.assertFalse(self.link.exists())

    def test_native_management_refused_on_nonwindows(self):
        if os.name == "nt":
            self.skipTest("synthetic host test must not access real Windows startup")
        result = subprocess.run([sys.executable, str(Path(startup.__file__)), "install",
                                 "--daemon", DAEMON, "--state", STATE, "--name", NAME],
                                capture_output=True, text=True, timeout=5)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Windows-only", result.stderr)
        self.assertFalse(self.link.exists())


if __name__ == "__main__":
    unittest.main()
