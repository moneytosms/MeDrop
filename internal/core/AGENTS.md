# Core transfer engine

This package owns the native daemon, control API, authenticated peer transport, durable queue and receiving inbox. All native clients use this package indirectly via the same daemon. No subprocess is launched from peer input.

- Network listeners bind to loopback unless the operator chooses a different peer listen address. `--listen auto` (the `share daemon start` default) binds nothing until Visibility is `everyone` or `mine` (`Config.Visibility`, `POST /v1/visibility`, `visibility.go`; legacy `Config.Listening` and `POST /v1/listening` stay compatible: `on` keeps `mine` or sets `everyone`, `off` sets `off`). `everyone` opens listeners, advertises DNS-SD and fast UDP announce (`224.0.0.237:49822`), and answers `about`/pairing. `mine` keeps listeners open for paired devices only: no DNS-SD, no announce answers, `about` and stranger pairing starts are refused unless initiated here or while the QR card is shown on this screen. `off` closes listeners and sends no name, while still allowing discovery browsing while a home screen is open. `describeNetwork` accepts private IPv4 on Wi-Fi, Ethernet, Tailscale (`100.64.0.0/10`), hotspots (`wlan0`, `ap0`, `10.42.0.1/24`, Windows `192.168.137.1`), and macOS Internet Sharing (`bridge100` only; every other `bridge*` and VM/container bridge is skipped). Re-checks every 1 s, and immediately via `NotifyLocalNetworksChanged()` on Android. On Android the host supplies networks (`SetMobileNetworks`, `mobile_networks.go`) and multicast lock state (`SetMobileMulticastAvailable`, `listening.go`). The control API is loopback-only with a local token and exact Host/no-Origin checks.
- Before pairing, an unpaired device reaches only `/peer/v1/pair/{about,start,reveal,finish}` (`servePeer`, `receivePairing`); everything else answers "not paired". `about` needs Visibility `everyone` and allows one request per second per identity. Stranger `start` is refused when Visibility is `mine` (unless the person started pairing or opened the QR card) or `off`. Pairing is a 6-digit code from both certificates and a commit-reveal of two nonces; both people must confirm. Three incoming requests that nobody answered within 10 minutes block new ones until someone starts pairing here.
- Nearby (`home.go`, `scan.go`) is display-only. The visible desktop, Android and terminal home screens run it. `GET /v1/home?background=1` skips the refresh and contacts no other device. `GET /v1/home` wakes immediately via a broadcast channel when a device appears, moves, leaves, or changes presence/visibility. Fast announce events (`224.0.0.237:49822`) trigger immediate `peekPin`/`aboutPeer` and immediate paired-device probes (keeping the 10 s refresh as a safety net). Scan fallback runs even while receiving is off or `mine`: at window open and network change, then every 10 s while nothing was found in the last scan, backing off to 60 s once stable, checking known addresses first (up to 254 hosts on each of at most 3 private local networks via `discovery.IPv4ScanHosts`). Tailscale inventory (`tailscale_inventory.go`) runs `tailscale status --json` at most every 5 s; online Tailscale devices (up to 32) are checked at window open and every 5 s while open with a 1 s timeout each (retrying silent devices every 5 s); offline Tailscale devices appear in `tailnet[]` (up to 64, online first then by name) and are never dialed. `about` requests use a throwaway certificate; their answers are hints, never trust.
- Device kind (`kind.go`): `POST /v1/self/kind` stores what this device is. Older versions drop unknown values in `device`, so the chosen kind travels only in the paired profile's `kind`; announce, pairing and about messages keep the old values. Choosing server, nas or pi sets Visibility `mine` only when none was chosen. `self.setup` in home asks clients to show first run.
- Shared clipboard (`clipboard_shared.go`): `GET`/`POST /v1/clipboard/shared` is the only switch; the older `/v1/clipboard/auto*` routes are separate reviewed tools. Both devices must have it on, be marked as mine and keep the clipboard permission; this is checked again before every send, receipt and hand-over. Order is a copy count with the pin as tie-break, never a clock comparison. Content stays in memory and reaches neither Received nor history. Apps report copies (`/copy`, `/locked`) and collect them (`/next`, `/take`); the engine never touches a system clipboard.
- Pairing by code (`pairing_nearby.go`): the QR picture may carry hints (`alt`, `wifi`) that the `card` text never does, because versions before 1.10 refuse unknown fields. All addresses are tried at once and retried while a direct link comes up. An address that answers with this device's own certificate is skipped, since both phones can be 192.168.49.1.
- Sending over the internet (`remote.go`, `remote_route.go`, `remote_secret.go`): the switch and pair secrets are in `remote.json` (owner-only, never in an answer). Two paired devices agree on a secret the first time they meet on the same network, never over this route. `remoteRoute` is a private stand-in address only `dialRoute` understands. An engine on loopback only, or with an outbound policy, stays off this route.
- The page for phones without the app (`guest.go`, `internal/guest`) and LocalSend (`localsend.go`, `internal/localsend`) ask through the ordinary incoming requests, always need an accept, always save under a new name when one exists, and are never treated as a paired device.
- Device names, labels, and pictures (`profile.go`, `pictures.go`): `POST /v1/self/name` overrides this device's display name (max 63 bytes after `discovery.DisplayLabel`, persisted in `Config.SelfName`, re-announced on `autoListener`). Authenticated paired routes `GET /peer/v1/profile` and `GET /peer/v1/profile/picture` exchange `{name, device, os, picture}` and re-encoded JPEGs; pictures and their versions go only to devices marked as mine while picture sharing is on (`POST /v1/self/picture-sharing`). Profiles are fetched when a paired device becomes ready and at most every 15 seconds while someone watches home, so a new name or picture shows up on its own; a `404` from an older peer is suppressed for 5 minutes. Local and foreign images (JPEG/PNG, max 8 MB, max 8000x8000 and 40 MP checked via `image.DecodeConfig` before decoding, decoded one at a time) are scaled to long side <= 1024 and re-encoded as JPEG under 400 KB under `pictures/` (mode `0600`, temp + rename), versioned by the first 16 hex chars of the stored JPEG's SHA-256. Received rows in `GET /v1/home` omit file entries missing on disk (cached `os.Lstat` for 2s outside `d.mu`, never setting `Dismissed`); `POST /v1/inbox/clear` marks all rows dismissed in one transaction.
- Device trust is explicit bilateral pinning of the full certificate SHA-256 fingerprint. Peer discovery is an endpoint hint, never authority. Rotation requires explicit revocation and pairing.
- A send is queued for the fingerprint chosen at enqueue, not merely the peer display name. Resume offsets survive restart and are scoped to sender identity, job/index and fixed manifest metadata. No destination is published until the whole-file digest matches.
- Files of 16 MiB and up are hashed while they are sent (`tail_digest.go`). The request carries `X-Digest: tail` instead of `X-SHA256`, and the raw 32-byte SHA-256 of the whole file follows the content. The receiver publishes nothing until it matches. An older receiver that rejects the HEAD with 400 makes the sender hash that job's files first.
- A transfer from someone other than your own devices needs one approval (`incoming_approval.go`). The grant admits only the file count and bytes the person was shown, and expires an hour after its last admitted file. Within one job the first file goes alone, then up to three more run at once (`sendStreams`), or 24 (`manyStreams`) if the receiver says `X-Streams`, of which three may be over 4 MiB. The first file or message goes without a HEAD up to 64 KiB, later ones up to 4 MiB; a receiver that must ask first refuses it, and the HEAD then creates the request. The waiting sender asks again every 500 ms for 30 s, then every 2 s; those repeats are not saved.
- Faster ways to send are offered by the receiver in its answers (`offerSpeed`: `X-Streams`, `X-Lanes`, `X-Bundle`). A sender uses only what was offered, so 1.1 and older work both ways over the plain requests; keep those paths and their tests.
- Bundles (`bundle.go`): files up to 1 MiB after the first travel many to a request, `PUT /peer/v1/bundle`, whose body is ordinary requests and whose answer is ordinary responses. Each goes through `receiveItem` with every check and its own receipt. A bundled file is never resumed: its stage has a random `bundle-` name, no note, and is swept at start. A file without a good answer is sent on its own. After a failed attempt nothing is bundled.
- Lanes (`lanes.go`): a file of 16 MiB and up with at least 4 MiB to go uses up to 8 connections: one `X-Lanes: main` PUT that owns the staged file, and side PUTs that only carry blocks and must come from the same certificate while it is open. Blocks sit on a 1 MiB grid and are put in order in memory (32 MiB at most) before anything is written, so a stage is always the start of the file and resume is unchanged. Any broken lane ends the attempt. Not used over the internet route, which is one connection.
- Eight files in lanes and eight bundles are received at once at most, as each is held in memory.
- Incoming paths stay under the private state root. Files are published through a no-replace hard link. Changing filesystem semantics or destination handling needs new fail-closed tests.
- Keep private state local; owner-only mode on POSIX is not a Windows ACL policy. The code does not include unattended remote filesystem browse, read, delete, execution, or public discovery.
- Completed inbox receipts are append-only; hiding or restoring one changes only
  visibility. The receipt index preserves first-position key/path conflicts,
  including legacy duplicates and hidden records. Receive appends a single
  SQLite row after a verified publication, and updates its cache only after
  commit. That commit alone is not durable: `flushPlaced` flushes the log and
  the file's new name, without the daemon lock, and only then may the receipt
  be acknowledged. Every other write keeps FULL. Under the daemon lock,
  any persisted mutation not immediately followed by a full snapshot save must invalidate
  `receiptStoreReady` so the next receipt persists pending state through the
  full snapshot. Do not skip durability or acknowledgement checks to batch files.
