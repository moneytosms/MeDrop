#!/usr/bin/env python3
"""Validate staging logic with small synthetic executable headers and archives."""
import hashlib
import importlib.util
import json
from pathlib import Path
import struct
import tempfile
import unittest
from zipfile import ZipFile, ZipInfo

spec = importlib.util.spec_from_file_location("stager", Path(__file__).with_name("stage-manager-manifests.py"))
stager = importlib.util.module_from_spec(spec)
spec.loader.exec_module(stager)


def synthetic_binary(target):
    os_name, arch = target.split("-")
    if os_name == "darwin":
        return struct.pack("<IIII", 0xFEEDFACF, {"amd64": 0x01000007, "arm64": 0x0100000C}[arch], 0, 2)
    data = bytearray(128)
    data[:2] = b"MZ"
    struct.pack_into("<I", data, 60, 64)
    data[64:68] = b"PE\0\0"
    struct.pack_into("<H", data, 68, {"amd64": 0x8664, "arm64": 0xAA64}[arch])
    struct.pack_into("<H", data, 86, 0x0002)
    struct.pack_into("<H", data, 88, 0x020B)
    return data


def fixture(directory, target, binary_target=None, extra=None, omit=None):
    stem = f"device-share-0.1.0-{target}"
    archive = directory / (stem + ".zip")
    with ZipFile(archive, "w") as z:
        def add(name, data, mode=0o100644):
            if name == omit:
                return
            entry = ZipInfo(stem + "/" + name)
            entry.create_system = 3
            entry.external_attr = mode << 16
            z.writestr(entry, data)
        suffix = ".exe" if target.startswith("windows-") else ""
        for cmd in stager.COMMANDS:
            add("bin/" + cmd + suffix, synthetic_binary(binary_target or target), 0o100755)
        for doc in ("LICENSE", "README.md", "SECURITY.md", "GO-MODULES.txt", "GO-TOOLCHAIN.txt"):
            add(doc, b"test")
        if target.startswith("darwin-"):
            add("dev.deviceshare.daemon.plist", b"test")
        else:
            add("user-startup.py", b"test")
            add("WINDOWS-STARTUP.md", b"test")
        if extra:
            add(extra, b"unexpected")
    digest = hashlib.sha256(archive.read_bytes()).hexdigest()
    archive.with_suffix(".zip.sha256").write_bytes(f"{digest}  {archive.name}\n".encode("ascii"))
    return digest


class ManifestsTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.hashes = {target: fixture(self.root, target) for target in stager.TARGETS}

    def test_manifest_exact_arch_hash_paths_and_no_install_hooks(self):
        out = self.root / "staged"
        stager.stage("0.1.0", "v0.1.0", self.root, out)
        scoop = json.loads((out / "device-share.json").read_text())
        self.assertEqual(scoop["bin"], ["bin/" + cmd + ".exe" for cmd in stager.COMMANDS])
        for label, target in (("64bit", "windows-amd64"), ("arm64", "windows-arm64")):
            arch = scoop["architecture"][label]
            self.assertEqual(arch["hash"], self.hashes[target])
            self.assertEqual(arch["extract_dir"], "device-share-0.1.0-" + target)
            self.assertEqual(arch["url"], f"{stager.REPOSITORY}/releases/download/v0.1.0/device-share-0.1.0-{target}.zip")
            self.assertEqual(set(arch), {"hash", "extract_dir", "url"})
        self.assertEqual(set(scoop), {"version", "description", "homepage", "license", "architecture", "bin", "notes"})
        cask = (out / "device-share.rb").read_text()
        for target in ("darwin-arm64", "darwin-amd64"):
            self.assertIn(self.hashes[target], cask)
        self.assertIn('depends_on :macos', cask)
        self.assertNotIn("\n  installer ", cask)
        self.assertNotIn("\n  service ", cask)
        self.assertNotIn("\n  uninstall ", cask)
        for cmd in stager.COMMANDS:
            self.assertIn(f'binary "device-share-#{{version}}-darwin-#{{arch}}/bin/{cmd}"', cask)
        with self.assertRaises(FileExistsError):
            stager.stage("0.1.0", "v0.1.0", self.root, out)

    def test_reject_checksum_wrong_arch_and_unexpected_entries(self):
        path = self.root / "device-share-0.1.0-windows-arm64.zip.sha256"
        path.write_text("bogus")
        for target, binary, extra in (("windows-arm64", "windows-amd64", None), ("darwin-arm64", "darwin-arm64", "../outside")):
            with self.assertRaises(ValueError):
                stager.stage("0.1.0", "v0.1.0", self.root, self.root / "output")
            self.assertFalse((self.root / "output").exists())
            fixture(self.root, "windows-arm64")
            fixture(self.root, target, binary_target=binary, extra=extra)
        # Isolate the unexpected traversal entry failure from the wrong-arch one.
        fixture(self.root, "windows-arm64")
        with self.assertRaises(ValueError):
            stager.stage("0.1.0", "v0.1.0", self.root, self.root / "output")
        self.assertFalse((self.root / "output").exists())

    def test_windows_startup_layout_is_exact_and_platform_specific(self):
        for target in ("windows-amd64", "windows-arm64"):
            for name in ("user-startup.py", "WINDOWS-STARTUP.md"):
                with self.subTest(target=target, missing=name):
                    fixture(self.root, target, omit=name)
                    with self.assertRaisesRegex(ValueError, "unexpected or missing ZIP entries"):
                        stager.validate_archive(self.root, "0.1.0", target)
            fixture(self.root, target, extra="unreviewed-startup.py")
            with self.assertRaises(ValueError):
                stager.validate_archive(self.root, "0.1.0", target)
        for target in ("darwin-amd64", "darwin-arm64"):
            fixture(self.root, target, extra="user-startup.py")
            with self.assertRaises(ValueError):
                stager.validate_archive(self.root, "0.1.0", target)

    def test_reject_interpolated_tag(self):
        with self.assertRaises(ValueError):
            stager.stage("0.1.0", '#{system("bad")}', self.root, self.root / "output")


if __name__ == "__main__":
    unittest.main()
