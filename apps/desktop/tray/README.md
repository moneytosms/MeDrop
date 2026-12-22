# Desktop tray launchers (opt-in)

Each launcher runs only when explicitly invoked in your graphical session.
It uses the installed desktop executable as a bounded local, authenticated
control helper. Every 15 seconds (or on **Refresh status**) it shows daemon
availability, active/queued/paused transfer counts, completed/failed/cancelled/
expired jobs created within the last 24 hours, and pending incoming approval
count where supported. If a query fails, it marks the corresponding information
unavailable rather than reporting stale counts. No file paths, payloads,
clipboard contents, credentials, or raw daemon failures are shown.

**Quick Share**, **Open transfers**, and **Open Inbox** open their usual
desktop views, at most four concurrent windows. Open Inbox opens the desktop
Inbox view, not any received file; use an explicit Reveal in folder action
inside the app to access a received item's location. **Quit Tray** removes
the icon without stopping the daemon or closing windows already opened.

If a compatible reviewed automatic clipboard policy is enabled and not
paused, **Pause automatic clipboard target…** reviews the exact saved target
and full fingerprint in a native confirmation. The action is bound to
that exact policy revision. A changed/revoked/stale target fails closed;
no retry or alternate target occurs. Pending automatic offers are invalidated
by the daemon, while manual offers and already retrieved content are unchanged.
The tray cannot enable automatic sharing, read the OS clipboard, start the
daemon, alter startup settings or open a network listener.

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
swiftc apps/desktop/tray/macos.swift -framework Carbon -o ./device-share-tray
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

### Optional Quick Share shortcut

No shortcut is registered by default. On macOS and Windows you can choose one
registered shortcut when explicitly launching the resident helper:

```sh
./device-share-tray /absolute/path/to/DeviceShare.app/Contents/MacOS/DeviceShare --hotkey cmd+ctrl+shift+space
```

```powershell
powershell.exe -NoProfile -STA -File .\apps\desktop\tray\windows.ps1 -Desktop 'C:\Apps\DeviceShare.exe' -Hotkey 'ctrl+alt+space'
```

- macOS accepts `cmd+ctrl+shift` or `cmd+option+shift` plus `space` or
  `f8`, `f9`, `f10`, `f11`, using Carbon's specific registered shortcut
  API and exclusive registration option. It opens one Quick Share window on
  release. Some OS or application bindings cannot be detected as conflicts by
  Carbon; registration success isn't proof of exclusive use. Test once and
  quit the tray if the binding interferes with another shortcut.
- Windows accepts `ctrl+alt` or `ctrl+shift` plus `space` or
  `f8`–`f11`, using [RegisterHotKey / WM_HOTKEY](https://learn.microsoft.com/en-us/windows/win32/api/winuser/nf-winuser-registerhotkey)
  with the no-repeat option. F12 is reserved and excluded. Keep
  `hotkey_windows.cs` next to the PowerShell script; the helper compiles it
  only when a shortcut was explicitly requested.
- Linux remains user-configured using the desktop/compositor's own shortcut
  settings (the [file-manager and keyboard handoff guide](../integration/README.md)
  has examples). Global shortcut portals have variable compositor support;
  Device Share does not install an event tap, system-wide key monitor,
  evdev listener, X11 key grab workaround, or Accessibility hook.

The tray reports an OS registration failure instead of replacing the shortcut
or choosing another automatically. Quit Tray unregisters its own registration;
launch again with a different flag to change it. Opening Quick Share does not
start the daemon, read the OS clipboard, send anything, or register startup.
Existing four-window cap remains in place. Do not also configure the same OS
keyboard shortcut in a separate launcher.

Add `--check` (macOS) or `-Check` (Windows) to validate arguments without
registering a shortcut or opening any tray window. Platform parser/build tests
can be run with the following scripts after compiling the Mac helper or
installing the Windows source helper:

```sh
bash apps/desktop/tray/test_macos_hotkeys.sh /absolute/path/to/device-share-tray /usr/bin/true
```

```powershell
powershell.exe -NoProfile -File .\apps\desktop\tray\test_windows_hotkeys.ps1 -Desktop 'C:\Apps\DeviceShare.exe'
```

These checks don't register global shortcuts. Actual conflict behavior,
release/repeat handling and unregistering in the native user session remain
platform validation tasks.

Each launcher accepts an optional absolute state directory (`--state` on Unix,
`-State` on Windows). Start without the tray to use the existing desktop
application directly. The shell commands are source-based entry points and
not installer or login integration.

Native appearance, process launch/redirected JSON, and confirmation behavior
must be exercised on each named platform. The Linux control parser and exact
argument/receipt checks have portable tests; native GTK/AppIndicator, macOS
AppKit, and Windows WinForms sessions remain target-OS verification. If a
platform cannot redirect the desktop executable's headless JSON, the tray
reports unavailable status while ordinary window launch remains available.
