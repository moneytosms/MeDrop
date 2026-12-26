# Dependency and release notes

The source archive does not vendor upstream dependencies, system runtimes or
signed binaries. Go and npm dependency versions and checksums are kept in the
respective module and lock files. The MIT license applies to original code, not
third-party packages.

| Area | Main dependency | Reference |
|---|---|---|
| Terminal | Bubble Tea v1.3.10 (MIT) | https://github.com/charmbracelet/bubbletea/tree/v1.3.10 |
| Local discovery | HashiCorp mDNS v1.0.7 (MIT) | https://github.com/hashicorp/mdns/tree/v1.0.7 |
| Sending between networks | pion/ice v4.4.10 and pion/stun v4.0.1 (MIT), quic-go v0.67.0 (MIT), coder/websocket v1.8.17 (ISC), btcec v2.4.0 (ISC) | https://github.com/pion/ice, https://github.com/quic-go/quic-go, https://github.com/coder/websocket and https://github.com/btcsuite/btcd |
| Desktop | Wails v2.17.4 (MIT), React 19.2.3 (MIT) | https://github.com/wailsapp/wails/tree/v2.17.4 |
| Android | Kotlin, Compose, Android SDK/NDK and Go Mobile | https://developer.android.com/develop and https://pkg.go.dev/golang.org/x/mobile/cmd/gomobile |
| Compatibility | Optional OpenSSH client and rsync already installed on the user’s machine | https://www.openssh.com/ and https://rsync.samba.org/ |
| Metadata store (non-Android) | modernc.org/sqlite v1.59.0 (BSD-3-Clause, pure Go) | https://pkg.go.dev/modernc.org/sqlite |
| Metadata store (Android) | github.com/mattn/go-sqlite3 v1.14.55 (MIT; bundled SQLite 3.55.0, public domain) | [Driver license](https://github.com/mattn/go-sqlite3/blob/v1.14.55/LICENSE), [SQLite copyright](https://sqlite.org/copyright.html) |
| Identity key storage | github.com/zalando/go-keyring v0.2.9 (MIT) | https://github.com/zalando/go-keyring |

Before distributing binaries, generate a full inventory and required notices,
check advisories and verify packaging against supported OS versions. The table
is not a release SBOM or a legal clearance. This source build does not enable
a hosted relay, database service, telemetry, or a public registration step.

Android uses the bundled SQLite C implementation through the existing Go Mobile
and Android NDK/cgo build. This routes filesystem operations through Android's
Bionic libc rather than the legacy raw `lstat` syscall, which Android's app
sandbox can terminate. The other targets keep the pure-Go driver; this does not
add a C compiler requirement to their SQLite builds. Both drivers use the same
local metadata database format, schema and migrations. No database service,
network dependency, separate metadata implementation or new user permission is
introduced. The Android APK includes the upstream MIT notice at
[`assets/licenses/go-sqlite3-LICENSE.md`](../mobile/android/app/src/main/assets/licenses/go-sqlite3-LICENSE.md).

The local QR renderer uses `github.com/skip2/go-qrcode`, pinned to
`da1b6568686e` in the Go module. It only encodes a label, endpoint, and
certificate fingerprint; no keys, trust or entire device configuration
are embedded in the image. The endpoint and name may be sensitive.
