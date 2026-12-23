#!/usr/bin/env python3
"""Compare two local builds with deterministic folder and gated fairness workloads."""

import argparse
import contextlib
import hashlib
import json
import platform
import statistics
import tempfile
import time
from pathlib import Path

from queue_fairness import (GATE_BYTES, GatedRelay, disposable_daemon, enqueue,
                            hash_file, inbox_item, make_fixture, peer_payload,
                            proc_metrics, queue_row, request, verify_item, wait)


def measure_batch(binary, count, size):
    # Fresh states per observation keep receipt growth equal between variants.
    with tempfile.TemporaryDirectory(prefix="device-share-pipeline-") as directory:
        work = Path(directory)
        source = work / "corpus"
        source.mkdir()
        expected = {}
        for index in range(count):
            name = f"fixture-{index:04d}.bin"
            body = hashlib.shake_256(f"pipeline-v1/{index}".encode()).digest(size)
            (source / name).write_bytes(body)
            expected[name] = hashlib.sha256(body).hexdigest()
        manifest = hashlib.sha256(json.dumps(expected, sort_keys=True).encode()).hexdigest()
        with contextlib.ExitStack() as stack:
            sender, receiver = [
                stack.enter_context(disposable_daemon(binary, work, label))
                for label in ("sender", "receiver")
            ]
            sx, sp, si = sender
            rx, rp, ri = receiver
            request(sx, "peers", peer_payload(ri))
            request(rx, "peers", peer_payload(si))
            initial_metrics = [proc_metrics(sp), proc_metrics(rp)]
            job, started, accepted = enqueue(sx, ri, "file", {"paths": [str(source)]})
            dispatch = None

            def completed():
                nonlocal dispatch
                row = queue_row(sx, job, reply_limit=32 << 20)
                if dispatch is None and row.get("status") == "sending":
                    dispatch = time.perf_counter_ns()
                return row if row.get("status") == "complete" else None

            wait(completed, 90, "sender completion", poll_interval=.01)
            ended = time.perf_counter_ns()
            final_metrics = [proc_metrics(sp), proc_metrics(rp)]
            rows = request(rx, "inbox", reply_limit=32 << 20)
            seen, keys = set(), set()
            prefix = f"{si['fingerprint']}-{job}-"
            for item in rows:
                name, key = item["name"], item["transfer_key"]
                if name not in expected or name in seen or key in keys or not key.startswith(prefix):
                    raise RuntimeError("unexpected directory receipt")
                suffix = key[len(prefix):]
                if not suffix.isdecimal() or not 0 <= int(suffix) < count or str(int(suffix)) != suffix:
                    raise RuntimeError("unexpected item index")
                verify_item(rx, item, "file", size, expected[name])
                seen.add(name)
                keys.add(key)
            if seen != set(expected):
                raise RuntimeError("incomplete directory receipts")
            return {
                "files": count, "bytes_per_file": size, "logical_bytes": count * size,
                "fixture_manifest_sha256": manifest, "enqueue_ms": (accepted - started) / 1e6,
                "observed_completion_ms": (ended - started) / 1e6,
                "observed_active_ms": None if dispatch is None else (ended - dispatch) / 1e6,
                "all_receipts_independently_verified": True,
                "initial_process_metrics": initial_metrics,
                "final_process_metrics": final_metrics,
            }


