Owns the foreground Android interface and the Go Mobile bindings. Keep Android
transfer behavior on the shared core. All SAF paths are granted by explicit
user actions; never request device-wide storage or accessibility access.
Use ./mobile/build-android.sh for the APK and go test ./mobile/bindings for
the host-testable bridge. Report real-device evidence separately.

The home screen is the default. It starts the engine with listen `auto`
(`HomeHost.kt`). Engine initialization, `libgojni.so` loading, local network
enumeration, and preference/ledger loads run off the main thread
(`TransferService.kt`, `HomeHost.kt`, `MainActivity.kt`). The app supplies its
private networks through `SetLocalNetworks` (`AndroidLocalNetworks.kt`,
`mobile/bindings/home.go`), and `internal/core/mobile_networks.go` checks each
one with the same filter as the desktop: Wi-Fi, Ethernet, hotspot and Tailscale
only. Calling `SetLocalNetworks` also wakes the engine's listener/discovery
loop immediately via `core.NotifyLocalNetworksChanged()`.

**Multicast hook for fast discovery (`224.0.0.237:49822`):**
`MulticastLockHolder.kt` holds a `WifiManager.MulticastLock` (not reference
counted) only while a MeDrop screen is visible or visibility is `everyone` on
Wi-Fi, Ethernet, or hotspot:
1. Acquires `wifiManager.createMulticastLock("medrop").apply { setReferenceCounted(false); acquire() }`.
2. Calls `Bindings.setMulticastAvailable(true)` after acquiring (and
   `Bindings.setMulticastAvailable(false)` before releasing or if acquire
   fails / permission is denied).
3. Keeps calling `Bindings.setLocalNetworks(json)` whenever networks or hotspot
   interfaces change (tethering `ap0`/`wlan0`/`swlan0`, Wi-Fi, Tailscale).
   Includes `"index"` from `NetworkInterface.getIndex()` on each entry so Go
   can call `JoinGroup`/`LeaveGroup` even when recent Android refuses
   `net.InterfaceByName`. Omitting `"index"` or passing `0` keeps working via
   subnet broadcast and unicast replies.
4. If multicast is unavailable, Go skips multicast joins/sends and continues
   with subnet broadcast, unicast replies, and the 10 s/60 s scan fallback.
5. `HomeQuiet` long-polls `/v1/home?background=1` for background watchers. It
   contacts no other device.

`TransferService.kt` uses it for notifications, shortcuts, and auto-saving
received files to `Downloads/MeDrop` (`ReceivedFilesStore.kt`). On Android 17
(API 37), `ACCESS_LOCAL_NETWORK` gates turning on Receiving and nearby pairing
(`LocalNetworkPermission.kt`).

Published release APKs ship `arm64-v8a` and `armeabi-v7a` only, with Go
symbols stripped (`-ldflags="-s -w"`, `-trimpath`), R8 minification and
resource shrinking (`proguard-rules.pro`), compressed native libraries
(`useLegacyPackaging = true` for smaller sideload downloads; tradeoff is a
larger post-install extracted footprint), and a merged ART baseline profile
(`src/main/baseline-prof.txt`). Hosted emulator checks run an `x86_64` APK
built with the exact same R8/shrinking/stripping/compression setup.

NFC tap-to-send (`NfcTapProtocol.kt`, `NfcTapController.kt`, `NfcTapService.kt`,
`NfcTapStore.kt`, `TapRingOverlay.kt`) uses reader mode + HCE role swapping
over a private AID and short APDUs carrying only the existing v1 pairing card,
untrusted address candidates, expiry timestamp, and a one-time replay nonce.
Unpaired taps show the card in `SendPanel.kt` (`TapMeet`): it may confirm a pairing only when
its `fingerprint` is the one the touch gave; any other pairing keeps the compare sheet. Paired taps
send held files directly or show the send screen (`SendPanel.kt`). Computer stickers store only
a random local ID (`medrop://tag/<id>`) plus an AAR and never overwrite
non-blank tags without confirmation. See `mobile/android/NFC-PHONE-CHECKLIST.md`
for hardware verification steps (the emulator has no NFC). The same service also
answers as a plain NFC Forum tag (`NfcNdefTag.kt`) holding one web link: the
guest page, a held link, or the website when there is no network. The engine is asked
for the live page at every read, and opens an empty one that closes after a minute if
nobody uses it; never serve a remembered link. The phone is mostly a card with short
reader bursts, because an iPhone finds only cards. When MeDrop is closed, the private
AID opens it. It never carries identity or grants trust.

**Direct link (`DirectLink.kt`, Android 10+):** Wi-Fi Direct between two phones that share
no usable network. The host is always 192.168.49.1. Its name and password travel in the QR
picture (`wifi=`), never in the NFC payload: for a tap both phones derive them from the two
nonces. Try the shared network first, never remove a group MeDrop did not open, and close
the own group before joining. `AndroidLocalNetworks.pinner` binds each peer socket to the
Wi-Fi that reaches its address, because Android otherwise prefers mobile data or a VPN.
Presence is stale just after Wi-Fi is lost: ask `reaches()`, not `presence`. Two emulators
can test it if each gets its own `-wifi-mac-address`.

Copies made for sending live in the private `outbox`. `Outbox.kt` clears finished ones
on its own and keeps anything queued, paused or unknown, and failed ones for 7 days.

All screens are one-file neutral views: Home, Device page, Settings, Hidden
items, Connection, and About. No Advanced page or clipboard tool panels.
