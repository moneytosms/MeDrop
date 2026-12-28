package dev.deviceshare.android

import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class NfcTapProtocolTest {
    private val pinA = "1a".repeat(32)
    private val pinB = "2b".repeat(32)
    private val pinC = "3c".repeat(32)
    private val nonce1 = "a1".repeat(16)
    private val nonce2 = "b2".repeat(16)
    private val now = 1_735_200_000L

    private fun card(name: String = "Pixel", addr: String = "192.168.1.10:49821", pin: String = pinA): String =
        "deviceshare://pair?v=1&name=$name&addr=$addr&sha256=$pin"

    @Test
    fun payloadRoundTripsAndChunksShortApdus() {
        val longName = "A".repeat(95)
        val rawCard = card(name = longName, addr = "192.168.1.10:49821", pin = pinA)
        val addrs = listOf(
            "192.168.1.10:49821",
            "100.64.0.4:49821",
            "8.8.8.8:49821", // public address must be filtered out on encode
            "127.0.0.1:49821", // loopback must be filtered out on encode
        )
        val encoded = NfcTapProtocol.encodePayload(rawCard, addrs, nonce1, now)
        assertTrue(encoded.size > NfcTapProtocol.MAX_CHUNK_BYTES)
        val chunks = NfcTapProtocol.chunkPayload(encoded)
        assertTrue(chunks.size >= 2)
        assertTrue(chunks.all { it.size <= NfcTapProtocol.MAX_CHUNK_BYTES })

        val parsed = NfcTapProtocol.parsePayload(encoded, nowSec = now, ownFingerprint = pinB)
        assertTrue(parsed is NfcTapProtocol.ParseResult.Ok)
        val value = (parsed as NfcTapProtocol.ParseResult.Ok).value
        assertEquals(longName, value.card.name)
        assertEquals(pinA, value.card.fingerprint)
        assertEquals(listOf("192.168.1.10:49821", "100.64.0.4:49821"), value.candidates)
        assertEquals(nonce1, value.nonce)
        assertEquals(now, value.timestampSec)
    }

    @Test
    fun rejectsHostileApduFrames() {
        assertNull(NfcTapProtocol.parseCommandApdu(null))
        assertNull(NfcTapProtocol.parseCommandApdu(byteArrayOf()))
        assertNull(NfcTapProtocol.parseCommandApdu(byteArrayOf(0x00, 0xA4.toByte(), 0x04)))
        assertNull(NfcTapProtocol.parseCommandApdu(ByteArray(262)))
        // Extended-length APDU marker (Lc == 0 with trailing bytes)
        assertNull(NfcTapProtocol.parseCommandApdu(byteArrayOf(0x80.toByte(), 0xDA.toByte(), 0x00, 0x01, 0x00, 0x01, 0x02)))
        // Truncated data vs Lc
        assertNull(NfcTapProtocol.parseCommandApdu(byteArrayOf(0x80.toByte(), 0xDA.toByte(), 0x00, 0x01, 0x05, 0x01, 0x02)))
        // Trailing garbage beyond Lc + Le
        assertNull(NfcTapProtocol.parseCommandApdu(byteArrayOf(0x80.toByte(), 0xDA.toByte(), 0x00, 0x01, 0x01, 0xAA.toByte(), 0x00, 0x00)))

        val select = NfcTapProtocol.buildSelectApdu()
        val parsedSelect = NfcTapProtocol.parseCommandApdu(select)
        assertNotNull(parsedSelect)
        assertTrue(NfcTapProtocol.isSelectForMeDrop(parsedSelect!!))

        val wrongAid = select.copyOf().also { it[5] = 0xFF.toByte() }
        assertFalse(NfcTapProtocol.isSelectForMeDrop(NfcTapProtocol.parseCommandApdu(wrongAid)!!))
    }

    @Test
    fun rejectsHostilePayloadsAndCards() {
        val valid = NfcTapProtocol.encodePayload(card(), listOf("192.168.1.10:49821"), nonce1, now)
        val cases = listOf(
            null,
            byteArrayOf(),
            ByteArray(NfcTapProtocol.MAX_PAYLOAD_BYTES + 1) { 'a'.code.toByte() },
            valid.dropLast(1).toByteArray(), // missing trailing newline
            ("v=2\ncard=${card()}\nnonce=$nonce1\nts=$now\n").toByteArray(Charsets.US_ASCII),
            ("v=1\nv=1\ncard=${card()}\nnonce=$nonce1\nts=$now\n").toByteArray(Charsets.US_ASCII),
            ("v=1\nextra=1\ncard=${card()}\nnonce=$nonce1\nts=$now\n").toByteArray(Charsets.US_ASCII),
            ("v=1\ncard=${card()}\nnonce=${nonce1.uppercase()}\nts=$now\n").toByteArray(Charsets.US_ASCII),
            ("v=1\ncard=${card()}\nnonce=short\nts=$now\n").toByteArray(Charsets.US_ASCII),
            ("v=1\ncard=${card()}\nnonce=$nonce1\nts=0$now\n").toByteArray(Charsets.US_ASCII),
            ("v=1\ncard=${card()}\nnonce=$nonce1\nts=-5\n").toByteArray(Charsets.US_ASCII),
            ("v=1\ncard=${card()}\naddrs=8.8.8.8:49821\nnonce=$nonce1\nts=$now\n").toByteArray(Charsets.US_ASCII),
            ("v=1\ncard=${card()}\naddrs=192.168.1.10:49821,\nnonce=$nonce1\nts=$now\n").toByteArray(Charsets.US_ASCII),
            ("v=1\ncard=${card()}\naddrs=${(1..8).joinToString(",") { "192.168.1.$it:49821" }}\nnonce=$nonce1\nts=$now\n").toByteArray(Charsets.US_ASCII),
            ("v=1\ncard=${card()}\u0000\nnonce=$nonce1\nts=$now\n").toByteArray(Charsets.US_ASCII),
            ("v=1\ncard=https://example.com/?v=1&name=a&addr=192.168.1.1:49821&sha256=$pinA\nnonce=$nonce1\nts=$now\n").toByteArray(Charsets.US_ASCII),
            ("v=1\ncard=deviceshare://pair?v=1&name=a&addr=192.168.1.1:49821&sha256=${pinA.uppercase()}\nnonce=$nonce1\nts=$now\n").toByteArray(Charsets.US_ASCII),
            ("v=1\ncard=deviceshare://pair?v=1&name=a&addr=192.168.1.1:49821&sha256=$pinA#frag\nnonce=$nonce1\nts=$now\n").toByteArray(Charsets.US_ASCII),
            ("v=1\ncard=deviceshare://pair?v=1&name=a&addr=0.0.0.0:49821&sha256=$pinA\nnonce=$nonce1\nts=$now\n").toByteArray(Charsets.US_ASCII),
            ("v=1\ncard=deviceshare://pair?v=1&name=a%20%E2%80%AEb&addr=192.168.1.1:49821&sha256=$pinA\nnonce=$nonce1\nts=$now\n").toByteArray(Charsets.US_ASCII),
        )
        for (bad in cases) {
            val res = NfcTapProtocol.parsePayload(bad, nowSec = now)
            assertTrue("Expected failure for input: ${bad?.decodeToString()}", res is NfcTapProtocol.ParseResult.Err)
        }
    }

    @Test
    fun enforcesExpiryReplaySelfTapAndWrongDevice() {
        val raw = NfcTapProtocol.encodePayload(card(pin = pinA), emptyList(), nonce1, now)
        val cache = NfcReplayCache(maxEntries = 2, ttlSeconds = 60L)

        // Boundary OK
        assertTrue(NfcTapProtocol.parsePayload(raw, nowSec = now + 30L) is NfcTapProtocol.ParseResult.Ok)
        assertTrue(NfcTapProtocol.parsePayload(raw, nowSec = now - 15L) is NfcTapProtocol.ParseResult.Ok)

        // Expired past & future
        assertEquals(
            NfcTapProtocol.RejectReason.EXPIRED,
            (NfcTapProtocol.parsePayload(raw, nowSec = now + 31L) as NfcTapProtocol.ParseResult.Err).reason,
        )
        assertEquals(
            NfcTapProtocol.RejectReason.EXPIRED,
            (NfcTapProtocol.parsePayload(raw, nowSec = now - 16L) as NfcTapProtocol.ParseResult.Err).reason,
        )

        // Self tap
        assertEquals(
            NfcTapProtocol.RejectReason.SELF_TAP,
            (NfcTapProtocol.parsePayload(raw, nowSec = now, ownFingerprint = pinA) as NfcTapProtocol.ParseResult.Err).reason,
        )

        // Wrong device
        assertEquals(
            NfcTapProtocol.RejectReason.WRONG_DEVICE,
            (NfcTapProtocol.parsePayload(raw, nowSec = now, ownFingerprint = pinB, expectedFingerprint = pinC) as NfcTapProtocol.ParseResult.Err).reason,
        )

        // Replay blocked
        assertTrue(NfcTapProtocol.parsePayload(raw, nowSec = now, ownFingerprint = pinB, replayCache = cache) is NfcTapProtocol.ParseResult.Ok)
        assertEquals(
            NfcTapProtocol.RejectReason.REPLAYED,
            (NfcTapProtocol.parsePayload(raw, nowSec = now, ownFingerprint = pinB, replayCache = cache) as NfcTapProtocol.ParseResult.Err).reason,
        )

        // Bounded cache eviction
        assertTrue(cache.markSeen(nonce2, now))
        assertTrue(cache.markSeen("c".repeat(32), now))
        assertEquals(2, cache.size())
        // TTL eviction
        assertTrue(cache.markSeen(nonce2, now + 61L))

        // Deterministic initiator tie-breaker
        assertTrue(NfcTapProtocol.shouldInitiatePair(pinA, pinB))
        assertFalse(NfcTapProtocol.shouldInitiatePair(pinB, pinA))
        assertFalse(NfcTapProtocol.shouldInitiatePair(pinA, pinA))
        assertFalse(NfcTapProtocol.shouldInitiatePair("bad", pinB))
    }

    @Test
    fun parsesStickerUrisStrictly() {
        val validId = NfcTapProtocol.generateStickerId()
        assertEquals(validId, NfcTapProtocol.parseStickerUri(NfcTapProtocol.buildStickerUri(validId)))
        val bad = listOf(
            null,
            "",
            "medrop://tag/",
            "medrop://tag/${validId.uppercase()}",
            "medrop://tag/${validId}0",
            "medrop://tag/${validId.dropLast(1)}",
            "medrop://tag/$validId?x=1",
            "medrop://tag/$validId#h",
            "medrop://tag/$validId/extra",
            "https://tag/$validId",
            "medrop://other/$validId",
            " medrop://tag/$validId",
            "medrop://tag/$validId ",
            "medrop://tag/${"g".repeat(32)}",
        )
        for (item in bad) {
            assertNull("Expected rejection for sticker URI: $item", NfcTapProtocol.parseStickerUri(item))
        }
    }

    @Test
    fun hceSessionHandlesGatingInterruptedTouchAndWrongDevice() {
        val session = NfcHceSession(clockSec = { now })
        val ownPayload = NfcTapProtocol.encodePayload(card(name = "PhoneB", pin = pinB), listOf("192.168.1.20:49821"), nonce2, now)
        val peerPayload = NfcTapProtocol.encodePayload(card(name = "A".repeat(95), pin = pinA), listOf("192.168.1.10:49821"), nonce1, now)
        val peerChunks = NfcTapProtocol.chunkPayload(peerPayload)
        assertTrue(peerChunks.size >= 2)
        val received = mutableListOf<NfcTapProtocol.TapPayload>()
        val rejected = mutableListOf<NfcTapProtocol.RejectReason>()

        // Refuses when locked / backgrounded / wrong screen
        assertArrayEquals(
            NfcTapProtocol.SW_FILE_NOT_FOUND,
            session.handleApdu(NfcTapProtocol.buildSelectApdu(), false, pinB, { ownPayload }, { received.add(it) }),
        )

        // Full select + read own card
        assertTrue(
            NfcTapProtocol.parseSelectResponse(
                session.handleApdu(NfcTapProtocol.buildSelectApdu(), true, pinB, { ownPayload }, { received.add(it) }),
            ),
        )
        val ownRead = java.io.ByteArrayOutputStream()
        val firstChunk = NfcTapProtocol.parseGetCardResponse(
            session.handleApdu(NfcTapProtocol.buildGetCardApdu(0), true, pinB, { ownPayload }, { received.add(it) }),
            expectedIndex = 0,
        )
        assertNotNull(firstChunk)
        ownRead.write(firstChunk!!.payload)
        for (idx in 1 until firstChunk.total) {
            val nextChunk = NfcTapProtocol.parseGetCardResponse(
                session.handleApdu(NfcTapProtocol.buildGetCardApdu(idx), true, pinB, { ownPayload }, { received.add(it) }),
                expectedIndex = idx,
            )
            assertNotNull(nextChunk)
            assertEquals(firstChunk.total, nextChunk!!.total)
            ownRead.write(nextChunk.payload)
        }
        assertEquals(ownPayload.decodeToString(), ownRead.toByteArray().decodeToString())

        // Out-of-order PUT_CARD chunk 1 without chunk 0 is rejected and resets state
        assertArrayEquals(
            NfcTapProtocol.SW_WRONG_DATA,
            session.handleApdu(
                NfcTapProtocol.buildPutCardApdu(1, peerChunks.size, peerChunks[1]),
                true,
                pinB,
                { ownPayload },
                { received.add(it) },
            ),
        )
        assertTrue(received.isEmpty())

        // Interrupted touch halfway: chunk 0 arrives, then phone pulls away (reset)
        assertTrue(NfcTapProtocol.parseSelectResponse(session.handleApdu(NfcTapProtocol.buildSelectApdu(), true, pinB, { ownPayload }, { received.add(it) })))
        assertArrayEquals(
            NfcTapProtocol.SW_OK,
            session.handleApdu(NfcTapProtocol.buildPutCardApdu(0, peerChunks.size, peerChunks[0]), true, pinB, { ownPayload }, { received.add(it) }),
        )
        session.reset()
        assertTrue(received.isEmpty())

        // Screen locks mid-exchange -> immediately refused
        assertTrue(NfcTapProtocol.parseSelectResponse(session.handleApdu(NfcTapProtocol.buildSelectApdu(), true, pinB, { ownPayload }, { received.add(it) })))
        assertArrayEquals(
            NfcTapProtocol.SW_CONDITIONS_NOT_SATISFIED,
            session.handleApdu(NfcTapProtocol.buildPutCardApdu(0, peerChunks.size, peerChunks[0]), false, pinB, { ownPayload }, { received.add(it) }),
        )

        // Fresh tap completes cleanly
        assertTrue(NfcTapProtocol.parseSelectResponse(session.handleApdu(NfcTapProtocol.buildSelectApdu(), true, pinB, { ownPayload }, { received.add(it) })))
        for (i in peerChunks.indices) {
            assertArrayEquals(
                NfcTapProtocol.SW_OK,
                session.handleApdu(
                    NfcTapProtocol.buildPutCardApdu(i, peerChunks.size, peerChunks[i]),
                    true,
                    pinB,
                    { ownPayload },
                    { received.add(it) },
                    { r, _ -> rejected.add(r) },
                ),
            )
        }
        assertEquals(1, received.size)
        assertEquals(pinA, received[0].card.fingerprint)

        // Replay of the exact same nonce is rejected
        assertTrue(NfcTapProtocol.parseSelectResponse(session.handleApdu(NfcTapProtocol.buildSelectApdu(), true, pinB, { ownPayload }, { received.add(it) })))
        for (i in 0 until peerChunks.lastIndex) {
            assertArrayEquals(
                NfcTapProtocol.SW_OK,
                session.handleApdu(NfcTapProtocol.buildPutCardApdu(i, peerChunks.size, peerChunks[i]), true, pinB, { ownPayload }, { received.add(it) }),
            )
        }
        assertArrayEquals(
            NfcTapProtocol.SW_WRONG_DATA,
            session.handleApdu(
                NfcTapProtocol.buildPutCardApdu(peerChunks.lastIndex, peerChunks.size, peerChunks.last()),
                true,
                pinB,
                { ownPayload },
                { received.add(it) },
                { r, _ -> rejected.add(r) },
            ),
        )
        assertEquals(listOf(NfcTapProtocol.RejectReason.REPLAYED), rejected)
        assertEquals(1, received.size)
    }

    @Test
    fun roleSwapperIsMostlyACardAndPausesDuringExchange() {
        val roles = mutableListOf<NfcRoleSwapper.Role>()
        val swapper = NfcRoleSwapper(nextRandomLong = { 0L }, onRoleChanged = { roles.add(it) })
        assertEquals(2000L, swapper.start(nowMs = 1000L))
        assertEquals(NfcRoleSwapper.Role.HCE, swapper.role)

        // An exchange that is under way is never cut off by a swap.
        swapper.holdForExchange(nowMs = 1500L, durationMs = 3000L)
        assertEquals(2700L, swapper.onTick(nowMs = 1800L))
        assertEquals(NfcRoleSwapper.Role.HCE, swapper.role)

        swapper.releaseExchange()
        assertEquals(500L, swapper.onTick(nowMs = 1900L))
        assertEquals(NfcRoleSwapper.Role.READER, swapper.role)
        assertEquals(2000L, swapper.onTick(nowMs = 2400L))

        swapper.stop()
        assertNull(swapper.onTick(nowMs = 5000L))
        assertEquals(listOf(NfcRoleSwapper.Role.HCE, NfcRoleSwapper.Role.READER, NfcRoleSwapper.Role.HCE), roles)
    }

    @Test
    fun tagSaysOnceThatItsWholeLinkWasRead() {
        val tag = requireNotNull(NfcNdefTag.of(NfcNdefTag.tapLink("http://192.168.1.4:5000/#key")))
        fun send(vararg bytes: Int) = tag.handle(
            requireNotNull(NfcTapProtocol.parseCommandApdu(ByteArray(bytes.size) { bytes[it].toByte() })), bytes.last(),
        )
        send(0x00, 0xA4, 0x00, 0x0C, 0x02, 0xE1, 0x03)
        send(0x00, 0xB0, 0x00, 0x00, 0x0F)
        assertFalse(tag.takeRead())
        send(0x00, 0xA4, 0x00, 0x0C, 0x02, 0xE1, 0x04)
        send(0x00, 0xB0, 0x00, 0x00, 0x02)
        assertFalse(tag.takeRead())
        val body = send(0x00, 0xB0, 0x00, 0x02, 0xFF)
        assertTrue(String(body, Charsets.US_ASCII).contains("192.168.1.4:5000/medrop#key"))
        assertTrue(tag.takeRead())
        assertFalse(tag.takeRead())
    }

    @Test
    fun multicastLockDecisionTable() {
        assertFalse(shouldHoldMulticastLock(screenVisible = false, serviceNeedsIt = false, hasLocalOrHotspotNetwork = true))
        assertFalse(shouldHoldMulticastLock(screenVisible = true, serviceNeedsIt = true, hasLocalOrHotspotNetwork = false))
        assertTrue(shouldHoldMulticastLock(screenVisible = true, serviceNeedsIt = false, hasLocalOrHotspotNetwork = true))
        assertTrue(shouldHoldMulticastLock(screenVisible = false, serviceNeedsIt = true, hasLocalOrHotspotNetwork = true))
        assertTrue(shouldHoldMulticastLock(screenVisible = true, serviceNeedsIt = true, hasLocalOrHotspotNetwork = true))
    }

    @Test
    fun filterAndroidLocalNetworksPreservesPositiveIndex() {
        val filtered = filterAndroidLocalNetworks(
            listOf(
                AndroidNetCandidate(interfaceName = "wlan0", address = "192.168.1.42", prefix = 24, index = 17, isWifi = true),
                AndroidNetCandidate(interfaceName = "ap0", address = "192.168.43.1", prefix = 24, index = -3, isHotspot = true),
            ),
        )
        assertEquals(
            listOf(
                LocalNetEntry("lan", "wlan0", "192.168.1.42", 24, 17),
                LocalNetEntry("lan", "ap0", "192.168.43.1", 24, 0),
            ),
            filtered,
        )
    }

    @Test
    fun aPlainReaderGetsTheWebLink() {
        val session = NfcHceSession()
        fun send(vararg bytes: Int): ByteArray = session.handleApdu(
            raw = ByteArray(bytes.size) { bytes[it].toByte() },
            isActiveAndUnlocked = true,
            ownFingerprint = "",
            outgoingPayloadProvider = { null },
            onPeerPayload = {},
            tapLink = { "https://example.com/a" },
        )
        val ok = NfcTapProtocol.SW_OK
        assertArrayEquals(ok, send(0x00, 0xA4, 0x04, 0x00, 0x07, 0xD2, 0x76, 0x00, 0x00, 0x85, 0x01, 0x01, 0x00))
        assertArrayEquals(ok, send(0x00, 0xA4, 0x00, 0x0C, 0x02, 0xE1, 0x03))
        assertEquals(17, send(0x00, 0xB0, 0x00, 0x00, 0x0F).size)
        assertArrayEquals(ok, send(0x00, 0xA4, 0x00, 0x0C, 0x02, 0xE1, 0x04))
        val length = send(0x00, 0xB0, 0x00, 0x00, 0x02)
        val message = send(0x00, 0xB0, 0x00, 0x02, length[1].toInt() and 0xFF)
        assertEquals(0x04, message[4].toInt())
        assertEquals("example.com/a", String(message, 5, message.size - 7, Charsets.US_ASCII))
    }
}
