#!/usr/bin/env python3
"""Synthetic archive and exact-source guard tests; no install or real build."""
import hashlib
import importlib.util
import io
from pathlib import Path
import struct
import tarfile
import tempfile
import unittest
from unittest.mock import patch
import zipfile

spec = importlib.util.spec_from_file_location("rc_cli", Path(__file__).with_name("build-rc-cli.py"))
rc = importlib.util.module_from_spec(spec)
spec.loader.exec_module(rc)


def binary(target):
    system, arch = target.split("-")
    data = bytearray(96)
    if system == "linux":
        data[:6] = b"\x7fELF\x02\x01"
        struct.pack_into("<HH", data, 16, 2, {"amd64": 62, "arm64": 183}[arch])
    elif system == "darwin":
        struct.pack_into("<IIII", data, 0, 0xFEEDFACF, {"amd64": 0x01000007, "arm64": 0x0100000C}[arch], 0, 2)
    else:
        data[:2] = b"MZ"
        struct.pack_into("<I", data, 60, 64)
        data[64:68] = b"PE\0\0"
        struct.pack_into("<H", data, 68, {"amd64": 0x8664, "arm64": 0xAA64}[arch])
        struct.pack_into("<HH", data, 86, 2, 0x20B)
    return bytes(data)


def fixture(directory, target, mutation=None, stem=None):
    stem = stem or f"device-share-rc-fixture-{target}"
    bins, expected = rc.archive_layout(stem, target)
    members = [(name, binary(target) if name in bins else b"document\n", 0o100755 if name in bins else 0o100644) for name in sorted(expected)]
    if mutation:
        mutation(members, bins, stem)
    if target.startswith("linux-"):
        path = directory / (stem + ".tar.gz")
        with tarfile.open(path, "w:gz") as archive:
            for folder in (stem, stem + "/bin"):
                info = tarfile.TarInfo(folder)
                info.type = tarfile.DIRTYPE
                archive.addfile(info)
            for name, data, mode in members:
                info = tarfile.TarInfo(name)
                info.size = len(data)
                info.mode = mode & 0o777
                if mode & 0o170000 == 0o120000:
                    info.type = tarfile.SYMTYPE
                archive.addfile(info, io.BytesIO(data))
    else:
        path = directory / (stem + ".zip")
        with zipfile.ZipFile(path, "w") as archive:
            for name, data, mode in members:
                info = zipfile.ZipInfo(name)
                info.create_system = 3
                info.external_attr = mode << 16
                archive.writestr(info, data)
    digest = hashlib.sha256(path.read_bytes()).hexdigest()
    path.with_name(path.name + ".sha256").write_bytes(f"{digest}  {path.name}\n".encode("ascii"))
    return path, stem, digest


class RCFixtureTests(unittest.TestCase):
    def test_exact_layout_all_targets_and_bounded_named_extraction(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            for target in rc.TARGETS:
                with self.subTest(target=target):
                    archive, stem, digest = fixture(root, target)
                    exe = root / (target + (".exe" if target.startswith("windows-") else ".bin"))
                    self.assertEqual(rc.check_archive(archive, stem, target, exe), digest)
                    self.assertEqual(exe.read_bytes(), binary(target))

    def test_checksum_tamper(self):
        with tempfile.TemporaryDirectory() as td:
            archive, stem, _ = fixture(Path(td), "linux-amd64")
            archive.with_name(archive.name + ".sha256").write_bytes(b"bad")
            with self.assertRaisesRegex(ValueError, "checksum"):
                rc.check_archive(archive, stem, "linux-amd64")

    def test_unsafe_unknown_members_and_links_rejected(self):
        for target in ("linux-arm64", "windows-amd64"):
            for mutation in (
                lambda entries, bins, stem: entries.append(("../escape", b"secret", 0o100644)),
                lambda entries, bins, stem: entries.append((f"{stem}/private.key", b"secret", 0o100644)),
                lambda entries, bins, stem: entries.__setitem__(0, (entries[0][0], b"target", 0o120777)),
                lambda entries, bins, stem: entries.pop(0),
            ):
                with tempfile.TemporaryDirectory() as td, self.assertRaises(ValueError):
                    archive, stem, _ = fixture(Path(td), target, mutation)
                    rc.check_archive(archive, stem, target)

    def test_merged_windows_startup_files_are_exact_and_required(self):
        for target in ("windows-amd64", "windows-arm64"):
            for name in ("user-startup.py", "WINDOWS-STARTUP.md"):
                def omit(entries, bins, stem):
                    entries[:] = [row for row in entries if row[0] != f"{stem}/{name}"]
                with tempfile.TemporaryDirectory() as td, self.assertRaises(ValueError):
                    archive, stem, _ = fixture(Path(td), target, omit)
                    rc.check_archive(archive, stem, target)
        for target in ("darwin-amd64", "darwin-arm64"):
            def extra(entries, bins, stem):
                entries.append((f"{stem}/user-startup.py", b"unexpected", 0o100644))
            with tempfile.TemporaryDirectory() as td, self.assertRaises(ValueError):
                archive, stem, _ = fixture(Path(td), target, extra)
                rc.check_archive(archive, stem, target)

    def test_wrong_arch_rejected_even_with_matching_sidecar(self):
        def mutate(entries, bins, stem):
            for i, (name, data, mode) in enumerate(entries):
                if name in bins:
                    entries[i] = (name, binary("darwin-amd64"), mode)
                    break
        with tempfile.TemporaryDirectory() as td:
            archive, stem, _ = fixture(Path(td), "darwin-arm64", mutate)
            with self.assertRaisesRegex(ValueError, "architecture"):
                rc.check_archive(archive, stem, "darwin-arm64")

    def test_source_exact_commit_and_clean_tree(self):
        sha, tree = "a" * 40, "b" * 40
        with patch.object(rc, "git", side_effect=[sha, "", tree]):
            self.assertEqual(rc.source_tree(sha), tree)
        with patch.object(rc, "git", return_value="c" * 40), self.assertRaises(ValueError):
            rc.source_tree(sha)
        with patch.object(rc, "git", side_effect=[sha, " ?? value"]), self.assertRaises(ValueError):
            rc.source_tree(sha)
        with self.assertRaises(ValueError):
            rc.source_tree("main")

    def test_refuses_existing_output_or_checkout_local_stage(self):
        with tempfile.TemporaryDirectory() as td, patch.object(rc, "source_tree", return_value="b" * 40):
            with self.assertRaisesRegex(ValueError, "new stage"):
                rc.build("a" * 40, "linux-amd64", Path(td))
            with self.assertRaisesRegex(ValueError, "new stage"):
                rc.build("a" * 40, "linux-amd64", rc.ROOT / "unused-rc-stage")


if __name__ == "__main__":
    unittest.main()
