package dev.deviceshare.android

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.Instant
import java.time.ZoneOffset

class HomeViewStateTest {
    @Test
    fun cleansUntrustedTextAndControlCharacters() {
        assertEquals("Alice", cleanUntrustedText("Al\u0000i\u001b\u202ece\u200f"))
        assertEquals("ab", cleanUntrustedText("a\u2028\u2029b"))
        assertEquals("?", firstInitial("\u202e\u0007   "))
        assertEquals("L", firstInitial("\u200blaptop"))
        assertEquals(
            "Report.pdf",
            receivedTitle(HomeReceived("k-0", "Re\u202eport.pdf", "inbox/a", "file", 10, "Bob", "")),
        )
        assertEquals(
            "Link",
            receivedTitle(HomeReceived("k", "", "inbox/b", "url", 10, "Bob", "")),
        )
        assertEquals(
            "Text",
            receivedTitle(HomeReceived("k", "", "inbox/c", "text", 10, "Bob", "")),
        )
    }

    @Test
    fun computesDeviceStatusAndProgressBar() {
        val ready = HomePerson(name = "Laptop", device = "computer", fingerprint = "a".repeat(64), mine = true, presence = "ready")
        val away = HomePerson(name = "Phone", device = "phone", fingerprint = "b".repeat(64), mine = true, presence = "away")

        assertEquals(DeviceStatus(note = "Ready", live = true), deviceStatus(ready, emptyList(), false))
        assertEquals(DeviceStatus(note = "Away, sends when back", live = false), deviceStatus(away, emptyList(), false))
        assertEquals(DeviceStatus(note = "Sent", progress = 1f), deviceStatus(ready, emptyList(), true))

        val sending = HomeSend("1", "Laptop", ready.fingerprint, "file", "a.bin", 1, 100, 64, "sending")
        assertEquals(DeviceStatus(note = "Sending, 64%", live = true, progress = 0.64f), deviceStatus(ready, listOf(sending), false))

        val sendingEta = HomeSend("1", "Laptop", ready.fingerprint, "file", "a.bin", 1, 100, 64, "sending", etaSeconds = 11.2)
        assertEquals(DeviceStatus(note = "Sending, 12 s left", live = true, progress = 0.64f), deviceStatus(ready, listOf(sendingEta), false))

        val cap = HomeSend("1", "Laptop", ready.fingerprint, "file", "a.bin", 1, 100, 100, "sending")
        assertEquals(DeviceStatus(note = "Sending, 97%", live = true, progress = 0.97f), deviceStatus(ready, listOf(cap), false))

        val starting = HomeSend("1", "Laptop", ready.fingerprint, "file", "a.bin", 1, 100, 0, "sending")
        assertEquals(DeviceStatus(note = "Sending", live = true, progress = 0f), deviceStatus(ready, listOf(starting), false))

        val asking = HomeSend("1", "Laptop", ready.fingerprint, "file", "a.bin", 1, 100, 0, "asking")
        assertEquals(DeviceStatus(note = "Waiting for a yes", progress = 0f), deviceStatus(ready, listOf(asking), false))

        val waitingAway = HomeSend("1", "Phone", away.fingerprint, "file", "a.bin", 1, 100, 0, "waiting")
        assertEquals(DeviceStatus(note = "Away, sends when back", progress = 0f), deviceStatus(away, listOf(waitingAway), false))

        val declined = HomeSend("1", "Laptop", ready.fingerprint, "file", "a.bin", 1, 100, 0, "declined")
        assertEquals(DeviceStatus(note = "Declined", bad = true), deviceStatus(ready, listOf(declined), false))

        val unreachable = HomeSend("1", "Laptop", ready.fingerprint, "file", "a.bin", 1, 100, 0, "failed", "dial tcp timeout")
        assertEquals(DeviceStatus(note = "Can’t reach it", bad = true), deviceStatus(ready, listOf(unreachable), false))

        val sourceChanged = HomeSend("1", "Laptop", ready.fingerprint, "file", "a.bin", 1, 100, 0, "failed", "source file modified")
        assertEquals(DeviceStatus(note = "The file changed", bad = true), deviceStatus(ready, listOf(sourceChanged), false))
    }

