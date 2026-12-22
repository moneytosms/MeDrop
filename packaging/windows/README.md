# Windows user-session startup (optional)

The portable Windows archive does not register a service or launch the daemon
when extracted. For users who explicitly want the daemon to start at next
sign-in, `user-startup.py` creates one managed shortcut in the **current
user's** ordinary Windows Startup folder. It does not elevate, register an
HKLM or system service, create scheduled tasks, configure a firewall, alter
Windows startup policies, or execute the daemon as part of registration.
Startup is disabled until you explicitly request installation.

The native helper uses Python 3.11+ and the built-in Windows PowerShell /
WScript shortcut API. No Python runtime is bundled. It requires a normal
non-elevated user session, ordinary fixed local-drive paths, and a local
profile Startup folder supporting no-replace hardlinks. Redirected network
folders, linked/reparse paths, unsupported filesystems or unavailable Windows
APIs fail closed. If needed, continue using the normal CLI manually.
Keep the verified `shared.exe` installed at its selected permanent path.

## Inspect, then explicitly install

From the extracted portable ZIP (or use the source helper path
`packaging\windows\user-startup.py`), open ordinary PowerShell:

```powershell
$daemon = (Resolve-Path .\bin\shared.exe).Path
$state = Join-Path $env:APPDATA 'device-share'
$name = 'My Windows PC'
python .\user-startup.py render --daemon "$daemon" --state "$state" --name "$name"
```

Confirm the selected executable, private local state path, and display name.
The rendered shortcut points directly to `shared.exe`, not to a command shell,
and the daemon will bind only `127.0.0.1:47101`. Paths containing spaces and
printable Unicode are supported; variable-expansion characters, special device
paths, unsafe components and nonlocal drives are rejected. To reach peers on a
LAN or VPN, configure a deliberate private bind through the normal daemon CLI;
this startup helper does not infer or expose network interfaces.

Check that the binary is from the source/release and signature or digest
you intend to trust. The helper cannot prove a binary's identity merely from
its filename. Verify the state folder is yours and access-restricted; the
registration does not create it or migrate any existing identity.

When you deliberately approve the next-login shortcut:

```powershell
python .\user-startup.py install --daemon "$daemon" --state "$state" --name "$name"
python .\user-startup.py status --daemon "$daemon" --state "$state" --name "$name"
```

Installation stages the shortcut outside Startup, validates the native
read-back of target/arguments/working directory/managed marker, records the
exact shortcut SHA-256 and requested settings in an inert ownership receipt
(`.device-share-startup-v1.json` in the Startup folder's parent), then uses
no-replace publication. Neither an existing shortcut nor a receipt is
silently overwritten. Status compares the locked shortcut bytes with the
recorded digest and settings; it never loads an unknown existing shortcut
through the Windows shortcut parser. Status refers only to the exact
recorded shortcut, **not**
whether Windows has disabled it through its startup settings or whether the
daemon happens to be running.

The shortcut takes effect on a subsequent normal sign-in, subject to Windows
Startup settings. It is not a system service, crash-restart supervisor or
pre-login daemon. It requests a conventional minimized console window; the
installed native behavior is a separate test. The existing daemon state lock
still guards simultaneous use of the same state directory.

## Explicit removal

Use the exact same target, state and name used on installation:

```powershell
python .\user-startup.py uninstall --daemon "$daemon" --state "$state" --name "$name"
.\bin\share.exe --state "$state" daemon status
```

Uninstallation locks the matching inert ownership receipt and exact
ordinary shortcut object, validates the originally read-back settings and
shortcut SHA-256, then requests deletion through that Windows handle. Only
after confirmed shortcut removal does it remove the matching ownership
receipt. It refuses changed/unrelated links and does not fall back to
deleting a pathname. It does not ask WScript to parse an existing foreign
shortcut. A failed or uncertain publication/removal leaves the inert receipt
for inspection before retrying. If login or Windows itself rewrites a
shortcut, or installation settings have changed, explicitly inspect and
remove the intended shortcut through Windows rather than force-delete a
different one. An explicit uninstall with the original settings can clear
an exact orphan receipt after the shortcut is absent. If a competing
unrelated shortcut occupies the reserved name, leave it alone and inspect
the inert ownership receipt separately. Removal does not stop an already
running daemon or delete identity, transfers, received files or preferences.

To stop a running daemon when you choose:

```powershell
.\bin\share.exe --state "$state" daemon stop
```

The normal CLI can also start and inspect the daemon independently of the
shortcut, without modifying logon settings. Do not remove the installed
binaries while an active shortcut still points to them.

## Verification boundary

`python3 packaging/windows/test-user-startup.py` runs only synthetic fixtures
and validates rendering/argument quoting, collision refusal, receipt-bound
managed removal, orphan cleanup and replacement protection. It does not access the host Startup
folder or execute PowerShell on Linux. Native Windows signing/installation,
actual shortcut generation, login launch, Windows startup-disable behavior,
stop/removal and x86-64/ARM64 runtime checks must be completed on physical
Windows or an explicitly isolated Windows test environment before release.
No system-wide service or administrator privileges are required by design.

Native reference APIs: [current-user known Startup folder](https://learn.microsoft.com/en-us/windows/win32/shell/knownfolderid),
[SHGetKnownFolderPath](https://learn.microsoft.com/en-us/windows/win32/api/shlobj_core/nf-shlobj_core-shgetknownfolderpath),
[Windows shortcut properties](https://learn.microsoft.com/en-us/troubleshoot/windows-client/admin-development/create-desktop-shortcut-with-wsh),
[CreateFileW sharing and reparse handling](https://learn.microsoft.com/en-us/windows/win32/api/fileapi/nf-fileapi-createfilew)
and [SetFileInformationByHandle](https://learn.microsoft.com/en-us/windows/win32/api/fileapi/nf-fileapi-setfileinformationbyhandle).
