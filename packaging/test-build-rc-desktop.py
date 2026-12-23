#!/usr/bin/env python3
"""Synthetic native output and staging tests; no Wails build or launch."""
import hashlib
import importlib.util
import json
from pathlib import Path
import plistlib
import struct
import tempfile
import unittest
from unittest.mock import patch
from zipfile import ZipFile


def load(name, filename):
    spec = importlib.util.spec_from_file_location(name, Path(__file__).with_name(filename))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


rc = load("desktop_rc", "build-rc-desktop.py")
fixtures = load("cli_fixture", "test-build-rc-cli.py")


def bundle(directory, target):
    for name in rc.output_files(target):
        path = directory / name
        path.parent.mkdir(parents=True, exist_ok=True)
        if name.endswith(".plist"):
            path.write_bytes(plistlib.dumps({"CFBundleExecutable": "device-share-desktop", "CFBundlePackageType": "APPL", "CFBundleIconFile": "iconfile", "CFBundleName": "MeDrop", "CFBundleDisplayName": "MeDrop", "CFBundleIdentifier": "com.wails.Device Share"}))
        elif name.endswith(".icns"):
            path.write_bytes(b"icns\0\0\0\x08")
        else:
            path.write_bytes(fixtures.binary(target))
    return directory / rc.output_files(target)[0]


