package dev.deviceshare.android

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class SendPanelTest {
    private fun row(id: String, state: String, sent: Long = 0L, bytes: Long = 100L) =
        HomeSend(id = id, peer = "p", fingerprint = "f", kind = "file", name = "a", files = 1, bytes = bytes, sent = sent, state = state)

    @Test
    fun peerSendFollowsOnlyItsOwnFiles() {
        val send = PeerSend("Pixel", setOf("a", "b"), "f")
        assertEquals("Connected", peerSendStage(PeerSend("Pixel", pin = "f"), emptyList()).title)
        // Connected shows the device, a send shows the ring.
        assertEquals("Pixel", peerSendStage(PeerSend("Pixel", pin = "f"), emptyList()).connected)
        assertEquals("", peerSendStage(send, emptyList()).connected)
        assertEquals("Sending", peerSendStage(send, emptyList()).title)
        val moving = peerSendStage(send, listOf(row("a", "done"), row("b", "sending", 50), row("other", "failed")))
        assertEquals(0.75f, moving.fraction!!, 0.001f)
        assertFalse(moving.done || moving.failed || moving.stopsOnLeave)
        assertTrue(peerSendStage(send, listOf(row("a", "done"), row("b", "done"))).done)
        assertTrue(peerSendStage(send, listOf(row("a", "done"), row("b", "declined"))).failed)
        assertEquals("Waiting for them to accept", peerSendStage(send, listOf(row("a", "asking"), row("b", "waiting"))).title)
        assertEquals("Waiting for Pixel", peerSendStage(send, listOf(row("a", "waiting"))).title)
    }

    @Test
    fun pageIsSentOnlyWithEveryFile() {
        fun page(vararg phones: HomeGuestPhone, files: Int = 2) =
            HomeGuest(url = "http://x", files = List(files) { "f$it" }, phones = phones.toList())
        assertNull(pageSendStage(null, 0))
        assertNull(pageSendStage(page(), 1))
        assertTrue(pageSendStage(page(HomeGuestPhone("iPhone"), files = 0), 0)!!.canChoose)
        assertEquals("iPhone", pageSendStage(page(HomeGuestPhone("iPhone"), files = 0), 0)!!.connected)
        assertEquals(200, addCodeSizeDp(640))
        assertEquals(264, addCodeSizeDp(891))
        assertEquals(192, addCodeSizeDp(480))
        assertFalse(pageSendStage(page(HomeGuestPhone("iPhone"), files = 0), 1)!!.canChoose)
        val first = pageSendStage(page(HomeGuestPhone("iPhone", "f0", 100, 1)), 2)!!
        assertEquals(0.5f, first.fraction!!, 0.001f)
        assertFalse(first.done)
        assertTrue(first.stopsOnLeave)
        val second = pageSendStage(page(HomeGuestPhone("iPhone", "f1", 50, 1)), 2)!!
        assertEquals(0.75f, second.fraction!!, 0.001f)
        val all = pageSendStage(page(HomeGuestPhone("iPhone", "f1", 100, 2)), 2)!!
        assertTrue(all.done)
        assertFalse(all.stopsOnLeave)
        // Another phone still loading keeps it going.
        assertFalse(pageSendStage(page(HomeGuestPhone("iPhone", "f1", 100, 2), HomeGuestPhone("Android phone", "f0", 10, 0)), 2)!!.done)
    }

    @Test
    fun cleanupKeepsWhatIsStillNeeded() {
        val now = 100L * 24 * 60 * 60_000
        val hour = 60 * 60_000L
        fun kept(status: String?, age: Long): Boolean {
            val batch = OutboxBatch("/data/user/0/app/files/outbox/b1", now - age)
            // The engine may name the same folder by another path.
            val jobs = listOfNotNull(status?.let { OutboxJob(it, "/data/data/app/files/outbox/b1/a.jpg") }, OutboxJob("queued", "/data/data/app/files/outbox/b2/a.jpg"))
            return Outbox.removable(listOf(batch), jobs, now).isEmpty()
        }
        for (status in listOf("queued", "sending", "paused", "something new")) assertTrue(status, kept(status, 1000 * hour))
        for (status in listOf("failed", "cancelled")) {
            assertTrue(status, kept(status, 6 * 24 * hour))
            assertFalse(status, kept(status, 8 * 24 * hour))
        }
        for (status in listOf("complete", "expired", null)) {
            assertFalse("$status", kept(status, hour))
            assertTrue("$status just copied", kept(status, 60_000L))
        }
    }
}