- Flushes are shared (`flush.go`), never skipped: content before publication,
  name and receipt before the answer. Never wait for one under the daemon lock.
  Take `flush.place()` around publication, or on macOS every name waits for a
  flush of its own. macOS needs F_FULLFSYNC (`File.Sync`) once for each drive
  after `fsync` of each file; on Linux `syncfs` alone does not report errors on
  old kernels, so each file is flushed after it.
- A save skips rows known to be stored: an inbox equal to the last one, and
  complete jobs. Never edit a complete job in the queue.

Run `go test -race -timeout 45s ./internal/core`. Tests run paired daemons on loopback, validate queue persistence/fallback, and simulate interrupted receipt before resuming with a reconstructed receiver.

## Native synchronization

- `POST /v1/sync/grants` takes `name`, paired `peer` alias, and a receiver-local absolute `root`. `GET` lists grants, `DELETE /v1/sync/grants/<name>` revokes one. Revoking a peer revokes its grants. Grants are pinned to the verified peer fingerprint and never printed to remote clients.
- `POST /v1/sync` takes `peer`, `grant`, `source` and `dry_run`. A dry run plans without writes and estimates changed bytes, not delta traffic. An actual sync reports transmitted literal file bytes, excluding signatures, framing and TLS. No destination deletes or credential synchronization. Dotfiles and symlinks are not copied.
- Each file is staged, digest-verified, and compared again to the previewed old digest before atomic publication. A local filesystem writer independent of the daemon is not locked by that comparison. Sync batches are not transactions: already committed files remain when a later file fails. Retry skips identical files. Hidden random staging files can remain after a power loss; remove only verified stale `.device-share-*` artifacts while daemon is stopped.

