#!/usr/bin/env sh
# Bounded local property checks; exercised only against our synthetic fixtures.
set -eu
cd "$(CDPATH='' cd -- "$(dirname -- "$0")/.." && pwd)"
GO=${GO:-go}
DURATION=${FUZZ_TIME:-5s}
"$GO" test ./internal/paircard -run '^$' -fuzz '^FuzzCardCanonicalRoundTrip$' -fuzztime "$DURATION" -parallel 2
"$GO" test ./internal/syncplan -run '^$' -fuzz '^FuzzManifestReadStaysInRoot$' -fuzztime "$DURATION" -parallel 2
