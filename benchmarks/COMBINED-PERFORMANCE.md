# Combined queue and receipt improvements

This is a controlled synthetic loopback comparison, not a physical LAN/VPN
throughput, target-device, battery, or competitive benchmark. The base is the
merged compact UI main revision; the candidate contains only the event-driven
queue and incremental SQLite receipt changes. The experimental file-prefetch
pipeline and HTTP/2 are **not** included.

## Source and executable identification

- Base: `476cbd234bf5153bd0e27e43bdf3f34ef1bf138f`
- Local integration commit: `76ef25e4fb2aa1952ae52b3854098c091758c3af`
- Local candidate tree: `c875d1b4eb3cd8b74ccf1edbafd2bcfe82f50a04`
- Candidate applied the full exact queue commit `86936e8ccb01c51652aeb2ce025b92edabcf29b1`
  (#304), then both metadata commits `20050ed82e1568cfd3bc391f19b200df887f0ee9`
  and `0a077a4288ff4f58d6c7bdf4684e5416cca190ce` (#306), without a conflict or extra code edits.
  The local integration commit is a measurement label, not a published GitHub
  commit; recreate the source tree from the three listed PR commits.
- Linux x86-64, Go 1.26.12, Python 3.12.16, shared-cloud tmpfs loopback.
  Baseline daemon SHA-256 `42029d3a26658275699ddf0f332fd8bded9536d7f996166f5af94f444c70f0da`;
  candidate `0427a9c7b66422305c0c12848b23abf5072ad487f0e53c07df669cc24198ef57`.

## Observations

| Synthetic workload | Base median | Combined median | Base/candidate ratio |
| --- | ---: | ---: | ---: |
| 1 KiB text, observed receipt | 479.88 ms | 14.73 ms | 32.58× |
| 1 KiB text receipt, nearest-rank p95 | 552.76 ms | 43.00 ms | 12.85× |
| 100 × 4 KiB, observed sender completion | 1.026 s | 0.511 s | 2.01× |
| 500 × 4 KiB, observed sender completion | 3.042 s | 1.525 s | 1.99× |
| 1,000 × 4 KiB, observed sender completion | 7.667 s | 2.050 s | 3.74× |
| 100 MiB, observed recipient arrival | 1.573 s | 0.524 s | 3.00× |
| Separate 256-byte text while 4 MiB bulk is gated | 441.71 ms | 41.13 ms | 10.74× |

Raw results: [tiny matched trials](combined-queue-latency-linux-amd64.json)
and [corpus, large file, mixed fairness](combined-transfer-performance-linux-amd64.json).

For 1 KiB text, 30 measured sends per build followed five warmups per build,
with alternating order across independent mutually pinned warm loopback
pairs. Each observed receipt and completed sender queue entry corresponded
to the exact transfer key, followed by independent byte comparison and a
digest check (5 ms polling). For the larger workloads, there were three
alternating pairs each; no p95 or population rate estimate is inferred.
Every trial uses deterministic fixtures, freshly isolated daemon state and
full recipient digest verification. All 9,600 directory files and their
unique receipt keys verified independently. Six 100 MiB files verified
independent exact digests; each baseline/candidate pair shared the same
fixture digest. Six gated trials verified both independent recipients'
hashes and observed text before release of the exact 128 KiB encrypted TCP
bulk gate. Directory completion includes 500 ms sender polling; large-file
and mixed-gate receipt observation includes 25 ms polling. Setup, fixture
generation and independent hash comparison are outside these time intervals.

The 1,000-file observed completion ranges were 6.178–7.714 s baseline
and 2.038–3.629 s candidate. The 100 MiB arrival ranges were 1.567–1.632 s
and 0.435–1.029 s. These samples include queue scheduling, transport,
verified receiver receipt and observation delays; they do not isolate
wire transmission or predict physical network goodput. Shared host load
and tmpfs are additional limits.

## Reproduce

Use a fresh clone containing the exact PR commits and ordinary private
temporary worktrees. Do not use an existing user's daemon state. Set
`harness` to the absolute path of this documentation checkout before
entering the build worktrees.

```sh
harness="$(pwd)/benchmarks"
scratch="$(mktemp -d)"
git worktree add --detach "$scratch/base" 476cbd234bf5153bd0e27e43bdf3f34ef1bf138f
git worktree add --detach "$scratch/candidate" 476cbd234bf5153bd0e27e43bdf3f34ef1bf138f
git -C "$scratch/candidate" cherry-pick --no-commit \
  86936e8ccb01c51652aeb2ce025b92edabcf29b1 \
  20050ed82e1568cfd3bc391f19b200df887f0ee9 \
  0a077a4288ff4f58d6c7bdf4684e5416cca190ce
test "$(git -C "$scratch/candidate" write-tree)" = c875d1b4eb3cd8b74ccf1edbafd2bcfe82f50a04
(cd "$scratch/base" && go build -buildvcs=false -trimpath -o "$scratch/base-daemon" ./cmd/shared)
(cd "$scratch/candidate" && go build -buildvcs=false -trimpath -o "$scratch/candidate-daemon" ./cmd/shared)
python3 "$harness/queue_latency.py" --baseline "$scratch/base-daemon" \
  --candidate "$scratch/candidate-daemon" --samples 30 > tiny.json
python3 "$harness/combined_performance.py" --baseline "$scratch/base-daemon" \
  --candidate "$scratch/candidate-daemon" --repeat 3 > matched.json
```

The portable [matched harness](combined_performance.py) adapts the one-off
measurement wrapper to accept explicit executable paths; it reuses existing
small-corpus and fairness harness functions and the same deterministic
100 MiB fixture, polling intervals, and alternating order. It emits the
same observations, with executable digests checked before and after. Use
at least 250 MiB additional temporary space for the sequential larger
fixture; no daemon or relay listens beyond exact IPv4 loopback.

## Correctness checks on the integrated source tree

- Go vet `./...` and all Go tests `go test ./...` passed (core 24.663 s,
  mobile bindings 2.595 s).
- Full core race suite `go test -race -timeout 120s ./internal/core`
  passed (38.359 s).
- Native SQLite/Android publication host-tagged tests
  `go test -tags 'metadata_native_sqlite metadata_android_publish' ./internal/core ./mobile/bindings`
  passed (core 20.013 s, bindings 2.406 s). This is not Android hardware validation.
- Actual native CLI smoke `tests/smoke.py --native-sync` with both CLI and
  daemon built from the candidate passed: local authorization, bilateral
  pinning, file bytes, reverse text, no-overwrite export, refusal of digest
  mismatch and symlink parent, queue expiry/restart/discard, native sync
  grant/deny, delta updates and watch/revocation. The single 2 MiB
  enqueue-to-verified functional sample was 0.139 s.
- Actual `tests/interrupted_transfer.py` passed with a real controlled
  IPv4 disconnect after a partial transfer: 2,080,768 staged partial bytes
  before retry, 6,319,246 sender ciphertext bytes forwarded after cut, and
  8,388,608 exact final bytes with independent SHA-256 verification. During
  the recovered transfer, 6,045,696 attempted bytes were shown with the
  correct resume offset and zero acknowledged bytes until the receipt.
  ETA appeared only during streaming; attempted bytes alone did not
  signal completion. Recovery elapsed 8.523 s under the intentional
  throttle, not a speed claim.
- `git diff --check` passed.

The combined tree keeps the queue-generation notification and receipt-store
readiness invalidations on unsaved queue reservations/evictions. Both
lanes still reserve under the daemon lock with no overlap for one pinned
identity. The receiving whole-file hash and verified/no-replace publication
remain before durable receipt acknowledgement. The incremental SQL insert
uses the existing FULL transaction and updates the cache after commit,
falls back to a full metadata save as required, and retains failure rollback
and existing append-only receipt identity/path semantics.

## Confirmation on merged main

After #304 and #306 merged, the exact reviewed main source
`8a244e04d048486543bb144e3830a8e160e47b07` (tree
`a25f90909c4ae56dab6a9d619563d60f3d3c8d33`) differed from the local
combined tree only in documentation, benchmark records, release metadata
and release/packaging scripts. The application source diff was empty:

```sh
git diff 76ef25e4fb2aa1952ae52b3854098c091758c3af \
  8a244e04d048486543bb144e3830a8e160e47b07 -- internal cmd mobile/bindings apps go.mod go.sum
```

A fresh `go build -buildvcs=false -trimpath` from exact main produced
the byte-for-byte identical daemon (SHA-256
`0427a9c7b66422305c0c12848b23abf5072ad487f0e53c07df669cc24198ef57`;
direct binary comparison passed). Fresh `go vet ./...` and `go test ./...`
also passed on exact main (core 23.362 s, mobile bindings 2.879 s). This
confirms the performance changes
are in main source, not that the earlier Preview 5 binaries contain them.
Check the release's exact source before attributing these results to a
published package. The new main comparison against the original UI-base
binary repeated 30 measured 1 KiB trials per build (+5 warmups), and one
alternating paired trial per larger workload using the portable harness.

| Confirmation workload | Base | Main |
| --- | ---: | ---: |
| 1 KiB receipt median (30 per build) | 466.76 ms | 17.42 ms |
| 1 KiB receipt p95 (nearest rank) | 570.82 ms | 76.76 ms |
| 100 × 4 KiB sender completion (one pair) | 1.010 s | 0.518 s |
| 500 × 4 KiB sender completion (one pair) | 3.686 s | 1.693 s |
| 1,000 × 4 KiB sender completion (one pair) | 7.822 s | 2.562 s |
| 100 MiB recipient arrival (one pair) | 1.489 s | 0.886 s |
| Separate text during gated 4 MiB bulk (one pair) | 446.99 ms | 32.33 ms |

All measured arrivals and 3,200 directory file identities/digests passed
independent verification, and text arrived before gate release in both
fairness trials. The larger values are single-pair confirmations rather
than separate performance estimates. Both raw datasets are preserved:
[main tiny confirmation](combined-queue-latency-linux-amd64-main8a244e0.json)
and [main larger-workload confirmation](combined-transfer-performance-linux-amd64-main8a244e0.json).
Repeat the earlier commands with `8a244e04d048486543bb144e3830a8e160e47b07`
as candidate checkout (no cherry-pick), and `--repeat 1` for the larger
workloads. The same synthetic loopback and hardware limitations apply.

## Transport experiment decision: retain HTTP/1.1

A separate local-only experiment on this integrated application tree enabled
`ForceAttemptHTTP2: true` in the native transfer client's existing custom
TLS transport. No default transport, protocol or production source change
landed. The existing sequential per-item request and verified receipt
behavior was otherwise unchanged. The H1 baseline executable is the same
candidate hash stated above; the H2 variant executable SHA-256 was
`2970fb9b60fc3ed6a763e68c5ad12203f6f034cf9d282a2bf2ac761bce02963d`.
The [raw experimental results](experimental-http2-linux-amd64.json) have 50
independently byte/digest-verified observations with deterministic matched
fixtures, fresh mutually pinned daemons, randomized interleaved trial
ordering, 25 ms sender completion polling, and fixture/hash verification
outside timing. These are synthetic shared tmpfs cloud loopback observations
with nine visible logical CPUs, not statistically established differences
or physical link measurements.

| Workload (trials per build) | H1 median sender complete | H2 median sender complete |
| --- | ---: | ---: |
| 1 KiB (10) | 29.317 ms | 29.022 ms |
| 32 × 4 KiB (5) | 88.926 ms | 152.833 ms |
| 500 × 4 KiB (5) | 802.827 ms | 797.811 ms |
| 100 MiB (5) | 444.352 ms | 449.285 ms |

H2 did not demonstrate a meaningful gain, and the 32-file observation was
slower. The separate experimental ALPN test verified an actual H2
pinned HEAD/PUT receipt, H1-only legacy fallback, wrong pin, unknown sender,
blocked route, early cancellation, and redirect refusal. However, the
existing interrupted-transfer fixture did not complete with H2 while
holding downstream encrypted traffic (which may suppress flow-control
updates). A separate cutoff-only run with that hold removed verified a
real 1,572,864-byte partial offset, 6,827,847 post-cut ciphertext bytes and
the exact final 8 MiB SHA-256. This is **not** a pass of the existing
receipt-hold qualification; do not weaken it to enable H2. Retain H1
until actual bounded concurrent H2 requests show a useful gain with
H2-aware receipt gating, cancellation, resume and platform verification.
No H2/QUIC dependency or default change is justified by these data.

The bounded speculative file-preparation experiment [draft PR #307](https://github.com/moneytosms/MeDrop/pull/307)
is also not part of the measured or merged application. Its last
pre-merge comparison did not demonstrate a consistent meaningful gain;
hold until a fresh comparison of combined behavior warrants the added
complexity and maintains the existing ordering, cancellation and
durability guarantees. See the
[protocol performance plan](../docs/plans/transfer-performance-protocol.md)
for further controlled experiments. Do not infer current support for a
new protocol from that plan.
