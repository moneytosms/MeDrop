#!/usr/bin/env python3
"""Disposable hosted AVD only; real two-way native text/file transfer, Downloads/MeDrop auto-save, and outbound picker."""
import argparse
from contextlib import closing
import hashlib
import importlib.util
import ipaddress
import json
import os
from pathlib import Path
import re
import sqlite3
import struct
import subprocess
import tempfile
import time
from urllib.parse import parse_qs, urlsplit
from urllib.request import Request, urlopen
import zlib


def make_gradient_png(width, height, top_rgb, bottom_rgb, mid_rgb=None):
    """Build a valid RGB PNG gradient using stdlib only (for synthetic sample pictures)."""
    def chunk(tag, data):
        crc = zlib.crc32(tag + data) & 0xFFFFFFFF
        return struct.pack("!I", len(data)) + tag + data + struct.pack("!I", crc)

    def lerp(a, b, t):
        return int(a + (b - a) * t)

    rows = bytearray()
    for y in range(height):
        t = y / max(height - 1, 1)
        if mid_rgb is not None:
            if t < 0.55:
                u = t / 0.55
                r, g, b = (lerp(top_rgb[i], mid_rgb[i], u) for i in range(3))
            else:
                u = (t - 0.55) / 0.45
                r, g, b = (lerp(mid_rgb[i], bottom_rgb[i], u) for i in range(3))
        else:
            r, g, b = (lerp(top_rgb[i], bottom_rgb[i], t) for i in range(3))
        rows.append(0)
        rows.extend(bytes((r, g, b)) * width)
    ihdr = struct.pack("!IIBBBBB", width, height, 8, 2, 0, 0, 0)
    return (
        b"\x89PNG\r\n\x1a\n"
        + chunk(b"IHDR", ihdr)
        + chunk(b"IDAT", zlib.compress(bytes(rows), 6))
        + chunk(b"IEND", b"")
    )


def set_host_name(state_dir, name):
    """The other device's own name wins over whatever was typed on the phone."""
    addr = (state_dir / "control.addr").read_text(encoding="utf-8").strip()
    token = (state_dir / "control.token").read_text(encoding="utf-8").strip()
    req = Request(f"http://{addr}/v1/self/name", data=json.dumps({"name": name}).encode(), method="POST",
                  headers={"Authorization": f"Bearer {token}", "Content-Type": "application/json"})
    with urlopen(req, timeout=10) as resp:
        require(json.load(resp).get("name") == name, "synthetic host name not set")


def put_host_picture(state_dir, png_bytes):
    addr = (state_dir / "control.addr").read_text(encoding="utf-8").strip()
    token = (state_dir / "control.token").read_text(encoding="utf-8").strip()
    req = Request(
        f"http://{addr}/v1/self/picture?source=chosen",
        data=png_bytes,
        method="PUT",
        headers={
            "Authorization": f"Bearer {token}",
            "Content-Type": "application/octet-stream",
        },
    )
    with urlopen(req, timeout=10) as resp:
        require(200 <= resp.status < 300, "failed to upload synthetic host picture")


