#!/usr/bin/env python3
"""Opt-in current-user Windows logon shortcut; never starts the daemon itself."""

import argparse
import base64
from dataclasses import asdict, dataclass
import json
import hashlib
import os
from pathlib import Path, PureWindowsPath
import re
import stat
import subprocess
import tempfile
import unicodedata
import uuid

SHORTCUT = "Device Share daemon (managed).lnk"
RECEIPT = ".device-share-startup-v1.json"
MARKER = "Device Share managed user startup v1 (loopback only)"
LISTEN = "127.0.0.1:47101"
MAX_SHORTCUT_BYTES = 64 << 10

# Fixed source code. Dynamic paths, arguments and descriptions arrive as JSON
# data, never as PowerShell source or interpolated commands. The resulting
# .lnk TargetPath is shared.exe itself, not PowerShell or a command shell.
SHORTCUT_SCRIPT = r"""
$ErrorActionPreference = 'Stop'
[Console]::InputEncoding = [System.Text.UTF8Encoding]::new($false)
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$data = [Console]::In.ReadToEnd() | ConvertFrom-Json
$shell = New-Object -ComObject WScript.Shell
if ($data.action -ne 'create') {
    throw 'Unknown shortcut action'
}
$link = $shell.CreateShortcut([string]$data.path)
$link.TargetPath = [string]$data.spec.target_path
$link.Arguments = [string]$data.spec.arguments
$link.WorkingDirectory = [string]$data.spec.working_directory
$link.Description = [string]$data.spec.description
$link.WindowStyle = [int]$data.spec.window_style
$link.Save()
$link = $shell.CreateShortcut([string]$data.path)
[ordered]@{
    target_path = [string]$link.TargetPath
    arguments = [string]$link.Arguments
    working_directory = [string]$link.WorkingDirectory
    description = [string]$link.Description
    window_style = [int]$link.WindowStyle
} | ConvertTo-Json -Compress
"""


@dataclass(frozen=True)
class ShortcutSpec:
    target_path: str
    arguments: str
    working_directory: str
    description: str = MARKER
    window_style: int = 7  # minimized conventional console, not hidden


def safe_windows_path(value):
    if not isinstance(value, str) or len(value) > 248 or not re.match(r"^[A-Za-z]:[\\/]", value):
        raise ValueError("choose an absolute ordinary local-drive Windows path")
    if any(unicodedata.category(c) in ("Cc", "Cf", "Cs") or c in '%"<>|*?' for c in value):
        raise ValueError("path contains an unsupported control or variable character")
    normalized = value.replace("/", "\\")
    raw_parts = normalized[3:].rstrip("\\").split("\\")
    if normalized != normalized[:3] and any(
            not part or part in (".", "..") or part.rstrip(" .") != part or ":" in part
            or re.fullmatch(r"(?:CON|PRN|AUX|NUL|COM[1-9]|LPT[1-9])", part.split(".", 1)[0], re.I)
            for part in raw_parts):
        raise ValueError("path contains an unsafe Windows component")
    path = PureWindowsPath(normalized)
    if not path.is_absolute() or not re.fullmatch(r"[A-Za-z]:", path.drive):
        raise ValueError("network and special device paths are not supported")
    return str(path)


def render_spec(daemon, state, name):
    target = safe_windows_path(daemon)
    state = safe_windows_path(state)
    target_path = PureWindowsPath(target)
    if target_path.name.casefold() != "shared.exe":
        raise ValueError("select the locally installed shared.exe daemon")
    if PureWindowsPath(state) == PureWindowsPath(PureWindowsPath(state).anchor):
        raise ValueError("choose a private state directory, not a drive root")
    if (not isinstance(name, str) or not name.strip() or len(name) > 100 or "%" in name
            or any(unicodedata.category(c) in ("Cc", "Cf", "Cs") for c in name)):
        raise ValueError("choose a bounded printable device name")
    # Windows CRT/Go command-line argument quoting. TargetPath is separate;
    # no command shell is involved in either registration or future launch.
    args = subprocess.list2cmdline(["--state=" + state, "--name=" + name, "--listen=" + LISTEN])
    return ShortcutSpec(target, args, str(target_path.parent))


def matches(actual, expected):
    if not isinstance(actual, dict) or set(actual) != set(asdict(expected)):
        return False
    if any(not isinstance(actual[key], str) for key in ("target_path", "arguments", "working_directory", "description")):
        return False
    return (actual["target_path"] == expected.target_path
            and actual["working_directory"] == expected.working_directory
            and actual["arguments"] == expected.arguments
            and actual["description"] == expected.description
            and type(actual["window_style"]) is int and actual["window_style"] == expected.window_style)


