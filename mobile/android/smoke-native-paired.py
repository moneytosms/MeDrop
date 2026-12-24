#!/usr/bin/env python3
"""Disposable hosted AVD only; real two-way native text/file transfer and explicit Android SAF export."""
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
import subprocess
import tempfile
import time
from urllib.parse import parse_qs, urlsplit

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
TO_HOST = b"MeDrop synthetic guest-to-host 7f31"
TO_GUEST = b"MeDrop synthetic host-to-guest c209"
INCOMING_FILE = "medrop-ci-inbound.bin"
OUTGOING_FILE = "medrop-ci-outbound.bin"
INCOMING_BYTES = bytes(range(256)) * 16 + b"\x00\xff\x18"
OUTGOING_BYTES = bytes(reversed(range(256))) * 8 + b"\x00\xc4"
SAF_PACKAGES = {"com.android.documentsui", "com.google.android.documentsui"}
DOWNLOAD = "/sdcard/Download/"

def validated_receipt_path(raw,name,pin):
    """Read only the exact synthetic receipt beneath the verified peer pin."""
    require(re.fullmatch(r"[0-9a-f]{64}",pin) is not None,"invalid peer pin")
    require(name in ("text.txt",INCOMING_FILE),"unexpected fixture name")
    names=[p for p in raw.decode().splitlines() if p.rsplit("/",1)[-1]==name]
    if not names: return None
    require(len(names)==1 and re.fullmatch(r"files/engine/inbox/"+pin+r"/[0-9a-f]{64}-0/"+re.escape(name),names[0]),
            "unexpected synthetic inbox path")
    return names[0]


def receipt_action(tree,name,action):
    parents={child:parent for parent in tree.iter() for child in parent}
    names=[n for n in tree.iter("node") if n.get("package")==PACKAGE and n.get("text")==name]
    require(len(names)<=1,"ambiguous receipt label")
    if not names: return None
    cur=names[0]
    while cur is not None and cur.tag=="node" and cur.get("package")==PACKAGE:
        matches=[n for n in cur.iter("node") if n.get("package")==PACKAGE and
                 action in (n.get("text"),n.get("content-desc"))]
        if len(matches)>1: break
        if len(matches)==1:
            # Do not climb into the global scroll container; a different
            # receipt's action might be the only currently visible action.
            if cur.get("scrollable")=="true": break
            button=matches[0]
            while button.get("clickable")!="true" and button!=cur:
                button=parents.get(button)
                if button is None: break
            if button is not None and button.get("clickable")=="true" and button.get("enabled")=="true":
                return button
        cur=parents.get(cur)
    return None


def saf_control(tree,labels):
    parents={child:parent for parent in tree.iter() for child in parent}
    matches=[n for n in tree.iter("node") if n.get("package") in SAF_PACKAGES and
             any(label in (n.get("text"),n.get("content-desc")) for label in labels)]
    buttons=[]
    for n in matches:
        cur=n
        while cur is not None and cur.tag=="node" and cur.get("package") in SAF_PACKAGES:
            if cur.get("clickable")=="true" and cur.get("enabled")=="true":
                if cur not in buttons: buttons.append(cur)
                break
            cur=parents.get(cur)
    require(len(buttons)<=1,"ambiguous system document picker control")
    return buttons[0] if buttons else None


