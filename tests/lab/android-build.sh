#!/usr/bin/env bash
# Builds the debug APK on pontus and fetches it.
# Usage: tests/lab/android-build.sh <git ref | worktree path>
set -euo pipefail
[[ $# == 1 ]] || { echo "usage: $0 <git ref | worktree path>" >&2; exit 2; }
. "$(dirname "$0")/lib.sh"

lab_source "$1"
dest=$HOME/.cache/medrop-v11/run/apk/$NAME
start=$SECONDS
lab_upload
status=0
lab_remote build || status=$?
if lab_fetch "$dest" && [[ -f $dest/app-debug.apk ]]; then
    echo "lab: APK at $dest/app-debug.apk"
fi
echo "lab: android-build $NAME took $((SECONDS - start))s, exit $status"
exit "$status"
