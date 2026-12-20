#!/usr/bin/env python3
"""Verify explicit group transfer to two paired, disposable loopback peers."""
import argparse
import hashlib
import json
from pathlib import Path
import subprocess
import tempfile
import time


def until(fn, seconds=15):
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        try:
            value = fn()
            if value:
                return value
        except (OSError, subprocess.CalledProcessError):
            pass
        time.sleep(0.08)
    raise AssertionError("condition not satisfied")


def main():
    p = argparse.ArgumentParser(description=__doc__)
    for name in ("cli", "daemon"):
        p.add_argument("--" + name, type=lambda path: str(Path(path).resolve()), required=True)
    a = p.parse_args()
    with tempfile.TemporaryDirectory(prefix="ds-group-") as folder:
        root = Path(folder)
        processes = []

        def command(state, *args):
            return json.loads(subprocess.check_output(
                [a.cli, "--state", str(state), "--json", *args], stderr=subprocess.DEVNULL, timeout=5))

        def start(label):
            state = root / label
            processes.append(subprocess.Popen(
                [a.daemon, "--state", str(state), "--listen", "127.0.0.1:0", "--name", label],
                stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL))
            return state, until(lambda: command(state, "status"))

        try:
            sender, sinfo = start("sender")
            left, linfo = start("left")
            right, rinfo = start("right")
            for state, alias, info in ((left, "left", linfo), (right, "right", rinfo)):
                command(sender, "pair", alias, info["address"], info["fingerprint"])
                command(state, "pair", "sender", sinfo["address"], sinfo["fingerprint"])
            command(sender, "peer-book", "set-group", "Home", "left", "right")
            assert command(sender, "queue") == []
            source = root / "fixture.bin"
            fixture = bytes(range(256)) * 257
            source.write_bytes(fixture)
            try:
                command(sender, "send-group", "Home", str(source))
            except subprocess.CalledProcessError:
                pass
            else:
                raise AssertionError("group send did not require explicit --yes")
            assert command(sender, "queue") == []
            receipt = command(sender, "send-group", "--yes", "Home", str(source))
            assert receipt["queued"] == receipt["total"] == 2, receipt
            for state in (left, right):
                inbox = until(lambda: command(state, "inbox"))
                assert len(inbox) == 1 and inbox[0]["name"] == source.name, inbox
                with (state / inbox[0]["path"]).open("rb") as f:
                    assert hashlib.file_digest(f, "sha256").digest() == hashlib.sha256(fixture).digest()
        finally:
            for proc in processes:
                if proc.poll() is None:
                    proc.terminate()
            for proc in processes:
                try:
                    proc.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    proc.wait()
    print("verified: explicit confirmed group send delivered byte-exact content to both real daemons")


if __name__ == "__main__":
    main()