def ordinary(path, directory):
    info = path.lstat()
    reparse = bool(getattr(info, "st_file_attributes", 0) & 0x400)
    if path.is_symlink() or reparse or not (stat.S_ISDIR(info.st_mode) if directory else stat.S_ISREG(info.st_mode)):
        raise ValueError("refusing linked or non-ordinary startup path")
    return info


class LockedShortcut:
    """Windows handle binds inspection/deletion to one exact ordinary object."""

    def __init__(self, backend, path, deleting=False):
        self.backend, self.path, self.deleting = backend, path, deleting
        self.handle = None
        self.data = b""

    def __enter__(self):
        ct, wt, kernel = self.backend.ct, self.backend.wt, self.backend.kernel
        access = 0x80000000 | (0x00010000 if self.deleting else 0)  # GENERIC_READ | DELETE
        # FILE_SHARE_READ only: another process cannot write, rename, or
        # replace this object during inspection/deletion. OPEN_REPARSE_POINT
        # avoids dereferencing a shortcut-path reparse point.
        handle = kernel.CreateFileW(str(self.path), access, 1, None, 3, 0x00200000, None)
        if handle == ct.c_void_p(-1).value:
            error = ct.get_last_error()
            if error in (2, 3):
                raise FileNotFoundError("startup shortcut missing")
            raise ct.WinError(error)
        self.handle = handle
        try:
            attributes = (wt.DWORD * 2)()
            if not kernel.GetFileInformationByHandleEx(handle, 9, ct.byref(attributes), ct.sizeof(attributes)):
                raise ct.WinError(ct.get_last_error())
            if attributes[0] & (0x400 | 0x10):
                raise ValueError("refusing a linked or directory startup shortcut")
            size = ct.c_longlong()
            if not kernel.GetFileSizeEx(handle, ct.byref(size)):
                raise ct.WinError(ct.get_last_error())
            if not 0 < size.value <= MAX_SHORTCUT_BYTES:
                raise ValueError("startup shortcut exceeds expected size")
            buffer = ct.create_string_buffer(size.value)
            read = wt.DWORD()
            if not kernel.ReadFile(handle, buffer, size.value, ct.byref(read), None) or read.value != size.value:
                raise OSError("could not read the locked startup shortcut")
            self.data = buffer.raw
            return self
        except BaseException:
            kernel.CloseHandle(handle)
            self.handle = None
            raise

    def request_delete(self):
        if not self.deleting or self.handle is None:
            raise ValueError("shortcut deletion was not explicitly opened")
        ct, kernel = self.backend.ct, self.backend.kernel
        # FileDispositionInfo (class 4): remove the exact opened file on
        # close. No subsequent pathname-based unlink can delete a replacement.
        disposition = ct.c_ubyte(1)
        if not kernel.SetFileInformationByHandle(self.handle, 4, ct.byref(disposition), ct.sizeof(disposition)):
            raise ct.WinError(ct.get_last_error())

    def __exit__(self, *_):
        if self.handle is not None:
            self.backend.kernel.CloseHandle(self.handle)
            self.handle = None


