# Direct connections across networks

Two paired devices on different networks connect directly: public servers pass on sealed introductions, STUN tells each device its public address, ICE finds a way through, and QUIC carries the streams. The existing peer TLS and HTTP code runs on those streams unchanged. `internal/core/remote*.go` owns the switch, the pair secrets and when to connect.

- Servers may read, keep, drop, repeat, change or flood anything. Send them only fixed-size sealed text and the daily label made from the pair secret. Never a name, identity, address or file name.
- No outside contact, DNS included, while the switch is off or nothing is paired. `Stop` closes everything before it returns.
- Both QUIC sides check the exact paired certificate, and `remoteServer` in core checks that the inner one is the same device. Keep both.
- Offer only addresses from `Options.Hosts` and STUN. Never let pion list interfaces: that offers VPN and virtual addresses, and fails on Android.
- `anet/` replaces a pion dependency that does not link on Android without special flags.
- Keep server traffic tiny. Before changing `servers.go`, check that each server takes short-lived events from anyone, and keep the count so that any two choices overlap.
- Node callbacks run on their own goroutines. Core may call `SetPairs`, `Drop`, `SetAccept`, `Want` and `Stop` with its locks held, never `Close`.

Tests use `remotetest` and never leave this machine: `go test -race -parallel 8 ./internal/remote`, then `go test -race -run 'Internet|Midway|Secret|Remote' ./internal/core`. `DEVICE_SHARE_PUBLIC_TEST=wifi go test -run ThroughPublic -v ./internal/core` is the only one that uses the real servers.
