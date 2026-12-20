# Desktop tray launchers (opt-in)

Each launcher runs only when explicitly invoked in your graphical session. It
opens the installed Wails desktop executable with **Quick Share** or **Open
Device Share**. It does not read the clipboard, start the daemon, alter
startup settings or open a network listener. A tray can launch up to four
concurrent windows. **Quit Tray** removes the icon without stopping the daemon
or closing windows already opened.

## Linux: GTK/AppIndicator

Use the distribution's Python with PyGObject, GTK3 and Ayatana AppIndicator or
AppIndicator introspection support. The desktop session must host StatusNotifier
items; GNOME may need an extension that provides this.

```sh
/usr/bin/python3 apps/desktop/tray/linux.py /absolute/path/to/device-share --check
/usr/bin/python3 apps/desktop/tray/linux.py /absolute/path/to/device-share
```

## macOS: AppKit

Build on a Mac with the Apple command-line tools; give the absolute path to the
Mach-O executable inside the app bundle, not the bundle directory.

```sh
swiftc apps/desktop/tray/macos.swift -o ./device-share-tray
./device-share-tray /absolute/path/to/DeviceShare.app/Contents/MacOS/DeviceShare --check
./device-share-tray /absolute/path/to/DeviceShare.app/Contents/MacOS/DeviceShare
```

## Windows: WinForms

Run using Windows PowerShell in the signed-in user's session. If your
organization's script execution policy blocks it, run only with the approval
and signing process it requires; do not change the policy for this tool.

```powershell
powershell.exe -NoProfile -STA -File .\apps\desktop\tray\windows.ps1 -Desktop 'C:\Apps\DeviceShare.exe' -Check
powershell.exe -NoProfile -STA -File .\apps\desktop\tray\windows.ps1 -Desktop 'C:\Apps\DeviceShare.exe'
```

Each launcher accepts an optional absolute state directory (`--state` on Unix,
`-State` on Windows). Start without the tray to use the existing desktop
application directly. The shell commands are source-based entry points and
not installer or login integration.

Native appearance and launch behavior must be exercised on each named
platform; syntax or cross-build checks do not replace those tests.
