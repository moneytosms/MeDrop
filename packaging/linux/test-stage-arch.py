#!/usr/bin/env python3
"""Review-only PKGBUILD tests: synthetic tarballs and isolated packaging root."""
import hashlib
import importlib.util
import io
from pathlib import Path
import struct
import subprocess
import tarfile
import tempfile
import unittest

spec = importlib.util.spec_from_file_location("arch_stager", Path(__file__).with_name("stage-arch.py"))
stager = importlib.util.module_from_spec(spec)
spec.loader.exec_module(stager)
VERSION = "0.1.0-rc.1"


def fixture(directory, arch, wrong_arch=False, extra=False):
    stem = f"device-share-{VERSION}-linux-{arch}"
    archive = directory / (stem + ".tar.gz")
    kind, machine = 2, {"amd64": 62, "arm64": 183}[arch]
    if wrong_arch:
        machine = 183 if machine == 62 else 62
    payload = bytearray(32)
    payload[:6] = b"\x7fELF\x02\x01"
    struct.pack_into("<HH", payload, 16, kind, machine)
    with tarfile.open(archive, "w:gz") as package:
        def add(name, data=None, mode=0o644):
            info = tarfile.TarInfo(f"{stem}/{name}".rstrip("/"))
            info.mode = mode
            if data is None:
                info.type = tarfile.DIRTYPE
                package.addfile(info)
            else:
                info.size = len(data)
                package.addfile(info, io.BytesIO(data))
        add("", mode=0o755)
        add("bin", mode=0o755)
        for cmd in stager.COMMANDS:
            add("bin/" + cmd, payload, 0o755)
        for name in ("LICENSE", "README.md", "SECURITY.md", "GO-MODULES.txt", "GO-TOOLCHAIN.txt", "user-service.py"):
            add(name, b"fixture")
        add("device-share.service", b"ExecStart=%h/.local/bin/shared --listen=127.0.0.1:47101")
        if extra:
            add("../escape", b"unexpected")
    digest = hashlib.sha256(archive.read_bytes()).hexdigest()
    Path(str(archive) + ".sha256").write_text(f"{digest}  {archive.name}\n", encoding="ascii")
    return archive, digest


class ArchStagerTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.verified = {arch: fixture(self.root, arch) for arch in ("amd64", "arm64")}

    def test_staged_recipe_and_exact_isolated_package_contents(self):
        out = self.root / "recipe"
        stager.stage(VERSION, "v" + VERSION, self.root, out)
        recipe = out / "PKGBUILD"
        source = recipe.read_text()
        self.assertIn("pkgver=0.1.0_rc.1", source)
        self.assertIn("sha256sums_x86_64=('" + self.verified["amd64"][1] + "')", source)
        self.assertIn("sha256sums_aarch64=('" + self.verified["arm64"][1] + "')", source)
        self.assertNotIn("\ninstall=", source)
        self.assertIn("options=('!strip' '!debug')", source)
        subprocess.run(["bash", "-n", str(recipe)], check=True)
        for target, arch in (("x86_64", "amd64"), ("aarch64", "arm64")):
            srcdir, pkgdir = self.root / target / "src", self.root / target / "pkg"
            srcdir.mkdir(parents=True)
            pkgdir.mkdir()
            # Solely our known synthetic tarball, not untrusted input.
            with tarfile.open(self.verified[arch][0]) as archive:
                archive.extractall(srcdir, filter="data")
            subprocess.run(
                ["bash", "-eu", "-c", 'source "$1"; CARCH=$2; srcdir=$3; pkgdir=$4; package', "_",
                 str(recipe), target, str(srcdir), str(pkgdir)],
                check=True,
            )
            expected = {f"usr/bin/{cmd}" for cmd in stager.COMMANDS}
            expected |= {f"usr/share/doc/device-share-bin/{name}" for name in (
                "README.md", "SECURITY.md", "GO-MODULES.txt", "GO-TOOLCHAIN.txt", "user-service.py", "device-share.service.example")}
            expected.add("usr/share/licenses/device-share-bin/LICENSE")
            actual = {str(path.relative_to(pkgdir)) for path in pkgdir.rglob("*") if path.is_file()}
            self.assertEqual(actual, expected)
            self.assertIn("/usr/bin/shared --listen=127.0.0.1:47101",
                          (pkgdir / "usr/share/doc/device-share-bin/device-share.service.example").read_text())
        with self.assertRaises(FileExistsError):
            stager.stage(VERSION, "v" + VERSION, self.root, out)

    def test_reject_wrong_hash_arch_and_extra_path(self):
        Path(str(self.verified["amd64"][0]) + ".sha256").write_text("wrong")
        output = self.root / "recipe"
        with self.assertRaises(ValueError):
            stager.stage(VERSION, VERSION, self.root, output)
        fixture(self.root, "amd64", wrong_arch=True)
        with self.assertRaises(ValueError):
            stager.stage(VERSION, VERSION, self.root, output)
        fixture(self.root, "amd64", extra=True)
        with self.assertRaises(ValueError):
            stager.stage(VERSION, VERSION, self.root, output)
        self.assertFalse(output.exists())


if __name__ == "__main__":
    unittest.main()
