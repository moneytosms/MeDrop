#!/usr/bin/env bash
# Builds on pontus, runs CI's emulator checks headless, brings the pictures back.
# Usage: tests/lab/android-smoke.sh <git ref | worktree path>
set -euo pipefail
[[ $# == 1 ]] || { echo "usage: $0 <git ref | worktree path>" >&2; exit 2; }
. "$(dirname "$0")/lib.sh"

lab_source "$1"
dest=$HOME/.cache/medrop-v11/run/apk/$NAME
start=$SECONDS
lab_upload
# An older run's pictures and result must not pass for this one's.
rm -f -- "$dest/app-debug.apk" "$dest/paired-evidence.json" "$dest"/screenshots/*
status=0
lab_remote smoke || status=$?
lab_fetch "$dest" || true
echo "lab: results in $dest"
if [[ -d $dest/screenshots ]]; then
    ls "$dest/screenshots"
fi
echo "lab: android-smoke $NAME took $((SECONDS - start))s, exit $status"
exit "$status"
