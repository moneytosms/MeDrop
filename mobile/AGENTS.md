Owns the foreground Android interface and the Go Mobile bindings. Keep Android
transfer behavior on the shared core. All SAF paths are granted by explicit
user actions; never request device-wide storage or accessibility access.
Use ./mobile/build-android.sh for the APK and go test ./mobile/bindings for
the host-testable bridge. Report real-device evidence separately.

The home screen is the default. It starts the engine with listen `auto`
(`HomeHost.kt`). The app supplies its private networks through
`SetLocalNetworks` (`AndroidLocalNetworks.kt`, `mobile/bindings/home.go`), and
`internal/core/mobile_networks.go` checks each one with the same filter as the
desktop: Wi-Fi, Ethernet, hotspot and Tailscale only. `HomeQuiet` long-polls
`/v1/home?background=1` for background watchers. It contacts no other device.
`TransferService.kt` uses it for notifications, shortcuts, and auto-saving
received files to `Downloads/MeDrop` (`ReceivedFilesStore.kt`). On Android 17
(API 37), `ACCESS_LOCAL_NETWORK` gates turning on Receiving and nearby pairing
(`LocalNetworkPermission.kt`).
All screens are one-file neutral views: Home, Device page, Settings, Hidden
items, Connection, and About. No Advanced page or clipboard tool panels.
