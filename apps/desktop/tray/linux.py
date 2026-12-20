#!/usr/bin/env python3
"""Opt-in Linux status-notifier launcher, with no daemon/clipboard access."""

import argparse
import os
from pathlib import Path
import subprocess
import sys


def executable(value):
    path = Path(value)
    if not path.is_absolute() or not path.is_file() or not os.access(path, os.X_OK):
        raise argparse.ArgumentTypeError("specify the absolute path to an executable desktop binary")
    return str(path)


class WindowLauncher:
    def __init__(self, desktop, state=None, spawn=subprocess.Popen):
        self.spawn = spawn
        self.children = []
        self.base = [desktop]
        if state is not None:
            self.base.extend(["--state", str(state.resolve())])

    def launch(self, quick):
        self.children[:] = [p for p in self.children if p.poll() is None]
        if len(self.children) >= 4:
            raise RuntimeError("Close a sharing window before opening another")
        self.children.append(self.spawn(
            self.base + (["--quick-share"] if quick else []), start_new_session=True
        ))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("desktop", type=executable)
    parser.add_argument("--state", type=Path, help="optional daemon state directory for opened windows")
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
        from gi.repository import Gtk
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

    tray = indicator.Indicator.new("device-share", "document-send", indicator.IndicatorCategory.APPLICATION_STATUS)
    tray.set_status(indicator.IndicatorStatus.ACTIVE)
    menu = Gtk.Menu()
    error_row = Gtk.MenuItem(label="")
    error_row.set_sensitive(False)
    launcher = WindowLauncher(args.desktop, args.state)

    def launch(quick):
        try:
            launcher.launch(quick)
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
    item("Open Device Share", lambda _: launch(False))
    menu.append(error_row)
    menu.append(Gtk.SeparatorMenuItem())
    item("Quit Tray", lambda _: Gtk.main_quit())
    menu.show_all()
    error_row.hide()
    tray.set_menu(menu)
    Gtk.main()
    tray.set_status(indicator.IndicatorStatus.PASSIVE)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
