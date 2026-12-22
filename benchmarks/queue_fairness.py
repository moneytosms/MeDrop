#!/usr/bin/env python3
"""Measure native small-message delivery while bulk TLS traffic is gated on loopback.

Three disposable daemons; no third-party target, OS clipboard, service install,
TLS interception or existing daemon state. This is a fairness microbenchmark,
not a physical network performance test.
"""

import argparse
import contextlib
import hashlib
import http.client
import json
import os
from pathlib import Path
import platform
import re
import socket
import stat
import statistics
import subprocess
import tempfile
import threading
import time

GATE_BYTES = 128 << 10
CHUNK_BYTES = 64 << 10
MAX_REPLY = 4 << 20
MAX_CONNECTIONS = 8
PIN = re.compile(r"[0-9a-f]{64}\Z")


def hash_file(path):
    with path.open("rb") as stream:
        return hashlib.file_digest(stream, "sha256").hexdigest()


def loopback_endpoint(value):
    host, sep, port = value.rpartition(":")
    if not sep or host != "127.0.0.1" or not port.isdecimal() or not 1 <= int(port) <= 65535:
        raise RuntimeError("benchmark requires exact IPv4 loopback endpoints")
    return host, int(port)


def request(state, route, payload=None, expected=200, reply_limit=MAX_REPLY, control_timeout=5):
    host, port = loopback_endpoint((state / "control.addr").read_text().strip())
    token = (state / "control.token").read_text().strip()
    conn = http.client.HTTPConnection(host, port, timeout=control_timeout)
    try:
        conn.request("POST" if payload is not None else "GET", "/v1/" + route,
                     json.dumps(payload) if payload is not None else None,
                     {"Authorization": "Bearer " + token, "Content-Type": "application/json"})
        reply = conn.getresponse()
        if reply.status != expected:
            raise RuntimeError(f"unexpected local {route} status {reply.status}")
        body = reply.read(reply_limit + 1)
        if len(body) > reply_limit:
            raise RuntimeError("benchmark control response exceeded its limit")
        return json.loads(body)
    finally:
        conn.close()


def wait(fn, seconds, label, poll_interval=.025):
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        result = fn()
        if result is not None:
            return result
        time.sleep(poll_interval)
    raise TimeoutError(label + " timed out")


@contextlib.contextmanager
def disposable_daemon(binary, workspace, name):
    state = workspace / name
    # Do not use a user's keychain, home directory, proxy configuration or state.
    home = workspace / (name + "-home")
    home.mkdir()
    env = {key: value for key, value in os.environ.items() if not key.lower().endswith("_proxy")}
    env.update(HOME=str(home), XDG_CONFIG_HOME=str(home / ".config"), NO_PROXY="*",
               DEVICE_SHARE_IDENTITY_BACKEND="file")
    proc = subprocess.Popen(
        [binary, "--state", state, "--name", name, "--listen", "127.0.0.1:0"],
        cwd=workspace, env=env, stdin=subprocess.DEVNULL,
        stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )
    try:
        def ready():
            if proc.poll() is not None:
                raise RuntimeError("disposable daemon exited during setup")
            if not all((state / filename).is_file() for filename in ("control.addr", "control.token")):
                return None
            try:
                reply = request(state, "status")
            except (OSError, http.client.HTTPException):
                return None
            loopback_endpoint(reply["address"])
            if reply["name"] != name or not PIN.fullmatch(reply["fingerprint"]):
                raise RuntimeError("unexpected disposable daemon identity")
            return reply

        yield state, proc, wait(ready, 12, "daemon startup")
    finally:
        if proc.poll() is None:
            proc.terminate()
            try:
                proc.wait(timeout=6)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait(timeout=5)


