# Optional native outbound destination policy

The daemon accepts explicit per-invocation CIDR restrictions for **native peer outbound TCP connections**:

```sh
share daemon start --peer-allow-cidrs '127.0.0.0/8,::1/128,192.168.10.0/24,100.64.0.0/10' --peer-block-cidrs '192.168.10.50/32'
```

The same flags are available directly on `shared`. Each accepts one comma-separated list (maximum 64 CIDRs). Empty allowlist permits all addresses except blocked ones. Block rules override allow rules. An active policy rejects unspecified and multicast destinations. IPv4-mapped addresses are matched as IPv4; use ordinary IPv4 CIDRs. Invalid lists are startup errors. Both options omitted preserve existing behavior.

The policy is immutable for the running daemon, enforced before every resolved TCP connect, including DNS results, IPv4/IPv6 fallback, and alternate saved routes. Exact peer certificate pinning remains mandatory. It covers native queued transfer, synchronization, clipboard and associated guarded-send/review/callback clients, private pairing claim, and paired reachability. Blocked numeric probe routes are reported as not probed. A forbidden route cannot be rescued by fallback unless the alternate address itself satisfies the policy.

Use `share networks` to read `native_outbound_policy` through its separate authenticated diagnostics endpoint. The existing identity/status and pairing payload remain unchanged. The policy does not change saved addresses, peer trust or permissions.

**Important boundaries:** these are startup options, not persistent preferences. Repeat them on each launch or explicitly configure them in a service launch command. A restart without them is unrestricted. This is not a host firewall, interface/provider preference, source-address binding, DNS resolver policy, relay detection, or a restriction on inbound connections/responses. Local control remains loopback and independently authenticated. Discovery, optional SSH/Rsync compatibility, and browser service listeners are outside this native outbound policy. Existing desktop and mobile daemon startup flows do not select this policy. The usual listener restrictions still apply. Real LAN/VPN interface behavior needs separate verification.
