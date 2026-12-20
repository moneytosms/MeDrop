#!/usr/bin/env python3
"""Inspect, install or remove the optional, loopback-only Linux user unit."""
from pathlib import Path
import argparse
import os
import stat
import subprocess
import sys

UNIT = "device-share.service"
MARKER = "# Managed by device-share user-service.py\n"


def unit_arg(value):
    if any(ord(char) < 32 or ord(char) == 127 for char in value):
        raise ValueError("control characters are not allowed in paths or names")
    return '"' + value.replace('\\', '\\\\').replace('"', '\\"').replace('%', '%%').replace('$', '$$') + '"'


def render(daemon, state, name):
    return MARKER + f"""[Unit]
Description=Device sharing daemon

[Service]
Type=simple
ExecStart={unit_arg(str(daemon))} {unit_arg('--state=' + str(state))} {unit_arg('--name=' + name)} --listen=127.0.0.1:47101
Restart=on-failure
RestartSec=3
UMask=0077
NoNewPrivileges=true
PrivateTmp=true

[Install]
WantedBy=default.target
"""


def absolute(value):
    path = Path(value).expanduser()
    if not path.is_absolute():
        raise ValueError("paths must be absolute")
    return path


def systemctl(*args):
    subprocess.run(["systemctl", "--user", *args], check=True, timeout=15)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=("render", "install", "uninstall"))
    parser.add_argument("--daemon", default=str(Path(__file__).resolve().parent / "bin" / "shared"))
    parser.add_argument("--state", default=str(Path(os.environ.get("XDG_STATE_HOME") or Path.home() / ".local/state") / "device-share"))
    parser.add_argument("--name", default="Device Share")
    args = parser.parse_args()
    payload = render(absolute(args.daemon), absolute(args.state), args.name)
    if args.action == "render":
        print(payload, end="")
        return
    if os.geteuid() == 0:
        raise ValueError("run without sudo to manage only your own user service")
    directory = absolute(os.environ.get("XDG_CONFIG_HOME") or str(Path.home() / ".config")) / "systemd" / "user"
    path = directory / UNIT
    if args.action == "install":
        dst = absolute(args.daemon)
        if not dst.is_file() or not os.access(dst, os.X_OK):
            raise ValueError("daemon is not an executable file")
        directory.mkdir(parents=True, exist_ok=True, mode=0o700)
        if directory.lstat().st_uid != os.geteuid() or directory.is_symlink():
            raise ValueError("user unit directory is not a normal directory owned by this user")
        try:
            with path.open("x", encoding="utf-8") as stream:
                stream.write(payload)
        except FileExistsError:
            raise ValueError(f"{path} already exists; refusing to overwrite it") from None
        # No automatic start or enable. A manager failure leaves the written
        # file available for an explicit retry on the target OS.
        print(f"Wrote {path}; does not start or enable the service.")
        systemctl("daemon-reload")
        return

    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    with os.fdopen(fd, "r", encoding="utf-8") as stream:
        initial = os.fstat(stream.fileno())
        if not stat.S_ISREG(initial.st_mode) or initial.st_uid != os.geteuid() or stream.readline(len(MARKER) + 1) != MARKER:
            raise ValueError("refusing to remove a unit not installed by this helper")
    systemctl("disable", "--now", UNIT)
    current = path.lstat()
    if (initial.st_dev, initial.st_ino) != (current.st_dev, current.st_ino):
        raise ValueError("user unit changed during uninstall; refusing removal")
    path.unlink()
    systemctl("daemon-reload")
    print("Removed the managed user unit. Identity, queue and inbox were not deleted.")


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, subprocess.SubprocessError) as exc:
        print(f"device-share user service: {exc}", file=sys.stderr)
        sys.exit(1)
