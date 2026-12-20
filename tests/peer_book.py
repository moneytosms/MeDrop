#!/usr/bin/env python3
"""Exercise the local peer book through the actual CLI and daemon."""
import argparse
import json
from pathlib import Path
import subprocess
import tempfile
import time


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--cli", type=Path, required=True)
    parser.add_argument("--daemon", type=Path, required=True)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="peer-book-") as tmp:
        state = Path(tmp) / "state"

        def cli(*options, ok=True):
            output = subprocess.run([str(args.cli.resolve()), "--state", str(state), "--json", *options],
                                    capture_output=True, text=True, timeout=5)
            assert (output.returncode == 0) == ok, output
            return json.loads(output.stdout) if ok else output.stderr

        def start():
            return subprocess.Popen([str(args.daemon.resolve()), "--state", str(state),
                                     "--name", "alpha", "--listen", "127.0.0.1:0"],
                                    stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)

        def ready():
            for _ in range(100):
                try:
                    cli("status")
                    return
                except AssertionError:
                    time.sleep(.05)
            raise AssertionError("daemon failed to start")

        proc = start()
        try:
            ready()
            alpha = "1" * 64
            beta = "2" * 64
            cli("peer-book", "favorite", "someone", ok=False)
            cli("pair", "one", "127.0.0.1:32401", alpha)
            cli("pair", "two", "127.0.0.1:32402", beta)
            cli("peer-book", "favorite", "one")
            cli("peer-book", "set-group", "Home", "two", "one")
            cli("peer-book", "set-group", "Home", "two", "unknown", ok=False)
            assert cli("peer-book") == {"favorites": ["one"], "groups": {"Home": ["one", "two"]}}
            cli("stop")
            assert proc.wait(timeout=5) == 0
            proc = start()
            ready()
            assert cli("peer-book") == {"favorites": ["one"], "groups": {"Home": ["one", "two"]}}
            file = Path(tmp) / "message"
            file.write_text("test payload")
            cli("send-group", "Home", str(file), ok=False)
            assert cli("queue") == []
            receipt = cli("send-group", "--yes", "Home", str(file))
            assert receipt["queued"] == receipt["total"] == 2
            assert {r["peer"] for r in receipt["results"]} == {"one", "two"}
            assert all(r["queued"] and r["job_id"] for r in receipt["results"])
            expected = {("one", alpha), ("two", beta)}
            assert {(j["peer"], j["target_fingerprint"]) for j in cli("queue")} == expected
            cli("revoke", "one")
            cli("pair", "one", "127.0.0.1:32401", alpha)
            assert cli("peer-book") == {"favorites": [], "groups": {"Home": ["two"]}}
            cli("revoke", "two")
            assert cli("peer-book") == {"favorites": [], "groups": {}}
            assert len(cli("queue")) == 2  # metadata mutations did not enqueue
        finally:
            if proc.poll() is None:
                proc.terminate()
                proc.wait(timeout=5)
    print("verified CLI favorites/group persistence, unknown-peer rejection, revoke/re-pair cleanup, explicit pinned group enqueue and no auto-send")


if __name__ == "__main__":
    main()
