# Dependency and release notes

The source archive does not vendor upstream dependencies, system runtimes or
signed binaries. Go and npm dependency versions and checksums are kept in the
respective module and lock files. The MIT license applies to original code, not
third-party packages.

| Area | Main dependency | Reference |
|---|---|---|
| Terminal | Bubble Tea v1.3.10 (MIT) | https://github.com/charmbracelet/bubbletea/tree/v1.3.10 |
| Local discovery | HashiCorp mDNS v1.0.7 (MIT) | https://github.com/hashicorp/mdns/tree/v1.0.7 |
| Desktop | Wails v2.10.2 (MIT), React 19.2.3 (MIT) | https://github.com/wailsapp/wails/tree/v2.10.2 |
| Android | Kotlin, Compose, Android SDK/NDK and Go Mobile | https://developer.android.com/develop and https://pkg.go.dev/golang.org/x/mobile/cmd/gomobile |
| Compatibility | Optional OpenSSH client and rsync already installed on the user’s machine | https://www.openssh.com/ and https://rsync.samba.org/ |
| Metadata store | modernc.org/sqlite v1.59.0 (BSD-3-Clause, pure Go) | https://pkg.go.dev/modernc.org/sqlite |
| Identity key storage | github.com/zalando/go-keyring v0.2.9 (MIT) | https://github.com/zalando/go-keyring |

Before distributing binaries, generate a full inventory and required notices,
check advisories and verify packaging against supported OS versions. The table
is not a release SBOM or a legal clearance. This source build does not enable
a hosted relay, database service, telemetry, or a public registration step.

The local QR renderer uses `github.com/skip2/go-qrcode`, pinned to
`da1b6568686e` in the Go module. It only encodes a label, endpoint, and
certificate fingerprint; no keys, trust or entire device configuration
are embedded in the image. The endpoint and name may be sensitive.