class GatedRelay:
    """Bounded raw TCP relay. All TLS authentication stays end-to-end.

    The aggregate sender->receiver prefix is forwarded before the gate closes.
    No application headers, certificates, or plaintext are parsed.
    """

    def __init__(self, target):
        self.target = loopback_endpoint(target)
        self.stop = threading.Event()
        self.release = threading.Event()
        self.reached = threading.Event()
        self.lock = threading.Lock()
        self.upstream_lock = threading.Lock()
        self.sockets = []
        self.pumps = []
        self.upstream = 0
        self.downstream = 0
        self.accepted = 0
        self.connection_limit_exceeded = False
        self.listener = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
        self.listener.bind(("127.0.0.1", 0))
        self.listener.listen(MAX_CONNECTIONS)
        self.listener.settimeout(.2)
        self.address = f"127.0.0.1:{self.listener.getsockname()[1]}"
        self.acceptor = threading.Thread(target=self._accept, daemon=True)

    def __enter__(self):
        self.acceptor.start()
        return self

    def __exit__(self, *_):
        self.stop.set()
        self.release.set()
        self.listener.close()
        self.acceptor.join(timeout=4)
        # The acceptor is the sole creator of sockets/threads. It is stopped
        # before closing every tunnel; no worker survives the context.
        with self.lock:
            sockets, pumps = list(self.sockets), list(self.pumps)
        for sock in sockets:
            try:
                sock.shutdown(socket.SHUT_RDWR)
            except OSError:
                pass
            sock.close()
        for pump in pumps:
            pump.join(timeout=3)
        if self.acceptor.is_alive() or any(pump.is_alive() for pump in pumps):
            raise RuntimeError("relay worker failed to stop within its bound")

    def _accept(self):
        while not self.stop.is_set():
            try:
                client, _ = self.listener.accept()
            except TimeoutError:
                continue
            except OSError:
                return
            with self.lock:
                self.accepted += 1
                over_limit = self.accepted > MAX_CONNECTIONS
                if over_limit:
                    self.connection_limit_exceeded = True
            if over_limit or self.stop.is_set():
                client.close()
                continue
            try:
                upstream = socket.create_connection(self.target, timeout=2)
            except OSError:
                client.close()
                continue
            for sock in (client, upstream):
                sock.settimeout(.2)
            directional = [
                threading.Thread(target=self._pump, args=(client, upstream, True), daemon=True),
                threading.Thread(target=self._pump, args=(upstream, client, False), daemon=True),
            ]
            with self.lock:
                self.sockets.extend((client, upstream))
                self.pumps.extend(directional)
            for pump in directional:
                pump.start()

    def _forward(self, target, data, upstream):
        remaining = memoryview(data)
        while remaining and not self.stop.is_set():
            if upstream:
                if not self.release.is_set():
                    with self.lock:
                        prefix_left = GATE_BYTES - self.upstream
                    if prefix_left <= 0:
                        self.reached.set()
                        if not self.release.wait(.2):
                            continue
                        prefix_left = len(remaining)
                    piece = remaining[:prefix_left]
                else:
                    piece = remaining
            else:
                piece = remaining
            try:
                count = target.send(piece)
            except TimeoutError:
                continue
            if count <= 0:
                return
            with self.lock:
                if upstream:
                    self.upstream += count
                    if self.upstream >= GATE_BYTES:
                        self.reached.set()
                else:
                    self.downstream += count
            remaining = remaining[count:]

    def _pump(self, source, target, upstream):
        try:
            while not self.stop.is_set():
                try:
                    data = source.recv(CHUNK_BYTES)
                except TimeoutError:
                    continue
                if not data:
                    break
                if upstream:
                    # Serialize aggregate prefix accounting across the
                    # bounded set of possible retry connections.
                    with self.upstream_lock:
                        self._forward(target, data, True)
                else:
                    self._forward(target, data, False)
        except OSError:
            # A normal close, refusal or cancelled transfer terminates the
            # corresponding direction. Receipt/attempt validation decides
            # whether the benchmark succeeded.
            pass
        finally:
            try:
                target.shutdown(socket.SHUT_WR)
            except OSError:
                pass

    def counters(self):
        with self.lock:
            if self.connection_limit_exceeded:
                raise RuntimeError("benchmark relay exceeded bounded connection allowance")
            return {
                "sender_to_receiver_tcp_payload_bytes": self.upstream,
                "receiver_to_sender_tcp_payload_bytes": self.downstream,
                "accepted_connections": self.accepted,
            }


def peer_payload(identity, address=None):
    return {"name": identity["name"], "fingerprint": identity["fingerprint"],
            "address": address if address is not None else identity["address"]}


def enqueue(state, identity, kind, payload, reply_limit=MAX_REPLY, control_timeout=5):
    before = time.perf_counter_ns()
    row = request(state, "send", {"peer": identity["name"], "kind": kind,
                                  "target_fingerprint": identity["fingerprint"], **payload}, expected=202, reply_limit=reply_limit, control_timeout=control_timeout)
    after = time.perf_counter_ns()
    if (not PIN.fullmatch(row.get("id", "")) or row.get("status") != "queued"
            or row.get("target_fingerprint") != identity["fingerprint"] or row.get("kind") != kind):
        raise RuntimeError("unexpected pinned queue receipt")
    return row["id"], before, after


def queue_row(state, transfer, reply_limit=MAX_REPLY, control_timeout=5):
    rows = [row for row in request(state, "queue", reply_limit=reply_limit, control_timeout=control_timeout) if row.get("id") == transfer]
    if len(rows) != 1:
        raise RuntimeError("expected exactly one queue entry")
    row = rows[0]
    if row.get("status") in ("failed", "cancelled", "expired") or row.get("attempts") != 0:
        raise RuntimeError("benchmark transfer failed or retried")
    return row


