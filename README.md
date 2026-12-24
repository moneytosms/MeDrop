<div align="center">

<img src="site/assets/mark.svg" width="72" height="72" alt="">

# MeDrop

**Anything, anywhere, between your devices.**

A local-first way to share files, text and clipboard content across the
devices you already own. No mandatory account, cloud relay or network provider.

[**Download preview**](https://github.com/moneytosms/MeDrop/releases/tag/v0.1.0-preview.7)
 · [Project site](https://moneytosms.github.io/MeDrop/)
 · [Quick start](docs/USAGE.md)
 · [Specification](SPEC.md)

</div>

![Earlier Devices view with synthetic trusted destinations and unverified Tailscale candidates](site/assets/desktop-preview.webp)

<sub>Earlier source frontend with synthetic device and discovery data. Preview 7
opens on one home screen. This is not a capture of an installed native session.</sub>

## Download the testing preview

**0.1.0-preview.7** includes Android, portable desktop and terminal packages.
Use [release assets](https://github.com/moneytosms/MeDrop/releases/tag/v0.1.0-preview.7) and verify [SHA-256](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.7/SHA256SUMS).
Android is test/debug-signed; desktop packages are not production-signed or
notarized. Physical device and native installation acceptance remain pending.
Preview 7 opens on one home screen. Pair with a matching six-digit code. Your
own devices save automatically; other people are asked to approve. One
Receiving switch controls listening, and desktop sharing is available from
the right-click menu. Release checksums, run links and provenance links will
be filled after publication.

**Android support:** Android 8+ can install and send; Android 11+ is needed
to receive. No explicit overwrite. Use disposable test data. The APK is
debug-signed. Preview 7 uses a CI-generated debug certificate and will not
install over Preview 6. Export important files before uninstalling; an
uninstall deletes app-private identity, trust, queue and inbox.

| Platform | App and tools | Terminal only |
| --- | --- | --- |
| Android 8+ (receive 11+) | [Universal test APK](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.7/MeDrop-0.1.0-preview.7-debug.apk) | Not needed on Android |
| macOS | [ARM64](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.7/device-share-desktop-0.1.0-preview.7-darwin-arm64.zip) · [x64](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.7/device-share-desktop-0.1.0-preview.7-darwin-amd64.zip) | [ARM64](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.7/device-share-0.1.0-preview.7-darwin-arm64.zip) · [x64](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.7/device-share-0.1.0-preview.7-darwin-amd64.zip) |
| Windows | [x64](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.7/device-share-desktop-0.1.0-preview.7-windows-amd64.zip) | [x64](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.7/device-share-0.1.0-preview.7-windows-amd64.zip) · [ARM64](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.7/device-share-0.1.0-preview.7-windows-arm64.zip) |
| Linux | [x64](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.7/device-share-desktop-0.1.0-preview.7-linux-amd64.zip) · [ARM64](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.7/device-share-desktop-0.1.0-preview.7-linux-arm64.zip) | [x64](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.7/device-share-0.1.0-preview.7-linux-amd64.tar.gz) · [ARM64](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.7/device-share-0.1.0-preview.7-linux-arm64.tar.gz) |

**Desktop includes the matching daemon and terminal tools.** Extract the
complete ZIP, keep `bin` beside the GUI, and use the in-app Connection
settings to start sharing explicitly. Windows ARM64 has terminal tools only;
desktop packages are portable ZIPs, not OS installers.
See [installation steps and runtime dependencies](docs/DOWNLOADS.md).

### Install terminal tools with curl (Linux and macOS)

```sh
curl -fL --proto '=https' https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.7/install.sh -o install.sh
```

Review the downloaded script and compare its SHA-256 with the release
checksum before running it:

```sh
sh install.sh
```

The installer selects the supported OS and CPU, verifies the archive and installs
into `~/.local/bin` for your user. It refuses conflicting existing files and
does not edit PATH or start the daemon. Use a fresh absolute directory with
`sh install.sh --bin-dir "$HOME/.local/bin/medrop-preview6"` if needed.
See [installer details](docs/DOWNLOADS.md#terminal-installer).
Windows users can extract the matching terminal ZIP without an installer.

## Built for your own devices

**One engine, several ways to share.** Pick a trusted device in the desktop
or Android app, use a keyboard-first terminal, or queue a file directly from
a script. All native clients use the same transfer engine.

**Direct transfer, not a cloud upload.** Send files, text and links over
reachable LAN or private VPN addresses. Tailscale and WireGuard are optional
routes, not account requirements. Desktop receiving uses Wi-Fi/Ethernet and
Tailscale addresses on its own. Other VPNs, such as WireGuard, need an explicit
listen address. Queued work waits for the peer to become
reachable; there is no central store-and-forward.

**Pair deliberately, then share.** Persistent identities are verified using
full certificate fingerprints on both devices. Discovery can suggest an
address, but cannot establish trust. Receiving permissions, review and
conflict handling are explicit.

**A useful clipboard without a clipboard watcher.** Offer text or supported
rich content and explicitly choose when to accept or copy it. Headless
devices have an inbox. App-owned source delivery is scoped and opt-in;
ambient OS-wide background capture remains unavailable.

**Incremental updates when files change.** The source includes native one-way
CLI sync, preview, block reuse and receiver-granted destinations, alongside
optional SSH/rsync compatibility. Ordinary existing-file sync and advanced
interface parity are not fully qualified; consult the
[implementation map](docs/V1-IMPLEMENTATION-MAP.md).

## Quick start

**Preview 7 home screen**

1. **Turn on receiving.** The first open asks "Receive files here?". Turn it on
   once. Receiving listens on your private Wi-Fi/Ethernet and Tailscale
   addresses and follows network changes. Off means no port is open to other
   devices. This also applies on public Wi-Fi: a private address there is still
   listened on.
2. **Pair.** Select a device under **Nearby**, or choose **Add** → **Scan its
   code**. Both screens show the same 6-digit code. Confirm it matches, then
   choose **Yes, it’s mine** or **Yes, it’s someone else’s**.
   Your own devices save without asking again. Someone else's device asks every
   time.
3. **Send.** Click a device, then **Files**, **Folder** or **Text**. Or start
   with files and click who gets them. Your own devices save by themselves.
   For other people, **Accept** or **Decline** covers the whole transfer.

The desktop app, Android and terminal app (`share tui`) open on this home flow.
The older **Devices**, **Send**, **Pair**, **Inbox** and **Settings** screens
remain under **Settings → Advanced**. See
[USAGE](docs/USAGE.md#2-put-two-devices-on-the-same-private-route).

**Already using Tailscale?** The desktop Nearby list checks each device on your
tailnet once (32 at most) and shows only those that answer as MeDrop. Pairing
one still needs the matching code on both screens. Android cannot enumerate the separate
Tailscale app's peer inventory; use QR, a private IP or a working MagicDNS
address instead. No auto-trust. Android's Tailscale suggestions from a paired
computer are described in [USAGE](docs/USAGE.md#tailscale-on-android).

For servers/headless peers, start the terminal engine with your actual
private address (example only):

```sh
shared --name laptop --listen 192.168.1.20:49821
```

[Complete two-device guide](docs/USAGE.md#2-put-two-devices-on-the-same-private-route)
 · [Terminal commands](docs/USAGE.md#cli-cookbook)
 · [Test checklist](docs/TESTING.md)

## Validation, not marketing

Preview 7 release workflow, Android gate, Core CI and Android CI run links:
to be filled after publication. Release checksums, provenance and APK-bound
proof links: to be filled after publication. Desktop window, right-click menus
and phones were not checked by hand; two real devices were not checked.
The transfer measurements are loopback-only on one Mac, not LAN or VPN speed
claims.

Earlier, Preview 4 resolved the launch/receive crashes. Its [paired release
provenance](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.4/android-preview-provenance.json)
records that earlier artifact, not Preview 7.

**Still open:** physical LAN/VPN and Android/desktop device acceptance;
provenance-safe OS-wide clipboard capture; atomic existing-file sync
compare-and-replace under concurrent writes; full advanced interface parity;
production signing and broader package/security qualification.

- [Testing guide and physical acceptance checklist](docs/TESTING.md)
- [Preview release notes](docs/RELEASE-PREVIEW.md)
- [V1 implementation map](docs/V1-IMPLEMENTATION-MAP.md)
- [Exact earlier candidate evidence](docs/RC-STATUS.md) and [test log](docs/TEST-EVIDENCE.md)
- [Benchmark methods and measured evidence](BENCHMARKS.md)

## Under the hood

Local Go daemon · TLS 1.3 with explicit peer pins · authenticated local IPC ·
SQLite-backed queue metadata · Wails/React desktop · Bubble Tea terminal ·
Kotlin/Compose Android with Go Mobile bindings.

The project targets broad cross-platform coverage, but implementation and
device qualification vary. The [specification](SPEC.md) describes the target,
not a release claim. [Architecture](ARCHITECTURE.md), [design](DESIGN.md),
[scope](docs/SCOPE.md) and [development notes](AGENTS.md) explain how to
contribute and where the boundaries are.

Run `go vet ./...`, `go test ./...` and `./scripts/check.sh` before proposing
core changes. See [testing instructions](docs/TESTING.md#5-developer--repeatable-tests)
for separate desktop/Android builds, real loopback integration, and the
physical matrix.

Keep private networks private. Never publish daemon/control ports, trust an
unverified fingerprint, execute received content, or silently overwrite files.
[Security model and reporting](SECURITY.md) · [License](LICENSE)
