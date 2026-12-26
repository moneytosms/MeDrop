# Downloads

Latest release: [github.com/moneytosms/MeDrop/releases/latest](https://github.com/moneytosms/MeDrop/releases/latest).
The links below always point to the latest release.

## Files

| File | For |
| --- | --- |
| `MeDrop-mac-arm64.dmg` | Mac with Apple silicon |
| `MeDrop-mac-intel.dmg` | Mac with an Intel processor |
| `MeDrop-windows-x64-setup.exe` | Windows, 64-bit |
| `MeDrop-linux-x64.AppImage` | Linux, 64-bit Intel or AMD |
| `MeDrop-linux-arm64.AppImage` | Linux, 64-bit ARM |
| `MeDrop-android.apk` | Android 8.0 or newer, phones and tablets with an ARM processor |
| `SHA256SUMS` | Checksums for every file in the release |

Terminal tools only, for servers and people who prefer the command line:
`medrop-cli-linux-x64.tar.gz`, `medrop-cli-linux-arm64.tar.gz`,
`medrop-cli-mac-x64.tar.gz`, `medrop-cli-mac-arm64.tar.gz`,
`medrop-cli-windows-x64.zip` and `medrop-cli-windows-arm64.zip`.

Not sure which Mac you have? Choose **About This Mac** from the Apple menu.
"Apple M1" or a later chip means Apple silicon.

## Install

### Mac and Linux, one command

```sh
curl -fsSL https://moneytosms.github.io/MeDrop/install.sh | sh
```

The command downloads the right package, checks it, and installs MeDrop.
It needs no administrator password. For a server with no desktop, add
`-s -- --cli` to install the terminal tools only.

### Mac

1. Open `MeDrop-mac-arm64.dmg` (or the Intel one).
2. Drag **MeDrop** into **Applications**.
3. Open it. Apple has not checked the app, so the first time choose
   **System Settings > Privacy & Security > Open Anyway**.

The one-command install does not need step 3.

### Windows

Run `MeDrop-windows-x64-setup.exe`. It installs for your user only, and it needs
no administrator rights. It adds MeDrop to the Start menu and installs
WebView2 if it is missing.

Windows may show "Windows protected your PC". Choose **More info**, then
**Run anyway**. The app is not signed yet.

Or run the one command in PowerShell:

```powershell
irm https://moneytosms.github.io/MeDrop/install.ps1 | iex
```

### Linux

```sh
chmod +x MeDrop-linux-x64.AppImage
./MeDrop-linux-x64.AppImage
```

MeDrop needs WebKitGTK 4.1 from your system. If it is missing, MeDrop prints the
package name and exits. Install it with your package manager:

- Debian and Ubuntu: `sudo apt install libwebkit2gtk-4.1-0`
- Fedora: `sudo dnf install webkit2gtk4.1`
- Arch: `sudo pacman -S webkit2gtk-4.1`

### Android

1. Open `MeDrop-android.apk` on your phone.
2. If Android asks, allow installs from this app (your browser or files app).
3. Install, then open MeDrop.

### Terminal tools

Download the archive for your system and unpack it. Put the four programs
(`share`, `shared`, `share-lan` and `share-pair`) in a folder on your `PATH`.
Then run `share version` to check.

See [CLI-REFERENCE](CLI-REFERENCE.md) for what they do.

## Check the download

Download `SHA256SUMS` from the same release. Compare the file's checksum with
its line in that file.

```sh
# Mac
shasum -a 256 -c SHA256SUMS --ignore-missing
# Linux
sha256sum -c SHA256SUMS --ignore-missing
```

```powershell
# Windows: compare the Hash with the line for your file
Get-FileHash -Algorithm SHA256 .\MeDrop-windows-x64-setup.exe
```

`OK` means the file is the one that was published. It does not prove who
published it. If a check fails, delete the file and download it again.

## Update

- **Mac:** open the new DMG and drag MeDrop into Applications, replacing the old one.
- **Windows:** run the new setup file. It replaces the old version.
- **Linux:** replace the AppImage with the new one.
- **Android:** install the new APK over the old one. Your data stays.
- **One-command install:** run the same command again. It updates in place.

Updating never deletes your settings or your received files.

## Uninstall

- **Mac:** drag MeDrop from Applications to the Trash. Your settings stay in
  `~/Library/Application Support/device-share`. Delete that folder to remove them.
- **Windows:** open **Settings > Apps > Installed apps**, choose MeDrop, then
  **Uninstall**. Your settings and received files stay where they are.
- **Linux, one-command install:** run
  `curl -fsSL https://moneytosms.github.io/MeDrop/install.sh | sh -s -- --uninstall`.
  It removes what it installed and says where your settings and files are.
- **Linux, AppImage:** delete the file. Your settings stay in `~/.config/device-share`.
- **Android:** uninstall MeDrop as you would any app. This deletes its app data.
  Files it saved to **Downloads/MeDrop** stay.
