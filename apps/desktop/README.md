# Desktop client

A Wails v2 app with a React frontend. It controls the same daemon as the CLI. It presents trusted devices, fingerprint pairing, native file/folder selection, drag and drop, manual text/clipboard sharing, the transfer queue, and incoming records. The window is not a receiver process; closing it does not stop daemon transfers. The Devices screen distinguishes saved trust from reachability. Select a trusted device to open a focused Send screen. Activity, Inbox and Settings are separate views, and clipboard tools and device permissions open on purpose. Pair opens a QR-first dialog rather than expanding the home screen. Drafts remain local until an explicit Send.

## Branding

The public application and macOS bundle are named MeDrop (`MeDrop.app`). The installed executable remains `device-share-desktop`; protocol, local state paths, prior OS identities and autostart ownership markers remain unchanged. Existing user-created shortcuts may need to be updated to the new bundle location, but this change does not migrate or delete data. The same site mark is used in the window and native app icons. If the canonical mark changes, copy `site/assets/mark.svg` to `apps/desktop/frontend/public/mark.svg` and regenerate `apps/desktop/build/appicon.png` at 1024 × 1024 from that SVG using Inkscape; Wails generates Windows and macOS icon formats from the PNG. The exact package check rejects a stale display name or bundle layout.

## Build

