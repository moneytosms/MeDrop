#!/usr/bin/env python3
"""Measure cold CLI processes against one warm daemon and a separate Linux idle window."""

import argparse
import hashlib
import json
import math
import os
from pathlib import Path
import platform
import shutil
import statistics
import subprocess
import tempfile
import time


def hash_file(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def proc_sample(pid):
    proc = Path("/proc") / str(pid)
    # comm (the executable name) can contain spaces and parentheses.
    rest = (proc / "stat").read_text().rsplit(")", 1)[1].split()
    rss = next(line for line in (proc / "status").read_text().splitlines()
               if line.startswith("VmRSS:"))
    return {
        "user_ticks": int(rest[11]),  # stat field 14; rest starts at field 3
        "system_ticks": int(rest[12]),
        "start_ticks": int(rest[19]),
        "rss_kib": int(rss.split()[1]),
    }


def idle_window(proc, seconds, ticks_per_second):
    samples = []
    t0 = time.perf_counter_ns()
    for offset in range(seconds + 1):
        delay = (t0 + offset * 1_000_000_000 - time.perf_counter_ns()) / 1e9
        if delay > 0:
            time.sleep(delay)
        if proc.poll() is not None:
            raise RuntimeError("daemon exited during idle sampling")
        row = proc_sample(proc.pid)
        samples.append({"elapsed_seconds": (time.perf_counter_ns() - t0) / 1e9, **row})
    first, last = samples[0], samples[-1]
    if any(row["start_ticks"] != first["start_ticks"] for row in samples):
        raise RuntimeError("daemon process identity changed")
    wall_seconds = last["elapsed_seconds"] - first["elapsed_seconds"]
    user_ticks = last["user_ticks"] - first["user_ticks"]
    system_ticks = last["system_ticks"] - first["system_ticks"]
    cpu_seconds = (user_ticks + system_ticks) / ticks_per_second
    rss = [row["rss_kib"] for row in samples]
    return {
        "duration_seconds": wall_seconds,
        "clock_ticks_per_second": ticks_per_second,
        "user_ticks_delta": user_ticks,
        "system_ticks_delta": system_ticks,
        "cpu_seconds": cpu_seconds,
        "cpu_percent_of_one_logical_core": 100 * cpu_seconds / wall_seconds,
        "median_rss_kib": statistics.median(rss),
        "min_rss_kib": min(rss),
        "max_sampled_rss_kib": max(rss),
        "samples": samples,
    }


def run(args):
    ticks_per_second = os.sysconf("SC_CLK_TCK")
    with tempfile.TemporaryDirectory(prefix="share-idle-benchmark-") as tmp:
        root = Path(tmp)
        state = root / "state"
        cli = root / "share"
        daemon = root / "shared"
        shutil.copyfile(args.cli, cli)
        shutil.copyfile(args.daemon, daemon)
        originals = {label: hash_file(path) for label, path in (("cli", cli), ("daemon", daemon))}
        for binary in (cli, daemon):
            binary.chmod(0o500)

        env = {key: value for key, value in os.environ.items()
               if not key.lower().endswith("_proxy")}
        env.update(HOME=str(root), XDG_CONFIG_HOME=str(root / "config"), NO_PROXY="*")
        label = "idle-benchmark"
        with (root / "daemon.log").open("w+") as log:
            proc = subprocess.Popen(
                [daemon, "--state", state, "--name", label, "--listen", "127.0.0.1:0"],
                cwd=root, env=env, stdin=subprocess.DEVNULL, stdout=log, stderr=log,
            )
            try:
                def invoke():
                    return subprocess.run(
                        [cli, "--state", state, "--json", "status"],
                        cwd=root, env=env, stdin=subprocess.DEVNULL,
                        capture_output=True, check=True, timeout=3,
                    ).stdout

                def response_identity(output):
                    reply = json.loads(output)
                    if not reply["address"].startswith("127.0.0.1:") or not reply["fingerprint"]:
                        raise RuntimeError("expected a loopback status response with an identity")
                    return (reply["address"], reply["fingerprint"])

                deadline = time.monotonic() + 12
                while True:
                    if proc.poll() is not None:
                        raise RuntimeError("daemon exited during startup")
                    try:
                        identity = response_identity(invoke())
                        break
                    except (subprocess.CalledProcessError, subprocess.TimeoutExpired) as exc:
                        if time.monotonic() >= deadline:
                            raise RuntimeError("daemon readiness timed out") from exc
                        time.sleep(.025)

                for _ in range(5):
                    if response_identity(invoke()) != identity:
                        raise RuntimeError("daemon identity changed during warm-up")

                values = []
                for _ in range(args.samples):
                    start = time.perf_counter_ns()
                    output = invoke()
                    elapsed = time.perf_counter_ns() - start
                    if response_identity(output) != identity:
                        raise RuntimeError("daemon identity changed")
                    values.append(elapsed / 1e6)

                # Keep the idle window disjoint from CLI operations and let activity settle.
                time.sleep(2)
                idle = idle_window(proc, args.idle_seconds, ticks_per_second)
                if {label: hash_file(path) for label, path in (("cli", cli), ("daemon", daemon))} != originals:
                    raise RuntimeError("a benchmark executable changed during the run")
            finally:
                if proc.poll() is None:
                    proc.terminate()
                    try:
                        proc.wait(timeout=5)
                    except subprocess.TimeoutExpired:
                        proc.kill()
                        proc.wait(timeout=5)

    ordered = sorted(values)
    return {
        "schema": 1,
        "environment": {"platform": platform.platform(), "python": platform.python_version()},
        "executables_sha256": originals,
        "transport": "authenticated local control over IPv4 loopback only",
        "cli_status": {
            "samples_ms": values,
            "median_ms": statistics.median(values),
            "p95_nearest_rank_ms": ordered[math.ceil(.95 * len(ordered)) - 1],
            "min_ms": ordered[0],
            "max_ms": ordered[-1],
        },
        "idle_daemon": idle,
        "method": (
            "One daemon, clean temporary state, no peers, transfers, or discovery helpers. "
            "Five untimed warm-ups after readiness. CLI timing includes each fresh process "
            "launch, authenticated status RPC, output capture, and process exit; status JSON "
            "validation is outside timing. Immediately afterward, a 2-second settle precedes "
            "the idle sampling window; no CLI requests are made during that window. RSS is "
            "sampled per process, not peak or system memory; CPU is procfs user+system clock "
            "ticks for the process, so zero delta only indicates activity below measurement "
            "resolution in this window. Host load, OS cache, and scheduling affect results."
        ),
    }


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--cli", type=Path, required=True)
    parser.add_argument("--daemon", type=Path, required=True)
    parser.add_argument("--samples", type=int, default=30)
    parser.add_argument("--idle-seconds", type=int, default=15)
    args = parser.parse_args()
    if platform.system() != "Linux" or not Path("/proc/self/stat").is_file():
        parser.error("Linux procfs is required")
    if not 20 <= args.samples <= 1000:
        parser.error("--samples must be between 20 and 1000")
    if not 5 <= args.idle_seconds <= 120:
        parser.error("--idle-seconds must be between 5 and 120")
    try:
        print(json.dumps(run(args), indent=2))
    except (RuntimeError, OSError, ValueError, subprocess.SubprocessError) as exc:
        parser.exit(1, f"Benchmark failed: {exc}\n")
