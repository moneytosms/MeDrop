package dev.deviceshare.android

import dev.deviceshare.android.desk.DeskColors
import dev.deviceshare.android.desk.DeskRect
import dev.deviceshare.android.desk.DeskThingKind
import dev.deviceshare.android.desk.changedCodeIndices
import dev.deviceshare.android.desk.computeDeskMetrics
import dev.deviceshare.android.desk.contrastRatio
import dev.deviceshare.android.desk.deskDropTargetIndex
import dev.deviceshare.android.desk.dragLeanDegrees
import dev.deviceshare.android.desk.extractWallGlowRgb
import dev.deviceshare.android.desk.formatCodeSlots
import dev.deviceshare.android.desk.naturalRestAngle
import dev.deviceshare.android.desk.thingKindFor
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class DeskUiTest {
    @Test
    fun deskPaletteMeetsWcagContrastMinimum() {
        val lightPairs = listOf(
            DeskColors.LIGHT_TEXT to DeskColors.LIGHT_WALL_TOP,
            DeskColors.LIGHT_TEXT to DeskColors.LIGHT_WALL_BOTTOM,
            DeskColors.LIGHT_TEXT to DeskColors.LIGHT_DESK_TOP,
            DeskColors.LIGHT_TEXT to DeskColors.LIGHT_DESK_BOTTOM,
            DeskColors.LIGHT_MUTED to DeskColors.LIGHT_WALL_TOP,
            DeskColors.LIGHT_MUTED to DeskColors.LIGHT_WALL_BOTTOM,
            DeskColors.LIGHT_MUTED to DeskColors.LIGHT_DESK_TOP,
            DeskColors.LIGHT_MUTED to DeskColors.LIGHT_DESK_BOTTOM,
        )
        for ((fg, bg) in lightPairs) {
            val ratio = contrastRatio(fg, bg)
            assertTrue("Light contrast $ratio below 4.5:1", ratio >= 4.5)
        }

        val darkPairs = listOf(
            DeskColors.DARK_TEXT to DeskColors.DARK_WALL_TOP,
            DeskColors.DARK_TEXT to DeskColors.DARK_WALL_BOTTOM,
            DeskColors.DARK_TEXT to DeskColors.DARK_DESK_TOP,
            DeskColors.DARK_TEXT to DeskColors.DARK_DESK_BOTTOM,
            DeskColors.DARK_MUTED to DeskColors.DARK_WALL_TOP,
            DeskColors.DARK_MUTED to DeskColors.DARK_WALL_BOTTOM,
            DeskColors.DARK_MUTED to DeskColors.DARK_DESK_TOP,
            DeskColors.DARK_MUTED to DeskColors.DARK_DESK_BOTTOM,
        )
        for ((fg, bg) in darkPairs) {
            val ratio = contrastRatio(fg, bg)
            assertTrue("Dark contrast $ratio below 4.5:1", ratio >= 4.5)
        }
    }

    @Test
    fun deskMetricsScaleDevicesAcrossPhoneTabletAndCount() {
        val phoneOne = computeDeskMetrics(390f, 844f, deviceCount = 1, shareMode = false)
        val phoneThree = computeDeskMetrics(390f, 844f, deviceCount = 3, shareMode = false)
        val phoneFive = computeDeskMetrics(390f, 844f, deviceCount = 5, shareMode = false)
        val phoneEight = computeDeskMetrics(390f, 844f, deviceCount = 8, shareMode = false)
        assertFalse(phoneOne.isWide)
        assertFalse(phoneOne.scrollSideways)
        assertTrue(phoneThree.deviceHeightDp > phoneFive.deviceHeightDp)
        assertTrue(phoneEight.scrollSideways)

        val tabletLand = computeDeskMetrics(1280f, 800f, deviceCount = 3, shareMode = false)
        assertTrue(tabletLand.isWide)
        assertTrue(tabletLand.isLandscape)
        assertFalse(tabletLand.scrollSideways)
        assertTrue(tabletLand.deviceHeightDp > phoneThree.deviceHeightDp)

        val sharePhone = computeDeskMetrics(390f, 844f, deviceCount = 2, shareMode = true)
        assertTrue(sharePhone.deskEdgeRatio < phoneOne.deskEdgeRatio)
    }

    @Test
    fun wallGlowFollowsPictureHueAndFallsBackWhenEmpty() {
        assertEquals(DeskColors.NEUTRAL_GLOW_LIGHT, extractWallGlowRgb(IntArray(0)))

        val warmPixels = IntArray(64) { 0xFFD97A55.toInt() }
        val coolPixels = IntArray(64) { 0xFF4F8FC4.toInt() }
        val warmGlow = extractWallGlowRgb(warmPixels)
        val coolGlow = extractWallGlowRgb(coolPixels)

        val warmR = (warmGlow ushr 16) and 0xFF
        val warmB = warmGlow and 0xFF
        val coolR = (coolGlow ushr 16) and 0xFF
        val coolB = coolGlow and 0xFF
        assertTrue("Warm image must yield red-dominant glow", warmR > warmB)
        assertTrue("Cool image must yield blue-dominant glow", coolB > coolR)
    }

    @Test
    fun dropTargetHitTestPicksClosestTargetWithinPadding() {
        val targets = listOf(
            DeskRect(0f, 0f, 100f, 200f),
            DeskRect(120f, 0f, 220f, 200f),
        )
        assertEquals(0, deskDropTargetIndex(50f, 100f, targets))
        assertEquals(1, deskDropTargetIndex(170f, 100f, targets))
        assertEquals(-1, deskDropTargetIndex(400f, 400f, targets))
        assertEquals(0, deskDropTargetIndex(108f, 100f, targets, pad = 16f))
    }

    @Test
    fun rollingCodeAndDragLeanHelpersBehavePredictably() {
        assertEquals(listOf('1', '2', '3', '4', '5', '6'), formatCodeSlots("123 456"))
        assertEquals(setOf(2, 5), changedCodeIndices("123456", "129450"))
        assertEquals(0f, dragLeanDegrees(50f))
        assertEquals(10f, dragLeanDegrees(50_000f))
        assertEquals(-10f, dragLeanDegrees(-50_000f))
    }

    @Test
    fun mapsReceivedKindsToPhysicalDeskThings() {
        assertEquals(DeskThingKind.Print, thingKindFor(HomeReceived("k1", "photo.jpg", "", "file", 10, "A", "")))
        assertEquals(DeskThingKind.Print, thingKindFor(HomeReceived("k2", "clip.mp4", "", "file", 10, "A", "")))
        assertEquals(DeskThingKind.Sheet, thingKindFor(HomeReceived("k3", "notes.pdf", "", "file", 10, "A", "")))
        assertEquals(DeskThingKind.Note, thingKindFor(HomeReceived("k4", "text.txt", "", "text", 10, "A", "")))
        assertEquals(DeskThingKind.Link, thingKindFor(HomeReceived("k5", "https://example.org", "", "url", 10, "A", "")))
        val angle = naturalRestAngle("same-key")
        assertTrue(angle in -5f..5f)
        assertEquals(angle, naturalRestAngle("same-key"))
    }

    @Test
    fun parsesV11LabelsAndLocalSendNearbyWithoutHidingBehindEmptyAddress() {
        val listeningOff = HomeListening(asked = true, on = false)
        val listeningOn = HomeListening(asked = true, on = true, reachable = true)
        assertEquals("off", resolveVisibility("", listeningOff))
        assertEquals("everyone", resolveVisibility("", listeningOn))
        assertEquals("mine", resolveVisibility("MINE", listeningOn))
        assertEquals("Everyone nearby", visibilityLabel("everyone"))
        assertEquals("My devices", visibilityLabel("mine"))
        assertEquals("Off", visibilityLabel("off"))

        assertEquals("", remoteStateLabel(HomeRemote(on = false, state = "off")))
        assertEquals("Ready", remoteStateLabel(HomeRemote(on = true, state = "ready")))
        assertEquals("Connecting", remoteStateLabel(HomeRemote(on = true, state = "connecting")))
        assertEquals("This network does not allow it", remoteStateLabel(HomeRemote(on = true, state = "blocked")))

        assertEquals("Keep both", conflictPolicyLabel("rename"))
        assertEquals("Replace", conflictPolicyLabel("overwrite"))
        assertEquals("Skip", conflictPolicyLabel("reject"))

        assertEquals("Nearby", viaLabel("lan"))
        assertEquals("Private network", viaLabel("mesh"))
        assertEquals("Over the internet", viaLabel("internet"))
        assertEquals("", viaLabel(""))

        val merged = mergeNearbyDevices(
            engineNearby = listOf(
                HomeNearby(name = "Pixel LS", address = "", app = "localsend", id = "ls-1"),
                HomeNearby(name = "Pixel LS dup", address = "", app = "localsend", id = "ls-1"),
                HomeNearby(name = "Tab LS", address = "", app = "localsend", id = "ls-2"),
            ),
            nsdCandidates = listOf(HomeNearby(name = "Mac", address = "192.168.1.5:49821")),
            selfAddresses = emptySet(),
            pairedAddresses = emptySet(),
        )
        assertEquals(3, merged.size)
        assertTrue(merged[0].isLocalSend)
        assertEquals("ls-1", merged[0].id)
        assertTrue(merged[1].isLocalSend)
        assertFalse(merged[2].isLocalSend)

        assertNull(parseGuestView("null"))
        assertEquals(HomeGuest(), HomeGuest())
    }
}