class DesktopStageTest(unittest.TestCase):
    def test_public_desktop_brand_preserves_legacy_identifiers(self):
        config = json.loads((rc.DESKTOP / "wails.json").read_text())
        self.assertEqual(config["name"], "MeDrop")
        self.assertEqual(config["info"]["productName"], "MeDrop")
        self.assertEqual(config["outputfilename"], "device-share-desktop")
        mark = rc.DESKTOP / "frontend/public/mark.svg"
        self.assertEqual(mark.read_bytes(), (rc.ROOT / "site/assets/mark.svg").read_bytes())
        png = (rc.DESKTOP / "build/appicon.png").read_bytes()
        self.assertEqual(png[:16], b"\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR")
        self.assertEqual(struct.unpack(">II", png[16:24]), (1024, 1024))
        for filename in ("Info.plist", "Info.dev.plist"):
            template = (rc.DESKTOP / "build/darwin" / filename).read_text()
            self.assertIn("<key>CFBundleDisplayName</key>", template)
            self.assertIn("<string>com.wails.Device Share</string>", template)
        manifest = (rc.DESKTOP / "build/windows/wails.exe.manifest").read_text()
        self.assertIn('name="com.wails.Device Share"', manifest)
        self.assertEqual(rc.output_files("darwin-arm64")[0], "MeDrop.app/Contents/MacOS/device-share-desktop")

    def test_legacy_or_unbranded_bundle_refused(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            bundle(root, "darwin-arm64")
            plist = root / "MeDrop.app/Contents/Info.plist"
            old = plistlib.loads(plist.read_bytes())
            old["CFBundleDisplayName"] = "Device Share"
            plist.write_bytes(plistlib.dumps(old))
            with self.assertRaisesRegex(ValueError, "metadata"):
                rc.inspect_bundle(root, "darwin-arm64")
            (root / "MeDrop.app").rename(root / "Device Share.app")
            with self.assertRaisesRegex(ValueError, "unexpected"):
                rc.inspect_bundle(root, "darwin-arm64")

    def test_exact_archive_checksum_all_native_layouts(self):
        for target in rc.cli.TARGETS:
            with tempfile.TemporaryDirectory() as tmp, self.subTest(target=target):
                root = Path(tmp)
                native, stage = root / "bin", root / "stage"
                native.mkdir()
                stage.mkdir()
                exe = bundle(native, target)
                self.assertEqual(rc.inspect_bundle(native, target), exe)
                archive = rc.stage_bundle(native, target, stage, "a"*40, "b"*40, {"wails": rc.WAILS})
                stem = archive.stem
                self.assertEqual(set(stage.iterdir()), {archive, archive.with_name(archive.name+".sha256"), stage / "SOURCE.json"})
                digest = hashlib.sha256(archive.read_bytes()).hexdigest()
                self.assertEqual(archive.with_name(archive.name+".sha256").read_bytes(), f"{digest}  {archive.name}\n".encode("ascii"))
                record = json.loads((stage / "SOURCE.json").read_text())
                self.assertEqual((record["commit"], record["tree"], record["sha256"], record["native_launch_tested"]), ("a"*40, "b"*40, digest, False))
                with ZipFile(archive) as package:
                    self.assertEqual(set(package.namelist()), {f"{stem}/{name}" for name in (*rc.output_files(target), "LICENSE", "SECURITY.md", "DESKTOP-README.md")})
                    self.assertEqual(package.read(f"{stem}/{rc.output_files(target)[0]}"), fixtures.binary(target))
                    self.assertTrue(package.getinfo(f"{stem}/{rc.output_files(target)[0]}").external_attr >> 16 & 0o100)

    def test_named_preview_companion_binaries_and_root(self):
        for target in ("linux-amd64", "darwin-amd64", "windows-amd64"):
            with tempfile.TemporaryDirectory() as tmp, self.subTest(target=target):
                root = Path(tmp)
                native, stage, companion = (root / name for name in ("native", "stage", "cli"))
                for dir in (native, stage, companion):
                    dir.mkdir()
                bundle(native, target)
                suffix = ".exe" if target.startswith("windows-") else ""
                for command in rc.cli.COMMANDS:
                    (companion / (command + suffix)).write_bytes(fixtures.binary(target))
                archive = rc.stage_bundle(native, target, stage, "a"*40, "b"*40, {}, "0.1.0-preview.2", companion)
                self.assertEqual(archive.name, f"device-share-desktop-0.1.0-preview.2-{target}.zip")
                with ZipFile(archive) as package:
                    for command in rc.cli.COMMANDS:
                        name = f"{archive.stem}/bin/{command}{suffix}"
                        self.assertEqual(package.read(name), fixtures.binary(target))
                        self.assertTrue(package.getinfo(name).external_attr >> 16 & 0o100)
                with self.assertRaisesRegex(ValueError, "requires matching"):
                    rc.stage_bundle(native, target, stage, "a"*40, "b"*40, {}, "0.1.0-preview.2")

    def test_preview_three_uses_branded_bundle_with_unchanged_companion_names(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            native, stage, companion = (root / name for name in ("native", "stage", "cli"))
            for directory in (native, stage, companion):
                directory.mkdir()
            target = "darwin-arm64"
            bundle(native, target)
            for command in rc.cli.COMMANDS:
                (companion / command).write_bytes(fixtures.binary(target))
            archive = rc.stage_bundle(native, target, stage, "a"*40, "b"*40, {}, "0.1.0-preview.3", companion)
            self.assertEqual(archive.name, "device-share-desktop-0.1.0-preview.3-darwin-arm64.zip")
            with ZipFile(archive) as package:
                self.assertIn(f"{archive.stem}/MeDrop.app/Contents/MacOS/device-share-desktop", package.namelist())
                for command in rc.cli.COMMANDS:
                    self.assertIn(f"{archive.stem}/bin/{command}", package.namelist())

    def test_extra_cache_or_key_refused(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            bundle(root, "darwin-arm64")
            (root / "MeDrop.app/Contents/Resources/private.key").write_text("not a key")
            with self.assertRaisesRegex(ValueError, "unexpected"):
                rc.inspect_bundle(root, "darwin-arm64")

    def test_invalid_bundle_info_and_architecture_refused(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            exe = bundle(root, "darwin-arm64")
            exe.write_bytes(fixtures.binary("darwin-amd64"))
            with self.assertRaisesRegex(ValueError, "architecture"):
                rc.inspect_bundle(root, "darwin-arm64")
            exe.write_bytes(fixtures.binary("darwin-arm64"))
            (root / "MeDrop.app/Contents/Info.plist").write_bytes(plistlib.dumps({"CFBundleExecutable": "wrong"}))
            with self.assertRaisesRegex(ValueError, "metadata"):
                rc.inspect_bundle(root, "darwin-arm64")

    def test_linux_companion_smoke_uses_native_binaries_and_is_fail_closed(self):
        exe, companion, cwd = Path("/native/desktop"), Path("/bundle/bin"), "/temporary"
        with patch.object(rc.subprocess, "check_output", return_value="resolved") as linkage, patch.object(rc.subprocess, "run") as run:
            rc.qualify_linux_companion(exe, companion, cwd)
            linkage.assert_called_once_with(["ldd", str(exe)], text=True)
            args, kwargs = run.call_args
            self.assertEqual(args[0], [rc.sys.executable, str(rc.ROOT / "tests/smoke.py"),
                                       "--native-sync", "--cli", str(companion / "share"),
                                       "--daemon", str(companion / "shared")])
            self.assertEqual(kwargs["env"]["DEVICE_SHARE_IDENTITY_BACKEND"], "file")
            self.assertEqual(kwargs["cwd"], cwd)
            self.assertTrue(kwargs["check"])
        with patch.object(rc.subprocess, "check_output", return_value="libmissing => not found"), patch.object(rc.subprocess, "run") as run:
            with self.assertRaisesRegex(ValueError, "unresolved"):
                rc.qualify_linux_companion(exe, companion, cwd)
            run.assert_not_called()

    def test_native_target_required_before_build(self):
        with patch.object(rc.cli, "source_tree", return_value="b"*40), patch.object(rc.cli, "target_host", return_value="linux-amd64"):
            with self.assertRaisesRegex(ValueError, "native"):
                rc.build("a"*40, "windows-amd64", Path("unused"))

    def test_refuses_existing_output_before_tools(self):
        with tempfile.TemporaryDirectory() as tmp, patch.object(rc.cli, "source_tree", return_value="b"*40), patch.object(rc.cli, "target_host", return_value="linux-amd64"):
            with self.assertRaisesRegex(ValueError, "new stage"):
                rc.build("a"*40, "linux-amd64", Path(tmp))


if __name__ == "__main__":
    unittest.main()
