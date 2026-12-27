# Benchmarks

`send_speed.py` produces the numbers in [docs/SPEED.md](../docs/SPEED.md):
rerun it on the same machine before changing them.

The source-only harness uses synthetic files and two isolated local daemons. Do not interpret the timings as network saturation or real LAN performance. Keep setup and separately checked integrity outside the measured window; report queue scheduling and polling overhead. No external traffic or third-party target is necessary.

For one-daemon Linux/procfs measurements, compile `go build -buildvcs=false -trimpath -o /path/to/share ./cmd/share` and `go build -buildvcs=false -trimpath -o /path/to/shared ./cmd/shared`, then run `python3 benchmarks/idle.py --cli /path/to/share --daemon /path/to/shared`. The JSON includes raw timings and kernel samples, executable hashes, and method; no external traffic or existing application state is used. Treat RSS as sampled while idle, not peak memory during transfers.

For authenticated text-offer microbenchmarks, compile the daemon and run
`python3 benchmarks/clipboard.py --daemon /path/to/shared`. It checks exact
fixture bytes and times local offer and peer pull separately without reading
the actual OS clipboard.

For mixed native queue fairness, run `python3 benchmarks/queue_fairness.py
--daemon /path/to/shared` with a daemon containing the fixed auxiliary
message lane. Three disposable loopback daemons and a raw, bounded TCP
relay intentionally hold the bulk transfer open without intercepting TLS.
Exact recipient receipt and byte verification, not enqueue acknowledgement,
establish that small work bypassed bulk to a distinct pinned device.
Relay counters are encrypted TCP payload bytes, not packet/wire overhead.
For a separate larger directory workload, use
`python3 benchmarks/small_corpus.py --daemon /path/to/shared --count 10000
--timeout 1800`; it creates its own synthetic fixtures and checks every
received digest, but does not claim LAN or device throughput.
