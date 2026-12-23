#!/usr/bin/env python3
"""Bounded native launch/blank-pairing smoke for a fresh disposable AVD only."""

import argparse
import hashlib
import os
from pathlib import Path
import re
import subprocess
import time
import xml.etree.ElementTree as ET

PACKAGE = "dev.deviceshare.android"
UI_FILE = "/data/local/tmp/device-share-native-launch.xml"
MAX_UI_BYTES = 1 << 20
MAX_CRASH_BYTES = 1 << 20


def require(ok, message):
    if not ok:
        raise RuntimeError(message)


def bounds(node):
    match = re.fullmatch(r"\[(\d+),(\d+)\]\[(\d+),(\d+)\]", node.get("bounds", ""))
    require(match is not None, "invalid UI bounds")
    x1, y1, x2, y2 = map(int, match.groups())
    require(0 <= x1 < x2 <= 4096 and 0 <= y1 < y2 <= 4096, "unusable UI bounds")
    return x1, y1, x2, y2


def parse_ui(raw):
    require(len(raw) <= MAX_UI_BYTES and b"<!" not in raw, "unsupported UI hierarchy")
    try:
        tree = ET.fromstring(raw)
    except ET.ParseError:
        raise RuntimeError("Android returned an unreadable UI hierarchy") from None
    require(tree.tag == "hierarchy", "unexpected UI hierarchy")
    return tree


def find_control(tree, label):
    parents = {child: parent for parent in tree.iter() for child in parent}
    matches = [n for n in tree.iter("node") if n.get("package") == PACKAGE
               and label in (n.get("text"), n.get("content-desc"))]
    require(len(matches) <= 1, "ambiguous Android UI selector")
    if not matches:
        return None
    label_node = target = matches[0]
    while target.get("clickable") != "true":
        parent = parents.get(target)
        if parent is None or parent.tag != "node" or parent.get("package") != PACKAGE:
            break
        target = parent
    return label_node, target


