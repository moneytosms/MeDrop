#!/usr/bin/env python3
"""Interactive local Android acceptance driver; only for a disposable AVD."""
import argparse
from contextlib import ExitStack, contextmanager
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import shlex
import struct
import subprocess
import tempfile
import time
import zlib
from urllib.parse import parse_qs, urlsplit

PACKAGE = "dev.deviceshare.android"
DOWNLOADS = "/sdcard/Download"
HOST_PEER = "Emulator Smoke Host"
ANDROID_PEER = "Emulator Smoke Guest"


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def output(*args):
    # Force a local ADB server and avoid environment-selected ADB transports.
    env = {key: val for key, val in os.environ.items()
           if key not in {"ADB_SERVER_SOCKET", "ANDROID_SERIAL", "ANDROID_ADB_SERVER_ADDRESS",
                          "ANDROID_ADB_SERVER_PORT"}}
    return subprocess.run(args, check=True, timeout=60, capture_output=True, env=env).stdout


def eventually(action, message, timeout=25):
    deadline = time.monotonic() + timeout
    while True:
        result = action()
        if result:
            return result
        require(time.monotonic() < deadline, message)
        time.sleep(0.15)


def fingerprint(value):
    pin = value.strip().lower()
    require(re.fullmatch(r"[0-9a-f]{64}", pin), "expected a full 64-hex fingerprint")
    return pin


def alias_for(address):
    host, port = address.rsplit(":", 1)
    require(host == "127.0.0.1" and 0 < int(port) < 65536,
            "isolated host listener must be on IPv4 loopback")
    return "10.0.2.2:" + port


def fixture_bytes(case):
    return bytes(range(256)) * (1024 + len(case)) + case.encode("ascii") + b"\x00\xff"


def digest(data):
    return hashlib.sha256(data).hexdigest()


def digest_file(path):
    result = hashlib.sha256()
    with path.open("rb") as source:
        for block in iter(lambda: source.read(1024 * 1024), b""):
            result.update(block)
    return result.hexdigest()


def require_equal(expected, observed):
    require(expected == observed, f"byte mismatch: expected SHA-256 {digest(expected)}, "
                                  f"observed SHA-256 {digest(observed)}")


def expected_item(items, name, sender, size):
    matches = [item for item in items if item.get("name") == name]
    require(len(matches) <= 1, f"duplicate receipt: {name}")
    if not matches:
        return None
    item = matches[0]
    require(item.get("kind") == "file" and item.get("sender") == sender and
            item.get("size") == size, f"unexpected file metadata for {name}")
    return item


def require_no_submission(before, after, host_inbox):
    # Persisted production metadata: catches queued, cancelled and completed jobs,
    # not just whether a packet happened to arrive within an arbitrary time window.
    require(len(before) == len(after) == 0 and len(host_inbox) == 0,
            "a picker cancellation or share-sheet prefill submitted a transfer")


@contextmanager
def host_daemon(binary, state):
    with subprocess.Popen([binary, "--state", str(state), "--listen", "127.0.0.1:0",
                           "--name", HOST_PEER], stdout=subprocess.DEVNULL) as daemon:
        try:
            eventually(lambda: daemon.poll() is not None or
                       all((state / path).is_file() for path in ("control.token", "control.addr")),
                       "host daemon did not start")
            require(daemon.poll() is None, "host daemon exited before readiness")
            yield
        finally:
            if daemon.poll() is None:
                daemon.terminate()
                try:
                    daemon.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    daemon.kill()
                    daemon.wait(timeout=5)


def step(text):
    input("\n" + text + "\nPress Enter when done (Ctrl-C aborts): ")


PRIVATE_PIN = "a" * 64


def private_fixture(directory, now):
    card, png = directory / "private.txt", directory / "private.png"
    require(not card.is_symlink() and not png.is_symlink() and
            card.is_file() and 1 <= card.stat().st_size <= 1025 and png.is_file() and
            8 <= png.stat().st_size <= 4 * 1024 * 1024, "invalid synthetic private QR fixture")
    with png.open("rb") as source:
        require(source.read(8) == b"\x89PNG\r\n\x1a\n", "invalid synthetic private QR PNG")
    try:
        uri = urlsplit(card.read_text(encoding="ascii").strip())
        fields = parse_qs(uri.query, strict_parsing=True, max_num_fields=7)
    except (UnicodeError, ValueError):
        # Don't expose the raw card through parse diagnostics.
        raise RuntimeError("invalid synthetic private QR fixture") from None
    expiry = fields.pop("exp", [""])
    expected = {"v": ["3"], "name": ["Synthetic private QR"], "addr": ["192.168.1.22:9876"],
                "claim_addr": ["192.168.1.22:9877"], "sha256": [PRIVATE_PIN],
                "code": ["ABCDE-FG234"]}
    require(uri.scheme == "deviceshare" and uri.netloc == "pair" and not uri.path and not uri.fragment
            and fields == expected, "not the repository synthetic v3 fixture")
    require(len(expiry) == 1 and re.fullmatch(r"[0-9]{1,12}", expiry[0]), "invalid synthetic QR expiry")
    end = int(expiry[0])
    require(now < end <= now + 90, "synthetic QR fixture expired or was not freshly generated")
    return png, end


