#!/usr/bin/env python3
"""Time whole sends between two engines on one machine, optionally against croc.

Both ends run on loopback, so this measures what the software costs, not a
network. Every received file is checked by SHA-256. See SPEED.md.
"""
import argparse
import hashlib
import http.client
import json
import os
import secrets
import shutil
import statistics
import subprocess
import tempfile
import time
from pathlib import Path

CASES = "1x4K:15,1x1M:15,1x100M:7,1x1024M:5,1000x4K:5,500x3M:5"
CROC_PORTS = "9611,9612,9613,9614,9615"


class Engine:
    def __init__(self, binary, state, name):
        self.state = state
        self.log = open(state.parent / f"{name}.log", "w")
        self.process = subprocess.Popen(
            [binary, "--state", str(state), "--name", name, "--listen", "127.0.0.1:0"],
            stdout=self.log, stderr=self.log)
        for _ in range(1000):
            try:
                self.address = (state / "control.addr").read_text()
                self.token = (state / "control.token").read_text()
                self.self = self.call("GET", "/v1/status")
                return
            except (OSError, http.client.HTTPException):
                time.sleep(0.02)
        raise RuntimeError(f"{binary} did not start")

    def call(self, method, path, body=None):
        connection = http.client.HTTPConnection(self.address, timeout=120)
        connection.request(method, path, None if body is None else json.dumps(body),
                           {"Authorization": "Bearer " + self.token})
        response = connection.getresponse()
        data = response.read()
        connection.close()
        if response.status >= 300:
            raise RuntimeError(f"{path}: {response.status} {data[:200]}")
        return json.loads(data) if data.strip() else None

    def stop(self):
        self.process.terminate()
        self.process.wait(30)


def make(root, count, size):
    """Random files, so nothing compresses. Returns their sorted digests."""
    digests = []
    for i in range(count):
        folder = root / f"d{i // 100}" if count > 100 else root
        folder.mkdir(parents=True, exist_ok=True)
        digest = hashlib.sha256()
        with open(folder / f"f{i}.bin", "wb") as out:
            for offset in range(0, size, 1 << 20):
                block = os.urandom(min(size - offset, 1 << 20))
                out.write(block)
                digest.update(block)
        digests.append(digest.hexdigest())
    return sorted(digests)


def digests_of(root):
    found = []
    for path in root.rglob("*"):
        if path.is_file():
            with open(path, "rb") as f:
                found.append(hashlib.file_digest(f, "sha256").hexdigest())
    return sorted(found)


def medrop(pair, source, count, out):
    sender = pair[0]
    started = time.perf_counter()
    job = sender.call("POST", "/v1/send", {"peer": "receiver", "paths": [str(source)]})["id"]
    while True:
        status = next(j for j in sender.call("GET", "/v1/queue") if j["id"] == job)
        if status["status"] == "complete":
            return time.perf_counter() - started
        if status["status"] == "failed" or time.perf_counter() - started > 600:
            raise RuntimeError(status.get("error") or "timed out")
        time.sleep(0.002 if count < 200 else 0.01)


