#!/usr/bin/env python3
"""Bounded native launch/blank-pairing smoke for a fresh disposable AVD only."""

import argparse
import hashlib
import ipaddress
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
BLOCKED_IFACES = (
    "rmnet", "pdp_ip", "ccmni", "wwan", "docker", "br-", "veth",
    "virbr", "vmnet", "vboxnet", "bridge", "awdl", "llw",
    "tun", "utun", "tailscale",
)


def cellular_ifaces(adb):
    """Interfaces Android itself reports as mobile data. The emulator names its one eth0."""
    raw = adb("shell", "dumpsys", "connectivity").decode(errors="replace")
    return {
        m.group(1).lower() for part in raw.split("NetworkAgentInfo{")[1:]
        if (m := re.search(r"\bInterfaceName: (\S+)", part.splitlines()[0]))
        and re.search(r"\bTransports: CELLULAR\b(?!\|)", part.splitlines()[0])
    }


def private_ipv4s(adb, skip=()):
    """Return assigned RFC1918 IPv4 addresses on non-blocked LAN interfaces."""
    raw = adb("shell", "ip", "-4", "addr", "show").decode(errors="replace")
    private_nets = tuple(ipaddress.IPv4Network(n) for n in ("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16"))
    found = []
    for line in raw.splitlines():
        m = re.search(r"\binet (\d+\.\d+\.\d+\.\d+)/\d+\b.*\s(\S+)$", line.strip())
        if not m:
            continue
        addr_text, iface = m.group(1), m.group(2).lower()
        if iface == "lo" or iface in skip or iface.startswith(BLOCKED_IFACES):
            continue
        try:
            ip = ipaddress.IPv4Address(addr_text)
        except ValueError:
            continue
        if any(ip in net for net in private_nets) and addr_text not in found:
            found.append(addr_text)
    return found


def tcp_probe(adb, address, port=49821):
    """Probe a single validated numeric IPv4 endpoint inside the disposable emulator."""
    ipaddress.IPv4Address(address)
    require(type(port) is int and 1 <= port <= 65535, "invalid fixture port")
    return adb(
        "shell",
        f"if toybox nc -z -w 1 {address} {port} >/dev/null 2>&1; then echo open; else echo closed; fi",
    ).strip()


def verify_no_off_loopback_listeners(adb, port=49821):
    ips = private_ipv4s(adb)
    require(bool(ips), "no assigned private IPv4 address on emulator")
    for ip in ips:
        require(tcp_probe(adb, ip, port) == b"closed", "unexpected off-loopback listener")
    return ips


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


def capture_ui(adb, screen):
    """Optional synthetic-only evidence from the disposable verified AVD."""
    directory = os.environ.get("MEDROP_UI_SCREENSHOTS")
    if not directory:
        return
    require(re.fullmatch(r"[a-z0-9-]{1,50}", screen) is not None, "invalid screenshot name")
    path = Path(directory)
    require(path.is_absolute(), "screenshot directory must be absolute")
    raw = adb("exec-out", "screencap", "-p")
    require(raw.startswith(b"\x89PNG\r\n\x1a\n") and len(raw) <= 12 << 20,
            "synthetic screenshot invalid")
    path.mkdir(parents=True, exist_ok=True)
    (path / (screen + ".png")).write_bytes(raw)


