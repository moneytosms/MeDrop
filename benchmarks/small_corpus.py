#!/usr/bin/env python3
"""Observe one bounded directory transfer using two disposable loopback daemons."""

import argparse
import contextlib
import hashlib
import json
from pathlib import Path
import platform
import tempfile
import time

from queue_fairness import (disposable_daemon, enqueue, hash_file, peer_payload,
                            queue_row, request, verify_item, wait)

CORPUS_REPLY_LIMIT = 32 << 20


def run(args, binary):
    executable_digest = hash_file(binary)
    with tempfile.TemporaryDirectory(prefix="device-share-corpus-benchmark-") as directory:
        workspace = Path(directory)
        source = workspace / "corpus"
        source.mkdir()
        expected = {}
        # Deterministic synthetic bytes; no existing user paths.
        for i in range(args.count):
            name = f"fixture-{i:05d}.bin"
            payload = hashlib.shake_256(f"small-corpus-v1/{i}".encode()).digest(args.file_bytes)
            (source / name).write_bytes(payload)
            expected[name] = hashlib.sha256(payload).hexdigest()
        manifest = hashlib.sha256(json.dumps(expected, sort_keys=True).encode()).hexdigest()
        with contextlib.ExitStack() as stack:
            sender, receiver = [
                stack.enter_context(disposable_daemon(binary, workspace, label))
                for label in ("sender", "receiver")
            ]
            sx, _, sender_id = sender
            rx, _, receiver_id = receiver
            request(sx, "peers", peer_payload(receiver_id))
            request(rx, "peers", peer_payload(sender_id))
            job, started, accepted = enqueue(sx, receiver_id, "file", {"paths": [str(source)]},
                                             reply_limit=CORPUS_REPLY_LIMIT, control_timeout=min(args.timeout, 30))

            def completed():
                row = queue_row(sx, job, reply_limit=CORPUS_REPLY_LIMIT, control_timeout=min(args.timeout, 30))
                return row if row.get("status") == "complete" else None

            wait(completed, args.timeout, "sender directory completion", poll_interval=.5)
            observed = time.perf_counter_ns()
            # Receipt enumeration and independent disk digest verification
            # are outside the reported completion interval.
            inbox = request(rx, "inbox", reply_limit=CORPUS_REPLY_LIMIT, control_timeout=min(args.timeout, 30))
            if len(inbox) != args.count:
                raise RuntimeError("directory receipt count differs from fixture count")
            names, keys = set(), set()
            for item in inbox:
                name = item.get("name")
                key = item.get("transfer_key")
                expected_prefix = f"{sender_id['fingerprint']}-{job}-"
                if (name not in expected or name in names or not isinstance(key, str)
                        or not key.startswith(expected_prefix) or key in keys):
                    raise RuntimeError("unexpected directory receipt or duplicate")
                suffix = key[len(expected_prefix):]
                if (not suffix.isdecimal() or not 0 <= int(suffix) < args.count
                        or str(int(suffix)) != suffix):
                    raise RuntimeError("unexpected directory item index")
                verify_item(rx, item, "file", args.file_bytes, expected[name])
                names.add(name)
                keys.add(key)
            if names != set(expected):
                raise RuntimeError("directory verification incomplete")
    if hash_file(binary) != executable_digest:
        raise RuntimeError("daemon executable changed during the benchmark")
    total = args.count * args.file_bytes
    seconds = (observed - started) / 1e9
    return {"schema": 1, "environment": platform.platform(), "python": platform.python_version(),
            "daemon_sha256": executable_digest, "transport": "two isolated authenticated IPv4 loopback daemons",
            "files": args.count, "bytes_per_file": args.file_bytes, "logical_bytes": total,
            "fixture_manifest_sha256": manifest, "enqueue_ms": (accepted - started) / 1e6,
            "observed_sender_completion_ms": seconds * 1000,
            "logical_completion_mib_per_second": (total / (1 << 20)) / seconds,
            "all_receipts_independently_verified": True,
            "method": "One native directory queue operation from local control POST to observed sender completion, "
                      "including queue scheduling and 500 ms polling. Fixture generation, receipt enumeration and "
                      "independent disk hashes excluded. No wire, physical throughput, or peak memory claim."}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--daemon", type=Path, required=True)
    parser.add_argument("--count", type=int, default=32, help="number of synthetic files (1–10,000)")
    parser.add_argument("--file-bytes", type=int, default=4096)
    parser.add_argument("--timeout", type=float, default=180, help="increase explicitly for a large corpus (max 1800s)")
    args = parser.parse_args()
    if (not 1 <= args.count <= 10000 or not 1 <= args.file_bytes <= 64 << 10
            or args.count * args.file_bytes > 64 << 20 or not 5 <= args.timeout <= 1800):
        parser.error("invalid bounded corpus or timeout")
    binary = args.daemon.resolve(strict=True)
    if not binary.is_file():
        parser.error("provide a regular daemon executable")
    print(json.dumps(run(args, binary), indent=2))


if __name__ == "__main__":
    main()
