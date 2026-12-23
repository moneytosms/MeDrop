# Transfer-performance protocol experiments (future work)

**Status:** research and implementation plan, not a released capability. The
source audited is main `476cbd234bf5153bd0e27e43bdf3f34ef1bf138f`. The event-driven
queue, incremental metadata writes and bounded existing-protocol file pipeline
are separate engineering work; measure those first. No implementation or new
transport dependency is introduced by this document. The engineering targets
in [SPEC §20–21](../../SPEC.md) are not benchmark results.

## Decision and order

| Work package | Why | Initial decision |
| --- | --- | --- |
| Existing queue/metadata pipeline | Avoid latency and whole-inbox work without changing the wire | Land independently; use as baseline |
| Reused HTTP/1.1 vs HTTP/2 | Reduce connection/round-trip overhead for concurrent requests | First transport experiment; no extra dependency |
| Bounded multi-file manifest | Amortize per-file HEAD/HTTP/approval overhead for folders | Versioned opt-in after pipeline; no archive extraction |
| Buffers, integrity and compression | Avoid unnecessary work on large files or slow links | Profile first; use bounded, independently resumable operations |
| Reachability and route diagnostics | Explain actual LAN/VPN bottlenecks | Optional, cached evidence; no changes to routes/trust |
| QUIC / HTTP/3 | Potentially improve multiple streams on lossy or changing links | Disabled-by-default experiment only; no unconditional migration |

Prefer an improvement that is invisible to the user except better throughput
and faster interaction. Keep the same native transfer engine, existing client
surfaces and ordinary file workflow. Avoid additional relays, VPNs, accounts,
background daemons, settings walls or automatic traffic to discovered devices.

## 0. Current bottlenecks to isolate

- `internal/core/core.go`: `workLane` on the audited revision uses a 500 ms
  tick; work is reserved under one lock and the auxiliary lane only serves a
  distinct pinned peer. `send` makes a transport for a single job/route,
  iterates files sequentially, and `sendFile` pre-reads the source to compute
  the SHA-256 manifest, then issues HEAD to get a resume offset, and PUT to
  send the missing suffix. A fixed manifest is essential to the existing
  resume contract. The connection can be reused within a job; do not claim
  a fresh handshake for every item without a trace. The current `http.Transport`
  has a custom TLS config and dialer, no HTTP/2 opt-in and no automatic proxy.
- `internal/core/receive.go`: the receiver is bounded by four global inbound
  slots. Each item's path and identity are validated, its stage manifest is
  durably written, bytes are streamed to a private descriptor, flushed and
  read back for the complete digest; destination-specific staging, conflict
  policy and a durability-checked inbox receipt precede success. Android
  API30+ uses its separately tested atomic no-replace publication primitive;
  do not accidentally restore hard-link publication or raw fchmodat2 there.
- `internal/core/store.go`: the audited SQLite path rebuilds/diffs caches per
  save with WAL and FULL synchronization. The receiver scans existing inbox
  records for transfer/path identity. The incremental metadata work addresses
  this; it must retain transactional consistency with other state updates.
- `internal/core/progress.go`: snapshots describe tentative streamed bytes
  separately from acknowledged bytes. Keep that distinction in every new
  transport, batch, retry and UI view.
- `internal/core/reachability.go`, `internal/core/network_retry.go` and
  `internal/routepolicy`: exact configured endpoint/pin checks, bounded
  explicit diagnostics, existing last-success/fallback behavior and CIDR
  policy are already present. Don't make additional network calls on default
  Devices view or ordinary send unless needed for that send.

The recent synthetic loopback measurements are evidence for workload-specific
latency, not real Wi-Fi/VPN throughput. Profile queue, hashing, routing,
handshake, body writes, sync, receipt commit and poll detection separately
before treating any particular phase as dominant on a physical device.

## 1. H1 reuse and authenticated H2 experiment