def verify_app_ui(adb, exercise_engine=False):
    def find(label, scroll=False, predicate=None, forbidden=()):
        for attempt in range(18 if scroll == "both" else 10):
            adb("shell", "uiautomator", "dump", UI_FILE)
            raw = adb("exec-out", "head", "-c", str(MAX_UI_BYTES + 1), UI_FILE)
            tree = parse_ui(raw)
            if predicate is None:
                labels = label if isinstance(label, tuple) else (label,)
                matches = [candidate for value in labels if (candidate := find_control(tree, value)) is not None]
                require(len(matches) <= 1, "ambiguous Android UI controls")
                match = matches[0] if matches else None
            else:
                nodes = [n for n in tree.iter("node") if n.get("package") == PACKAGE and predicate(n)]
                require(len(nodes) <= 1, "ambiguous Android status indicator")
                match = (nodes[0], nodes[0]) if nodes else None
            if match:
                require(not any(find_control(tree, item) is not None for item in forbidden),
                        "controls from another navigation screen are visible")
                return match
            if scroll:
                containers = [n for n in tree.iter("node") if n.get("package") == PACKAGE
                              and n.get("scrollable") == "true"]
                if len(containers) == 1:
                    x1, y1, x2, y2 = bounds(containers[0])
                    x = str((x1 + x2) // 2)
                    bottom, top = str((y1 + 3*y2) // 4), str((3*y1 + y2) // 4)
                    upward = scroll == "up" or (scroll == "both" and attempt < 6)
                    first, last = (top, bottom) if upward else (bottom, top)
                    adb("shell", "input", "swipe", x, first, x, last, "350")
            time.sleep(0.3)
        # Do not emit the hierarchy or app text.
        raise RuntimeError(f"expected Android UI control was not observed: {label}")

    def tap_control(label, button):
        require(button.get("enabled") == "true" and button.get("clickable") == "true",
                f"{label} was not actionable")
        x1, y1, x2, y2 = bounds(button)
        adb("shell", "input", "tap", str((x1 + x2) // 2), str((y1 + y2) // 2))

    def tap(label, scroll=False):
        _, button = find(label, scroll=scroll)
        tap_control(label, button)

    try:
        print("Native smoke stage: capture launch before first assertion", flush=True)
        capture_ui(adb, "00-launch")
        print("Native smoke stage: confirm first-run receiving question", flush=True)
        find("Receive files here?")
        capture_ui(adb, "01-first-question")
        tap("Not now")
        print("Native smoke stage: confirm new home screen", flush=True)
        find("Settings", forbidden=("Peer name", "Listen address", "Text or link", "Clear staged files",
                                      "Start sharing", "Receive on Wi-Fi or VPN", "Compose"))
        find("Receiving is off")
        capture_ui(adb, "02-home")
        if exercise_engine:
            verify_no_off_loopback_listeners(adb)
            print("Native smoke stage: nothing listens off loopback after Not now", flush=True)
        tap("Settings")
        find("Receiving")
        find("Advanced", scroll=True)
        capture_ui(adb, "03-settings-sheet")
        tap("Advanced", scroll=True)
        print("Native smoke stage: confirm Advanced devices view", flush=True)
        find("Settings", forbidden=("Peer name", "Listen address", "Text or link", "Clear staged files",
                                      "Start sharing", "Receive on Wi-Fi or VPN", "Compose"))
        capture_ui(adb, "04-advanced-devices")
        if exercise_engine:
            find("Ready to send")
            tap("Stop", scroll=True)
            find("Sharing paused")
            tap("Settings")
            tap("Use loopback only", scroll=True)
            find("127.0.0.1:49821", scroll=True)
            capture_ui(adb, "05-connection-settings")
            tap("Devices")
            print("Native smoke stage: start default loopback engine", flush=True)
            tap("Find devices", scroll=True)
            find("Ready to send")
            print("Native smoke stage: engine reports sharing is on", flush=True)
            tap("Settings")
            status_node, _ = find("verified default loopback status", scroll=True, predicate=lambda n: bool(re.fullmatch(
                r"127\.0\.0\.1:49821\s+[0-9a-fA-F]{64}", n.get("text", ""))))
            first_status = status_node.get("text", "")
            print("Native smoke stage: loopback engine status verified", flush=True)
            tap("Devices")
            find("No devices found")
        print("Native smoke stage: dedicated navigation and blank send/trust controls", flush=True)
        tap("Send")
        label, send = find("Send now", scroll=True, forbidden=("Peer name", "Listen address", "Clear staged files"))
        require(label.get("enabled") == "false" or send.get("enabled") == "false",
                "empty unpaired draft unexpectedly enabled sending")
        capture_ui(adb, "06-compose-empty")
        tap("Activity")
        find("Nothing queued", forbidden=("Text or link", "Peer name", "Listen address"))
        capture_ui(adb, "07-transfers-empty")
        tap("Inbox")
        find("Your inbox is clear", forbidden=("Peer name", "Text or link", "Listen address"))
        capture_ui(adb, "08-inbox-empty")
        tap("Devices")
        if exercise_engine:
            find("No devices found")
        else:
            find("Settings")
        tap("Add device", scroll=True)
        find("My pairing QR", forbidden=("Text or link", "Peer name", "Listen address"))
        capture_ui(adb, "09-pairing-methods")
        tap("Enter address or import QR")
        label, trust = find("Trust verified peer", scroll=True)
        require(label.get("enabled") == "false" or trust.get("enabled") == "false",
                "blank pairing draft permitted approval")
        capture_ui(adb, "10-pairing-manual")
        tap("Devices")
        if exercise_engine:
            print("Native smoke stage: stop engine", flush=True)
            tap("Stop", scroll=True)
            find("Sharing paused")
            print("Native smoke stage: restart existing local engine/database", flush=True)
            tap("Find devices", scroll=True)
            find("Ready to send")
            tap("Settings")
            find("unchanged local loopback identity after restart", scroll=True,
                 predicate=lambda n: n.get("text", "") == first_status)
            tap("Devices")
            find("No devices found")
            tap("Stop", scroll=True)
            find("Sharing paused")
            print("Native smoke stage: existing local engine/database restarted safely", flush=True)
    finally:
        try:
            adb("shell", "rm", "-f", "--", UI_FILE)
        except (RuntimeError, OSError, subprocess.SubprocessError):
            pass  # The disposable AVD is separately torn down by the workflow.


def report_synthetic_crash(crash, go_crash=b""):
    # logcat -v threadtime emits PID/TID/priority/tag. Find the log writer
    # of the exact app crash record, then retain only that writer/tag block.
    # The hosted workflow uses a freshly wiped emulator with no user data.
    prefix = re.compile(rb"^\d\d-\d\d\s+\d\d:\d\d:\d\d\.\d+\s+(\d+)\s+\d+\s+[A-Z]\s+([^:]+):\s?(.*)$")
    package = re.compile(rb"(?:Process:\s*" + re.escape(PACKAGE.encode()) + rb"(?:,|\s|$)|>>>\s*" + re.escape(PACKAGE.encode()) + rb"\s*<<<)")
    rows = [match for line in crash.splitlines() if (match := prefix.match(line))]
    writers = {(r.group(1), r.group(2)) for r in rows if package.search(r.group(3))}
    selected = [r.group(3) for r in rows if (r.group(1), r.group(2)) in writers]
    if selected:
        text = b"\n".join(selected)[:12000].decode("utf-8", errors="replace")
        print("Synthetic exact-package fatal record (bounded):\n" + text, flush=True)
        # Go's Android runtime writes panic/fatal output to main/Go:E, not
        # necessarily to the crash buffer. Restrict it to app PID identified
        # in the matching Java/tombstone record; never dump the main buffer.
        app_pids = set()
        for r in rows:
            if (r.group(1), r.group(2)) in writers:
                if package.search(r.group(3)):
                    app_pids.update(re.findall(rb"\b[Pp][Ii][Dd]:\s*(\d+)", r.group(3)))
        go_rows = [match for line in go_crash.splitlines() if (match := prefix.match(line))]
        go_lines = [r.group(3) for r in go_rows if r.group(1) in app_pids and r.group(2).strip() == b"Go"]
        if go_lines:
            text = b"\n".join(go_lines)[:12000].decode("utf-8", errors="replace")
            print("Synthetic exact-app-PID Go fatal record (bounded):\n" + text, flush=True)


def verify_process_alive(adb, expected_pid=None, diagnostic=False):
    # Only the crash buffer of the fresh synthetic emulator is queried. Never
    # print raw logcat or UI content. Detect Java and native fatal records.
    crash = adb("logcat", "-v", "threadtime", "-b", "crash", "-d", "-t", "500")
    require(len(crash) <= MAX_CRASH_BYTES, "oversized crash buffer")
    pattern = rb"(?:Process:\s*" + re.escape(PACKAGE.encode()) + rb"(?:,|\s|$)|>>>\s*" + re.escape(PACKAGE.encode()) + rb"\s*<<<)"
    if re.search(pattern, crash):
        if diagnostic:
            go_crash = adb("logcat", "-v", "threadtime", "-b", "main", "-d", "-t", "1000", "-s", "Go:E")
            require(len(go_crash) <= MAX_CRASH_BYTES, "oversized synthetic Go buffer")
            report_synthetic_crash(crash, go_crash)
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
    diagnostic = getattr(args, "synthetic_diagnostic", False)
    require(not diagnostic or os.environ.get("RUNNER_ENVIRONMENT") == "github-hosted", "synthetic fatal diagnostics require a hosted runner")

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
    print("Native smoke stage: cold activity launch", flush=True)
    launched = adb("shell", "am", "start", "-W", "-n", f"{PACKAGE}/.MainActivity", timeout=120 if slow else 45)
    pid = verify_process_alive(adb, diagnostic=diagnostic)
    print("Native smoke stage: cold process alive", flush=True)
    require(b"Status: ok" in launched, "native app launch failed")
    try:
        verify_app_ui(adb, exercise_engine=True)
    except RuntimeError as err:
        print(f"Native UI assertion failed before final process check: {err}", flush=True)
        verify_process_alive(adb, pid, diagnostic=diagnostic)
        raise
    verify_process_alive(adb, pid, diagnostic=diagnostic)
    time.sleep(3)
    verify_process_alive(adb, pid, diagnostic=diagnostic)
    print(f"PASS: native launch, default loopback engine start/stop/restart, dock navigation, disabled send and trust for blank drafts; APK SHA-256 {args.sha256}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--adb", required=True)
    parser.add_argument("--serial", required=True)
    parser.add_argument("--avd", required=True)
    parser.add_argument("--apk", type=Path, required=True)
    parser.add_argument("--sha256", required=True)
    parser.add_argument("--boot-timeout", type=int, default=180, help="bounded emulator readiness timeout (90–600 seconds)")
    parser.add_argument("--synthetic-diagnostic", action="store_true", help="show exact-package crash block on the fresh hosted synthetic emulator only")
    try:
        run(parser.parse_args())
    except (RuntimeError, OSError, ValueError, subprocess.SubprocessError) as err:
        # ADB stderr and dumps can include content. Do not print them.
        detail = str(err) if isinstance(err, RuntimeError) else type(err).__name__
        parser.exit(1, f"native Android smoke failed: {detail}\n")


if __name__ == "__main__":
    main()
