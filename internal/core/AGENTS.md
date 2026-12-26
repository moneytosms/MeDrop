# Core transfer engine

This package owns the native daemon, control API, authenticated peer transport, durable queue and receiving inbox. All native clients use this package indirectly via the same daemon. No subprocess is launched from peer input.

- Network listeners bind to loopback unless the operator chooses a different peer listen address. `--listen auto` (the `share daemon start` default) binds nothing until Receiving is on (`Config.Listening`, `POST /v1/listening`, `listening.go`). Then it keeps one TLS listener per private IPv4 address on Wi-Fi/Ethernet and per Tailscale address in 100.64.0.0/10, re-checked every 3 seconds. Other VPN tunnels, public, IPv6 and virtual addresses are never used. On Android the host supplies the networks (`SetMobileNetworks`, `mobile_networks.go`), filtered the same way. The control API is loopback-only with a local token and exact Host/no-Origin checks.
- Before pairing, an unpaired device reaches only `/peer/v1/pair/{about,start,reveal,finish}` (`servePeer`, `receivePairing`); everything else answers "not paired". `about` needs Receiving on and allows one request per second per identity. Pairing is a 6-digit code from both certificates and a commit-reveal of two nonces; both people must confirm. Three incoming requests that nobody answered within 10 minutes block new ones until someone starts pairing here.
- Nearby (`home.go`, `scan.go`) is display-only. The visible desktop, Android and terminal home screens run it. `GET /v1/home?background=1` skips the refresh and contacts no other device. The scan runs even when announcements arrive, only while `GET /v1/home` is being polled: once a minute when none arrive, or every five minutes when some do. A local network change scans at once. It makes TCP connections to port 49821 on up to 254 hosts on each of at most 3 private local networks; a wider network is narrowed to its /24 (`discovery.IPv4ScanHosts`). Each online Tailscale-listed device gets one check (32 at most); offline Tailscale devices appear in `tailnet[]` (up to 64, online first then by name) and are never dialed. `about` requests use a throwaway certificate; their answers are hints, never trust.
- Device names, labels, and pictures (`profile.go`, `pictures.go`): `POST /v1/self/name` overrides this device's display name (max 63 bytes after `discovery.DisplayLabel`, persisted in `Config.SelfName`, re-announced on `autoListener`). Authenticated paired routes `GET /peer/v1/profile` and `GET /peer/v1/profile/picture` exchange `{name, device, os, picture}` and re-encoded JPEGs; pictures and their versions go only to devices marked as mine while picture sharing is on (`POST /v1/self/picture-sharing`). Profiles are fetched when a paired device becomes ready and at most every 15 seconds while someone watches home, so a new name or picture shows up on its own; a `404` from an older peer is suppressed for 5 minutes. Local and foreign images (JPEG/PNG, max 8 MB, max 8000x8000 and 40 MP checked via `image.DecodeConfig` before decoding, decoded one at a time) are scaled to long side <= 1024 and re-encoded as JPEG under 400 KB under `pictures/` (mode `0600`, temp + rename), versioned by the first 16 hex chars of the stored JPEG's SHA-256. Received rows in `GET /v1/home` omit file entries missing on disk (cached `os.Lstat` for 2s outside `d.mu`, never setting `Dismissed`); `POST /v1/inbox/clear` marks all rows dismissed in one transaction.
- Device trust is explicit bilateral pinning of the full certificate SHA-256 fingerprint. Peer discovery is an endpoint hint, never authority. Rotation requires explicit revocation and pairing.
- A send is queued for the fingerprint chosen at enqueue, not merely the peer display name. Resume offsets survive restart and are scoped to sender identity, job/index and fixed manifest metadata. No destination is published until the whole-file digest matches.
- Files of 16 MiB and up are hashed while they are sent (`tail_digest.go`). The request carries `X-Digest: tail` instead of `X-SHA256`, and the raw 32-byte SHA-256 of the whole file follows the content. The receiver publishes nothing until it matches. An older receiver that rejects the HEAD with 400 makes the sender hash that job's files first.
- A transfer from someone other than your own devices needs one approval (`incoming_approval.go`). The grant admits only the file count and bytes the person was shown, and expires an hour after its last admitted file. Within one job the first file goes alone, then up to three more run at once (`sendStreams`).
- Incoming paths stay under the private state root. Files are published through a no-replace hard link. Changing filesystem semantics or destination handling needs new fail-closed tests.
- Keep private state local; owner-only mode on POSIX is not a Windows ACL policy. The code does not include unattended remote filesystem browse, read, delete, execution, or public discovery.
- Completed inbox receipts are append-only; hiding or restoring one changes only
  visibility. The receipt index preserves first-position key/path conflicts,
  including legacy duplicates and hidden records. Receive appends a single
  SQLite row using the existing FULL-durability transaction after a verified
  publication, and updates its cache only after commit. Under the daemon lock,
  any persisted mutation not immediately followed by a full snapshot save must invalidate
  `receiptStoreReady` so the next receipt persists pending state through the
  full snapshot. Do not skip durability or acknowledgement checks to batch files.

