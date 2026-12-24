# Optional file-manager and keyboard handoff

Enable **Right-click menu** in the desktop app's Settings to install or remove the
current user's native file-manager actions. The app only writes into the
current user's Services, SendTo, or XDG data folders. Existing entries without
MeDrop's ownership marker are left alone and cause installation to stop.
Linux installs the Nautilus script, KDE/Dolphin service action, and Open With
entry under `XDG_DATA_HOME` (default `~/.local/share`).

When another invocation hands files to an already open app, it raises the
existing window and emits the Wails runtime event `share-selection`. The event
payload is a `string[]` of validated absolute local file or folder paths, in
selection order. Frontends subscribe with `EventsOn("share-selection", (paths)
=> ...)` and should present those paths as a local draft; the event does not
select a recipient or send anything.

No system files, default file associations, global hotkeys, or login items are
changed by MeDrop for these integrations. Configure only the mechanisms
you want in your own graphical user session.

The desktop executable accepts an explicit selection:

```sh
"/absolute/path/to/device-share-desktop" --share-selection -- "/local/file.txt" "/local/folder"
```

Use `--state "/absolute/state"` before `--share-selection` if your daemon uses
a nondefault state directory. Each invocation opens a compact draft, lists the
selection, and offers trusted devices in the Quick Share palette. Review the
files/folders, choose a destination, and click **Send**. Choosing a device does
not itself send anything. The selected paths are references, not immutable
snapshots. The daemon still validates the sources before sending and verifies
the exact chosen recipient fingerprint. Neither daemon launch nor clipboard
access is implicit.

The launcher requires 1–256 absolute local file/folder paths, limits each to
4096 encoded bytes and the selection to 64 KiB, rejects direct symbolic links,
special files, volume roots, UNC/device paths and explicit URI inputs, and
does not silently accept only part of an invalid selection.

## Linux

- The included `send-selection.py` is a user-configured script for file
  managers that invoke scripts with selected paths as arguments (for example,
  Nautilus). Copy it to your own file manager's scripts location, edit the
  `APP` constant to the installed absolute executable, optionally set the
  daemon state path, grant execute permission, and invoke it from selected
  files. Never use an executable from an untrusted download or writable shared
  directory. The script uses an argv list and never evaluates filenames as
  shell commands.
- `device-share-send.desktop.in` is an optional XDG Open With launcher template
  for generic binary files and folders. Replace `@ABSOLUTE_EXECUTABLE@` with
  the actual installed executable path using desktop-entry Exec quoting rules
  (escape special characters as specified by freedesktop.org). Rename the
  copy to `device-share-send.desktop` in your personal
  `~/.local/share/applications`. It supplies `%F` as separate local file
  arguments. Do not make it a default file association. MIME menus differ by
  file manager; the scripts path is an alternative for other file types.
- Set a custom keyboard shortcut in GNOME/KDE or your compositor's own
  configuration to launch the installed executable with `--quick-share`.

## Windows

Create a shortcut to your trusted installed desktop executable, with
`--share-selection --` appended outside the quoted executable path in the
shortcut's Target. Place a copy of that shortcut in the current user's
SendTo folder (open `shell:sendto` in Explorer); selection through
**Send to** supplies the file/folder paths as arguments. MeDrop does
not modify Explorer or the registry.

For a keyboard launcher, create a separate shortcut with `--quick-share`
and assign a non-conflicting shortcut key in its Properties.

## macOS

Create a Finder Quick Action in Automator that receives files or folders as
input, and configure Run Shell Script to pass input **as arguments**. Use the
actual installed app bundle's executable path (not an arbitrary app or
received file), for example:

```sh
exec "/Applications/MeDrop.app/Contents/MacOS/device-share-desktop" --share-selection -- "$@"
```

For a separate quick-palette keyboard action, use the same fixed executable
with `--quick-share` and assign your own keyboard shortcut to the action in
System Settings. MeDrop does not register a system-wide shortcut
itself, modify Finder extensions, or bypass platform permission prompts.

## Uninstall and validation

Remove only the shortcut/script/desktop entry or Quick Action you created and
its optional shortcut key. This does not affect the daemon or saved transfers.
The handoff parser, launcher arguments and browser draft/send workflow have
automated checks. Actual Explorer, Nautilus/KDE, Finder, and global-shortcut
behavior in installed native sessions remains a target-device validation
step.
