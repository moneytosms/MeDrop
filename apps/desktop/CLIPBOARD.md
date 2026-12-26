# Shared clipboard

Off by default (`clipboard_shared.go`). While it is on, the app watches the
system clipboard, reports copies to the engine and writes copies that arrive
from the person's own devices. The engine decides who gets what.

- Files, copies marked private or concealed, and anything too large take their
  place in the order but are never sent. A locked screen counts the same way.
- Linux needs `wl-clipboard` on Wayland (KDE, Hyprland, Sway; GNOME does not
  allow it) or `xclip` on X11. Without them the switch has no effect here.
- Only `clipboard_shared_darwin_test.go` uses a pasteboard, a private one.
  Never read or write the real clipboard in a test.

# Automatic draft offers

A separate, older tool. Off by default and after each restart. It never
watches the system clipboard, because it cannot identify the source app.

For an explicitly selected, trusted target, open **Automatic draft offers**
and choose **Review and enable policy…**. The native confirmation shows the
actual current saved target and fingerprint, the current enabled/paused
state, and the proposed full fingerprint. Confirming changes the selected
target, enabled preference and pause state atomically. If another client has
changed that policy while the dialog was open, review again. App exclusions
remain unchanged and prevent enabling this unattributed source.

Choose **Start draft copy offers** separately and compare the full fingerprint
in the confirmation. When you select text in the **Clipboard** composer and
copy it, an offer may be created automatically. Other apps and other desktop fields
are never watched. The recipient explicitly retrieves the resulting one-time
offer. No transfer queue or automatic OS clipboard write is created.

The daemon rechecks the exact pin and current policy for every copied selection.
The source is unattributed, so any configured app exclusions disable it;
recognizable secrets, duplicates, rapid changes, recently received text and
existing offers are not forwarded. This is not DLP; never copy secrets into an
active draft. A stop, target or mode change stops new copies; an already
published offer expires normally or can be cancelled by its receipt. Pausing the
daemon's auto policy with **Review and pause policy…** invalidates automatic
offers. Manual clipboard operations remain separate. No privileged clipboard
adapter is used. Enabling this policy does not grant permission to a future
OS clipboard watcher; that would need a separately reviewed source.

Headless/editor integrations can provide their own deliberately authored text
on stdin using `share clip auto offer-source PAIRED_PEER FULL_FINGERPRINT -`.
Do not use this command to pipe a global clipboard watcher into the application.

## Optional application-inbox delivery

**Review and start app-inbox delivery…** is a separate choice from **Start
draft copy offers**. The native confirmation displays the chosen device's
full fingerprint. Only selected text explicitly copied from the draft in this
mode is marked for a delivery attempt. The receiving device must have opted
in separately. A confirmed delivery is a historical receipt for the volatile
application inbox, not a persistent transfer. If delivery is not confirmed,
a manual one-time offer may still exist or may have been consumed. Check the
receiver and do not automatically retry. The default draft copy mode remains
manual offers.

Open **Application text inbox** and select the trusted sender. **Review and
enable text inbox…** displays that exact sender and full fingerprint in a
native confirmation. This enables a single in-memory latest-text slot for
that sender only, not global clipboard synchronization. The panel refreshes
local metadata while it is open and enabled; opening the panel, polling, and
receiving text never read or write an OS clipboard. Reveal is a separate
explicit action; text is displayed literally, and **Copy reviewed app inbox
text** rechecks the same generation and digest before writing it to the
local clipboard. **Review and clear app inbox item…** clears exactly the
reviewed volatile generation, and **Review and pause app inbox…** stops
receipt from the pinned sender and clears the current item. A newer received
item replaces the previous volatile slot. It expires after at most 60 seconds
and is cleared on restart. No disk inbox, queue or history entry is created.

The receiving daemon may refuse a source when its consent or payload policy
changes. An unconfirmed delivery is not evidence that nothing arrived. This
is application-owned text synchronization only; native global capture and
automatic OS clipboard replacement are not enabled. See
[explicit application-source delivery](../../docs/clipboard-source-delivery.md)
for CLI equivalents and protocol boundaries.
