<div align="center">

<img src="site/assets/mark.svg" width="88" height="88" alt="MeDrop logo">

# MeDrop

**Drop a file on your phone, tablet or computer. It lands there.**<br>
Straight from device to device. No account, no cloud, no size limit.

[![Release](https://img.shields.io/github/v/release/moneytosms/MeDrop?style=flat-square&label=release&color=2c8a57&labelColor=1a1a19)](https://github.com/moneytosms/MeDrop/releases/latest)
![Mac, Windows, Linux, Android](https://img.shields.io/badge/Mac_·_Windows_·_Linux_·_Android-1a1a19?style=flat-square)
[![MIT license](https://img.shields.io/badge/license-MIT-1a1a19?style=flat-square)](LICENSE)

[Install](#install) · [How it works](#how-it-works) · [Guide](docs/USAGE.md) · [Speed](docs/SPEED.md) · [Compare](docs/COMPARISON.md) · [Website](https://moneytosms.github.io/MeDrop/)

<br>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/readme/home-dark.webp">
  <img src="assets/readme/home.webp" width="100%" alt="MeDrop on a computer: a phone, a laptop and a tablet stand on a desk, each with its own wallpaper, with the files just received in front of them">
</picture>

</div>

## Install

**Mac and Linux**

```sh
curl -fsSL https://moneytosms.github.io/MeDrop/install.sh | sh
```

**Windows**, in PowerShell

```powershell
irm https://moneytosms.github.io/MeDrop/install.ps1 | iex
```

**Android**: get [MeDrop-android.apk](https://github.com/moneytosms/MeDrop/releases/latest/download/MeDrop-android.apk) on your phone or tablet and open it.

**Server without a screen**

```sh
curl -fsSL https://moneytosms.github.io/MeDrop/install.sh | sh -s -- --cli
```

### Or download it

| For | Download |
| --- | --- |
| **Mac** | [Apple silicon](https://github.com/moneytosms/MeDrop/releases/latest/download/MeDrop-mac-arm64.dmg) · [Intel](https://github.com/moneytosms/MeDrop/releases/latest/download/MeDrop-mac-intel.dmg) |
| **Windows** | [Installer, 64-bit](https://github.com/moneytosms/MeDrop/releases/latest/download/MeDrop-windows-x64-setup.exe) |
| **Linux** | [AppImage, x64](https://github.com/moneytosms/MeDrop/releases/latest/download/MeDrop-linux-x64.AppImage) · [AppImage, arm64](https://github.com/moneytosms/MeDrop/releases/latest/download/MeDrop-linux-arm64.AppImage) |
| **Android** | [APK, Android 8 or newer](https://github.com/moneytosms/MeDrop/releases/latest/download/MeDrop-android.apk) |

> [!NOTE]
> The apps are not signed by Apple or Microsoft. If you download the Mac app by hand, open it once and then
> choose System Settings > Privacy & Security > Open Anyway. If Windows shows a warning, choose More info > Run anyway.

Updating, uninstalling, checksums and terminal-only files: [Downloads](docs/DOWNLOADS.md).

## How it works

<table>
<tr>
<td width="33%" valign="top">
<picture><source media="(prefers-color-scheme: dark)" srcset="assets/readme/step-1-dark.webp"><img src="assets/readme/step-1.webp" alt="A phone nearby stands on the desk with a plus on its screen: Pixel 9, not added yet"></picture>
</td>
<td width="33%" valign="top">
<picture><source media="(prefers-color-scheme: dark)" srcset="assets/readme/step-2-dark.webp"><img src="assets/readme/step-2.webp" alt="The code 482 913 with the question: Same code on both?"></picture>
</td>
<td width="33%" valign="top">
<picture><source media="(prefers-color-scheme: dark)" srcset="assets/readme/step-3-dark.webp"><img src="assets/readme/step-3.webp" alt="A file being sent to the phone, 64 percent done"></picture>
</td>
</tr>
<tr>
<td valign="top"><b>1. Click your other device</b><br>It appears the moment it opens MeDrop. Or scan the code.</td>
<td valign="top"><b>2. Check the code</b><br>Both screens show the same one. You do this once.</td>
<td valign="top"><b>3. Drop files on it</b><br>That is all, from now on.</td>
</tr>
</table>

## What you get

<picture><source media="(prefers-color-scheme: dark)" srcset="assets/readme/phone-dark.webp"><img src="assets/readme/phone.webp" align="right" width="250" hspace="16" alt="MeDrop on a phone: two computers with their wallpapers, and a photo, a PDF and a text just received"></picture>

- **Your devices look like your devices.** Each one shows its own name and wallpaper. Rename it or pick another picture.
- **Yours is automatic, others ask.** Files from your own devices save by themselves. Anyone else waits for your yes.
- **Nothing gets lost.** If a device is away, files wait and go when it is back. An interrupted file carries on where it stopped.
- **At home and away.** On the same Wi-Fi or hotspot, on [Tailscale](https://tailscale.com), and between your own devices on different networks. Always directly from one to the other.
- **Works with any phone.** Scan a code and an iPhone, or a friend's phone, gets and sends files in its browser. LocalSend devices show up too.
- **Copy here, paste there.** Share the clipboard between your own devices, if you turn it on.
- **You choose who sees you.** Everyone nearby, only your devices, or nobody.
- **From where you are.** Drag, paste, right-click in your file manager, or share from the Mac Share menu or any Android app.
- **Folders in sync.** Keep a folder on one computer the same as on another.
- **A tidy list.** Hide what you have seen, or clear it all. Your files stay. Delete a file and its row goes too.

<br clear="right">

## In the terminal

The same app for servers and keyboard people.

<img src="assets/readme/terminal.svg" width="100%" alt="The MeDrop terminal app listing devices, nearby devices and received files">

```sh
share daemon start              # start MeDrop
share tui                       # open the app above
share send Pixel ./report.pdf   # send a file
share text Pixel "on my way"    # send text
```

Every command: [terminal reference](docs/CLI-REFERENCE.md).

## Private by design

- **Direct.** Files travel from one of your devices to the other over TLS 1.3. No server ever gets your files.
- **Checked.** Two devices trust each other only after you confirm the same code on both.
- **Quiet.** It listens only on your private networks, and not at all when set to Off.
- **Nobody watches.** No account, no telemetry.

How it is built and how to report a problem: [Security](SECURITY.md).

## Questions

**Does it work when I am not at home?** Yes, between devices you added. They find each other through free public servers, which see your internet address but never your files, and then connect directly. Some networks do not allow that, and then the files wait. You can turn it off.

**Does it work with an iPhone or iPad?** There is no app yet. Scan the code under **Add device** > **A phone without MeDrop** and it works in the browser, or use the LocalSend app.

**Where do files go?** To your Downloads folder. On Android, to Downloads/MeDrop. You can change it in Settings.

**What does Linux need?** WebKitGTK 4.1, which most desktops already have. [Package names](docs/DOWNLOADS.md#linux) if yours does not.

## Build it yourself

```sh
git clone https://github.com/moneytosms/MeDrop && cd MeDrop
go build -o share ./cmd/share && go build -o shared ./cmd/shared
./scripts/check.sh
```

This builds the terminal app with Go 1.26 or newer. For the others, see [desktop](apps/desktop/README.md) and
[Android](mobile/README.md). Ideas and bugs are welcome in [Issues](https://github.com/moneytosms/MeDrop/issues).

## License

[MIT](LICENSE)
