#!/usr/bin/env python3
"""Offline tests for packaging/install.sh.

A local HTTP server plays the release. Fake uname, sysctl, ditto, mv,
pkg-config and ldconfig come first on PATH; HOME and the Applications folder
are temp folders with spaces in their names. Nothing touches the real home
folder or /Applications.
"""
import hashlib
import http.server
import io
import os
import shutil
import stat
import subprocess
import sys
import tarfile
import tempfile
import threading
import unittest
import zipfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent
INSTALLER = ROOT / "install.sh"
VERSION = "1.0.0"
NEXT = "2.0.0"
RELEASES = "/moneytosms/MeDrop/releases"
LATEST = f"{RELEASES}/latest/download"
PINNED = f"{RELEASES}/download/v{VERSION}"
TOOLS = ("share", "shared", "share-lan", "share-pair")
REAL_MV = shutil.which("mv") or "/bin/mv"
REAL_ID = shutil.which("id") or "/usr/bin/id"
# MEDROP_TEST_SHELL=dash runs the same suite under dash (default: this system's sh).
SHELL = os.environ.get("MEDROP_TEST_SHELL", "sh")

APPIMAGE = (
    b"#!/bin/sh\n"
    b'if [ "$1" = --appimage-extract ]; then\n'
    b"  mkdir -p squashfs-root && printf 'PNG' > squashfs-root/.DirIcon\n"
    b"  exit 0\n"
    b"fi\n"
    b"echo MeDrop\n"
)

FAKE_TOOLS = {
    "uname": '#!/bin/sh\ncase "$1" in\n  -s) echo "$TEST_UNAME_S" ;;\n  -m) echo "$TEST_UNAME_M" ;;\n  *) exit 1 ;;\nesac\n',
    "sysctl": '#!/bin/sh\n[ -n "$TEST_ARM64" ] || exit 1\necho "$TEST_ARM64"\n',
    "pkg-config": "#!/bin/sh\nexit 1\n",
    "ldconfig": '#!/bin/sh\n[ -n "$TEST_LDCONFIG" ] && echo "$TEST_LDCONFIG"\nexit 0\n',
    # Unpacks like `ditto -x -k archive destination` and keeps the executable bits.
    "ditto": (
        f"#!{sys.executable}\n"
        "import os, shutil, sys, zipfile\n"
        "args = sys.argv[1:]\n"
        'if args[:2] != ["-x", "-k"] or len(args) != 4:\n'
        '    sys.exit("ditto: unexpected arguments " + repr(args))\n'
        "with zipfile.ZipFile(args[2]) as z:\n"
        "    for info in z.infolist():\n"
        "        target = os.path.join(args[3], info.filename)\n"
        "        os.makedirs(os.path.dirname(target), exist_ok=True)\n"
        "        with z.open(info) as src, open(target, 'wb') as dst:\n"
        "            shutil.copyfileobj(src, dst)\n"
        "        os.chmod(target, (info.external_attr >> 16) & 0o777)\n"
    ),
    # Real mv, except that TEST_FAIL_APP_SWAP makes the move of the new app into place fail.
    "mv": (
        "#!/bin/sh\n"
        'first=$1\n'
        "for last; do :; done\n"
        'if [ -n "$TEST_FAIL_APP_SWAP" ]; then\n'
        '  case "$first" in\n'
        '    */.medrop-stage.*/MeDrop.app) case "$last" in */MeDrop.app) exit 1 ;; esac ;;\n'
        "  esac\n"
        "fi\n"
        f'exec "{REAL_MV}" "$@"\n'
    ),
    # TEST_UID stands in for the caller's uid (0 = root); anything else goes to the real id.
    "id": (
        "#!/bin/sh\n"
        'if [ "$1" = -u ] && [ -n "$TEST_UID" ]; then echo "$TEST_UID"; exit 0; fi\n'
        f'exec "{REAL_ID}" "$@"\n'
    ),
    # Only "pgrep -x MeDrop" answers, and only when TEST_RUNNING is set.
    "pgrep": '#!/bin/sh\n[ "$1" = -x ] && [ "$2" = MeDrop ] && [ -n "$TEST_RUNNING" ]\n',
}


