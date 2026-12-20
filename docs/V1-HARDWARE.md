# V1 hardware acceptance runbook

Use only devices and private networks you control. Use separate disposable state
and synthetic files, not production folders, clipboard contents, or credentials.
Nothing below authorizes opening a public listener, changing a host firewall,
or uploading logs that contain tokens, peer addresses or certificate keys.

## Evidence tags

- **Cloud verified:** a local workflow actually ran. The build and route are stated.
- **Build only:** the artifact built, but the native app or service did not run.
- **Hardware pending:** no pass until executed on the named OS/device/network.
- **Code open:** the requested behavior is missing or incomplete. A passing test
  of adjacent behavior does not close the item.
- **Blocked:** record the actual blocker and whether code or access is needed.

For each run save date, source revision or archive SHA-256, binary SHA-256,
OS/architecture, storage type, peer link and configuration (redacted), steps,
result, hashes on both ends, and relevant timing/error excerpts. Keep separate
results for each real platform and route. See [requirements](REQUIREMENTS.md),
[scope](SCOPE.md) and [cloud evidence](TEST-EVIDENCE.md).

## Baseline and fixtures

Build and run from one immutable revision:

```sh
go build -buildvcs=false -o ./share ./cmd/share
go build -buildvcs=false -o ./shared ./cmd/shared
python3 tests/smoke.py --cli ./share --daemon ./shared --native-sync
python3 tests/smoke.py --cli ./share --daemon ./shared --native-sync --ipv6
```

These are **loopback** checks. For the hardware run use a synthetic UTF-8 note,
a fixture tree containing nested and Unicode names, a file above 256 MiB,
and separate sync trees. Generate the large file with
`python3 -c 'import os; f=open("fixture.bin","wb"); [f.write(os.urandom(1048576)) for _ in range(300)]; f.close()'`.
Hash files independently with `sha256sum`, macOS `shasum -a 256`, or PowerShell
`Get-FileHash -Algorithm SHA256`. Use a separate copy for destructive test steps.

## Two-peer workflow: repeat per route

1. On both peers, choose a fresh writable `STATE` and the actual private
   address for that route. Run `./shared --state "$STATE" --name LABEL --listen PRIVATE_IP:47101`.
   Bracket an IPv6 address in an endpoint. Keep that process visible in its
   own terminal. In another terminal, run `./share --state "$STATE" status`.
2. Confirm a discovered peer is only a candidate; pair both directions with
   `./share --state "$STATE" pair OTHER OTHER_IP:47101 VERIFIED_FINGERPRINT`
   using fingerprints read from the **other console**, not the discovery ad.
   Attempt normal sending before pairing and after revocation; no payload
   should arrive. Confirm working pairing after daemon restart without silently
   trusting a replacement identity.
3. From A, run `./share --state "$STATE" send OTHER ./fixture.bin` and send the
   synthetic tree. From B, send the note using `text OTHER "fixture"`. Check
   `queue` and `inbox` in the associated state and hash the actual inbox files.
   Re-send the same filename: unrelated or existing files must not be replaced.
4. Pause one queued job using `queue pause ID`, restart the sending daemon
   with the same state, verify it remains paused, then use `queue resume ID`.
   Separately disconnect the peer network during a large transfer, reconnect,
   and verify completion and identical hashes. A final hash proves completeness;
   to claim byte-resume also record partial size and observed resumed bytes.
   Repeat with receiver unavailable at enqueue and test cancel separately.
5. Receiver:
   `./share --state "$STATE" sync-grants add project OTHER ./destination`.
   Sender:
   `./share --state "$STATE" sync --dry-run --peer OTHER --grant project ./source`.
   Hash the destination before and after the dry run; it must not change.
   Apply without `--dry-run`, insert one byte near the front of a source file,
   and reapply. Verify final hashes, actual changed bytes if measured, and a
   destination-only sentinel retained. Revoke using `sync-grants revoke project`;
   subsequent sync must not write. Repeat watch pause/restart/resume only against
   disposable destinations.
6. Run the matrix below. Keep local discovery disabled in the manually paired
   lanes and disconnect WAN when practical. For mDNS use only the intended
   interface; do not expect multicast to cross routed links. WireGuard
   connectivity does not itself grant trust.

| Physical route | Required workflow | Initial status |
|---|---|---|
| Wired and Wi-Fi LAN, IPv4 | Steps 1–5 without WAN; optional same-link discovery separately | Hardware pending |
| IPv6 LAN | Manual IPv6 transfer, scoped link-local discovery where available, link loss and recovery | Hardware pending; loopback verified |
| WireGuard or other owned routed private VPN | Explicit endpoint without discovery service; route loss, fallback and known-peer verification | Hardware pending |
| Private browser HTTPS | Trusted cert, download hash, one successful upload, expired link and rejected second upload | Hardware pending; local Chromium upload verified |

## Native runtime and distribution