    @Test
    fun resolvesDisplayLabelAndDeviceForm() {
        val labelled = HomePerson(name = "macbook", label = "Work Mac", os = "darwin", fingerprint = "a".repeat(64))
        assertEquals("Work Mac", labelled.displayLabel)
        assertEquals(DeviceForm.Computer, labelled.form)

        val fallback = HomePerson(name = "pixel", label = "", os = "android", fingerprint = "b".repeat(64))
        assertEquals("pixel", fallback.displayLabel)
        assertEquals(DeviceForm.Phone, fallback.form)

        val tablet = HomePerson(name = "tab", device = "tablet", os = "android", fingerprint = "c".repeat(64))
        assertEquals(DeviceForm.Tablet, tablet.form)

        assertEquals(DeviceForm.Tablet, resolveDeviceForm("tablet", ""))
        assertEquals(DeviceForm.Tablet, resolveDeviceForm("TABLET", "linux"))
        assertEquals(DeviceForm.Phone, resolveDeviceForm("phone", ""))
        assertEquals(DeviceForm.Computer, resolveDeviceForm("computer", "android"))
        assertEquals(DeviceForm.Phone, resolveDeviceForm("", "android"))
        assertEquals(DeviceForm.Phone, resolveDeviceForm("unknown", "ios"))
        assertEquals(DeviceForm.Computer, resolveDeviceForm("", "darwin"))
        assertEquals(DeviceForm.Computer, resolveDeviceForm("", ""))
    }

    @Test
    fun detectsTabletAndResolvesDefaultDeviceName() {
        assertFalse(isTabletDevice(599, hasHingeSensor = false))
        assertTrue(isTabletDevice(600, hasHingeSensor = false))
        assertFalse(isTabletDevice(600, hasHingeSensor = true))
        assertFalse(isTabletDevice(800, hasHingeSensor = true))
        assertTrue(isTabletDevice(800, hasHingeSensor = false))

        assertEquals("Srimoney's Pixel", resolveDefaultDeviceName("  Srimoney's\u202e Pixel  ", "Pixel 8"))
        assertEquals("SM-X910", resolveDefaultDeviceName("   \u0007 ", "SM-X910"))
        assertEquals("Android", resolveDefaultDeviceName(null, ""))
        val longName = "A".repeat(80)
        assertEquals(63, resolveDefaultDeviceName(longName, null).toByteArray(Charsets.UTF_8).size)
        val emojiName = "😀".repeat(20) // 4 bytes each
        val cappedEmoji = resolveDefaultDeviceName(emojiName, null)
        assertTrue(cappedEmoji.toByteArray(Charsets.UTF_8).size <= 63)
    }

    @Test
    fun mergesSavedAndEngineReceivedWithoutDuplicates() {
        val saved = HomeReceived(
            transferKey = "k-0",
            name = "photo.jpg",
            path = "inbox/p/k-0/photo.jpg",
            kind = "file",
            size = 100,
            sender = "Pixel",
            received = "2026-01-01T10:00:00Z",
            digest = "a".repeat(64),
            savedUri = "content://media/external_primary/downloads/1",
        )
        val liveDup = saved.copy(savedUri = "")
        val textItem = HomeReceived(
            transferKey = "t-0",
            name = "text.txt",
            path = "inbox/p/t-0/text.txt",
            kind = "text",
            size = 5,
            sender = "Pixel",
            received = "2026-01-01T11:00:00Z",
            digest = "b".repeat(64),
        )
        val merged = mergeReceivedItems(listOf(liveDup, textItem), listOf(saved), emptySet())
        assertEquals(2, merged.size)
        assertEquals(textItem.rowKey, merged[0].rowKey)
        assertEquals(saved.savedUri, merged[1].savedUri)

        val filtered = mergeReceivedItems(listOf(liveDup, textItem), listOf(saved), setOf(saved.rowKey))
        assertEquals(1, filtered.size)
        assertEquals(textItem.rowKey, filtered[0].rowKey)
    }