def inbox_item(state, sender_pin, job_id):
    key = f"{sender_pin}-{job_id}-0"
    rows = [row for row in request(state, "inbox") if row.get("transfer_key") == key]
    if len(rows) > 1:
        raise RuntimeError("duplicate receipt for benchmark transfer")
    return rows[0] if rows else None


def verify_item(state, row, kind, size, digest):
    if row.get("kind") != kind or row.get("size") != size or row.get("digest") != digest:
        raise RuntimeError("inbox metadata does not match fixture")
    selected = Path(row["path"])
    if not selected.is_absolute():
        selected = state / selected
    resolved = selected.resolve(strict=True)
    if not resolved.is_relative_to(state.resolve()) or not stat.S_ISREG(selected.lstat().st_mode):
        raise RuntimeError("fixture receipt is not a contained regular file")
    if resolved.stat().st_size != size or hash_file(resolved) != digest:
        raise RuntimeError("independent fixture byte/digest verification failed")


def make_fixture(path, size, trial):
    digest = hashlib.sha256()
    with path.open("xb") as stream:
        for offset in range(0, size, 1 << 20):
            body = hashlib.shake_256(f"queue-fairness-v1/{trial}/{offset}".encode()).digest(min(size - offset, 1 << 20))
            stream.write(body)
            digest.update(body)
    return digest.hexdigest()


def proc_metrics(proc):
    # Metrics are optional and Linux-specific; never invent cross-platform
    # values. A process's high-water RSS covers its whole observed lifetime.
    try:
        if proc.poll() is not None:
            return None
        base = Path("/proc") / str(proc.pid)
        rest = (base / "stat").read_text().rsplit(")", 1)[1].split()
        lines = (base / "status").read_text().splitlines()
        return {"cpu_ticks": int(rest[11]) + int(rest[12]), "start_ticks": int(rest[19]),
                "rss_kib": int(next(line for line in lines if line.startswith("VmRSS:")).split()[1]),
                "lifetime_peak_rss_kib": int(next(line for line in lines if line.startswith("VmHWM:")).split()[1])}
    except (OSError, ValueError, IndexError, StopIteration):
        return None