## Outgoing queue scheduling

- Three workers take the first ready queued entry (including the explicit
  priority order); a fourth takes only small jobs (100 MiB in total or less),
  so large ones cannot occupy every worker.
- All workers reserve jobs under the same daemon lock. Each pinned identity
  has one large and one small transfer at most, so a small file overtakes a
  large one to the same device and two large ones never share a link. A paused
  or cancelled job keeps its reservation until its worker actually stops.
  Existing one-time clipboard offers/pulls remain separate from the native queue.
- Local queue GET reports independent in-memory progress snapshots per
  actively sending job. Completion, retry, pause, cancellation, expiry and
  restart use the existing durable queue semantics. Shutdown waits for every
  worker loop before releasing daemon state. No independent-network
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
notification channel; every worker must re-evaluate eligibility. Idle workers
without deadlines block until a mutation or shutdown; an overdue expiry
persistence failure has a bounded retry rather than spinning.

Shared Tailscale suggestions are opt-in per exact paired certificate and
in-memory only until revoke or daemon restart. A remote request can only
read a bounded recent snapshot. Only explicit local grant creation and a
local timer while grants exist may run the fixed local CLI command. No
remote request launches a subprocess, grants trust, or probes candidates.
- A paired device's profile carries its Wi-Fi addresses (`lan_route.go`). A send whose first route is a tailnet one tries those first; the pinned certificate still decides who answered.