The Go [net/http transport API](https://pkg.go.dev/net/http#Transport) explains
why a custom dialer/TLS config suppresses automatic H2. The production module
already requires Go 1.25; `http.Protocols` can explicitly enable both HTTP/1.1
and TLS HTTP/2. Configure only the native peer client/server, not control,
public/browser transfer or pairing listeners. Keep the existing TLS1.3,
mutual certificate validation, pin and `routepolicy.Dialer` for every
connection, no insecure TLS alternate, h2c, redirects, automatic proxies or
unreviewed endpoints. Never treat ALPN or a protocol advertisement as trust.

Initial experiment:

- Add a private experiment selector or test injection seam (no default
  settings toggle): compare H1 reused connection(s) to H2 negotiated through
  TLS ALPN on the same listener, same files, same publication semantics,
  and the same sender/receiver concurrency. Verify the actual TLS negotiated
  protocol and real request `ProtoMajor` in integration tests. H1 remains
  usable with old peers; no new peer ports. Prefer a bounded connection pool
  per pinned identity and endpoint; test reuse across jobs with exact invalidation
  on revoke, re-pair, policy or endpoint change, shutdown and idle expiry.
  A cached connection must not bypass per-request trust/permission rechecks.
- Test 1, 2 and 4 concurrent item streams, never unbounded workers. Account
  the existing inbound slots across connections and peer identities; ensure a
  busy response has bounded retry and does not starve other recipients. Keep
  the auxiliary lane independent. Experiment with HTTP/2 flow-control
  budgets if needed, but cap memory globally across streams/transports. The
  sender must retain ordering-independent per-file receipts, cancellation and
  pause ownership until workers stop.
- H2 multiplexes streams while one TCP connection can still suffer transport
  head-of-line blocking on packet loss. Its flow-control window must be large
  enough for the path's bandwidth-delay product, yet not exceed resource
  limits when multiplied by streams and peers. See [RFC 9113 §5](https://www.rfc-editor.org/rfc/rfc9113.html#section-5).
  H2 does not speed up a single serialized disk/hash bottleneck by itself.
- In `internal/core/core.go`, `receive.go` and `progress.go`, add protocol
  and phase evidence to test traces/local diagnostics only; do not expose
  unbounded remote fields or content. Verify read deadlines, stream cancel,
  response limits, 429/backoff and mixed peers with real sockets; Go H2
  stream reset/error semantics need real paired tests, not only httptest
  handlers. Do not enable HTTP/2 merely because a TLS server accepted it.

**Gate:** same-testbed 30+ small-message/short-transfer measurements with no
regression in median/p95, at least 5 randomized large/directory repeats and
repeatable improvement on the targeted workload (proposed ≥15% median
completion gain) before normal default enablement. No unexplained failures,
weakened pin/permissions, duplicate publication, unbounded buffers or
regression in established loopback/Android and no-overwrite tests. If H1 is
as good or better, keep H1 by default; keep recorded results.

## 2. Versioned multi-file native batch protocol

This is not sync grants/reviewed create, browser uploads, archive packing or
remote filesystem access. Reuse the safe native receipt/publication functions
and exact user-selected files. A batch is a transport grouping, not a new
permission or an all-or-nothing filesystem transaction. The first candidate
is for many small files, not a 10,000-entry unbounded request. Proposed fixed
caps for evaluation: 32 files, each ≤256 KiB, total ≤8 MiB, ≤64 KiB manifest
JSON, ≤64 resumable stages globally including v1. Negotiate the intersection
of local and peer limits (never trust a remote increase); open no more than
the global receiver budget. Split larger directories into groups using the
original stable job/index, and send larger files through v1 unchanged.

### Negotiation and legacy compatibility

Add a dedicated read-only authenticated native capability query, e.g.
`GET /peer/v2/file-capabilities`, before *any* v2 stateful request. Validate
the still-paired pin, method, no body/query, bound response/time and known
version/features. Existing `/peer/v1/device-info` has a strict feature
allowlist in `internal/peerinfo/advertisement.go`; adding a new feature
there would make old readers reject the entire v1 advertisement. Keep it
unchanged and version the new capability schema separately. Cache the exact
confirmed endpoint and pin with local trust/policy generation + short TTL;
expire on network/trust change. Negotiation is performed only for a chosen
already paired target, not discovery candidates. No remote addresses or
permissions from the response.

Capability absent/known unsupported (authenticated old-peer 404/405) before
any v2 operation can select v1 with the same job and file indexes. A failed
negotiation due to TLS pin, policy, authorization, malformed response,
connection error or ambiguous mutation must not silently fall through to
another protocol. Use ordinary safe retry/error handling. Once v2 is
prepared, track the version/current batch in durable state as needed;
reconcile exact receipt keys before any protocol change. Do not generate new
IDs to retry unknown results. Explicit compatibility tests require an actual
pre-upgrade daemon and unchanged bidirectional v1 behavior.

### Prepare and receive semantics

Suggested shape (paths and field names are proposals, not implemented APIs):

| Native peer operation | Purpose and constraints |
| --- | --- |
| `POST /peer/v2/file-batches/prepare` | Bounded canonical manifest of original job ID plus explicit item index, basename/relative path, kind (`file` only initially), length, full SHA-256, mode/mtime subject to current policy. Reject unknown/duplicate fields, duplicate targets, traversal, noncanonical IDs, oversized totals, overflow and conflicting existing manifest before staging any payload. |
| `PUT /peer/v2/file-batches/<batch-id>/items/<index>` | First iteration: independently bounded same-manifest PUTs, explicit validated offsets returned in prepare; reuse the existing verified receive helper. If measurement warrants, introduce a versioned length-delimited sequence of small independent item frames per request. Never buffer an entire batch or unpack archive names. |
| `GET /peer/v2/file-batches/<batch-id>/receipts` | Exact read-only authorized receipt/status for each previously registered item, including rejected, awaiting approval, resumable offset, complete/skip/present, conflict or unknown. Bound results and recheck pin/trust. No filesystem browsing and no leakage of unrelated items or paths. |

Use a receiver binding to `(sender fingerprint, original job ID, canonical
manifest digest)` and each existing `(fingerprint, job ID, stable index)`
transfer key, not display name or a claimed path. Bounded manifest decoding
must not allocate from untrusted lengths. Freeze all item metadata, policy
revision and destination configuration relevant to consent; resumed items
must match their previously persisted manifest exactly. A separate batch ID
can reference the canonical slice but must not replace individual identity.
Expire unstarted reservations and abandoned stages with existing limits;
receipt identity cannot be erased merely because a batch token expires.

Preparation returns one status/offset per requested index, not an incoming
approval. When receiver policy requires consent, register only the same
exact per-item approval requirements as native v1; no silently widened grant.
If a future grouped review is offered, it must show and authorize the exact
fixed items and total with independent checks, no implicit approval of new
items. Never send a body for an unapproved/conflicting item. Revalidate pin,
permission, approval and destination policy before reading/committing each
item; revocation, pause, cancellation and settings changes invalidate
in-flight work as today.

Each item publishes only after verifying the staged content, safe path and
current policy, using existing no-overwrite or explicitly chosen conflict
semantics. Record successful receipt durably before returning its success,
including correct hash, length and actual receiver outcome. A network error
between publish and ACK is **unknown**, not a new send; reconcile receipt
and verified stage with the exact key. Replay of the same key/manifest is
idempotent; replay with changed data or metadata conflicts. Unconfirmed
outcomes remain distinct from delivered, skipped and retryable. Already
committed files stay committed if later items fail. Grouping acknowledgements
may reduce DB transactions only if every acknowledged receipt is committed
with equivalent power-loss recovery and filesystem/DB crash reconciliation;
do not trade FULL durability or staged sync for speed.

**Gate:** full old/new and new/new interoperability, manifest fuzz and
resource-limit tests, two-daemon exact digest tests and mixed approvals,
parallel same-key conflicts, path/symlink mutation, stale policy, cancel and
interruption at every stage/publish/metadata/ACK boundary. Include process
kill and restart with old/new receipts; no duplicate, phantom success,
unreviewed overwrite, unrecoverable orphan or unintended deletion. A valid
resumable stage may remain for bounded recovery/cleanup. Benchmark 32,
100, 1,000 and 10,000 files of 4 KiB and mixed lengths at 0/30/100 ms RTT.
Keep only measured meaningful gain over already improved legacy pipeline
(proposed at least 2× completion rate for the target 1,000/10,000-file case
or a demonstrated RTT/CPU gain); otherwise retain legacy wire and local
pipeline. Show exact per-item outcomes in existing transfer details, with a
compact summary count on the main screen.

## 3. Streaming buffers, digest pipeline and compression experiments

Keep the current SHA-256 identity/receipt wire contract as the initial
cross-platform baseline. Replacing SHA-256 with BLAKE3 or another hash would
change manifest and receipt compatibility and requires evidence, not a
microbenchmark alone. Instrument source pre-hash, disk read, TLS write,
receiver staging, sync, final verification and publication; test buffered I/O
at e.g. 32/64/128/256 KiB and a bounded worker budget. A buffer must never be
sized by file length. Pool only fixed-capacity temporary buffers where profiles
show allocation churn; don't persist confidential content or share mutable
buffers between workers.

The full sender pre-hash currently prevents resuming or acknowledging a file
with different source data. Profile overlap of preparing the next **small**
item and streaming the current item, while retaining each fixed digest and
same opened source descriptor. Keep the source-change checks, stop bounded
workers on cancellation and finalize complete receipts only after exact
verification. For large files, a future versioned chunked format may send the
body while computing block hashes and finalize with a whole-file digest, but
requires an immutable source binding and reviewed resume design. On resume
validate already-staged chunk digests against the same source/manifest; use
fixed raw-byte offsets, persist verified progress only, and never confuse TCP
bytes read or sent with durable receipt. Preserve the final on-disk checked
whole-file SHA-256 before publication. A streaming hash on bytes *offered* to
a filesystem write is not sufficient evidence of the bytes at the final
path; the existing read-back/path-identity checks stay until an equivalent
safety proof covers corruption, substitution and interrupted write fixtures.
Do not bypass SAF Android staging, publication guards, fsync or FULL commit.

Optional compression should be negotiated **per payload encoding/version**,
not implicitly Accept-Encoding on the existing raw-offset v1 route. Compare
uncompressed and Zstandard level 1/fast with small independently decodable
chunks (e.g. 256 KiB/1 MiB raw chunks), capped output, no shared dictionaries,
and bounded encoder/decoder concurrency. Only attempt on content likely to
benefit (e.g. text, logs, source files after bounded sample/size test). Avoid
images, APK, ZIP, compressed media, encrypted material or incompressible
random bytes by default. A conservative sample heuristic may disable
compression; do not label it secret detection. Never combine cross-trust
secrets and attacker-controlled payloads into a common compression context.

A v2 compression frame must authenticate raw length, maximum coded length,
chunk index/offset and raw digest, and verify raw bytes post-decode. Resume
raw offsets and exact item manifests, not compressor internal state; reject
wrong/duplicate frames, malformed trailers, oversized window/output, ratio or
resource limit violations, and decompression bombs before publication. Cap
window and raw output explicitly independent of any library defaults; measure
all workers' RSS. [RFC 8878](https://www.rfc-editor.org/rfc/rfc8878.html) and
[RFC 9659](https://www.rfc-editor.org/rfc/rfc9659.html) describe decoder-window
risks; the [Go Zstandard candidate API](https://pkg.go.dev/github.com/klauspost/compress/zstd)
provides bounded decoder memory/window and single-worker options. A library
would require reviewed dependency/licensing, SBOM, fuzzing and Android
binary-size/RSS measurements. No codec is justified simply because it exists.

**Gate:** improve measured logical verified goodput or bytes sent on
compressible constrained routes (proposed ≥20% median arrival gain or ≥30%
wire-byte saving at no completion/CPU penalty); no improvement claim for
already compressed media. On incompressible files automatically bypass with
no meaningful regression. Profile CPU, native allocations/Android PSS,
encoder and receiver queues, 1 GiB sparse/non-sparse fixture and representative
actual media. Global working memory must be independent of file size; idle
headless target remains ~30 MB per SPEC. Confirm all hashes and run the
corruption/path substitution, stale source, cancellation and restart gates.
Do not remove a security boundary to satisfy a benchmark.

## 4. Route and peer diagnostics

Users should see a simple device picker, actual transfer status, measured
rate/ETA when available, and an unobtrusive details or diagnostics entry.
For a live native send, observe the exact connected socket address and
protocol, current authorized pin/endpoint and elapsed transfer metrics;
cache only the minimum by pin/route/trust-policy revision, expiring
on identity, network or configuration change. Do not label a private address
as "direct" based solely on CIDR, host name or Tailscale candidate metadata.
Existing internal/discovery/tailscale.go obtains bounded tailscale status
--json on supported platforms and purposely returns unverified hints. A
separate explicit local route-details action may consult only supported
read-only local Tailscale status for the *already chosen* address, correlate
with current route and timestamp and display Tailscale direct, peer relay,
DERP relay, or unknown only when specific evidence exists. A raw relay
region field by itself is not proof of a relayed active connection. Unknown /
stale / unavailable diagnostics must not start a probe, auto-pair or block
Send. Android's separately installed Tailscale VPN is not a CLI inventory or
route-metric API; show unknown, retain QR/address pairing. Explicit bounded
provider ping diagnostic, if added later, may generate network traffic and
must stay behind a user action, not background discovery. Use no raw logs,
node keys, tailnet member lists, account IDs or provider API credentials in
reports. See [official Tailscale connection types](https://tailscale.com/docs/reference/connection-types)
and [CLI status/ping](https://tailscale.com/docs/reference/tailscale-cli).

Maintain a compact status: queued/offline awaiting route (not "failed" if
retry scheduled), preparing, transmitting, verifying, awaiting approval,
paused/error, completed with verified receipt. Keep streamed versus acknowledged
bytes, resumed offsets, ETA only from recent measured progress, and final
results tied to exact queue state. Route detail is optional and never a second
mandatory step before Send. Keep the prior screenshot, keyboard, text-scale,
dark mode, error/back/dismiss and native picker tests in desktop/Android;
maintain CLI/TUI/API parity without inferring unsupported physical reachability.

## 5. QUIC / HTTP/3 candidate, only after H1/H2 and batching

QUIC transports independent streams over UDP using a TLS 1.3 handshake; loss
on one stream need not hold back application data on other streams as in
TCP-level head-of-line blocking. The streams still share congestion and
connection flow control; mobility and fewer handshakes can help particular
routes, but UDP blocking, encryption/packet processing and platform support
may worsen throughput or battery use. On a single file with CPU/disk bottleneck,
changing transport alone may yield no gain. [RFC 9000](https://www.rfc-editor.org/rfc/rfc9000.html)
and [quic-go flow control](https://quic-go.net/docs/quic/flowcontrol/) describe
stream/connection limits and receive-window choices. A second dependency,
listener, MTU/UDP path support and Android native qualification are significant
costs. Do not switch the default solely for a newer protocol.

Prefer HTTP/3 reuse of the validated batch/native receive handlers rather
than inventing an independent file-transfer implementation. Build an explicit
opt-in experiment on a separately reviewed UDP listener bound to the exact
user-selected private interface (loopback by default; no wildcard/public
listener, no NAT punching/port forwarding, no relay service). TLS1.3 mutual
certificate pinning, exact authorized endpoint/route CIDR/range policy and
request-level trust and permissions must extend to QUIC. Existing routepolicy
checks TCP sockets only; implement and test equivalent actual UDP destination
controls **before** enabling the candidate. Cap connections, streams, queued
buffers, idle life, byte/read windows, packet processing and retry; no 0-RTT
for any operation (replay-sensitive: [RFC 9001 §9.2](https://www.rfc-editor.org/rfc/rfc9001.html#section-9.2)).
Keep active migration disabled initially. QUIC can migrate connections
([RFC 9000 §9](https://www.rfc-editor.org/rfc/rfc9000.html#section-9),
[quic-go migration](https://quic-go.net/docs/quic/connection-migration/)), but
migration must not bypass exact route policy or trust; treat a path change as
a separate reviewed experiment after application resume works. No remote
advertisement can authorize a new route/port. Negotiate over existing exact
pinned TCP endpoint, authenticate any optional UDP endpoint under an explicit
local policy; never use arbitrary remote alternatives from headers or
untrusted discovery. On confirmed unsupported/UDP reachability failure before
payload state, prefer existing TCP; after any possible publication reconcile
same item receipt and verified state on the new route before replay. A pin or
policy mismatch is not a reason to try another transport.

**Gate:** opt-in Linux experiment, repeated H1/H2/H3 measurements with equal
security, durability, concurrency and payloads under measured loss and RTT,
actual UDP-blocked and MTU-changing path cases, all peer revocation/resume/
window/cancel tests. Expand to other desktop/Android only after native platform
and dependency/build evidence, with no loss of TCP-only interoperability.
Proposed go/no-go: repeatable target loss/latency throughput or mixed-message
p95 improvement ≥20% versus the best TCP candidate, bounded memory/battery,
and no significant ordinary LAN regression; a gain in an isolated UDP
loopback test alone is not sufficient. If it fails, keep the optimized TCP
transport. No assumption Tailscale or WireGuard automatically improves
connectivity or performance.

## 6. Benchmark and release matrix

Test exact old/new revisions with unchanged synthetic fixture manifests;
compile tagged executables from source and record SHA-256, platform/runtime,
CPU/RAM, NIC/storage (real SSD vs tmpfs), versions, RTT, loss, MTU, network mode,
file system and test settings. Randomize interleaved baseline/candidate runs;
repeat small/latency ≥30 times for p95, bulk/corpus ≥5 times (report median and
range, no unsupported p95), preserve all failures/timeouts. Independent
end-of-transfer digest checks must not enter timing but must pass for every
successful case. Store sanitized raw results under benchmarks; see
[benchmark guidance](../../BENCHMARKS.md).

| Scenario | Workloads / bounds | Measurements and comparison |
| --- | --- | --- |
| Isolated loopback / path simulation | 1 KiB, 1/16/100/256 MiB and 1 GiB random bytes; 32/100/1k/10k × 4 KiB, mixed-size folder, zero-byte, compressible source/logs, already-compressed fixture | Queue ack, ready-to-dispatch, time to first body byte, hash/stream/sync/verified receipt durations, logical and encrypted goodput, CPU and peak RSS; same fixture/limits for each candidate |
| Different controlled devices | Wired gigabit, multi-gigabit when available, Wi-Fi, routed WireGuard and Tailscale direct, peer-relay or DERP when actually observed | Record measured appropriate link baseline and endpoint evidence; report separately, never infer route from VPN installed. Compare equal TLS/auth/verification/fsync, no unencrypted speed benchmark presented as equivalent. |
| Disposable impaired network | 0/30/100 ms RTT; 0/0.1/1% loss; 10/100/1000 Mb/s configured bottleneck; change interface/address or disconnect at 10/50/90% | Exact impairment configuration and actual observed throughput; verify only remaining bytes resumed, bounded reconnect/retries, no extra receipts, mixed text p95 unaffected. Apply impairment only to isolated test namespace/devices with operator consent, never alter user routes or real VPN. |
| Mixed workloads | Large transfer while text to another verified peer and several small files; same-pinned-peer reservation; queue pause/reorder/cancel/restart | p95 interactive delivery, fairness, bounded worker count/goroutines/FDs, no protocol retry starvation/reordered pinned identities; exact receipts. |
| Durability and hostile inputs | Kill sender/receiver in preflight/write/verify/publish/SQLite commit/ACK; lost reply, stale pin/permissions, malformed/huge manifests, path substitution, duplicate indexes, corrupt prefix or codec frame | No phantom completed item, unapproved body read or overwrite, duplicate/path escape/auto trust, safe resume of exact manifest or explicit refusal. Assert failure counts, recovered metadata and content, not just exit codes. |
| Physical device | Linux, Windows, macOS peers; Android API26–29 send-only and API30+ native receive, real phone SAF/QR/Tailscale/LAN; Android power/battery/thermal | Native packaged build installed, actual sustained goodput/RSS/PSS/CPU and background constraints. Emulator and Chromium layout/bridge success are not physical-device evidence. |

Baseline and competitor comparisons must use the same isolated route, source
corpus, storage, encryption/pin policy, durable-write/checksum requirements
and completion definition. Separate total user workflow from transfer-only
rates and from effective verified durable goodput. LocalSend's
[performance-oriented releases](https://github.com/localsend/localsend/releases),
[Croc](https://github.com/schollz/croc) direct/relay modes and
[rsync](https://rsync.samba.org/ftp/rsync/rsync.html) delta transfer solve
slightly different workflows. Compare pinned SFTP/SCP, rsync, LocalSend and
Croc only when an independently controlled, authenticated target and equal
settings exist. A delta for modified existing files is not comparable to
moving a new 1 GiB file. Keep raw link calibration separate from end-to-end
verified completion and do not infer ranking or claim a speedup before it is
measured.

Each implementation PR owns one experimental change, tests against the
current main baseline, and includes go vet ./..., go test ./...,
core race/paired transfer fixtures, production browser/UI tests if affected,
and Android native build/smoke checks for changed core. Follow root and
component AGENTS.md; use separate branches and do not merge failed checks.
Maintain the existing security and physical-device caveats until the
corresponding evidence exists.
