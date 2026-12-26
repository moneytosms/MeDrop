#!/usr/bin/env python3
"""This Mac and pontus, one isolated engine each: how fast they see each other,
and whether sends arrive. Run by two-machines.sh."""
import argparse
import ipaddress
import json
import os
from pathlib import Path
import secrets
import subprocess
import sys
import threading
import time

OWNER_PORT = "49821"
SETTLE, LIST_LIMIT, SECOND_ADDRESS, GONE_LIMIT = 15, 120, 20, 420
PAYLOAD = 20 << 20  # the hotspot can be under 1 MB/s


class Machine:
    """One agent.py, local or over ssh, asked one thing at a time."""

    def __init__(self, role, name, argv):
        self.role, self.name = role, name
        self.process = subprocess.Popen(argv, stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True)
        self.write_lock = threading.Lock()
        threading.Thread(target=self.beat, daemon=True).start()

    def write(self, line):
        with self.write_lock:
            self.process.stdin.write(line + "\n")
            self.process.stdin.flush()

    def beat(self):
        script = os.getppid()
        while self.process.poll() is None:
            if os.getppid() != script:
                os._exit(130)  # the script was killed; closed pipes stop both agents
            try:
                self.write("")
            except (OSError, ValueError):
                return
            time.sleep(3)

    def ask(self, op, **values):
        self.write(json.dumps({"op": op, **values}))
        line = self.process.stdout.readline()
        if not line:
            raise RuntimeError(f"the {self.role} agent went away")
        reply = json.loads(line)
        if "fail" in reply:
            raise RuntimeError(f"{self.role} {op}: {reply['fail']}")
        return reply["ok"]

    def api(self, path, body=None):
        reply = self.ask("call", path=path, body=body)
        if reply["status"] >= 300:
            raise RuntimeError(f"{self.role} {path}: {reply['status']} {reply.get('error')}")
        return reply["json"]

    def home(self):
        return self.api("/v1/home")

    def start(self, listen="auto"):
        self.ask("start", state=f"state-{self.role}", name=self.name, listen=listen)

    def stop(self):
        self.ask("stop")

    def close(self):
        try:
            self.process.stdin.close()
            self.process.wait(20)
        except (OSError, subprocess.TimeoutExpired):
            self.process.kill()


def wait(what, limit, check, every=0.25):
    deadline = time.monotonic() + limit
    while time.monotonic() < deadline:
        value = check()
        if value:
            return value
        time.sleep(every)
    raise RuntimeError(f"gave up after {limit}s waiting for {what}")


def path_of(address):
    ip = ipaddress.ip_address(address.rsplit(":", 1)[0])
    return "tailnet" if ip in ipaddress.ip_network("100.64.0.0/10") else "hotspot"


def glance(machine):
    """What the engine knows, without counting as someone opening the window."""
    return machine.api("/v1/home?background=1")


def online(machine):
    return wait(f"{machine.role} to receive", 20,
                lambda: (a := glance(machine)["self"]["address"]) != "127.0.0.1:0" and a)


def prepare(machine):
    """Turn receiving on once, so later starts are what a normal launch is."""
    machine.start()
    machine.api("/v1/listening", {"on": True})
    address = online(machine)
    if machine.role == "mac" and address.rsplit(":", 1)[1] == OWNER_PORT:
        raise RuntimeError(f"the lab engine got port {OWNER_PORT} on this Mac; "
                           "it belongs to the owner's app. Start MeDrop on this Mac and run again")
    machine.stop()
    return address


def listing(observer, name, view=None):
    return [row["address"] for row in (view or observer.home())["nearby"] if row["name"] == name]


def appear(observer, name, start):
    """Seconds from start until each address of name is listed by an open window."""
    seen, first = {}, None
    while time.monotonic() - start < LIST_LIMIT:
        for address in listing(observer, name):
            seen.setdefault(address, round(time.monotonic() - start, 1))
            first = first or time.monotonic()
        if first and time.monotonic() - first > SECOND_ADDRESS:
            break
        time.sleep(0.1)
    rows = []
    for address, seconds in seen.items():
        reach = observer.ask("reach", address=address)
        rows.append({"via": path_of(address), "address": address, "listed_after_s": seconds,
                     "can_connect": reach["reachable"]})
        print(f"      listed after {seconds}s over {path_of(address)} at {address}; "
              f"{'connects' if reach['reachable'] else 'CANNOT CONNECT (' + reach['why'] + ')'}", flush=True)
    if len(listing(observer, name)) > 1:
        print(f"      {len(listing(observer, name))} tiles for this one device", flush=True)
    if not rows:
        print(f"      NOT listed within {LIST_LIMIT}s", flush=True)
    return rows