Run `go test -race -timeout 45s ./internal/core`. Tests run paired daemons on loopback, validate queue persistence/fallback, and simulate interrupted receipt before resuming with a reconstructed receiver.

## Native synchronization

- `POST /v1/sync/grants` takes `name`, paired `peer` alias, and a receiver-local absolute `root`. `GET` lists grants, `DELETE /v1/sync/grants/<name>` revokes one. Revoking a peer revokes its grants. Grants are pinned to the verified peer fingerprint and never printed to remote clients.
- `POST /v1/sync` takes `peer`, `grant`, `source` and `dry_run`. A dry run plans without writes and estimates changed bytes, not delta traffic. An actual sync reports transmitted literal file bytes, excluding signatures, framing and TLS. No destination deletes or credential synchronization. Dotfiles and symlinks are not copied.
- Each file is staged, digest-verified, and compared again to the previewed old digest before atomic publication. A local filesystem writer independent of the daemon is not locked by that comparison. Sync batches are not transactions: already committed files remain when a later file fails. Retry skips identical files. Hidden random staging files can remain after a power loss; remove only verified stale `.device-share-*` artifacts while daemon is stopped.

## Outgoing queue scheduling

- The general outgoing lane chooses the first ready queued entry (including
  the existing explicit priority order). A fixed auxiliary lane may deliver
  one bounded single-file text, URL, or clipboard message up to 64 KiB while
  the general lane is busy. A normal file transfer never occupies the
  auxiliary lane, even if its payload is small.
- Both lanes reserve jobs under the same daemon lock, and never overlap
  native queue transfers to the same pinned identity. A paused or cancelled
  job keeps its active reservation until its worker actually stops. The
  auxiliary lane may therefore bypass earlier bulk work to a distinct
  identity, not bulk work that occupies its own recipient. Existing
  one-time clipboard offers/pulls remain separate from the native queue.
- Local queue GET reports independent in-memory progress snapshots per
  actively sending job. Completion, retry, pause, cancellation, expiry and
  restart use the existing durable queue semantics. Shutdown waits for both
  worker loops before releasing daemon state. No independent-network
  latency or throughput targets are implied by the concurrency limit.

## Network-change retry hints

- Sample only local interface/address membership every 30 seconds; no network probes, trust changes, listening changes, payload sends or discovery from the observer. Two identical observations establish startup baseline or confirm a change; only newly present non-loopback unicast membership can generate a wake. Incomplete/oversized reads fail closed.
- At most one wake per two minutes and up to eight already-queued, still-paired, nonexpired transfers per wake. Only a volatile classification of the preceding attempt as concrete OS TCP dial failures on every attempted route is eligible. Leave attempts, errors, permissions and destinations unchanged, saving only earlier retry time. Never accelerate TLS, policy, source, HTTP, paused, terminal or exhausted states. Restart retains ordinary persistent backoff; classify again on the next dispatch. Real VPN and platform interface transitions require separate validation.

## Reviewed group and selected-peer dispatch

- Optional `group_review` on the existing native file send requires all exact reviewed peer pins and, for named groups, exact stored group membership. Ad hoc selection requires at least two distinct pins and creates no group. Recheck under the daemon lock before any queue mutation, after walking reviewed sources. Legacy callers remain compatible.
- Group edits may use exact `expected_group` and `expected_members` preconditions. An alias rebound to another identity or changed group fails closed; review never grants trust.
- The shared client checks every exact selection and stops fanout on the first unconfirmed enqueue; each recipient has an independent durable queue receipt. This is not atomic batch delivery or immutable source snapshot. No unchecked fallback or automatic retry of an ambiguous response.

Queue workers wait on a shared generation broadcast under the queue lock and
a timer for the next relevant retry or expiry. Signal only after a durable
queue mutation or active reservation change. Do not use a single-consumer
notification channel; both lanes must re-evaluate eligibility. Idle lanes
without deadlines block until a mutation or shutdown; an overdue expiry
persistence failure has a bounded retry rather than spinning.

Shared Tailscale suggestions are opt-in per exact paired certificate and
in-memory only until revoke or daemon restart. A remote request can only
read a bounded recent snapshot. Only explicit local grant creation and a
local timer while grants exist may run the fixed local CLI command. No
remote request launches a subprocess, grants trust, or probes candidates.
