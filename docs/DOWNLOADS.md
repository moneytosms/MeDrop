# Download MeDrop preview 6

[Project site](https://moneytosms.github.io/MeDrop/) ·
[Release assets](https://github.com/moneytosms/MeDrop/releases/tag/v0.1.0-preview.6) ·
[SHA-256 checksums](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.6/SHA256SUMS) ·
[Release provenance](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.6/release-provenance.json)

This is a testing preview, not stable V1 or a production-signed release.
Use devices you own, private networks and replaceable data. The
[release workflow](https://github.com/moneytosms/MeDrop/actions/runs/51533107308) qualified all 12 packages.
Hosted builds and emulators do not establish physical-device acceptance.
These immutable packages come from source `c659d428` and include the
simpler UI, authorized Tailscale suggestions and queue/receipt speedups.

## Choose your platform

Download one release-matched package per device. Desktop ZIPs include the native
GUI and all four matching terminal tools (`share`, `shared`, `share-lan`,
`share-pair`). Terminal-only archives contain the core tools and no GUI.

| Platform | Desktop app and tools | Terminal only |
| --- | --- | --- |
| Android 8+ (receive 11+) | [Universal test APK](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.6/MeDrop-0.1.0-preview.6-debug.apk) | Not needed |
| macOS Apple silicon (ARM64) | [Desktop ZIP](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.6/device-share-desktop-0.1.0-preview.6-darwin-arm64.zip) | [Terminal ZIP](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.6/device-share-0.1.0-preview.6-darwin-arm64.zip) |
| macOS Intel (x64) | [Desktop ZIP](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.6/device-share-desktop-0.1.0-preview.6-darwin-amd64.zip) | [Terminal ZIP](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.6/device-share-0.1.0-preview.6-darwin-amd64.zip) |
| Windows x64 | [Desktop ZIP](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.6/device-share-desktop-0.1.0-preview.6-windows-amd64.zip) | [Terminal ZIP](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.6/device-share-0.1.0-preview.6-windows-amd64.zip) |
| Windows ARM64 | Not packaged | [Terminal ZIP](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.6/device-share-0.1.0-preview.6-windows-arm64.zip) |
| Linux x64 | [Desktop ZIP](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.6/device-share-desktop-0.1.0-preview.6-linux-amd64.zip) | [Terminal TAR.GZ](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.6/device-share-0.1.0-preview.6-linux-amd64.tar.gz) |
| Linux ARM64 | [Desktop ZIP](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.6/device-share-desktop-0.1.0-preview.6-linux-arm64.zip) | [Terminal TAR.GZ](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.6/device-share-0.1.0-preview.6-linux-arm64.tar.gz) |

On macOS, choose Apple silicon or Intel in About This Mac; on Windows, look
under Settings → System → About for the system type; on Linux, `uname -m`
usually reports `x86_64` (amd64) or `aarch64` (arm64). Windows on ARM can
use the ARM64 terminal package; do not assume an x64 desktop package has been
qualified on ARM64. On Apple silicon use a native terminal; a Rosetta shell
can report x86_64 and select Intel tools. Android is a universal APK for the
supported native ABIs.

## Verify the download

Download `SHA256SUMS` from the same tagged release. Calculate the digest
for the exact downloaded filename, using one of these commands, and compare
the entire hash with its exact line in the release's checksum file:

```sh
# macOS
shasum -a 256 /path/to/downloaded.zip
# Linux
sha256sum /path/to/downloaded.tar.gz
```

```powershell
Get-FileHash -Algorithm SHA256 C:\path\to\downloaded.zip
```

A matching digest checks the published bytes, not independent publisher
authentication. Do not execute a download that fails verification, and do
not bypass OS signature or certificate warnings.

## Android installation

Follow the [Android setup and upgrade notes](USAGE.md#android-80-and-newer).
The APK appears as **MeDrop** in the launcher with the same Android package
identifier. Android 8+ can install and send, but native receiving requires
Android 11+ (API 30). Explicit overwrite is not available on Android;
use reject, rename, skip or compare.

The [exact published APK gate](https://github.com/moneytosms/MeDrop/actions/runs/51533107308/job/159264187219)
passed on API 35: private QR lifecycle, mutual pairing, bidirectional text
and binary transfer, clipboard safety, system Save As and outbound picker
cancellation/selection and paired-source Tailscale suggestions grant/revocation
with a synthetic roster. The [APK-bound proof](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.6/android-preview-provenance.json)
and [verification report](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.6/android-preview-verification.txt)
record the actual package. Physical phone acceptance remains pending.
Preview 4's [earlier paired proof](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.4/android-preview-provenance.json)
is separate. Use disposable data only.

The APK has debug/test signing and version `0.1.0-preview.6` (code 6).
Its exact SHA-256 is
`28c9d5d3b80984d1ca3f20bd00890cda8025e52d2fc72cc72eb48c8d3cf6e98d`.
The signing certificate SHA-256 is
`49797da8267bdbf0eac9feb2b4886c217585f4e3cf91a169c04f9b524831ca09`,
which differs from Preview 5; an in-place update is not possible.
Uninstalling deletes private identity, trust, inbox and queue data. Export
important received files first and do not uninstall an everyday app merely
to work around a signature error.


## Desktop app

Extract the verified ZIP to a fresh user-owned directory. The package is
portable rather than an OS installer. Its `bin` directory contains the
matching terminal tools. Keep `bin` beside the GUI. The GUI starts the bundled
daemon if none is running, or connects to one you already started with the same
state.

- **macOS:** open the extracted `MeDrop.app` with `bin` in the same parent.
  Maintainer production signing/notarization has not been completed; do not treat toolchain ad-hoc
  signing as a trusted release signature.
- **Linux:** execute `device-share-desktop` from the extracted package. Install
  the distro's GTK 3 and WebKitGTK 4.1 runtime
  using normal OS package management if required (names vary, e.g. Ubuntu
  24.04 `libgtk-3-0t64` and `libwebkit2gtk-4.1-0`). No dependencies are
  installed by the archive itself.
- **Windows:** open `device-share-desktop.exe`, keeping the matching
  `bin\shared.exe` in the package. Microsoft Edge WebView2 Runtime is required. The
  preview is not Authenticode-signed by the maintainer; Windows ARM64
  desktop is not included.

Extraction does not start a daemon or register startup. Opening the GUI starts
the bundled daemon if none is running, but it opens no network listener until
Receiving is on. Nothing registers at login unless you turn on **Open at login**.

1. In MeDrop, answer **Receive files here?** with **Turn on**. Receiving then
   listens on your assigned private Wi-Fi/Ethernet and Tailscale addresses and
   follows network changes. For a specific address or port, use
   **Settings → Advanced → Connection**, choose the assigned private address,
   leave port `49821` unless using a custom configuration, and confirm the
   executable and exact endpoint.
2. Use **Start local only** in that Connection section if testing only on that
   computer. If an engine is already running, finish active transfers and stop
   it explicitly before changing the listen address:

   ```sh
   ./bin/share daemon stop
   ```

   For a nondefault state add `--state /absolute/path` before `daemon stop`.
   Windows use `.\bin\share.exe` and PowerShell paths.

You can also launch the daemon yourself, e.g. from the extracted package
root with `./bin/shared --name laptop --listen 192.168.1.20:49821` (replace
the example IP with your own actual private address). On Windows use
`.\bin\shared.exe`. The GUI must select the same state directory, using
`--state` if different from the default. For a custom non-packaged daemon
pass the explicit `--daemon /absolute/path/to/shared` executable to the GUI.

See [two-device setup](USAGE.md#2-put-two-devices-on-the-same-private-route)
and [desktop launch details](../apps/desktop/README.md) for alternatives.

## Terminal installer

On Linux or macOS with the supported CPU, download the release-pinned script
to a user-owned directory:

```sh
curl -fL --proto '=https' https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.6/install.sh -o install.sh
```

Read the script and compare its digest (`sha256sum install.sh` on Linux or
`shasum -a 256 install.sh` on macOS) with the exact `install.sh` entry in
`SHA256SUMS` from the release. Then run it deliberately:

```sh
sh install.sh
```

The installer selects the supported OS and CPU, validates the terminal
archive and installs into `~/.local/bin` by default. It refuses differing
existing files or links rather than overwriting them; use a fresh absolute
directory in that case:

```sh
sh install.sh --bin-dir "$HOME/.local/bin/medrop-preview6"
```

No sudo, PATH edits, state/trust changes, daemon launch or startup registration.
Follow the printed PATH instructions or run the installed tools using their
absolute paths. Windows users can extract the terminal ZIP instead.

You may also extract the terminal archive directly and invoke its executables
from its `bin` directory. In either case, explicitly start `shared` when
you intend to transfer. See [usage](USAGE.md), [security](../SECURITY.md)
and [testing](TESTING.md).