def vanish(observer, name, start):
    """Seconds from start until an open window no longer lists name, or None."""
    while listing(observer, name):
        if time.monotonic() - start > GONE_LIMIT:
            print(f"      STILL LISTED after {GONE_LIMIT}s", flush=True)
            return None
        time.sleep(0.25)
    seconds = round(time.monotonic() - start, 1)
    print(f"      gone after {seconds}s", flush=True)
    return seconds


def keep_open(observer, seconds):
    until = time.monotonic() + seconds
    while time.monotonic() < until:
        observer.home()
        time.sleep(0.5)


def measure(label, observer, subject, listen="auto"):
    """An open window watches the other device start, hide, show and quit."""
    print(f"-- {label}", flush=True)
    result = {"scenario": label}
    observer.start()
    try:
        keep_open(observer, SETTLE)
        print("   start to visible", flush=True)
        start = time.monotonic()
        subject.start(listen)
        result["start_to_visible"] = appear(observer, subject.name, start)
        if result["start_to_visible"] and listen == "auto":
            print("   receiving switched off to gone", flush=True)
            start = time.monotonic()
            subject.api("/v1/listening", {"on": False})
            result["off_to_gone_s"] = vanish(observer, subject.name, start)
            if result["off_to_gone_s"] is not None:
                keep_open(observer, SETTLE)
                print("   receiving switched on to visible", flush=True)
                start = time.monotonic()
                subject.api("/v1/listening", {"on": True})
                result["on_to_visible"] = appear(observer, subject.name, start)
            else:
                subject.api("/v1/listening", {"on": True})
        if result["start_to_visible"]:
            print("   quit to gone", flush=True)
            start = time.monotonic()
            subject.stop()
            result["quit_to_gone_s"] = vanish(observer, subject.name, start)
        return result
    finally:
        subject.stop()
        observer.stop()


def measure_window(label, observer, subject, listen="auto"):
    """Both have been running with no window open; then one is opened."""
    print(f"-- {label}\n   window open to visible", flush=True)
    subject.start(listen)
    observer.start()
    try:
        online(observer)
        time.sleep(SETTLE + 10)
        known = bool(listing(observer, subject.name, glance(observer)))
        print(f"      known before the window opened: {'yes' if known else 'no'}", flush=True)
        start = time.monotonic()
        rows = appear(observer, subject.name, start)
        return {"scenario": label, "known_before": known, "window_to_visible": rows}
    finally:
        subject.stop()
        observer.stop()


def send(sender, receiver, label, pontus, mac_ips):
    payload = sender.ask("payload", name=f"{sender.role}-to-{receiver.role}.bin", size=PAYLOAD)
    name = Path(payload["path"]).name
    peer = next(p["name"] for p in sender.home()["people"] if p["name"] == receiver.name)
    before = {row["id"] for row in sender.home()["sending"]}
    start = time.monotonic()
    sender.api("/v1/send", {"peer": peer, "kind": "file", "paths": [payload["path"]]})
    moved = {}  # bytes by connection to the Mac, as pontus counts them

    def sample():
        for remote, count in pontus.ask("connections").items():
            if remote.rsplit(":", 1)[0] in mac_ips:
                moved[remote] = max(count, moved.get(remote, 0))

    def done():
        sample()
        for row in sender.home()["sending"]:
            if row["id"] in before:
                continue
            if row["state"] in ("declined", "failed", "cancelled"):
                raise RuntimeError(f"send {label}: {row['state']} {row.get('error')}")
            return row["state"] == "done"

    wait(f"send {label}", 300, done)
    seconds = round(time.monotonic() - start, 1)
    item = wait(f"{label} to show as received", 30,
                lambda: next((i for i in receiver.home()["received"] if i["name"] == name), None))
    if receiver.ask("sha", path=item["path"])["sha256"] != payload["sha256"]:
        raise RuntimeError(f"send {label}: received file differs")
    routes = {}
    for remote, count in moved.items():
        routes[path_of(remote)] = routes.get(path_of(remote), 0) + count
    routes = {path: count >> 20 for path, count in routes.items()}
    print(f"   {label}: {PAYLOAD >> 20} MB arrived intact in {seconds}s; MB seen on each path: {routes}", flush=True)
    return {"direction": label, "bytes": PAYLOAD, "seconds": seconds, "intact": True, "mb_by_path": routes}


def try_pair(starter, other, address):
    starter.api("/v1/pair/nearby/start", {"address": address, "name": other.name})

    def settled():
        state = starter.home().get("pairing") or {}
        return state if state.get("state") in ("compare", "failed", "declined") else None

    return wait("pairing to start", 40, settled)