    @Test
    fun deduplicatesResentFileAtSameLocation() {
        val uri = "content://com.example.docs/tree/medrop/document/photo.jpg"
        val older = HomeReceived(
            transferKey = "p-j1-0",
            name = "photo.jpg",
            path = "inbox/p/j1-0/photo.jpg",
            kind = "file",
            size = 100,
            sender = "Mac",
            received = "2026-01-01T10:00:00Z",
            digest = "a".repeat(64),
            savedUri = uri,
        )
        val newer = older.copy(
            transferKey = "p-j2-0",
            path = "inbox/p/j2-0/photo.jpg",
            received = "2026-01-01T10:05:00Z",
        )
        val renamed = older.copy(
            transferKey = "p-j3-0",
            path = "inbox/p/j3-0/photo.jpg",
            received = "2026-01-01T10:02:00Z",
            savedUri = "content://com.example.docs/tree/medrop/document/photo%20(1).jpg",
        )
        val merged = mergeReceivedItems(emptyList(), listOf(older, renamed, newer), emptySet())
        assertEquals(listOf(newer.rowKey, renamed.rowKey), merged.map { it.rowKey })

        // Hiding the older entry must not suppress the newer resend at the same URI.
        val afterHideOlder = mergeReceivedItems(emptyList(), listOf(older, newer), setOf(older.rowKey))
        assertEquals(listOf(newer.rowKey), afterHideOlder.map { it.rowKey })

        // Same path without savedUri (engine fallback) also keeps only the newest entry.
        val engOld = older.copy(path = "/sdcard/Download/photo.jpg", savedUri = "")
        val engNew = newer.copy(path = "/sdcard/Download/photo.jpg", savedUri = "")
        assertEquals(listOf(engNew.rowKey), mergeReceivedItems(listOf(engOld, engNew), emptyList(), emptySet()).map { it.rowKey })
    }

    @Test
    fun prunesOnlyDefinitelyDeletedSavedItems() {
        val exists = HomeReceived("k1", "keep.jpg", "inbox/p/k1/keep.jpg", "file", 10, "Pixel", "2026-01-01T10:00:00Z", savedUri = "content://media/downloads/1")
        val gone = exists.copy(transferKey = "k2", name = "deleted.jpg", savedUri = "content://media/downloads/2")
        val unknown = exists.copy(transferKey = "k3", name = "sd-card.jpg", savedUri = "content://media/downloads/3")
        val text = exists.copy(transferKey = "k4", name = "text.txt", kind = "text", savedUri = "")

        val (kept, removed) = pruneMissingSavedItems(listOf(exists, gone, unknown, text)) { item ->
            when (item.transferKey) {
                "k2" -> SavedExistence.GONE
                "k3" -> SavedExistence.UNKNOWN
                else -> SavedExistence.EXISTS
            }
        }
        assertTrue(removed)
        assertEquals(listOf("k1", "k3", "k4"), kept.map { it.transferKey })

        val (keptUnknown, removedUnknown) = pruneMissingSavedItems(listOf(unknown)) { SavedExistence.UNKNOWN }
        assertFalse(removedUnknown)
        assertEquals(1, keptUnknown.size)

        // Complete decision table for SAF document existence with tree root check.
        assertEquals(SavedExistence.EXISTS, resolveDocumentExistence(documentHasRow = true, treeRootAccessible = true))
        assertEquals(SavedExistence.EXISTS, resolveDocumentExistence(documentHasRow = true, treeRootAccessible = false))
        assertEquals(SavedExistence.EXISTS, resolveDocumentExistence(documentHasRow = true, treeRootAccessible = null))
        assertEquals(SavedExistence.GONE, resolveDocumentExistence(documentHasRow = false, treeRootAccessible = true))
        assertEquals(SavedExistence.UNKNOWN, resolveDocumentExistence(documentHasRow = false, treeRootAccessible = false))
        assertEquals(SavedExistence.UNKNOWN, resolveDocumentExistence(documentHasRow = false, treeRootAccessible = null))
    }

