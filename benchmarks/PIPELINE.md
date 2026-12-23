# Bounded send lookahead experiment

The sender still negotiates and transmits exactly one file at a time, using the
same mutually pinned TLS connection semantics, HEAD resume checks, ordered
PUT requests, whole-file SHA-256 and durable receiver receipts. The experiment
prehashes the next local file while the current one is being sent only when
both adjacent files are 4–32 MiB. It retains the descriptor and rechecks the
source path, identity, size, mode and modification time before using its
digest. On route failure/cancellation the sole lookahead worker is cancelled,
joined and its descriptor closed. No extra recipient transfer, approval,
protocol capability or progress is issued by the prehash worker.

Speculative opening is limited to Unix platforms with nonblocking,
no-final-symlink descriptor opens; Windows and other unsupported platforms
retain serial preparation. A parent path and an open regular file are not
immutable: metadata checks cannot detect every same-mtime concurrent write.
The receiver still independently verifies the actual complete bytes and
spooled sources still require their committed digest. Blocking storage
filesystems are not proven cancellable; the context check bounds ordinary
digest reads, not arbitrary filesystem latency.

## Reproduce

Build both revisions with identical Go/toolchain settings:

```sh
go build -buildvcs=false -trimpath -o /tmp/pipeline-shared ./cmd/shared
python3 benchmarks/pipeline.py --baseline /tmp/baseline-shared \
  --candidate /tmp/pipeline-shared --repeat 3 --fairness-repeat 3
```

The baseline binary should be built from the same source before the lookahead
patch. The harness creates fresh synthetic states and deterministic payloads,
alternates run order, verifies every receipt key and every independent
recipient SHA-256 digest, and reports logical queue-to-complete and approximate
active-send times. Gated fairness uses an independent text peer while the
first large-file TLS stream is held at 128 KiB, then verifies all receipts.
No actual LAN, tailnet, phone, native Windows/macOS, external competitor,
disk-cache control, packet-level throughput or p95 claim is made. Three
samples per case are insufficient for stable tail estimates.

## Observed bounded candidate

[Raw samples](pipeline-linux-amd64-bounded.json), Linux x86-64 shared cloud
runner, Go 1.26.12, tmpfs fixtures and two authenticated loopback daemons.
Baseline source was `d9d424d40e45cccb8c9bcbc563d59dbe85694171`; the
candidate added only this experiment. Every one of the 18 independently
verified directory samples and all six gated mixed-message trials passed.

| Workload | Baseline median completion | Candidate median completion | Baseline / candidate observed active median |
| --- | ---: | ---: | ---: |
| 8 × 16 MiB | 1,146 ms | 1,123 ms | 691 / 661 ms |
| 16 × 8 MiB | 1,029 ms | 968 ms | 567 / 508 ms |
| 100 × 4 KiB (serial) | 745 ms | 726 ms | 300 / 284 ms |

Sender peak RSS across these observations was 21,048 / 21,204 KiB. The
candidate was faster in two of three paired observations for each larger
workload; it showed modest and variable median gains (about 2% and 6%).
Earlier exploratory revisions and runs showed larger gains under concurrent
build/test load, but those binaries and load conditions differed. The
unchanged small-file serial case also varied. This is not proof of a
general speedup. Treat the patch as experimental and measure against the
combined event-driven queue and receipt persistence optimizations before
deciding to merge or expand eligibility. Native device and real network
acceptance remain separate.

## Next steps

Before enabling multiple concurrent wire streams, first characterize recipient
path conflicts, admission/revocation, duplicate receipt ordering and aggregate
progress across resumed files. A versioned, bounded multi-item manifest/resume
exchange can reduce RTT without removing independent per-file receipt checks;
receiver metadata transactions and queue startup deserve higher priority than
a wholesale transport migration.

An HTTP/2 comparison should use TLS ALPN and bounded streams, preserving explicit
certificate pinning and route policy (see [RFC 9113](https://www.rfc-editor.org/rfc/rfc9113.html)
and [Go net/http](https://pkg.go.dev/net/http)). Optional QUIC is a subsequent
measured WAN-loss candidate, not a claim of automatic improvement (see
[RFC 9000](https://www.rfc-editor.org/rfc/rfc9000.html)); explicit UDP bind
policy and TCP fallback remain required. Evaluate [Zstandard](https://facebook.github.io/zstd/)
only with measured compressible corpora and bounded decompression, skipping
already compressed media. Any future chunk integrity/resume scheme must still
verify the complete reconstructed digest before publication.