class WindowsBackend:
    def __init__(self):
        if os.name != "nt":
            raise ValueError("native startup management is Windows-only; use render for inspection")
        import ctypes
        from ctypes import wintypes
        self.ct, self.wt = ctypes, wintypes
        self.kernel = ctypes.WinDLL("kernel32", use_last_error=True)
        self.shell32 = ctypes.WinDLL("shell32", use_last_error=True)
        self.ole32 = ctypes.WinDLL("ole32", use_last_error=True)
        ct, wt, kernel = self.ct, self.wt, self.kernel
        self.shell32.IsUserAnAdmin.argtypes = []
        self.shell32.IsUserAnAdmin.restype = wt.BOOL
        if self.shell32.IsUserAnAdmin():
            raise ValueError("run from an ordinary non-elevated Windows user session")
        kernel.GetDriveTypeW.argtypes = [wt.LPCWSTR]
        kernel.GetDriveTypeW.restype = wt.UINT
        kernel.GetSystemDirectoryW.argtypes = [wt.LPWSTR, wt.UINT]
        kernel.GetSystemDirectoryW.restype = wt.UINT
        kernel.CreateFileW.argtypes = [wt.LPCWSTR, wt.DWORD, wt.DWORD, ct.c_void_p, wt.DWORD, wt.DWORD, wt.HANDLE]
        kernel.CreateFileW.restype = wt.HANDLE
        kernel.GetFileInformationByHandleEx.argtypes = [wt.HANDLE, wt.DWORD, ct.c_void_p, wt.DWORD]
        kernel.GetFileInformationByHandleEx.restype = wt.BOOL
        kernel.GetFileSizeEx.argtypes = [wt.HANDLE, ct.POINTER(ct.c_longlong)]
        kernel.GetFileSizeEx.restype = wt.BOOL
        kernel.ReadFile.argtypes = [wt.HANDLE, ct.c_void_p, wt.DWORD, ct.POINTER(wt.DWORD), ct.c_void_p]
        kernel.ReadFile.restype = wt.BOOL
        kernel.SetFileInformationByHandle.argtypes = [wt.HANDLE, wt.DWORD, ct.c_void_p, wt.DWORD]
        kernel.SetFileInformationByHandle.restype = wt.BOOL
        kernel.CloseHandle.argtypes = [wt.HANDLE]
        kernel.CloseHandle.restype = wt.BOOL

    def _path(self, path, directory, allow_missing=False):
        path = Path(safe_windows_path(str(path)))
        if self.kernel.GetDriveTypeW(path.anchor) != 3:  # DRIVE_FIXED
            raise ValueError("startup helper requires a fixed local drive")
        for component in (*reversed(path.parents), path):
            try:
                ordinary(component, directory or component != path)
            except FileNotFoundError:
                if allow_missing:
                    return path
                raise
        return path

    def startup(self):
        ct, wt = self.ct, self.wt
        # FOLDERID_Startup (current user, never CommonStartup).
        class GUID(ct.Structure):
            _fields_ = [("data1", wt.DWORD), ("data2", wt.WORD), ("data3", wt.WORD), ("data4", ct.c_ubyte * 8)]
        folder = GUID.from_buffer_copy(uuid.UUID("b97d20bb-f46a-4c97-ba10-5e3608430854").bytes_le)
        fn = self.shell32.SHGetKnownFolderPath
        fn.argtypes = [ct.POINTER(GUID), wt.DWORD, wt.HANDLE, ct.POINTER(ct.c_void_p)]
        fn.restype = ct.c_long
        self.ole32.CoTaskMemFree.argtypes = [ct.c_void_p]
        self.ole32.CoTaskMemFree.restype = None
        result = ct.c_void_p()
        status = fn(ct.byref(folder), 0, None, ct.byref(result))
        try:
            if status != 0 or not result.value:
                raise OSError(f"current-user Startup folder unavailable (HRESULT 0x{status & 0xffffffff:08x})")
            path = Path(ct.wstring_at(result.value))
        finally:
            if result.value:
                self.ole32.CoTaskMemFree(result)
        return self._path(path, directory=True)

    def validate_install(self, spec, state):
        self._path(Path(spec.target_path), directory=False)
        self._path(Path(state), directory=True, allow_missing=True)

    def _powershell(self, action, path, spec=None):
        ct = self.ct
        buffer = ct.create_unicode_buffer(32768)
        length = self.kernel.GetSystemDirectoryW(buffer, len(buffer))
        if not 0 < length < len(buffer):
            raise OSError("Windows system directory unavailable")
        executable = Path(buffer.value) / "WindowsPowerShell" / "v1.0" / "powershell.exe"
        ordinary(executable, False)
        encoded = base64.b64encode(SHORTCUT_SCRIPT.encode("utf-16le")).decode("ascii")
        data = {"action": action, "path": str(path), "spec": asdict(spec) if spec else None}
        reply = subprocess.run(
            [str(executable), "-NoLogo", "-NoProfile", "-NonInteractive", "-EncodedCommand", encoded],
            input=json.dumps(data, ensure_ascii=True).encode("utf-8"),
            stdout=subprocess.PIPE, stderr=subprocess.PIPE, cwd=executable.parent,
            timeout=15, check=False, shell=False,
        )
        if reply.returncode != 0 or len(reply.stdout) > MAX_SHORTCUT_BYTES:
            raise RuntimeError("native shortcut operation failed; no startup service was run")
        return json.loads(reply.stdout.decode("utf-8-sig"))

    def create(self, path, spec):
        return self._powershell("create", path, spec)

    def locked(self, path, deleting=False):
        return LockedShortcut(self, path, deleting)

    def publish(self, staged, destination):
        # Atomic no-replace link. If the profile filesystem cannot support it
        # the helper fails closed rather than falling back to overwrite.
        os.link(staged, destination)


def receipt_bytes(spec, digest):
    return (json.dumps({"schema": 1, "shortcut": SHORTCUT, "sha256": digest, "spec": asdict(spec)},
                       sort_keys=True, ensure_ascii=True, separators=(",", ":")) + "\n").encode("ascii")


def receipt_digest(data, spec):
    try:
        receipt = json.loads(data)
        digest = receipt["sha256"]
        if not isinstance(digest, str) or not re.fullmatch(r"[0-9a-f]{64}", digest):
            raise ValueError("invalid digest")
        if receipt_bytes(spec, digest) != data:
            raise ValueError("wrong settings")
        return digest
    except (ValueError, KeyError, TypeError) as exc:
        raise ValueError("startup ownership receipt does not exactly match these managed settings") from exc


def expect_absent(path, error):
    try:
        path.lstat()
    except FileNotFoundError:
        return
    raise RuntimeError(error)


