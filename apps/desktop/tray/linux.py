#!/usr/bin/env python3
"""Opt-in Linux status notifier with bounded authenticated desktop controls."""

import argparse
import json
import os
import re
import threading
from pathlib import Path
import subprocess
import sys


def executable(value):
    path = Path(value)
    if not path.is_absolute() or not path.is_file() or not os.access(path, os.X_OK):
        raise argparse.ArgumentTypeError("specify the absolute path to an executable desktop binary")
    return str(path)


def absolute_state(value):
    path = Path(value)
    if not path.is_absolute():
        raise argparse.ArgumentTypeError("specify an absolute local daemon state directory")
    return path


def valid_count(value):
    return type(value) is int and 0 <= value <= 10000


def valid_hex(value):
    return isinstance(value, str) and re.fullmatch(r"[a-f0-9]{64}", value) is not None


def decode_status(raw):
    if len(raw) > 32768:
        raise ValueError("status response too large")
    value = json.loads(raw)
    if not isinstance(value, dict) or type(value.get("daemon_online")) is not bool:
        raise ValueError("invalid status")
    transfers = value.get("transfers")
    if transfers is not None and (not isinstance(transfers, dict) or any(not valid_count(transfers.get(k)) for k in ("active", "queued", "paused", "recent_finished"))):
        raise ValueError("invalid transfer counts")
    pending = value.get("pending_incoming")
    if pending is not None and not valid_count(pending):
        raise ValueError("invalid incoming count")
    target = value.get("pause_target")
    if target is not None and (
        not isinstance(target, dict) or not isinstance(target.get("display_peer"), str) or
        not 0 < len(target["display_peer"]) <= 1024 or
        any(ord(c) < 32 or ord(c) > 126 for c in target["display_peer"]) or
        not valid_hex(target.get("fingerprint")) or not valid_hex(target.get("revision"))
    ):
        raise ValueError("invalid exact target")
    if not value["daemon_online"] and any(x is not None for x in (transfers, pending, target)):
        raise ValueError("offline status included stale fields")
    return value


class TrayControl:
    def __init__(self, base, run=subprocess.run):
        self.base = list(base)
        self.run = run

    def command(self, args, timeout):
        result = self.run(self.base + args, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                          timeout=timeout, check=False)
        if result.returncode != 0 or len(result.stdout) > 32768:
            raise RuntimeError("local tray control unconfirmed")
        return result.stdout

    def status(self):
        return decode_status(self.command(["--tray-status"], 7))

    def pause(self, snapshot):
        target = snapshot.get("pause_target")
        if not snapshot.get("daemon_online") or not isinstance(target, dict) or not valid_hex(target.get("fingerprint")) or not valid_hex(target.get("revision")):
            raise ValueError("no exact reviewed target")
        response = self.command(["--tray-pause", "--tray-pin", target["fingerprint"],
                                 "--tray-revision", target["revision"]], 17).strip()
        if response != b'{"state":"paused"}':
            raise RuntimeError("pause unconfirmed; refresh status")


