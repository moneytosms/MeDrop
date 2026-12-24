# Usage guide

[Project site](https://moneytosms.github.io/MeDrop/) · [Preview release](https://github.com/moneytosms/MeDrop/releases/tag/v0.1.0-preview.6) · [Testing guide](TESTING.md) · [First preview record](RELEASE-PREVIEW.md)

MeDrop sends files, text, links and selected clipboard content to your own
devices directly over a reachable IP network. No account, hosted relay or
mandatory VPN is required. The Android app, desktop app, terminal UI and
command-line tools share one engine. This is an **early testing preview**:
use synthetic or replaceable files on networks and devices you control.
See [implemented scope and open engineering work](V1-IMPLEMENTATION-MAP.md)
before relying on any particular feature.

## 1. Get the preview

### Android (8.0 and newer)

The [preview release](https://github.com/moneytosms/MeDrop/releases/tag/v0.1.0-preview.6)
is the download location. Download `MeDrop-0.1.0-preview.6-debug.apk` and compare its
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
`0.1.0-preview.6` (version code 6). Preview 6 uses a different debug
certificate from Preview 5, so it cannot upgrade that APK in place. Export
important received files before any deliberate reinstall. Uninstalling deletes
app-private data, including device identity, trust, inbox and queue; do not
uninstall an everyday installation merely to get around a signature error.

Open the checked APK on Android and review the system install prompt. If the
browser or file manager requires permission to install unknown apps, grant
that source temporary permission only if you intend to install this verified
APK; revoke the permission after installing. Launch **MeDrop** from the app
drawer. The Android package identifier remains `dev.deviceshare.android`.
The [exact Preview 6 native release gate](https://github.com/moneytosms/MeDrop/actions/runs/51533107308/job/159264187219)
passed on API 35: cold launch/restart, private QR lifecycle, mutual verified
pairing, text and binary in both directions, explicit clipboard copy/paste,
system Save As export, outbound picker cancellation/selection and paired-source
Tailscale grant/revocation using a synthetic roster. The
[APK-bound verification record](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.6/android-preview-provenance.json)
contains the released artifact SHA-256 and digests. This is not physical-phone
validation. Earlier Preview 4 fixed confirmed launch/receive crashes; its
[own Android proof](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.4/android-preview-provenance.json)
belongs to that earlier release.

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
Windows ARM64 has the terminal package only. These are portable test builds,
not platform-native installers. Keep the bundled GUI and matching tools
together. Turn on Receiving in the desktop or Android app, or in the terminal
app (`share tui`). See the [download guide](DOWNLOADS.md) for runtime dependencies.

To build from source instead, use Go 1.25 or later, matching the release
module/toolchain:

```sh
git clone https://github.com/moneytosms/MeDrop.git
cd MeDrop
git checkout v0.1.0-preview.6
go build -buildvcs=false -o share ./cmd/share
go build -buildvcs=false -o shared ./cmd/shared
```

On Windows, use `-o share.exe` and `-o shared.exe` and run them with
`.\share.exe` and `.\shared.exe` in PowerShell. Additional prerequisites
for the native desktop app are in [Desktop build and launch](../apps/desktop/README.md).

## 2. Put two devices on the same private route

Use your own home Wi-Fi, Ethernet or an already-connected private VPN such as
Tailscale or WireGuard. MeDrop has no central relay. A shared VPN does not
establish device trust.

### Android

1. Open MeDrop. Answer **Receive files here?** with **Turn on**. On Android 17
   and newer, MeDrop first asks for **Local network** access. Receiving and
   nearby pairing wait for it. Receiving uses the Wi-Fi, Ethernet, hotspot and
   Tailscale addresses that Android reports.
2. Pair as on desktop (see [section 3](#3-pair-both-devices)). Tap a **Nearby**
   device, or use **Scan its code** or **Show my code**.
3. The older screens (Devices, Send, Pair, Inbox, Settings) are under
   **Settings → Advanced**. They keep the address chooser, **Start on** and the
   private QR route. Preview 6 packages have only these screens.

### Desktop

1. Extract the complete desktop ZIP, keeping its bundled `bin` directory
   beside the GUI (beside `MeDrop.app` on macOS). Open MeDrop. If no engine is
   running, the app starts its bundled one.
2. Answer **Receive files here?** with **Turn on**. Receiving listens on your
   private Wi-Fi/Ethernet and Tailscale addresses and follows network changes.
   Until you turn it on, no port is open to other devices. The first time it is
   on, received files go to Downloads. Existing files are never replaced.
3. For one specific address or port, open **Settings** → **Advanced** →
   **Connection**. Choose the actual private address, keep port `49821` unless
   you need another, and confirm the native dialog's address and executable.
   **Start local only** is for same-machine testing, not sending between
   devices. To stop an engine, use `share daemon stop` with the same state.

### CLI and headless peers

Examples use `./share` and `./shared`: installed tools can run on PATH, and
portable archives provide them under `bin`. Use your own private addresses,
not these example addresses. Do not bind to `0.0.0.0`, expose public ports or
turn off network security.

```sh
STATE="$HOME/.local/state/device-share-preview"
./shared --state "$STATE" --name laptop --listen 192.168.1.20:49821
```

Keep that state path for all CLI requests and native desktop connections.
In another terminal:

```sh
STATE="$HOME/.local/state/device-share-preview"
./share --state "$STATE" status
```

On Windows PowerShell, use `.\shared.exe` and `.\share.exe`, and set
`$STATE = Join-Path $HOME "device-share-preview"`. A default CLI listener
uses loopback with an allocated port and only serves the current computer.
Android's default local-only endpoint is `127.0.0.1:49821`.

`share daemon start` defaults to `--listen auto`. It opens a peer port only
after Receiving is turned on: in the terminal app (`share tui`, see
[Terminal UI](#terminal-ui)), in the desktop or Android app, or through the
local `POST /v1/listening`. A headless daemon with no app needs that call or a
fixed `--listen IP:PORT`.

## 3. Pair both devices

### Pair on the desktop app

Both devices need Receiving on. Nearby devices appear under **Nearby** on the
home screen and in the **Add** sheet.

1. Click the other device under **Nearby**. Or click **Add**, then **Scan its
   code** to scan the QR shown on the other device's **Add** sheet.
2. Both screens show the same 6-digit code. Check that the two match.
3. Click **Yes, it’s mine** on both screens for your own device, or **Yes, it’s
   someone else’s**. A "no" on either side cancels.

Your own devices then save without asking again. Someone else's device asks
before each transfer. Scanning or connecting never approves trust by itself.

The Android home screen uses the same flow. Pairing between Android and the
desktop app has not been verified on devices. See the
[verification log](TEST-EVIDENCE.md).

### Pair in the terminal

In `share tui`, move to a **Nearby** device and press Enter. Both screens show
the same 6-digit code. Press `m` for **Yes, it’s mine**, `s` for **Yes, it’s
someone else’s**, or `n` to cancel. For an incoming request, `a` accepts and `d`
declines. Enter never answers a pairing or a request.

### Older private QR pairing on Android

This older route is under **Settings → Advanced**. It needs a reachable private
listener on both devices.

1. On Android, open **Settings → Advanced**, then **Pair a device** and the
   **Private QR pairing** panel. Tap
   **Show my one-time QR** on one device. On the other, tap **Scan private
   pairing QR**. The card expires after three minutes; do not share it publicly.
   If camera access is unavailable, use **Choose private QR PNG** or paste the
   card under **Paste a pairing card**.
2. Compare the full fingerprints on both actual device screens, then tap
   **Trust verified peer**. Both devices must approve the other before
   transferring. Discovery, scanning or merely connecting never approves trust.

### Tailscale and nearby devices

- Desktop **Nearby** checks each device on your tailnet once (32 at most)
  and lists those that answer as MeDrop. Pair one with the same code check. It
  still needs MeDrop listening on its Tailscale address. Tailscale membership is
  not a reachability test and cannot prove the other device runs MeDrop.
- Android cannot read the separate Tailscale VPN app's peer inventory. With
  that VPN connected, pair using a private QR or the endpoint (private IP
  or a working MagicDNS name) and verified fingerprint. A paired computer can
  also share [suggestions](#tailscale-on-android). **Refresh devices**
  refreshes the local DNS-SD hints; optional LAN advertising is in
  connection settings, not enabled automatically on VPN addresses.
- No discovery results? Use the manual option. Do not scan a whole VPN or
  forward public ports to make discovery work.

### Nearby devices

A device shows up only while it has Receiving on. The desktop, Android and
terminal home screens run these checks while they are open. Nearby lists:

1. Devices that announce themselves on the local network.
2. Up to 254 addresses on each of at most three local networks (a wider network
   is narrowed to its /24). The check runs every minute when no announcements
   arrive, or every five minutes when some do, and only while the home screen is
   open. Nothing else is scanned.
3. Each Tailscale-listed device, one check each (32 at most). The tailnet is not
   swept.

A check asks only whether MeDrop answers and what it is called. Nearby lists
devices that answer as MeDrop. A device in Nearby is still unpaired and cannot
receive anything until you pair it. Android also browses local network
announcements while Home is visible and the local-network permission is granted.

### Tailscale on Android

These steps use the older Android screens, under **Settings → Advanced**.

Android's separate Tailscale VPN app does not offer other apps a supported
peer-list API. Instead, pair one computer or server you own via QR or address.
On that computer, use the **Share Tailscale suggestions** shortcut after
pairing, or choose your paired phone in Device settings and enable
**Share Tailscale device suggestions with this device**. Review the
disclosure: it shares suggested names and private IP addresses, not keys,
trust or file access. This grant is session-only and resets on daemon restart.

On Android select **Find Tailscale devices** in Devices when available
(or **Add device** → **Find Tailscale devices**) and choose the paired computer. While Devices is visible, the phone refreshes suggestions
from that exact paired identity. A new suggestion still requires explicit
pairing; disabling the source or a failed refresh removes suggestions.
For a CLI-based server, run the local command:

```sh
share networks --tailscale-share PHONE_NAME --fingerprint PHONE_FULL_PIN
```

See `share networks --help` for listing and revoking the session grant.
Use the actual paired alias and full verified fingerprint. This works without
a Tailscale API key, account managed by MeDrop, subnet scan, or separate VPN.
If no paired source is available, QR or manual address pairing is the
bootstrap. Friends must be reachable across a shared LAN, allowed tailnet
route or another private network; MeDrop is not a public relay.

### Manual pairing or an existing card

Open **Settings → Advanced**, then Android **Enter address or import QR** or
desktop **Manual or card**.
Fill the peer's name, private host and port, and its full 64-hex-digit SHA-256
certificate fingerprint. You can read Android's own details through
**My address and fingerprint** in pairing. On desktop look under the device
identity settings or read `share status`. A legacy QR/PNG/card can fill draft
fields but does not approve the peer. Compare the pin independently, choose
incoming permissions where offered, and explicitly confirm trust.

For CLI peers:

```sh
./share --state "$STATE" pair phone 192.168.1.21:49821 PHONE_FINGERPRINT
./share --state "$STATE" peers
```

Use the real full fingerprint and repeat the corresponding pairing in the
opposite direction. The optional CLI QR export is:

```sh
./share-pair export --state "$STATE" --png pairing.png
```

Keep cards private. See [private pairing controls](../mobile/README.md#private-pairing-on-android)
for advanced details. Manage existing permissions in device controls or in
TUI trust (`T`), not by silently replacing the paired identity.

## 4. Send and receive on Android

The home screen sends and receives as in sections 1 and 3. The steps below use
the older screens, under **Settings → Advanced**.

### Send files or text

1. Tap a trusted tile in **Devices** to open the focused composer.
2. Tap **Choose files**, type **Text or link**, or explicitly **Paste
   clipboard**. Review the recipient and selected content, then tap **Send**.
3. **Transfers** shows the queue, progress and available pause/resume/retry
   actions. Queued does not mean delivered.

Android's system share sheet opens a MeDrop draft with no recipient chosen.
Select a trusted device and explicitly send; choosing or cancelling a file,
pasting text, and clearing drafts do not enqueue anything by themselves.
Queued file documents are staged in private app storage; both devices must
be reachable eventually. There is no cloud store-and-forward.

### Receive on Android

Use Android 11+ (API 30) for native receiving. Android 8–10 can send but
cannot receive. On a disposable test device, from the paired computer:

```sh
printf 'Preview fixture\n' > preview.txt
./share --state "$STATE" send phone preview.txt
./share --state "$STATE" text phone "Hello from laptop"
./share --state "$STATE" queue
```

On the phone open **Received**. Under **Manage**, review native incoming
requests if required, then explicitly approve or decline the exact item. Incoming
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

Select a trusted device, prepare text in its composer, then open
**More actions** → **One-time clipboard sharing**. Tap **Offer composer text**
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

**Settings** → **Receiving settings** contains conflict and app-private
receiving directory options. Android SAF trees are not remote sync roots.
Explicit overwrite is not supported; leave existing files untouched.

Sharing uses a dataSync foreground service. Android may stop it for time
or resource limits, and notification denial may hide its foreground
notification. Start sharing manually again if needed. The optional
Quick Settings tile starts/stops the same service after an explicit tap.
Boot startup is off by default and may be refused, especially on Android 15+.
There is no guarantee of always-on background delivery.

## 5. Desktop and terminal

### Native desktop GUI

The home screen has four parts: **My devices**, **People**, **Nearby** and
**Received**. Click a device to send Files, a Folder or Text to it. Its status
shows on the same screen. Your own devices save by themselves. For other people,
**Accept** or **Decline** covers a whole transfer. While a request is waiting,
Enter accepts and Escape declines.

**Settings** (gear icon) holds Receiving, Save to, notifications, login launch,
the right-click menu and appearance. **Settings → Advanced** holds the older
features: sync, diagnostics, clipboard tools, fingerprints and connection.

Closing the window keeps MeDrop running: always on a Mac, and while Receiving
is on under Windows and Linux. Requests then show as system notifications, and
clicking one opens MeDrop. If you see none, open MeDrop again. Quit from the
app menu on a Mac, or from Settings elsewhere. That also stops the engine if
the app started it. For source builds or custom engine paths use
[Desktop instructions](../apps/desktop/README.md).

### Terminal UI

```sh
./share --state "$STATE" tui
```

The first screen asks **Receive files here?**. `y` turns Receiving on and `n`
leaves it off for now. The home screen then lists **My devices**, **People**,
**Nearby** and **Received**, with sends below them. Keys: `j/k` or arrow keys
move, Enter selects (a person opens Files, Folder or Text; a Nearby device
starts pairing), `r` turns Receiving on or off, `q` quits. `A` opens the older
screens, which keep their keys: `p` Devices, `f` send, `i` Inbox, `q` Queue,
`M` text, `V` reviewed send, `P` pairing and `T` trust. Press `?` for the
scrollable keyboard guide. The same pinned recipient remains selected when
navigating. Feature coverage is broader than the home screen but is **not full
CLI parity**.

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
| No discovery results | Both devices need Receiving on. On desktop check the connected Tailscale CLI; on Android check the selected paired source and its active session grant, or use QR/private IP/MagicDNS. For LAN discovery check subnet, client isolation and advertising. |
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
