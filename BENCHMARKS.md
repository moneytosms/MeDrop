# Benchmark protocol

No comparative throughput or latency claim is made without measurement. Collect
operating systems, hardware, versions, route type, measured baseline link
goodput, corpus hashes, and exact commands. Run with both warmed and cold processes
and report median and p95; record peak RSS for each process, CPU, elapsed time,
logical bytes, and retransmitted bytes separately. Compare equal encryption,
compression and write verification settings, and include failures in the report.

Recommended datasets: tiny text; 1 MiB, 100 MiB and 1 GiB incompressible files;
compressible text; 10,000 small files; and an archive with a small change or
shifted blocks. Exercise loopback, wired/Wi-Fi LAN, routed VPN, and recoverable
network interruption. Loopback correctness is not evidence of physical LAN or
Android performance. On a throwaway network compare OpenSSH SFTP, rsync,
LocalSend and native sharing using identical users' workflows, not assumed
product weaknesses.

## Reproducible Linux loopback check

```sh
go build -buildvcs=false -o /tmp/ds-peer ./cmd/shared
go build -buildvcs=false -o /tmp/ds-cli ./cmd/share
python3 benchmarks/loopback.py --daemon /tmp/ds-peer --cli /tmp/ds-cli
```

[One observed run](benchmarks/loopback-linux-amd64.json), Linux x86-64, Go
1.25.5: 1, 16, and 64 MiB were observed in the receiver’s inbox after about
0.36, 1.04, and 1.62 seconds, respectively. Independent SHA-256 comparisons
matched all three. CLI enqueue took 28–36 ms. This is a smoke baseline with
one sample per size, not a throughput comparison. It includes queue delay,
CLI polling and local disk; the independent digest check is outside the
timed interval. Ethernet, Wi-Fi, WireGuard, Tailscale, and large-file
hardware behavior were not measured.

[Extended cloud run](benchmarks/loopback-linux-amd64-large.json):
1, 100 and 256 MiB all matched in a separate receiver-side SHA-256 check.
The daemon processes peaked at 10.3 and 11.0 MiB RSS in this run. Build jobs
were running concurrently; do not treat the elapsed times as a link-speed
measurement or a performance comparison.

## Repeated end-to-end workloads

With the freshly built binaries above:

```sh
python3 benchmarks/loopback.py --daemon /tmp/ds-peer --cli /tmp/ds-cli \
  --mib 1 100 256 --repeat 3 --small-files 32
```

The additional cases are a single 1 KiB file and one folder containing 32 files
of 4 KiB each. Each timed sample starts immediately before the send command
and ends on observation of every expected file in the receiving inbox; the
harness then independently verifies every SHA-256 digest. Neither fixture
generation nor separate hash verification is timed. The JSON identifies the
executables, records a digest of each fixture manifest, and includes the
two daemon processes' Linux peak RSS for the overall run. Repeated operations
reuse both daemons but invoke a fresh CLI on every request; no cold-service or
sustained throughput claim is made. For fewer than 20 samples, report median
and observed range rather than a p95. Sizes in MiB use a base of 1024.

Native delta sync and offline restart are covered separately by the real
two-daemon `tests/smoke.py --native-sync` run in [verification
evidence](docs/TEST-EVIDENCE.md). Its delta counter excludes protocol/framing
overhead, and the restart check is functional, not a timed outage benchmark.

[Repeated cloud run](benchmarks/loopback-linux-amd64-repeated.json), Linux
x86-64, Go 1.25.5. All 15 samples passed independent digest verification.

| Workload | Median arrival | Observed range |
| --- | ---: | ---: |
| 1 KiB file | 451 ms | 365–1,011 ms |
| 1 MiB file | 435 ms | 325–576 ms |
| 100 MiB file | 12.55 s | 11.69–21.77 s |
| 256 MiB file | 10.89 s | 9.45–12.22 s |
| Folder with 32 × 4 KiB files | 2.71 s | 1.87–3.09 s |

