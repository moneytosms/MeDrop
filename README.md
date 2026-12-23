<div align="center">

<img src="site/assets/mark.svg" width="72" height="72" alt="">

# MeDrop

**Anything, anywhere, between your devices.**

A local-first way to share files, text and clipboard content across the
devices you already own. No mandatory account, cloud relay or network provider.

[**Download preview**](https://github.com/moneytosms/MeDrop/releases/tag/v0.1.0-preview.3)
 · [Project site](https://moneytosms.github.io/MeDrop/)
 · [Quick start](docs/USAGE.md)
 · [Specification](SPEC.md)

</div>

![Device-first desktop workspace with synthetic device and transfer fixtures](site/assets/desktop-preview.webp)

<sub>Desktop frontend rendered from the MeDrop-branded source with sample device data.
Not a capture of an installed native desktop session.</sub>

## Download the testing preview

**0.1.0-preview.3** includes Android, portable desktop and terminal packages.
Use [release assets](https://github.com/moneytosms/MeDrop/releases/tag/v0.1.0-preview.3) and verify [SHA-256](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.3/SHA256SUMS).
Android is test/debug-signed; desktop packages are not production-signed or
notarized. Physical device and native installation acceptance remain pending.
This preview uses the MeDrop name and logo. Preview 2 had a confirmed Android
cold-launch crash. Preview 3 includes the launch and engine-start fixes;
[Android API 35 emulator acceptance](https://github.com/moneytosms/MeDrop/actions/runs/51314006122/job/158520186117) passed for the combined fix candidate.
Physical acceptance on the originally affected phone remains pending. Package
identifiers and terminal commands remain unchanged.

**Android preview 3 receive limitation:** the exact published APK launched,
paired and sent text from Android to a host in an [API 35 x86_64 emulator](https://github.com/moneytosms/MeDrop/actions/runs/51327531627/job/158566100327).
Receiving text from the host reproduced a fatal native crash. Physical phones
remain unverified. Use disposable test data only; do not clear existing app
data or uninstall as a workaround.

| Platform | App and tools | Terminal only |
| --- | --- | --- |
| Android 8+ | [Universal test APK](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.3/MeDrop-0.1.0-preview.3-debug.apk) | Not needed on Android |
| macOS | [ARM64](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.3/device-share-desktop-0.1.0-preview.3-darwin-arm64.zip) · [x64](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.3/device-share-desktop-0.1.0-preview.3-darwin-amd64.zip) | [ARM64](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.3/device-share-0.1.0-preview.3-darwin-arm64.zip) · [x64](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.3/device-share-0.1.0-preview.3-darwin-amd64.zip) |
| Windows | [x64](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.3/device-share-desktop-0.1.0-preview.3-windows-amd64.zip) | [x64](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.3/device-share-0.1.0-preview.3-windows-amd64.zip) · [ARM64](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.3/device-share-0.1.0-preview.3-windows-arm64.zip) |
| Linux | [x64](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.3/device-share-desktop-0.1.0-preview.3-linux-amd64.zip) · [ARM64](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.3/device-share-desktop-0.1.0-preview.3-linux-arm64.zip) | [x64](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.3/device-share-0.1.0-preview.3-linux-amd64.tar.gz) · [ARM64](https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.3/device-share-0.1.0-preview.3-linux-arm64.tar.gz) |

**Desktop includes the matching daemon and terminal tools.** Extract the ZIP,
then start its bundled `bin/shared` explicitly before opening the desktop app. Windows ARM64
has terminal tools only. Desktop packages are portable ZIPs, not OS installers.
See [installation steps and runtime dependencies](docs/DOWNLOADS.md).

### Install terminal tools with curl (Linux and macOS)

```sh
curl -fL --proto '=https' https://github.com/moneytosms/MeDrop/releases/download/v0.1.0-preview.3/install.sh -o install.sh
```

Review the downloaded script and compare its SHA-256 with the release
checksum before running it:

```sh
sh install.sh
```

The installer selects the supported OS and CPU, verifies the archive and installs
into `~/.local/bin` for your user. It refuses conflicting existing files and
does not edit PATH or start the daemon. Use a fresh absolute directory with
`sh install.sh --bin-dir "$HOME/.local/bin/medrop-preview3"` if needed.
See [installer details](docs/DOWNLOADS.md#terminal-installer).
Windows users can extract the matching terminal ZIP without an installer.

## Built for your own devices

**One engine, several ways to share.** Pick a trusted device in the desktop
or Android app, use a keyboard-first terminal, or queue a file directly from
a script. All native clients use the same transfer engine.

**Direct transfer, not a cloud upload.** Send files, text and links over
reachable LAN or private VPN addresses. Tailscale and WireGuard are optional
routes, not account requirements. Queued work waits for the peer to become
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

Start two engines on devices you control. Android uses the preview APK.
On your computer, install or extract the matching terminal package first.
With the terminal tools on your PATH:

```sh
STATE="$HOME/.local/state/device-share-preview"
shared --state "$STATE" --name laptop --listen 127.0.0.1:47101
```

Keep the terminal tools and desktop app on the same release. If you extracted
a portable archive, run the binaries from its `bin` directory instead.
The [usage guide](docs/USAGE.md) includes build-from-source and Windows commands.

Loopback is a local-only smoke-test default. For real device transfers stop
the local listener and select each device's actual private LAN or VPN address
explicitly instead. The same state directory is used by the daemon and CLI;
on Windows use executable suffixes and your own state path.

In another terminal with the same `STATE`, run `share --state "$STATE" status`.
On Android, open **Connection settings**, set its own private listen address,
then **Start sharing**. Compare and trust the full fingerprints **both ways**.
Choose a trusted destination, select files or text, then explicitly queue.
See the [complete two-device walkthrough](docs/USAGE.md#2-put-two-devices-on-the-same-private-route)
before enabling discovery, approval policy, clipboard or anything else.

## Validation, not marketing

The integrated UI product revision
[`85e7fa6`](https://github.com/moneytosms/MeDrop/commit/85e7fa69023e29c56dda122b0fd31174d603cc4e)
passed [all six Core jobs](https://github.com/moneytosms/MeDrop/actions/runs/51251674483)
and [Android debug APK checks](https://github.com/moneytosms/MeDrop/actions/runs/51251674450).
The exact-source host `./scripts/check.sh` also passed on Dec 23, 2026,
with the local clipboard-writer success fixture explicitly skipped because
a private AF_UNIX socket was unavailable. The tests include shared-engine, portable desktop, Chromium, Android host
fixtures and APK validation; these are not proof of physical phone or
installed native desktop operation. The published release identifies its
own actual source and artifact checksum.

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
