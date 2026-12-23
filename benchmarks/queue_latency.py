#!/usr/bin/env python3
"""Compare queue-to-verified-receipt latency, alternating exact daemon builds.

Two isolated loopback pairs, synthetic text only. Uses the authenticated local
control API (not a fresh CLI process), then independent receipt byte comparison.
No OS clipboard, default user state, external services or real-device traffic.
"""
import argparse
import contextlib
import hashlib
import json
import math
from pathlib import Path
import platform
import statistics
import tempfile
import time

from queue_fairness import disposable_daemon, hash_file, request, wait

POLL_SECONDS = .005


def setup_pair(stack, root, binary):
    root.mkdir()
    a, _, left = stack.enter_context(disposable_daemon(binary, root, "sender"))
    b, _, right = stack.enter_context(disposable_daemon(binary, root, "receiver"))
    request(a, "peers", right)
    request(b, "peers", left)
    return a, b, left, right


def sample(pair, trial, warmup):
    a, b, self, peer = pair
    prefix = f"queue-latency-{warmup}-{trial}:"
    body = (prefix + "synthetic payload " * 64)[:1024].encode("ascii")
    digest = hashlib.sha256(body).hexdigest()
    begin = time.perf_counter_ns()
    queued = request(a, "send", {"peer": peer["name"], "target_fingerprint": peer["fingerprint"],
                                 "kind": "text", "text": body.decode("ascii")}, expected=202)
    acknowledged = time.perf_counter_ns()
    job_id = queued["id"]
    transfer_key = self["fingerprint"] + "-" + job_id + "-0"

    def find_receipt():
        for item in request(b, "inbox"):
            if item["transfer_key"] == transfer_key:
                return item
        return None

    receipt = wait(find_receipt, 10, "verified recipient receipt", poll_interval=POLL_SECONDS)
    arrived = time.perf_counter_ns()
    # The sender must also observe verified completion; do not let a previous
    # sample's queued job influence the next sample.
    def completed():
        for job in request(a, "queue"):
            if job["id"] == job_id:
                if job["status"] == "complete":
                    return True
                if job["status"] in {"failed", "expired", "cancelled"}:
                    raise RuntimeError("unexpected terminal queue state")
        return None

    wait(completed, 10, "sender completion", poll_interval=POLL_SECONDS)
    finished = time.perf_counter_ns()
    # Independently recheck receipt's actual bytes outside the timing.
    path = (b / receipt["path"]).resolve(strict=True)
    if not path.is_relative_to(b.resolve()) or path.read_bytes() != body or receipt["digest"] != digest or receipt["sender"] != self["name"]:
        raise RuntimeError("received bytes differ from exact fixture")
    return {
        "trial": trial,
        "bytes": len(body),
        "fixture_sha256": digest,
        "verified": True,
        "enqueue_ms": (acknowledged - begin) / 1e6,
        "arrival_ms": (arrived - begin) / 1e6,
        "completion_ms": (finished - begin) / 1e6,
        "after_enqueue_to_observation_ms": (arrived - acknowledged) / 1e6,
    }


def summarize(records):
    out = {}
    for metric in ("enqueue_ms", "arrival_ms", "completion_ms", "after_enqueue_to_observation_ms"):
        values = sorted(row[metric] for row in records)
        out[metric] = {"median_ms": statistics.median(values), "min_ms": values[0],
                       "max_ms": values[-1], "p95_nearest_rank_ms": values[math.ceil(.95*len(values))-1]}
    return out


def run(baseline, candidate, count):
    bins = {"baseline": baseline, "candidate": candidate}
    records = {label: [] for label in bins}
    with tempfile.TemporaryDirectory(prefix="medrop-queue-latency-") as tmp, contextlib.ExitStack() as stack:
        pairs = {label: setup_pair(stack, Path(tmp) / label, binary) for label, binary in bins.items()}
        for i in range(5):
            for label in bins:
                sample(pairs[label], i, True)
        for i in range(count):
            # Alternate which pair runs first, and complete each sender before
            # dispatching the next. Both builds see the same synthetic fixture.
            for label in (list(bins) if i % 2 == 0 else list(reversed(bins))):
                records[label].append(sample(pairs[label], i, False))
    return {
        "environment": platform.platform(),
        "python": platform.python_version(),
        "method": "two independent mutually pinned warm loopback TLS pairs; 5 warmups per pair; "
                  "alternating baseline/candidate order; 5ms poll of authenticated receipt and final queue; "
                  "independent byte verification outside timing; no external network or CLI launch",
        "binary_sha256": {label: hash_file(Path(binary)) for label, binary in bins.items()},
        "samples": records,
        "summary": {label: summarize(rows) for label, rows in records.items()},
    }


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--baseline", required=True, type=lambda p: str(Path(p).resolve(strict=True)))
    parser.add_argument("--candidate", required=True, type=lambda p: str(Path(p).resolve(strict=True)))
    parser.add_argument("--samples", type=int, default=30)
    args = parser.parse_args()
    if not 30 <= args.samples <= 200:
        parser.error("samples must be between 30 and 200")
    print(json.dumps(run(args.baseline, args.candidate, args.samples), indent=2))
