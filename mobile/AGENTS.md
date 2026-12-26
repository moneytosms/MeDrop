Owns the foreground Android interface and the Go Mobile bindings. Keep Android
transfer behavior on the shared core. All SAF paths are granted by explicit
user actions; never request device-wide storage or accessibility access.
Use ./mobile/build-android.sh for the APK and go test ./mobile/bindings for
the host-testable bridge. Report real-device evidence separately.

The home screen is the default. It starts the engine with listen `auto`
(`HomeHost.kt`). The app supplies its private networks through
`SetLocalNetworks` (`AndroidLocalNetworks.kt`, `mobile/bindings/home.go`), and
`internal/core/mobile_networks.go` checks each one with the same filter as the
desktop: Wi-Fi, Ethernet, hotspot and Tailscale only. Calling `SetLocalNetworks`
also wakes the engine's listener/discovery loop immediately via
`core.NotifyLocalNetworksChanged()`.

**Multicast hook for fast discovery (`224.0.0.237:49822`):**
The Android app must hold a `WifiManager.MulticastLock` while the home screen
is open or visibility is `everyone`:
1. Acquire `val lock = wifiManager.createMulticastLock("medrop").apply { setReferenceCounted(false); acquire() }`.
2. Call `Bindings.setMulticastAvailable(true)` after acquiring (and
   `Bindings.setMulticastAvailable(false)` before releasing or if acquire
   fails / permission is denied).
3. Keep calling `Bindings.setLocalNetworks(json)` whenever networks or hotspot
   interfaces change (tethering `ap0`/`wlan0`/`swlan0`, Wi-Fi, Tailscale).
   Include `"index"` from `NetworkInterface.getIndex()` on each entry so Go can
   call `JoinGroup`/`LeaveGroup` even when recent Android refuses
   `net.InterfaceByName`. Omitting `"index"` or passing `0` keeps working via
   subnet broadcast and unicast replies.
4. If multicast is unavailable, Go skips multicast joins/sends and continues
   with subnet broadcast, unicast replies, and the 10 s/60 s scan fallback.
5. `HomeQuiet` long-polls `/v1/home?background=1` for background watchers. It contacts no other device.
`TransferService.kt` uses it for notifications, shortcuts, and auto-saving
received files to `Downloads/MeDrop` (`ReceivedFilesStore.kt`). On Android 17
(API 37), `ACCESS_LOCAL_NETWORK` gates turning on Receiving and nearby pairing
(`LocalNetworkPermission.kt`).
All screens are one-file neutral views: Home, Device page, Settings, Hidden
items, Connection, and About. No Advanced page or clipboard tool panels.