def tool_script(name, version, runs=True):
    """A stand-in MeDrop share: prints its version as --json version does."""
    if not runs:
        return b"#!/bin/sh\nexit 1\n"
    text = (
        "#!/bin/sh\n"
        'if [ "$1" = --json ] && [ "$2" = version ]; then\n'
        f"  printf '%s\\n' '{{\"version\":\"{version}\"}}'\n"
        "  exit 0\n"
        "fi\n"
        f"echo '{name} {version}'\n"
    )
    return text.encode()


def zip_bytes(entries):
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w") as z:
        for name, data, mode in entries:
            info = zipfile.ZipInfo(name)
            info.create_system = 3
            info.external_attr = (0o100000 | mode) << 16
            z.writestr(info, data)
    return buf.getvalue()


def tar_bytes(entries):
    buf = io.BytesIO()
    with tarfile.open(fileobj=buf, mode="w:gz") as t:
        for name, data, mode in entries:
            info = tarfile.TarInfo(name)
            info.size = len(data)
            info.mode = mode
            t.addfile(info, io.BytesIO(data))
    return buf.getvalue()


def mac_app(version):
    entries = [
        ("MeDrop.app/Contents/MacOS/MeDrop", b"app", 0o755),
        ("MeDrop.app/Contents/Info.plist", b"<plist/>", 0o644),
    ]
    entries += [(f"MeDrop.app/Contents/Helpers/{t}", tool_script(t, version), 0o755) for t in TOOLS]
    return zip_bytes(entries)


def cli_tar(version, broken_share=False):
    return tar_bytes([(t, tool_script(t, version, runs=not (broken_share and t == "share")), 0o755)
                      for t in TOOLS])


def build_release(version):
    return {
        "MeDrop-mac-arm64.zip": mac_app(version),
        "MeDrop-mac-intel.zip": mac_app(version),
        "medrop-cli-mac-arm64.tar.gz": cli_tar(version),
        "medrop-cli-mac-x64.tar.gz": cli_tar(version),
        "medrop-cli-linux-x64.tar.gz": cli_tar(version),
        "medrop-cli-linux-arm64.tar.gz": cli_tar(version),
        "MeDrop-linux-x64.AppImage": APPIMAGE,
        "MeDrop-linux-arm64.AppImage": APPIMAGE,
    }


def sums_for(assets):
    return "".join(f"{hashlib.sha256(data).hexdigest()}  {name}\n" for name, data in assets.items())


class Server:
    """Serves release files by exact URL path; records every request."""

    def __init__(self):
        self.files = {}
        self.requests = []
        files, requests = self.files, self.requests

        class Handler(http.server.BaseHTTPRequestHandler):
            def do_GET(self):
                requests.append(self.path)
                body = files.get(self.path)
                if body is None:
                    self.send_error(404)
                    return
                self.send_response(200)
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

            def log_message(self, *args):
                pass

        self.httpd = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self.port = self.httpd.server_address[1]
        threading.Thread(target=self.httpd.serve_forever, daemon=True).start()

    def close(self):
        self.httpd.shutdown()
        self.httpd.server_close()


MAC_ARM = {"TEST_UNAME_S": "Darwin", "TEST_UNAME_M": "arm64", "TEST_ARM64": "1"}
MAC_INTEL = {"TEST_UNAME_S": "Darwin", "TEST_UNAME_M": "x86_64", "TEST_ARM64": "0"}
LINUX_X64 = {"TEST_UNAME_S": "Linux", "TEST_UNAME_M": "x86_64"}
LINUX_ARM = {"TEST_UNAME_S": "Linux", "TEST_UNAME_M": "aarch64"}

