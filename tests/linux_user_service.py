#!/usr/bin/env python3
"""Exercise the installation helper without touching any real user services."""
import os
from pathlib import Path
import subprocess
import sys
import tempfile


def main():
    source = Path(__file__).resolve().parents[1]
    script = source / "packaging/linux/user-service.py"
    with tempfile.TemporaryDirectory(prefix="ds-service-") as folder:
        root = Path(folder)
        bin_dir = root / "bin"
        bin_dir.mkdir()
        log = root / "calls"
        manager = bin_dir / "systemctl"
        manager.write_text('#!/bin/sh\nprintf "%s\\n" "$*" >> "$DS_SERVICE_QA_CALLS"\n')
        manager.chmod(0o700)
        daemon = bin_dir / "shared test"
        daemon.write_text("#!/bin/sh\nexit 0\n")
        daemon.chmod(0o700)
        state = root / "state data"
        state.mkdir()
        keep = state / "identity-test"
        keep.write_text("retain")
        config = root / "config"
        env = {**os.environ, "XDG_CONFIG_HOME": str(config), "DS_SERVICE_QA_CALLS": str(log),
               "PATH": str(bin_dir) + os.pathsep + os.environ["PATH"]}

        def invoke(action):
            return subprocess.run(
                [sys.executable, str(script), action, "--daemon", str(daemon), "--state", str(state)],
                env=env, text=True, capture_output=True, timeout=10,
            )

        preview = invoke("render")
        assert preview.returncode == 0 and "--listen=127.0.0.1:" in preview.stdout and not config.exists(), preview
        assert f'"{daemon}" "--state={state}"' in preview.stdout, preview
        if os.geteuid() == 0:
            assert invoke("install").returncode != 0 and not config.exists()
            print("verified: non-mutating loopback template and root refusal; lifecycle skipped as root")
            return
        created = invoke("install")
        assert created.returncode == 0, created.stderr
        unit = config / "systemd/user/device-share.service"
        assert unit.read_text() == preview.stdout
        assert log.read_text().splitlines() == ["--user daemon-reload"]
        assert invoke("install").returncode != 0 and unit.read_text() == preview.stdout

        removed = invoke("uninstall")
        assert removed.returncode == 0, removed.stderr
        assert not unit.exists() and keep.read_text() == "retain"
        unit.write_text("unmanaged file")
        assert invoke("uninstall").returncode != 0 and unit.read_text() == "unmanaged file"
        unit.unlink()
        unit.symlink_to(keep)
        assert invoke("uninstall").returncode != 0 and keep.read_text() == "retain"
        assert log.read_text().splitlines() == ["--user daemon-reload",
                                              "--user disable --now device-share.service",
                                              "--user daemon-reload"]
        print("verified: isolated Linux user-unit installation, no autostart, protected unmanaged unit, preserved state (mock manager)")


if __name__ == "__main__":
    main()
