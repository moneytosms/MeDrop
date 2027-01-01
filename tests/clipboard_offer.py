#!/usr/bin/env python3
"""Check explicit clipboard formats with synthetic data and disposable daemons."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import struct
import subprocess
import tempfile
import time
import zlib


def fixture_png():
    def chunk(kind, payload):
        wire = kind + payload
        return struct.pack(">I", len(payload)) + wire + struct.pack(">I", zlib.crc32(wire))

    header = struct.pack(">IIBBBBB", 1, 1, 8, 2, 0, 0, 0)
    return (b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", header)
            + chunk(b"IDAT", zlib.compress(b"\x00\x12\x34\x56")) + chunk(b"IEND", b""))


def digest(payload):
    return hashlib.sha256(payload).hexdigest()


def main():
    p = argparse.ArgumentParser(description=__doc__)
    for key in ("cli", "daemon"):
        p.add_argument("--" + key, type=lambda x: str(Path(x).resolve()), required=True)
    a = p.parse_args()
    with tempfile.TemporaryDirectory(prefix="ds-clip-",
                                     dir=os.path.realpath(tempfile.gettempdir())) as tmp:
        base = Path(tmp)
        processes = []
        stubs = base / "clipboard-stubs"
        stubs.mkdir()
        marker_file = base / "clipboard-was-invoked"
        for name in ("pbpaste", "pbcopy", "osascript", "wl-paste", "wl-copy", "xclip",
                     "xsel", "powershell", "powershell.exe", "pwsh", "clip", "clip.exe"):
            stub = stubs / name
            stub.write_text('#!/bin/sh\nprintf "unexpected clipboard access\\n" >> "$DS_CLIPBOARD_MARKER"\nexit 90\n')
            stub.chmod(0o700)
        fixture_env = {
            **os.environ,
            "PATH": str(stubs),
            "DS_CLIPBOARD_MARKER": str(marker_file),
        }

        def cli(state, *args, data=None, ok=True):
            r = subprocess.run([a.cli, "--state", str(state), "--json", *args],
                               input=data, text=True, encoding="utf-8", capture_output=True,
                               timeout=12, env=fixture_env)
            assert (r.returncode == 0) == ok, r.stderr
            return json.loads(r.stdout) if ok else r.stderr

        def start(name):
            state = base / name
            proc = subprocess.Popen([a.daemon, "--state", str(state), "--name", name,
                                     "--listen", "127.0.0.1:0"],
                                    stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                                    env=fixture_env)
            processes.append(proc)
            until = time.monotonic() + 8
            while not (state / "control.token").exists() or not (state / "control.addr").exists():
                assert proc.poll() is None and time.monotonic() < until
                time.sleep(.04)
            return state, cli(state, "status")

        def pair(x, peer, info):
            cli(x, "pair", peer, info["address"], info["fingerprint"])

        try:
            source, s = start("source")
            designated, d = start("designated")
            other, o = start("other")
            pair(source, "designated", d)
            pair(source, "other", o)
            pair(designated, "source", s)
            pair(other, "source", s)
            marker = "synthetic clipboard offer ☐\n"
            offer = cli(source, "clip", "offer", "designated", "-", data=marker)
            cli(other, "clip", "pull", "source", ok=False)
            assert cli(designated, "clip", "pull", "source") == {"text": marker}
            cli(designated, "clip", "pull", "source", ok=False)
            assert cli(source, "clip", "cancel", offer["offer_id"]) == {"cancelled": False}
            replaced = cli(source, "clip", "offer", "designated", "-", data=marker)
            offer = cli(source, "clip", "offer", "designated", "-", data=marker)
            assert cli(source, "clip", "cancel", replaced["offer_id"]) == {"cancelled": False}
            assert cli(source, "clip", "cancel", offer["offer_id"]) == {"cancelled": True}
            assert cli(source, "clip", "cancel", offer["offer_id"]) == {"cancelled": False}
            cli(designated, "clip", "pull", "source", ok=False)
            offer = cli(source, "clip", "offer", "designated", "-", data=marker)
            cli(source, "clip", "cancel", "malformed", ok=False)
            assert cli(designated, "clip", "pull", "source") == {"text": marker}
            cli(source, "clip", "offer", "designated", "-", data=marker)
            cli(source, "revoke", "designated")
            pair(source, "designated", d)
            cli(designated, "clip", "pull", "source", ok=False)
            cli(source, "clip", "offer", "designated", "-", data="x" * 65537, ok=False)
            assert cli(designated, "clip", "history", "list") == {"enabled": False, "entries": []}

            def typed(fmt, value):
                encoded = value.encode("utf-8")
                expected = {"format": fmt, "size": len(encoded), "digest": digest(encoded)}
                receipt = cli(source, "clip", "offer", "designated", "--format", fmt, "-", data=value)
                assert {key: receipt[key] for key in expected} == expected
                cli(other, "clip", "pull", "source", ok=False)
                assert cli(designated, "clip", "pull", "source") == {"text": value, **expected}
                cli(designated, "clip", "pull", "source", ok=False)

            typed("html", "<p>" + "é" * 32764 + "</p>X")
            cli(source, "clip", "offer", "designated", "--format", "html", "-",
                data="é" * 32768 + "x", ok=False)
            cli(source, "clip", "offer", "designated", "--format", "url", "-",
                data="file:///synthetic.txt", ok=False)
            cli(designated, "config", "set", "clipboard.history_enabled=true", "clipboard.history_limit=2")
            typed("html", "<b>older fixture</b>")
            typed("url", "https://example.test/inert-fixture")
            literal = "<strong>literal fixture ☐</strong>"
            typed("html", literal)
            history = cli(designated, "clip", "history", "list")
            assert history["enabled"] and len(history["entries"]) == 2
            assert {entry["preview"] for entry in history["entries"]} == {
                literal, "https://example.test/inert-fixture",
            }
            assert not cli(source, "clip", "history", "list")["enabled"]

            png = fixture_png()
            image = base / "fixture.png"
            image.write_bytes(png)
            occupied = base / "occupied.png"
            occupied.write_bytes(b"leave me unchanged")
            destination = base / "saved.png"
            receipt = cli(source, "clip", "offer-png", "designated", str(image))
            assert receipt["width"] == receipt["height"] == 1 and receipt["digest"] == digest(png)
            cli(designated, "clip", "pull", "source", ok=False)
            cli(designated, "clip", "pull", "source", "--save-png", str(occupied), ok=False)
            assert occupied.read_bytes() == b"leave me unchanged"
            saved = cli(designated, "clip", "pull", "source", "--save-png", str(destination))
            assert saved["digest"] == digest(png) and destination.read_bytes() == png
            cli(designated, "clip", "pull", "source", "--save-png", str(base / "again.png"), ok=False)
            assert not (base / "again.png").exists()
            assert not marker_file.exists(), "a manual offer/pull invoked an OS clipboard adapter"
            assert not cli(source, "queue") and not cli(designated, "inbox")
            for state in (source, designated, other):
                for f in state.rglob("*"):
                    if f.is_file():
                        assert marker.encode() not in f.read_bytes(), f
        finally:
            for proc in processes:
                if proc.poll() is None:
                    proc.terminate()
            for proc in processes:
                try:
                    proc.wait(timeout=6)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    proc.wait()
    print("verified: pinned one-time legacy/typed offers, bounded opt-in history, PNG explicit no-overwrite save, no OS clipboard access")


if __name__ == "__main__":
    main()
