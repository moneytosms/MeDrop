#!/usr/bin/env python3
"""Repeat a text-offer round trip using two disposable IPv4 loopback daemons."""
import argparse
import contextlib
import hashlib
import http.client
import json
import math
import platform
from pathlib import Path
import statistics
import subprocess
import tempfile
import time


def request(state, operation, payload=None):
    host, port = (state / "control.addr").read_text().strip().split(":")
    if host != "127.0.0.1":
        raise RuntimeError("expected disposable IPv4 loopback control")
    conn = http.client.HTTPConnection(host, int(port), timeout=8)
    try:
        conn.request("POST" if payload is not None else "GET", "/v1/" + operation,
                     json.dumps(payload) if payload is not None else None,
                     {"Authorization": "Bearer " + (state / "control.token").read_text().strip(),
                      "Content-Type": "application/json"})
        reply = conn.getresponse()
        if reply.status != 200:
            raise RuntimeError(f"unexpected {operation} status {reply.status}")
        return json.loads(reply.read(1 << 20))
    finally:
        conn.close()


@contextlib.contextmanager
def daemon(binary, state, name):
    with subprocess.Popen([binary, "--state", state, "--name", name, "--listen", "127.0.0.1:0"],
                          stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL) as proc:
        try:
            deadline = time.monotonic() + 8
            while not all((state / f).exists() for f in ("control.addr", "control.token")):
                if proc.poll() is not None or time.monotonic() >= deadline:
                    raise RuntimeError("daemon did not become ready")
                time.sleep(.02)
            yield request(state, "status")
        finally:
            if proc.poll() is None:
                proc.terminate()
                try:
                    proc.wait(timeout=6)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    proc.wait()


def timed(state, operation, payload):
    before = time.perf_counter_ns()
    result = request(state, operation, payload)
    return result, (time.perf_counter_ns() - before) / 1e6


def summary(values):
    return {"median_ms": statistics.median(values), "min_ms": min(values),
            "max_ms": max(values), "p95_nearest_rank_ms": sorted(values)[math.ceil(.95 * len(values)) - 1],
            "raw_ms": values}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--daemon", type=Path, required=True)
    parser.add_argument("--samples", type=int, default=30)
    args = parser.parse_args()
    if not 20 <= args.samples <= 100:
        parser.error("choose 20 to 100 samples per workload")
    binary = args.daemon.resolve(strict=True)
    observed = {}
    with tempfile.TemporaryDirectory(prefix="device-share-clip-bench-") as folder:
        left, right = Path(folder) / "left", Path(folder) / "right"
        with daemon(binary, left, "sender") as s, daemon(binary, right, "receiver") as r:
            for state, other in ((left, r), (right, s)):
                request(state, "peers", {key: other[key] for key in ("name", "address", "fingerprint")})
            for size in (256, 65_536):
                text = ("π" * (size // 2))
                put, get = [], []
                for i in range(5 + args.samples):
                    offered, offer_ms = timed(left, "clipboard/offer",
                        {"peer": "receiver", "target_fingerprint": r["fingerprint"], "text": text})
                    reply, pull_ms = timed(right, "clipboard/pull",
                        {"peer": "sender", "target_fingerprint": s["fingerprint"]})
                    if not offered["offer_id"] or reply != {"text": text}:
                        raise RuntimeError("clipboard receipt or exact text verification failed")
                    if i >= 5:
                        put.append(offer_ms)
                        get.append(pull_ms)
                observed[str(size)] = {"fixture_sha256": hashlib.sha256(text.encode()).hexdigest(),
                                       "offer": summary(put), "pull": summary(get)}
            if request(left, "queue") or request(right, "inbox"):
                raise RuntimeError("an ephemeral clipboard offer left a queue/inbox item")
    with binary.open("rb") as file:
        digest = hashlib.file_digest(file, "sha256").hexdigest()
    print(json.dumps({"system": platform.system(), "architecture": platform.machine(),
                      "daemon_sha256": digest, "warmups_per_workload": 5, "samples_per_workload": args.samples,
                      "method": "IPv4 loopback. Individual authenticated local HTTP calls, including JSON encoding/decoding; pull includes a real mutually authenticated TLS connection.",
                      "workloads_utf8_bytes": observed}, indent=2))


if __name__ == "__main__":
    main()
