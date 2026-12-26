#!/usr/bin/env bash
# Requires a Chromium-compatible browser, Node.js 22+, and a built frontend.
set -euo pipefail
cd "$(dirname "$0")/.."
browser=${BROWSER:-chromium}
command -v "$browser" >/dev/null || { echo "Set BROWSER to a Chromium-compatible browser" >&2; exit 1; }
qa=$(python3 -c 'import os, tempfile; print(os.path.realpath(tempfile.mkdtemp()))')
cleanup() {
  for pid in "${home_pid:-}" "${settings_pid:-}" "${server:-}"; do
    if [[ -n "$pid" ]]; then kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; fi
  done
  for _ in {1..20}; do
    if rm -rf -- "$qa" 2>/dev/null; then return; fi
    sleep .1
  done
  rm -rf -- "$qa"
}
trap cleanup EXIT
cp -r dist/. "$qa"
# Build a temporary standalone harness for SettingsPage + DeviceSync + DeviceAccess.
cat >"$qa/settings-entry.tsx" <<'EOF'
import {useState} from 'react';
import {createRoot} from 'react-dom/client';
import './home.css';
import {SettingsPage} from './settings';
import {DeviceAccess, DeviceSync} from './device-tools';
import type {HomeView} from './ui';

type Fixture = {
  home: HomeView;
  backCount: number;
  notifications: boolean;
  rerender: () => void;
  showDeviceTools: () => void;
};

function Harness() {
  const f = (window as unknown as {__settingsFixture: Fixture}).__settingsFixture;
  const [, setTick] = useState(0);
  const [mode, setMode] = useState<'settings' | 'device'>('settings');
  const [error, setError] = useState('');
  f.rerender = () => setTick(t => t + 1);
  f.showDeviceTools = () => setMode('device');
  const run = (fn: () => Promise<unknown>) => {
    setError('');
    fn().catch(e => setError(e instanceof Error ? e.message : String(e)));
  };
  if (mode === 'device') {
    const person = f.home.people[0]!;
    return <main style={{padding: 24, maxWidth: 420, display: 'flex', flexDirection: 'column', gap: 24}}>
      <DeviceSync person={person} run={run}/>
      <DeviceAccess person={person} run={run}/>
    </main>;
  }
  return <SettingsPage
    home={f.home}
    error={error}
    run={run}
    onBack={() => { f.backCount++; }}
    onNotificationsChange={on => { f.notifications = on; }}
  />;
}

createRoot(document.getElementById('app')!).render(<Harness/>);
EOF
# Stage src/ inside $qa so Vite resolves relative imports without touching the repo.
mkdir -p "$qa/src"
ln -s "$(pwd)/node_modules" "$qa/node_modules"
cp -r src/* "$qa/src/"
mv "$qa/settings-entry.tsx" "$qa/src/settings-entry.tsx"
cat >"$qa/settings-src.html" <<'EOF'
<!doctype html><html lang="en"><head><meta charset="UTF-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Settings</title></head><body><div id="app"></div><script type="module" src="/src/settings-entry.tsx"></script></body></html>
EOF
cat >"$qa/vite.config.mjs" <<EOF
import {defineConfig} from 'vite';
export default defineConfig({
  root: '$qa',
  base: '/',
  esbuild: {jsx: 'automatic'},
  build: {
    outDir: '$qa/settings-dist',
    rollupOptions: {input: '$qa/settings-src.html'},
  },
});
EOF
npx vite build --config "$qa/vite.config.mjs" >/dev/null
cp "$qa/settings-dist/settings-src.html" "$qa/settings.html"
cp -r "$qa/settings-dist/assets" "$qa/settings-assets" 2>/dev/null || true
python3 - "$qa" <<'PY'
import pathlib, sys
root = pathlib.Path(sys.argv[1])
# Merge built assets safely so home and settings share the same server root.
settings_html = root / 'settings.html'
settings_html.write_text(
    settings_html.read_text()
    .replace('/assets/', '/settings-assets/')
    .replace('<head>', '<head><script src="/settings-smoke.js"></script>', 1)
)
index = root / 'index.html'
(root / 'home.html').write_text(index.read_text().replace('<head>', '<head><script src="/home-smoke.js"></script>', 1))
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
cp tests/home-smoke.js tests/settings-smoke.js "$qa"
check() {
  "$browser" --headless --disable-gpu --disable-background-networking --no-first-run --disable-dev-shm-usage \
    --user-data-dir="$qa/profile-$1" --remote-debugging-port=0 --remote-debugging-address=127.0.0.1 "${@:3}" "$2" \
    >"$qa/$1.log" 2>&1 &
  local browser_pid=$! result=0
  trap 'kill "$browser_pid" 2>/dev/null || true' EXIT
  node tests/wait-browser-smoke.js "$qa/profile-$1" "$2" || { result=1; cat "$qa/$1.log" >&2; }
  kill "$browser_pid" 2>/dev/null || true
  wait "$browser_pid" 2>/dev/null || true
  return "$result"
}
check home "http://127.0.0.1:$port/home.html" "$@" &
home_pid=$!
check settings "http://127.0.0.1:$port/settings.html" "$@" &
settings_pid=$!
failed=0
wait "$home_pid" || failed=1
wait "$settings_pid" || failed=1
home_pid= settings_pid=
exit "$failed"
