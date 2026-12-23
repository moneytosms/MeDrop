# Download MeDrop preview 4

[Project site](https://moneytosms.github.io/MeDrop/) ·
[Release assets](https://github.com/moneytosms/MeDrop/releases/tag/v0.1.0-preview.4) ·
[SHA-256 checksums](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.4/SHA256SUMS) ·
[Release provenance](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.4/release-provenance.json)

This is a testing preview, not stable V1 or a production-signed release.
Use devices you own, private networks and replaceable data. Hosted build
checks do not establish real native installation or physical device behavior.

## Choose your platform

Download one release-matched package per device. Desktop ZIPs include the native
GUI and all four matching terminal tools (`share`, `shared`, `share-lan`,
`share-pair`). Terminal-only archives contain the core tools and no GUI.

| Platform | Desktop app and tools | Terminal only |
| --- | --- | --- |
| Android 8+ (receive 11+) | [Universal test APK](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.4/MeDrop-0.1.0-preview.4-debug.apk) | Not needed |
| macOS Apple silicon (ARM64) | [Desktop ZIP](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.4/device-share-desktop-0.1.0-preview.4-darwin-arm64.zip) | [Terminal ZIP](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.4/device-share-0.1.0-preview.4-darwin-arm64.zip) |
| macOS Intel (x64) | [Desktop ZIP](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.4/device-share-desktop-0.1.0-preview.4-darwin-amd64.zip) | [Terminal ZIP](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.4/device-share-0.1.0-preview.4-darwin-amd64.zip) |
| Windows x64 | [Desktop ZIP](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.4/device-share-desktop-0.1.0-preview.4-windows-amd64.zip) | [Terminal ZIP](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.4/device-share-0.1.0-preview.4-windows-amd64.zip) |
| Windows ARM64 | Not packaged | [Terminal ZIP](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.4/device-share-0.1.0-preview.4-windows-arm64.zip) |
| Linux x64 | [Desktop ZIP](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.4/device-share-desktop-0.1.0-preview.4-linux-amd64.zip) | [Terminal TAR.GZ](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.4/device-share-0.1.0-preview.4-linux-amd64.tar.gz) |
| Linux ARM64 | [Desktop ZIP](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.4/device-share-desktop-0.1.0-preview.4-linux-arm64.zip) | [Terminal TAR.GZ](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.4/device-share-0.1.0-preview.4-linux-arm64.tar.gz) |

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

Preview 3 had a confirmed [native receive crash](https://github.com/moneytosms/MeDrop/actions/runs/51327531627/job/158566100327).
The [combined Preview 4 API 35 paired emulator gate](https://github.com/moneytosms/MeDrop/actions/runs/51337375245/job/158599625018)
passed launch/restart, mutual pairing, both directions of text transfer, and
incoming binary integrity, including explicit copy/paste without automatic
submission. This is emulator evidence, not physical phone acceptance.
The same combined candidate passed [SAF export](https://github.com/moneytosms/MeDrop/actions/runs/51340078061/job/158608807889)
and [outbound file picker](https://github.com/moneytosms/MeDrop/actions/runs/51340078061/job/158608808355) in independent API 35 emulators,
verifying exact bytes and cancellation/no automatic submission. These are
optional candidate tests, not proof of the same flows on the final APK or a
physical phone. Use disposable test data only; do not clear existing app data
to work around issues.

The APK is debug/test-signed. A different signing identity prevents an
in-place update; compare the exact test certificate before upgrading.
Uninstalling deletes app-private state. Preserve your identity, trust, inbox
and queue, and do not uninstall merely to get around a signature error.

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
curl -fL --proto '=https' https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.4/install.sh -o install.sh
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
sh install.sh --bin-dir "$HOME/.local/bin/medrop-preview4"
```

No sudo, PATH edits, state/trust changes, daemon launch or startup registration.
Follow the printed PATH instructions or run the installed tools using their
absolute paths. Windows users can extract the terminal ZIP instead.

You may also extract the terminal archive directly and invoke its executables
from its `bin` directory. In either case, explicitly start `shared` when
you intend to transfer. See [usage](USAGE.md), [security](../SECURITY.md)
and [testing](TESTING.md).
