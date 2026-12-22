#!/usr/bin/env bash
# Linux-only paired PTY verification. No actual OS clipboard or LAN access.
set -euo pipefail
cd "$(dirname "$0")/../.."
if [[ "$(uname -s)" != Linux ]]; then
  printf '%s\n' 'These PTY fixtures require Linux.' >&2
  exit 2
fi
python3 -c 'import pexpect' || {
  printf '%s\n' 'The native incoming PTY fixture requires the Python pexpect test dependency.' >&2
  exit 2
}
bin="$(mktemp -d "${TMPDIR:-/tmp}/device-share-rc-pty.XXXXXX")"
trap 'rm -rf -- "$bin"' EXIT
export RC_VERIFY_BIN="$bin" DEVICE_SHARE_IDENTITY_BACKEND=file PYTHONDONTWRITEBYTECODE=1
go build -buildvcs=false -o "$bin/share" ./cmd/share
go build -buildvcs=false -o "$bin/shared" ./cmd/shared
for fixture in paired-tui-proof.py combined-inbox-dismiss.py combined-inbox-forward.py combined-incoming-approval.py combined-rich-policy-proof.py; do
  printf '\n== %s ==\n' "$fixture"
  timeout --signal=INT --kill-after=10s 180s python3 -u "tests/rc/$fixture"
done
