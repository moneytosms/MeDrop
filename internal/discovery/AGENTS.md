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