def private_metadata(record):
    return record.get("Peers") or {}, record.get("Queue") or [], record.get("Inbox") or []


def confirm_private_ui(answer, instruction):
    # Operator observation only. Android UI dumps capture the card text.
    require(input(f"\n{instruction}\nType {answer} only if observed: ").strip() == answer,
            "operator did not confirm the expected private QR screen")


def private_qr_stage(adb, android_meta, cleanup, root, prefix, generator):
    baseline = private_metadata(android_meta())
    require(baseline == ({}, [], []), "private QR stage needs empty synthetic Android state")
    remote_png = f"{DOWNLOADS}/{prefix}-private.png"

    def unchanged():
        require(private_metadata(android_meta()) == baseline,
                "private QR action changed peers, queue or inbox")

    adb("shell", "test", "!", "-e", remote_png)
    confirm_private_ui("BACK", "Open Pair a device, tap Choose private QR PNG, then Back without selecting. "
                       "Confirm you returned to manual pairing with no private draft.")
    unchanged()

    fixture_dir = root / "private-qr"
    fixture_dir.mkdir()
    output(str(generator.resolve()), str(fixture_dir.resolve()))
    png, deadline = private_fixture(fixture_dir, time.time())
    cleanup.callback(adb, "shell", "rm", "-f", "--", remote_png)
    adb("push", str(png), remote_png)
    confirm_private_ui("DRAFT", f"Choose {Path(remote_png).name} using Choose private QR PNG. "
                       "Confirm the notice 'Private card read locally. Select Inspect to review it.' "
                       "and that Connect is not shown. Do not open a listener.")
    require(time.time() < deadline, "synthetic private QR expired before inspection")
    unchanged()

    confirm_private_ui("INSPECTED", "Tap Inspect card without connecting. Confirm the unverified "
                       "Synthetic private QR name, 64 lowercase a characters as its fingerprint, "
                       "and Connect using this private card. Do not tap Connect.")
    require(time.time() < deadline, "synthetic private QR expired before review")
    unchanged()

    confirm_private_ui("CLEARED", "Tap Cancel private pairing. Confirm the empty Private pairing card "
                       "input, 'Private pairing cancelled.' notice, and that Connect is no longer shown.")
    unchanged()
    step("Return to manual pairing. The file-transfer smoke will continue.")
    print("PASS: operator-confirmed native PNG draft, inspection and cancel; no peer/queue/inbox changes")


def clipboard_png_fixture():
    def chunk(kind, data):
        return (struct.pack(">I", len(data)) + kind + data +
                struct.pack(">I", zlib.crc32(kind + data)))

    return (b"\x89PNG\r\n\x1a\n" +
            chunk(b"IHDR", struct.pack(">IIBBBBB", 1, 1, 8, 6, 0, 0, 0)) +
            chunk(b"IDAT", zlib.compress(b"\x00\x1d\x69\xc2\xff")) +
            chunk(b"IEND", b""))


