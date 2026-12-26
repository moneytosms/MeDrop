#!/usr/bin/env bash
# Builds share and shared for this Mac and pontus, runs one isolated engine on
# each, and measures discovery, pairing and sends between them.
# Usage: tests/lab/two-machines.sh <git ref | worktree path>
set -euo pipefail
[[ $# == 1 ]] || { echo "usage: $0 <git ref | worktree path>" >&2; exit 2; }
. "$(dirname "$0")/lib.sh"

lab_source "$1"
label=$NAME
NAME=two-$NAME
run=$HOME/.cache/medrop-v11/run/lab/$NAME
mkdir -p "$run"
free=$(df -g "$run" | awk 'NR==2 {print $4}')
[[ $free -ge 5 ]] || die "only ${free}G free on this Mac, stopping"
start=$SECONDS

lab_upload
lab_remote gobuild || die "build on $LAB_HOST failed"

src=$(mktemp -d "${TMPDIR:-/tmp}/medrop-lab-src.XXXXXX") # the system clears it later
mkdir -p "$run/bin"
: >"$run/engine.log"
lab_tar | tar -xf - -C "$src"
(cd "$src" && go build -buildvcs=false -o "$run/bin/" ./cmd/share ./cmd/shared)
echo "lab: both builds done after $((SECONDS - start))s"

hotspot=$("${SSH[@]}" "ip -4 -br addr show scope global | awk '\$3 ~ /^10\\.42\\./ {sub(\"/.*\", \"\", \$3); print \$3}'")
tailnet=$("${SSH[@]}" 'tailscale ip -4')
[[ -n $hotspot && -n $tailnet ]] || die "$LAB_HOST needs both its hotspot and tailnet addresses"

status=0
python3 -I "$LAB_DIR/two_machines.py" --root "$run" --label "$label" \
    --pontus-hotspot "$hotspot" --pontus-tailnet "$tailnet" -- \
    "${SSH[@]}" "bash $REMOTE/callers/$NAME/bin/remote.sh guard $NAME $$-agent agent" || status=$?
echo "lab: two-machines $label took $((SECONDS - start))s, exit $status"
exit "$status"
