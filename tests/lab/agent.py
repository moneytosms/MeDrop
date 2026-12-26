#!/usr/bin/env python3
"""Holds one isolated engine on one machine, driven by JSON lines on stdin.

The engine is stopped by its own process id when stdin closes or goes quiet,
so nothing outlives the script that drives it.
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import queue
import re
import shutil
import signal
import socket
import subprocess
import sys
import threading
import time
from urllib.error import HTTPError
from urllib.request import ProxyHandler, Request, build_opener

QUIET_LIMIT = 40
OPENER = build_opener(ProxyHandler({}))  # control is loopback; never a proxy


class Engine:
    def __init__(self, binaries, root):
        self.binaries, self.root = Path(binaries), Path(root)
        self.process = self.state = None
        # Every run is two devices that never met: drop what an earlier run left here.
        for old in [*self.root.glob("state-*"), self.root / "payload"]:
            shutil.rmtree(old, ignore_errors=True)

    def start(self, state, name, listen="auto"):
        self.stop()
        self.state = self.root / state
        self.state.mkdir(mode=0o700, parents=True, exist_ok=True)
        for stale in ("control.addr", "control.token"):
            (self.state / stale).unlink(missing_ok=True)
        home = self.root / "engine-home"
        home.mkdir(parents=True, exist_ok=True)
        env = dict(os.environ, HOME=str(home), DEVICE_SHARE_IDENTITY_BACKEND="file")
        with open(self.root / "engine.log", "ab") as log:
            self.process = subprocess.Popen(
                [str(self.binaries / "shared"), "--state", str(self.state), "--listen", listen, "--name", name],
                stdin=subprocess.DEVNULL, stdout=log, stderr=log, env=env, start_new_session=True)
        (self.root / "engine.pid").write_text(str(self.process.pid))
        deadline = time.monotonic() + 30
        while not all((self.state / f).is_file() and (self.state / f).stat().st_size
                      for f in ("control.addr", "control.token")):
            if self.process.poll() is not None or time.monotonic() > deadline:
                raise RuntimeError(f"engine did not start, see {self.root / 'engine.log'}")
            time.sleep(0.02)
        return {"pid": self.process.pid}

    def stop(self):
        if self.process is None:
            return {}
        if self.process.poll() is None:
            self.process.terminate()
            try:
                self.process.wait(10)
            except subprocess.TimeoutExpired:
                self.process.kill()
                self.process.wait()
        self.process = None
        (self.root / "engine.pid").unlink(missing_ok=True)
        return {}

    def call(self, path, body=None, method=None):
        address = (self.state / "control.addr").read_text().strip()
        token = (self.state / "control.token").read_text().strip()
        request = Request(f"http://{address}{path}", method=method or ("GET" if body is None else "POST"),
                          data=None if body is None else json.dumps(body).encode(),
                          headers={"Authorization": f"Bearer {token}", "Content-Type": "application/json"})
        try:
            with OPENER.open(request, timeout=20) as response:
                raw = response.read(8 << 20).decode().strip()
                # The first value only, as the apps read it.
                return {"status": response.status, "json": json.JSONDecoder().raw_decode(raw)[0] if raw else None}
        except HTTPError as error:
            return {"status": error.code, "error": error.read(300).decode(errors="replace").strip()}

    def payload(self, name, size):
        path = self.root / "payload" / Path(name).name
        path.parent.mkdir(parents=True, exist_ok=True)
        digest = hashlib.sha256()
        with open(path, "wb") as out:
            left = size
            while left:
                block = os.urandom(min(left, 1 << 20))
                out.write(block)
                digest.update(block)
                left -= len(block)
        return {"path": str(path), "sha256": digest.hexdigest()}

    def sha(self, path):
        full = Path(path)
        if not full.is_absolute():
            full = self.state / full
        digest = hashlib.sha256()
        with open(full, "rb") as source:
            while block := source.read(1 << 20):
                digest.update(block)
        return {"sha256": digest.hexdigest()}

    def reach(self, address):
        """Whether this machine can open a TCP connection to ip:port."""
        host, port = address.rsplit(":", 1)
        try:
            socket.create_connection((host, int(port)), timeout=4).close()
            return {"reachable": True}
        except OSError as error:
            return {"reachable": False, "why": type(error).__name__}

    def connections(self):
        """Linux: bytes moved so far on each established connection of the engine."""
        if self.process is None:
            return {}
        out = subprocess.run(["ss", "-Htinp", "state", "established"],
                             capture_output=True, text=True, timeout=10).stdout
        traffic, remote = {}, None
        for line in out.splitlines():
            if not line[:1].isspace():
                remote = line.split()[3] if f"pid={self.process.pid}," in line else None
            elif remote:
                moved = [int(n) for n in re.findall(r"bytes_(?:acked|received):(\d+)", line)]
                traffic[remote] = sum(moved)
        return traffic


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--bin", required=True)
    parser.add_argument("--root", required=True)
    args = parser.parse_args()
    engine = Engine(args.bin, args.root)
    lines = queue.Queue()

    def read():
        for line in sys.stdin:
            lines.put(line)
        lines.put(None)

    def interrupted(*_):
        raise SystemExit(130)

    for sig in (signal.SIGINT, signal.SIGTERM, signal.SIGHUP):
        signal.signal(sig, interrupted)
    threading.Thread(target=read, daemon=True).start()
    operations = {"start": engine.start, "stop": engine.stop, "call": engine.call,
                  "payload": engine.payload, "sha": engine.sha, "reach": engine.reach,
                  "connections": engine.connections}
    try:
        while True:
            try:
                line = lines.get(timeout=QUIET_LIMIT)
            except queue.Empty:
                return
            if line is None:
                return
            if not line.strip():
                continue  # heartbeat
            try:
                request = json.loads(line)
                reply = {"ok": operations[request.pop("op")](**request)}
            except Exception as error:  # the driver decides what a failure means
                reply = {"fail": f"{type(error).__name__}: {error}"}
            print(json.dumps(reply), flush=True)
    finally:
        engine.stop()


if __name__ == "__main__":
    main()
