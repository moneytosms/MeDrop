#!/usr/bin/env python3
"""Measure a cold CLI enqueue and verified delivery between two local daemon processes."""

import argparse
import hashlib
import json
import os
import math
import statistics
import platform
from pathlib import Path
import subprocess
import tempfile
import time


def wait(fn, seconds=45):
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        value = fn()
        if value is not None:
            return value
        time.sleep(0.025)
    raise TimeoutError("condition not reached before the benchmark deadline")


def hash_file(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def peak_rss_kib(proc):
    try:
        lines = Path(f"/proc/{proc.pid}/status").read_text().splitlines()
    except OSError:
        return None
    for line in lines:
        if line.startswith("VmHWM:"):
            return int(line.split()[1])
    return None


def run(args):
    with tempfile.TemporaryDirectory(prefix="share-benchmark-") as tmp:
        base = Path(tmp)
        states = [base / "left", base / "right"]
        procs = []
        log = (base / "daemons.log").open("w+")
        options = {"check": True, "capture_output": True, "text": True, "timeout": 10}

        def cli(state, *subcommand):
            return subprocess.run([args.cli, "--state", str(state), *subcommand], **options).stdout.strip()

        def as_json(state, subcommand):
            return json.loads(cli(state, "--json", subcommand))

        def start(row, name):
            proc = subprocess.Popen(
                [args.daemon, "--state", str(row), "--name", name, "--listen", "127.0.0.1:0"],
                stdout=log, stderr=log,
            )
            procs.append(proc)
            wait(lambda: True if (row / "control.addr").exists() and (row / "control.token").exists() else None)

        try:
            for state, label in zip(states, ("left", "right")):
                start(state, label)
            a, b = states
            left, right = (as_json(s, "status") for s in states)
            cli(a, "pair", "right", right["address"], right["fingerprint"])
            cli(b, "pair", "left", left["address"], left["fingerprint"])
            records = []
            cases = [(f"{size} MiB", 1, size << 20) for size in args.mib]
            if args.small_files:
                cases += [("1 KiB file", 1, 1024), ("folder with 4 KiB files", args.small_files, 4096)]
            for case, (label, count, size) in enumerate(cases):
                for trial in range(args.repeat):
                    name = f"case-{case}-{trial}"
                    source = base / name
                    if count > 1:
                        source.mkdir()
                    files = [source / f"{name}-{j}.bin" for j in range(count)] if count > 1 else [source]
                    for fixture in files:
                        with fixture.open("wb") as stream:
                            for offset in range(0, size, 1 << 20):
                                stream.write(os.urandom(min(size-offset, 1 << 20)))
                    expected = {f.name: hash_file(f) for f in files}
                    t0 = time.perf_counter_ns()
                    cli(a, "send", "right", str(source))
                    t1 = time.perf_counter_ns()

                    def find_bodies():
                        found = {}
                        for item in as_json(b, "inbox"):
                            received = b / item["path"]
                            if received.name in expected and received.stat().st_size == size:
                                found[received.name] = received
                        return found if len(found) == count else None

                    receiving = wait(find_bodies)
                    t2 = time.perf_counter_ns()
                    checks = {name: hash_file(path) for name, path in receiving.items()}
                    if checks != expected:
                        raise RuntimeError("received file digest differs")
                    manifest = hashlib.sha256(json.dumps(expected, sort_keys=True).encode()).hexdigest()
                    records.append({
                        "case": label, "trial": trial + 1, "files": count, "bytes": count * size,
                        "cli_enqueue_ms": (t1 - t0) / 1e6, "observed_arrival_ms": (t2 - t0) / 1e6,
                        "verified": True, "fixture_manifest_sha256": manifest,
                    })
                    for fixture in files:
                        fixture.unlink()
                    if count > 1:
                        source.rmdir()
            summaries = {}
            for label, _, _ in cases:
                times = sorted(row["observed_arrival_ms"] for row in records if row["case"] == label)
                summaries[label] = {
                    "samples": len(times), "median_ms": statistics.median(times),
                    "min_ms": times[0], "max_ms": times[-1],
                    **({"p95_nearest_rank_ms": times[math.ceil(.95 * len(times)) - 1]}
                       if len(times) >= 20 else {}),
                }
            print(json.dumps({
                "environment": platform.platform(), "python": platform.python_version(),
                "transport": "isolated loopback, TLS", "samples": records, "summary": summaries,
                "executables_sha256": {label: hash_file(Path(path))
                    for label, path in (("cli", args.cli), ("daemon", args.daemon))},
                "daemon_peak_rss_kib": {
                    label: peak_rss_kib(proc) for label, proc in zip(("sender", "receiver"), procs)
                },
                "method": "Arrival includes queue scheduling, CLI polling/launch and local disk. "
                          "Source fixture generation and independent digest check are not timed.",
            }, indent=2))
        except Exception:
            log.seek(0)
            print(log.read(), file=__import__("sys").stderr)
            raise
        finally:
            for proc in procs:
                if proc.poll() is None:
                    proc.terminate()
                    try:
                        proc.wait(timeout=5)
                    except subprocess.TimeoutExpired:
                        proc.kill()
                        proc.wait(timeout=5)
            log.close()


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--daemon", type=lambda p: str(Path(p).resolve()), required=True)
    parser.add_argument("--cli", type=lambda p: str(Path(p).resolve()), required=True)
    parser.add_argument("--mib", type=int, nargs="+", default=[1, 16, 64])
    parser.add_argument("--repeat", type=int, default=1, help="repeat each workload, up to 30")
    parser.add_argument("--small-files", type=int, default=0, help="also measure a 1 KiB file and folder with N files (2–64)")
    options = parser.parse_args()
    if not 1 <= options.repeat <= 30 or not (options.small_files == 0 or 2 <= options.small_files <= 64):
        parser.error("invalid repeat or small-file count")
    if options.repeat * (sum(options.mib) << 20) > 4 << 30:
        parser.error("requested payloads exceed the 4 GiB per-run limit")
    if len(set(options.mib)) != len(options.mib):
        parser.error("provide unique workload sizes; use --repeat for repeats")
    if any(x < 1 or x > 1024 for x in options.mib):
        parser.error("payloads must be between 1 and 1024 MiB")
    run(options)