    @Test
    fun groupsReceivedTransfersByJob() {
        val items = listOf(
            HomeReceived("abc-0", "one.jpg", "inbox/abc-0/one.jpg", "file", 10, "Alice", "2026-01-01T10:00:00Z"),
            HomeReceived("abc-1", "two.jpg", "inbox/abc-1/two.jpg", "file", 20, "Alice", "2026-01-01T10:00:00Z"),
            HomeReceived("txt-0", "text.txt", "inbox/txt-0/text.txt", "text", 5, "Alice", "2026-01-01T10:01:00Z"),
            HomeReceived("txt-1", "text.txt", "inbox/txt-1/text.txt", "text", 5, "Alice", "2026-01-01T10:02:00Z"),
        )
        val groups = groupReceivedTransfers(items)
        assertEquals(3, groups.size)
        assertEquals(2, groups[0].items.size)
        assertEquals("abc", groups[0].key)
    }

    @Test
    fun mergesNearbyAndExcludesSelfAndPaired() {
        val merged = mergeNearbyDevices(
            engineNearby = listOf(HomeNearby("Desk\u202e", "192.168.1.10:49821")),
            nsdCandidates = listOf(
                HomeNearby("Desk dup", "192.168.1.10:49821"),
                HomeNearby("Self", "192.168.1.2:49821"),
                HomeNearby("Paired", "192.168.1.3:49821"),
                HomeNearby("Pixel", "192.168.1.4:49821"),
            ),
            selfAddresses = setOf("192.168.1.2:49821"),
            pairedAddresses = setOf("192.168.1.3:49821"),
        )
        assertEquals(2, merged.size)
        assertEquals("Desk", merged[0].name)
        assertEquals("Pixel", merged[1].name)
    }

    @Test
    fun filtersAndroidLocalNetworksStrictly() {
        val filtered = filterAndroidLocalNetworks(
            listOf(
                AndroidNetCandidate("wlan0", "192.168.1.50", prefix = 24, isWifi = true),
                AndroidNetCandidate("eth0", "10.0.0.4", prefix = 16, isEthernet = true),
                AndroidNetCandidate("ap0", "192.168.43.1", prefix = 24, isHotspot = true),
                AndroidNetCandidate("tun0", "100.88.1.2", prefix = 32, isVpn = true),
                AndroidNetCandidate("wlan1", "192.168.9.1", prefix = 7, isWifi = true),
                AndroidNetCandidate("wlan2", "192.168.9.2", prefix = 33, isWifi = true),
                AndroidNetCandidate("wlan3", "192.168.9.3", prefix = 0, isWifi = true),
                AndroidNetCandidate("tun1", "10.8.0.2", prefix = 24, isVpn = true),
                AndroidNetCandidate("rmnet_data0", "10.10.10.1", prefix = 30, isCellular = true),
                AndroidNetCandidate("wlan0", "203.0.113.9", prefix = 24, isWifi = true),
                AndroidNetCandidate("wlan0", "100.88.1.9", prefix = 24, isWifi = true),
                AndroidNetCandidate("wlan0", "fe80::1", prefix = 64, isWifi = true),
                AndroidNetCandidate("docker0", "172.17.0.1", prefix = 16, isEthernet = true),
                AndroidNetCandidate("wlan0", "192.168.1.50", prefix = 24, isWifi = true),
            ),
        )
        assertEquals(
            listOf(
                LocalNetEntry("lan", "wlan0", "192.168.1.50", 24),
                LocalNetEntry("lan", "eth0", "10.0.0.4", 16),
                LocalNetEntry("lan", "ap0", "192.168.43.1", 24),
                LocalNetEntry("mesh", "tun0", "100.88.1.2", 32),
            ),
            filtered,
        )
    }

