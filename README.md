# Device sharing

A local-first utility for sending files and text between your own devices.
MeDrop is a working name only. There is no sign-in, hosted relay, or Tailscale
requirement. Two machines that can reach each other by IP can share after
pairing; WireGuard and other VPNs supply a route, not identity or permission.

## Get oriented

- [Product brief](SPEC.md) describes the intended product, not release status.
- [Architecture](ARCHITECTURE.md) explains the shared engine and trust boundaries.
- [Sixth candidate validation](docs/RC-STATUS.md) records exact source and tests; [V1 implementation map](docs/V1-IMPLEMENTATION-MAP.md) separates remaining engineering from device acceptance.
- [Security](SECURITY.md) covers where not to expose the service.
- [Benchmark protocol](BENCHMARKS.md) and [reference tools](docs/REFERENCES.md).
- Run local checks with `./scripts/check.sh`. See the [evidence log](docs/TEST-EVIDENCE.md) for actually
  exercised workflows; do not infer support from a CI definition.

## Build and run the core

Requires Go 1.25 or later. The examples assume a Unix terminal; use the
corresponding executable suffix and paths on Windows.

```sh
go build -buildvcs=false -o ./share ./cmd/share
go build -buildvcs=false -o ./shared ./cmd/shared
STATE="$HOME/.local/state/device-share"
./shared --state "$STATE" --name "$(hostname)" --listen 127.0.0.1:47101
```

Loopback is a safe smoke-test default. On two devices select the intended LAN
or VPN IP on each machine instead of binding broadly. The status action shows
the peer's listening address and full identity fingerprint.

To use the Linux systemd user service, install the two binaries under
`~/.local/bin` and copy `packaging/linux/device-share.service` to
`~/.config/systemd/user`. Review the bind address, then run
`systemctl --user daemon-reload` and
`systemctl --user enable --now device-share`. Disable with
`systemctl --user disable --now device-share`; removing the binaries or service
does not erase your inbox or identity. The sample does not configure the OS
clipboard or open a firewall port. On macOS, adapt the [LaunchAgent sample](packaging/macos/dev.deviceshare.daemon.plist) with your actual paths and install it manually under `~/Library/LaunchAgents/dev.deviceshare.daemon.plist`. Validate with `plutil -lint`; load using `launchctl bootstrap gui/$(id -u) PATH_TO_PLIST` and remove using `launchctl bootout gui/$(id -u)/dev.deviceshare.daemon`. The example was parsed as a property list; its native launch lifecycle was not tested here.

## Core workflow

Start the daemon as an ordinary user on each machine. Compare each instance’s
identity fingerprint over a separate trusted channel and pair **both** peers
before sending. A known name does not prove identity.

Invoke `./share` from the checkout or put the binary on PATH. The CLI uses the matching daemon state directory (default or explicit). Example
commands, after the daemon is running:

```sh
share --state "$STATE" status
share --state "$STATE" pair other-device 192.168.1.20:47101 VERIFIED_FINGERPRINT
share --state "$STATE" send other-device ./report.pdf
share --state "$STATE" text other-device "Build finished"
share --state "$STATE" peers
share --state "$STATE" queue
share --state "$STATE" inbox
```

Optional LAN discovery is separate; it is not proof of identity:

```sh
go build -buildvcs=false -o share-lan ./cmd/share-lan
./share-lan announce --interface IFACE --address PRIVATE_IP:PORT --name LABEL
./share discover
```

Only advertise a privately reachable listener on the intended interface.
Confirm full fingerprints before trusting any candidate. Multicast may not
work across subnets and is not required over WireGuard or routed networks.

Use a reachable VPN address the same way. Public exposure and automatic
router configuration are not required. Do not bind to an untrusted network
without reviewing the conditions in SECURITY.md.

## Optional tools

- Native peer sync accepts repeatable `--exclude GLOB` patterns, for example
  `share sync --peer laptop --grant documents --exclude '*.tmp' ./work`.
  Exclusions skip matching files or subdirectories without removing
  existing data at the receiver.
- Directory sends skip dot-prefixed descendants by default.
  Pass `share send --include-hidden PEER DIRECTORY` to include them;
  symlinks remain unsupported. Explicitly selected individual dotfiles
  do not need the option.
- `share tui` opens the terminal UI. Use uppercase `P` for independently
  verified manual pairing and uppercase `T` to manage incoming permissions
  or remove trust. Pairing both ways is required; the terminal starts a new
  peer with all incoming permissions off. `share devices` lists paired devices.
- `share peer-book` lists favorites and groups; use `peer-book favorite PEER`
  or `peer-book set-group GROUP PEER...` to organize paired destinations.
  Managing the book does not grant trust or transmit anything.
  `share send-group --yes GROUP FILE...` explicitly queues one pinned
  transfer per current group member. Results report each accepted job;
  a partial failure is not rolled back, so inspect the queue before retrying.
- `share inbox read TRANSFER_KEY` writes received text as-is; use `share --json inbox read TRANSFER_KEY`
  for a structured response. Find the key with `share --json inbox`.
- `share inbox save TRANSFER_KEY DESTINATION` saves a byte-verified copy to
  a new local file. It refuses existing names and symlinked parent paths.
  Use a real existing directory on a filesystem that supports hard links;
  the original inbox item stays in place.
