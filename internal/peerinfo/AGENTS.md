# Peer information metadata

Parent: [root guidance](../../AGENTS.md). This package owns the bounded enum-only self-report contract shared by core and clients. Keep it independent of networking, pairing, storage and trust decisions. Advertise protocol capabilities only; never add hostnames, addresses, paths, local configuration, app versions or arbitrary remote strings. New fields require deliberate versioned compatibility and privacy review. Run `go test ./internal/peerinfo`.
