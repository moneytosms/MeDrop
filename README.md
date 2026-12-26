<div align="center">

<img src="site/assets/mark.svg" width="72" height="72" alt="MeDrop logo">

# MeDrop

Send files between your own devices and people you trust, directly.
No account and no cloud.

[Website](https://moneytosms.github.io/MeDrop/) · [Guide](docs/USAGE.md) · [Downloads](docs/DOWNLOADS.md) · [Security](SECURITY.md)

</div>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="site/assets/home-dark.webp">
  <img src="site/assets/home.webp" alt="The MeDrop home screen: your devices with their pictures, nearby devices, and received files">
</picture>

## Install

**Mac and Linux**

```sh
curl -fsSL https://moneytosms.github.io/MeDrop/install.sh | sh
```

**Windows** (PowerShell)

```powershell
irm https://moneytosms.github.io/MeDrop/install.ps1 | iex
```

**Server, terminal only** (Mac or Linux)

```sh
curl -fsSL https://moneytosms.github.io/MeDrop/install.sh | sh -s -- --cli
```

### Or download

| Platform | File |
| --- | --- |
| Mac, Apple silicon | [MeDrop-mac-arm64.dmg](https://github.com/moneytosms/MeDrop/releases/latest/download/MeDrop-mac-arm64.dmg) |
| Mac, Intel | [MeDrop-mac-intel.dmg](https://github.com/moneytosms/MeDrop/releases/latest/download/MeDrop-mac-intel.dmg) |
| Windows | [MeDrop-windows-x64-setup.exe](https://github.com/moneytosms/MeDrop/releases/latest/download/MeDrop-windows-x64-setup.exe) |
| Linux, x64 | [MeDrop-linux-x64.AppImage](https://github.com/moneytosms/MeDrop/releases/latest/download/MeDrop-linux-x64.AppImage) |
| Linux, arm64 | [MeDrop-linux-arm64.AppImage](https://github.com/moneytosms/MeDrop/releases/latest/download/MeDrop-linux-arm64.AppImage) |
| Android | [MeDrop-android.apk](https://github.com/moneytosms/MeDrop/releases/latest/download/MeDrop-android.apk) |

The Mac app is not notarized by Apple. The first time you open it, choose
System Settings > Privacy & Security > Open Anyway. The install command does not
need this. Windows may show a SmartScreen warning: choose More info, then Run anyway.

## Use it

1. Open MeDrop on both devices.
2. Click the other device. Check that both show the same code.
3. Drop files on it.

Files from your own devices save by themselves. Files from other people wait
until you accept them.

## What it does

- Your own devices save files by themselves. Other people are asked first.
- Works on the same Wi-Fi, and over Tailscale.
- Keeps sending when a device comes back. Files wait until it is reachable.
- Send from the file manager with right-click.
- Keeps folders the same between two computers, one way.
- Has a terminal app for servers and keyboard use.

## Private by design

Files go straight from one of your devices to another, over TLS 1.3. Nothing goes
through a server, and there is no account and no telemetry. Two devices trust each
other only after you check that both show the same code. MeDrop listens only on
your private networks, and only while Receiving is on. See [SECURITY.md](SECURITY.md).

## From the terminal

```sh
share daemon start              # start MeDrop
share devices                   # list your devices
share send laptop ./report.pdf  # send a file
share text laptop "on my way"   # send text
share tui                       # open the terminal app
```

Every command is in the [terminal reference](docs/CLI-REFERENCE.md).

## Build from source

You need Go 1.25 or newer. `go build -o share ./cmd/share` builds the terminal app.
The desktop app needs Node.js and the Wails v2 command; see
[CLI-REFERENCE](docs/CLI-REFERENCE.md#build-from-source). Before a change, run
`./scripts/check.sh`.

## License

MIT. See [LICENSE](LICENSE).
