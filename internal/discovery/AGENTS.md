# LAN discovery

Owned by this package and `cmd/share-lan`. The optional standalone adapter uses HashiCorp mDNS/DNS-SD and does not alter the daemon startup path. Browsing is bounded and only yields display-safe private address candidates. Announce accepts an explicit interface, address and port; do not auto-pair, auto-dial or publish fingerprints/user content. Do not imply multicast works over routed networks. Verify under real multicast on two devices before advertising support. Use manual IP/DNS pairing on routed VPNs.

For IPv6 link-local addresses, browse on an explicit interface; unscoped
announcements and replies outside that interface must not become candidates.
To announce, use a bind of the form `[fe80::1234%eth0]:49821` with
`--interface eth0`. The zone is local to each machine, so a receiver uses its
own interface name when pairing. Scoped candidates remain unauthenticated.

The optional daemon-managed adapter is **Linux IPv4 only**, explicitly opted in
at each daemon startup with an assigned private listener and selected multicast
interface. It uses pinned DNS records and strict per-packet ingress/egress
interface metadata, TTL 255, and source-subnet validation; it does not install or
enable a resident service by default. It speaks our service PTR request with a
bounded complete IPv4 DNS-SD response (legacy incomplete/multicast-only answers
may not be shown). Never fall back to unscoped sockets or broaden the listener.
Candidates are bounded, in-memory display hints only; no auto-dial, trust, or
route mutation. Interface loss disables advertising; restart explicitly.

The authenticated daemon control route `GET /v1/discovery/tailscale` reads
`tailscale status --json` on demand on Linux, macOS and Windows. It caches
results for 15 seconds in memory, only polls while a local explicit disclosure
grant is active, and reports
unavailable rather than retaining an expired list when the local CLI no
longer reports a running tailnet. macOS uses the documented installed CLI
or application bundle in CLI mode. See [Tailscale CLI](https://tailscale.com/docs/reference/tailscale-cli).
The external Android Tailscale app does not provide this CLI. Bootstrap once
by pairing with a known running device using its private QR or address; the
source must explicitly grant the paired phone permission to read its local
inventory. `GET /v1/discovery/tailscale-grants` lists session grants;
`POST` to that path takes `peer`, `fingerprint`, `enabled`. A local request
`POST /v1/discovery/tailscale-from-peer` takes `peer`, `target_fingerprint`
and reads a snapshot over the exact mutually authenticated numeric private
configured endpoint. No remotely supplied hostname is resolved. A grant
expires on daemon stop or trust revoke; a successful grant warm-up and a
local timer refresh the snapshot, never a remote request. The peer endpoint
`GET /peer/v1/discovery/tailscale` returns only `{candidates:[...]}` of up to
128 names and numeric Tailscale addresses at the default hint port. A reader
must check all addresses and never infer trust. Older peers, denial and
stale/disconnected inventory fail closed; no hidden scans or API keys.

A listed address uses 49821 as a pairing hint, not an advertised service
port, reachability check, identity, or authorization. A receiver must
explicitly enable MeDrop on its exact private address; a QR card carries its
actual port and full fingerprint. Inventory never probes listed devices,
alters a listener, updates trusted endpoints, pairs, or queues sends.