class WindowLauncher:
    def __init__(self, desktop, state=None, spawn=subprocess.Popen):
        self.spawn = spawn
        self.children = []
        self.base = [desktop]
        if state is not None:
            self.base.extend(["--state", str(absolute_state(state))])

    def launch(self, quick=False, inbox=False):
        if quick and inbox:
            raise ValueError("choose one window mode")
        self.children[:] = [p for p in self.children if p.poll() is None]
        if len(self.children) >= 4:
            raise RuntimeError("Close a sharing window before opening another")
        self.children.append(self.spawn(
            self.base + (["--quick-share"] if quick else ["--open-inbox"] if inbox else []), start_new_session=True
        ))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("desktop", type=executable)
    parser.add_argument("--state", type=absolute_state, help="optional daemon state directory for opened windows")
    parser.add_argument("--check", action="store_true", help="check that the tray bindings are importable without creating a tray item")
    args = parser.parse_args()
    try:
        import gi
        gi.require_version("Gtk", "3.0")
        try:
            gi.require_version("AyatanaAppIndicator3", "0.1")
            from gi.repository import AyatanaAppIndicator3 as indicator
        except (ValueError, ImportError):
            gi.require_version("AppIndicator3", "0.1")
            from gi.repository import AppIndicator3 as indicator
        from gi.repository import Gtk, GLib
    except (ValueError, ImportError) as err:
        print(f"Tray bindings unavailable: {err}. Install the distribution's GTK3 and Ayatana AppIndicator introspection packages if desired.", file=sys.stderr)
        return 2

    if args.check:
        print("Linux GTK3 tray bindings are available; your desktop still needs StatusNotifier/AppIndicator support.")
        return 0
    ok, _ = Gtk.init_check([])
    if not ok:
        print("No GTK display; run the tray launcher within your desktop session.", file=sys.stderr)
        return 2

    icon = Path(__file__).resolve().parent.parent / "build/appicon.png"
    tray = indicator.Indicator.new("device-share", str(icon) if icon.is_file() else "document-send", indicator.IndicatorCategory.APPLICATION_STATUS)
    tray.set_title("MeDrop")
    tray.set_status(indicator.IndicatorStatus.ACTIVE)
    menu = Gtk.Menu()
    error_row = Gtk.MenuItem(label="")
    error_row.set_sensitive(False)
    launcher = WindowLauncher(args.desktop, args.state)
    control = TrayControl(launcher.base)
    snapshot = {}
    busy = False
    closing = False
    status_row = Gtk.MenuItem(label="Querying local daemon…")
    transfers_row = Gtk.MenuItem(label="Transfers unavailable")
    pending_row = Gtk.MenuItem(label="Incoming requests unavailable")
    for row in (status_row, transfers_row, pending_row):
        row.set_sensitive(False)
        menu.append(row)
    menu.append(Gtk.SeparatorMenuItem())
    pause_row = Gtk.MenuItem(label="Pause automatic clipboard target…")
    pause_row.set_sensitive(False)

    def render(value):
        nonlocal snapshot, busy
        if closing:
            return False
        snapshot = value
        busy = False
        status_row.set_label("Daemon online" if value.get("daemon_online") else "Daemon unavailable")
        counts = value.get("transfers")
        transfers_row.set_label(
            f"Active {counts['active']} · Queued {counts['queued']} · Paused {counts['paused']} · Finished (created last 24h) {counts['recent_finished']}"
            if counts else "Transfers unavailable")
        pending = value.get("pending_incoming")
        pending_row.set_label(f"Pending incoming approvals: {pending}" if pending is not None else "Incoming requests unavailable")
        pause_row.set_sensitive(bool(value.get("pause_target")))
        return False

    def refresh():
        nonlocal busy
        if closing or busy:
            return not closing
        busy = True
        pause_row.set_sensitive(False)
        def worker():
            try:
                value = control.status()
            except (OSError, ValueError, RuntimeError, subprocess.SubprocessError):
                value = {}
            GLib.idle_add(render, value)
        threading.Thread(target=worker, daemon=True).start()
        return True

    def request_pause(_):
        nonlocal busy
        if busy or not snapshot.get("pause_target"):
            return
        reviewed = snapshot
        target = reviewed["pause_target"]
        dialog = Gtk.MessageDialog(transient_for=None, flags=Gtk.DialogFlags.MODAL,
                                   message_type=Gtk.MessageType.QUESTION, buttons=Gtk.ButtonsType.YES_NO,
                                   text="Pause this exact automatic clipboard target?")
        dialog.format_secondary_text(f"{target['display_peer']}\nFull fingerprint: {target['fingerprint']}\n"
                                     "Pending automatic offers are cancelled; retrieved text cannot be recalled. Manual offers are unchanged.")
        dialog.set_default_response(Gtk.ResponseType.NO)
        answer = dialog.run()
        dialog.destroy()
        if answer != Gtk.ResponseType.YES or busy:
            return
        busy = True
        pause_row.set_sensitive(False)
        def worker():
            confirmed = False
            try:
                control.pause(reviewed)
                confirmed = True
            except (OSError, ValueError, RuntimeError, subprocess.SubprocessError):
                pass
            def done():
                nonlocal busy
                if not closing:
                    busy = False
                    error_row.set_label("Exact target paused" if confirmed else "Pause unconfirmed; review current status")
                    error_row.show()
                    refresh()
                return False
            GLib.idle_add(done)
        threading.Thread(target=worker, daemon=True).start()

    pause_row.connect("activate", request_pause)

    def launch(quick=False, inbox=False):
        try:
            launcher.launch(quick, inbox)
        except RuntimeError as err:
            error_row.set_label(str(err))
            error_row.show()
        except OSError as err:
            print(f"Could not open desktop window: {err}", file=sys.stderr)
            error_row.set_label("Could not open the desktop window")
            error_row.show()
        else:
            error_row.hide()

    def item(label, handler):
        row = Gtk.MenuItem(label=label)
        row.connect("activate", handler)
        menu.append(row)

    item("Quick Share", lambda _: launch(True))
    item("Open transfers", lambda _: launch(False))
    item("Open Inbox", lambda _: launch(inbox=True))
    menu.append(pause_row)
    item("Refresh status", lambda _: refresh())
    menu.append(error_row)
    menu.append(Gtk.SeparatorMenuItem())
    def quit_tray(_):
        nonlocal closing
        closing = True
        Gtk.main_quit()
    item("Quit Tray", quit_tray)
    menu.show_all()
    error_row.hide()
    tray.set_menu(menu)
    refresh()
    GLib.timeout_add_seconds(15, refresh)
    Gtk.main()
    tray.set_status(indicator.IndicatorStatus.PASSIVE)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
