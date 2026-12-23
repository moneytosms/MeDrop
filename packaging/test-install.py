#!/usr/bin/env python3
"""Offline installer entry-point fixtures: no downloads, sudo, daemon or real user files."""
import hashlib
import io
import os
from pathlib import Path
import shutil
import struct
import subprocess
import tarfile
import tempfile
import unittest
import warnings
from zipfile import ZipFile, ZipInfo

INSTALLER = Path(__file__).resolve().with_name("install.sh")
VERSION = "0.1.0-preview.5"
COMMANDS = ("share", "shared", "share-lan", "share-pair")


def fake_binary(system, arch, command):
    if system == "linux":
        return (b"\x7fELF\x02\x01" + bytes(10) + struct.pack(
            "<HH", 2, {"amd64": 62, "arm64": 183}[arch])) + command.encode()
    return struct.pack("<IIIII", 0xFEEDFACF,
                       {"amd64": 0x01000007, "arm64": 0x0100000C}[arch], 0, 2, 0) + command.encode()


class InstallerTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="medrop-installer-test-")
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.tools = self.root / "tools"
        self.tools.mkdir()
        self.assets = self.root / "assets"
        self.assets.mkdir()
        self.home = self.root / "home"
        self.home.mkdir()
        self.dest = self.home / "chosen bin"
        self.invocations = self.root / "curl.log"
        self.exec_tool("uname", """#!/bin/sh
case "$1" in -s) printf '%s\\n' "$TEST_OS";; -m) printf '%s\\n' "$TEST_ARCH";; *) exit 1;; esac
""")
        self.exec_tool("curl", """#!/usr/bin/env python3
import os, pathlib, shutil, sys
args=sys.argv[1:]
assert args[0]=='-q'
assert args[args.index('--proto')+1]=='=https'
assert args[args.index('--proto-redir')+1]=='=https'
assert args[-1].startswith('https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.5/')
name=args[-1].rsplit('/',1)[-1]
with open(os.environ['TEST_CURL_LOG'],'a') as log: log.write(name+'\\n')
shutil.copyfile(pathlib.Path(os.environ['TEST_ASSETS'])/name, args[args.index('--output')+1])
""")
        real_ln = shutil.which("ln")
        self.exec_tool("ln", f"""#!/bin/sh
case "$1" in */"$TEST_FAIL_LINK") [ -z "$TEST_FAIL_LINK" ] || exit 2;; esac
exec "{real_ln}" "$@"
""")
        self.env = dict(os.environ, HOME=str(self.home),
                        PATH=str(self.tools) + os.pathsep + os.environ.get("PATH", ""),
                        TEST_ASSETS=str(self.assets), TEST_CURL_LOG=str(self.invocations),
                        TEST_OS="Linux", TEST_ARCH="x86_64", TEST_FAIL_LINK="")

    def exec_tool(self, name, source):
        p = self.tools / name
        p.write_text(source)
        p.chmod(0o755)

    def fixture(self, system="linux", arch="amd64", defect=None):
        stem = f"device-share-{VERSION}-{system}-{arch}"
        extension = "tar.gz" if system == "linux" else "zip"
        archive = self.assets / f"{stem}.{extension}"
        docs = ["LICENSE", "README.md", "SECURITY.md", "GO-MODULES.txt", "GO-TOOLCHAIN.txt"]
        docs += ["device-share.service", "user-service.py"] if system == "linux" else ["dev.deviceshare.daemon.plist"]
        members = [(stem + "/" + d, b"sample documentation\n", 0o644) for d in docs]
        for c in COMMANDS:
            shape = "arm64" if defect == "wrong-arch" and arch == "amd64" and c == "shared" else arch
            members.append((f"{stem}/bin/{c}", fake_binary(system, shape, c), 0o755))
        if defect == "traversal":
            members.append(("../escape", b"must not exist", 0o755))
        if defect == "duplicate":
            members.append(members[-1])
        if defect == "missing-member":
            members.pop()
        if system == "linux":
            with tarfile.open(archive, "w:gz") as out:
                for dirname in [stem, f"{stem}/bin"]:
                    entry = tarfile.TarInfo(dirname)
                    entry.type = tarfile.DIRTYPE
                    entry.mode = 0o755
                    out.addfile(entry)
                for name, value, mode in members:
                    entry = tarfile.TarInfo(name)
                    if defect == "symlink" and name.endswith("/bin/shared"):
                        entry.type = tarfile.SYMTYPE
                        entry.linkname = "/unrelated"
                        out.addfile(entry)
                        continue
                    entry.size = len(value)
                    entry.mode = mode
                    out.addfile(entry, io.BytesIO(value))
        else:
            with warnings.catch_warnings(), ZipFile(archive, "w") as out:
                warnings.simplefilter("ignore", UserWarning)
                for name, value, mode in members:
                    entry = ZipInfo(name)
                    entry.create_system = 3
                    entry.external_attr = ((0o120000 if defect == "symlink" and name.endswith("/bin/shared")
                                            else 0o100000) | mode) << 16
                    out.writestr(entry, value)
        digest = hashlib.sha256(archive.read_bytes()).hexdigest()
        line = f"{digest}  {archive.name}\n"
        manifest = line
        if defect == "bad-hash":
            manifest = "0" * 64 + f"  {archive.name}\n"
        elif defect == "duplicate-checksum":
            manifest = line * 2
        elif defect == "bad-manifest":
            manifest = "X" * 64 + f"  {archive.name}\n"
        elif defect == "absent-checksum":
            manifest = "0" * 64 + "  some-other-file\n"
        # An unrelated checksum entry is never passed to sha256sum -c.
        manifest += "0" * 64 + "  /not-an-authorized-input\n"
        (self.assets / "SHA256SUMS").write_text(manifest)
        self.env["TEST_OS"] = "Linux" if system == "linux" else "Darwin"
        self.env["TEST_ARCH"] = {"amd64": "x86_64", "arm64": "aarch64"}[arch]
        return archive.name

    def run_installer(self, *args, default=False):
        if not args and not default:
            args = ("--bin-dir", str(self.dest))
        return subprocess.run(["sh", str(INSTALLER), *args], env=self.env,
                              capture_output=True, text=True, timeout=30)

    def check_clean(self, expected=()):
        self.assertEqual(sorted(p.name for p in self.dest.iterdir()), sorted(expected))

    def assert_success(self, result, system="linux", arch="amd64"):
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
        self.check_clean(COMMANDS)
        for c in COMMANDS:
            self.assertEqual((self.dest / c).read_bytes(), fake_binary(system, arch, c))
            self.assertTrue(os.access(self.dest / c, os.X_OK))
            self.assertFalse((self.dest / c).is_symlink())
        self.assertIn("No daemon started", result.stdout)

    def test_four_targets(self):
        for system in ("linux", "darwin"):
            for arch in ("amd64", "arm64"):
                with self.subTest(system=system, arch=arch):
                    name = self.fixture(system, arch)
                    self.assert_success(self.run_installer(), system, arch)
                    self.assertTrue(self.invocations.read_text().endswith(f"SHA256SUMS\n{name}\n"))
                    shutil.rmtree(self.dest)

    def test_default_bin_directory_and_idempotent_rerun(self):
        self.dest = self.home / ".local" / "bin"
        self.fixture()
        self.assert_success(self.run_installer(default=True))
        before = {p.name: p.stat().st_ino for p in self.dest.iterdir()}
        self.assert_success(self.run_installer(default=True))
        self.assertEqual(before, {p.name: p.stat().st_ino for p in self.dest.iterdir()})
        self.assertEqual(list(self.home.iterdir()), [self.home / ".local"])

    def test_existing_file_refused_without_partial_install(self):
        self.fixture()
        self.dest.mkdir()
        existing = self.dest / "shared"
        existing.write_text("do not replace")
        result = self.run_installer()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("already exists", result.stderr)
        self.check_clean(["shared"])
        self.assertEqual(existing.read_text(), "do not replace")

    def test_symlink_destination_refused(self):
        self.fixture()
        self.dest.mkdir()
        (self.dest / "share").symlink_to(self.root / "still-absent")
        result = self.run_installer()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("symlink", result.stderr)
        self.check_clean(["share"])
        self.assertFalse((self.root / "still-absent").exists())

    def test_symlinked_bin_dir_refused_even_with_slash(self):
        self.fixture()
        outside = self.root / "outside"
        outside.mkdir()
        self.dest.symlink_to(outside, target_is_directory=True)
        result = self.run_installer("--bin-dir", str(self.dest) + "/")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("symlink", result.stderr)
        self.assertEqual(list(outside.iterdir()), [])
        self.assertFalse(self.invocations.exists())

    def test_failed_link_rolls_back_only_new_files(self):
        self.fixture()
        self.dest.mkdir()
        already = self.dest / "share"
        already.write_bytes(fake_binary("linux", "amd64", "share"))
        already.chmod(0o755)
        before = already.stat().st_ino
        self.env["TEST_FAIL_LINK"] = "share-lan"
        result = self.run_installer()
        self.assertNotEqual(result.returncode, 0)
        self.check_clean(["share"])
        self.assertEqual(already.stat().st_ino, before)

    def test_bad_architecture_and_archive_members(self):
        for system in ("linux", "darwin"):
            for defect in ("wrong-arch", "traversal", "duplicate", "missing-member", "symlink"):
                with self.subTest(system=system, defect=defect):
                    self.fixture(system, "amd64", defect)
                    result = self.run_installer()
                    self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
                    self.check_clean()
                    self.assertFalse((self.root / "escape").exists())

    def test_bad_checksum_or_manifest(self):
        for defect in ("bad-hash", "duplicate-checksum", "bad-manifest", "absent-checksum"):
            with self.subTest(defect=defect):
                self.fixture(defect=defect)
                result = self.run_installer()
                self.assertNotEqual(result.returncode, 0)
                self.assertIn("checksum" if defect != "bad-hash" else "SHA-256 mismatch", result.stderr)
                self.check_clean()

    def test_unsupported_architecture_fails_before_download(self):
        self.env["TEST_ARCH"] = "i686"
        result = self.run_installer()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("unsupported CPU", result.stderr)
        self.assertFalse(self.invocations.exists())
        self.assertFalse(self.dest.exists())

    def test_existing_directory_not_used_as_nested_destination(self):
        self.fixture()
        self.dest.mkdir()
        (self.dest / "share").mkdir()
        result = self.run_installer()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("already exists", result.stderr)
        self.check_clean(["share"])
        self.assertEqual(list((self.dest / "share").iterdir()), [])

    def test_writable_by_others_refused_before_download(self):
        self.fixture()
        self.dest.mkdir()
        self.dest.chmod(0o777)
        result = self.run_installer()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("group or others", result.stderr)
        self.assertFalse(self.invocations.exists())
        self.check_clean()

    def test_concurrent_lock_not_removed(self):
        self.fixture()
        self.dest.mkdir()
        lock = self.dest / ".medrop-install.lock"
        lock.mkdir()
        result = self.run_installer()
        self.assertNotEqual(result.returncode, 0)
        self.check_clean([lock.name])
        self.assertFalse(self.invocations.exists())


if __name__ == "__main__":
    unittest.main(verbosity=2)