class UI:
    def __init__(self, adb):
        self.adb = adb
    def tree(self):
        self.adb("shell", "uiautomator", "dump", native.UI_FILE)
        return native.parse_ui(self.adb("exec-out", "head", "-c", str(native.MAX_UI_BYTES+1), native.UI_FILE))
    def find(self, label, direction=None, predicate=None):
        for _ in range(16 if direction else 8):
            tree = self.tree()
            if predicate:
                nodes = [n for n in tree.iter("node") if n.get("package")==PACKAGE and predicate(n)]
                require(len(nodes)<=1, f"ambiguous {label}")
                match = (nodes[0], nodes[0]) if nodes else None
            else:
                match = native.find_control(tree, label)
            if match:
                return match
            if direction:
                containers = [n for n in tree.iter("node") if n.get("package")==PACKAGE and n.get("scrollable")=="true"]
                require(len(containers)==1, f"scroll container missing for {label}")
                a,b,c,d = native.bounds(containers[0])
                x=str((a+c)//2); top=str((3*b+d)//4); bot=str((b+3*d)//4)
                first,last=(top,bot) if direction=="up" else (bot,top)
                self.adb("shell","input","swipe",x,first,x,last,"350")
            time.sleep(.25)
        raise RuntimeError(f"missing {label}")
    def point(self,node):
        a,b,c,d=native.bounds(node)
        self.adb("shell","input","tap",str((a+c)//2),str((b+d)//2))
    def tap(self,label,direction=None):
        _,target=self.find(label,direction)
        require(target.get("enabled")=="true" and target.get("clickable")=="true", f"inactive {label}")
        self.point(target)
    def disabled(self,label,direction=None):
        node,target=self.find(label,direction)
        require(node.get("enabled")=="false" or target.get("enabled")=="false", f"{label} enabled before consent")
    def enter(self,label,value):
        require(re.fullmatch(r"[a-zA-Z0-9 .:-]+",value), "unsafe synthetic input")
        self.find(label,"down")
        # Tap the actual editable node rather than a potentially clickable
        # outer Compose parent or its floating label. Verify exact focus.
        def locate():
            tree=self.tree()
            parents={child:parent for parent in tree.iter() for child in parent}
            labels=[n for n in tree.iter("node") if n.get("package")==PACKAGE and label in
                    (n.get("text"),n.get("content-desc"))]
            edit=[n for n in tree.iter("node") if n.get("package")==PACKAGE and
                  n.get("class")=="android.widget.EditText"]
            for node in labels:
                current=node
                while current is not None:
                    if current in edit: return current
                    descendants=[n for n in current.iter("node") if n in edit]
                    if len(descendants)==1: return descendants[0]
                    current=parents.get(current)
                    if current is None or current.tag!="node": break
            # A floating label may be a sibling exposed independently by
            # Compose accessibility. Match only an overlapping edit control.
            if len(labels)==1:
                x1,y1,x2,y2=native.bounds(labels[0])
                matches=[]
                for node in edit:
                    a,b,c,d=native.bounds(node)
                    if a<=x1<c and b<=y1<d and x2<=c: matches.append(node)
                if len(matches)==1: return matches[0]
            return None
        field=host.eventually(locate,f"editable {label} could not be located",timeout=15)
        self.point(field)
        def focused():
            nodes=[n for n in self.tree().iter("node") if n.get("package")==PACKAGE and
                   n.get("class")=="android.widget.EditText" and n.get("focused")=="true"]
            require(len(nodes)<=1,"ambiguous focused edit field")
            return nodes[0] if nodes else None
        active=host.eventually(focused,f"{label} field did not focus",timeout=12)
        # Field is fresh and expected empty, apart from Compose's hint text.
        current=active.get("text","")
        require(current in ("",label),f"{label} focus pointed to unexpected nonempty control")
        self.adb("shell","input","text",value.replace(" ","%s"))
        def exact():
            n=focused()
            return n is not None and n.get("text","")==value
        try:
            host.eventually(exact,f"entered {label} did not match synthetic input",timeout=16)
        except RuntimeError:
            # Report only structural/character-count evidence, not a pin or UI raw data.
            n=focused()
            actual=n.get("text","") if n is not None else ""
            print(f"Field diagnostic: {label}; focused={n is not None}; observed_len={len(actual)}; expected_len={len(value)}; label_only={actual==label}; colon_present={':' in actual}",flush=True)
            raise
        # Inspect the system IME state; dismiss only a shown keyboard.
        ime=self.adb("shell","dumpsys","input_method")
        if re.search(rb"(?:mInputShown|mIsInputViewShown|isInputViewShown|mShowRequested)=true",ime):
            self.adb("shell","input","keyevent","KEYCODE_BACK")
        time.sleep(.5)
        print("Paired smoke: verified exact "+label+" entry",flush=True)
    def status(self):
        node,_=self.find("default loopback fingerprint","down",
                         lambda n: re.fullmatch(r"127\.0\.0\.1:49821\s+[0-9a-fA-F]{64}",n.get("text","")) is not None)
        return node.get("text").split()[-1].lower()

    def tap_card_action(self, name, action):
        # Select an action only within the exact incoming receipt.
        for _ in range(12):
            button=receipt_action(self.tree(),name,action)
            if button is not None:
                self.point(button)
                return
            containers=[n for n in self.tree().iter("node") if n.get("package")==PACKAGE and n.get("scrollable")=="true"]
            require(len(containers)==1,"receipt scroll container unavailable")
            a,b,c,d=native.bounds(containers[0]); x=str((a+c)//2)
            self.adb("shell","input","swipe",x,str((b+3*d)//4),x,str((3*b+d)//4),"350")
        raise RuntimeError("exact receipt action unavailable")

    def saf_find(self, labels, optional=False):
        for _ in range(4 if optional else 10):
            button=saf_control(self.tree(),labels)
            if button is not None: return button
            time.sleep(.4)
        if optional: return None
        raise RuntimeError("expected system document picker control unavailable")

    def saf_downloads(self):
        drawer=self.saf_find(("Show roots","Open navigation drawer","Show navigation drawer"))
        self.point(drawer)
        self.point(self.saf_find(("Downloads",)))
        # A selected local Downloads root is required; never choose cloud,
        # another provider or an arbitrary location.
        def local_root():
            return any(n.get("package") in SAF_PACKAGES and n.get("text")=="Downloads"
                       for n in self.tree().iter("node"))
        host.eventually(local_root,"system Downloads destination not visible",timeout=20)

    def saf_export(self, name, payload):
        path=DOWNLOAD+name
        self.adb("shell","test","!","-e",path)
        self.saf_downloads()
        require(any(n.get("package") in SAF_PACKAGES and n.get("class")=="android.widget.EditText"
                    and n.get("text")==name for n in self.tree().iter("node")),
                "system save filename did not match exact receipt")
        self.point(self.saf_find(("Save","SAVE")))
        native.verify_process_alive(self.adb, diagnostic=True)
        def exported():
            # App must return from SAF and create the exact synthetic file.
            tree=self.tree()
            if not any(n.get("package")==PACKAGE for n in tree.iter("node")):
                return None
            try:
                return self.adb("exec-out","head","-c",str(len(payload)+1),path)
            except RuntimeError:
                return None
        host.require_equal(payload,host.eventually(exported,"SAF export missing",timeout=45))
        print("PASS explicit Android SAF Save as SHA256 "+hashlib.sha256(payload).hexdigest(),flush=True)
        self.adb("shell","rm","-f","--",path)

    def saf_choose(self,name):
        self.saf_downloads()
        self.point(self.saf_find((name,)))
        # Single selection normally returns directly; some picker versions
        # retain an explicit Open button. Confirm only a system Open control.
        if any(n.get("package") in SAF_PACKAGES for n in self.tree().iter("node")):
            button=self.saf_find(("Open","OPEN","Select"),optional=True)
            if button is not None: self.point(button)

def private_card_claim_port(raw, expected_endpoint, expected_pin):
    """Inspect only the fresh synthetic card in memory. Never emit its secret."""
    require(len(raw) <= 1024, "synthetic private pairing card too long")
    try:
        uri=urlsplit(raw)
        values=parse_qs(uri.query, strict_parsing=True, keep_blank_values=True)
        required={"v","name","addr","sha256","code","exp","claim_addr"}
        require(uri.scheme=="deviceshare" and uri.netloc=="pair" and not uri.path and not uri.fragment and
                set(values)==required and all(len(v)==1 for v in values.values()), "invalid synthetic private card")
        require(values["v"]==["3"] and values["addr"]==[expected_endpoint] and values["sha256"]==[expected_pin],
                "private card does not match the selected listener and identity")
        host_part, raw_port=values["claim_addr"][0].rsplit(":",1)
        port=int(raw_port)
        require(host_part==expected_endpoint.rsplit(":",1)[0] and 1<=port<=65535 and port!=49821,
                "temporary claim listener is not confined to selected private address")
        return port
    except (ValueError, TypeError, KeyError):
        raise RuntimeError("invalid synthetic private pairing data") from None


def verify_private_network_pairing(adb, ui, proposed, pid, picker_open=False):
    """Activate only an address assigned to the disposable guest, prove QR lease closes on Back."""
    assigned_raw=adb("shell","ip","-4","addr","show").decode()
    assigned={str(ipaddress.IPv4Address(x)) for x in re.findall(r"\binet (\d+\.\d+\.\d+\.\d+)/",assigned_raw)}
    endpoint=next((x for x in proposed if x.endswith(":49821") and x.rsplit(":",1)[0] in assigned
                   and ipaddress.IPv4Address(x.rsplit(":",1)[0]).is_private
                   and not ipaddress.IPv4Address(x.rsplit(":",1)[0]).is_loopback),None)
    require(endpoint is not None,"no assigned private IPv4 option in the fresh emulator")
    ip=endpoint.rsplit(":",1)[0]
    def probe(address,port=49821):
        require(address==ip or address=="127.0.0.1","non-fixture probe prohibited")
        require(type(port) is int and 1<=port<=65535,"invalid fixture port")
        return adb("shell",f"if toybox nc -z -w 1 {address} {port} >/dev/null 2>&1; then echo open; else echo closed; fi").strip()
    if not picker_open:
        ui.tap("Enable","down")
    ui.tap("Start on "+endpoint)
    ui.find("Ready to receive")
    ui.tap("Settings")
    current,_=ui.find("exact assigned private listener and identity","down",predicate=lambda n:
        re.fullmatch(re.escape(endpoint)+r"\s+[0-9a-fA-F]{64}",n.get("text","")) is not None)
    pin=current.get("text").split()[-1].lower()
    require(probe(ip)==b"open" and probe("127.0.0.1")==b"closed","private bind is not confined to its selected address")
    ui.tap("Devices")
    ui.find("No devices found")
    ui.tap("Add device")
    ui.find("Scan QR")
    ui.tap("My pairing QR")
    ui.find("Show my one-time QR")
    require(native.find_control(ui.tree(),"One-time private pairing QR code") is None,
            "private QR created without explicit user action")
    ui.tap("Show my one-time QR")
    ui.find("One-time private pairing QR code","down")
    ui.tap("Show card text","down")
    card,_=ui.find("fresh synthetic card text","down",predicate=lambda n:
        n.get("class")=="android.widget.EditText" and n.get("text","").startswith("deviceshare://pair?"))
    claim_port=private_card_claim_port(card.get("text",""),endpoint,pin)
    require(probe(ip,claim_port)==b"open" and probe("127.0.0.1",claim_port)==b"closed",
            "temporary QR claim socket is not confined to its private address")
    # Back closes the review/lease; don't reveal the code in screenshots or logs.
    ui.tap("Back")
    ui.find("No devices found")
    host.eventually(lambda:probe(ip,claim_port)==b"closed","private QR listener survived Back",timeout=20)
    require(probe(ip)==b"open","closing pairing interrupted the transfer listener")
    ui.tap("Stop")
    ui.find("Sharing paused")
    host.eventually(lambda:probe(ip)==b"closed","private listener survived Stop",timeout=20)
    verify_stopped_synthetic_metadata(adb,0,0,expected_peers=0)
    native.verify_process_alive(adb,pid,diagnostic=True)
    ui.tap("Settings")
    ui.tap("Use loopback only","down")
    ui.find("127.0.0.1:49821","up")
    ui.tap("Devices")
    ui.find("Sharing paused")
    print("PASS actual selected private listener, explicit QR claim listener, Back cancellation, zero trust/jobs/inbox, loopback restored",flush=True)
    return pin


def capture_dark_and_scaled_ui(adb, ui, pid):
    """Only the disposable synthetic runner; restore both system settings before transport tests."""
    if not os.environ.get("MEDROP_UI_SCREENSHOTS"):
        return
    try:
        original_scale=adb("shell","settings","get","system","font_scale").decode().strip()
        original_mode=adb("shell","cmd","uimode","night").decode().strip()
    except RuntimeError:
        print("Dark/scaled screenshot setup unavailable on this AVD",flush=True)
        return
    mode=re.search(r"Night mode:\s*(yes|no|auto|custom)\b", original_mode)
    if not mode or not re.fullmatch(r"(?:null|\d+(?:\.\d+)?)",original_scale):
        print("Dark/scaled screenshot setup unsupported by this AVD",flush=True)
        return
    try:
        adb("shell","cmd","uimode","night","yes")
        adb("shell","settings","put","system","font_scale","1.3")
        time.sleep(1.5)
        require("Night mode: yes" in adb("shell","cmd","uimode","night").decode() and
                adb("shell","settings","get","system","font_scale").decode().strip()=="1.3",
                "dark/scaled configuration did not apply")
        ui.find("Sharing paused")
        ui.find("Add device","down")
        native.capture_ui(adb,"12-dark-scaled-devices")
        ui.tap("Send")
        ui.disabled("Send now")  # fixed CTA must remain reachable at larger text
        native.capture_ui(adb,"13-dark-scaled-send")
        ui.tap("Devices")
        ui.tap("Add device","down")
        ui.find("Scan QR","down")
        native.capture_ui(adb,"14-dark-scaled-pair")
        # Leave the child Pair screen using its actual Back action while the
        # current configuration is stable. Recreating the activity then
        # returns to Devices; do not tap an already selected tab during that
        # lifecycle transition (the accessibility node can be inactive).
        ui.tap("Back")
        ui.find("Settings")
    finally:
        if original_scale=="null": adb("shell","settings","delete","system","font_scale")
        else: adb("shell","settings","put","system","font_scale",original_scale)
        adb("shell","cmd","uimode","night",mode.group(1))
        time.sleep(1.5)
    ui.find("Settings")
    ui.find("Sharing paused")
    native.verify_process_alive(adb,pid,diagnostic=True)
    print("PASS synthetic dark theme and 1.3x text Send/Pair reachability; restored settings",flush=True)


def verify_tailnet_suggestions(ui, cli, guest_pin):
    """Synthetic source executable, actual authenticated transport and native
    UI. Discovery is not permission to connect or send to the suggested IP."""
    ui.tap("Find Tailscale devices","down")
    ui.tap(host.HOST_PEER)
    ui.find("Tailscale suggestions unavailable","down")
    require(native.find_control(ui.tree(),"Fixture Tailnet Peer") is None, "denied source disclosed hints")
    cli("networks","--tailscale-share","Android","--fingerprint",guest_pin)
    # Refresh follows explicit local source choice. No external target is dialled.
    ui.tap("Refresh devices","up")
    host.eventually(lambda: native.find_control(ui.tree(),"Fixture Tailnet Peer") is not None,
                    "granted synthetic Tailscale candidate never appeared",timeout=45)
    tree=ui.tree()
    require(not any("Device paired on this phone." in n.get("text","") for n in tree.iter("node")),
            "obsolete pairing notice remained after authenticated source query")
    require(not any("100.64.255.254:49821" in n.get("text","") for n in tree.iter("node")),
            "raw endpoint cluttered device list")
    native.capture_ui(ui.adb,"15-tailnet-candidate")
    ui.tap("Fixture Tailnet Peer","down")
    ui.find("exact untrusted candidate address","down",predicate=lambda n:
            n.get("class")=="android.widget.EditText" and n.get("text")=="100.64.255.254:49821")
    ui.find("Verified full fingerprint","down")
    ui.disabled("Trust verified peer","down")
    require(len(cli("peers")) == 1, "candidate changed source trust")
    ui.tap("Back","up")
    cli("networks","--tailscale-unshare","Android","--fingerprint",guest_pin)
    ui.tap("Refresh devices","up")
    ui.find("Tailscale suggestions unavailable","down")
    require(native.find_control(ui.tree(),"Fixture Tailnet Peer") is None, "revocation left stale hints")
    ui.tap("Tailscale source","down")
    ui.tap("Turn off")
    print("PASS native paired-source Tailscale suggestions grant, exact untrusted review, revoke clears hints",flush=True)


def verify_home_receiving_toggle(adb, ui, pid):
    """Turning Receiving on from Home opens only assigned private addresses, never mobile data; off closes them."""
    ui.find("Sharing paused", "up")
    ui.tap("Back", "up")
    ui.find("Receiving is off")
    ips = native.private_ipv4s(adb)
    require(bool(ips), "no assigned private IPv4 address on emulator")
    for ip in ips:
        require(native.tcp_probe(adb, ip) == b"closed", "private port open while Receiving is off")
    require(native.tcp_probe(adb, "127.0.0.1") == b"closed", "loopback port open in auto mode")
    ui.tap("Receiving is off")

    def only_local_open():
        # Android drops mobile data once Wi-Fi is ready, so look again each time.
        local = native.private_ipv4s(adb, native.cellular_ifaces(adb))
        return bool(local) and all(
            native.tcp_probe(adb, ip) == (b"open" if ip in local else b"closed")
            for ip in native.private_ipv4s(adb)
        ) and native.tcp_probe(adb, "127.0.0.1") == b"closed"

    try:
        host.eventually(
            only_local_open,
            "Home Receiving on did not open only assigned private addresses",
            timeout=20,
        )
    except RuntimeError:
        states = {ip: native.tcp_probe(adb, ip).decode(errors="replace") for ip in ips}
        lb = native.tcp_probe(adb, "127.0.0.1").decode(errors="replace")
        off_visible = native.find_control(ui.tree(), "Receiving is off") is not None
        cellular = sorted(native.cellular_ifaces(adb))
        print(f"Home Receiving diagnostic: private={states}; mobile={cellular}; loopback={lb}; off_visible={off_visible}", flush=True)
        raise
    host.eventually(
        lambda: native.find_control(ui.tree(), "Receiving is off") is None,
        "Home UI did not reflect Receiving is on",
        timeout=10,
    )
    native.capture_ui(adb, "16-home-receiving-on")
    ui.tap("Settings")
    ui.find("Receiving")
    ui.tap("Receiving")
    host.eventually(
        lambda: all(native.tcp_probe(adb, ip) == b"closed" for ip in ips)
        and native.tcp_probe(adb, "127.0.0.1") == b"closed",
        "Home Receiving off did not close private listeners",
        timeout=20,
    )
    ui.tap("Advanced", "down")
    ui.find("Ready to send")
    ui.tap("Stop", "up")
    ui.find("Sharing paused", "up")
    native.verify_process_alive(adb, pid, diagnostic=True)
    print("PASS home Receiving opens only assigned private addresses and closes on off", flush=True)


def exercise(adb,args):
    ui=UI(adb)
    pid=native.verify_process_alive(adb)
    verify_home_receiving_toggle(adb,ui,pid)
    args.proof["home_receiving_private_only"]=True
    capture_dark_and_scaled_ui(adb,ui,pid)
    print("Paired smoke: initial app and default listener",flush=True)
    ui.find("Sharing paused","up")
    ui.tap("Enable","down")
    ui.find("Receive on your network")
    # On this fresh AVD, the picker must offer only real numeric private endpoints.
    chooser = ui.tree()
    proposed = [n.get("text", "").removeprefix("Start on ") for n in chooser.iter("node")
                if n.get("package") == PACKAGE and n.get("text", "").startswith("Start on ")]
    private4 = tuple(ipaddress.IPv4Network(x) for x in ("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10"))
    require(bool(proposed), "assigned private endpoint not offered")
    for endpoint in proposed:
        host_part, port = endpoint.rsplit(":", 1)
        ip = ipaddress.ip_address(host_part.strip("[]"))
        require(port == "49821" and (any(ip in network for network in private4) if ip.version == 4
                else ip in ipaddress.IPv6Network("fc00::/7")), "unsafe network chooser endpoint")
    native.capture_ui(adb, "11-private-network-choice")
    ui.tap("Cancel")
    ui.find("Sharing paused")
    print("PASS private network choices, explicit cancellation did not start sharing", flush=True)
    ui.tap("Find devices","down")
    ui.find("Ready to send","up")
    ui.tap("Enable","down")
    ui.find("Stop and choose network")
    ui.tap("Stop and choose network")
    ui.find("Start on "+next(x for x in proposed if "." in x))
    private_pin=verify_private_network_pairing(adb,ui,proposed,pid,picker_open=True)
    ui.tap("Settings")
    ui.find("127.0.0.1:49821","down")
    ui.tap("Devices")
    ui.tap("Find devices","down")
    ui.find("Ready to send","up")
    ui.tap("Settings")
    guest_pin=ui.status()
    require(guest_pin==private_pin,"identity changed when restoring loopback")
    # Independent socket probe only against the disposable emulator's own
    # assigned RFC1918 IPv4 endpoints. No scans, public hosts, or real LAN.
    try:
        interfaces=adb("shell","ip","-4","addr","show").decode()
        ips=[str(ipaddress.IPv4Address(x)) for x in re.findall(r"\binet (\d+\.\d+\.\d+\.\d+)/",interfaces)]
        ips=[x for x in ips if any(ipaddress.IPv4Address(x) in ipaddress.IPv4Network(net)
              for net in ("10.0.0.0/8","172.16.0.0/12","192.168.0.0/16"))]
        def probe(address):
            require(address=="127.0.0.1" or address in ips,"non-fixture probe prohibited")
            return adb("shell",f"if toybox nc -z -w 1 {address} 49821 >/dev/null 2>&1; then echo open; else echo closed; fi").strip()
        supported=probe("127.0.0.1")==b"open"
    except (RuntimeError,ValueError,subprocess.SubprocessError):
        supported=False
        ips=[]
    if supported and ips:
        require(all(probe(address)==b"closed" for address in ips),"unexpected off-loopback listener")
        args.proof["loopback_only"]=True
        print("PASS actual guest loopback socket reachable; all assigned private IPv4 endpoints refused TCP",flush=True)
    else:
        args.proof["loopback_only"]=False
        print("Socket probe unsupported by emulator shell; engine-reported bind address checked only",flush=True)
    require(supported and bool(ips),"actual loopback-only socket probe unavailable")
    args.proof["verified_loopback_bind"]=True
    ui.tap("Devices")
    ui.find("No devices found","down")
    with tempfile.TemporaryDirectory(prefix="medrop-paired-ci-") as temp:
        state=Path(temp)/"host"
        fixture=Path(temp)/"tailscale"
        fixture.write_text("#!/bin/sh\n[ \"$1\" = status ] && [ \"$2\" = --json ] || exit 1\n" +
            "printf '%s\\n' '{\"BackendState\":\"Running\",\"Peer\":{\"fixture\":{\"HostName\":\"Fixture Tailnet Peer\",\"Online\":true,\"TailscaleIPs\":[\"100.64.255.254\"]}}}'\n")
        fixture.chmod(0o700)
        with host.host_daemon(str(args.daemon.resolve()),state,env={**os.environ,"PATH":str(Path(temp))+os.pathsep+os.environ["PATH"]}):
            def cli(*parts):
                return json.loads(host.output(str(args.cli.resolve()),"--state",str(state),*parts))
            local=cli("status")
            host_pin=host.fingerprint(local["fingerprint"])
            host_endpoint=host.alias_for(local["address"])
            require(host_pin!=guest_pin,"distinct identities required")
            require(not cli("peers") and not cli("inbox"),"host not fresh")
            forwarded=adb("forward","--no-rebind","tcp:0","tcp:49821").decode().strip()
            require(re.fullmatch(r"[0-9]{1,5}",forwarded) and 0<int(forwarded)<65536,"bad loopback forward")
            listeners=host.output("ss","-H","-ltn").decode().splitlines()
            forwarded_listeners=[line.split()[3] for line in listeners
                                 if len(line.split())>=5 and line.split()[3].endswith(":"+forwarded)]
            require(forwarded_listeners and all(x.rsplit(":",1)[0] in ("127.0.0.1","[::1]") for x in forwarded_listeners),
                    "ADB forward did not bind only loopback")
            args.proof["host_forward_loopback_only"]=True
            try:
                cli("pair","Android",f"127.0.0.1:{forwarded}",guest_pin)
                peers=cli("peers")
                require(len(peers)==1 and peers[0]["fingerprint"]==guest_pin,"host did not pin exact guest")
                ui.find("No devices found", "up")
                # The sender may connect, but no receiver trusts it solely due to loopback.
                ui.tap("Send")
                ui.disabled("Send now","down")
                ui.tap("Devices")
                args.proof["one_sided_no_trust"]=True
                print("Paired smoke: one-sided host trust did not trust Android peer",flush=True)
                ui.tap("Add device","down")
                ui.tap("Enter address or import QR","down")
                ui.enter("Peer name",host.HOST_PEER)
                ui.enter("Peer host and port",host_endpoint)
                ui.enter("Verified full fingerprint",host_pin)
                ui.disabled("Trust verified peer","down")
                ui.tap("I verified the full fingerprint through a trusted channel.","up")
                ui.tap("Trust verified peer","down")
                ui.find(host.HOST_PEER,"down")
                native.capture_ui(adb, "08-paired-devices")
                verify_tailnet_suggestions(ui, cli, guest_pin)
                ui.tap(host.HOST_PEER,"down")
                ui.find("Trusted · delivery not yet confirmed")
                ui.disabled("Send now")  # sticky CTA is visible before any scroll
                native.capture_ui(adb, "09-focused-send")
                ui.enter("Text or link",TO_HOST.decode())
                ui.tap("Send now","down")
                receipt=host.eventually(lambda: (cli("inbox") or [None])[0],
                                       "Android text never reached host",timeout=60)
                require(len(cli("inbox"))==1 and receipt["sender"]=="Android" and receipt["kind"]=="text","unexpected host receipt")
                stored=(state/receipt["path"]).resolve()
                require(stored.is_relative_to(state/"inbox"),"unsafe host receipt path")
                host.require_equal(TO_HOST,stored.read_bytes())
                args.proof["explicit_mutual_pin"]=True
                args.proof["text_android_to_host_sha256"]=hashlib.sha256(TO_HOST).hexdigest()
                print("PASS Android-to-host native text SHA256 "+args.proof["text_android_to_host_sha256"],flush=True)
                def wait_guest_receipt(job,name,payload):
                    job_id=job.get("id","")
                    require(re.fullmatch(r"[0-9a-f]{64}",job_id) is not None,"invalid synthetic host job ID")
                    require(job.get("target_fingerprint")==guest_pin and job.get("peer")=="Android",
                            "host job did not use exact pinned guest")
                    require(name in ("text.txt",INCOMING_FILE),"unexpected synthetic receive name")
                    expected=f"files/engine/inbox/{host_pin}/{job_id}-0/{name}"
                    prior=None
                    def observe():
                        nonlocal prior
                        native.verify_process_alive(adb,pid,diagnostic=True)
                        jobs=[j for j in cli("queue") if j.get("id")==job_id]
                        require(len(jobs)==1,"synthetic host queue job missing")
                        current=jobs[0]
                        status=current.get("status","")
                        require(status in {"queued","sending","failed","complete","cancelled","paused"},
                                "unexpected host job status")
                        raw_error=current.get("error","")
                        match=re.fullmatch(r"receiver (?:PUT )?status \d{3}(?: \([a-z ]{1,64}\))?",raw_error)
                        error=match.group() if match else ("waiting for recipient approval" if raw_error=="waiting for recipient approval"
                                  else "other transport error (redacted)" if raw_error else "none")
                        inbox_raw=adb("exec-out","run-as",PACKAGE,"find","files/engine/inbox","-type","f")
                        partial_raw=adb("exec-out","run-as",PACKAGE,"find","files/engine/.partial","-type","f")
                        paths=inbox_raw.decode().splitlines()
                        partial=partial_raw.decode().splitlines()
                        direct="missing"; direct_match=False
                        if expected in paths:
                            try:
                                actual=adb("exec-out","run-as",PACKAGE,"head","-c",str(len(payload)+1),expected)
                                direct=hashlib.sha256(actual).hexdigest()
                                direct_match=actual==payload
                            except RuntimeError:
                                direct="unreadable"
                        record=(status,error,current.get("attempts"),len(paths),len(partial),
                                expected in paths,direct)
                        if record!=prior:
                            print(f"Synthetic receiver diagnostic: status={status}; error={error}; attempts={current.get('attempts')}; "
                                  f"inbox_files={len(paths)}; stage_files={len(partial)}; exact_inbox_path_listed={expected in paths}; "
                                  f"direct_exact_receipt_sha256={direct}",flush=True)
                            prior=record
                        if direct_match:
                            require(validated_receipt_path(inbox_raw,name,host_pin)==expected,"receipt listing did not match exact pinned host job")
                            if status=="complete": return actual
                        return None
                    try:
                        return host.eventually(observe,f"host {name} not received exactly in Android inbox",timeout=60)
                    except RuntimeError:
                        # Bounded synthetic-only SELinux diagnostic; never
                        # reveal raw log lines, file names, or user contents.
                        try:
                            logs=adb("logcat","-v","threadtime","-b","all","-d","-t","2500")
                            require(len(logs)<=native.MAX_CRASH_BYTES,"diagnostic log exceeded bound")
                            denials=[line for line in logs.splitlines() if re.search(rb"avc: denied \{\s*link\s*\}",line)
                                     and b"untrusted_app" in line]
                            print(f"Synthetic SELinux link denials in bounded fresh AVD log: {len(denials)}",flush=True)
                        except (RuntimeError,subprocess.SubprocessError):
                            print("Synthetic SELinux denial log unavailable",flush=True)
                        raise

                require(adb("exec-out","run-as",PACKAGE,"id").startswith(b"uid="),
                        "synthetic Android run-as unavailable")
                text_job=cli("text","Android",TO_GUEST.decode())
                host.require_equal(TO_GUEST,wait_guest_receipt(text_job,"text.txt",TO_GUEST))
                args.proof["text_host_to_android_sha256"]=hashlib.sha256(TO_GUEST).hexdigest()
                print("PASS host-to-Android native text SHA256 "+args.proof["text_host_to_android_sha256"],flush=True)

                # Complete the second actual native transport before any
                # transient system clipboard UI can interfere with locators.
                incoming=Path(temp)/INCOMING_FILE
                incoming.write_bytes(INCOMING_BYTES)
                file_job=cli("send","Android",str(incoming))
                host.require_equal(INCOMING_BYTES,wait_guest_receipt(file_job,INCOMING_FILE,INCOMING_BYTES))
                ui.tap("Devices")
                ui.tap("Refresh devices")
                ui.tap("Inbox")
                ui.find(INCOMING_FILE)
                ui.find("Received · 4.0 KiB")  # actual 4099-byte receipt, not 4.0 MB
                native.capture_ui(adb, "10-received-file")
                args.proof["small_file_to_android_sha256"]=hashlib.sha256(INCOMING_BYTES).hexdigest()
                print("PASS host-to-Android binary receipt SHA256 "+args.proof["small_file_to_android_sha256"],flush=True)

                # This text receipt has one Copy action (binary does not).
                ui.find("text.txt","down")
                ui.tap("Copy","down")
                host.eventually(lambda: any(n.get("package")==PACKAGE and n.get("text")=="Copied" for n in ui.tree().iter("node")),
                                "explicit Copy confirmation missing",timeout=30)
                # Android 13+ clipboard preview may own the accessibility
                # window or cover the dock for a few seconds. Wait instead
                # of tapping through a system overlay.
                time.sleep(6)
                native.verify_process_alive(adb,pid,diagnostic=True)
                ui.tap("Send")
                ui.find("Text or link","down")
                ui.tap("Paste clipboard","down")
                ui.find("exact copied synthetic text","up",predicate=lambda n:
                        n.get("class")=="android.widget.EditText" and n.get("text")==TO_GUEST.decode())
                require(len(cli("inbox"))==1,"clipboard paste submitted a transfer")
                ui.tap("Clear draft","down")
                ui.disabled("Send now","up")
                args.proof["explicit_copy"]=True
                args.proof["clipboard_paste_no_submission"]=True
                print("PASS explicit Android Copy/Paste exact text and no auto submission",flush=True)

                if args.saf:
                    ui.tap("Inbox")
                    ui.find(INCOMING_FILE,"down")
                    ui.tap_card_action(INCOMING_FILE,"Save as…")
                    ui.saf_export(INCOMING_FILE,INCOMING_BYTES)
                    args.proof["saf_export_sha256"]=hashlib.sha256(INCOMING_BYTES).hexdigest()
                    args.proof["saf_export_new_target"]=True

                if args.outbound_file:
                    # Exercise explicit system picker and cancellation without
                    # transferring a draft, then choose the synthetic binary.
                    outbound=Path(temp)/OUTGOING_FILE
                    outbound.write_bytes(OUTGOING_BYTES)
                    remote=DOWNLOAD+OUTGOING_FILE
                    adb("shell","test","!","-e",remote)
                    adb("push",str(outbound),remote)
                    try:
                        ui.tap("Devices")
                        ui.tap(host.HOST_PEER,"down")
                        ui.disabled("Send now","down")
                        ui.tap("Choose files","up")
                        ui.saf_find(("Show roots","Open navigation drawer","Show navigation drawer"))
                        adb("shell","input","keyevent","KEYCODE_BACK")
                        ui.disabled("Send now","down")
                        require(len(cli("inbox"))==1,"cancelled picker submitted transfer")
                        ui.tap("Choose files","up")
                        ui.saf_choose(OUTGOING_FILE)
                        ui.find("1 documents selected","down")
                        require(len(cli("inbox"))==1,"document selection submitted transfer")
                        ui.tap("Send now","down")
                        receipt=host.eventually(lambda:host.expected_item(cli("inbox") or [],OUTGOING_FILE,"Android",len(OUTGOING_BYTES)),
                                                "Android outgoing file not received",timeout=60)
                        stored=(state/receipt["path"]).resolve()
                        require(stored.is_relative_to(state/"inbox"),"unsafe outgoing receipt path")
                        host.require_equal(OUTGOING_BYTES,stored.read_bytes())
                        args.proof["small_file_from_android_sha256"]=hashlib.sha256(OUTGOING_BYTES).hexdigest()
                        args.proof["picker_cancel_no_submission"]=True
                        args.proof["picker_selection_no_submission"]=True
                        print("PASS Android-to-host selected binary SHA256 "+args.proof["small_file_from_android_sha256"],flush=True)
                    finally:
                        adb("shell","rm","-f","--",remote)
                ui.tap("Devices")
                ui.tap("Stop","up")
                ui.find("Sharing paused","up")
                native.verify_process_alive(adb,pid,diagnostic=True)
                host.eventually(lambda:probe("127.0.0.1")==b"closed","guest listener did not stop",timeout=20)
                expected_jobs=2 if args.outbound_file else 1
                require(len(cli("inbox"))==expected_jobs,"unexpected host receipt after Stop")
                jobs,inbox_count=verify_stopped_synthetic_metadata(adb,expected_jobs,2,expected_peers=1)
                args.proof["persisted_no_extra_jobs"]=True
                args.proof["persisted_jobs"]=jobs
                args.proof["persisted_inbox"]=inbox_count
                print(f"PASS stopped synthetic SQLite snapshot: jobs={jobs}, completed={jobs}, inbox={inbox_count}; no hidden transfer submission",flush=True)
                print("PASS default loopback bind addresses and ADB loopback forward, explicit independent fingerprint trust, transfer both ways, verified inbox bytes, explicit Copy and stable process",flush=True)
            except BaseException:
                try:
                    adb("forward","--remove",f"tcp:{forwarded}")
                except (RuntimeError,subprocess.SubprocessError):
                    pass
                raise
            else:
                adb("forward","--remove",f"tcp:{forwarded}")

def inspect_synthetic_metadata(database, expected_jobs, expected_inbox, expected_peers=None):
    """Inspect only counts/status in the disposable synthetic DB snapshot."""
    with closing(sqlite3.connect(database.resolve().as_uri()+"?mode=ro",uri=True)) as db:
        db.execute("PRAGMA query_only=ON")
        require(db.execute("PRAGMA quick_check").fetchall()==[("ok",)],"synthetic metadata snapshot failed integrity check")
        jobs,completed=db.execute("SELECT COUNT(*), COALESCE(SUM(status='complete'),0) FROM jobs").fetchone()
        inbox=db.execute("SELECT COUNT(*) FROM inbox").fetchone()[0]
        peers=db.execute("SELECT COUNT(*) FROM peers").fetchone()[0] if expected_peers is not None else None
    require(expected_peers is None or peers==expected_peers,"unexpected trusted peer from synthetic QR flow")
    require(jobs==expected_jobs and completed==expected_jobs,"unexpected retained Android queue job")
    require(inbox==expected_inbox,"unexpected retained Android inbox count")
    return jobs,inbox


def verify_stopped_synthetic_metadata(adb, expected_jobs, expected_inbox, expected_peers=None):
    """Copy stable post-stop SQLite DB and optional WAL, never credentials."""
    base="files/engine/metadata.db"
    limit=4*1024*1024
    def snapshot():
        names=adb("exec-out","run-as",PACKAGE,"find","files/engine","-maxdepth","1","-type","f").decode().splitlines()
        require(base in names,"synthetic metadata database missing")
        data=adb("exec-out","run-as",PACKAGE,"head","-c",str(limit+1),base)
        require(data.startswith(b"SQLite format 3\x00") and len(data)<=limit,"invalid synthetic SQLite database")
        wal=None
        if base+"-wal" in names:
            wal=adb("exec-out","run-as",PACKAGE,"head","-c",str(limit+1),base+"-wal")
            require(len(wal)<=limit and (not wal or wal[:4] in (b"\x37\x7f\x06\x82",b"\x37\x7f\x06\x83")),
                    "invalid synthetic SQLite WAL snapshot")
        return data,wal
    # TransferService drops its visible session handle before its shutdown
    # thread closes Go/SQLite. Require repeated identical DB + WAL snapshots,
    # then read the complete copied state; no live DB/WAL is opened by Python.
    def stable():
        try:
            first=snapshot()
            time.sleep(.6)
            second=snapshot()
            return second if first==second else None
        except RuntimeError:
            return None  # bounded retry; WAL can disappear during async close
    data,wal=host.eventually(stable,"synthetic metadata did not settle after Stop",timeout=20)
    with tempfile.TemporaryDirectory(prefix="medrop-synthetic-db-") as temp:
        database=Path(temp)/"metadata.db"
        database.write_bytes(data)
        if wal:
            Path(str(database)+"-wal").write_bytes(wal)
        return inspect_synthetic_metadata(database,expected_jobs,expected_inbox,expected_peers)


def validate_evidence(proof, *, original_lifecycle, saf, outbound_file):
    """Reject omitted mandatory runtime checks; optional checks must be explicit."""
    booleans=("verified_loopback_bind","loopback_only","host_forward_loopback_only",
              "one_sided_no_trust","explicit_mutual_pin","explicit_copy",
              "clipboard_paste_no_submission","stable_process","persisted_no_extra_jobs",
              "home_receiving_private_only")
    require(all(proof.get(key) is True for key in booleans),"paired evidence missing required checks")
    require(proof.get("schema")==1 and re.fullmatch(r"[0-9a-f]{64}",proof.get("apk_sha256","")),
            "invalid exact APK evidence")
    require(proof.get("lifecycle_restart") is original_lifecycle,"original lifecycle evidence mismatch")
    require(proof.get("persisted_jobs")== (2 if outbound_file else 1) and proof.get("persisted_inbox")==2,
            "persisted synthetic queue/inbox count mismatch")
    for key,data in (("text_android_to_host_sha256",TO_HOST),("text_host_to_android_sha256",TO_GUEST),
                     ("small_file_to_android_sha256",INCOMING_BYTES)):
        require(proof.get(key)==hashlib.sha256(data).hexdigest(),"mandatory paired digest mismatch")
    require(proof.get("saf_export_sha256")== (hashlib.sha256(INCOMING_BYTES).hexdigest() if saf else None),
            "SAF evidence mismatch")
    if saf: require(proof.get("saf_export_new_target") is True,"SAF target check missing")
    require(proof.get("small_file_from_android_sha256")== (hashlib.sha256(OUTGOING_BYTES).hexdigest() if outbound_file else None),
            "outbound file evidence mismatch")
    if outbound_file:
        require(all(proof.get(key) is True for key in ("picker_cancel_no_submission","picker_selection_no_submission")),
                "picker pre-submission evidence missing")


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--adb",required=True); parser.add_argument("--serial",required=True)
    parser.add_argument("--avd",required=True); parser.add_argument("--apk",type=Path,required=True)
    parser.add_argument("--sha256",required=True)
    parser.add_argument("--cli",type=Path,required=True); parser.add_argument("--daemon",type=Path,required=True)
    parser.add_argument("--boot-timeout",type=int,default=180)
    parser.add_argument("--saf",action="store_true",help="require explicit Save as export")
    parser.add_argument("--outbound-file",action="store_true",help="require SAF picker cancellation and send")
    parser.add_argument("--paired-only",action="store_true",help="skip independent original cold/start/stop/restart gate; diagnostic only")
    parser.add_argument("--evidence",type=Path,help="write successful exact candidate evidence as JSON")
    args=parser.parse_args(); args.synthetic_diagnostic=True
    require(os.environ.get("RUNNER_ENVIRONMENT")=="github-hosted","requires disposable hosted runner")
    require(args.evidence is None or not args.evidence.exists(),"evidence path must be fresh")
    args.proof={"schema":1,"apk_sha256":args.sha256,"lifecycle_restart":False,
                "loopback_only":False,"saf_export_sha256":None,"small_file_from_android_sha256":None}
    # Reuse published source's exact artifact/AVD/install/process gates and
    # substitute paired verification for its blank-screen-only callback.
    original=native.verify_app_ui
    def combined(adb,exercise_engine):
        if not args.paired_only:
            original(adb,exercise_engine=True)
            args.proof["lifecycle_restart"]=True
            print("PASS original native engine lifecycle gate",flush=True)
        exercise(adb,args)
    native.verify_app_ui=combined
    import builtins
    def print_native(*parts, **kwargs):
        if not (parts and str(parts[0]).startswith("PASS: native launch,")):
            builtins.print(*parts, **kwargs)
    native.print=print_native
    native.run(args)
    args.proof["stable_process"]=True
    validate_evidence(args.proof,original_lifecycle=not args.paired_only,saf=args.saf,outbound_file=args.outbound_file)
    if args.evidence is not None:
        with args.evidence.open("x",encoding="utf-8") as stream:
            json.dump(args.proof,stream,sort_keys=True)
            stream.write("\n")
    print("PASS exact candidate APK paired text and binary smoke SHA256 "+args.sha256+f"; SAF export={args.saf}; outbound picker={args.outbound_file}; original lifecycle={not args.paired_only}",flush=True)
if __name__=="__main__":
    try: main()
    except (RuntimeError,OSError,ValueError,subprocess.SubprocessError) as error:
        # Never print arbitrary subprocess output or screen data.
        raise SystemExit(str(error) if isinstance(error,RuntimeError) else type(error).__name__)