def clipboard_png_stage(adb, cli, android_meta, cleanup, root, prefix):
    require(re.fullmatch(r"ds-smoke-[0-9a-f]{12}", prefix), "invalid synthetic fixture prefix")
    stem = f"{prefix}-clipboard"
    name = f"{stem}.png"
    remote = f"{DOWNLOADS}/{name}"
    baseline = private_metadata(android_meta())
    require(not baseline[1] and not baseline[2] and not cli("inbox"),
            "PNG smoke needs empty synthetic queues and inboxes")
    payload = clipboard_png_fixture()
    fixture = root / name
    fixture.write_bytes(payload)
    sentinel = b"Device Share disposable SAF sentinel\n"
    sentinel_file = root / f"{stem}-sentinel"
    sentinel_file.write_bytes(sentinel)
    pulled = root / f"{stem}-readback"
    matching = re.compile(rf"{re.escape(stem)}(?: ?\([1-9][0-9]*\))?\.png")

    def downloads():
        return {entry for entry in adb("shell", "ls", "-1", DOWNLOADS).decode().splitlines()
                if entry.startswith(stem)}

    def confirm(answer, instruction):
        require(input(f"\n{instruction}\nType {answer} only if observed: ").strip() == answer,
                "operator did not confirm the expected Android clipboard PNG action")

    def unchanged(expected):
        require(downloads() == expected, "PNG smoke found unexpected Downloads files")
        require(private_metadata(android_meta()) == baseline and not cli("inbox"),
                "clipboard PNG action changed peers, queue or inbox")

    def preview(expected):
        confirm("READY", f"Select the trusted {HOST_PEER!r} tile and open One-time clipboard sharing. "
                "Leave the screen ready to preview, but do not tap yet.")
        cli("clip", "offer-png", ANDROID_PEER, str(fixture))
        confirm("PREVIEW", "Within 60 seconds tap Preview offered PNG or text, and confirm "
                f"'Verified PNG · 1 × 1 · {len(payload)} bytes' and "
                "'Offer received. Nothing was copied or saved.' Do not tap Save PNG… yet.")
        unchanged(expected)

    unchanged(set())
    cleanup.callback(adb, "shell", "rm", "-f", "--", remote)
    preview(set())
    confirm("CANCELLED", "Tap Save PNG…, then Back without creating a document. "
            "Verify the clipboard panel returns without a saved notice.")
    unchanged(set())
    print("PASS: Android PNG preview and cancelled picker created no synthetic export")

    adb("push", str(sentinel_file), remote)
    preview({name})
    confirm("SAVED", f"Tap Save PNG… and select local Downloads. Enter {name} exactly. "
            "Use the system picker’s distinct-name behavior only. If it asks to replace "
            "the existing file, do not approve replacement. Confirm 'Saved verified PNG.' "
            "and a distinct numbered copy in Downloads.")
    observed = downloads()
    require(name in observed and len(observed) == 2,
            "expected the original sentinel and exactly one new PNG")
    new_name = next(iter(observed - {name}))
    require(matching.fullmatch(new_name), "unexpected name for the new Downloads document")
    new_remote = f"{DOWNLOADS}/{new_name}"
    cleanup.callback(adb, "shell", "rm", "-f", "--", shlex.quote(new_remote))
    adb("pull", remote, str(pulled))
    require_equal(sentinel, pulled.read_bytes())
    adb("pull", new_remote, str(pulled))
    require_equal(payload, pulled.read_bytes())
    unchanged(observed)
    print(f"PASS: Android explicit SAF PNG export matches SHA-256 {digest(payload)}; same-name sentinel unchanged")


