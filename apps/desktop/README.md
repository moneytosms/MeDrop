# MeDrop desktop app

To use MeDrop, read the [guide](../../docs/USAGE.md). This page is for building and testing the app.

## What is here

- `frontend/`: the React and TypeScript screens, built with Vite.
  - `src/home.tsx`: the home screen, with devices, nearby devices and Received.
  - `src/device.tsx`: a device's page.
  - `src/settings.tsx`: Settings, one page with General, Receiving, Sync folders, Connection and About.
  - `src/sync.tsx`: folder sync sheets. `device-tools.tsx` holds the sync and access parts of a device page.
  - `src/ui.tsx` and `src/tokens.css`: shared parts and the colors.
- `*.go`: the Wails backend. `backend.go` talks to the engine. `home.go` and `pictures*.go` hold the home data and device pictures (wallpaper reading per OS). `sharemenu.go` installs the right-click and Send to entries.
- `build/`: app icons and bundle files. `tray/`: optional tray helpers. `integration/`: file manager handoff.

## Build

You need Go 1.26, Node.js 24 (the release pins 24.23.0), and Wails v2.17.4.

```sh
go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.4
cd apps/desktop/frontend && npm ci && npm run build
cd .. && wails build -s -skipbindings -nosyncgomod -m
```

Put `~/go/bin` on your `PATH`. `-nosyncgomod -m` keep `go.mod` unchanged, as the packaging scripts do. `wails doctor` lists missing tools.

On Linux, install GTK 3 and WebKitGTK 4.1 development packages, then add `-tags webkit2_41` to `wails build`.

## Test

```sh
cd apps/desktop
go test .
cd frontend
npx tsc --noEmit
npm run build
BROWSER="/path/to/chrome" tests/run-browser-smoke.sh
```

`run-browser-smoke.sh` needs a Chromium-compatible browser named by `BROWSER`, and a built `dist/` from `npm run build`. It runs headless and does not open a window. It checks the production bundle against a fixture bridge, so it is not a native test.

The live test runs a two-engine check. Set `DEVICE_SHARE_TEST_DAEMON` to a built `shared` binary, then run `go test -v -run TestLiveDesktopBridge .`. It is skipped without the variable.

## Screens

- **Home:** this device's name and picture, device cards, Nearby and Tailscale, and Received.
- **Device:** one device's picture, its send buttons, sync, access, security code and removal.
- **Settings:** General, Receiving, Sync folders, Connection and About. Clipboard tools are not here. They are in the terminal app.
- **Sync:** the sheet that starts a folder sync, and the folder details.

## Packages

The release workflow runs these from `packaging/`:

- `mac.sh VERSION arm64|intel OUTPUT_DIR`: `MeDrop.app` and the DMG.
- `linux.sh VERSION x64|arm64 OUTPUT_DIR`: the AppImage.
- `windows.ps1 -Version VERSION -OutputDir OUTPUT_DIR`: the portable ZIP and the NSIS installer.

See [packaging/README.md](../../packaging/README.md) for the details.