def measure(args, workspace, sender, bulk, message, trial):
    sx, _, sender_id = sender
    bx, _, bulk_id = bulk
    mx, _, message_id = message
    size = args.bulk_mib << 20
    path = workspace / f"bulk-{trial}.bin"
    digest = make_fixture(path, size, trial)
    text = hashlib.shake_256(f"queue-fairness-v1/text/{trial}".encode()).hexdigest((args.text_bytes + 1) // 2)[:args.text_bytes]
    text_digest = hashlib.sha256(text.encode()).hexdigest()
    with GatedRelay(bulk_id["address"]) as relay:
        # The sender still authenticates the actual receiver certificate.
        request(sx, "peers", peer_payload(bulk_id, relay.address))
        bulk_job, bulk_started, bulk_queued = enqueue(sx, bulk_id, "file", {"paths": [str(path)]})
        if not relay.reached.wait(args.delivery_timeout):
            raise TimeoutError("bulk relay did not reach bounded gate")
        if queue_row(sx, bulk_job).get("status") != "sending" or inbox_item(bx, sender_id["fingerprint"], bulk_job) is not None:
            raise RuntimeError("bulk transfer is not still active at the gate")

        small_job, text_started, text_queued = enqueue(sx, message_id, "text", {"text": text})
        # Successful fairness sample requires an actual receipt while bulk
        # TCP payload remains gated, not merely a fast queue acknowledgement.
        def small_arrived():
            if queue_row(sx, bulk_job).get("status") != "sending":
                raise RuntimeError("bulk transfer stopped while measuring small message")
            return inbox_item(mx, sender_id["fingerprint"], small_job)

        small_receipt = wait(small_arrived, args.gate_timeout, "small message during gated bulk")
        text_seen = time.perf_counter_ns()
        if inbox_item(bx, sender_id["fingerprint"], bulk_job) is not None:
            raise RuntimeError("bulk was delivered before small-message receipt")
        gated_counts = relay.counters()
        if gated_counts["sender_to_receiver_tcp_payload_bytes"] != GATE_BYTES:
            raise RuntimeError("relay did not preserve its exact upstream gate")
        verify_item(mx, small_receipt, "text", args.text_bytes, text_digest)
        # Hash verification is outside the observed small-message latency.
        released = time.perf_counter_ns()
        relay.release.set()

        def bulk_arrived():
            queue_row(sx, bulk_job)
            return inbox_item(bx, sender_id["fingerprint"], bulk_job)

        bulk_receipt = wait(bulk_arrived, args.delivery_timeout, "bulk receipt after release")
        bulk_seen = time.perf_counter_ns()
        verify_item(bx, bulk_receipt, "file", size, digest)
        for job in (bulk_job, small_job):
            wait(lambda job=job: True if queue_row(sx, job).get("status") == "complete" else None,
                 args.delivery_timeout, "sender completion receipt")
    counts = relay.counters()
    path.unlink()
    return {"trial": trial, "bulk_bytes": size, "bulk_sha256": digest,
            "text_utf8_bytes": args.text_bytes, "text_sha256": text_digest,
            "bulk_enqueue_ms": (bulk_queued - bulk_started) / 1e6,
            "text_enqueue_ms": (text_queued - text_started) / 1e6,
            "text_observed_arrival_ms": (text_seen - text_started) / 1e6,
            "bulk_gate_elapsed_ms": (released - bulk_started) / 1e6,
            "bulk_observed_after_release_ms": (bulk_seen - released) / 1e6,
            "bulk_observed_total_ms_including_gate": (bulk_seen - bulk_started) / 1e6,
            "bulk_relay_at_gate": gated_counts, "bulk_relay_forwarded": counts,
            "small_arrived_while_bulk_gated": True, "independent_byte_verification": True}


def run(args, binary):
    digest = hash_file(binary)
    with tempfile.TemporaryDirectory(prefix="device-share-queue-benchmark-") as directory:
        workspace = Path(directory)
        with contextlib.ExitStack() as stack:
            sender, bulk, message = [
                stack.enter_context(disposable_daemon(binary, workspace, label))
                for label in ("sender", "bulk-receiver", "message-receiver")
            ]
            request(bulk[0], "peers", peer_payload(sender[2]))
            request(message[0], "peers", peer_payload(sender[2]))
            request(sender[0], "peers", peer_payload(message[2]))
            daemons = (sender, bulk, message)
            start = time.perf_counter_ns()
            initial = [proc_metrics(row[1]) for row in daemons]
            samples = [measure(args, workspace, sender, bulk, message, i + 1) for i in range(args.repeat)]
            final = [proc_metrics(row[1]) for row in daemons]
            elapsed = (time.perf_counter_ns() - start) / 1e9
    if hash_file(binary) != digest:
        raise RuntimeError("daemon executable changed during the benchmark")
    metrics = {}
    try:
        ticks_per_second = os.sysconf("SC_CLK_TCK")
    except (AttributeError, ValueError, OSError):
        ticks_per_second = None
    if ticks_per_second and ticks_per_second > 0:
        for (_, _, identity), before, after in zip(daemons, initial, final):
            if before is None or after is None or before["start_ticks"] != after["start_ticks"]:
                continue
            ticks = after["cpu_ticks"] - before["cpu_ticks"]
            if ticks < 0:
                continue
            metrics[identity["name"]] = {
                "cpu_seconds_in_outer_measurement_window": ticks / ticks_per_second,
                "rss_kib_before": before["rss_kib"], "rss_kib_after": after["rss_kib"],
                "lifetime_peak_rss_kib_at_end": after["lifetime_peak_rss_kib"],
            }
    observed = [row["text_observed_arrival_ms"] for row in samples]
    return {"schema": 1, "environment": platform.platform(), "python": platform.python_version(),
            "daemon_sha256": digest, "transport": "three isolated IPv4 loopback daemons, authenticated native TLS",
            "gate_bytes": GATE_BYTES, "measurement_window_seconds": elapsed,
            "method": "Raw local control POST and 25 ms polling; fixture generation and independent digest checks excluded "
                      "from observed individual arrival intervals. Bulk transport intentionally gated; no physical network "
                      "throughput claim. Relay counters measure forwarded encrypted TCP payload only, not packet headers "
                      "or link retransmissions. CPU covers the outer measurement window; process lifetime peak RSS includes startup.",
            "samples": samples, "summary_text_observed_arrival_ms": {
                "samples": len(observed), "median_ms": statistics.median(observed),
                "min_ms": min(observed), "max_ms": max(observed)},
            **({"linux_proc_metrics": metrics} if metrics else {})}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--daemon", type=Path, required=True)
    parser.add_argument("--bulk-mib", type=int, default=4)
    parser.add_argument("--text-bytes", type=int, default=256)
    parser.add_argument("--repeat", type=int, default=3)
    parser.add_argument("--gate-timeout", type=float, default=12)
    parser.add_argument("--delivery-timeout", type=float, default=45)
    args = parser.parse_args()
    if (not 1 <= args.bulk_mib <= 64 or not 1 <= args.repeat <= 10
            or args.bulk_mib * args.repeat > 256 or not 1 <= args.text_bytes <= 64 << 10
            or not 3 <= args.gate_timeout <= 20 or not 5 <= args.delivery_timeout <= 120):
        parser.error("invalid bounded workload or timeout")
    binary = args.daemon.resolve(strict=True)
    if not binary.is_file():
        parser.error("provide a regular daemon executable")
    print(json.dumps(run(args, binary), indent=2))


if __name__ == "__main__":
    main()