Requires Go 1.25+, Node 22.12+ and the [Wails v2 platform prerequisites](https://wails.io/docs/gettingstarted/installation). Linux needs GTK 3 and WebKitGTK development packages; on 4.1 systems use the Wails `webkit2_41` build tag. Use the pinned CLI:

```sh
go install github.com/wailsapp/wails/v2/cmd/wails@v2.17.4
cd apps/desktop
wails doctor
wails build
```

Choose **Find devices** on the home screen, then **Find devices (send only)** (local-only engine) or **Find and receive** (explicit private address), if MeDrop has a configured or matching packaged daemon. For custom or externally managed daemons, follow the repository root guide and pass the same `--state /absolute/path` to the desktop executable. Both default to the user config directory's `device-share` child. Fingerprints must be independently verified before saving a peer, and both ends must pair.

## Validation

- `go test backend.go backend_test.go`: portable IPC contract tests, independent of GUI packages.
- `cd frontend && npm ci && npm run build`: strict type and production bundle check.
- Manual native check: start the daemon, launch desktop, pair against a separately started daemon, send a file and clipboard text, and inspect the destination. Verify picker cancellation and that exiting the GUI leaves the daemon running.

The desktop includes receiving settings, sync controls, network diagnostics, an explicit file-manager selection handoff, a compact Quick Share palette and optional user-session startup controls. OS shortcuts and file-manager launchers are user-configured, not automatically registered. The optional Windows/macOS tray can register one explicit, limited Quick Share shortcut for its running session. Native device behavior requires the OS-specific test matrix. Browser development mode is not a daemon proxy.

For the live bridge test, build the daemon at repository root first:

```sh
go build -o /tmp/device-share-fixture ./cmd/shared
cd apps/desktop
DEVICE_SHARE_TEST_DAEMON=/tmp/device-share-fixture go test -race -v backend.go backend_test.go bridge_live_test.go
```

Use Command+K or Control+K to jump to the device filter while the window is active. The desktop itself does not register a system-wide hotkey; the opt-in resident tray can register a session shortcut on Windows/macOS.

Queue entries expose applicable Cancel, Retry and Prioritize operations. Select a device to configure its incoming files, text and clipboard permissions. The Appearance selector persists System, Light or Dark locally.

Use `--quick-share` to open a compact window focused on device search. An OS launcher may bind this command; the desktop application does not automatically register a global shortcut, start the daemon, or read the clipboard until you choose the clipboard action. The optional resident tray supports explicit native shortcut registration on Windows/macOS.

**Connection:** Keep the release archive extracted together (including `bin/shared`
or `bin/shared.exe` on Windows). MeDrop discovers this packaged companion, or
you can launch with `--daemon /absolute/path/to/shared` and the desired
`--state`. It never starts anything automatically. **Start local only**
keeps the peer listener on loopback. To receive from another device, open
Settings, select a currently assigned private IP (LAN or VPN), choose a
port (49821 is the suggested default), and choose **Start sharing**. The
native confirmation shows the exact address and executable. An already
running engine is not stopped or rebound: stop it explicitly with
`share daemon stop` using its state directory, then start from Settings.
No service is installed and no public or wildcard listening address is offered.

The Devices screen shows saved peers and available nearby and Tailscale hints in one grid, with distinct Send and Pair actions. Nearby hints come from the explicitly enabled scoped Linux discovery adapter. It automatically displays unpaired Tailscale address hints
when the local daemon can obtain its local Tailscale inventory. This does
not probe devices, confirm they run MeDrop, add trust, or mark them online.
A hint uses the suggested port 49821. The target must explicitly start
MeDrop sharing on the selected endpoint, and both peers must verify the
full fingerprints. A QR can provide a different receiver port. Other VPNs
continue to work through direct address or QR pairing. If the matching daemon supports the trusted peer suggestion grant, a per-device control can explicitly disclose candidate names and IPs to that paired device for the current daemon session. It is off by default and grants no transfer trust. When local Tailscale inventory is available, the successful pairing receipt offers a shortcut to share those hints with the exact newly paired identity; accepting requires explicit confirmation. The device’s Manage screen can enable or revoke that same session grant later.

### Optional tray launchers

Explicitly launch a [tray helper](tray/README.md) in your desktop session: AppKit on macOS, WinForms on Windows, or GTK/AppIndicator on Linux. Each helper can show bounded authenticated local status, open regular, Inbox or compact views, and review a pause of the exact automatic clipboard target. It never starts the daemon or registers autostart. Optional Windows/macOS shortcut registration is explicitly enabled only while the helper runs. Physical native tray behavior is not yet verified on target platforms.

The **Clipboard** composer sends clipboard text with the recipient's clipboard
permission, separately from the **Text** composer. **Use clipboard text** reads
the clipboard only after a click; it does not send automatically. In Inbox,
**Preview text** renders received text literally and **Copy** writes to the local
clipboard. Queue records can be paused or resumed where applicable, and terminal
records can be removed without deleting anything on the recipient.

After the frontend build, run `frontend/tests/run-browser-smoke.sh` with Node.js 22+ and
Chromium installed (or set `BROWSER` to an equivalent Chrome binary).
The headless check drives the production bundle and uses a fixture Wails
bridge; it is not a native desktop runtime test.

**Save as** opens a native destination picker for a received inbox item. It
verifies the original transfer digest before publishing and refuses to replace
any existing file. The destination volume must support hard links; if it
doesn't, choose a different location. The inbox original is never removed.

### Pairing and receive permissions

Use **Pair** to open the same temporary private (v3) QR workflow as the Android app. **Show my QR** starts a temporary private listener on the already selected private network. On the other device, scan that QR or choose its image, then choose **Connect**, compare both complete fingerprints, continue to trust review and save each device. Scanning/import alone never connects. The local-only engine cannot create a remote QR; set up a private listener first. Legacy v1/v2 cards route to the manual identity preview; the paste-card and manual address/fingerprint alternatives remain available. Manual fields are shown only when reviewing or deliberately entering them. The preview is untrusted. Compare the complete fingerprint on
a separate trusted channel, check the confirmation, then save; perform the
reverse pairing on the other device. QR image and camera inputs are also supported. Separate local one-time offers and private pairing cards complement manual pairing without granting trust automatically.

Select a trusted device to change what it may send you or to remove trust.
Permission changes preserve the saved routes, and stale actions cannot act on
a replacement fingerprint. This workflow requires the matching daemon build.

The device list prioritizes favorites and displays existing CLI-created groups
without sending to them. Favorite edits bind to the selected fingerprint.

**Share one file or folder with multiple devices** independently selects two
to eight paired identities. It opens a new native picker, then a default-No
review of the chosen path and every selected device's full fingerprint. A
changed identity blocks the exact set; each job uses the reviewed recipient
guard at the daemon. Queuing is not delivery and the sequence is not atomic.
The source remains a live local path, not an immutable snapshot. Keep it in
place until the jobs finish. The panel exposes each confirmed job ID, an
unconfirmed attempt and any untouched recipients; it never auto-retries a
partial batch. This desktop panel does not send saved groups or larger sets.
Use the matching daemon and check the transfer queue before another attempt.
Native dialogs and multi-device transfers still require target-platform
validation.

In
**One-time clipboard sharing**, the offer action confirms and sends only the
current Clipboard composer text and replaces any previous offer from this device.
Cancel targets the latest receipt created in this window, even after selecting a
different device. A newer offer from another client is unaffected, and text
already retrieved cannot be recalled. Pull retrieves an offer into a literal
preview, with no OS clipboard write. These features require the matching daemon.

### Pairing PNGs

In **Pair**, select a PNG under 4 MiB and at most 1,024 × 1,024 pixels, or
paste the original card text. The QR is decoded locally by the bundled jsQR
decoder; text and QR previews both use the current local daemon's canonical
parser. Imported data never saves a peer. Compare the complete fingerprint
out-of-band and explicitly save on both devices. If the installed WebView
does not provide image decoding, use the card text instead. This is image
import, not live camera scanning.

To exercise a realistic image in the browser smoke, export a matching PNG
and text using `share-pair export --state TEST_STATE --png card.png > card.txt`
from a disposable loopback daemon. From `frontend/` run the production build
then set `PAIR_CARD_PNG` and `PAIR_CARD_TEXT` (absolute paths) for
`tests/run-browser-smoke.sh`. The test decodes the actual PNG and tests UI
gating with a mocked Wails bridge; verify the real bridge and native picker
separately.

### Live pairing QR

Open **Pair**, then **Scan pairing QR with camera**. The camera starts only
after this click and decodes locally with the existing Apache-2.0 jsQR bundle.
A scan only previews the card. Compare the full fingerprint before saving.
Close the scanner when finished; it also stops on a scan, when the pairing
panel closes, or after one minute. If the WebView cannot access a camera,
import a PNG or paste the card. Camera permissions and behavior still need
verification in native Wails builds on macOS, Windows and Linux.

If the embedded WebView cannot decode a PNG, use **Choose pairing QR PNG
(native picker)** or the corresponding private-pairing button. A native
chooser selects one local image, Go checks its type, size and dimensions and
decodes it into bounded pixels, and the existing local QR decoder interprets
the pixels. This requires no browser image decoder, daemon connection to a
remote peer, camera access, additional process or network service. Canceling
the picker never opens a peer connection. A private card remains a draft
until Connect; both paths still require manual fingerprint trust.

The camera remains optional: WebView support and permissions vary, and the
pinned Wails Linux frontend does not expose a media-specific permission
hook. No global camera-permission grant is added by MeDrop; when
camera access fails, use the native PNG picker or paste the printed card
text. Installed picker and camera behavior must still be checked on each
target OS.

On Linux, an optional **Scan pairing QR with native camera** action is
available when a compatible distro-installed ZBar scanner exists at
`/usr/bin/zbarcam` and a local X11/XWayland display is available. It is
not bundled or downloaded by MeDrop; use your OS package manager
to install the scanner if wanted. The action asks for confirmation in a
native dialog, displays the scanner's local preview on the default
`/dev/video0`, and reads at most one bounded QR result in memory.
It uses QR-only raw one-shot mode, suppresses DBus broadcasts, and does
not capture audio. Cancel, leaving the pairing panel, hiding the
application or the one-minute timeout cancels the exact scan; shutdown
also cancels it. The scanner's error output is not forwarded. No shell,
PATH lookup, privilege elevation or WebView permission override is
used. The private path only fills a draft; neither path grants trust.

See the [upstream ZBar implementation](https://github.com/mchehab/zbar/blob/master/zbarcam/zbarcam.c)
for the external tool's options and [LGPL license](https://github.com/mchehab/zbar/blob/master/COPYING).
A compatible local camera, scanner package and native-window behavior
still need physical Linux verification. No scanner is necessary for
PNG/text pairing, and the existing WebView camera path remains available
where supported.

The optional `--share-selection -- /absolute/file /absolute/folder` launch
opens a compact Quick Share draft from explicitly supplied local paths.
It never sends on launch, does not start the daemon, and uses the normal
fingerprint-pinned Send action after review. See [file-manager and keyboard
handoff](integration/README.md) for user-configured Linux, Finder and Explorer
launchers and uninstall steps. Native menu and shortcut behavior should be
verified on each target system.

With a matching daemon, **Receiving and conflict settings** exposes the
default incoming approval setting. Devices inheriting the default use that
policy; explicit per-device overrides may differ. Enabling it holds permitted
trusted requests for inheriting devices before item acceptance. **Incoming transfer requests** loads exact
metadata, including the complete sender fingerprint, content hash, decimal
byte count, receiving folder, conflict policy and preservation choices. A
separate native confirmation reviews the exact ID before approving or
declining it; changed/expired requests fail closed. Approval permits this
item, not trust or confirmed delivery. Replace policy is explicitly flagged.
Turning off default approval is confirmed because pending permitted transfers
from devices inheriting that policy may then continue automatically. The feature does not open,
execute or read incoming payloads.

**Hide inbox record** is available for exact completed-transfer IDs with
verified content digests. It uses a native confirmation showing the item,
sender, size, path and digest, and rechecks the exact record before hiding
it. It never deletes the bytes or completed-transfer receipt and never
uses a filesystem deletion fallback. If the daemon cannot confirm the
dismissal, reload the inbox before retrying.

Open **Archived inbox receipts** to load the separate metadata-only archive.
Review the exact transfer key, full digest, name, sender and byte count.
**Review and restore receipt** shows a default-No native confirmation,
rechecks the same archived metadata and requires the matching daemon's exact
restoration receipt. It returns only the visibility of the record; no saved
file is moved, deleted, read, verified, recreated or overwritten. A restored
receipt may refer to bytes changed or removed elsewhere; Save As and Forward
retain their existing independent checks. Reload before retrying an
unconfirmed restoration. This is not filesystem trash or secure erasure.

**Per-device incoming approval policies** loads the exact current policy
revision, device fingerprint and effective behavior. Inherit follows the
receiving default; Manual requires review; Automatic permits trusted items
without separate approval, subject to existing content permissions. A native
confirmation reviews the old/new mode and effective behavior; a changed
revision or recipient fails closed. The new receipt must confirm the exact
device and selected mode. This does not change trust or receiving folders.

With an eligible managed-inbox item selected, choose a trusted destination
and use **Forward to …**. The native review binds the exact record digest and
complete destination fingerprint, then queues a verified copy without
moving or deleting the original. External receiving folders require a new
explicit file selection. Native forwarding supports files up to 512 MiB
and text/URL/clipboard items up to 1 MiB; the existing native kind is
preserved. A queue receipt does not confirm delivery. If unconfirmed, check
the queue before retrying; no arbitrary-path fallback is used.