- `share --json queue` can include a live `progress` object for an
  actively sending job. Streamed bytes and time remaining are estimates,
  including tentative position after resume; they do not prove delivery.
  The estimate disappears during preparation, a stall or receipt verification.
  Only a verified receiver response marks the job complete.
- Use `share queue pause ID` to hold a transfer across daemon restarts and
  `share queue resume ID` to put it back on the queue. If it was actively
  streaming, wait for the current connection to stop before resuming.
  `share queue expire ID 24h` sets a dispatch deadline on a queued or paused
  transfer (1 second to 30 days); `share queue expire ID never` clears the
  deadline while it is still waiting. This never interrupts an active transfer.
  Expired jobs are not retried and their originals are not removed.
- `share clip push PEER` reads clipboard text only where a supported
  OS clipboard command is available; on headless hosts use `share text PEER -`
  to read UTF-8 text from standard input.
- `share clip offer PEER -` creates an explicit one-time offer from UTF-8
  text on stdin (64 KiB maximum). On that paired peer, use
  `share clip pull OFFERING_PEER` to read it as JSON. The source stores one
  offer in process memory, expires it after 60 seconds, and never reads the
  OS clipboard for this path. The receiver controls incoming clipboard
  permission. Consumption doesn't automatically write either OS clipboard.
  To withdraw an offer before consumption, use `share clip cancel OFFER_ID`
  with the receipt from `clip offer`. A stale receipt cannot cancel a newer
  offer. This never recalls text already pulled by the recipient.
- `share sync --dry-run ./source ./destination` previews local one-way updates;
  run without `--dry-run` to apply. The native local sync path does not delete
  destination-only files. For remote interoperability, `share scp` and
  `share rsync` use installed tools with separate SSH setup and permissions.
- For native remote sync, the receiver explicitly grants a named directory
  to a paired sender: `share sync-grants add project sender ./destination`.
  On the sender, preview with
  `share sync --dry-run --peer receiver --grant project ./source`.
  Omit `--dry-run` to apply. The receiver chooses the root, changed files use
  verified block deltas where possible, and unrelated files are not deleted.
  Use `--ignore-file /path/outside/source` for bounded plain exclusion
  patterns, optionally with repeatable `--exclude`. The ignore file is
  read on the sender only and must not be inside the synced tree; the
  receiving peer independently denies hidden paths in remote sync.
- `share share FILE` starts a short-lived loopback-only download. This is
  explicitly plaintext HTTP, not an encrypted peer transfer. Remote browser
  sharing needs a specific private address, a TLS certificate trusted by the
  recipient, and the PEM private key:
  `share share --listen 192.168.1.20:8443 --cert cert.pem --key key.pem FILE`.
  Optionally pass `--upload-dir EXISTING_DIRECTORY` to receive token-gated
  uploads (64 MiB maximum). Append `?view=1` to a direct download link to
  show an explicit receive screen (name, size, and download button). Add
  `--qr PATH.png` before the file to save a QR for that HTTPS receive
  screen, without overwriting an existing PNG. The QR is download-only
  even when uploads are enabled. Use a private address reachable by the
  recipient and a certificate valid for that IP. Loopback is usable only
  on this device. Anyone holding the applicable link or QR can use it until
  the session expires. Don't publish either or bypass certificate warnings;
  delete the local PNG when you're done. The output folder must support
  hard links so the app can publish the complete image without overwriting.
  Set `--download-limit 1` for a one-use HTTPS link or another positive
  number for multiple attempts. The link opens a receive screen first.
  Previewing it never consumes an attempt; starting a full download does,
  even if it is interrupted. Limited downloads don't support resuming via
  byte ranges. Without the option (or with `0`), range support is unchanged.
  The separate upload allowance is unaffected.

## Scope and release status

A source ZIP is not a signed installer or a full V1 release. UI source,
cross-compilation, and test doubles do not establish on-device integration.
The [scope matrix](docs/SCOPE.md) separates implemented pieces from the full brief. Review the evidence log
before relying on a particular install, platform, or feature.

[V1 validation checklist](docs/REQUIREMENTS.md) distinguishes runtime verification from build-only evidence.

### Pairing cards and optional mesh discovery

```sh
go build -o share-pair ./cmd/share-pair
./share-pair export --state "$STATE" --png pair.png
./share-pair inspect < scanned-card.txt
./share-lan tailscale --peer-port 49821
```

A card is a QR and text representation of the device's address and full
certificate fingerprint. Inspection is read-only. Android and desktop can
preview PNG images or pasted card text. Independently verify the fingerprint
and approve pairing on **both** devices. A QR preview does not grant trust;
live camera scanning is not implemented. The Tailscale command is optional and only asks the local CLI for
address hints. It doesn't contact candidates or require provider access for
ordinary pairing. Use configured IPs or hostnames for generic VPNs.

Use `share watch add PEER GRANT ROOT [INTERVAL_SECONDS]` to opt into a
persisted one-way job with a receiver-created grant. You can pause, resume,
list or remove it. Sync is atomic per file, not a whole-directory transaction,
and does not delete destination-only files.

`share send PEER - report.bin` stages binary stdin in daemon-owned private
storage before it returns a queued job. The stdin route has a 512 MiB per-file
and 1 GiB shared spool limit; use normal file-path sending for larger files.
A spool is removed after durable completion; terminal jobs can be discarded
explicitly with `share queue discard ID` without affecting received files.