def pair_and_send(mac, pontus, pontus_hotspot, mac_tailnet):
    print("-- pair and send (both running)", flush=True)
    result = {}
    mac.start()
    pontus.start()
    try:
        mac_address = online(mac)
        online(pontus)
        start = time.monotonic()
        state = try_pair(mac, pontus, pontus_hotspot)
        result["mac_starts_pairing_over_hotspot"] = {
            "state": state["state"], "reason": state.get("reason", ""),
            "seconds": round(time.monotonic() - start, 1)}
        print(f"   Mac starts pairing to {pontus_hotspot}: {state['state']} {state.get('reason', '')}", flush=True)
        mac.api("/v1/pair/nearby/cancel", {"id": state["id"]})
        pontus_view = pontus.home().get("pairing")
        if pontus_view:
            pontus.api("/v1/pair/nearby/cancel", {"id": pontus_view["id"]})
        start = time.monotonic()
        ours = try_pair(pontus, mac, mac_address)
        if ours["state"] != "compare":
            raise RuntimeError(f"pontus could not pair to the Mac: {ours}")
        theirs = wait("the code on the Mac", 20, lambda: (s := mac.home().get("pairing"))
                      and s["state"] == "compare" and s)
        if ours["code"] != theirs["code"]:
            raise RuntimeError("the two codes differ")
        pontus.api("/v1/pair/nearby/confirm", {"id": ours["id"], "mode": "automatic"})
        mac.api("/v1/pair/nearby/confirm", {"id": theirs["id"], "mode": "automatic"})
        wait("both to list each other", 20, lambda: all(
            any(p["name"] == b.name for p in a.home()["people"]) for a, b in ((mac, pontus), (pontus, mac))))
        result["pontus_starts_pairing_over_hotspot"] = {"seconds": round(time.monotonic() - start, 1)}
        print(f"   pontus starts pairing to the Mac: paired in {result['pontus_starts_pairing_over_hotspot']['seconds']}s"
              " (both confirmed by the script, codes matched)", flush=True)
        mac_ips = {mac_address.rsplit(":", 1)[0], *mac_tailnet}
        result["sends"] = [send(pontus, mac, "pontus to Mac", pontus, mac_ips),
                           send(mac, pontus, "Mac to pontus", pontus, mac_ips)]
    finally:
        pontus.stop()
        mac.stop()
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--root", required=True, type=Path)
    parser.add_argument("--pontus-hotspot", required=True)
    parser.add_argument("--pontus-tailnet", required=True)
    parser.add_argument("--label", required=True)
    parser.add_argument("remote", nargs="+", help="command that starts agent.py on pontus")
    args = parser.parse_args()
    tag = secrets.token_hex(2)
    here = Path(__file__).resolve().parent
    pontus = Machine("pontus", f"labpontus-{tag}", args.remote)
    mac = Machine("mac", f"labmac-{tag}", [sys.executable, "-I", str(here / "agent.py"),
                                           "--bin", str(args.root / "bin"), "--root", str(args.root)])
    report = {"ref": args.label, "discovery": []}
    try:
        print("-- first start on both (turns receiving on)", flush=True)
        pontus_address = prepare(pontus)
        mac_address = prepare(mac)
        print(f"   Mac lab engine {mac_address}, pontus lab engine {pontus_address}", flush=True)
        if pontus_address.rsplit(":", 1)[1] != OWNER_PORT:
            print(f"   note: {OWNER_PORT} is not free on pontus", flush=True)
        tailnet = f"{args.pontus_tailnet}:{OWNER_PORT}"
        for label, observer, subject, listen in (
                ("Mac watches pontus", mac, pontus, "auto"),
                ("pontus watches the Mac", pontus, mac, "auto"),
                ("Mac watches pontus, tailnet only", mac, pontus, tailnet)):
            report["discovery"].append(measure_window(label, observer, subject, listen))
            report["discovery"].append(measure(label, observer, subject, listen))
        mac_tailnet = subprocess.run(
            ["/Applications/Tailscale.app/Contents/MacOS/Tailscale", "ip", "-4"],
            capture_output=True, text=True, timeout=15).stdout.split()
        if mac_tailnet:
            pontus.start()
            held = pontus.ask("reach", address=f"{mac_tailnet[0]}:{OWNER_PORT}")["reachable"]
            pontus.stop()
            why = (f"pontus only looks for MeDrop on port {OWNER_PORT} over the tailnet, and on this Mac "
                   f"{mac_tailnet[0]}:{OWNER_PORT} {'is answered by the owner' + chr(39) + 's app' if held else 'does not answer'};"
                   " the lab engine has another port")
            report["tailnet_pontus_watches_mac"] = "not measured: " + why
            print(f"-- pontus watches the Mac, tailnet only: not measured\n   {why}", flush=True)
        report["pairing"] = pair_and_send(mac, pontus, args.pontus_hotspot + ":" + OWNER_PORT, mac_tailnet)
    finally:
        for machine in (mac, pontus):
            machine.close()
        (args.root / "result.json").write_text(json.dumps(report, indent=2) + "\n")
        print(f"-- result: {args.root / 'result.json'}", flush=True)


if __name__ == "__main__":
    try:
        main()
    except KeyboardInterrupt:
        sys.exit(130)
    except RuntimeError as error:
        sys.exit(f"lab: {error}")
