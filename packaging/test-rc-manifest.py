#!/usr/bin/env python3
"""Local RC manifest verification with synthetic artifact and source metadata."""
import hashlib
import importlib.util
import io
import json
from pathlib import Path
import subprocess
import tarfile
import tempfile
import unittest
from unittest import mock
from zipfile import ZipFile, ZipInfo

spec = importlib.util.spec_from_file_location("rc_manifest", Path(__file__).with_name("rc-manifest.py"))
rc = importlib.util.module_from_spec(spec)
spec.loader.exec_module(rc)
VERSION = "0.1.0-rc.1"


def zip_fixture(path, entries):
    with ZipFile(path, "w") as archive:
        for name, data, mode in entries:
            entry = ZipInfo(name)
            entry.create_system = 3
            entry.external_attr = mode << 16
            archive.writestr(entry, data)


def fixture_stage(path, version=VERSION):
    path.mkdir()
    name = f"device-share-{version}-windows-amd64"
    binary = path / f"{name}.zip"
    entries = [(f"{name}/bin/{cmd}.exe", b"synthetic executable", 0o100755) for cmd in rc.COMMANDS]
    entries += [(f"{name}/{doc}", b"synthetic metadata", 0o100644)
                for doc in ("LICENSE", "README.md", "SECURITY.md", "GO-MODULES.txt", "GO-TOOLCHAIN.txt", "user-startup.py", "WINDOWS-STARTUP.md")]
    zip_fixture(binary, entries)
    binary.with_suffix(".zip.sha256").write_bytes(
        f"{hashlib.sha256(binary.read_bytes()).hexdigest()}  {binary.name}\n".encode("ascii"))
    apk = path / f"device-share-android-{version}-debug.apk"
    zip_fixture(apk, [("AndroidManifest.xml", b"synthetic", 0o100644),
                      ("classes.dex", b"synthetic", 0o100644),
                      ("META-INF/CERT.RSA", b"synthetic public cert", 0o100644)])
    (path / f"device-share-desktop-{version}-windows-amd64.exe").write_bytes(b"MZsynthetic opaque executable")


def fixture_repo(root):
    root.mkdir()
    subprocess.run(["git", "init", "-q", root], check=True)
    files = {
        "go.mod": "module example.org/core\n\ngo 1.25\nrequire example.org/dependency v1.2.3\n",
        "go.sum": "",
        "apps/desktop/go.mod": "module example.org/desktop\n\ngo 1.25\n",
        "apps/desktop/go.sum": "",
        "apps/desktop/frontend/package.json": "{}",
        "apps/desktop/frontend/package-lock.json": json.dumps({
            "lockfileVersion": 3, "packages": {"": {}, "node_modules/synthetic": {
                "version": "1.2.3", "resolved": "https://registry.invalid/synthetic.tgz", "license": "MIT",
            }}}),
        "apps/desktop/frontend/public/licenses/README.md": "synthetic notice",
        "mobile/android/build.gradle.kts": 'plugins {\n    id("com.android.application") version "8.9.1" apply false\n}\n',
        "mobile/android/app/build.gradle.kts": (
            'android {\n compileSdk = 35\n minSdk = 26\n targetSdk = 35\n}\n'
            'dependencies {\n implementation("example:artifact:1.0")\n'
            ' implementation(platform("example:bom:1.0"))\n implementation(files("libs/bindings.aar"))\n}\n'),
        "mobile/android/settings.gradle.kts": 'rootProject.name = "Fixture"',
        "mobile/android/gradle.properties": "android.useAndroidX=true",
        "mobile/build-android.sh": "#!/bin/sh\n",
        ".github/workflows/android-check.yml": "env:\n  GO_MOBILE_REV: v0.1.0\n  NDK_REV: 27.2.12479018\n",
        ".github/workflows/check.yml": "name: fixture",
        ".github/workflows/rc-cli.yml": "name: fixture cli",
        ".github/workflows/rc-desktop.yml": "name: fixture desktop",
        "LICENSE": "synthetic license",
        "docs/DEPENDENCIES.md": "synthetic dependency notes",
    }
    for name, text in files.items():
        path = root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text)
    subprocess.run(["git", "-C", root, "add", "."], check=True)
    subprocess.run(["git", "-C", root, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid",
                    "commit", "-qm", "fixture metadata"], check=True)


class RCManifestTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.repo_temp = tempfile.TemporaryDirectory()
        cls.addClassCleanup(cls.repo_temp.cleanup)
        cls.source = Path(cls.repo_temp.name) / "source"
        fixture_repo(cls.source)

    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        self.stage = self.root / "stage"
        fixture_stage(self.stage)

    def test_exact_repeat_and_source_verification(self):
        self.assertEqual(rc.create(self.stage, VERSION, self.source), 3)
        self.assertEqual(rc.verify(self.stage, VERSION, self.source), 3)
        self.assertEqual(rc.verify(self.stage, VERSION), 3)
        second = self.root / "same-assets"
        fixture_stage(second)
        rc.create(second, VERSION, self.source)
        for name in (rc.MANIFEST, rc.SUMS):
            self.assertEqual((self.stage / name).read_bytes(), (second / name).read_bytes())
        manifest = json.loads((self.stage / rc.MANIFEST).read_bytes())
        by_role = {row["role"]: row for row in manifest["assets"]}
        self.assertEqual(by_role["cli"]["member_scan"], "exact_cli_layout")
        self.assertEqual(len(by_role["cli"]["embedded_build_inventory"]), 2)
        self.assertEqual(by_role["desktop"]["member_scan"], "opaque_container_requires_native_inspection")
        self.assertEqual(by_role["android"]["signature_status"], "not_checked")
        source = manifest["source_inventory"]
        self.assertEqual(source["go_modules"]["go.mod"]["requirements"][0]["Path"], "example.org/dependency")
        self.assertEqual(source["android_declarations"]["tracked_gradle_lock_files"], [])
        self.assertEqual(source["android_declarations"]["resolution_status"], "not_resolved_by_this_tool")
        self.assertTrue({".github/workflows/rc-cli.yml", ".github/workflows/rc-desktop.yml"} <= {row["path"] for row in source["metadata_files"]})
        self.assertNotIn("registry.invalid", (self.stage / rc.MANIFEST).read_text())
        self.assertNotIn(str(self.source), (self.stage / rc.MANIFEST).read_text())
        with self.assertRaises(ValueError):
            rc.create(self.stage, VERSION, self.source)

    def test_reject_unexpected_stage_files_before_hashing(self):
        unexpected = self.stage / ".env"
        unexpected.write_text("synthetic fixture; not read")
        with mock.patch.object(rc, "inspect_asset") as inspect:
            with self.assertRaises(ValueError):
                rc.create(self.stage, VERSION, self.source)
            inspect.assert_not_called()
        unexpected.unlink()
        (self.stage / "node_modules").mkdir()
        with self.assertRaises(ValueError):
            rc.scan_stage(self.stage, VERSION)
        (self.stage / "node_modules").rmdir()
        executable = self.stage / f"device-share-desktop-{VERSION}-windows-amd64.exe"
        executable.unlink()
        try:
            executable.symlink_to(self.root / "outside")
        except OSError:
            # Windows may require explicit developer mode to create symlinks.
            pass
        else:
            with self.assertRaises(ValueError):
                rc.scan_stage(self.stage, VERSION)
        self.assertFalse((self.stage / rc.MANIFEST).exists())

    def test_reject_archive_traversal_credential_link_and_parent_collision(self):
        desktop = self.stage / f"device-share-desktop-{VERSION}-linux-amd64.zip"
        cases = [
            [("../outside", b"x", 0o100644)],
            [("app/.env.production", b"x", 0o100644)],
            [("app/identity.key", b"x", 0o100644)],
            [("app/node_modules/hidden", b"x", 0o100644)],
            [("app/link", b"target", 0o120777)],
            [("app/CON.txt", b"x", 0o100644)],
            [("app/parent", b"x", 0o100644), ("app/parent/child", b"x", 0o100644)],
        ]
        for entries in cases:
            with self.subTest(entries=entries):
                zip_fixture(desktop, entries)
                with self.assertRaises(ValueError):
                    rc.scan_stage(self.stage, VERSION)
        desktop.unlink()
        desktop = self.stage / f"device-share-desktop-{VERSION}-linux-amd64.tar.gz"
        with tarfile.open(desktop, "w:gz") as archive:
            entry = tarfile.TarInfo("app/link")
            entry.type = tarfile.SYMTYPE
            entry.linkname = "../outside"
            archive.addfile(entry)
        with self.assertRaises(ValueError):
            rc.scan_stage(self.stage, VERSION)

    def test_revision_pinned_stage_and_exact_windows_cli_layout(self):
        commit = subprocess.check_output(["git", "-C", self.source, "rev-parse", "HEAD"], text=True).strip()
        version = "rc-" + commit
        stage = self.root / "revision-stage"
        fixture_stage(stage, version)
        self.assertEqual(rc.create(stage, version, self.source), 3)
        self.assertEqual(rc.verify(stage, version, self.source), 3)
        mismatched = "rc-" + ("1" * 40 if commit != "1" * 40 else "2" * 40)
        stage2 = self.root / "wrong-source"
        fixture_stage(stage2, mismatched)
        with self.assertRaisesRegex(ValueError, "match the source commit"):
            rc.create(stage2, mismatched, self.source)
        for invalid in ("rc-main", "rc-" + "a"*39, "rc-" + "a"*41):
            with self.assertRaises(ValueError):
                rc.checked_version(invalid)
        for target in ("windows-amd64", "windows-arm64"):
            stem = f"device-share-{version}-{target}"
            expected, _, _ = rc.cli_expected(stem + ".zip", "zip")
            for missing in ("user-startup.py", "WINDOWS-STARTUP.md"):
                path = self.root / (stem + ".zip")
                zip_fixture(path, [(name, b"fixture", 0o100644) for name in sorted(expected - {f"{stem}/{missing}"})])
                with self.assertRaisesRegex(ValueError, "missing CLI release archive member"):
                    rc.inspect_asset(path, ("cli", target, "zip"))
        stem = f"device-share-{version}-darwin-arm64"
        expected, _, _ = rc.cli_expected(stem + ".zip", "zip")
        path = self.root / (stem + ".zip")
        zip_fixture(path, [(name, b"fixture", 0o100644) for name in sorted(expected | {f"{stem}/user-startup.py"})])
        with self.assertRaisesRegex(ValueError, "unexpected member"):
            rc.inspect_asset(path, ("cli", "darwin-arm64", "zip"))

    def test_linux_tar_layout_and_debian_opaque_status(self):
        stem = f"device-share-{VERSION}-linux-arm64"
        archive_path = self.stage / (stem + ".tar.gz")
        files, dirs, _ = rc.cli_expected(archive_path.name, "tar.gz")
        with tarfile.open(archive_path, "w:gz") as archive:
            for name in sorted(dirs):
                member = tarfile.TarInfo(name)
                member.type = tarfile.DIRTYPE
                archive.addfile(member)
            for name in sorted(files):
                member = tarfile.TarInfo(name)
                data = b"synthetic fixture"
                member.size = len(data)
                archive.addfile(member, io.BytesIO(data))
        deb = self.stage / f"device-share_{VERSION.replace('-', '~', 1)}_arm64.deb"
        deb.write_bytes(b"!<arch>\nsynthetic opaque package")
        rows, _ = rc.scan_stage(self.stage, VERSION)
        by_name = {row["name"]: row for row in rows}
        self.assertEqual(by_name[archive_path.name]["member_scan"], "exact_cli_layout")
        self.assertEqual(len(by_name[archive_path.name]["embedded_build_inventory"]), 2)
        self.assertEqual(by_name[deb.name]["member_scan"], "opaque_container_requires_native_inspection")

    def test_asset_checksum_and_canonical_manifest_tampering(self):
        rc.create(self.stage, VERSION, self.source)
        executable = self.stage / f"device-share-desktop-{VERSION}-windows-amd64.exe"
        old = executable.read_bytes()
        executable.write_bytes(old + b"tamper")
        with self.assertRaises(ValueError):
            rc.verify(self.stage, VERSION)
        executable.write_bytes(old)
        sums = self.stage / rc.SUMS
        old_sums = sums.read_bytes()
        sums.write_bytes(old_sums + b"extra\n")
        with self.assertRaises(ValueError):
            rc.verify(self.stage, VERSION)
        sums.write_bytes(old_sums)
        manifest = self.stage / rc.MANIFEST
        old_manifest = manifest.read_bytes()
        manifest.write_bytes(old_manifest + b"\n")
        with self.assertRaises(ValueError):
            rc.verify(self.stage, VERSION)
        manifest.write_bytes(old_manifest)
        self.assertEqual(rc.verify(self.stage, VERSION), 3)

    def test_sidecar_and_dirty_source_rejected(self):
        sidecar = next(self.stage.glob("*.sha256"))
        sidecar.write_text("bad checksum\n")
        with self.assertRaises(ValueError):
            rc.create(self.stage, VERSION, self.source)
        another = self.root / "clean-assets"
        fixture_stage(another)
        dirty = self.source / "unexpected"
        try:
            dirty.write_text("untracked source")
            with self.assertRaises(ValueError):
                rc.create(another, VERSION, self.source)
            self.assertFalse((another / rc.MANIFEST).exists())
        finally:
            dirty.unlink()


if __name__ == "__main__":
    unittest.main()