    @Test
    fun keepsOnlyTailscaleOnMobileData() {
        val filtered = filterAndroidLocalNetworks(
            listOf(
                AndroidNetCandidate("rmnet_data0", "100.70.0.1", prefix = 30, isCellular = true),
                AndroidNetCandidate("ccinet0", "10.20.0.2", prefix = 24, isCellular = true),
                AndroidNetCandidate("tun1", "10.8.0.2", prefix = 24, isVpn = true, isCellular = true),
                AndroidNetCandidate("tun0", "100.88.1.2", prefix = 32, isVpn = true, isCellular = true),
            ),
        )
        assertEquals(listOf(LocalNetEntry("mesh", "tun0", "100.88.1.2", 32)), filtered)
    }

    @Test
    fun numbersDuplicateSanitizedFilenames() {
        val used = mutableSetOf<String>()
        val first = uniqueSanitizedFilename("a_", used)
        used.add(first)
        val second = uniqueSanitizedFilename("a_", used)
        used.add(second)
        val third = uniqueSanitizedFilename("a_", used)
        assertEquals("a_", first)
        assertEquals("a_ (1)", second)
        assertEquals("a_ (2)", third)

        val extUsed = mutableSetOf("photo_.jpg")
        assertEquals("photo_ (1).jpg", uniqueSanitizedFilename("photo_.jpg", extUsed))
        assertEquals("other.jpg", uniqueSanitizedFilename("other.jpg", extUsed))
    }

    @Test
    fun formatsValuesAndValidatesHelpers() {
        assertEquals("123 456", formatPairCode("123456"))
        assertEquals("0 B", formatByteSize(0))
        assertEquals("4.1 KB", formatByteSize(4100))
        assertEquals("1 file", countLabel(1, "file"))
        assertEquals("3 files", countLabel(3, "file"))
        assertEquals("12 s left", formatEta(11.1))
        assertEquals("2 min left", formatEta(90.0))
        assertEquals("Can’t reach it. Use the same Wi-Fi, or Tailscale on both", pairProblemText("not reachable"))
        assertEquals("Same code on both?", pairingStatusText("compare"))
        assertFalse(needsLocalNetworkPermission(36))
        assertTrue(needsLocalNetworkPermission(37))
        assertTrue(isMediaFilename("photo.JPG"))
        assertTrue(isVideoFilename("clip.mp4"))
        assertFalse(isMediaFilename("doc.pdf"))

        val now = Instant.parse("2026-01-10T12:00:00Z").toEpochMilli()
        assertEquals("now", formatRelativeTime("2026-01-10T11:59:40Z", now, ZoneOffset.UTC))
        assertEquals("5 min ago", formatRelativeTime("2026-01-10T11:55:00Z", now, ZoneOffset.UTC))
        assertEquals("yesterday", formatRelativeTime("2026-01-09T11:55:00Z", now, ZoneOffset.UTC))

        val pin = "a".repeat(64)
        assertEquals(pin, extractDirectShareFingerprint("peer-$pin"))
        assertNull(extractDirectShareFingerprint("peer-nothex"))
        assertTrue(isSafeHexId(pin))
        assertFalse(isSafeHexId("1234"))
        assertEquals(incomingNotificationId(pin), incomingNotificationId(pin))
        assertTrue(incomingNotificationId(pin) >= 3000)
        assertTrue(receivedNotificationId("k-0") >= 10_000)
    }

    @Test
    fun firstLineSkipsBlankLinesAndHiddenCharacters() {
        assertEquals("hello there", firstLineOf("\n  \n\u202E hello there \nsecond"))
        assertEquals("", firstLineOf(" \n\t"))
        assertEquals(200, firstLineOf("a".repeat(5000)).length)
    }

