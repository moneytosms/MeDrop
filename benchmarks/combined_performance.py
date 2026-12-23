#!/usr/bin/env python3
"""Run alternating, independently verified loopback transfer measurements.

Adapted from the one-off matched harness by accepting executable paths and
printing the same observations as JSON. Workloads are bounded and sequential:
at most one fresh disposable daemon pair or three-daemon fairness fixture is
active at any time. No user daemon, OS clipboard, or real network is involved.
"""
import argparse
import contextlib
import json
from pathlib import Path
import platform
import tempfile
import time

import queue_fairness as q
import small_corpus


def large(binary, trial):
    size = 100 << 20
    with tempfile.TemporaryDirectory(prefix="device-share-combined-large-") as tmp, contextlib.ExitStack() as stack:
        root = Path(tmp)
        source = root / "bulk.bin"
        digest = q.make_fixture(source, size, trial)
        sender, receiver = (stack.enter_context(q.disposable_daemon(binary, root, name))
                            for name in ("sender", "receiver"))
        sx, sp, si = sender
        rx, rp, ri = receiver
        q.request(sx, "peers", q.peer_payload(ri))
        q.request(rx, "peers", q.peer_payload(si))
        job, t0, t1 = q.enqueue(sx, ri, "file", {"paths": [str(source)]})
        arrived = q.wait(lambda: q.inbox_item(rx, si["fingerprint"], job), 60, "verified 100MiB arrival")
        t2 = time.perf_counter_ns()
        q.wait(lambda: True if q.queue_row(sx, job)["status"] == "complete" else None,
               60, "sender completion")
        t3 = time.perf_counter_ns()
        q.verify_item(rx, arrived, "file", size, digest)
        return {"size": size, "sha256": digest, "verified": True,
                "enqueue_ms": (t1 - t0) / 1e6, "arrival_ms": (t2 - t0) / 1e6,
                "completion_ms": (t3 - t0) / 1e6,
                "logical_arrival_mib_per_second": 100 / ((t2 - t0) / 1e9),
                "sender_proc": q.proc_metrics(sp), "receiver_proc": q.proc_metrics(rp)}


def matched(bins, repeats, workload):
    section = {key: [] for key in bins}
    for trial in range(repeats):
        order = bins if trial % 2 == 0 else reversed(bins)
        for key in order:
            section[key].append(workload(bins[key], trial + 1))
    return section


def run(base, candidate, repeats):
    bins = {"base": base, "candidate": candidate}
    hashes = {key: q.hash_file(binary) for key, binary in bins.items()}
    trials = {}
    for count in (100, 500, 1000):
        args = argparse.Namespace(count=count, file_bytes=4096, timeout=180)
        trials[f"corpus{count}"] = matched(
            bins, repeats, lambda binary, _: small_corpus.run(args, binary))
    trials["100MiB"] = matched(bins, repeats, large)
    args = argparse.Namespace(bulk_mib=4, text_bytes=256, repeat=1,
                              gate_timeout=12, delivery_timeout=45)
    trials["fairness"] = matched(bins, repeats, lambda binary, _: q.run(args, binary))
    if any(q.hash_file(binary) != hashes[key] for key, binary in bins.items()):
        raise RuntimeError("daemon executable changed during the benchmark")
    return {"environment": platform.platform(), "python": platform.python_version(),
            "repeats_per_build": repeats, "binary_sha256": hashes, "trials": trials}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--baseline", required=True, type=Path)
    parser.add_argument("--candidate", required=True, type=Path)
    parser.add_argument("--repeat", type=int, default=3)
    args = parser.parse_args()
    if not 1 <= args.repeat <= 10:
        parser.error("--repeat must be between 1 and 10")
    bins = [path.resolve(strict=True) for path in (args.baseline, args.candidate)]
    if not all(path.is_file() for path in bins):
        parser.error("provide regular daemon executables")
    print(json.dumps(run(*bins, args.repeat), indent=2))


if __name__ == "__main__":
    main()