def accepted(args):
    require(re.fullmatch(r"emulator-[0-9]+", args.serial), "only local emulator-N serials are allowed")
    require(args.apk.is_file() and args.apk.suffix == ".apk", "select an existing debug APK")
    apk_sha = digest_file(args.apk)
    require(apk_sha == fingerprint(args.sha256), "APK does not match expected SHA-256")
    require(all(path.is_file() and os.access(path, os.X_OK) for path in (args.daemon, args.cli)),
            "provide executable daemon and CLI binaries")

    clipboard_png = getattr(args, "clipboard_png", False)
    qr_generator = getattr(args, "private_qr_generator", None)
    if qr_generator is not None:
        require(qr_generator.is_file() and os.access(qr_generator, os.X_OK),
                "provide an executable repository private QR fixture generator")

    def adb(*parts):
        return output(args.adb, "-H", "127.0.0.1", "-P", "5037", "-s", args.serial, *parts)

    require(adb("get-state").strip() == b"device", "local AVD is not connected")
    avd = adb("emu", "avd", "name").decode().splitlines()
    require(len(avd) == 2 and avd == [args.avd, "OK"], "AVD name does not exactly match")
    require(adb("shell", "getprop", "ro.kernel.qemu").strip() == b"1", "not an Android emulator")
    require(adb("shell", "getprop", "sys.boot_completed").strip() == b"1", "wait for boot")
    # Require fresh app data and refuse to overwrite a pre-existing installation.
    packages = adb("shell", "pm", "list", "packages", PACKAGE).decode().splitlines()
    require("package:" + PACKAGE not in packages, "package already installed; use a fresh disposable AVD")
    require(input(f"Type the disposable AVD name ({args.avd}) to install SHA-256 {apk_sha}: ")
            == args.avd, "installation not authorized")
    print(f"APK SHA-256: {apk_sha}; AVD: {args.avd}; serial: {args.serial}; "
          f"SDK: {adb('shell', 'getprop', 'ro.build.version.sdk').decode().strip()}; "
          f"page size: {adb('shell', 'getconf', 'PAGE_SIZE').decode().strip()}")
    prefix = f"ds-smoke-{secrets.token_hex(6)}"

    with tempfile.TemporaryDirectory(prefix="device-share-android-smoke-") as temp, ExitStack() as cleanup:
        root = Path(temp)
        state = root / "host"
        cleanup.enter_context(host_daemon(str(args.daemon.resolve()), state))

        def cli(*parts):
            return json.loads(output(str(args.cli.resolve()), "--state", str(state), *parts))

        def android_meta():
            # Read-only access to synthetic debug app data; do not copy keys/tokens.
            raw = adb("exec-out", "run-as", PACKAGE, "head", "-c", "262145",
                      "files/engine/metadata.json")
            require(len(raw) <= 262144, "unexpectedly large synthetic Android metadata")
            record = json.loads(raw)
            require(isinstance(record, dict), "invalid synthetic Android metadata")
            return record

        local = cli("status")
        host_endpoint = alias_for(local["address"])
        host_pin = fingerprint(local["fingerprint"])
        guest_port = 49152 + secrets.randbelow(16384)
        guest_addr = f"127.0.0.1:{guest_port}"
        require(b"Success" in adb("install", str(args.apk.resolve())), "APK install did not succeed")
        # Keep the installed app/test state for local inspection after execution.
        # Do not uninstall, reset or force-stop a user-selected Android device.
        launched = adb("shell", "am", "start", "-W", "-n", PACKAGE + "/.MainActivity")
        require(b"Status: ok" in launched, "launch did not succeed")
        adb("shell", "pidof", PACKAGE)
        adb("shell", "run-as", PACKAGE, "id")  # Fail early if not a debuggable build.

        remote = {case: f"{DOWNLOADS}/{prefix}-{case}.bin"
                  for case in ("picker", "sharesheet", "export")}
        export_path = remote["export"]
        for name in remote.values():
            adb("shell", "test", "!", "-e", name)
            cleanup.callback(adb, "shell", "rm", "-f", "--", name)
        for case in ("picker", "sharesheet", "export"):
            fixture = root / Path(remote[case]).name
            fixture.write_bytes(fixture_bytes(case))
            if case != "export":
                adb("push", str(fixture), remote[case])

        step(f"In Connection settings set This device’s name to {ANDROID_PEER!r}, "
             f"Listen address to {guest_addr}, and tap Start sharing. Keep notifications off. "
             "Check that Sharing is on and the shown listen address matches.")
        guest_pin = fingerprint(input("Copy the guest fingerprint shown locally in Connection settings: "))
        require(guest_pin != host_pin, "guest and host must have separate identities")
        if qr_generator is not None:
            private_qr_stage(adb, android_meta, cleanup, root, prefix, qr_generator)
        # The peer socket is guest loopback; forward only this port on the selected
        # emulator through the local adb server, never a public listener or VPN.
        forwarded = adb("forward", "--no-rebind", "tcp:0", f"tcp:{guest_port}").decode().strip()
        require(re.fullmatch(r"[0-9]{1,5}", forwarded) and 0 < int(forwarded) < 65536,
                "could not allocate a host-local ADB forward")
        cleanup.callback(adb, "forward", "--remove", f"tcp:{forwarded}")
        cli("pair", ANDROID_PEER, f"127.0.0.1:{forwarded}", guest_pin)
        step(f"On Android, pair manually: name {HOST_PEER!r}, host {host_endpoint}, "
             f"and verified full fingerprint {host_pin}. Compare all digits, leave Files "
             "allowed, " + ("enable Clipboard, " if clipboard_png else "") +
             "explicitly confirm the comparison, then Trust verified peer. Check "
             "the host tile appears and no destination has been selected yet.")
        baseline = android_meta()
        peer = baseline.get("Peers", {}).get(HOST_PEER, {})
        require(peer.get("fingerprint") == host_pin and peer.get("address") == host_endpoint,
                "Android did not persist the expected verified peer and route")
        require(peer.get("permissions", {}).get("files") is True, "enable Files permission")
        require(not baseline.get("Inbox"), "start with a fresh Android inbox")
        if clipboard_png:
            require(peer.get("permissions", {}).get("clipboard") is True, "enable Clipboard permission")
            clipboard_png_stage(adb, cli, android_meta, cleanup, root, prefix)
        step("Select the host tile. Tap Choose files to open the Android document picker, then "
             "Back without selecting. Verify no document count appears and Queue transfer "
             "is still disabled.")
        require_no_submission(baseline.get("Queue") or [], android_meta().get("Queue") or [],
                              cli("inbox") or [])
        print("PASS: cancelling the document picker created no persisted queue entry or receipt")

        def verify_delivery(case):
            payload = fixture_bytes(case)
            name = Path(remote[case]).name
            item = eventually(lambda: expected_item(cli("inbox") or [], name, ANDROID_PEER,
                                                    len(payload)), f"host never received {case}")
            stored = (state / item["path"]).resolve()
            require(stored.is_relative_to(state / "inbox"), "unexpected inbox path")
            require_equal(payload, stored.read_bytes())
            print(f"PASS: {case} received via native protocol; SHA-256 {digest(payload)}")

        step(f"Keep the host tile selected. Tap Choose files, pick Downloads/{Path(remote['picker']).name}, "
             "and tap Queue transfer.")
        verify_delivery("picker")
        before_share = {job["id"] for job in (android_meta().get("Queue") or [])}
        require(len(before_share) == 1, "expected exactly one picker job")
        picker_job = android_meta()["Queue"][0]
        require(picker_job["peer"] == HOST_PEER and picker_job["target_fingerprint"] == host_pin,
                "picker job does not target the chosen pinned peer")
        def open_share_sheet():
            step(f"In the emulator’s Files app, open Downloads, long-press {Path(remote['sharesheet']).name}, "
                 "tap system Share, and choose Device Share. Verify there is 1 document selected. "
                 "Check that no recipient is selected and that Queue transfer is disabled. "
                 "Do not select a recipient or tap Queue transfer yet.")

        def require_not_submitted(action):
            require({job["id"] for job in (android_meta().get("Queue") or [])} == before_share,
                    f"{action} created a queue entry without confirmation")
            require(len(cli("inbox") or []) == 1, f"{action} reached the host without confirmation")

        open_share_sheet()
        require_not_submitted("share-sheet prefill")
        step("Tap Clear draft. Check for Draft cleared, no selected documents, no recipient, "
             "and disabled Queue transfer. Do not queue anything.")
        require_not_submitted("Clear draft")
        print("PASS: Android share-sheet prefill and Clear draft did not create queue entries or deliver")
        open_share_sheet()
        require_not_submitted("reopened share-sheet prefill")
        step("Select or check the exact trusted host tile, then tap Queue transfer.")
        verify_delivery("sharesheet")
        share_jobs = [job for job in (android_meta().get("Queue") or []) if job["id"] not in before_share]
        require(len(share_jobs) == 1 and share_jobs[0]["peer"] == HOST_PEER and
                share_jobs[0]["target_fingerprint"] == host_pin,
                "expected exactly one share-sheet job targeting the chosen pinned peer")

        name = Path(export_path).name
        payload = fixture_bytes("export")
        cli("send", ANDROID_PEER, str(root / name))
        eventually(lambda: expected_item(android_meta().get("Inbox") or [], name,
                                         HOST_PEER, len(payload)), "Android never received return file")
        adb("shell", "test", "!", "-e", export_path)
        step(f"Tap Refresh in Connection settings, then locate {name} in Inbox. Choose "
             "Save as…, select the emulator's local Downloads and save using the exact original name.")
        pulled = root / "exported-android.bin"
        adb("pull", export_path, str(pulled))
        require_equal(payload, pulled.read_bytes())
        print(f"PASS: Android explicit SAF export matches returned file; SHA-256 {digest(payload)}")
        step("Return to Connection settings and tap Stop. Confirm Sharing is off. "
             "The debug app and synthetic private state are left only in the disposable AVD.")
    print("PASS: local emulator smoke complete (not physical-device verification)")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--serial", required=True)
    parser.add_argument("--avd", required=True)
    parser.add_argument("--apk", type=Path, required=True)
    parser.add_argument("--sha256", required=True)
    parser.add_argument("--daemon", type=Path, required=True)
    parser.add_argument("--cli", type=Path, required=True)
    parser.add_argument("--adb", default="adb")
    parser.add_argument("--clipboard-png", action="store_true",
                        help="opt in to disposable Android PNG preview, cancel and SAF export smoke")
    parser.add_argument("--private-qr-generator", type=Path,
                        help="opt in to private PNG UI smoke using the repository synthetic fixture generator")
    try:
        accepted(parser.parse_args())
    except (RuntimeError, OSError, ValueError, EOFError, KeyboardInterrupt, subprocess.SubprocessError) as exc:
        parser.exit(1, f"emulator smoke failed: {exc}\n")


if __name__ == "__main__":
    main()
