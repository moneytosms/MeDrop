#!/usr/bin/env sh
set -eu
cd "$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)"
GO=${GO:-go}
"$GO" version
"$GO" vet ./...
"$GO" test -race ./...
"$GO" build -buildvcs=false ./cmd/...
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT HUP INT TERM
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
