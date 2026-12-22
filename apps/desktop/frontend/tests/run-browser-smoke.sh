#!/usr/bin/env bash
# Requires a Chromium-compatible browser, Node.js 22+, and a built frontend.
set -euo pipefail
cd "$(dirname "$0")/.."
browser=${BROWSER:-chromium}
qa=$(mktemp -d)
cleanup() {
  for pid in "${browser_pid:-}" "${server:-}"; do
    if [[ -n "$pid" ]]; then kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; fi
  done
  # Chrome child processes may finish flushing the isolated profile after
  # the parent exits. Retry only this private temporary directory, bounded.
  for _ in {1..20}; do
    if rm -rf -- "$qa" 2>/dev/null; then return; fi
    sleep .1
  done
  rm -rf -- "$qa"
}
trap cleanup EXIT
cp -r dist/. "$qa"
cp tests/bridge-smoke.js "$qa/check.js"
if [[ ${REQUIRE_PAIRING_FIXTURES:-0} == 1 ]]; then
  for fixture in "${PAIR_CARD_PNG:-}" "${PAIR_CARD_TEXT:-}" "${PRIVATE_PAIR_PNG:-}" "${PRIVATE_PAIR_TEXT:-}"; do
    [[ -s "$fixture" ]] || { echo "Both pairing fixtures are required" >&2; exit 1; }
  done
fi
if [[ -n ${PAIR_CARD_PNG:-} || -n ${PAIR_CARD_TEXT:-} ]]; then
  cp "${PAIR_CARD_PNG:?provide an exported pairing PNG}" "$qa/pair-smoke.png"
  cp "${PAIR_CARD_TEXT:?provide matching pairing card text}" "$qa/pair-smoke.txt"
fi
if [[ -n ${PRIVATE_PAIR_PNG:-} || -n ${PRIVATE_PAIR_TEXT:-} ]]; then
  cp "${PRIVATE_PAIR_PNG:?provide a private QR PNG}" "$qa/private-pair-smoke.png"
  cp "${PRIVATE_PAIR_TEXT:?provide matching private card text}" "$qa/private-pair-smoke.txt"
fi
python3 - "$qa" "${REQUIRE_PAIRING_FIXTURES:-0}" <<'PY'
import pathlib, sys
index = pathlib.Path(sys.argv[1]) / 'index.html'
strict = ' data-require-pairing-fixtures="1"' if sys.argv[2] == '1' else ''
index.write_text(index.read_text().replace('<head>', f'<head><script src="/check.js"{strict}></script>', 1))
PY
python3 -u - "$qa" >"$qa/port" 2>"$qa/server.log" <<'PY' &
import functools, http.server, sys
with http.server.ThreadingHTTPServer(('127.0.0.1', 0), functools.partial(http.server.SimpleHTTPRequestHandler, directory=sys.argv[1])) as server:
    print(server.server_port)
    server.serve_forever()
PY
server=$!
for _ in {1..100}; do [[ ! -s "$qa/port" ]] || break; sleep .05; done
port=$(cat "$qa/port")
[[ "$port" =~ ^[1-9][0-9]*$ ]]
url="http://127.0.0.1:$port/"
"$browser" --headless --disable-gpu --disable-background-networking --no-first-run --disable-dev-shm-usage \
  --user-data-dir="$qa/profile" --remote-debugging-port=0 --remote-debugging-address=127.0.0.1 "$@" "$url" \
  >"$qa/browser.log" 2>&1 &
browser_pid=$!
node tests/wait-browser-smoke.js "$qa/profile" "$url" || { cat "$qa/browser.log" >&2; exit 1; }
