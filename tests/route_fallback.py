#!/usr/bin/env python3
"""Verify routed peer selection and cache persistence against disposable daemons."""
import argparse
import hashlib
import json
from pathlib import Path
import subprocess
import tempfile
import time


def eventually(action, seconds=15):
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        try:
            found = action()
            if found:
                return found
        except (OSError, subprocess.CalledProcessError):
            pass
        time.sleep(0.05)
    raise AssertionError("timed out waiting for local daemon workflow")


def main():
    argp = argparse.ArgumentParser(description=__doc__)
    for name in ("cli", "daemon"):
        argp.add_argument("--" + name, required=True, type=lambda p: str(Path(p).resolve()))
    argp.add_argument("--ipv6-destination", action="store_true", help="exercise an IPv4 primary and IPv6 alternate")
    args = argp.parse_args()

    with tempfile.TemporaryDirectory(prefix="ds-route-test-") as tmp:
        base = Path(tmp)
        children = []

        def cli(state, *cmd):
            data = subprocess.check_output(
                [args.cli, "--state", str(state), "--json", *cmd],
                timeout=5, stderr=subprocess.DEVNULL)
            return json.loads(data)

        def start(alias, listen):
            state = base / alias
            proc = subprocess.Popen(
                [args.daemon, "--state", str(state), "--name", alias, "--listen", listen],
                stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            children.append(proc)
            return state, eventually(lambda: cli(state, "status") if proc.poll() is None else None), proc

        try:
            s, sinfo, old_sender = start("sender", "127.0.0.1:0")
            r, rinfo, _ = start("recipient", "[::1]:0" if args.ipv6_destination else "127.0.0.1:0")
            w, winfo, _ = start("different-device", "127.0.0.1:0")
            assert len({sinfo["fingerprint"], rinfo["fingerprint"], winfo["fingerprint"]}) == 3
            # The first candidate is reachable but belongs to a different
            # identity. Both candidates are isolated local daemons.
            cli(s, "pair", "recipient", winfo["address"], rinfo["fingerprint"], rinfo["address"])
            for state in (r, w):
                cli(state, "pair", "sender", sinfo["address"], sinfo["fingerprint"])
            before = cli(s, "peers")[0]
            assert before["address"] == winfo["address"] and before["endpoints"] == [rinfo["address"]], before

            for index in (1, 2):
                source = base / f"test-{index}.bin"
                content = bytes(range(256)) * (100 + index)
                source.write_bytes(content)
                if index == 2:
                    cli(s, "stop")
                    assert old_sender.wait(timeout=8) == 0
                    s, restarted, _ = start("sender", sinfo["address"])
                    assert restarted["fingerprint"] == sinfo["fingerprint"]
                    persisted = cli(s, "peers")[0]
                    assert persisted["address"] == rinfo["address"]
                    assert persisted["endpoints"] == [winfo["address"]]
                cli(s, "send", "recipient", str(source))
                item = eventually(lambda: next((x for x in cli(r, "inbox") if x["name"] == source.name), None))
                with (r / item["path"]).open("rb") as reader:
                    assert hashlib.file_digest(reader, "sha256").digest() == hashlib.sha256(content).digest()
                assert cli(w, "inbox") == [], "different peer received content"
                eventually(lambda: cli(s, "peers")[0]["address"] == rinfo["address"])
            print("verified: exact paired identity on alternate route, no delivery to different peer, saved route survives restart")
        finally:
            for child in children:
                if child.poll() is None:
                    child.terminate()
            for child in children:
                try:
                    child.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    child.kill()
                    child.wait()


if __name__ == "__main__":
    main()
