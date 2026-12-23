<div align="center">

# MeDrop

**Anything, anywhere, between your devices.**

A local-first way to share files, text and clipboard content across the
devices you already own. No mandatory account, cloud relay or network provider.

[**Download Android preview**](https://github.com/moneytosms/MeDrop/releases/tag/v0.1.0-preview.1)
 · [Project site](https://moneytosms.github.io/MeDrop/)
 · [Quick start](docs/USAGE.md)
 · [Specification](SPEC.md)

</div>

![Device-first desktop workspace with synthetic device and transfer fixtures](site/assets/desktop-preview.webp)

<sub>Desktop frontend preview rendered from the actual app with sample device
data. Not a capture of an installed native desktop session.</sub>

## Try the first Android preview

**v0.1.0-preview.1** is a testing pre-release for Android 8.0 and newer.
Download `MeDrop-0.1.0-preview.1-debug.apk` and compare its SHA-256 against
`SHA256SUMS` from the [release assets](https://github.com/moneytosms/MeDrop/releases/tag/v0.1.0-preview.1).
The preview is debug/test-signed, not a production-signed Play Store release.
Use replaceable files on private networks. A future signing identity may
require reinstalling; export data before uninstalling, and re-pair afterward.

Other interfaces are available from source; do not assume a signed desktop
installer is included.

| Interface | Start here |
| --- | --- |
| Android | [Install, pair and share](docs/USAGE.md#1-get-the-preview) |
| Desktop | [Native Wails build](apps/desktop/README.md) |
| Terminal / CLI | [Build the core and command reference](docs/CLI-REFERENCE.md) |
| Headless server | [Run the shared engine](docs/USAGE.md#2-put-two-devices-on-the-same-private-route) |
| Browser | [Temporary scoped links](docs/USAGE.md#7-temporary-browser-links) |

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

Start two engines on devices you control. Android installs from the preview
APK; build the matching computer peer from the source tag using Go 1.25+:

```sh
git clone https://github.com/moneytosms/MeDrop.git
cd MeDrop
git checkout v0.1.0-preview.1
go build -buildvcs=false -o share ./cmd/share
go build -buildvcs=false -o shared ./cmd/shared

STATE="$HOME/.local/state/device-share-preview"
./shared --state "$STATE" --name laptop --listen 127.0.0.1:47101
```

Loopback is a local-only smoke-test default. For real device transfers stop
the local listener and select each device's actual private LAN or VPN address
explicitly instead. The same state directory is used by the daemon and CLI;
on Windows use executable suffixes and your own state path.

In another terminal with the same `STATE`, run `./share --state "$STATE" status`.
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
