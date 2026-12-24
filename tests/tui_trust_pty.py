#!/usr/bin/env python3
"""Exercise confirmation and receive permissions through a Linux PTY."""
import argparse
import errno
import fcntl
import json
import os
from pathlib import Path
import pty
import select
import signal
import struct
import subprocess
import tempfile
import termios
import time
import urllib.request


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--cli", type=lambda p: str(Path(p).resolve()), required=True)
    parser.add_argument("--daemon", type=lambda p: str(Path(p).resolve()), required=True)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="device-share-trust-") as state:
        base = [args.cli, "--state", state]
        daemon = subprocess.Popen([args.daemon, "--state", state, "--listen", "127.0.0.1:0", "--name", "local"],
                                  stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        remote_state = Path(state) / "remote"
        inputs = Path(state) / "input"
        inputs.mkdir()
        contents = bytes(range(256)) * 257
        (inputs / "fixture.bin").write_bytes(contents)
        remote = None
        pid = None
        fd = None

        def peers():
            return json.loads(subprocess.check_output([*base, "--json", "peers"], timeout=4))

        def request(directory, path):
            addr = (directory / "control.addr").read_text().strip()
            token = (directory / "control.token").read_text().strip()
            with urllib.request.urlopen(urllib.request.Request(
                f"http://{addr}/v1/{path}", headers={"Authorization": f"Bearer {token}"},
            ), timeout=2) as response:
                return json.load(response)

        queried = set()

        def wait_screen(token):
            deadline = time.monotonic() + 10
            seen = bytearray()
            while time.monotonic() < deadline:
                if not select.select([fd], [], [], 0.2)[0]:
                    continue
                try:
                    seen.extend(os.read(fd, 8192))
                except OSError as exc:
                    if exc.errno != errno.EIO:
                        raise
                    break
                # A bare PTY does not emulate a terminal. Answer the initial
                # background-color and cursor-position probes so startup does
                # not depend on the UI library's probe timeout under load.
                for query, reply in (
                    (b"\x1b]11;?\x1b\\", b"\x1b]11;rgb:0000/0000/0000\x1b\\"),
                    (b"\x1b[6n", b"\x1b[1;1R"),
                ):
                    if query in seen and query not in queried:
                        os.write(fd, reply)
                        queried.add(query)
                if token.encode() in seen:
                    return
            raise AssertionError(f"missing {token!r}: {seen[-1200:]!r}")

        def send(text):
            os.write(fd, text.encode())

        try:
            until = time.monotonic() + 8
            while not (Path(state) / "control.token").exists():
                assert daemon.poll() is None and time.monotonic() < until, "daemon did not start"
                time.sleep(0.05)
            pid, fd = pty.fork()
            if pid == 0:
                fcntl.ioctl(0, termios.TIOCSWINSZ, struct.pack("HHHH", 40, 120, 0, 0))
                os.chdir(inputs)
                os.environ["TERM"] = "xterm"
                os.environ["NO_COLOR"] = "1"
                os.execv(args.cli, [*base, "tui"])
            wait_screen("A Advanced")
            send("A")
            wait_screen("Overview")
            send("P")
            wait_screen("Local alias")
            send("synthetic\r")
            wait_screen("Peer address")
            send("127.0.0.1:4321\r")
            wait_screen("Independently verified")
            send("a" * 64 + "\r")
            wait_screen("Compare the entire fingerprint")
            assert peers() == [], "alias trusted before explicit confirmation"
            send("\r")
            assert peers() == [], "Enter granted trust"
            send("y")
            until = time.monotonic() + 4
            while not (current := peers()):
                assert time.monotonic() < until, "explicit confirmation did not pair"
                time.sleep(0.05)
            assert current[0]["fingerprint"] == "a" * 64
            assert current[0]["permissions"] == {"files": False, "text": False, "clipboard": False}
            send("p")
            # The view's reachability caption renders before the asynchronous
            # trusted-peer lookup. Wait for the actual selected row, not the
            # caption: Enter during loading otherwise selects nothing.
            wait_screen('> "synthetic"')
            send("\r")
            wait_screen("Send a file or folder")
            assert len(peers()) == 1 and json.loads(subprocess.check_output(
                [*base, "--json", "queue"], timeout=4)) == []
            send("i")
            wait_screen("/  inbox")
            send("T")
            wait_screen("synthetic")
            send("\r")
            wait_screen("Files: false")
            send("f")
            wait_screen("Files: true")
            assert peers()[0]["permissions"]["files"] is False
            send("\r")
            until = time.monotonic() + 4
            while not peers()[0]["permissions"]["files"]:
                assert time.monotonic() < until, "permission change not saved"
                time.sleep(0.05)
            send("T")
            wait_screen("synthetic")
            send("r")
            wait_screen("Press y to remove trust")
            assert len(peers()) == 1
            send("y")
            until = time.monotonic() + 4
            while peers():
                assert time.monotonic() < until, "confirmed revoke did not complete"
                time.sleep(0.05)
            remote = subprocess.Popen(
                [args.daemon, "--state", str(remote_state), "--listen", "127.0.0.1:0", "--name", "receiver"],
                stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
            )
            until = time.monotonic() + 8
            while not all((remote_state / name).exists() for name in ("control.addr", "control.token")):
                assert remote.poll() is None and time.monotonic() < until, "remote daemon did not start"
                time.sleep(0.05)
            local_info = request(Path(state), "status")
            remote_info = request(remote_state, "status")
            subprocess.run([*base, "pair", "receiver", remote_info["address"],
                            remote_info["fingerprint"]], check=True, capture_output=True, timeout=5)
            subprocess.run([args.cli, "--state", str(remote_state), "pair", "local",
                            local_info["address"], local_info["fingerprint"]],
                           check=True, capture_output=True, timeout=5)
            send("p")
            wait_screen('> "receiver"')
            send("\r")
            wait_screen("Send a file or folder")
            send("f")
            wait_screen('> "../"')
            send("j")
            wait_screen('> "fixture.bin"')
            assert request(remote_state, "inbox") == []
            assert request(Path(state), "queue") == []
            send("\r")
            until = time.monotonic() + 10
            while not (inbox := request(remote_state, "inbox")):
                assert time.monotonic() < until, "device-first delivery did not reach receiver"
                time.sleep(0.05)
            assert len(inbox) == 1 and inbox[0]["sender"] == "local"
            assert inbox[0]["name"] == "fixture.bin"
            assert (remote_state / inbox[0]["path"]).read_bytes() == contents
            print(f"verified: device-first PTY send to real pinned second daemon, {len(contents)} exact bytes")
            print("verified: PTY pairing confirmation, deny-default receive permissions, explicit permission save and confirmed revoke")
        finally:
            if pid:
                try:
                    os.kill(pid, signal.SIGTERM)
                except ProcessLookupError:
                    pass
                os.waitpid(pid, 0)
            if fd is not None:
                os.close(fd)
            for child in (remote, daemon):
                if child is not None:
                    child.terminate()
                    try:
                        child.wait(timeout=5)
                    except subprocess.TimeoutExpired:
                        child.kill()
                        child.wait(timeout=5)


if __name__ == "__main__":
    main()