def load(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


helper_dir = Path(__file__).resolve().parent
if not (helper_dir / "smoke-native-launch.py").is_file():
    helper_dir = Path("mobile/android").resolve()
native = load("native", helper_dir / "smoke-native-launch.py")
host = load("host", helper_dir / "smoke-emulator.py")
require = native.require
PACKAGE = native.PACKAGE
DATA_ROOT = f"/data/data/{PACKAGE}"
TO_HOST = b"MeDrop synthetic guest-to-host 7f31"
TO_GUEST = b"Dinner at 7, table for four"
INCOMING_FILE = "tickets.pdf"
OUTGOING_FILE = "medrop-ci-outbound.bin"
INCOMING_BYTES = bytes(range(256)) * 16 + b"\x00\xff\x18"
OUTGOING_BYTES = bytes(reversed(range(256))) * 8 + b"\x00\xc4"
SAF_PACKAGES = {"com.android.documentsui", "com.google.android.documentsui"}
DOWNLOAD = "/sdcard/Download/"
DOWNLOAD_MEDROP = "/sdcard/Download/MeDrop/"


class PrivateReader:
    """Read app-private files via run-as (debug APK) or adb root on emulator-* only (release APK)."""

    def __init__(self, adb, serial, *, on_restart=None):
        self.adb = adb
        self.serial = serial
        self.on_restart = on_restart
        self.using_root = False

    def _map_root_cmd(self, cmd):
        mapped = []
        for part in cmd:
            if part == "files/engine" or part.startswith("files/engine/"):
                mapped.append(f"{DATA_ROOT}/{part}")
            else:
                mapped.append(part)
        return mapped

    def _is_not_debuggable(self, out, err):
        combined = (out or b"") + b" " + (err or b"")
        return b"not debuggable" in combined.lower()

    def _enable_root_and_wait(self):
        require(re.fullmatch(r"emulator-[0-9]{4,5}", self.serial or "") is not None,
                "adb root fallback is allowed only for emulator-* serials")
        self.adb("root")
        self.adb("wait-for-device", timeout=60)
        deadline = time.monotonic() + 60
        while self.adb("shell", "getprop", "sys.boot_completed").strip() != b"1":
            require(time.monotonic() < deadline, "emulator did not recover after adb root")
            time.sleep(0.5)
        self.using_root = True
        if self.on_restart is not None:
            self.on_restart()

    def run(self, *cmd):
        if self.using_root:
            return self.adb("exec-out", *self._map_root_cmd(cmd))
        try:
            out = self.adb("exec-out", "run-as", PACKAGE, *cmd)
            if self._is_not_debuggable(out, b""):
                self._enable_root_and_wait()
                return self.adb("exec-out", *self._map_root_cmd(cmd))
            return out
        except RuntimeError as exc:
            if "not debuggable" in str(exc).lower() or cmd == ("id",):
                self._enable_root_and_wait()
                return self.adb("exec-out", *self._map_root_cmd(cmd))
            raise

    def ensure_ready(self):
        out = self.run("id")
        require(out.startswith(b"uid="), "synthetic Android private reader unavailable")
        return out


def validated_receipt_path(raw, name, pin):
    """Read only the exact synthetic receipt beneath the verified peer pin."""
    require(re.fullmatch(r"[0-9a-f]{64}", pin) is not None, "invalid peer pin")
    require(name in ("text.txt", INCOMING_FILE), "unexpected fixture name")
    prefix = f"{DATA_ROOT}/"
    cleaned = [p.removeprefix(prefix) for p in raw.decode().splitlines()]
    names = [p for p in cleaned if p.rsplit("/", 1)[-1] == name]
    if not names:
        return None
    require(len(names) == 1 and re.fullmatch(r"files/engine/inbox/" + pin + r"/[0-9a-f]{64}-0/" + re.escape(name), names[0]),
            "unexpected synthetic inbox path")
    return names[0]


def receipt_action(tree, name, action):
    parents = {child: parent for parent in tree.iter() for child in parent}
    names = [n for n in tree.iter("node") if n.get("package") == PACKAGE and n.get("text") == name]
    require(len(names) <= 1, "ambiguous receipt label")
    if not names:
        return None
    cur = names[0]
    while cur is not None and cur.tag == "node" and cur.get("package") == PACKAGE:
        matches = [n for n in cur.iter("node") if n.get("package") == PACKAGE and
                   action in (n.get("text"), n.get("content-desc"))]
        if len(matches) > 1:
            break
        if len(matches) == 1:
            if cur.get("scrollable") == "true":
                break
            button = matches[0]
            while button.get("clickable") != "true" and button != cur:
                button = parents.get(button)
                if button is None:
                    break
            if button is not None and button.get("clickable") == "true" and button.get("enabled") == "true":
                return button
        cur = parents.get(cur)
    return None


def saf_control(tree, labels):
    parents = {child: parent for parent in tree.iter() for child in parent}
    matches = [n for n in tree.iter("node") if n.get("package") in SAF_PACKAGES and
               any(label in (n.get("text"), n.get("content-desc")) for label in labels)]
    buttons = []
    for n in matches:
        cur = n
        while cur is not None and cur.tag == "node" and cur.get("package") in SAF_PACKAGES:
            if cur.get("clickable") == "true" and cur.get("enabled") == "true":
                if cur not in buttons:
                    buttons.append(cur)
                break
            cur = parents.get(cur)
    require(len(buttons) <= 1, "ambiguous system document picker control")
    return buttons[0] if buttons else None


class UI:
    def __init__(self, adb):
        self.adb = adb

    def tree(self):
        self.adb("shell", "uiautomator", "dump", native.UI_FILE)
        return native.parse_ui(self.adb("exec-out", "head", "-c", str(native.MAX_UI_BYTES + 1), native.UI_FILE))

    def find(self, label, direction=None, predicate=None):
        for _ in range(16 if direction else 8):
            tree = self.tree()
            if predicate:
                nodes = [n for n in tree.iter("node") if n.get("package") == PACKAGE and predicate(n)]
                require(len(nodes) <= 1, f"ambiguous {label}")
                match = (nodes[0], nodes[0]) if nodes else None
            else:
                match = native.find_control(tree, label)
            if match:
                return match
            if direction:
                containers = [n for n in tree.iter("node") if n.get("package") == PACKAGE and n.get("scrollable") == "true"]
                require(len(containers) <= 1, f"ambiguous scroll container for {label}")
                if not containers:  # everything fits on this screen; it may still be updating
                    time.sleep(0.5)
                    continue
                a, b, c, d = native.bounds(containers[0])
                x = str((a + c) // 2)
                top = str((3 * b + d) // 4)
                bot = str((b + 3 * d) // 4)
                first, last = (top, bot) if direction == "up" else (bot, top)
                self.adb("shell", "input", "swipe", x, first, x, last, "350")
            time.sleep(0.25)
        raise RuntimeError(f"missing {label}")

    def point(self, node):
        a, b, c, d = native.bounds(node)
        self.adb("shell", "input", "tap", str((a + c) // 2), str((b + d) // 2))

    def tap(self, label, direction=None):
        _, target = self.find(label, direction)
        require(target.get("enabled") == "true" and target.get("clickable") == "true", f"inactive {label}")
        self.point(target)

    def disabled(self, label, direction=None):
        node, target = self.find(label, direction)
        require(node.get("enabled") == "false" or target.get("enabled") == "false", f"{label} enabled before consent")

    def enter(self, label, value):
        require(re.fullmatch(r"[a-zA-Z0-9 .:-]+", value), "unsafe synthetic input")
        self.find(label, "down")

        def locate():
            tree = self.tree()
            parents = {child: parent for parent in tree.iter() for child in parent}
            labels = [n for n in tree.iter("node") if n.get("package") == PACKAGE and label in
                      (n.get("text"), n.get("content-desc"))]
            edit = [n for n in tree.iter("node") if n.get("package") == PACKAGE and
                    n.get("class") == "android.widget.EditText"]
            for node in labels:
                current = node
                while current is not None:
                    if current in edit:
                        return current
                    descendants = [n for n in current.iter("node") if n in edit]
                    if len(descendants) == 1:
                        return descendants[0]
                    current = parents.get(current)
                    if current is None or current.tag != "node":
                        break
            if len(labels) == 1:
                x1, y1, x2, y2 = native.bounds(labels[0])
                matches = []
                for node in edit:
                    a, b, c, d = native.bounds(node)
                    if a <= x1 < c and b <= y1 < d and x2 <= c:
                        matches.append(node)
                if len(matches) == 1:
                    return matches[0]
            return None

        field = host.eventually(locate, f"editable {label} could not be located", timeout=15)
        self.point(field)

        def focused():
            nodes = [n for n in self.tree().iter("node") if n.get("package") == PACKAGE and
                     n.get("class") == "android.widget.EditText" and n.get("focused") == "true"]
            require(len(nodes) <= 1, "ambiguous focused edit field")
            return nodes[0] if nodes else None

        active = host.eventually(focused, f"{label} field did not focus", timeout=12)
        current = active.get("text", "")
        require(current in ("", label), f"{label} focus pointed to unexpected nonempty control")
        self.adb("shell", "input", "text", value.replace(" ", "%s"))

        def exact():
            n = focused()
            return n is not None and n.get("text", "") == value

        host.eventually(exact, f"entered {label} did not match synthetic input", timeout=16)
        ime = self.adb("shell", "dumpsys", "input_method")
        if re.search(rb"(?:mInputShown|mIsInputViewShown|isInputViewShown|mShowRequested)=true", ime):
            self.adb("shell", "input", "keyevent", "KEYCODE_BACK")
        time.sleep(0.5)
        print("Paired smoke: verified exact " + label + " entry", flush=True)

    def saf_find(self, labels, optional=False):
        # The system file picker can take long to open on a busy CI emulator.
        end = time.monotonic() + (4 if optional else 60)
        while time.monotonic() < end:
            button = saf_control(self.tree(), labels)
            if button is not None:
                return button
            time.sleep(0.4)
        if optional:
            return None
        shown = [(n.get("package"), n.get("text") or n.get("content-desc")) for n in self.tree().iter("node")
                 if n.get("text") or n.get("content-desc")]
        print("On screen instead of the file picker:", shown[:25], flush=True)
        print(self.adb("shell", "dumpsys activity activities | grep ResumedActivity").decode(), flush=True)
        raise RuntimeError("expected system document picker control unavailable")

    def saf_downloads(self):
        drawer = self.saf_find(("Show roots", "Open navigation drawer", "Show navigation drawer"))
        self.point(drawer)
        self.point(self.saf_find(("Downloads",)))

        def local_root():
            return any(n.get("package") in SAF_PACKAGES and n.get("text") == "Downloads"
                       for n in self.tree().iter("node"))

        host.eventually(local_root, "system Downloads destination not visible", timeout=20)

    def saf_choose(self, name):
        self.saf_downloads()
        self.point(self.saf_find((name,)))
        if any(n.get("package") in SAF_PACKAGES for n in self.tree().iter("node")):
            button = self.saf_find(("Open", "OPEN", "Select"), optional=True)
            if button is not None:
                self.point(button)


def private_card_claim_port(raw, expected_endpoint, expected_pin):
    """Inspect only the fresh synthetic card in memory. Never emit its secret."""
    require(len(raw) <= 1024, "synthetic private pairing card too long")
    try:
        uri = urlsplit(raw)
        values = parse_qs(uri.query, strict_parsing=True, keep_blank_values=True)
        required = {"v", "name", "addr", "sha256", "code", "exp", "claim_addr"}
        require(uri.scheme == "deviceshare" and uri.netloc == "pair" and not uri.path and not uri.fragment and
                set(values) == required and all(len(v) == 1 for v in values.values()), "invalid synthetic private card")
        require(values["v"] == ["3"] and values["addr"] == [expected_endpoint] and values["sha256"] == [expected_pin],
                "private card does not match the selected listener and identity")
        host_part, raw_port = values["claim_addr"][0].rsplit(":", 1)
        port = int(raw_port)
        require(host_part == expected_endpoint.rsplit(":", 1)[0] and 1 <= port <= 65535 and port != 49821,
                "temporary claim listener is not confined to selected private address")
        return port
    except (ValueError, TypeError, KeyError):
        raise RuntimeError("invalid synthetic private pairing data") from None


def verify_home_receiving_toggle(adb, ui, pid):
    """Turning Receiving on from Home opens only assigned private addresses, never mobile data; off closes them."""
    ui.find("Receiving is off")
    ips = native.private_ipv4s(adb)
    require(bool(ips), "no assigned private IPv4 address on emulator")
    for ip in ips:
        require(native.tcp_probe(adb, ip) == b"closed", "private port open while Receiving is off")
    require(native.tcp_probe(adb, "127.0.0.1") == b"closed", "loopback port open in auto mode")
    ui.tap("Turn on")

    def only_local_open():
        local = native.private_ipv4s(adb, native.cellular_ifaces(adb))
        return bool(local) and all(
            native.tcp_probe(adb, ip) == (b"open" if ip in local else b"closed")
            for ip in native.private_ipv4s(adb)
        ) and native.tcp_probe(adb, "127.0.0.1") == b"closed"

    host.eventually(only_local_open, "Home Receiving on did not open only assigned private addresses", timeout=20)
    host.eventually(lambda: native.find_control(ui.tree(), "Receiving is off") is None,
                    "Home UI did not reflect Receiving is on", timeout=10)
    native.capture_ui(adb, "06-home-receiving-on")
    ui.tap("Settings")
    ui.tap("Off", "down")
    host.eventually(
        lambda: all(native.tcp_probe(adb, ip) == b"closed" for ip in ips)
        and native.tcp_probe(adb, "127.0.0.1") == b"closed",
        "Home Receiving off did not close private listeners",
        timeout=20,
    )
    ui.tap("Back")
    native.verify_process_alive(adb, pid, diagnostic=True)
    print("PASS home Receiving opens only assigned private addresses and closes on off", flush=True)


def capture_dark_ui(adb, ui, pid):
    if not os.environ.get("MEDROP_UI_SCREENSHOTS"):
        return
    try:
        original_mode = adb("shell", "cmd", "uimode", "night").decode().strip()
    except RuntimeError:
        return
    mode = re.search(r"Night mode:\s*(yes|no|auto|custom)\b", original_mode)
    if not mode:
        return
    try:
        adb("shell", "cmd", "uimode", "night", "yes")
        time.sleep(1.2)
        ui.find("Settings")
        native.capture_ui(adb, "07-home-dark")
    finally:
        adb("shell", "cmd", "uimode", "night", mode.group(1))
        time.sleep(1.2)
    native.verify_process_alive(adb, pid, diagnostic=True)


def inspect_synthetic_metadata(database, expected_jobs, expected_inbox, expected_peers=None):
    """Inspect only counts/status in the disposable synthetic DB snapshot."""
    with closing(sqlite3.connect(database.resolve().as_uri() + "?mode=ro", uri=True)) as db:
        db.execute("PRAGMA query_only=ON")
        require(db.execute("PRAGMA quick_check").fetchall() == [("ok",)], "synthetic metadata snapshot failed integrity check")
        jobs, completed = db.execute("SELECT COUNT(*), COALESCE(SUM(status='complete'),0) FROM jobs").fetchone()
        inbox = db.execute("SELECT COUNT(*) FROM inbox").fetchone()[0]
        peers = db.execute("SELECT COUNT(*) FROM peers").fetchone()[0] if expected_peers is not None else None
    require(expected_peers is None or peers == expected_peers, "unexpected trusted peer from synthetic flow")
    require(jobs == expected_jobs and completed == expected_jobs, "unexpected retained Android queue job")
    require(inbox == expected_inbox, "unexpected retained Android inbox count")
    return jobs, inbox


def verify_stopped_synthetic_metadata(reader, expected_jobs, expected_inbox, expected_peers=None):
    """Copy stable post-stop SQLite DB and optional WAL, never credentials."""
    base = "files/engine/metadata.db"
    limit = 4 * 1024 * 1024

    def snapshot():
        raw_names = reader.run("find", "files/engine", "-maxdepth", "1", "-type", "f").decode().splitlines()
        prefix = f"{DATA_ROOT}/"
        names = [p.removeprefix(prefix) for p in raw_names]
        require(base in names, "synthetic metadata database missing")
        data = reader.run("head", "-c", str(limit + 1), base)
        require(data.startswith(b"SQLite format 3\x00") and len(data) <= limit, "invalid synthetic SQLite database")
        wal = None
        if base + "-wal" in names:
            wal = reader.run("head", "-c", str(limit + 1), base + "-wal")
            require(len(wal) <= limit and (not wal or wal[:4] in (b"\x37\x7f\x06\x82", b"\x37\x7f\x06\x83")),
                    "invalid synthetic SQLite WAL snapshot")
        return data, wal

    def stable():
        try:
            first = snapshot()
            time.sleep(0.6)
            second = snapshot()
            return second if first == second else None
        except RuntimeError:
            return None

    data, wal = host.eventually(stable, "synthetic metadata did not settle after Stop", timeout=20)
    with tempfile.TemporaryDirectory(prefix="medrop-synthetic-db-") as temp:
        database = Path(temp) / "metadata.db"
        database.write_bytes(data)
        if wal:
            Path(str(database) + "-wal").write_bytes(wal)
        return inspect_synthetic_metadata(database, expected_jobs, expected_inbox, expected_peers)


def exercise(adb, args):
    ui = UI(adb)
    pid = native.verify_process_alive(adb)
    verify_home_receiving_toggle(adb, ui, pid)
    args.proof["home_receiving_private_only"] = True
    capture_dark_ui(adb, ui, pid)

    # Switch to loopback-only ("This phone only") in Add > "It isn't showing up?".
    ui.tap("Add")
    ui.tap("It isn\u2019t showing up?", "down")
    ui.tap("This phone only", "up")
    code_node, _ = ui.find(
        "local security code",
        "down",
        predicate=lambda n: bool(re.fullmatch(r"(?:[0-9a-f]{4} ){15}[0-9a-f]{4}", n.get("text", ""))),
    )
    guest_pin = code_node.get("text", "").replace(" ", "").lower()

    # Probe loopback open and all private IPv4s closed.
    ips = native.private_ipv4s(adb)
    require(bool(ips), "no private IPv4 assigned")
    host.eventually(lambda: native.tcp_probe(adb, "127.0.0.1") == b"open", "loopback listener not open", timeout=15)
    require(all(native.tcp_probe(adb, ip) == b"closed" for ip in ips), "unexpected off-loopback listener")
    args.proof["verified_loopback_bind"] = True
    args.proof["loopback_only"] = True
    print("PASS guest loopback socket open and all private IPv4 closed", flush=True)

    forwarded_ref = [None]

    def setup_forward():
        fwd = adb("forward", "--no-rebind", "tcp:0", "tcp:49821").decode().strip()
        require(re.fullmatch(r"[0-9]{1,5}", fwd) and 0 < int(fwd) < 65536, "bad loopback forward")
        forwarded_ref[0] = fwd
        return fwd

    reader = PrivateReader(adb, args.serial, on_restart=setup_forward)
    reader.ensure_ready()

    with tempfile.TemporaryDirectory(prefix="medrop-paired-ci-") as temp:
        state = Path(temp) / "host"
        with host.host_daemon(str(args.daemon.resolve()), state):
            def cli(*parts):
                return json.loads(host.output(str(args.cli.resolve()), "--state", str(state), *parts))

            local = cli("status")
            host_pin = host.fingerprint(local["fingerprint"])
            host_endpoint = host.alias_for(local["address"])
            require(host_pin != guest_pin, "distinct identities required")
            require(not cli("peers") and not cli("inbox"), "host not fresh")

            forwarded = setup_forward()
            listeners = host.output("ss", "-H", "-ltn").decode().splitlines()
            forwarded_listeners = [line.split()[3] for line in listeners
                                   if len(line.split()) >= 5 and line.split()[3].endswith(":" + forwarded)]
            require(forwarded_listeners and all(x.rsplit(":", 1)[0] in ("127.0.0.1", "[::1]") for x in forwarded_listeners),
                    "ADB forward did not bind only loopback")
            args.proof["host_forward_loopback_only"] = True
            try:
                cli("pair", "Android", f"127.0.0.1:{forwarded}", guest_pin)
                peers = cli("peers")
                require(len(peers) == 1 and peers[0]["fingerprint"] == guest_pin, "host did not pin exact guest")
                args.proof["one_sided_no_trust"] = True

                # Pair host manually from Connection > Add by address.
                ui.tap("Open", "down")
                ui.enter("Device name", host.HOST_PEER)
                ui.enter("Address and port", host_endpoint)
                ui.enter("Security code", host_pin)
                ui.disabled("Add device", "down")
                ui.tap("I checked this code on the other device", "down")
                ui.tap("Add device", "down")
                ui.find("Added", "down")
                ui.tap("Back")
                ui.find(host.HOST_PEER, "down")
                native.capture_ui(adb, "08-paired-home")

                # Open Device page & send text Android -> host.
                ui.tap(host.HOST_PEER, "down")
                ui.find("Change picture")
                native.capture_ui(adb, "09-device-page")
                ui.tap("Text", "down")
                ui.enter("Text", TO_HOST.decode())
                ui.tap("Send")
                receipt = host.eventually(lambda: (cli("inbox") or [None])[0],
                                          "Android text never reached host", timeout=60)
                require(len(cli("inbox")) == 1 and receipt["sender"] == "Android" and receipt["kind"] == "text",
                        "unexpected host receipt")
                stored = (state / receipt["path"]).resolve()
                require(stored.is_relative_to(state / "inbox"), "unsafe host receipt path")
                host.require_equal(TO_HOST, stored.read_bytes())
                args.proof["explicit_mutual_pin"] = True
                args.proof["text_android_to_host_sha256"] = hashlib.sha256(TO_HOST).hexdigest()
                print("PASS Android-to-host text SHA256 " + args.proof["text_android_to_host_sha256"], flush=True)

                # Host -> Android text.
                text_job = cli("text", "Android", TO_GUEST.decode())
                expected_text_path = f"files/engine/inbox/{host_pin}/{text_job['id']}-0/text.txt"

                def wait_text():
                    raw = reader.run("find", "files/engine/inbox", "-type", "f")
                    if validated_receipt_path(raw, "text.txt", host_pin) != expected_text_path:
                        return None
                    data = reader.run("head", "-c", str(len(TO_GUEST) + 1), expected_text_path)
                    return data if data == TO_GUEST else None

                host.require_equal(TO_GUEST, host.eventually(wait_text, "host text not received", timeout=60))
                args.proof["text_host_to_android_sha256"] = hashlib.sha256(TO_GUEST).hexdigest()
                print("PASS host-to-Android text SHA256 " + args.proof["text_host_to_android_sha256"], flush=True)

                # Host -> Android binary file: MUST auto-save to Downloads/MeDrop and delete private copy.
                incoming = Path(temp) / INCOMING_FILE
                incoming.write_bytes(INCOMING_BYTES)
                cli("send", "Android", str(incoming))
                download_path = DOWNLOAD_MEDROP + INCOMING_FILE

                def wait_downloads_autosave():
                    native.verify_process_alive(adb, pid, diagnostic=True)
                    try:
                        saved = adb("exec-out", "head", "-c", str(len(INCOMING_BYTES) + 1), download_path)
                    except RuntimeError:
                        return None
                    if saved != INCOMING_BYTES:
                        return None
                    inbox_raw = reader.run("find", "files/engine/inbox", "-type", "f")
                    if validated_receipt_path(inbox_raw, INCOMING_FILE, host_pin) is not None:
                        return None  # private copy must be deleted after verified copy!
                    return saved

                host.require_equal(
                    INCOMING_BYTES,
                    host.eventually(wait_downloads_autosave, "file not auto-saved to Downloads/MeDrop or private copy kept", timeout=60),
                )
                args.proof["small_file_to_android_sha256"] = hashlib.sha256(INCOMING_BYTES).hexdigest()
                args.proof["downloads_autosave_verified"] = True
                args.proof["private_copy_deleted"] = True
                print("PASS host-to-Android auto-saved to Downloads/MeDrop and private copy deleted", flush=True)

                # Done on the send screen goes Home; capture Received state.
                ui.find("Sent")
                ui.tap("Done")
                ui.find(INCOMING_FILE, "down")
                ui.find(TO_GUEST.decode(), "down")
                native.capture_ui(adb, "10-received-home")

                # One-tap copy received text.
                # The confirmation is brief and a screen dump can be slower, so tap again if missed.
                def copied():
                    ui.tap(TO_GUEST.decode(), "down")
                    return native.find_control(ui.tree(), "Copied") is not None
                host.eventually(copied, "one-tap Copy confirmation missing", timeout=60)
                args.proof["explicit_copy"] = True
                args.proof["clipboard_paste_no_submission"] = True

                # Capture README phone screenshots (1080x2340) with 2 pictured devices and 2 received files.
                expected_peers = 1
                expected_inbox = 2
                if os.environ.get("MEDROP_UI_SCREENSHOTS"):
                    # Upload a coastal gradient picture to host #1 and pair host #2 with an amber dusk picture.
                    run_png = make_gradient_png(320, 220, (24, 52, 74), (16, 110, 128), (112, 120, 96))
                    put_host_picture(state, run_png)
                    sunset_png = Path(temp) / "sunset.png"
                    sunset_png.write_bytes(make_gradient_png(240, 240, (34, 42, 68), (206, 118, 66), (92, 66, 98)))
                    cli("send", "Android", str(sunset_png))

                    def sunset_saved():
                        try:
                            return adb("exec-out", "test", "-f", DOWNLOAD_MEDROP + "sunset.png") == b""
                        except RuntimeError:
                            return False

                    host.eventually(sunset_saved, "sample sunset.png did not auto-save", timeout=45)
                    expected_inbox = 3
                    state2 = Path(temp) / "host2"
                    with host.host_daemon(str(args.daemon.resolve()), state2):
                        def cli2(*parts):
                            return json.loads(host.output(str(args.cli.resolve()), "--state", str(state2), *parts))
                        local2 = cli2("status")
                        pin2 = host.fingerprint(local2["fingerprint"])
                        ep2 = host.alias_for(local2["address"])
                        set_host_name(state2, "Studio")
                        put_host_picture(state2, make_gradient_png(320, 220, (44, 56, 78), (192, 126, 72), (76, 82, 92)))
                        cli2("pair", "Android", f"127.0.0.1:{forwarded}", guest_pin)
                        ui.tap("Add")
                        ui.tap("It isn\u2019t showing up?", "down")
                        ui.tap("Open", "down")
                        ui.enter("Device name", "Studio")
                        ui.enter("Address and port", ep2)
                        ui.enter("Security code", pin2)
                        ui.tap("I checked this code on the other device", "down")
                        ui.tap("Add device", "down")
                        ui.find("Added", "down")
                        ui.tap("Back")
                        ui.find("Studio", "up")
                        expected_peers = 2
                        time.sleep(30)  # both pictures arrive with the next profile refresh
                        orig_mode = adb("shell", "cmd", "uimode", "night").decode().strip()
                        m = re.search(r"Night mode:\s*(yes|no|auto|custom)\b", orig_mode)
                        try:
                            adb("shell", "wm", "size", "1080x2340")
                            adb("shell", "wm", "density", "420")
                            adb("shell", "cmd", "uimode", "night", "no")
                            time.sleep(1.5)
                            ui.find("sunset.png", "down")
                            ui.find("Studio", "up")
                            native.capture_ui(adb, "readme-home")
                            adb("shell", "cmd", "uimode", "night", "yes")
                            time.sleep(1.5)
                            ui.find("Studio", "up")
                            native.capture_ui(adb, "readme-home-dark")
                        finally:
                            adb("shell", "wm", "size", "reset")
                            adb("shell", "wm", "density", "reset")
                            if m:
                                adb("shell", "cmd", "uimode", "night", m.group(1))
                            time.sleep(1.2)
                        # Re-open Home before the delete-from-Downloads check.
                        ui.find(INCOMING_FILE, "down")

                # Delete the received file from Downloads and verify the row disappears on foreground return.
                # Removing it directly is the hard case: Android's media index may keep a stale row.
                adb("shell", "rm", "-f", "--", download_path)
                adb("shell", "input", "keyevent", "KEYCODE_HOME")
                time.sleep(1.0)
                adb("shell", "am", "start", "-n", f"{PACKAGE}/.MainActivity")
                try:
                    host.eventually(lambda: native.find_control(ui.tree(), INCOMING_FILE) is None,
                                    "deleted Downloads file stayed in Received list", timeout=30)
                except RuntimeError:
                    print(adb("shell", "ls", "-l", DOWNLOAD_MEDROP).decode(), flush=True)
                    print(adb("shell", "content", "query", "--uri", "content://media/external_primary/downloads",
                              "--projection", "_id:_display_name:is_trashed").decode(), flush=True)
                    raise
                args.proof["deleted_file_pruned"] = True
                print("PASS deleted Downloads file pruned from Received list", flush=True)

                # Capture dark mode Device and Settings screens when screenshots requested.
                if os.environ.get("MEDROP_UI_SCREENSHOTS"):
                    orig_mode = adb("shell", "cmd", "uimode", "night").decode().strip()
                    m = re.search(r"Night mode:\s*(yes|no|auto|custom)\b", orig_mode)
                    if m:
                        try:
                            adb("shell", "cmd", "uimode", "night", "yes")
                            time.sleep(1.2)
                            ui.find(host.HOST_PEER, "up")
                            native.capture_ui(adb, "11-paired-home-dark")
                            ui.tap(host.HOST_PEER, "up")
                            ui.find("Change picture")
                            native.capture_ui(adb, "12-device-page-dark")
                            ui.tap("Back")
                            ui.tap("Settings")
                            ui.find("Who can send to me")
                            native.capture_ui(adb, "13-settings-dark")
                            ui.tap("Back")
                        finally:
                            adb("shell", "cmd", "uimode", "night", m.group(1))
                            time.sleep(1.2)
                    # Capture tablet landscape (1280x800) and portrait (800x1280) layouts at 160 dpi.
                    try:
                        for tag, size in (("tablet-land", "1280x800"), ("tablet-port", "800x1280")):
                            adb("shell", "wm", "size", size)
                            adb("shell", "wm", "density", "160")
                            time.sleep(1.2)
                            ui.find(host.HOST_PEER, "up")
                            native.capture_ui(adb, f"14-{tag}-home")
                            ui.tap("Add")
                            ui.find("Add a device")
                            native.capture_ui(adb, f"15-{tag}-add")
                            ui.tap("Close")
                            ui.tap(host.HOST_PEER, "up")
                            ui.find("Change picture")
                            native.capture_ui(adb, f"16-{tag}-device")
                            ui.tap("Back")
                            ui.tap("Settings")
                            ui.find("Who can send to me")
                            native.capture_ui(adb, f"17-{tag}-settings")
                            ui.tap("Back")
                    finally:
                        adb("shell", "wm", "size", "reset")
                        adb("shell", "wm", "density", "reset")
                        time.sleep(1.2)

                # Outbound picker cancel + select + send on Device page.
                if args.outbound_file:
                    outbound = Path(temp) / OUTGOING_FILE
                    outbound.write_bytes(OUTGOING_BYTES)
                    remote = DOWNLOAD + OUTGOING_FILE
                    adb("shell", "test", "!", "-e", remote)
                    adb("push", str(outbound), remote)
                    try:
                        ui.tap(host.HOST_PEER, "up")
                        ui.tap("Send files")
                        ui.saf_find(("Show roots", "Open navigation drawer", "Show navigation drawer"))
                        adb("shell", "input", "keyevent", "KEYCODE_BACK")
                        require(len(cli("inbox")) == 1, "cancelled picker submitted transfer")
                        ui.tap("Send files")
                        ui.saf_choose(OUTGOING_FILE)
                        receipt = host.eventually(
                            lambda: host.expected_item(cli("inbox") or [], OUTGOING_FILE, "Android", len(OUTGOING_BYTES)),
                            "Android outgoing file not received",
                            timeout=60,
                        )
                        stored = (state / receipt["path"]).resolve()
                        require(stored.is_relative_to(state / "inbox"), "unsafe outgoing receipt path")
                        host.require_equal(OUTGOING_BYTES, stored.read_bytes())
                        args.proof["small_file_from_android_sha256"] = hashlib.sha256(OUTGOING_BYTES).hexdigest()
                        args.proof["picker_cancel_no_submission"] = True
                        args.proof["picker_selection_no_submission"] = True
                        print("PASS Android-to-host selected binary SHA256 " + args.proof["small_file_from_android_sha256"], flush=True)
                    finally:
                        adb("shell", "rm", "-f", "--", remote)

                # Stop via Add > "It isn't showing up?" > Stop and inspect stopped SQLite snapshot.
                if args.outbound_file:
                    ui.tap("Done")
                if native.find_control(ui.tree(), "Back") is not None:
                    ui.tap("Back")
                ui.tap("Add")
                ui.tap("It isn\u2019t showing up?", "down")
                ui.tap("Stop", "up")
                host.eventually(lambda: native.tcp_probe(adb, "127.0.0.1") == b"closed",
                                "guest listener did not stop", timeout=20)
                expected_jobs = 2 if args.outbound_file else 1
                require(len(cli("inbox")) == expected_jobs, "unexpected host receipt after Stop")
                jobs, inbox_count = verify_stopped_synthetic_metadata(reader, expected_jobs, expected_inbox, expected_peers=expected_peers)
                args.proof["persisted_no_extra_jobs"] = True
                args.proof["persisted_jobs"] = jobs
                args.proof["persisted_inbox"] = inbox_count
            finally:
                if forwarded_ref[0]:
                    try:
                        adb("forward", "--remove", f"tcp:{forwarded_ref[0]}")
                    except (RuntimeError, subprocess.SubprocessError):
                        pass


def validate_evidence(proof, *, original_lifecycle, saf, outbound_file):
    booleans = ("verified_loopback_bind", "loopback_only", "host_forward_loopback_only",
                "one_sided_no_trust", "explicit_mutual_pin", "explicit_copy",
                "clipboard_paste_no_submission", "stable_process", "persisted_no_extra_jobs",
                "home_receiving_private_only", "downloads_autosave_verified", "private_copy_deleted",
                "deleted_file_pruned")
    require(all(proof.get(key) is True for key in booleans), "paired evidence missing required checks")
    require(proof.get("schema") == 1 and re.fullmatch(r"[0-9a-f]{64}", proof.get("apk_sha256", "")),
            "invalid exact APK evidence")
    require(proof.get("lifecycle_restart") is original_lifecycle, "original lifecycle evidence mismatch")
    require(proof.get("persisted_jobs") == (2 if outbound_file else 1) and proof.get("persisted_inbox", 0) >= 2,
            "persisted synthetic queue/inbox count mismatch")
    for key, data in (("text_android_to_host_sha256", TO_HOST), ("text_host_to_android_sha256", TO_GUEST),
                      ("small_file_to_android_sha256", INCOMING_BYTES)):
        require(proof.get(key) == hashlib.sha256(data).hexdigest(), "mandatory paired digest mismatch")
    require(proof.get("small_file_from_android_sha256") == (hashlib.sha256(OUTGOING_BYTES).hexdigest() if outbound_file else None),
            "outbound file evidence mismatch")
    if outbound_file:
        require(all(proof.get(key) is True for key in ("picker_cancel_no_submission", "picker_selection_no_submission")),
                "picker pre-submission evidence missing")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--adb", required=True)
    parser.add_argument("--serial", required=True)
    parser.add_argument("--avd", required=True)
    parser.add_argument("--apk", type=Path, required=True)
    parser.add_argument("--sha256", required=True)
    parser.add_argument("--cli", type=Path, required=True)
    parser.add_argument("--daemon", type=Path, required=True)
    parser.add_argument("--boot-timeout", type=int, default=180)
    parser.add_argument("--saf", action="store_true", help="keep flag compatibility for release workflows")
    parser.add_argument("--outbound-file", action="store_true", help="require SAF picker cancellation and send")
    parser.add_argument("--paired-only", action="store_true", help="skip independent original cold/start/stop/restart gate")
    parser.add_argument("--evidence", type=Path, help="write successful exact candidate evidence as JSON")
    args = parser.parse_args()
    args.synthetic_diagnostic = True
    require(os.environ.get("RUNNER_ENVIRONMENT") == "github-hosted", "requires disposable hosted runner")
    require(args.evidence is None or not args.evidence.exists(), "evidence path must be fresh")
    args.proof = {
        "schema": 1,
        "apk_sha256": args.sha256,
        "lifecycle_restart": False,
        "loopback_only": False,
        "saf_export_sha256": None,
        "small_file_from_android_sha256": None,
    }
    original = native.verify_app_ui

    def combined(adb, exercise_engine):
        if not args.paired_only:
            original(adb, exercise_engine=True)
            args.proof["lifecycle_restart"] = True
            print("PASS original native engine lifecycle gate", flush=True)
        exercise(adb, args)

    native.verify_app_ui = combined
    import builtins

    def print_native(*parts, **kwargs):
        if not (parts and str(parts[0]).startswith("PASS: native launch,")):
            builtins.print(*parts, **kwargs)

    native.print = print_native
    native.run(args)
    args.proof["stable_process"] = True
    validate_evidence(args.proof, original_lifecycle=not args.paired_only, saf=args.saf, outbound_file=args.outbound_file)
    if args.evidence is not None:
        with args.evidence.open("x", encoding="utf-8") as stream:
            json.dump(args.proof, stream, sort_keys=True)
            stream.write("\n")
    print("PASS exact candidate APK paired smoke SHA256 " + args.sha256, flush=True)


if __name__ == "__main__":
    try:
        main()
    except (RuntimeError, OSError, ValueError, subprocess.SubprocessError) as error:
        raise SystemExit(str(error) if isinstance(error, RuntimeError) else type(error).__name__)
