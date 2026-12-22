#!/usr/bin/env bash
# Safe parser check; never register a shortcut or open a tray.
set -euo pipefail
if [[ $# != 2 || "$1" != /* || "$2" != /* || ! -x "$1" || ! -x "$2" ]]; then
  echo "usage: test_macos_hotkeys.sh /absolute/tray-executable /absolute/desktop-executable" >&2
  exit 2
fi
helper=$1
desktop=$2
"$helper" "$desktop" --check
for shortcut in cmd+ctrl+shift+space cmd+option+shift+f8 cmd+ctrl+shift+f11; do
  "$helper" "$desktop" --check --hotkey "$shortcut"
done
for invalid in space cmd+space ctrl+option+space cmd+ctrl+shift+f12 cmd+ctrl+shift+a cmd+ctrl+shift+space+space; do
  if "$helper" "$desktop" --check --hotkey "$invalid"; then
    echo "invalid shortcut accepted" >&2; exit 1
  fi
done
if "$helper" "$desktop" --check --hotkey cmd+ctrl+shift+space --hotkey cmd+option+shift+f8; then
  echo "duplicate shortcut accepted" >&2; exit 1
fi
echo "Mac tray shortcut argument checks passed; registration was not tested."
