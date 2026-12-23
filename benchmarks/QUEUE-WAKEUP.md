# Event-driven queue scheduling

Run the benchmark against two daemon executables from the old and new
application source, built identically:

```sh
# In each exact source checkout, using the same Go toolchain:
go build -buildvcs=false -trimpath -o /tmp/shared-baseline ./cmd/shared
# ...and build the candidate as /tmp/shared-candidate...
python3 benchmarks/queue_latency.py --baseline /tmp/shared-baseline \
  --candidate /tmp/shared-candidate --samples 30
```

The harness starts two independent pairs of disposable authenticated loopback
TLS daemons, warms each with five synthetic 1 KiB text sends, alternates which
build runs first, and waits for sender completion before the next send. The
arrival observation includes local API enqueue and 5 ms receipt polling; the
independent exact-byte and digest check is outside timing. Each pair sees the
same fixture, and no existing state, user clipboard or external device is used.

[Raw Linux x86_64 comparison](queue-latency-event-wakeup-linux-amd64.json)
(Go 1.26.12, exact baseline d9d424d, candidate source tree recorded in JSON):
all 60 timed receipts and all warmups verified, with no failures.

| Metric | Baseline median | Candidate median | Baseline p95 | Candidate p95 |
| --- | ---: | ---: | ---: | ---: |
| Arrival | 480.82 ms | 17.63 ms | 599.81 ms | 59.98 ms |
| Sender completion | 483.34 ms | 20.11 ms | 604.02 ms | 65.47 ms |
| Enqueue acknowledgement | 2.25 ms | 2.30 ms | 7.18 ms | 23.91 ms |
| Enqueue acknowledgement to arrival observation | 476.11 ms | 11.73 ms | 597.73 ms | 23.72 ms |

Arrival median fell 27.3× in this controlled run. Enqueue p95 did not improve;
these are observations in one shared host environment, not a hard latency
guarantee. The 500 ms dispatch polling delay is removed; retry backoff, expiry,
per-identity reservations, pause/cancel and bounded lanes remain in force.
Future absolute deadlines use timers with a bounded wall-clock resample; idle
lanes without deadlines can sleep until queue mutation or shutdown. No
transport, hashing, storage acknowledgement, or publication semantics changed.
The result is not a large-file throughput test, physical-device measurement,
real VPN result, or a comparative claim against another product.