def croc(binary, work, source, out):
    """croc through its own relay on loopback, from starting the sender until
    the receiver has exited. A relay refuses clients that come back too often,
    so each run gets a fresh one, started before the clock."""
    server = subprocess.Popen([binary, "relay", "--host", "127.0.0.1", "--ports", CROC_PORTS],
                              stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    time.sleep(1)
    try:
        return croc_send(binary, work, source, out)
    finally:
        server.terminate()
        server.wait(30)


def croc_send(binary, work, source, out):
    # croc names its room after the first four characters, so they must differ.
    env = dict(os.environ, CROC_SECRET=f"{secrets.randbelow(9000) + 1000}-{secrets.token_hex(8)}")
    relay = [binary, "--yes", "--relay", "127.0.0.1:9611"]
    log = work / "croc.log"
    started = time.perf_counter()
    with open(log, "w") as out_log:
        sender = subprocess.Popen(relay + ["send", "--no-local", str(source)], env=env,
                                  stdin=subprocess.DEVNULL, stdout=out_log, stderr=out_log)
        try:
            while "croc --relay" not in log.read_text(errors="replace"):
                if sender.poll() is not None or time.perf_counter() - started > 60:
                    raise RuntimeError("croc sender: " + log.read_text(errors="replace")[-300:])
                time.sleep(0.005)
            subprocess.run(relay + ["--overwrite"], env=env, cwd=out, check=True, timeout=600,
                           stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            elapsed = time.perf_counter() - started
            sender.wait(60)
            return elapsed
        finally:
            if sender.poll() is None:
                sender.kill()


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--daemon", required=True, help="shared binary to measure")
    p.add_argument("--baseline", help="older shared binary to compare with")
    p.add_argument("--croc", help="croc binary to compare with")
    p.add_argument("--cases", default=CASES, help="COUNTxSIZE:runs, comma separated")
    p.add_argument("--work", default=".", help="where to put files; a real disk, not tmpfs")
    a = p.parse_args()
    work = Path(tempfile.mkdtemp(prefix="send-speed-", dir=a.work)).resolve()
    engines, results = {}, []
    try:
        for label, binary in (("medrop", a.daemon), ("baseline", a.baseline)):
            if not binary:
                continue
            (work / label).mkdir()
            pair = [Engine(binary, work / label / name, name) for name in ("sender", "receiver")]
            engines[label] = pair
            for here, there in (pair, pair[::-1]):
                other = "receiver" if there is pair[1] else "sender"
                here.call("POST", "/v1/peers", {"name": other, "address": there.self["address"],
                                                "fingerprint": there.self["fingerprint"]})
            inbox = work / label / "received"
            inbox.mkdir()
            pair[1].call("POST", "/v1/config", {"receiving": {"default_dir": str(inbox)}})
        tools = list(engines)
        if a.croc:
            tools.append("croc")
        for spec in a.cases.split(","):
            shape, runs = spec.split(":")
            count, size = shape.split("x")
            count, size = int(count), int(size[:-1]) * {"K": 1 << 10, "M": 1 << 20}[size[-1]]
            times = {tool: [] for tool in tools}
            # One tool at a time: run in turns, one tool's unwritten files and
            # deletions show up in the next tool's timings.
            for tool in tools:
                os.sync()
                time.sleep(3)
                for run in range(int(runs)):
                    source = work / f"src-{secrets.token_hex(4)}"
                    want = make(source, count, size)
                    out = work / "croc-out" if tool == "croc" else work / tool / "received"
                    out.mkdir(exist_ok=True)
                    os.sync()
                    time.sleep(2 if count * size > 50 << 20 else 0.2)
                    sent = source / "f0.bin" if count == 1 else source
                    try:
                        if tool == "croc":
                            elapsed = croc(a.croc, work, sent, out)
                        else:
                            elapsed = medrop(engines[tool], sent, count, out)
                        if digests_of(out) != want:
                            raise RuntimeError("received files differ")
                        times[tool].append(elapsed)
                    except Exception as error:  # a failed run is reported, never counted
                        print(f"  {shape} {tool} run {run}: FAILED {error}", flush=True)
                    shutil.rmtree(source)
                    shutil.rmtree(out)
                    out.mkdir()
            row = {"case": shape}
            for tool, seen in times.items():
                if seen:
                    row[tool] = {"median_s": round(statistics.median(seen), 4), "min_s": round(min(seen), 4),
                                 "max_s": round(max(seen), 4), "runs": len(seen)}
            results.append(row)
            print(json.dumps(row), flush=True)
    finally:
        for pair in engines.values():
            for engine in pair:
                engine.stop()
        shutil.rmtree(work, ignore_errors=True)
    print(json.dumps(results))


if __name__ == "__main__":
    main()