def install(backend, spec, state):
    backend.validate_install(spec, state)
    folder = backend.startup()
    initial = ordinary(folder, True)
    ordinary(folder.parent, True)
    destination = folder / SHORTCUT
    ownership = folder.parent / RECEIPT
    if os.path.lexists(destination) or os.path.lexists(ownership):
        raise FileExistsError("startup shortcut or ownership receipt exists; refusing overwrite")
    # Stage outside the live Startup folder. No provisional shortcut can be
    # launched by a simultaneous logon before publication.
    with tempfile.TemporaryDirectory(prefix=".device-share-startup-", dir=folder.parent) as temporary:
        staged = Path(temporary) / SHORTCUT
        if not matches(backend.create(staged, spec), spec):
            raise ValueError("native shortcut fields differ from the requested settings")
        info = ordinary(staged, False)
        if not 0 < info.st_size <= MAX_SHORTCUT_BYTES:
            raise ValueError("unexpected native shortcut size")
        with staged.open("rb") as stream:
            data = stream.read(MAX_SHORTCUT_BYTES + 1)
        if len(data) != info.st_size or not os.path.samestat(info, ordinary(staged, False)):
            raise ValueError("native shortcut changed during staging")
        expected_receipt = receipt_bytes(spec, hashlib.sha256(data).hexdigest())
        staged_receipt = Path(temporary) / RECEIPT
        with staged_receipt.open("xb") as stream:
            stream.write(expected_receipt)
        if not os.path.samestat(initial, ordinary(folder, True)):
            raise ValueError("Startup folder changed before publication")
        # Publish the inert receipt before the shortcut. A crash between the
        # two may leave an orphan receipt, never an unrecorded startup link.
        backend.publish(staged_receipt, ownership)
        try:
            backend.publish(staged, destination)
        except OSError as exc:
            # Keep the inert receipt after any uncertain publication attempt.
            # Removing it here could orphan a shortcut that was published
            # just before an interruption. Never delete a conflicting link.
            raise RuntimeError("shortcut publication not confirmed; inspect Startup and the retained ownership receipt") from exc
    return destination


def inspect_or_uninstall(backend, spec, uninstall):
    folder = backend.startup()
    ordinary(folder, True)
    ordinary(folder.parent, True)
    destination = folder / SHORTCUT
    ownership = folder.parent / RECEIPT
    try:
        with backend.locked(ownership, deleting=uninstall) as receipt:
            digest = receipt_digest(receipt.data, spec)
            try:
                with backend.locked(destination, deleting=uninstall) as locked:
                    # Only inspect bytes of the exact recorded shortcut.
                    # Never load a pre-existing user .lnk into WScript: a
                    # foreign link might try resolving an unrelated target.
                    if hashlib.sha256(locked.data).hexdigest() != digest:
                        raise ValueError("startup shortcut bytes differ from the recorded managed shortcut")
                    if uninstall:
                        locked.request_delete()
            except FileNotFoundError:
                if not uninstall:
                    raise ValueError("startup shortcut missing; exact ownership receipt remains") from None
                # An explicit uninstall can clear an exact orphan receipt,
                # after ensuring no replacement shortcut appeared.
            if uninstall:
                expect_absent(destination, "shortcut deletion not confirmed; inspect Startup before reinstalling")
                receipt.request_delete()
    except FileNotFoundError:
        if os.path.lexists(destination):
            raise ValueError("existing startup shortcut has no matching ownership receipt; refusing") from None
        raise
    if uninstall:
        expect_absent(ownership, "ownership receipt deletion not confirmed; inspect before reinstalling")
    return destination


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=("render", "status", "install", "uninstall"))
    parser.add_argument("--daemon", required=True, help="absolute local path to the verified installed shared.exe")
    parser.add_argument("--state", required=True, help="absolute private Windows state directory")
    parser.add_argument("--name", default="Device Share")
    args = parser.parse_args()
    try:
        spec = render_spec(args.daemon, args.state, args.name)
        if args.action == "render":
            print(json.dumps(asdict(spec), indent=2, ensure_ascii=True))
            return
        backend = WindowsBackend()
        if args.action == "install":
            install(backend, spec, args.state)
            print("Installed current-user startup shortcut for next logon. Daemon not started.")
        else:
            try:
                inspect_or_uninstall(backend, spec, args.action == "uninstall")
            except FileNotFoundError:
                if args.action == "status":
                    print("No managed startup shortcut installed.")
                    return
                raise
            if args.action == "status":
                print("Exact managed current-user startup shortcut present. Running daemon status is separate.")
            else:
                print("Removed startup shortcut. Running daemon and private state were not changed.")
    except (ValueError, OSError, RuntimeError, subprocess.SubprocessError) as exc:
        parser.error(str(exc))


if __name__ == "__main__":
    main()
