#!/usr/bin/env sh
set -eu
cd "$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)"
GO=${GO:-go}
"$GO" version
"$GO" vet ./...
scratch=$(mktemp -d)
pids=
trap '[ -z "$pids" ] || kill $pids 2>/dev/null || true; rm -rf "$scratch"' EXIT
trap 'exit 130' HUP INT TERM

# internal/core is serial and mostly waits on real timeouts, so its tests are
# dealt across a few processes. Every listed test lands in exactly one of them.
packages=$("$GO" list ./...)
"$GO" test -race $(printf '%s\n' "$packages" | grep -v '/internal/core$')
listed=$("$GO" test -race -list . ./internal/core)
tests=$(printf '%s\n' "$listed" | grep -E '^(Test|Fuzz|Example)')
shards=$(($(getconf _NPROCESSORS_ONLN) / 2))
[ "$shards" -le 3 ] || shards=3
[ "$shards" -ge 1 ] || shards=1
i=0
while [ "$i" -lt "$shards" ]; do
  run=$(printf '%s\n' "$tests" | awk -v n="$shards" -v i="$i" 'NR % n == i' | paste -s -d '|' -)
  "$GO" test -race -run "^($run)\$" ./internal/core >"$scratch/core$i.log" 2>&1 &
  pids="$pids $!"
  i=$((i + 1))
done
failed=0
i=0
for pid in $pids; do
  wait "$pid" || failed=1
  echo "internal/core shard $((i + 1))/$shards:"
  cat "$scratch/core$i.log"
  i=$((i + 1))
done
pids=
[ "$failed" = 0 ] || exit 1

"$GO" build -buildvcs=false ./cmd/...
"$GO" build -buildvcs=false -o "$scratch/share" ./cmd/share
"$GO" build -buildvcs=false -o "$scratch/shared" ./cmd/shared
python3 tests/smoke.py --native-sync --cli "$scratch/share" --daemon "$scratch/shared"
python3 tests/browser_share.py --cli "$scratch/share"
python3 tests/interrupted_transfer.py --cli "$scratch/share" --daemon "$scratch/shared"
python3 tests/linux_user_service.py
python3 tests/peer_book.py --cli "$scratch/share" --daemon "$scratch/shared"
if [ "$(uname -s)" = Linux ]; then
  python3 tests/tui_trust_pty.py --cli "$scratch/share" --daemon "$scratch/shared"
  python3 tests/clipboard_reviewed_copy.py --cli "$scratch/share" --daemon "$scratch/shared"
fi
python3 tests/group_delivery.py --cli "$scratch/share" --daemon "$scratch/shared"
python3 tests/route_fallback.py --cli "$scratch/share" --daemon "$scratch/shared"
python3 tests/clipboard_offer.py --cli "$scratch/share" --daemon "$scratch/shared"
SMOKE_CLI="$scratch/share" SMOKE_DAEMON="$scratch/shared" PYTHONDONTWRITEBYTECODE=1 \
  python3 -m unittest discover -s mobile/android -p 'test_smoke_emulator.py'