def measure_fairness(binary, trial):
    # A multi-file job exercises lookahead while the first item's TLS stream is
    # gated. A text receipt for a different explicitly pinned device must
    # materialize before the gate opens.
    with tempfile.TemporaryDirectory(prefix="device-share-pipeline-fairness-") as directory:
        work = Path(directory)
        folder = work / "folder"
        folder.mkdir()
        size = 4 << 20
        expected = {}
        for index in range(2):
            path = folder / f"bulk-{index}.bin"
            expected[path.name] = make_fixture(path, size, 10 * trial + index)
        text = "f" * 256
        digest = hashlib.sha256(text.encode()).hexdigest()
        with contextlib.ExitStack() as stack:
            sender, bulk, message = [
                stack.enter_context(disposable_daemon(binary, work, label))
                for label in ("sender", "bulk", "message")
            ]
            sx, _, si = sender
            bx, _, bi = bulk
            mx, _, mi = message
            request(bx, "peers", peer_payload(si))
            request(mx, "peers", peer_payload(si))
            request(sx, "peers", peer_payload(mi))
            with GatedRelay(bi["address"]) as relay:
                request(sx, "peers", peer_payload(bi, relay.address))
                job, _, _ = enqueue(sx, bi, "file", {"paths": [str(folder)]})
                if not relay.reached.wait(15):
                    raise RuntimeError("bulk gate not reached")
                if queue_row(sx, job)["status"] != "sending" or request(bx, "inbox"):
                    raise RuntimeError("bulk did not remain active at gate")
                small, started, _ = enqueue(sx, mi, "text", {"text": text})

                def arrived():
                    if queue_row(sx, job)["status"] != "sending":
                        raise RuntimeError("bulk stopped before text arrival")
                    return inbox_item(mx, si["fingerprint"], small)

                receipt = wait(arrived, 15, "message while bulk gated")
                ended = time.perf_counter_ns()
                if request(bx, "inbox") or relay.counters()["sender_to_receiver_tcp_payload_bytes"] != GATE_BYTES:
                    raise RuntimeError("bulk passed gate early")
                verify_item(mx, receipt, "text", 256, digest)
                relay.release.set()
                for transfer in (job, small):
                    wait(lambda transfer=transfer: True if queue_row(sx, transfer)["status"] == "complete" else None,
                         20, "sender completion")
                rows = request(bx, "inbox")
                if len(rows) != 2 or {r["name"] for r in rows} != set(expected):
                    raise RuntimeError("unexpected folder receipts")
                for row in rows:
                    verify_item(bx, row, "file", size, expected[row["name"]])
            return {"bulk_files": 2, "bytes_per_file": size, "bulk_hashes": expected, "text_sha256": digest,
                    "text_observed_ms": (ended - started) / 1e6, "all_receipts_independently_verified": True,
                    "text_arrived_before_bulk_release": True, "relay_counts": relay.counters()}


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--baseline", type=Path, required=True)
    p.add_argument("--candidate", type=Path, required=True)
    p.add_argument("--repeat", type=int, default=3)
    p.add_argument("--fairness-repeat", type=int, default=3)
    args = p.parse_args()
    if not 1 <= args.repeat <= 10 or not 0 <= args.fairness_repeat <= 10:
        p.error("repeat must be 1–10 and fairness-repeat 0–10")
    bins = {variant: path.resolve(strict=True) for variant, path in
            (("baseline", args.baseline), ("candidate", args.candidate))}
    if not all(path.is_file() for path in bins.values()):
        p.error("provide regular daemon executables")
    hashes = {variant: hash_file(path) for variant, path in bins.items()}
    samples, fairness = [], []
    summaries = {}
    for count, size in ((8, 16 << 20), (16, 8 << 20), (100, 4096)):
        for trial in range(args.repeat):
            for variant in (("baseline", "candidate") if trial % 2 == 0 else ("candidate", "baseline")):
                row = measure_batch(bins[variant], count, size)
                row.update(variant=variant, trial=trial + 1)
                samples.append(row)
        for variant in bins:
            rows = [r for r in samples if r["variant"] == variant and r["files"] == count and r["bytes_per_file"] == size]
            elapsed = [r["observed_completion_ms"] for r in rows]
            active = [r["observed_active_ms"] for r in rows if r["observed_active_ms"] is not None]
            summaries[f"{count}x{size}/{variant}"] = {
                "median_completion_ms": statistics.median(elapsed),
                "range_completion_ms": [min(elapsed), max(elapsed)],
                "median_active_ms": statistics.median(active) if active else None,
                "observed_active_samples": len(active),
            }
    for trial in range(args.fairness_repeat):
        for variant in (("baseline", "candidate") if trial % 2 == 0 else ("candidate", "baseline")):
            row = measure_fairness(bins[variant], trial)
            row.update(variant=variant, trial=trial + 1)
            fairness.append(row)
    if hashes != {variant: hash_file(path) for variant, path in bins.items()}:
        raise RuntimeError("benchmark executable changed")
    print(json.dumps({
        "schema": 1, "environment": platform.platform(), "python": platform.python_version(),
        "daemon_sha256": hashes,
        "method": "Deterministic synthetic paired TLS loopback, fresh process/state for each sample, alternating order. "
                  "10 ms queue polling; active interval begins at first observed sending state (not exact dispatch). "
                  "Fixture generation and independent receipt hash checks outside timed interval. "
                  "No physical throughput, wire overhead, hardware comparison or p95 claim.",
        "samples": samples, "summaries": summaries, "gated_fairness": fairness,
    }, indent=2))


if __name__ == "__main__":
    main()