    @Test
    fun saysWhatAPhoneOnThePageIsGetting() {
        assertEquals("iPhone opened the page", HomeGuestPhone("iPhone").line)
        assertEquals("iPhone is getting a.jpg · 40%", HomeGuestPhone("iPhone", "a.jpg", 40).line)
        assertEquals("Sent a.jpg to iPhone", HomeGuestPhone("iPhone", "a.jpg", 100).line)
    }

    @Test
    fun parsesGuestNetworksSafely() {
        assertEquals("lan", parseGuestNetwork("lan"))
        assertEquals("mesh", parseGuestNetwork(" MESH "))
        assertEquals("direct", parseGuestNetwork("direct"))
        assertEquals("", parseGuestNetwork("null"))
        assertEquals("", parseGuestNetwork("wan"))
        assertEquals("", parseGuestNetwork(""))

        assertEquals(
            listOf("lan", "mesh"),
            parseGuestNetworks(listOf("lan", "lan", "wan", "MESH", " null ", "")),
        )
        assertEquals(listOf("lan"), parseGuestNetworks(listOf("LAN")))
        assertEquals(emptyList<String>(), parseGuestNetworks(emptyList()))

        val guest = HomeGuest(url = "http://192.168.1.5:1234/abc")
        assertEquals("", guest.network)
        assertEquals(emptyList<String>(), guest.networks)
    }

    @Test
    fun sameSubnetComparesOnlyThePrefix() {
        fun ip(text: String) = java.net.InetAddress.getByName(text)
        assertEquals(true, sameSubnet(ip("192.168.43.1"), ip("192.168.43.77"), 24))
        assertEquals(false, sameSubnet(ip("192.168.43.1"), ip("192.168.44.1"), 24))
        assertEquals(true, sameSubnet(ip("10.16.0.1"), ip("10.31.2.3"), 12))
        assertEquals(false, sameSubnet(ip("10.16.0.1"), ip("::1"), 12))
    }

    @Test
    fun savedTapSpotIsBoundedAndNonsenseIsIgnored() {
        assertEquals(androidx.compose.ui.geometry.Offset(0.4f, 0.3f), parseTapSpot("0.4,0.3"))
        assertEquals(androidx.compose.ui.geometry.Offset(0.9f, 0.05f), parseTapSpot("7,-1"))
        for (bad in listOf("", "1", "a,b", "NaN,0.5", "1,2,3")) assertEquals(null, parseTapSpot(bad))
    }

    @Test
    fun bothPhonesOfATapWorkOutTheSameLink() {
        val a = LinkKey.ofTap("aa", "bb")
        assertEquals(a, LinkKey.ofTap("bb", "aa"))
        assertEquals(false, a == LinkKey.ofTap("aa", "bc"))
        assertEquals(true, a.name.length <= 32)
        val card = "deviceshare://pair?v=1&wifi=" + java.net.URLEncoder.encode(a.wire, "UTF-8") + "&name=x"
        assertEquals(a, LinkKey.inCard(card))
        assertEquals(null, LinkKey.inCard("deviceshare://pair?v=1&wifi=Home%3Apassword1"))
        assertEquals(null, LinkKey.inCard("deviceshare://pair?v=1"))
    }

    @Test
    fun onlyTheTouchedPhoneSkipsTheDigits() {
        val meet = TapMeet(pin = "aa", name = "Moto", at = 0L, yes = true, oldPairing = "before")
        val pairing = HomePairing(id = "1", name = "Moto", state = "waiting", fingerprint = "aa")
        assertEquals(pairing, meet.pairing(pairing))
        assertEquals(null, meet.pairing(pairing.copy(fingerprint = "bb")))
        assertEquals(null, meet.pairing(pairing.copy(fingerprint = "")))
        assertEquals(null, meet.pairing(pairing.copy(id = "before")))
        assertEquals(null, meet.copy(pin = "").pairing(pairing.copy(fingerprint = "")))
        assertEquals("Waiting for them to tap Connect", tapMeetStatus(meet, pairing))
        assertEquals("Connecting", tapMeetStatus(meet, null))
        assertEquals("", tapMeetStatus(meet.copy(yes = false), pairing))
    }
}