Daemon peak RSS was 14.0 MiB sender and 14.6 MiB receiver. Concurrent build
activity and queue polling contributed to variable timings. The larger file
had a lower observed median in this run; do not read that as better
throughput or extrapolate the numbers to LAN, VPN, or phone hardware.

## Device-picker checkpoint (Dec 20)

Rebuilt the Go 1.25.5 CLI and daemon, then reran the authenticated Linux
loopback harness with `--mib 1 16 100 --repeat 3 --small-files 32`.
[Raw results](benchmarks/loopback-linux-amd64-device-picker.json) include
binary digests, a fixture digest per run, and independently verified
receiver bytes in all 15 samples.

| Workload | Median arrival | Observed range |
| --- | ---: | ---: |
| 1 KiB file | 976 ms | 947–1,682 ms |
| 1 MiB file | 476 ms | 296–745 ms |
| 16 MiB file | 1.02 s | 0.59–1.40 s |
| 100 MiB file | 4.44 s | 3.25–6.92 s |
| Folder with 32 × 4 KiB files | 2.58 s | 1.17–2.78 s |

Sender and receiver peaked at 14,388 and 14,932 KiB RSS. Build activity ran
concurrently. The test measures queue-to-inbox time with local I/O and
polling included, not UI time, physical link speed or native phone behavior.
Three repeats are insufficient for a p95 or a regression claim.

## Idle daemon and CLI response (Dec 20)

```sh
go build -buildvcs=false -trimpath -o /tmp/ds-peer ./cmd/shared
go build -buildvcs=false -trimpath -o /tmp/ds-cli ./cmd/share
python3 benchmarks/idle.py --daemon /tmp/ds-peer --cli /tmp/ds-cli \
  --samples 30 --idle-seconds 15
```

[Raw results](benchmarks/idle-linux-amd64.json) identify the exact Go 1.25.5
binaries and record all samples. On Linux x86-64, 30 fresh
`share --json status` invocations against the warmed loopback daemon measured
**51.9 ms median, 262.7 ms nearest-rank p95**, with a **22.6–530.4 ms** range.
Process launch, status IPC, output capture and exit were included. This
shared-cloud run did not meet the proposed median under 50 ms; build and test
jobs were also active. It is not a cold-daemon, unloaded-host or LAN result.

In the separate 15.008-second idle window with no CLI calls, peers or discovery
helper, sampled RSS was **9,104 KiB** at median and maximum. Combined process
user and system CPU time was 0.29 seconds (1.93% of one logical CPU over the
window). These are process samples, not system memory, long-term idle power,
or active-transfer figures.

## One-time clipboard offers and pulls (Dec 20)

```sh
go build -buildvcs=false -trimpath -o /tmp/ds-peer ./cmd/shared
python3 benchmarks/clipboard.py --daemon /tmp/ds-peer --samples 30
```

The [raw Linux x86-64 results](benchmarks/clipboard-linux-amd64.json) record
30 samples per workload after five warmups. Each request starts just before
authenticated local HTTP encoding and ends after response decoding. A pull
includes a fresh mutually authenticated TLS peer connection. Registration
and comparison of the exact, independently prepared Unicode fixture occur
outside the timed request. Every pull matched the fixture; no offer produced
a queue entry or an inbox record.

| UTF-8 text size | Offer median / p95 | Pull median / p95 |
| --- | ---: | ---: |
| 256 B | 4.9 / 41.8 ms | 25.2 / 271.6 ms |
| 64 KiB | 27.9 / 131.3 ms | 40.0 / 147.8 ms |

The 256-byte pull ranged from 7.0 to 488.2 ms; the 64 KiB pull ranged from
6.9 to 184.4 ms. Builds ran concurrently on the shared host. These results
do not establish that larger text has lower tail latency, or that any
native UI or physical network meets the proposed clipboard response target.
