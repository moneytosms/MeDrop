#!/usr/bin/env python3
"""Check explicit clipboard offers using synthetic text and disposable daemons."""
import argparse
import json
from pathlib import Path
import subprocess
import tempfile
import time


def main():
    p = argparse.ArgumentParser(description=__doc__)
    for key in ("cli", "daemon"):
        p.add_argument("--" + key, type=lambda x: str(Path(x).resolve()), required=True)
    a = p.parse_args()
    with tempfile.TemporaryDirectory(prefix="ds-clip-") as tmp:
        base = Path(tmp)
        processes = []

        def cli(state, *args, data=None, ok=True):
            r = subprocess.run([a.cli, "--state", str(state), "--json", *args],
                               input=data, text=True, capture_output=True, timeout=12)
            assert (r.returncode == 0) == ok, r.stderr
            return json.loads(r.stdout) if ok else r.stderr

        def start(name):
            state = base / name
            proc = subprocess.Popen([a.daemon, "--state", str(state), "--name", name,
                                     "--listen", "127.0.0.1:0"],
                                    stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            processes.append(proc)
            until = time.monotonic() + 8
            while not (state / "control.token").exists() or not (state / "control.addr").exists():
                assert proc.poll() is None and time.monotonic() < until
                time.sleep(.04)
            return state, cli(state, "status")

        def pair(x, peer, info):
            cli(x, "pair", peer, info["address"], info["fingerprint"])

        try:
            source, s = start("source")
            designated, d = start("designated")
            other, o = start("other")
            pair(source, "designated", d)
            pair(source, "other", o)
            pair(designated, "source", s)
            pair(other, "source", s)
            marker = "synthetic clipboard offer ☐\n"
            offer = cli(source, "clip", "offer", "designated", "-", data=marker)
            cli(other, "clip", "pull", "source", ok=False)
            assert cli(designated, "clip", "pull", "source") == {"text": marker}
            cli(designated, "clip", "pull", "source", ok=False)
            assert cli(source, "clip", "cancel", offer["offer_id"]) == {"cancelled": False}
            replaced = cli(source, "clip", "offer", "designated", "-", data=marker)
            offer = cli(source, "clip", "offer", "designated", "-", data=marker)
            assert cli(source, "clip", "cancel", replaced["offer_id"]) == {"cancelled": False}
            assert cli(source, "clip", "cancel", offer["offer_id"]) == {"cancelled": True}
            assert cli(source, "clip", "cancel", offer["offer_id"]) == {"cancelled": False}
            cli(designated, "clip", "pull", "source", ok=False)
            offer = cli(source, "clip", "offer", "designated", "-", data=marker)
            cli(source, "clip", "cancel", "malformed", ok=False)
            assert cli(designated, "clip", "pull", "source") == {"text": marker}
            cli(source, "clip", "offer", "designated", "-", data=marker)
            cli(source, "revoke", "designated")
            pair(source, "designated", d)
            cli(designated, "clip", "pull", "source", ok=False)
            cli(source, "clip", "offer", "designated", "-", data="x" * 65537, ok=False)
            assert not cli(source, "queue") and not cli(designated, "inbox")
            for state in (source, designated, other):
                for f in state.rglob("*"):
                    if f.is_file():
                        assert marker.encode() not in f.read_bytes(), f
        finally:
            for proc in processes:
                if proc.poll() is None:
                    proc.terminate()
            for proc in processes:
                try:
                    proc.wait(timeout=6)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    proc.wait()
    print("verified: designated trusted clipboard delivery, one-shot, exact receipt cancellation, revoke/re-pair denial and no persisted text")


if __name__ == "__main__":
    main()