| Target | Operator workflow and pass evidence | Initial status |
|---|---|---|
| Linux x64/ARM64, macOS Intel/ARM64, Windows x64/ARM64, WSL | Install on a clean user account, start/stop a real daemon, restart/rejoin an offline queue, run CLI/TUI file picker and terminal-width tests, check that uninstall does not erase inbox unexpectedly. Record native shell, package and service manager. | Hardware pending; see evidence for build coverage |
| Native desktop | Open installed GUI; keyboard-only peer/select/send, pointer drag-and-drop, queue pause/resume/discard, explicit clipboard paste/copy with synthetic text; record focus and actual transfer hashes. Test tray/global shortcuts/file manager only for implemented OS paths. | Hardware pending; mocked browser UI and live Go bridge are separate evidence |
| Android | Install on a device you control. Open the app and start the service from foreground. Pair with desktop manually. Send text and a synthetic document from Android share sheet, send a multi-file selection, receive and export via the system picker, and verify hashes. Repeat permission denial, cancel, process restart and Android 15 service timeout without forcing hidden permissions. Test 16 KiB device separately where available. | Build only: debug APK signature and alignment verified; no phone/runtime pass |
| Release signing and install | Verify with platform signature tools after maintainers sign; fresh user install/update/uninstall and offline first start; retain installer hash and signer identity. Do not substitute debug signature or unsigned artifact. | Pending maintainer signing and native verification |

## Benchmark and source gaps

On repeatable runs, record fixture seed/hash and size, route type, app and
hardware details, and distinguish first-to-visible latency from transfer time.
Collect at least five comparable runs and report median plus range; report
MiB/s as verified payload MiB / elapsed seconds, and report link/wire bytes
separately if measured. Measure empty inbox latency, small-file tree, large
file, one-byte shifted delta, and unplug/resume. Report peak RSS/CPU and any
unavailable measurement. Never combine loopback and physical-network numbers
or use total bytes of a delta-expanded tree as wire throughput. See
[BENCHMARKS.md](../BENCHMARKS.md) for the cloud benchmark commands.

Currently the focused desktop forwarder sends text to the remote inbox; true
automatic clipboard replacement, rich formats, full background handling,
global palette and OS file-manager reach remain open. Tray launchers are written
but must pass each native run above. One-time pairing and native camera
QR scanning, and full queue/configuration/permission parity are **code open** or
partial, not merely missing hardware checks. QR rendering/preview is not camera
scanning, default private TLS is not a relay backend, and QUIC is a benchmark
candidate, not a required second production transport. See [scope](SCOPE.md)
for the rest of the engineering gaps. No unchecked row counts as a pass.

## Device picker and sharing flow

On a native desktop window and at least one Android phone, use an empty device
book, then add two independently verified peers, with one deliberately offline.

- [ ] The first screen gives device selection priority. Empty state explains
  how to pair without making the app appear broken.
- [ ] A long device name, large text, and a narrow window do not hide
  the selected device or send controls. Use keyboard, screen reader and touch
  where supported. “Trusted” does not imply “online.”
- [ ] Select peer A, prepare a real file, change selection to B, and confirm
  the final recipient is unambiguous. Refresh the list with a draft active:
  the app cannot silently retarget it.
- [ ] Confirm file selection, text sharing, queued delivery, and inbox viewing.
  Test disconnected and revoked peers. An unavailable recipient must not be
  shown as a completed delivery.
- [ ] With the app backgrounded, use the Android share sheet to prefill a test
  file without selecting a recipient implicitly. Even if a previous send
  used a device, a new external share must ask for an explicit recipient.
  Return to the app, choose a device, deliver, and verify exact bytes independently.
- [ ] Complete the same device-first flow in a narrow terminal and exercise an
  explicit browser upload and download from a different device; these are
  separate checks from the native desktop and Android flows.

### Android QR image import

1. Export a synthetic card as PNG from a test peer. Open **Pair a device** and
   **Choose QR image**, then select it through Android Files. Verify the label,
   address, and full fingerprint match the terminal export. Confirm the peer is
   not trusted and no peer connection is attempted by previewing the card.
2. Choose **Use these details**. Verify trust is disabled before full fingerprint
   confirmation. Compare the fingerprint independently and then explicitly
   trust the peer. Verify only this peer becomes trusted.
3. Start another selection and cancel, return an unrelated PNG, and return a
   result after rotating or leaving the pairing panel. Ensure no old preview or
   approval returns. Verify manual card text still works.


### Android and desktop one-time clipboard

Use two explicitly paired test devices. Put a synthetic sentinel in the
recipient OS clipboard, and type a different multiline Unicode string
containing literal markup in the sender's composer.

1. Create a one-time offer from Android for the desktop. Before copying,
   verify pulling on the desktop displays the text literally, leaves the
   OS clipboard unchanged, and does not create a new Inbox item. Click
   **Copy offered text** and verify the pasted value is exact. Pull again
   and verify no text is returned.
2. Reverse directions. On Android, pull in the foreground, verify the
   sentinel is unchanged, then **Copy full text** and verify exact text.
   Try replacing the destination or backgrounding the activity before
   copying; the old preview should disappear.
3. Disable Clipboard receive permission for the sender and retry. Restore
   permission and try an exact cancellation and an expired offer. Neither
   should deliver subsequent pulls. Do not use real clipboard contents.

### Private browser download QR

On a test sender, start an explicit private HTTPS share with `--qr PATH.png`
and a certificate already trusted by the recipient and valid for the sender
IP. Scan using another device you control. It should show only the intended
file's name and size, with a Download button and no upload capability. Compare
the downloaded SHA-256 with the sender's. Stop the sender; the QR should no
longer work. Delete the local PNG and avoid storing it in a shared folder: it
contains the bearer link. Repeat over an owned VPN if available.

For one-use download acceptance, add `--download-limit 1`. Open the receive
page from two controlled devices, then start one full download. Verify its
hash. The other device should see **Download unavailable** and no Download
button on refresh. In a fresh session interrupt a large transfer and verify
a second full attempt needs a new link. The default uncapped mode should
still support byte ranges.
