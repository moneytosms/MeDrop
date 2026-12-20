#!/usr/bin/env python3
"""Exercise verified byte resume across a deterministic TCP disconnect."""
import argparse
import hashlib
import json
from pathlib import Path
import select
import socket
import subprocess
import tempfile
import threading
import time


def until(fn, seconds=35):
    end = time.monotonic() + seconds
    while time.monotonic() < end:
        try:
            value = fn()
            if value:
                return value
        except (OSError, subprocess.CalledProcessError):
            pass
        time.sleep(0.05)
    raise AssertionError("condition not met before deadline")


class Cutoff:
    """Forward TLS bytes untouched; close both TCP legs once at the threshold."""
    def __init__(self, receiver, threshold, retry_delay=0, hold_receipt_after=None):
        self.receiver = receiver
        self.threshold = threshold
        self.retry_delay = retry_delay
        self.hold_receipt_after = hold_receipt_after
        self.cut = threading.Event()
        self.retry = threading.Event()
        self.release_receipt = threading.Event()
        self.stop = threading.Event()
        self.before = self.after = 0
        self.error = None
        self.listener = socket.create_server(("127.0.0.1", 0))
        self.address = f"127.0.0.1:{self.listener.getsockname()[1]}"
        self.listener.settimeout(0.1)
        self.thread = threading.Thread(target=self.run, daemon=True)

    def __enter__(self):
        self.thread.start()
        return self

    def __exit__(self, *_):
        self.stop.set()
        self.retry.set()
        self.thread.join(timeout=6)
        self.listener.close()
        assert not self.thread.is_alive(), "forwarder failed to stop"

    def run(self):
        try:
            while not self.stop.is_set():
                try:
                    front, _ = self.listener.accept()
                except TimeoutError:
                    continue
                with front, socket.create_connection(self.receiver, timeout=3) as back:
                    front.settimeout(3)
                    back.settimeout(3)
                    try:
                        self.relay(front, back)
                    except (ConnectionError, TimeoutError):
                        # Closing either side of the per-connection bridge is
                        # normal; unrelated fatal OS errors still propagate.
                        pass
                if self.cut.is_set() and not self.retry.is_set():
                    assert self.retry.wait(20), "retry gate not released"
        except Exception as exc:
            self.error = exc

    def relay(self, front, back):
        while not self.stop.is_set():
            hold = (self.hold_receipt_after is not None and
                    self.after >= self.hold_receipt_after and not self.release_receipt.is_set())
            readable, _, _ = select.select((front,) if hold else (front, back), (), (), 0.1)
            for src in readable:
                if (src is back and self.hold_receipt_after is not None and
                        self.after >= self.hold_receipt_after and not self.release_receipt.is_set()):
                    continue
                data = src.recv(65536)
                if not data:
                    return
                if src is back:
                    front.sendall(data)
                elif self.cut.is_set():
                    back.sendall(data)
                    self.after += len(data)
                    if self.retry_delay:
                        self.stop.wait(self.retry_delay)
                else:
                    data = data[:self.threshold - self.before]
                    back.sendall(data)
                    self.before += len(data)
                    if self.before == self.threshold:
                        self.cut.set()
                        return


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("cli", "daemon"):
        parser.add_argument("--" + name, type=lambda p: str(Path(p).resolve()), required=True)
    args = parser.parse_args()

    def command(state, *parts):
        return json.loads(subprocess.check_output(
            [args.cli, "--state", str(state), "--json", *parts],
            text=True, timeout=4, stderr=subprocess.DEVNULL,
        ))

    with tempfile.TemporaryDirectory(prefix="device-share-interrupted-") as directory:
        root = Path(directory)
        a, b = root / "a", root / "b"
        payload = bytes(range(256)) * 32768  # 8 MiB, native file-transfer protocol
        source = root / "fixture.bin"
        source.write_bytes(payload)
        processes = []
        with (root / "daemon.log").open("w+") as logs:
            try:
                for state, name in ((a, "alpha"), (b, "beta")):
                    processes.append(subprocess.Popen(
                        [args.daemon, "--state", str(state), "--listen", "127.0.0.1:0", "--name", name],
                        stdout=logs, stderr=logs,
                    ))
                ainfo = until(lambda: command(a, "status"))
                binfo = until(lambda: command(b, "status"))
                _, port = binfo["address"].rsplit(":", 1)
                with Cutoff(("127.0.0.1", int(port)), 2 << 20, retry_delay=0.05,
                            hold_receipt_after=5 << 20) as relay:
                    command(a, "pair", "beta", relay.address, binfo["fingerprint"])
                    command(b, "pair", "alpha", ainfo["address"], ainfo["fingerprint"])
                    job_id = command(a, "send", "beta", str(source))["id"]
                    assert relay.cut.wait(20), "transfer never reached cutoff"
                    dropped = time.monotonic()

                    def partial():
                        sizes = [p.stat().st_size for p in (b / ".partial").iterdir()
                                 if p.is_file() and not p.name.endswith(".digest")]
                        return max(sizes, default=0) if max(sizes, default=0) >= 1 << 20 else 0

                    retained = until(partial, 10)
                    assert retained < len(payload) and not command(b, "inbox")

                    def queue_item():
                        return next(j for j in command(a, "queue") if j["id"] == job_id)

                    def waiting_after_cut():
                        j = queue_item()
                        if j["status"] != "queued" or j["attempts"] != 1:
                            return False
                        assert "progress" not in j
                        return True

                    until(waiting_after_cut, 5)
                    relay.retry.set()

                    def resumed_stream():
                        j = queue_item()
                        p = j.get("progress")
                        if p and p["phase"] == "streaming" and p["bytes_per_second"] is not None:
                            assert j["status"] == "sending"
                            assert p["total_bytes"] == len(payload)
                            assert retained <= p["resume_offset_bytes"] < p["streamed_bytes"] < p["total_bytes"]
                            assert p["acknowledged_bytes"] == 0
                            assert p["bytes_per_second"] > 0 and p["eta_seconds"] > 0
                            return p
                        return False

                    sample = until(resumed_stream, 15)
                    inbox = until(lambda: command(b, "inbox"))
                    recovery = time.monotonic() - dropped
                    assert relay.error is None, relay.error
                    assert len(inbox) == 1 and inbox[0]["name"] == source.name, inbox
                    output = b / inbox[0]["path"]
                    assert hashlib.sha256(output.read_bytes()).digest() == hashlib.sha256(payload).digest()
                    awaiting = queue_item()
                    assert awaiting["status"] == "sending"
                    final = awaiting["progress"]
                    assert final["phase"] == "awaiting_receipt" and final["streamed_bytes"] == len(payload)
                    assert final["acknowledged_bytes"] == 0
                    assert final["bytes_per_second"] is None and final["eta_seconds"] is None
                    relay.release_receipt.set()
                    until(lambda: queue_item()["status"] == "complete")
                    assert "progress" not in queue_item()
                    # Ciphertext includes record overhead and request framing. A
                    # cut at 2 MiB must save at least 1 MiB on this 8 MiB retry.
                    assert 0 < relay.after < len(payload) - (1 << 20), relay.after
                    print(f"verified: real IPv4 TCP disconnect, {retained} partial bytes before retry, "
                          f"{relay.after} sender ciphertext bytes after cut, "
                          f"{len(payload)} exact final bytes; recovery {recovery:.3f}s "
                          "(throttled loopback; not a benchmark)")
                    print(f"verified: live queue estimate at {sample['streamed_bytes']} attempted "
                          f"bytes, {sample['resume_offset_bytes']} resume offset, "
                          f"{sample['acknowledged_bytes']} acknowledged; ETA visible during stream only; "
                          "all attempted bytes do not imply completion before receipt")
            except Exception:
                logs.seek(0)
                print(logs.read(), end="")
                raise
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


if __name__ == "__main__":
    main()
