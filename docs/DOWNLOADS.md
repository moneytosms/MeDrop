# Download MeDrop preview 3

[Project site](https://moneytosms.github.io/MeDrop/) ·
[Release assets](https://github.com/moneytosms/MeDrop/releases/tag/v0.1.0-preview.3) ·
[SHA-256 checksums](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.3/SHA256SUMS) ·
[Release provenance](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.3/release-provenance.json)

This is a testing preview, not stable V1 or a production-signed release.
Use devices you own, private networks and replaceable data. Hosted build
checks do not establish real native installation or physical device behavior.

## Choose your platform

Download one release-matched package per device. Desktop ZIPs include the native
GUI and all four matching terminal tools (`share`, `shared`, `share-lan`,
`share-pair`). Terminal-only archives contain the core tools and no GUI.

| Platform | Desktop app and tools | Terminal only |
| --- | --- | --- |
| Android 8+ | [Universal test APK](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.3/MeDrop-0.1.0-preview.3-debug.apk) | Not needed |
| macOS Apple silicon (ARM64) | [Desktop ZIP](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.3/device-share-desktop-0.1.0-preview.3-darwin-arm64.zip) | [Terminal ZIP](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.3/device-share-0.1.0-preview.3-darwin-arm64.zip) |
| macOS Intel (x64) | [Desktop ZIP](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.3/device-share-desktop-0.1.0-preview.3-darwin-amd64.zip) | [Terminal ZIP](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.3/device-share-0.1.0-preview.3-darwin-amd64.zip) |
| Windows x64 | [Desktop ZIP](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.3/device-share-desktop-0.1.0-preview.3-windows-amd64.zip) | [Terminal ZIP](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.3/device-share-0.1.0-preview.3-windows-amd64.zip) |
| Windows ARM64 | Not packaged | [Terminal ZIP](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.3/device-share-0.1.0-preview.3-windows-arm64.zip) |
| Linux x64 | [Desktop ZIP](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.3/device-share-desktop-0.1.0-preview.3-linux-amd64.zip) | [Terminal TAR.GZ](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.3/device-share-0.1.0-preview.3-linux-amd64.tar.gz) |
| Linux ARM64 | [Desktop ZIP](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.3/device-share-desktop-0.1.0-preview.3-linux-arm64.zip) | [Terminal TAR.GZ](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.3/device-share-0.1.0-preview.3-linux-arm64.tar.gz) |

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
The APK appears as **MeDrop** in the Android launcher, retaining the original
package identifier. Preview 2 had a confirmed cold-launch crash; preview 3
includes launch and engine-start fixes. The [combined candidate emulator run](https://github.com/moneytosms/MeDrop/actions/runs/51314006122/job/158520186117)
passed on Android API 35; physical acceptance on the affected phone remains
pending.

**Known receive limitation:** the exact published Preview 3 APK passed launch,
pinned pairing and outbound text in an API 35 x86_64 emulator. Text arriving
from the host reproduced a fatal native crash. Do not rely on Android
receiving; use disposable test data only. Physical phones remain unverified.
Do not clear app data or uninstall as a workaround.

The APK is debug/test-signed. Its signing identity differs from Preview 2, so
Android cannot update Preview 2 in place with this APK. Uninstalling deletes
app-private state; export anything important before deciding whether to
reinstall, then explicitly re-pair.

## Desktop app

Extract the verified ZIP to a fresh user-owned directory. The package is
portable rather than an OS installer. Its `bin` directory contains the
matching terminal tools. The GUI must connect to the running daemon.

- **macOS:** open the extracted `MeDrop.app` after starting the bundled daemon.
  Maintainer production
  signing/notarization has not been completed; do not treat toolchain ad-hoc
  signing as a trusted release signature.
- **Linux:** execute `device-share-desktop` from the extracted package after
  starting the daemon. Install the distro's GTK 3 and WebKitGTK 4.1 runtime
  using normal OS package management if required (names vary, e.g. Ubuntu
  24.04 `libgtk-3-0t64` and `libwebkit2gtk-4.1-0`). No dependencies are
  installed by the archive itself.
- **Windows:** open `device-share-desktop.exe` after starting the bundled
  `bin\shared.exe`. Microsoft Edge WebView2 Runtime is required. The
  preview is not Authenticode-signed by the maintainer; Windows ARM64
  desktop is not included.

Neither extraction nor starting the GUI automatically starts the daemon,
registers startup, or opens a network listener.

Start from the extracted package root on Linux or macOS:

```sh
./bin/shared --name "Test peer" --listen 127.0.0.1:47101
```

On Windows, from PowerShell in the extracted package root:

```powershell
.\bin\shared.exe --name "Test peer" --listen 127.0.0.1:47101
```

Loopback permits only local testing. For real transfers, deliberately select
the specific private IP on each device, and verify fingerprints both ways.
Open the native GUI using the same state directory; if the daemon was started
with a nondefault `--state`, pass that to the desktop executable as well.
See [desktop launch details](../apps/desktop/README.md) and [two-device setup](USAGE.md#2-put-two-devices-on-the-same-private-route).

## Terminal installer

On Linux or macOS with the supported CPU, download the release-pinned script
to a user-owned directory:

```sh
curl -fL --proto '=https' https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.3/install.sh -o install.sh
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
sh install.sh --bin-dir "$HOME/.local/bin/medrop-preview3"
```

No sudo, PATH edits, state/trust changes, daemon launch or startup registration.
Follow the printed PATH instructions or run the installed tools using their
absolute paths. Windows users can extract the terminal ZIP instead.

You may also extract the terminal archive directly and invoke its executables
from its `bin` directory. In either case, explicitly start `shared` when
you intend to transfer. See [usage](USAGE.md), [security](../SECURITY.md)
and [testing](TESTING.md).