def verify_app_ui(adb, exercise_engine=False):
    def find(label, scroll=False, predicate=None):
        for _ in range(10):
            adb("shell", "uiautomator", "dump", UI_FILE)
            raw = adb("exec-out", "head", "-c", str(MAX_UI_BYTES + 1), UI_FILE)
            tree = parse_ui(raw)
            if predicate is None:
                match = find_control(tree, label)
            else:
                nodes = [n for n in tree.iter("node") if n.get("package") == PACKAGE and predicate(n)]
                require(len(nodes) <= 1, "ambiguous Android status indicator")
                match = (nodes[0], nodes[0]) if nodes else None
            if match:
                return match
            if scroll:
                containers = [n for n in tree.iter("node") if n.get("package") == PACKAGE
                              and n.get("scrollable") == "true"]
                if len(containers) == 1:
                    x1, y1, x2, y2 = bounds(containers[0])
                    x = str((x1 + x2) // 2)
                    bottom, top = str((y1 + 3*y2) // 4), str((3*y1 + y2) // 4)
                    first, last = (top, bottom) if scroll == "up" else (bottom, top)
                    adb("shell", "input", "swipe", x, first, x, last, "350")
            time.sleep(0.3)
        # Do not emit the hierarchy or app text.
        raise RuntimeError(f"expected Android UI control was not observed: {label}")

    def tap(label, scroll=False):
        _, button = find(label, scroll=scroll)
        require(button.get("enabled") == "true" and button.get("clickable") == "true",
                f"{label} was not actionable")
        x1, y1, x2, y2 = bounds(button)
        adb("shell", "input", "tap", str((x1 + x2) // 2), str((y1 + y2) // 2))

    try:
        find("Connection settings")
        if exercise_engine:
            find("Sharing is off")
            tap("Connection settings")
            find("127.0.0.1:49821", scroll=True)
            tap("Hide connection settings", scroll="up")
            tap("Start sharing", scroll=True)
            find("Sharing is on", scroll="up")
            tap("Connection settings", scroll="up")
            find("verified default loopback status", scroll=True, predicate=lambda n: bool(re.fullmatch(
                r"127\.0\.0\.1:49821\s+[0-9a-fA-F]{64}", n.get("text", ""))))
            tap("Hide connection settings", scroll="up")
            tap("Devices")
            find("No trusted devices yet", scroll=True)
        # Dock jumps must take the user to the actual section, not merely update
        # a decorative tab. A blank draft must not become sendable by navigating.
        tap("Compose")
        label, send = find("Queue transfer", scroll=True)
        require(label.get("enabled") == "false" or send.get("enabled") == "false",
                "empty unpaired draft unexpectedly enabled sending")
        tap("Transfers")
        find("Nothing queued")
        tap("Received")
        find("Your inbox is clear")
        tap("Devices")
        if exercise_engine:
            find("No trusted devices yet", scroll=True)
        else:
            find("Connection settings")
        _, button = find("Pair a device", scroll=True)
        require(button.get("enabled") == "true" and button.get("clickable") == "true",
                "pairing entry point was not actionable")
        x1, y1, x2, y2 = bounds(button)
        adb("shell", "input", "tap", str((x1 + x2) // 2), str((y1 + y2) // 2))
        find("Hide pairing")
        label, trust = find("Trust verified peer", scroll=True)
        require(label.get("enabled") == "false" or trust.get("enabled") == "false",
                "blank pairing draft permitted approval")
        if exercise_engine:
            tap("Stop", scroll="up")
            find("Sharing is off", scroll="up")
    finally:
        try:
            adb("shell", "rm", "-f", "--", UI_FILE)
        except (RuntimeError, OSError, subprocess.SubprocessError):
            pass  # The disposable AVD is separately torn down by the workflow.


def verify_process_alive(adb, expected_pid=None):
    # Only the crash buffer of the fresh synthetic emulator is queried. Never
    # print raw logcat or UI content. Detect Java and native fatal records.
    crash = adb("logcat", "-b", "crash", "-d", "-t", "500")
    require(len(crash) <= MAX_CRASH_BYTES, "oversized crash buffer")
    pattern = rb"(?:Process:\s*" + re.escape(PACKAGE.encode()) + rb"(?:,|\s|$)|>>>\s*" + re.escape(PACKAGE.encode()) + rb"\s*<<<)"
    if re.search(pattern, crash):
        classes = re.findall(rb"\b(?:java|android|kotlin|dalvik|androidx)\.[A-Za-z0-9_.$]*(?:Exception|Error)\b", crash)
        names = list(dict.fromkeys(item.decode("ascii") for item in classes))[:4]
        frames = re.findall(rb"\bat (dev\.deviceshare\.android\.[A-Za-z0-9_.$]+\([A-Za-z0-9_.$-]+:\d+\))", crash)
        locations = list(dict.fromkeys(item.decode("ascii") for item in frames))[:6]
        detail = ", ".join(names) if names else "native or uncategorized fatal error"
        if locations:
            detail += "; app frames: " + ", ".join(locations)
        # ART's verifier exception contains static class/method names and DEX
        # offsets, not app data. Retain only the specific verifier line if it
        # identifies our exact package class, bounded and printable. Do not
        # report arbitrary exception messages or other package log entries.
        for line in crash.splitlines():
            match = re.search(rb"java\.lang\.VerifyError: (Verifier rejected class dev\.deviceshare\.android\.[^\r\n]{1,2400})", line)
            if match:
                detail += "; " + re.sub(rb"[^ -~]", b"?", match.group(1)).decode("ascii")
                break
        raise RuntimeError(f"Android app crashed: {detail}")
    # `pidof` must return exactly one positive process PID, which must not
    # change across initial launch, all UI checks, and the stability interval.
    pid = adb("shell", "pidof", PACKAGE).strip()
    require(re.fullmatch(rb"[1-9][0-9]*", pid), "Android app process is missing")
    require(expected_pid is None or pid == expected_pid, "Android app process restarted")
    return pid


def run(args):
    require(re.fullmatch(r"emulator-[0-9]{4,5}", args.serial), "disposable emulator serial required")
    require(re.fullmatch(r"[a-zA-Z0-9_-]{1,64}", args.avd), "exact AVD name required")
    require(re.fullmatch(r"[0-9a-f]{64}", args.sha256), "exact APK SHA-256 required")
    require(args.apk.is_file() and args.apk.suffix == ".apk", "debug APK required")
    with args.apk.open("rb") as source:
        require(hashlib.file_digest(source, "sha256").hexdigest() == args.sha256, "APK SHA mismatch")
    env = {key: val for key, val in os.environ.items() if key not in {
        "ADB_SERVER_SOCKET", "ANDROID_SERIAL", "ANDROID_ADB_SERVER_ADDRESS", "ANDROID_ADB_SERVER_PORT",
    }}

    boot_timeout = getattr(args, "boot_timeout", 180)
    require(90 <= boot_timeout <= 600, "invalid boot timeout")
    slow = boot_timeout > 180

    def adb(*parts, timeout=None):
        if timeout is None:
            timeout = 45 if slow else 20
        cmd = [args.adb, "-H", "127.0.0.1", "-P", "5037", "-s", args.serial, *parts]
        result = subprocess.run(cmd, capture_output=True, timeout=timeout, env=env)
        require(result.returncode == 0, f"ADB {parts[0]} failed")
        return result.stdout

    adb("wait-for-device", timeout=boot_timeout)
    require(adb("emu", "avd", "name").decode().splitlines() == [args.avd, "OK"], "unexpected AVD")
    require(adb("shell", "getprop", "ro.kernel.qemu").strip() == b"1", "emulator required")
    deadline = time.monotonic() + boot_timeout
    while adb("shell", "getprop", "sys.boot_completed").strip() != b"1":
        require(time.monotonic() < deadline, "Android boot timed out")
        time.sleep(1)
    packages = adb("shell", "pm", "list", "packages", PACKAGE).splitlines()
    require(("package:" + PACKAGE).encode() not in packages, "fresh installation required")
    require(b"Success" in adb("install", str(args.apk), timeout=180 if slow else 90), "debug APK install failed")
    adb("logcat", "-b", "crash", "-c")
    adb("shell", "wm", "dismiss-keyguard")
    launched = adb("shell", "am", "start", "-W", "-n", f"{PACKAGE}/.MainActivity", timeout=120 if slow else 45)
    pid = verify_process_alive(adb)
    require(b"Status: ok" in launched, "native app launch failed")
    try:
        verify_app_ui(adb, exercise_engine=True)
    finally:
        verify_process_alive(adb, pid)
    time.sleep(3)
    verify_process_alive(adb, pid)
    print(f"PASS: native launch, default loopback engine start/stop, dock navigation, disabled send and trust for blank drafts; APK SHA-256 {args.sha256}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--adb", required=True)
    parser.add_argument("--serial", required=True)
    parser.add_argument("--avd", required=True)
    parser.add_argument("--apk", type=Path, required=True)
    parser.add_argument("--sha256", required=True)
    parser.add_argument("--boot-timeout", type=int, default=180, help="bounded emulator readiness timeout (90–600 seconds)")
    try:
        run(parser.parse_args())
    except (RuntimeError, OSError, ValueError, subprocess.SubprocessError) as err:
        # ADB stderr and dumps can include content. Do not print them.
        detail = str(err) if isinstance(err, RuntimeError) else type(err).__name__
        parser.exit(1, f"native Android smoke failed: {detail}\n")


if __name__ == "__main__":
    main()