# label, extra env, args, release files expected in order, paths that must exist, paths that must not
# "APPS/..." is inside the Applications folder; anything else is inside HOME.
CASES = [
    ("mac arm64 app", MAC_ARM, [], ["MeDrop-mac-arm64.zip"],
     ["APPS/MeDrop.app/Contents/Helpers/share", ".local/bin/share"], []),
    ("mac intel app", MAC_INTEL, [], ["MeDrop-mac-intel.zip"],
     ["APPS/MeDrop.app/Contents/Helpers/share", ".local/bin/share"], []),
    ("mac under rosetta gets arm64", {**MAC_ARM, "TEST_UNAME_M": "x86_64"}, [], ["MeDrop-mac-arm64.zip"],
     ["APPS/MeDrop.app"], []),
    ("mac arm64 cli", MAC_ARM, ["--cli"], ["medrop-cli-mac-arm64.tar.gz"],
     [".local/bin/share", ".local/bin/shared", ".local/bin/share-lan", ".local/bin/share-pair"],
     ["APPS/MeDrop.app"]),
    ("mac intel cli", MAC_INTEL, ["--cli"], ["medrop-cli-mac-x64.tar.gz"],
     [".local/bin/share-pair"], ["APPS/MeDrop.app"]),
    ("linux x64 server", LINUX_X64, [], ["medrop-cli-linux-x64.tar.gz"],
     [".local/bin/share", ".local/bin/shared", ".local/bin/share-lan", ".local/bin/share-pair"],
     [".local/share/medrop/MeDrop.AppImage"]),
    ("linux arm64 server", LINUX_ARM, [], ["medrop-cli-linux-arm64.tar.gz"],
     [".local/bin/share"], [".local/share/medrop/MeDrop.AppImage"]),
    ("linux x64 desktop", {**LINUX_X64, "DISPLAY": ":0"}, [],
     ["MeDrop-linux-x64.AppImage", "medrop-cli-linux-x64.tar.gz"],
     [".local/share/medrop/MeDrop.AppImage", ".local/share/medrop/MeDrop.png",
      ".local/share/applications/medrop.desktop", ".local/bin/share"], []),
    ("linux arm64 desktop", {**LINUX_ARM, "WAYLAND_DISPLAY": "wayland-0"}, [],
     ["MeDrop-linux-arm64.AppImage", "medrop-cli-linux-arm64.tar.gz"],
     [".local/share/medrop/MeDrop.AppImage", ".local/bin/share"], []),
    ("linux desktop with --cli", {**LINUX_X64, "DISPLAY": ":0"}, ["--cli"],
     ["medrop-cli-linux-x64.tar.gz"], [".local/bin/share"], [".local/share/medrop/MeDrop.AppImage"]),
]


class InstallerTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.mkdtemp(prefix="medrop-installer-test-")
        self.addCleanup(shutil.rmtree, temp, True)
        self.root = Path(temp)
        self.home = self.root / "my home with spaces"
        self.apps = self.root / "Applications"
        self.bin = self.home / ".local" / "bin"
        self.data = self.home / ".local" / "share" / "medrop"

        self.tools = self.root / "tools"
        self.tools.mkdir()
        for name, body in FAKE_TOOLS.items():
            path = self.tools / name
            path.write_text(body)
            path.chmod(0o755)

        self.server = Server()
        self.addCleanup(self.server.close)
        self.assets = build_release(VERSION)
        self.publish(LATEST, self.assets)
        self.base_env = {
            "PATH": f"{self.tools}{os.pathsep}{os.environ['PATH']}",
            "MEDROP_BASE_URL": f"http://127.0.0.1:{self.server.port}",
            "TEST_UNAME_S": "Linux",
            "TEST_UNAME_M": "x86_64",
            "TEST_ARM64": "",
            "TEST_LDCONFIG": "libwebkit2gtk-4.1.so.0",
            "TEST_FAIL_APP_SWAP": "",
            "TEST_UID": "501",
            "TEST_RUNNING": "",
        }
        self.reset()
        self.addCleanup(self.restore_apps_mode)

    def restore_apps_mode(self):
        if self.apps.exists():
            self.apps.chmod(0o755)

    def reset(self):
        """Fresh HOME and Applications, no requests seen."""
        self.restore_apps_mode()
        for d in (self.home, self.apps):
            shutil.rmtree(d, ignore_errors=True)
        self.home.mkdir()
        self.apps.mkdir()
        self.server.requests.clear()

    def publish(self, path, assets, sums=None):
        for name, data in assets.items():
            self.server.files[f"{path}/{name}"] = data
        self.server.files[f"{path}/SHA256SUMS"] = (sums if sums is not None else sums_for(assets)).encode()

    def run_installer(self, *args, env=None, script=INSTALLER, umask=None):
        full = {"HOME": str(self.home), "MEDROP_APP_DIR": str(self.apps), **self.base_env, **(env or {})}
        cmd = [SHELL, str(script), *args]
        if umask is not None:  # set the caller's umask before the installer starts
            cmd = ["sh", "-c", f'umask {umask:03o}; exec "$0" "$@"', *cmd]
        return subprocess.run(cmd, env=full, capture_output=True, text=True,
                              stdin=subprocess.DEVNULL, timeout=120)

    def path(self, rel):
        return self.apps / rel[len("APPS/"):] if rel.startswith("APPS/") else self.home / rel

    def assert_nothing_installed(self):
        self.assertFalse((self.data / "installed").exists())
        self.assertFalse((self.bin / "share").exists() or (self.bin / "share").is_symlink())
        self.assertFalse((self.apps / "MeDrop.app").exists())
        self.assertFalse((self.home / ".local/share/applications/medrop.desktop").exists())
        self.assertFalse((self.data / "MeDrop.AppImage").exists())
        self.assertEqual(list(self.apps.iterdir()), [])

    def test_platform_matrix(self):
        for label, env, args, expected, present, absent in CASES:
            with self.subTest(label):
                self.reset()
                res = self.run_installer(*args, env=env)
                self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
                self.assertEqual(self.server.requests, [f"{LATEST}/SHA256SUMS"] + [f"{LATEST}/{n}" for n in expected])
                for rel in present:
                    self.assertTrue(self.path(rel).exists() or self.path(rel).is_symlink(), f"missing {rel}")
                for rel in absent:
                    self.assertFalse(self.path(rel).exists() or self.path(rel).is_symlink(), f"unexpected {rel}")
                self.assertEqual(list(self.data.glob(".install.*")), [])
                self.assertIn("Installing latest MeDrop", res.stdout)

    def test_mac_app_links_share_into_the_bundle(self):
        res = self.run_installer(env=MAC_ARM)
        self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
        link = self.bin / "share"
        self.assertEqual(os.readlink(link), str(self.apps / "MeDrop.app/Contents/Helpers/share"))
        self.assertIn("Done. Open MeDrop from Applications", res.stdout)
        run = subprocess.run([str(link), "--json", "version"], capture_output=True, text=True, timeout=30)
        self.assertEqual(run.stdout.strip(), f'{{"version":"{VERSION}"}}')

    def test_unsupported_system_or_cpu_stops_before_download(self):
        for env, text in (({"TEST_UNAME_S": "FreeBSD", "TEST_UNAME_M": "amd64"}, "unsupported system"),
                          ({"TEST_UNAME_S": "Linux", "TEST_UNAME_M": "i686"}, "unsupported CPU")):
            with self.subTest(text):
                self.reset()
                res = self.run_installer(env=env)
                self.assertEqual(res.returncode, 1)
                self.assertIn(text, res.stderr)
                self.assertEqual(self.server.requests, [])

    def test_bad_checksum_installs_nothing(self):
        cases = [
            ("linux desktop, AppImage hash wrong", {**LINUX_X64, "DISPLAY": ":0"}, "MeDrop-linux-x64.AppImage"),
            ("mac app, hash wrong", MAC_ARM, "MeDrop-mac-arm64.zip"),
            ("cli, hash wrong", LINUX_X64, "medrop-cli-linux-x64.tar.gz"),
        ]
        for label, env, bad in cases:
            with self.subTest(label):
                self.reset()
                sums = sums_for(self.assets).replace(hashlib.sha256(self.assets[bad]).hexdigest(), "0" * 64)
                self.publish(LATEST, self.assets, sums)
                res = self.run_installer(env=env)
                self.assertNotEqual(res.returncode, 0)
                self.assertIn("SHA-256 mismatch", res.stderr)
                self.assert_nothing_installed()
                self.assertFalse((self.bin / "shared").exists())
        self.publish(LATEST, self.assets)

    def test_missing_file_or_checksum_line_installs_nothing(self):
        with self.subTest("missing file"):
            self.reset()
            del self.server.files[f"{LATEST}/medrop-cli-linux-x64.tar.gz"]
            res = self.run_installer(env=LINUX_X64)
            self.assertNotEqual(res.returncode, 0)
            self.assertIn("cannot download medrop-cli-linux-x64.tar.gz", res.stderr)
            self.assert_nothing_installed()
            self.publish(LATEST, self.assets)
        with self.subTest("no checksum line"):
            self.reset()
            lines = sums_for(self.assets).splitlines(keepends=True)
            self.publish(LATEST, self.assets, "".join(l for l in lines if "medrop-cli-linux-x64" not in l))
            res = self.run_installer(env=LINUX_X64)
            self.assertNotEqual(res.returncode, 0)
            self.assertIn("no single valid line", res.stderr)
            self.assertFalse((self.bin / "share").exists())
            self.publish(LATEST, self.assets)

    def test_binary_that_does_not_run_installs_nothing(self):
        self.reset()
        self.publish(LATEST, {**self.assets, "medrop-cli-linux-x64.tar.gz": cli_tar(VERSION, broken_share=True)})
        res = self.run_installer(env=LINUX_X64)
        self.assertNotEqual(res.returncode, 0)
        self.assertIn("does not run", res.stderr)
        self.assertFalse((self.bin / "share").exists())
        self.publish(LATEST, self.assets)

    def test_cut_off_script_runs_nothing(self):
        text = INSTALLER.read_bytes()
        last_call = text.rindex(b'main "$@"')
        cut_dir = self.root / "cut"
        cut_dir.mkdir()
        for at in (len(text) // 4, len(text) // 2, (len(text) * 3) // 4, last_call + 3):
            with self.subTest(cut_at=at):
                self.reset()
                script = cut_dir / "install.sh"
                script.write_bytes(text[:at])
                res = self.run_installer(env=LINUX_X64, script=script)
                self.assertNotEqual(res.returncode, 0)
                self.assertEqual(self.server.requests, [])
                self.assertEqual(list(self.home.iterdir()), [])

    def test_update_replaces_old_version_and_keeps_user_files(self):
        self.assertEqual(self.run_installer(env=LINUX_X64).returncode, 0)
        settings = self.home / ".config" / "device-share" / "settings.json"
        settings.parent.mkdir(parents=True)
        settings.write_text('{"name": "kept"}')
        received = self.home / "Downloads" / "photo.txt"
        received.parent.mkdir()
        received.write_text("keep me")
        self.publish(LATEST, build_release(NEXT))
        res = self.run_installer(env=LINUX_X64)
        self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
        run = subprocess.run([str(self.bin / "share"), "--json", "version"], capture_output=True, text=True)
        self.assertEqual(run.stdout.strip(), f'{{"version":"{NEXT}"}}')
        self.assertEqual(settings.read_text(), '{"name": "kept"}')
        self.assertEqual(received.read_text(), "keep me")
        self.publish(LATEST, self.assets)

    def test_failing_swap_restores_old_app(self):
        self.assertEqual(self.run_installer(env=MAC_ARM).returncode, 0)
        self.publish(LATEST, build_release(NEXT))
        res = self.run_installer(env={**MAC_ARM, "TEST_FAIL_APP_SWAP": "1"})
        self.assertNotEqual(res.returncode, 0)
        self.assertIn("previous version is back", res.stderr)
        run = subprocess.run([str(self.apps / "MeDrop.app/Contents/Helpers/share"), "--json", "version"],
                             capture_output=True, text=True)
        self.assertEqual(run.stdout.strip(), f'{{"version":"{VERSION}"}}')
        self.assertEqual(list(self.apps.glob(".medrop-stage.*")), [])
        self.assertEqual(os.readlink(self.bin / "share"), str(self.apps / "MeDrop.app/Contents/Helpers/share"))
        self.publish(LATEST, self.assets)

    def test_foreign_share_is_kept_and_medrop_is_used(self):
        foreign = b"#!/bin/sh\necho some other tool\n"
        for label, env, args in (("cli", LINUX_X64, []), ("mac app", MAC_ARM, [])):
            with self.subTest(label):
                self.reset()
                self.bin.mkdir(parents=True)
                (self.bin / "share").write_bytes(foreign)
                (self.bin / "share").chmod(0o755)
                res = self.run_installer(*args, env=env)
                self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
                self.assertEqual((self.bin / "share").read_bytes(), foreign)
                self.assertIn("Kept", res.stdout)
                self.assertIn("medrop", res.stdout)
                run = subprocess.run([str(self.bin / "medrop"), "--json", "version"], capture_output=True, text=True)
                self.assertEqual(run.stdout.strip(), f'{{"version":"{VERSION}"}}')

    def test_runs_when_piped_from_curl(self):
        # curl | sh: the script arrives on stdin, so no child may read it.
        full = {"HOME": str(self.home), "MEDROP_APP_DIR": str(self.apps), **self.base_env, **LINUX_X64}
        res = subprocess.run([SHELL, "-s", "--", "--cli"], input=INSTALLER.read_bytes(), env=full,
                             capture_output=True, timeout=120)
        self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
        self.assertTrue((self.bin / "share").exists())
        self.assertIn(b"Done. Run: share tui", res.stdout)

    def test_path_hint_only_when_bin_is_not_on_path(self):
        res = self.run_installer(env=LINUX_X64)
        self.assertIn('export PATH="$HOME/.local/bin:$PATH"', res.stdout)
        res = self.run_installer(env={**LINUX_X64, "PATH": f"{self.bin}:{self.base_env['PATH']}"})
        self.assertNotIn("export PATH", res.stdout)

    def test_uninstall_linux_desktop_removes_only_what_was_installed(self):
        env = {**LINUX_X64, "DISPLAY": ":0"}
        self.assertEqual(self.run_installer(env=env).returncode, 0)
        other = self.bin / "other-tool"
        other.write_text("not ours")
        settings = self.home / ".config" / "device-share" / "settings.json"
        settings.parent.mkdir(parents=True)
        settings.write_text("{}")
        res = self.run_installer("--uninstall", env=env)
        self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
        for rel in (".local/share/medrop/MeDrop.AppImage", ".local/share/medrop/MeDrop.png",
                    ".local/share/applications/medrop.desktop", ".local/bin/share", ".local/bin/shared",
                    ".local/bin/share-lan", ".local/bin/share-pair"):
            self.assertFalse(self.path(rel).exists(), rel)
        self.assertFalse(self.data.exists())
        self.assertEqual(other.read_text(), "not ours")
        self.assertEqual(settings.read_text(), "{}")
        self.assertIn(str(self.home / ".config" / "device-share"), res.stdout)

    def test_uninstall_mac_app_removes_app_and_link(self):
        self.assertEqual(self.run_installer(env=MAC_ARM).returncode, 0)
        res = self.run_installer("--uninstall", env=MAC_ARM)
        self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
        self.assertFalse((self.apps / "MeDrop.app").exists())
        self.assertFalse((self.bin / "share").is_symlink())
        self.assertIn("Received files stay", res.stdout)

    def test_uninstall_without_record_removes_nothing(self):
        res = self.run_installer("--uninstall", env=LINUX_X64)
        self.assertEqual(res.returncode, 0)
        self.assertIn("Nothing to remove", res.stdout)

    def test_app_falls_back_to_home_applications_when_not_writable(self):
        if hasattr(os, "geteuid") and os.geteuid() == 0:
            self.skipTest("root ignores directory permissions")
        self.apps.chmod(0o555)
        res = self.run_installer(env=MAC_ARM)
        self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
        self.assertTrue((self.home / "Applications/MeDrop.app/Contents/Helpers/share").exists())
        self.assertFalse((self.apps / "MeDrop.app").exists())

    def test_pinned_version_uses_the_tagged_release(self):
        self.publish(PINNED, self.assets)
        res = self.run_installer(env={**LINUX_X64, "MEDROP_VERSION": VERSION})
        self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
        self.assertIn(f"Installing MeDrop {VERSION}", res.stdout)
        self.assertEqual(self.server.requests, [f"{PINNED}/SHA256SUMS", f"{PINNED}/medrop-cli-linux-x64.tar.gz"])

    def test_bad_override_values_are_refused(self):
        bad_urls = ["http://example.com", "https://127.0.0.1:8000", "http://127.0.0.1:", "http://127.0.0.1:8000/x",
                    "http://127.0.0.1.example.com:80"]
        for url in bad_urls:
            with self.subTest(url=url):
                res = self.run_installer(env={"MEDROP_BASE_URL": url})
                self.assertEqual(res.returncode, 1)
                self.assertIn("MEDROP_BASE_URL is only accepted", res.stderr)
        res = self.run_installer(env={"MEDROP_VERSION": "1.0.0/../x"})
        self.assertEqual(res.returncode, 1)
        self.assertEqual(self.server.requests, [])

    def test_webkit_missing_is_reported_and_install_still_succeeds(self):
        res = self.run_installer(env={**LINUX_X64, "DISPLAY": ":0", "TEST_LDCONFIG": ""})
        self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
        self.assertIn("WebKitGTK 4.1, which is missing", res.stdout)
        res = self.run_installer(env={**LINUX_X64, "DISPLAY": ":0"})
        self.assertNotIn("WebKitGTK", res.stdout)

    def test_root_is_allowed_but_sudo_from_a_user_is_refused(self):
        res = self.run_installer(env={"TEST_UID": "0", "SUDO_USER": "alice"})
        self.assertEqual(res.returncode, 1)
        self.assertIn("run it without sudo", res.stderr)
        self.assertEqual(self.server.requests, [])
        for env in ({"TEST_UID": "0"}, {"TEST_UID": "0", "SUDO_USER": "root"}):
            with self.subTest(env=env):
                self.reset()
                res = self.run_installer(env={**LINUX_X64, **env})
                self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
                self.assertTrue((self.bin / "share").exists())

    def test_uninstall_removes_linux_login_and_share_menu_entries_only(self):
        self.assertEqual(self.run_installer(env=LINUX_X64).returncode, 0)
        autostart = self.home / ".config" / "autostart"
        autostart.mkdir(parents=True)
        marked = "[Desktop Entry]\nComment=Device Share desktop opt-in autostart\n"
        (autostart / "device-share-desktop.desktop").write_text(marked)
        (autostart / "other.desktop").write_text(marked)  # right text, wrong name: not ours to touch
        linked = autostart / "medrop.desktop"
        target = self.home / "elsewhere.desktop"
        target.write_text(marked)
        linked.symlink_to(target)  # a link, even with the text: never removed
        data = self.home / ".local" / "share"
        (data / "nautilus" / "scripts").mkdir(parents=True)
        (data / "nautilus" / "scripts" / "Send with MeDrop").write_text(
            "#!/bin/sh\n# MeDrop user share menu v1\nexec medrop\n")
        (data / "applications").mkdir(parents=True)
        (data / "applications" / "medrop-share.desktop").write_text("# MeDrop user share menu v1\n")
        (data / "kio" / "servicemenus").mkdir(parents=True)
        (data / "kio" / "servicemenus" / "medrop-share.desktop").write_text("# someone else's menu\n")
        res = self.run_installer("--uninstall", env=LINUX_X64)
        self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
        self.assertFalse((autostart / "device-share-desktop.desktop").exists())
        self.assertFalse((data / "nautilus" / "scripts" / "Send with MeDrop").exists())
        self.assertFalse((data / "applications" / "medrop-share.desktop").exists())
        self.assertTrue((autostart / "other.desktop").exists())
        self.assertTrue(linked.is_symlink())
        self.assertTrue((data / "kio" / "servicemenus" / "medrop-share.desktop").exists())
        self.assertFalse((self.bin / "share").exists())

    def test_uninstall_removes_macos_login_item_and_quick_action_without_a_record(self):
        agents = self.home / "Library" / "LaunchAgents"
        agents.mkdir(parents=True)
        marked = "<!-- Device Share desktop opt-in autostart -->\n"
        (agents / "deviceshare.desktop.plist").write_text(marked)
        (agents / "dev.deviceshare.desktop.plist").write_text("<plist/>\n")
        services = self.home / "Library" / "Services"
        (services / "Other.workflow" / "Contents").mkdir(parents=True)
        (services / "Other.workflow" / "Contents" / "Info.plist").write_text("<plist/>\n")
        (services / "MeDrop.workflow" / "Contents").mkdir(parents=True)
        (services / "MeDrop.workflow" / "Contents" / "Info.plist").write_text(
            "<!-- MeDrop user share menu v1 -->\n")
        res = self.run_installer("--uninstall", env=MAC_ARM)
        self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
        self.assertNotIn("Nothing to remove", res.stdout)
        self.assertFalse((agents / "deviceshare.desktop.plist").exists())
        self.assertTrue((agents / "dev.deviceshare.desktop.plist").exists())
        self.assertFalse((services / "MeDrop.workflow").exists())
        self.assertTrue((services / "Other.workflow").exists())

    def test_update_says_to_restart_medrop_only_when_it_is_open(self):
        for label, env in (("mac", MAC_ARM), ("linux desktop", {**LINUX_X64, "DISPLAY": ":0"})):
            with self.subTest(label):
                self.reset()
                running = {**env, "TEST_RUNNING": "1"}
                first = self.run_installer(env=running)
                self.assertEqual(first.returncode, 0, first.stdout + first.stderr)
                self.assertNotIn("MeDrop is open", first.stdout)  # a first install replaces nothing
                self.publish(LATEST, build_release(NEXT))
                second = self.run_installer(env=running)
                self.assertEqual(second.returncode, 0, second.stdout + second.stderr)
                self.assertIn("MeDrop is open. Quit it and open it again to finish updating", second.stdout)
                closed = self.run_installer(env=env)
                self.assertNotIn("MeDrop is open", closed.stdout)
                self.publish(LATEST, self.assets)
        self.assertNotIn("pkill", INSTALLER.read_text())  # never stops a running MeDrop

    def test_installed_files_ignore_the_callers_umask(self):
        for mask in (0o077, 0o002):
            with self.subTest(umask=oct(mask)):
                self.reset()
                env = {**LINUX_X64, "DISPLAY": ":0", "TEST_LDCONFIG": "libwebkit2gtk-4.1.so.0"}
                res = self.run_installer(env=env, umask=mask)
                self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
                expected = {
                    self.bin / "share": 0o755,
                    self.data / "MeDrop.AppImage": 0o755,
                    self.home / ".local/share/applications/medrop.desktop": 0o644,
                }
                for path, mode in expected.items():
                    self.assertEqual(stat.S_IMODE(path.stat().st_mode), mode, str(path))

    def test_github_download_retries_with_resolve_ips(self):
        curl_dir = self.root / "curl-bin"
        curl_dir.mkdir()
        log = self.root / "curl.log"
        fake_curl = curl_dir / "curl"
        fake_curl.write_text(
            f"#!{sys.executable}\n"
            "import json, os, sys, urllib.parse, urllib.request\n"
            "args = sys.argv[1:]\n"
            "with open(os.environ['TEST_CURL_LOG'], 'a') as f:\n"
            "    f.write(json.dumps(args) + '\\n')\n"
            "out = args[args.index('--output') + 1]\n"
            "url = args[-1]\n"
            "if 'release-assets.githubusercontent.com:443:185.199.109.133' not in args:\n"
            "    sys.stderr.write('curl: (35) Recv failure\\n')\n"
            "    sys.exit(35)\n"
            "path = urllib.parse.urlsplit(url).path\n"
            "with urllib.request.urlopen(f'http://127.0.0.1:{os.environ[\"TEST_CURL_PORT\"]}{path}') as r:\n"
            "    with open(out, 'wb') as dst:\n"
            "        dst.write(r.read())\n"
        )
        fake_curl.chmod(0o755)
        env = {
            **LINUX_X64,
            "MEDROP_BASE_URL": "",
            "PATH": f"{curl_dir}{os.pathsep}{self.base_env['PATH']}",
            "TEST_CURL_LOG": str(log),
            "TEST_CURL_PORT": str(self.server.port),
        }
        res = self.run_installer(env=env)
        self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
        self.assertTrue((self.bin / "share").exists())
        import json
        calls = [json.loads(line) for line in log.read_text().splitlines()]
        # Each of SHA256SUMS and medrop-cli-linux-x64.tar.gz: plain, .108, then .109 succeeds.
        self.assertEqual(len(calls), 6)
        for i, name in ((0, "SHA256SUMS"), (3, "medrop-cli-linux-x64.tar.gz")):
            self.assertEqual(calls[i][-1], f"https://github.com{LATEST}/{name}")
            self.assertNotIn("--resolve", calls[i])
            self.assertIn("release-assets.githubusercontent.com:443:185.199.108.133", calls[i + 1])
            self.assertIn("release-assets.githubusercontent.com:443:185.199.109.133", calls[i + 2])
            for call in calls[i:i + 3]:
                self.assertIn("=https", call)
                self.assertIn("--proto", call)
                self.assertIn("--proto-redir", call)
                self.assertIn("--tlsv1.2", call)

    def test_shell_syntax(self):
        dash = shutil.which("dash")
        if dash:
            res = subprocess.run([dash, "-n", str(INSTALLER)], capture_output=True, text=True)
            self.assertEqual(res.returncode, 0, res.stderr)
        else:
            self.skipTest("dash not installed")
        res = subprocess.run(["sh", "-n", str(INSTALLER)], capture_output=True, text=True)
        self.assertEqual(res.returncode, 0, res.stderr)
        shellcheck = shutil.which("shellcheck")
        if shellcheck:
            res = subprocess.run([shellcheck, "-s", "sh", str(INSTALLER)], capture_output=True, text=True)
            self.assertEqual(res.returncode, 0, res.stdout + res.stderr)
        else:
            print("\nshellcheck not installed; skipped", file=sys.stderr)


if __name__ == "__main__":
    unittest.main(verbosity=2)
