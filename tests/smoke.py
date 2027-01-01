#!/usr/bin/env python3
"""Run actual traffic between two isolated loopback daemons."""
import argparse
from concurrent.futures import ThreadPoolExecutor
import json
import os
from pathlib import Path
import subprocess
import tempfile
import time
import urllib.error
import urllib.request

def eventually(action, timeout=20):
    deadline = time.monotonic() + timeout
    last = None
    while time.monotonic() < deadline:
        try:
            value = action()
            if value:
                return value
        except (OSError, ValueError, subprocess.CalledProcessError) as exc:
            last = exc
        time.sleep(0.08)
    raise AssertionError(f"condition not satisfied: {last}")

def main():
    p = argparse.ArgumentParser()
    p.add_argument("--daemon", type=Path, required=True)
    p.add_argument("--cli", type=Path, required=True)
    p.add_argument("--size-mib", type=int, choices=(2, 20, 100), default=2)
    p.add_argument("--ipv6", action="store_true", help="use IPv6 loopback for peer transport")
    p.add_argument("--native-sync", action="store_true", help="verify authorized remote sync")
    args = p.parse_args()
    daemon, cli = str(args.daemon.resolve()), str(args.cli.resolve())
    with tempfile.TemporaryDirectory(prefix="device-share-test-",
                                     dir=os.path.realpath(tempfile.gettempdir())) as tmp:
        root = Path(tmp)
        log = (root / "daemon.log").open("w+")
        children = []
        bind = "[::1]:0" if args.ipv6 else "127.0.0.1:0"
        def start(state, name, address=bind):
            proc = subprocess.Popen([daemon, "--state", str(state), "--listen", address,
                                     "--name", name], stdout=log, stderr=log)
            children.append(proc)
            eventually(lambda: (state / "control.addr").exists()
                       and (state / "control.token").exists())
            return proc
        def request(state, path, *, unauthenticated=False):
            addr = (state / "control.addr").read_text().strip()
            headers = {} if unauthenticated else {
                "Authorization": "Bearer " + (state / "control.token").read_text().strip()
            }
            with urllib.request.urlopen(urllib.request.Request("http://" + addr + path,
                                                               headers=headers), timeout=2) as r:
                return json.load(r)
        def command(state, *parts):
            return subprocess.run([cli, "--state", str(state), *parts], check=True,
                                  text=True, timeout=6, capture_output=True)
        try:
            a, b = root / "a", root / "b"
            current_a = start(a, "alpha")
            current_b = start(b, "beta")
            ainfo, binfo = (eventually(lambda s=s: request(s, "/v1/status")) for s in (a, b))
            assert ainfo["fingerprint"] != binfo["fingerprint"]
            try:
                request(a, "/v1/status", unauthenticated=True)
            except urllib.error.HTTPError as exc:
                assert exc.code == 403, exc
            else:
                raise AssertionError("unauthenticated local control request was accepted")
            command(a, "pair", "beta", binfo["address"], binfo["fingerprint"])
            command(b, "pair", "alpha", ainfo["address"], ainfo["fingerprint"])
            payload = bytes(range(256)) * (4096 * args.size_mib)
            source = root / "fixture.bin"
            source.write_bytes(payload)
            begin = time.perf_counter()
            command(a, "send", "beta", str(source))
            inbox = eventually(lambda: request(b, "/v1/inbox"))
            assert len(inbox) == 1 and inbox[0]["sender"] == "alpha", inbox
            assert (b / inbox[0]["path"]).read_bytes() == payload
            print(f"{'IPv6' if args.ipv6 else 'IPv4'} loopback {args.size_mib} MiB enqueue-to-verified elapsed: {time.perf_counter() - begin:.3f} s")
            received = b / inbox[0]["path"]
            key = inbox[0]["transfer_key"]
            exports = root.resolve() / "exports"
            exports.mkdir()
            saved = exports / "chosen.bin"
            report = json.loads(command(b, "--json", "inbox", "save", key, str(saved)).stdout)
            assert report["transfer_key"] == key and report["size"] == len(payload)
            assert saved.read_bytes() == payload == received.read_bytes()

            def deny_save(k, path):
                result = subprocess.run([cli, "--state", str(b), "inbox", "save", k, str(path)],
                                        capture_output=True, timeout=8)
                assert result.returncode != 0 and not result.stdout, result

            deny_save(key, saved)
            deny_save("not-a-transfer-key", exports / "unknown.bin")
            assert saved.read_bytes() == payload and not (exports / "unknown.bin").exists()
            alias = root.resolve() / "alias"
            try:
                alias.symlink_to(exports, target_is_directory=True)
            except (NotImplementedError, OSError):
                pass  # Some Windows test hosts disallow directory symlinks.
            else:
                deny_save(key, alias / "redirected.bin")
                assert not (exports / "redirected.bin").exists()
            received.write_bytes(bytes([127]) + payload[1:])
            try:
                deny_save(key, exports / "mismatch.bin")
                assert not (exports / "mismatch.bin").exists()
            finally:
                received.write_bytes(payload)
            assert sorted(x.name for x in exports.iterdir()) == [saved.name]
            print("verified: real inbox export preserves bytes; refuses overwrite, unknown receipt, symlinked parent, and digest mismatch")
            stdin_body = b"\x00\xff\xfe" * 8193
            submitted = subprocess.run(
                [cli, "--state", str(a), "send", "beta", "-", "piped.bin"],
                input=stdin_body, check=True, timeout=15, capture_output=True,
            )
            queued_stream = json.loads(submitted.stdout)
            piped = eventually(lambda: next((it for it in request(b, "/v1/inbox") if it["name"] == "piped.bin"), None))
            assert (b / piped["path"]).read_bytes() == stdin_body
            eventually(lambda: any(j["id"] == queued_stream["id"] and j["status"] == "complete" for j in request(a, "/v1/queue")))
            eventually(lambda: not (a / ".stdin" / queued_stream["id"]).exists())
            command(a, "queue", "discard", queued_stream["id"])
            assert not any(j["id"] == queued_stream["id"] for j in request(a, "/v1/queue"))
            assert (b / piped["path"]).read_bytes() == stdin_body, "discard deleted recipient content"
            command(b, "text", "alpha", "local test")
            inbox = eventually(lambda: request(a, "/v1/inbox"))
            assert inbox[0]["kind"] == "text", inbox
            assert (a / inbox[0]["path"]).read_text() == "local test"
            sync_from, sync_to = root / "sync-src", root / "sync-dst"
            sync_from.mkdir()
            sync_to.mkdir()
            (sync_from / "new.txt").write_text("updated")
            (sync_to / "local.txt").write_text("keep")
            command(a, "sync", "--dry-run", str(sync_from), str(sync_to))
            assert not (sync_to / "new.txt").exists()
            command(a, "sync", str(sync_from), str(sync_to))
            assert (sync_to / "new.txt").read_text() == "updated"
            assert (sync_to / "local.txt").read_text() == "keep"
            command(b, "stop")
            assert current_b.wait(timeout=10) == 0
            other_file = root / "offline.txt"
            other_file.write_text("persisted offline")
            command(a, "send", "beta", str(other_file))
            withheld = root / "expired.txt"
            withheld.write_text("must not arrive")
            expiry = json.loads(command(a, "send", "beta", str(withheld)).stdout)
            assert expiry["created"] and "expires" not in expiry
            assert json.loads(command(a, "queue", "expire", expiry["id"], "1h").stdout)["expires"]
            assert "expires" not in json.loads(command(a, "queue", "expire", expiry["id"], "never").stdout)
            command(a, "queue", "expire", expiry["id"], "2s")
            assert any(j["status"] != "complete" for j in request(a, "/v1/queue"))
            command(a, "stop")
            assert current_a.wait(timeout=10) == 0
            start(a, "alpha", ainfo["address"])
            expired = eventually(lambda: next((j for j in request(a, "/v1/queue")
                                                if j["id"] == expiry["id"] and j["status"] == "expired"), None))
            assert expired["expires"] and expired["created"]
            start(b, "beta", binfo["address"])
            assert request(a, "/v1/status")["fingerprint"] == ainfo["fingerprint"]
            assert request(b, "/v1/status")["fingerprint"] == binfo["fingerprint"]
            arrived = eventually(
                lambda: next((item for item in request(b, "/v1/inbox")
                              if item["name"] == "offline.txt"), None), timeout=30)
            assert (b / arrived["path"]).read_text() == "persisted offline"
            assert not any(item["name"] == "expired.txt" for item in request(b, "/v1/inbox"))
            command(a, "queue", "discard", expiry["id"])
            assert withheld.read_text() == "must not arrive"
            print("verified: queue deadline survives restart, expires without delivery, and discard preserves source")
            if args.native_sync:
                remote_src, remote_dst = root / "remote-src", root / "remote-dst"
                remote_src.mkdir()
                remote_dst.mkdir()
                ignore = remote_dst / "recipient-only.txt"
                ignore.write_text("keep")
                new_document = remote_src / "new.bin"
                target_document = remote_dst / "new.bin"
                new_document.write_bytes(payload)

                def sync_remote(*flags):
                    return command(a, "sync", "--peer", "beta", "--grant", "documents",
                                   *flags, str(remote_src))

                def expect_denial():
                    try:
                        sync_remote()
                    except subprocess.CalledProcessError as exc:
                        assert exc.returncode != 0
                        assert "HTTP 403" in (exc.stderr + exc.stdout), exc.stderr
                    else:
                        raise AssertionError("remote write was accepted without a grant")

                expect_denial()
                assert not target_document.exists()
                command(b, "sync-grants", "add", "documents", "alpha", str(remote_dst))
                sync_remote("--dry-run")
                assert not target_document.exists()
                skipped = remote_src / "scratch.tmp"
                skipped.write_text("private sender data")
                retained = remote_dst / "scratch.tmp"
                retained.write_text("recipient original")
                (remote_src / "internal").mkdir()
                (remote_src / "internal" / "report.txt").write_text("skip directory")
                ignore_file = root / "sync-ignore.txt"
                ignore_file.write_text("# local rules\n*.tmp\n")
                filters = ("--ignore-file", str(ignore_file), "--exclude", "internal")
                preview = json.loads(sync_remote("--dry-run", *filters).stdout)
                assert [f["path"] for f in preview["files"]] == ["new.bin"], preview
                assert not target_document.exists()
                assert retained.read_text() == "recipient original"
                sync_remote(*filters)
                assert target_document.read_bytes() == payload
                assert retained.read_text() == "recipient original"
                assert not (remote_dst / "internal").exists()
                skipped.unlink()
                (remote_src / "internal" / "report.txt").unlink()
                print("verified: remote exclude filters dry run and apply without replacing excluded files")
                unchanged = json.loads(sync_remote().stdout)
                assert unchanged["bytes"] == 0, unchanged
                changed = b"shift" + payload + b"concurrent snapshot"
                new_document.write_bytes(changed)

                def concurrent_sync():
                    try:
                        return sync_remote()
                    except subprocess.CalledProcessError as exc:
                        assert "rejected for new.bin (HTTP 409)" in (exc.stderr + exc.stdout), exc.stderr
                        return None

                with ThreadPoolExecutor(max_workers=2) as pool:
                    results = list(pool.map(lambda _: concurrent_sync(), range(2)))
                assert any(result is not None for result in results)
                literals = sum(json.loads(result.stdout)["bytes"] for result in results
                               if result is not None)
                assert 0 < literals < len(changed), (literals, len(changed))
                print(f"native delta: {literals} literal bytes for {len(changed)} final bytes")
                assert target_document.read_bytes() == changed
                assert ignore.read_text() == "keep"
                watch = json.loads(command(a, "watch", "add", "beta", "documents", str(remote_src), "60").stdout)
                command(a, "watch", "pause", watch["id"])
                auto_source = remote_src / "watched.txt"
                auto_target = remote_dst / "watched.txt"
                auto_source.write_text("daemon watch has no client transfer call")
                assert not auto_target.exists()
                command(a, "watch", "resume", watch["id"])
                eventually(lambda: auto_target.exists(), timeout=15)
                assert auto_target.read_text() == auto_source.read_text()
                watch_status = eventually(lambda: next((
                    item for item in request(a, "/v1/sync/watches")
                    if item["id"] == watch["id"] and not item["last_ok"].startswith("0001")
                ), None))
                assert not watch_status.get("last_error")
                command(a, "watch", "remove", watch["id"])
                assert not any(item["id"] == watch["id"] for item in request(a, "/v1/sync/watches"))
                print("verified: daemon watch runs after resume, updates receiver, and can be removed")
                addr = (b / "control.addr").read_text().strip()
                token = (b / "control.token").read_text().strip()
                with urllib.request.urlopen(urllib.request.Request(
                        f"http://{addr}/v1/sync/grants/documents", method="DELETE",
                        headers={"Authorization": "Bearer " + token}), timeout=2) as r:
                    assert r.status == 200
                expect_denial()
                assert target_document.read_bytes() == changed
                print("verified: remote sync grant denial, dry run, no-delete, "
                      "zero-byte unchanged, concurrent updates and revocation")
            command(a, "stop")
            command(b, "stop")
            for proc in children:
                assert proc.wait(timeout=10) == 0
            print("verified: local authorization, bilateral pairing, verified file, reverse text, local sync dry-run and apply, offline queue survives restart")
        except Exception:
            log.seek(0)
            print(log.read())
            raise
        finally:
            for proc in children:
                if proc.poll() is None:
                    proc.kill()
                    proc.wait(timeout=3)
            log.close()

if __name__ == "__main__":
    main()
