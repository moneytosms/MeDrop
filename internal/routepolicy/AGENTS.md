# Native outbound address policy

Pure standard-library CIDR handling and final resolved TCP dial guard. No network-provider coupling, proxy or trust decisions. A configured policy is immutable for a daemon invocation; apply block rules before allow rules, normalizing IPv4-mapped addresses. Never authorize by pre-resolving a hostname and then dialing the hostname again. Test permitted and forbidden real loopback sockets and hostname fallback. No policy here is a host firewall, interface binding, inbound authorization or DNS restriction.
