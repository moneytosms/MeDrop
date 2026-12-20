# Architecture

The product is a local device-sharing utility. Network membership is a way to
reach a peer, not a trust grant. A known peer may be reachable by LAN, a routed
private network, a manually selected hostname or an existing VPN. No network
vendor is required by the transfer protocol.

Separate these planes:

1. **Discovery** produces untrusted candidate endpoints and display metadata.
2. **Connectivity** attempts configured, permitted routes; a hostname or IP
   does not authenticate the recipient.
3. **Transfer** establishes authenticated TLS before streaming any payload.
4. **Daemon** owns local peer trust, background jobs, and inbox state. CLI and
   optional UI clients use the daemon's local authorization boundary. Android
   should host the same engine through local bindings rather than implementing
   a second peer protocol.
5. **Filesystem** validates inbound paths, keeps partials separate, and
   verifies contents before publication. Sync destinations are pre-authorized
   roots, not arbitrary remote paths.

The product deliberately does not establish a new VPN or open a router port.
Reachability outside a user's network configuration is not guaranteed. A
browser compatibility server is a different, opt-in trust boundary from native
peer transfer. Unavailable optional integrations must not degrade manual
peer-to-peer connectivity.

## Current storage and interoperability choices

The development build uses a process-locked, atomically replaced JSON
metadata file and confined filesystem staging. SQLite, platform keychain
wrappers and lock-free job parallelism are not implemented. There is only
one writer per state directory. A native sync plan currently operates
between local roots; the explicit SSH/rsync adapter is the separate route
for remote directory deltas. The native wire never accepts a remote shell,
destination filesystem path or rsync command from another peer.

## Outbound queue display

Queue status is separate from live transport estimates. The optional local
queue progress object describes only a currently sending job. It carries job
payload size, an aggregate tentative streamed byte count, acknowledged whole
file bytes, the current file's offered resume offset, and nullable rate and
ETA. A reported offset is receiver staging information; it is not receipt
or publication. Rate counts newly read bytes only, leaves out the offset,
and drops out when samples are too early or stale. Snapshot counters reset at
the appropriate route/file boundary and are never persisted, written to the
network protocol, or used to resume a transfer. Verifying and acknowledging
a published file remains part of the existing transfer protocol. Queue clients
must tolerate absent progress from an older daemon.
