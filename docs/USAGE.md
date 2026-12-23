# Usage guide

[Project site](https://moneytosms.github.io/MeDrop/) · [Preview release](https://github.com/moneytosms/MeDrop/releases/tag/v0.1.0-preview.4) · [Testing guide](TESTING.md) · [First preview record](RELEASE-PREVIEW.md)

MeDrop sends files, text, links and selected clipboard content to your own
devices directly over a reachable IP network. No account, hosted relay or
mandatory VPN is required. The Android app, desktop app, terminal UI and
command-line tools share one engine. This is an **early testing preview**:
use synthetic or replaceable files on networks and devices you control.
See [implemented scope and open engineering work](V1-IMPLEMENTATION-MAP.md)
before relying on any particular feature.

## 1. Get the preview

### Android (8.0 and newer)

The [preview release](https://github.com/moneytosms/MeDrop/releases/tag/v0.1.0-preview.4)
is the download location. Download `MeDrop-0.1.0-preview.4-debug.apk` and compare its
SHA-256 against `SHA256SUMS`; do not use somebody else's APK mirror.
A checksum detects a mismatch with the published artifact; it is not
independent authentication of the publisher.

On your computer, check the downloaded file using the applicable command:

```sh
# macOS
shasum -a 256 /path/to/downloaded.apk
# Linux
sha256sum /path/to/downloaded.apk
```

```powershell
# Windows
Get-FileHash -Algorithm SHA256 C:\path\to\downloaded.apk
```

This APK is for sideloading and testing, not a production-signed Play Store
release. It uses a test/debug signing identity. The tag and app version are
`0.1.0-preview.4` (version code 4). An APK signed with a different
identity cannot update an existing install in place. Compare the certificate
from the exact release before upgrading. Uninstalling
to switch signatures deletes private app data, including the device identity,
trust, inbox and queue; export anything you need first. Do not uninstall an
existing installation merely to get around a signature error.

Open the checked APK on Android and review the system install prompt. If the
browser or file manager requires permission to install unknown apps, grant
that source temporary permission only if you intend to install this verified
APK; revoke the permission after installing. Launch **MeDrop** from the app
drawer. The Android package identifier remains `dev.deviceshare.android`.
Preview 2 had a confirmed cold-launch crash. Preview 3 added launch and
engine-start fixes but reproduced a native receive crash. Preview 4's
[combined API 35 paired emulator gate](https://github.com/moneytosms/MeDrop/actions/runs/51337375245/job/158599625018) verified
cold launch and restart, mutual verified pairing, text in both directions,
incoming binary integrity, and explicit copy/paste without automatic
submission. The same candidate passed [SAF export](https://github.com/moneytosms/MeDrop/actions/runs/51340078061/job/158608807889)
and [outbound native file selection](https://github.com/moneytosms/MeDrop/actions/runs/51340078061/job/158608808355) in independent API 35
emulators: exact binary bytes and cancellation/no auto-submission. Physical
phone acceptance is still unverified; these optional candidate checks are
not final released APK proof.

**Android minimums:** Android 8+ can install and send; Android 11+ (API 30)
is required for native receiving. Receiving is unavailable on Android 8–10.
Explicit overwrite is not supported on Android; use reject, rename, skip or
compare. Use disposable data, and preserve existing app-private data.

There is also a build-from-source route in [Android developer instructions](../mobile/README.md).
Android Studio or adb is **not** required for ordinary APK installation.

### Desktop, terminal and headless peers

Download the matching [desktop or terminal package](DOWNLOADS.md), or use
the Linux/macOS terminal installer. Desktop ZIPs bundle the GUI and matching
terminal tools; terminal-only archives are smaller and do not include a GUI.
Windows ARM64 has the terminal package only. These are unsigned portable test
builds, rather than platform-native installers. The desktop app requires its
matching running daemon; start `shared` manually from the package's `bin`
directory before opening the native GUI. The package installation and runtime
dependency notes are in the [download guide](DOWNLOADS.md).

To build from source instead, use Go 1.25 or later, matching the release
module/toolchain:

```sh
git clone https://github.com/moneytosms/MeDrop.git
cd MeDrop
git checkout v0.1.0-preview.4
go build -buildvcs=false -o share ./cmd/share
go build -buildvcs=false -o shared ./cmd/shared
```

On Windows, use `-o share.exe` and `-o shared.exe` and run them with
`.\share.exe` and `.\shared.exe` in PowerShell. Additional prerequisites
for the native desktop app are in [Desktop build and launch](../apps/desktop/README.md).

## 2. Put two devices on the same private route

Examples below use source-built `./share` and `./shared`. If you installed
using curl, run `share` and `shared` on PATH; if you extracted an archive,
use `./bin/share` and `./bin/shared` from its package root. On Windows use
PowerShell paths and the `.exe` suffix.

You need either the same trusted home/LAN network or an owned routed private
VPN. WireGuard, Tailscale and other IP routes are transport, not trust.
Mobile data alone, hotel guest networks, NAT-separated networks and Wi-Fi
client isolation may prevent direct reachability; there is no central relay
to fix this automatically.

Use the actual private interface addresses of each device (the addresses
below are illustrative; substitute yours). Find the phone's address in
Android Wi-Fi or VPN details and the computer's address in its own network
settings. Do not use a router's address as the device address.

**Default: loopback `127.0.0.1:47101`** is private to one machine. It will
not accept another device. Avoid wildcard binds such as `0.0.0.0`, public
addresses, router port forwarding or disabling security controls to make a
test work. If policy blocks an intended private connection, use an approved
private network instead.

On the computer, in one terminal start the engine as an ordinary user:

```sh
STATE="$HOME/.local/state/device-share-preview"
./shared --state "$STATE" --name laptop --listen 192.168.1.20:47101
```

Use that same state directory for every CLI request and desktop session. In a
second terminal (define `STATE` there too):

```sh
STATE="$HOME/.local/state/device-share-preview"
./share --state "$STATE" status
```

On Windows, the equivalent variable can be set with
`$STATE = Join-Path $HOME "device-share-preview"`; use
`--state "$STATE"` on both executables.

On Android:

1. Open **Devices** and **Connection settings**.
2. Set **This device’s name** (for example `phone`) and **Listen address**
   to the phone's own reachable private address, e.g. `192.168.1.21:47101`.
3. Leave advertising and boot startup off for the initial manual test.
4. Tap **Start sharing**. You can use **Refresh**, **Stop**, and
   **Copy pairing details** in the device controls. Status shows the address
   and full identity fingerprint.

If an engine is already running with another listen address, stop it
explicitly and restart with the intended one. Do not clear app data or create
a new identity just because a route changed. Keep the two engines active
during the initial test.

## 3. Pair both devices

A device name, discovered address, QR card, or shared VPN never proves
identity. The other device's status contains its full 64-hex-digit SHA-256
certificate fingerprint; compare it independently over a trusted channel.
For two devices owned by you, look directly at each screen. Copy only the
fingerprint of the peer you actually intend to trust.

On the phone, open **Pair a device** and enter:

- **Peer name:** laptop
- **Peer host and port:** the laptop's private address, e.g. `192.168.1.20:47101`
- **Verified full fingerprint:** exactly the laptop's displayed fingerprint

Select only the incoming content types you intend the laptop to send
(Files, Text and/or Clipboard). Tick the comparison confirmation after
checking the pin, then **Trust verified peer**.

On the computer, pair the phone in the opposite direction using the phone's
actual address and fingerprint:

```sh
./share --state "$STATE" pair phone 192.168.1.21:47101 PHONE_FINGERPRINT
./share --state "$STATE" peers
```

Replace `PHONE_FINGERPRINT` with the actual full 64-character value. A
matching pair in one direction is not a substitute for bilateral pairing.
The **Permissions** control for a trusted Android tile can edit incoming
types after reviewing the exact pin. CLI users can open the terminal UI
(`./share --state "$STATE" tui`) and use uppercase `T` to review the
relevant trust/permission controls.

For manual incoming approval on the test computer, explicitly set the
default and inspect per-peer overrides:

```sh
./share --state "$STATE" config set receiving.require_approval=true
./share --state "$STATE" receive incoming policy list
./share --state "$STATE" receive incoming policy set phone manual
```

The last command is interactive and exact-peer reviewed. Receiving options
are independent of the pairing decision.

### Discovery and QR (optional)

**Find nearby devices** on Android discovers DNS-SD address hints; choosing
one clears any unverified fingerprint. On a compatible LAN, opt-in
**Advertise this device on the local network** while running on a supported
private listen address. Manual pairing works independently of discovery.
Multicast may not cross a subnet, VLAN or VPN.

For a standard QR card exported by the computer:

```sh
go build -buildvcs=false -o share-pair ./cmd/share-pair
./share-pair export --state "$STATE" --png pairing.png
```

On Android, select the PNG or scan the QR in the pairing section, preview
the card, then **Use these details**. This fills draft fields; it neither
connects nor trusts the peer. Compare the full fingerprint separately and
confirm manually. Camera permission is optional; PNG, pasted card text and
manual entry remain available.

Private one-time pairing cards are distinct expiring capabilities. Open
the private card tools under pairing, inspect without connecting, then
connect only over the intended private route. Connecting does not trust
either party. Keep private cards off public channels and never post one
in a screenshot or bug report. See [private pairing on Android](../mobile/README.md#private-pairing-on-android)
for the complete consent flow.

## 4. Send and receive on Android

### Send files or text

- Open **Devices**, choose the trusted device, then tap **Compose**.
- Tap **Choose files** and select one or more documents from the system picker.
  Alternatively type a note or URL in **Text or link** or explicitly tap
  **Paste clipboard**. Nothing is sent merely by selecting or pasting.
- Review the selected destination, then tap **Queue transfer**.
- Open **Transfers** to inspect the resulting jobs. A job is not delivered
  merely because it was queued or started; wait for verified completion.
  Applicable actions include pause, resume, retry, cancel, prioritize and
  removing a terminal queue record. Refer to the recipient's inbox.

The Android share sheet is supported for selected documents and text. Choose
MeDrop from another app; this
prefills a draft with no recipient selected. Select a new trusted recipient,
inspect the draft and explicitly queue it. **Clear draft** and picker cancellation must not queue anything.

For offline recipients, queued file documents are staged in private app
storage rather than relying indefinitely on the picker grant. Both engines
must eventually be reachable; there is no cloud store-and-forward.
Review errors rather than repeatedly pressing retry. The staging policy and
manual cleanup controls are described in [Android documentation](../mobile/README.md).

### Receive on Android

Use Android 11+ (API 30) for native receiving. Android 8–10 can send but
cannot receive. On a disposable test device, from the paired computer:

```sh
printf 'Preview fixture\n' > preview.txt
./share --state "$STATE" send phone preview.txt
./share --state "$STATE" text phone "Hello from laptop"
./share --state "$STATE" queue
```

On the phone, refresh and open **Received**. If receiving requires approval,
review the exact incoming item and explicitly approve or decline. Incoming
files are held in private app data; use **Save as…** to export to a chosen
document. For text use the literal preview and explicitly Copy when desired.
Nothing received is launched automatically. Android does not support explicit
overwrite; use Reject (default), Rename, Skip or Compare. Existing bytes must
not be silently replaced.

Receipt archive/restore changes visibility, not the original payload.
Forwarding creates a separate reviewed transfer; it retains the original.
A provider can leave an empty or partial output document if an export fails.
Check the error and actual digest rather than relying on its filename.

### Clipboard options

Select a trusted device and open **One-time clipboard sharing**. To offer
text, type or explicitly paste into Compose, then **Offer composer text**
and confirm the intended peer. Only that peer can retrieve the current
offer once within one minute. A new offer replaces an older one. The offer
is not an Inbox item and cannot be recalled after retrieval.

Use **Pull offered text** only from a permitted peer, review the literal
text and explicitly **Copy full text**. For a PNG offer from a compatible peer,
choose **Preview offered PNG or text**, then **Save PNG…** if desired.
Previewing does not write the clipboard or save a file. File-reference
offers are metadata; the sender must separately review any requested file
transfer.

History is separately configurable and off by default. App-source inbox
consent is limited to a chosen trusted sender and explicit application text;
it is not a system clipboard watcher or secret detector. The app **does
not** implement ambient Android background clipboard synchronization.

### Settings, permissions and background

The app uses the network permission for transfers. Android 13+ notifications
are an explicit permission for foreground-service visibility; Camera is
only needed for optional scanning and can be denied. File selection/export
uses Android's system document picker, not blanket shared-storage access.
Backups and platform cleartext traffic are disabled. Identity lives in app
private storage; Android Keystore integration is not claimed.

**Connection settings** contains receiving conflict policy and app-private
receiving directory options. Android SAF trees are not remote filesystem
sync roots. Leave metadata preservation off unless needed, and don't
choose Overwrite except for a deliberately authorized disposable test.

Sharing uses a dataSync foreground service. Android may stop it for time
or resource limits, and notification denial may hide its foreground
notification. Start sharing manually again if needed. The optional
Quick Settings tile starts/stops the same service after an explicit tap.
Boot startup is off by default and may be refused, especially on Android 15+.
There is no guarantee of always-on background delivery.

## 5. Desktop and terminal

### Native desktop GUI

Follow [Desktop build instructions](../apps/desktop/README.md) to install the
Wails prerequisites and build. Start the daemon first (or explicitly choose
the loopback-only in-app daemon action when configured). Launch the desktop
executable with `--state /absolute/path` if using a nondefault state.

The device stage lists saved trusted peers; it does not assert they are
online. Select a recipient, open the sharing composer, choose Files, Text or
Clipboard, then review and Send. The drop area accepts file/folder
selection; closing the GUI does not stop the daemon. Queue and Inbox follow
the composer; advanced receiving, sync and diagnostics sit separately in
settings. Command+K/Control+K opens the device palette while the window is
active; this is not an automatically registered OS-wide shortcut. Optional
tray and quick-share integration requires explicit setup.

### Terminal UI

```sh
./share --state "$STATE" tui
```

Press `?` for the scrollable keyboard guide. Main actions include `p` for
Devices, `f` for file/folder send, uppercase `M` for text/clipboard,
uppercase `V` for reviewed selected-device send, `i` for Inbox, `q`
for Queue, uppercase `P` for pairing and `T` for trust. Use `j/k` or
arrow keys to move and Enter to select. Read the current view's confirmation
instructions, especially when writing, accepting offers or changing trust.
The same pinned recipient remains selected when navigating. Feature coverage
is broader than the GUI's basic send panel but is **not full CLI parity**.

### CLI cookbook

All examples below assume the daemon is running and the `STATE` variable
points to its exact state directory. Global flags precede the subcommand.

| Task | Command (replace placeholders before running) |
|---|---|
| Read status or saved peers | `./share --state "$STATE" status`, `./share --state "$STATE" peers` |
| Send file or folder | `./share --state "$STATE" send phone ./report.pdf` |
| Send literal text / URL | `./share --state "$STATE" text phone "A note"`, `./share --state "$STATE" url phone https://example.org` |
| Headless stdin message | `printf 'Hello' \| ./share --state "$STATE" text phone -` |
| Stage binary stdin | `./share --state "$STATE" send phone - report.bin < ./report.bin` |
| Immutable single-file queue snapshot | `./share --state "$STATE" send --snapshot --fingerprint FULL_PIN phone ./report.pdf` |
| Queue and transfer history | `./share --state "$STATE" queue`, `./share --state "$STATE" transfers` |
| Pause / resume | `./share --state "$STATE" queue pause ID`, `./share --state "$STATE" queue resume ID` |
| Expire waiting item | `./share --state "$STATE" queue expire ID 24h` |
| Pending native receipts | `./share --state "$STATE" receive incoming list`, `./share --state "$STATE" receive incoming approve ID` (interactive review) |
| Inbox keys (JSON) | `./share --state "$STATE" --json inbox` |
| Read text and save a new file | `./share --state "$STATE" inbox read TRANSFER_KEY`, `./share --state "$STATE" inbox save TRANSFER_KEY ./new-file` |
| Explicit clipboard push | `./share --state "$STATE" clip push phone` (supported local graphical session) |
| Explicit one-time offer | `printf 'Offer' \| ./share --state "$STATE" clip offer phone -` |
| Pull offered text on recipient | `./share --state "$STATE" clip pull laptop` |
| Native PNG offer | `./share --state "$STATE" clip offer-png phone ./fixture.png` |
| Saved groups | `./share --state "$STATE" peer-book`, `./share --state "$STATE" peer-book set-group GROUP PEER...` |
| Explicit group send | `./share --state "$STATE" send-group --yes GROUP ./report.pdf` |
| Diagnostics | `./share --state "$STATE" doctor`, `./share --state "$STATE" networks` |
| Stop your local daemon | `./share --state "$STATE" stop` |

Group sends may partially queue; inspect results before retrying. Hidden
descendants are skipped by default; `send --include-hidden` is an explicit
choice and symlinks remain unsupported. A snapshot is bounded to a single
regular file of up to 512 MiB subject to the shared spool budget; ordinary
file-path sends avoid duplication. Receive a clipboard offer with
`receive accept PEER --copy` only if you intend to replace current clipboard
text; no `--copy` means no OS clipboard write. Prefer the generation-reviewed
`receive accept-pending PEER --copy` flow for checked offers.

For blocking/revoking, reviewed file references, source inbox, archive
and scoped policies use the relevant command help:
`trust --help`, `clip --help`, `receive --help`, `inbox --help`,
`config --help`, `watch --help`. Read-only lookups are not authorization
to trust a peer, overwrite content, or repeat an uncertain send.

## 6. One-way sync and compatibility

Sync is distinct from sharing into an inbox. Use disposable destination folders
because ordinary updates can replace changed files and are not an atomic
digest-compare-and-replace against unrelated concurrent writers.

Local preview:

```sh
./share sync --dry-run ./source ./destination
```

Receiver creates a scoped named grant for an already paired sender. Sender
previews before applying:

```sh
# Receiver: only allows the named sender into this chosen root.
./share --state "$STATE" sync-grants add project laptop ./destination
# Sender: the receiver's trusted alias is phone in this example.
./share --state "$STATE" sync --dry-run --peer phone --grant project ./source
```

This is a native core example for two CLI peers, **not** an indication
that Android exposes grants or general folder sync in its app UI. On a
separate CLI sender, omit `--dry-run` only after reviewing changes, and
only against disposable files. Delete and metadata changes require
explicit receiver and sender opt-ins; unrelated files are not deleted by
default. Reviewed new-name creates use dedicated guarded operations only on
supported filesystems, never falling back to unsafe replacement. See
[CLI sync commands](../cmd/share/AGENTS.md) and
[implementation limits](V1-IMPLEMENTATION-MAP.md).
Optional scheduled watches are persisted one-way jobs, not bidirectional sync.

SCP / rsync adapters call separately installed tools, requiring your own
SSH setup and verified host keys. They do not create identity trust or
bypass ordinary SSH permissions:

```sh
./share scp ./report.pdf user@private-host:/approved/path/
./share rsync --dry-run ./source/ user@private-host:/approved/path/
```

Use explicit destination paths and review before applying. Never disable
SSH host-key checking. Physical SSH/rsync interoperability remains a test
item rather than a guaranteed platform claim.

## 7. Temporary browser links

A browser recipient does not need the native app for an explicitly created
capability link. The default is loopback plaintext, only for local testing:

```sh
./share share ./preview.txt
```

For another device use a specific private IP, appropriately trusted TLS
certificate with that IP in its SAN, and the local PEM key:

```sh
./share share --listen 192.168.1.20:8443 --cert cert.pem --key key.pem --download-limit 1 ./preview.txt
```

This link opens a receive screen; preview does not consume an attempt, while
a started download counts even when interrupted. Anyone holding the
applicable link can use it until expiry, so do not post it publicly.
Never bypass a TLS certificate warning. Optional `--upload-dir` with an
existing dedicated folder creates a separate upload capability, bounded at
64 MiB. A `--qr PATH.png` export is download-only and does not grant native
device trust. Rich browser content and private HTTPS workflows have separate
limitations and device tests; refer to [CLI reference](CLI-REFERENCE.md#optional-tools).

## 8. Where things can go wrong

| Symptom | What to check |
|---|---|
| Trust button disabled | Engine running; valid unique peer name/address; full 64-hex fingerprint; comparison checkbox; optional scanner closed. |
| No discovery results | Discovery is optional; try the actual private endpoint. Check intended interface, subnet/client isolation and advertising. Do not infer identity from discovery. |
| Peer unreachable | Verify both own listen IP/ports and the private route; ensure receiving engine is running. Keep loopback only for local testing. |
| Fingerprint differs | Stop. Check the real other device's displayed fingerprint. A new install or cleared state can create a new identity. Revoke stale trust and re-pair explicitly, never accept an unexplained change. |
| Queued but no delivery | Check recipient permissions, pending incoming approvals, active network route, expiry and queue status. Avoid blind retries after ambiguous receipts. |
| Existing file conflict | Leave the original untouched. Choose a fresh name or explicitly permitted rename policy; avoid overwrite for preview testing. |
| Camera or notification denied | Use PNG or manual pairing; the service may still operate with notification permission denied. Check foreground sharing state. |
| Cannot update APK | Compare package and signing identity. Do not remove an everyday installation without exporting data and understanding identity loss. |
| Clipboard write fails | Use literal preview/text output or choose a supported local graphical session. An offer may already be consumed; ask for a new offer. |
| Background sharing stopped | Reopen the app, start sharing and review queued state. Android service limits are not circumvented. |

See [testing](TESTING.md) for byte-digest verification, reproducible checks and
the physical-device reporting template. For security issues use the private
reporting path in [SECURITY.md](../SECURITY.md); never publish tokens,
fingerprints, private cards, keys, raw app state, personal filenames or
clipboard contents.
