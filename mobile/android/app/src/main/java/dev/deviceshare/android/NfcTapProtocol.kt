package dev.deviceshare.android

import java.net.Inet4Address
import java.net.Inet6Address
import java.net.InetAddress
import java.net.URLDecoder
import java.security.SecureRandom
import java.util.Locale

/**
 * Pure-JVM protocol for MeDrop phone-to-phone NFC tap and computer stickers.
 *
 * Phone-to-phone uses a private ISO 7816-4 AID and short APDUs (<= 200 B payload
 * per chunk, no extended-length APDUs). Payloads carry only the existing v1
 * pairing card plus untrusted address candidates, a short-lived timestamp, and
 * a one-time random nonce to block replay. It never grants trust on its own.
 */
internal object NfcTapProtocol {
    /** Proprietary AID: 0xF0 + ASCII "MeDrop" + version 0x01 (8 bytes). */
    val AID: ByteArray = byteArrayOf(
        0xF0.toByte(), 0x4D, 0x65, 0x44, 0x72, 0x6F, 0x70, 0x01,
    )

    const val PROTOCOL_VERSION: Byte = 0x01
    const val MAX_CHUNK_BYTES = 200
    const val MAX_CHUNKS = 8
    const val MAX_PAYLOAD_BYTES = 1600
    const val MAX_ADDR_CANDIDATES = 7
    const val MAX_CARD_LENGTH = 1024
    const val NONCE_BYTES = 16
    const val TAP_MAX_AGE_SECONDS = 30L
    const val TAP_MAX_FUTURE_SECONDS = 15L
    const val STICKER_SCHEME = "medrop"
    const val STICKER_HOST = "tag"
    const val APP_PACKAGE = "dev.deviceshare.android"

    // APDU instruction bytes
    const val CLA_ISO: Byte = 0x00
    const val CLA_MEDROP: Byte = 0x80.toByte()
    const val INS_SELECT: Byte = 0xA4.toByte()
    const val INS_GET_CARD: Byte = 0xCA.toByte()
    const val INS_PUT_CARD: Byte = 0xDA.toByte()

    // ISO 7816-4 status words
    val SW_OK: ByteArray = byteArrayOf(0x90.toByte(), 0x00)
    val SW_WRONG_LENGTH: ByteArray = byteArrayOf(0x67, 0x00)
    val SW_CONDITIONS_NOT_SATISFIED: ByteArray = byteArrayOf(0x69, 0x85.toByte())
    val SW_WRONG_DATA: ByteArray = byteArrayOf(0x6A, 0x80.toByte())
    val SW_FILE_NOT_FOUND: ByteArray = byteArrayOf(0x6A, 0x82.toByte())
    /** MeDrop is there but closed, and is opening now. */
    val SW_OPENING: ByteArray = byteArrayOf(0x6A, 0x88.toByte())
    val SW_WRONG_P1P2: ByteArray = byteArrayOf(0x6A, 0x86.toByte())
    val SW_INS_NOT_SUPPORTED: ByteArray = byteArrayOf(0x6D, 0x00)
    val SW_CLA_NOT_SUPPORTED: ByteArray = byteArrayOf(0x6E, 0x00)

    private val LOWER_HEX_32 = Regex("^[0-9a-f]{32}$")
    private val LOWER_HEX_64 = Regex("^[0-9a-f]{64}$")
    private val DECIMAL_POS = Regex("^[1-9][0-9]{0,11}$")
    private val ALLOWED_PAYLOAD_KEYS = setOf("v", "card", "addrs", "nonce", "ts")
    private val ALLOWED_CARD_KEYS = setOf("v", "name", "addr", "sha256")
    private val secureRandom = SecureRandom()

    data class ParsedPairCard(
        val name: String,
        val address: String,
        val fingerprint: String,
        val raw: String,
    )

    data class TapPayload(
        val card: ParsedPairCard,
        val candidates: List<String>,
        val nonce: String,
        val timestampSec: Long,
    )

    data class ApduCommand(
        val cla: Byte,
        val ins: Byte,
        val p1: Int,
        val p2: Int,
        val data: ByteArray,
    )

    data class ChunkResponse(
        val index: Int,
        val total: Int,
        val payload: ByteArray,
    )

    enum class RejectReason {
        MALFORMED,
        UNSUPPORTED_VERSION,
        EXPIRED,
        REPLAYED,
        SELF_TAP,
        WRONG_DEVICE,
    }

    sealed class ParseResult<out T> {
        data class Ok<T>(val value: T) : ParseResult<T>()
        data class Err(val reason: RejectReason, val detail: String) : ParseResult<Nothing>()
    }

    fun generateNonceHex(random: SecureRandom = secureRandom): String {
        val bytes = ByteArray(NONCE_BYTES)
        random.nextBytes(bytes)
        return bytes.toHexLower()
    }

    fun generateStickerId(random: SecureRandom = secureRandom): String {
        val bytes = ByteArray(NONCE_BYTES)
        random.nextBytes(bytes)
        return bytes.toHexLower()
    }

    fun isValidStickerId(id: String?): Boolean =
        id != null && LOWER_HEX_32.matches(id)

    fun buildStickerUri(stickerId: String): String {
        require(isValidStickerId(stickerId)) { "Invalid sticker ID" }
        return "$STICKER_SCHEME://$STICKER_HOST/$stickerId"
    }

    /**
     * Parses a sticker URI strictly. Accepts only `medrop://tag/<32 lowercase hex>`.
     * Rejects query strings, fragments, extra path segments, uppercase, or whitespace.
     */
    fun parseStickerUri(raw: String?): String? {
        if (raw == null || raw.length > 64) return null
        val prefix = "$STICKER_SCHEME://$STICKER_HOST/"
        if (!raw.startsWith(prefix)) return null
        val id = raw.removePrefix(prefix)
        return id.takeIf { LOWER_HEX_32.matches(it) }
    }

    /**
     * Validates a v1 `deviceshare://pair?v=1&name=...&addr=...&sha256=...` card.
     * Mirrors `internal/paircard.Parse` rules strictly.
     */
    fun parseV1PairCard(raw: String?): ParsedPairCard? {
        if (raw == null || raw.length > MAX_CARD_LENGTH) return null
        val text = raw.trim()
        if (text.isEmpty() || text.length != raw.length) return null
        if (text.any { it.code < 0x21 || it.code > 0x7e }) return null
        val prefix = "deviceshare://pair?"
        if (!text.startsWith(prefix) || text.contains('#')) return null
        val query = text.removePrefix(prefix)
        if (query.isEmpty() || query.contains('?')) return null
        val parts = query.split('&')
        if (parts.size != 4) return null
        val fields = HashMap<String, String>(4)
        for (part in parts) {
            val eq = part.indexOf('=')
            if (eq <= 0 || eq == part.length - 1 || part.indexOf('=', eq + 1) >= 0) return null
            val key = part.substring(0, eq)
            if (key !in ALLOWED_CARD_KEYS || fields.containsKey(key)) return null
            val decoded = runCatching {
                URLDecoder.decode(part.substring(eq + 1), Charsets.UTF_8.name())
            }.getOrNull() ?: return null
            fields[key] = decoded
        }
        if (fields["v"] != "1") return null
        val name = fields["name"] ?: return null
        if (name.isEmpty() || name.toByteArray(Charsets.UTF_8).size > 100 || name.trim() != name) return null
        if (cleanUntrustedText(name) != name) return null
        val pin = fields["sha256"] ?: return null
        if (!LOWER_HEX_64.matches(pin)) return null
        val addr = fields["addr"] ?: return null
        if (!isValidCardEndpoint(addr)) return null
        return ParsedPairCard(name = name, address = addr, fingerprint = pin, raw = text)
    }

    private fun isValidCardEndpoint(endpoint: String): Boolean {
        val host: String
        val portText: String
        if (endpoint.startsWith('[')) {
            val end = endpoint.indexOf(']')
            if (end < 0 || endpoint.getOrNull(end + 1) != ':') return false
            host = endpoint.substring(1, end)
            portText = endpoint.substring(end + 2)
        } else {
            val sep = endpoint.lastIndexOf(':')
            if (sep <= 0 || endpoint.indexOf(':') != sep) return false
            host = endpoint.substring(0, sep)
            portText = endpoint.substring(sep + 1)
        }
        if (host.isEmpty() || host.length > 253 || host.contains('%')) return false
        val port = portText.toIntOrNull() ?: return false
        if (port !in 1..65535 || port.toString() != portText) return false
        val isIpLiteral = host.contains(':') || host.all { it.isDigit() || it == '.' }
        return if (isIpLiteral) {
            if (host.contains(':') && host.any { it !in "0123456789abcdefABCDEF:." }) return false
            if (!host.contains(':') && parseIpv4Octets(host) == null) return false
            val addr = runCatching { InetAddress.getByName(host) }.getOrNull() ?: return false
            !addr.isAnyLocalAddress && !addr.isMulticastAddress &&
                (addr !is Inet4Address || addr.hostAddress != "255.255.255.255") &&
                (addr !is Inet6Address || addr.scopeId == 0)
        } else {
            val trimmed = host.removeSuffix(".")
            val labels = trimmed.split('.')
            labels.all { label ->
                label.isNotEmpty() && label.length <= 63 &&
                    label.first() != '-' && label.last() != '-' &&
                    label.all { it in 'a'..'z' || it in 'A'..'Z' || it in '0'..'9' || it == '-' }
            }
        }
    }

    fun encodePayload(
        cardRaw: String,
        candidates: List<String>,
        nonceHex: String,
        timestampSec: Long,
    ): ByteArray {
        val card = parseV1PairCard(cardRaw) ?: throw IllegalArgumentException("Invalid pairing card")
        require(LOWER_HEX_32.matches(nonceHex)) { "Invalid nonce" }
        require(timestampSec > 0L) { "Invalid timestamp" }
        val cleanAddrs = candidates
            .map { it.trim() }
            .filter { isPrivatePairEndpoint(it) }
            .distinct()
            .take(MAX_ADDR_CANDIDATES)
        val text = buildString {
            append("v=1\n")
            append("card=").append(card.raw).append('\n')
            if (cleanAddrs.isNotEmpty()) {
                append("addrs=").append(cleanAddrs.joinToString(",")).append('\n')
            }
            append("nonce=").append(nonceHex).append('\n')
            append("ts=").append(timestampSec).append('\n')
        }
        val bytes = text.toByteArray(Charsets.UTF_8)
        require(bytes.size <= MAX_PAYLOAD_BYTES) { "Tap payload too large" }
        return bytes
    }

    fun parsePayload(
        bytes: ByteArray?,
        nowSec: Long,
        ownFingerprint: String = "",
        replayCache: NfcReplayCache? = null,
        expectedFingerprint: String? = null,
    ): ParseResult<TapPayload> {
        if (bytes == null || bytes.isEmpty() || bytes.size > MAX_PAYLOAD_BYTES) {
            return ParseResult.Err(RejectReason.MALFORMED, "Invalid tap data")
        }
        if (bytes.any { b -> val v = b.toInt() and 0xFF; v != 0x0A && (v < 0x20 || v > 0x7E) }) {
            return ParseResult.Err(RejectReason.MALFORMED, "Invalid tap data")
        }
        val text = bytes.toString(Charsets.US_ASCII)
        if (!text.endsWith('\n')) {
            return ParseResult.Err(RejectReason.MALFORMED, "Invalid tap data")
        }
        val lines = text.dropLast(1).split('\n')
        if (lines.size !in 4..5) {
            return ParseResult.Err(RejectReason.MALFORMED, "Invalid tap data")
        }
        val fields = HashMap<String, String>(5)
        for (line in lines) {
            val eq = line.indexOf('=')
            if (eq <= 0 || eq == line.length - 1) {
                return ParseResult.Err(RejectReason.MALFORMED, "Invalid tap data")
            }
            val key = line.substring(0, eq)
            if (key !in ALLOWED_PAYLOAD_KEYS || fields.containsKey(key)) {
                return ParseResult.Err(RejectReason.MALFORMED, "Invalid tap data")
            }
            fields[key] = line.substring(eq + 1)
        }
        if (fields["v"] != "1") {
            return ParseResult.Err(RejectReason.UNSUPPORTED_VERSION, "Update MeDrop to tap with this phone")
        }
        val card = parseV1PairCard(fields["card"])
            ?: return ParseResult.Err(RejectReason.MALFORMED, "That tap isn’t from MeDrop")
        val nonce = fields["nonce"]
        if (nonce == null || !LOWER_HEX_32.matches(nonce)) {
            return ParseResult.Err(RejectReason.MALFORMED, "Invalid tap code")
        }
        val tsRaw = fields["ts"]
        if (tsRaw == null || !DECIMAL_POS.matches(tsRaw)) {
            return ParseResult.Err(RejectReason.MALFORMED, "Invalid tap time")
        }
        val ts = tsRaw.toLongOrNull()
            ?: return ParseResult.Err(RejectReason.MALFORMED, "Invalid tap time")
        val addrsRaw = fields["addrs"]
        val candidates = if (addrsRaw != null) {
            val split = addrsRaw.split(',')
            if (split.size > MAX_ADDR_CANDIDATES) {
                return ParseResult.Err(RejectReason.MALFORMED, "Too many addresses")
            }
            for (addr in split) {
                if (!isPrivatePairEndpoint(addr)) {
                    return ParseResult.Err(RejectReason.MALFORMED, "Invalid address in tap")
                }
            }
            split.distinct()
        } else {
            emptyList()
        }

        if (nowSec - ts > TAP_MAX_AGE_SECONDS || ts - nowSec > TAP_MAX_FUTURE_SECONDS) {
            return ParseResult.Err(RejectReason.EXPIRED, "Tap expired. Hold them together again")
        }
        if (ownFingerprint.isNotEmpty() && card.fingerprint == ownFingerprint.lowercase(Locale.ROOT)) {
            return ParseResult.Err(RejectReason.SELF_TAP, "That’s this phone")
        }
        if (!expectedFingerprint.isNullOrEmpty() &&
            card.fingerprint != expectedFingerprint.lowercase(Locale.ROOT)
        ) {
            return ParseResult.Err(RejectReason.WRONG_DEVICE, "A different device answered")
        }
        if (replayCache != null && !replayCache.markSeen(nonce, nowSec)) {
            return ParseResult.Err(RejectReason.REPLAYED, "Already used. Hold them together again")
        }
        return ParseResult.Ok(
            TapPayload(
                card = card,
                candidates = candidates,
                nonce = nonce,
                timestampSec = ts,
            ),
        )
    }

    /** Deterministic single-initiator rule so both unpaired phones do not race outgoing starts. */
    fun shouldInitiatePair(ownFingerprint: String, peerFingerprint: String): Boolean {
        val own = ownFingerprint.lowercase(Locale.ROOT)
        val peer = peerFingerprint.lowercase(Locale.ROOT)
        if (!LOWER_HEX_64.matches(own) || !LOWER_HEX_64.matches(peer) || own == peer) return false
        return own < peer
    }

    fun chunkPayload(payload: ByteArray): List<ByteArray> {
        require(payload.isNotEmpty() && payload.size <= MAX_PAYLOAD_BYTES) { "Invalid payload length" }
        val out = mutableListOf<ByteArray>()
        var offset = 0
        while (offset < payload.size) {
            val end = (offset + MAX_CHUNK_BYTES).coerceAtMost(payload.size)
            out.add(payload.copyOfRange(offset, end))
            offset = end
        }
        require(out.size <= MAX_CHUNKS) { "Too many chunks" }
        return out
    }

    fun buildSelectApdu(): ByteArray {
        val apdu = ByteArray(6 + AID.size)
        apdu[0] = CLA_ISO
        apdu[1] = INS_SELECT
        apdu[2] = 0x04
        apdu[3] = 0x00
        apdu[4] = AID.size.toByte()
        System.arraycopy(AID, 0, apdu, 5, AID.size)
        apdu[5 + AID.size] = 0x00
        return apdu
    }

    fun buildGetCardApdu(chunkIndex: Int): ByteArray {
        require(chunkIndex in 0 until MAX_CHUNKS)
        return byteArrayOf(CLA_MEDROP, INS_GET_CARD, 0x00, chunkIndex.toByte(), 0x00)
    }

    fun buildPutCardApdu(chunkIndex: Int, totalChunks: Int, chunk: ByteArray): ByteArray {
        require(chunkIndex in 0 until totalChunks && totalChunks in 1..MAX_CHUNKS)
        require(chunk.isNotEmpty() && chunk.size <= MAX_CHUNK_BYTES)
        val apdu = ByteArray(5 + chunk.size)
        apdu[0] = CLA_MEDROP
        apdu[1] = INS_PUT_CARD
        apdu[2] = chunkIndex.toByte()
        apdu[3] = totalChunks.toByte()
        apdu[4] = chunk.size.toByte()
        System.arraycopy(chunk, 0, apdu, 5, chunk.size)
        return apdu
    }

    /**
     * Parses a short ISO 7816-4 APDU strictly. Rejects extended-length APDUs,
     * truncated bodies, mismatched Lc, or trailing bytes.
     */
    fun parseCommandApdu(raw: ByteArray?): ApduCommand? {
        if (raw == null || raw.size < 4 || raw.size > 261) return null
        val cla = raw[0]
        val ins = raw[1]
        val p1 = raw[2].toInt() and 0xFF
        val p2 = raw[3].toInt() and 0xFF
        if (raw.size == 4) {
            return ApduCommand(cla, ins, p1, p2, ByteArray(0))
        }
        val l = raw[4].toInt() and 0xFF
        if (raw.size == 5) {
            // Case 2S: Le only (no command data)
            return ApduCommand(cla, ins, p1, p2, ByteArray(0))
        }
        if (l == 0) {
            // Extended-length marker (0x00) is rejected.
            return null
        }
        val dataEnd = 5 + l
        if (raw.size == dataEnd || raw.size == dataEnd + 1) {
            return ApduCommand(cla, ins, p1, p2, raw.copyOfRange(5, dataEnd))
        }
        return null
    }

    fun isSelectForMeDrop(cmd: ApduCommand): Boolean =
        cmd.cla == CLA_ISO &&
            cmd.ins == INS_SELECT &&
            cmd.p1 == 0x04 &&
            cmd.p2 == 0x00 &&
            cmd.data.contentEquals(AID)

    fun buildSelectOkResponse(): ByteArray =
        byteArrayOf(PROTOCOL_VERSION, 0x00, SW_OK[0], SW_OK[1])

    fun parseSelectResponse(raw: ByteArray?): Boolean {
        if (raw == null || raw.size < 4) return false
        if (!hasStatusOk(raw)) return false
        return raw[0] == PROTOCOL_VERSION
    }

    fun buildGetCardResponse(index: Int, total: Int, chunk: ByteArray): ByteArray {
        val out = ByteArray(2 + chunk.size + 2)
        out[0] = index.toByte()
        out[1] = total.toByte()
        System.arraycopy(chunk, 0, out, 2, chunk.size)
        out[out.size - 2] = SW_OK[0]
        out[out.size - 1] = SW_OK[1]
        return out
    }

    fun parseGetCardResponse(raw: ByteArray?, expectedIndex: Int): ChunkResponse? {
        if (raw == null || raw.size < 5 || !hasStatusOk(raw)) return null
        val index = raw[0].toInt() and 0xFF
        val total = raw[1].toInt() and 0xFF
        if (index != expectedIndex || total !in 1..MAX_CHUNKS || index >= total) return null
        val payload = raw.copyOfRange(2, raw.size - 2)
        if (payload.isEmpty() || payload.size > MAX_CHUNK_BYTES) return null
        return ChunkResponse(index, total, payload)
    }

    fun hasStatusOk(raw: ByteArray?): Boolean =
        raw != null && raw.size >= 2 &&
            raw[raw.size - 2] == SW_OK[0] &&
            raw[raw.size - 1] == SW_OK[1]

    private fun ByteArray.toHexLower(): String {
        val hex = "0123456789abcdef"
        val out = CharArray(size * 2)
        for (i in indices) {
            val v = this[i].toInt() and 0xFF
            out[i * 2] = hex[v ushr 4]
            out[i * 2 + 1] = hex[v and 0x0F]
        }
        return String(out)
    }
}

/** Bounded replay cache for short-lived NFC tap nonces. */
internal class NfcReplayCache(
    private val maxEntries: Int = 256,
    private val ttlSeconds: Long = 300L,
) {
    private val seen = LinkedHashMap<String, Long>()

    @Synchronized
    fun markSeen(nonce: String, nowSec: Long): Boolean {
        val it = seen.entries.iterator()
        while (it.hasNext()) {
            val entry = it.next()
            if (nowSec - entry.value > ttlSeconds || entry.value - nowSec > ttlSeconds) {
                it.remove()
            }
        }
        if (seen.containsKey(nonce)) return false
        while (seen.size >= maxEntries) {
            val first = seen.entries.iterator()
            if (first.hasNext()) {
                first.next()
                first.remove()
            } else {
                break
            }
        }
        seen[nonce] = nowSec
        return true
    }

    @Synchronized
    fun size(): Int = seen.size
}

/**
 * Stateful HCE APDU session handler, pure-JVM for thorough unit testing of
 * hostile inputs, out-of-order chunks, interrupted touches, and state gating.
 */
internal class NfcHceSession(
    private val replayCache: NfcReplayCache = NfcReplayCache(),
    private val clockSec: () -> Long = { System.currentTimeMillis() / 1000L },
) {
    private var selected = false
    private var outgoingChunks: List<ByteArray> = emptyList()
    private var incomingTotal = 0
    private var incomingNextIndex = 0
    private var incomingBuffer = ByteArray(0)
    private var tag: NfcNdefTag? = null

    @Synchronized
    fun reset() {
        tag = null
        selected = false
        outgoingChunks = emptyList()
        incomingTotal = 0
        incomingNextIndex = 0
        incomingBuffer = ByteArray(0)
    }

    @Synchronized
    fun handleApdu(
        raw: ByteArray?,
        isActiveAndUnlocked: Boolean,
        ownFingerprint: String,
        outgoingPayloadProvider: () -> ByteArray?,
        onPeerPayload: (NfcTapProtocol.TapPayload) -> Unit,
        onRejected: (NfcTapProtocol.RejectReason, String) -> Unit = { _, _ -> },
        tapLink: () -> String? = { null },
        onLinkRead: () -> Unit = {},
    ): ByteArray {
        val cmd = NfcTapProtocol.parseCommandApdu(raw)
            ?: return NfcTapProtocol.SW_WRONG_LENGTH
        if (NfcNdefTag.isSelect(cmd)) {
            reset()
            if (!isActiveAndUnlocked) return NfcTapProtocol.SW_FILE_NOT_FOUND
            tag = tapLink()?.let { NfcNdefTag.of(it) } ?: return NfcTapProtocol.SW_FILE_NOT_FOUND
            return NfcTapProtocol.SW_OK
        }
        val open = tag
        if (open != null && cmd.cla == NfcTapProtocol.CLA_ISO && isActiveAndUnlocked &&
            (cmd.ins == NfcNdefTag.INS_READ_BINARY || cmd.ins == NfcTapProtocol.INS_SELECT && cmd.p1 == 0x00)
        ) {
            val le = if (raw != null && raw.size == 5) raw[4].toInt() and 0xFF else 0
            return open.handle(cmd, le).also { if (open.takeRead()) onLinkRead() }
        }
        if (cmd.cla == NfcTapProtocol.CLA_ISO && cmd.ins == NfcTapProtocol.INS_SELECT) {
            reset()
            if (!NfcTapProtocol.isSelectForMeDrop(cmd)) {
                return NfcTapProtocol.SW_FILE_NOT_FOUND
            }
            if (!isActiveAndUnlocked) {
                return NfcTapProtocol.SW_FILE_NOT_FOUND
            }
            val payload = outgoingPayloadProvider()
            if (payload == null || payload.isEmpty() || payload.size > NfcTapProtocol.MAX_PAYLOAD_BYTES) {
                return NfcTapProtocol.SW_CONDITIONS_NOT_SATISFIED
            }
            val chunks = runCatching { NfcTapProtocol.chunkPayload(payload) }.getOrNull()
                ?: return NfcTapProtocol.SW_CONDITIONS_NOT_SATISFIED
            selected = true
            outgoingChunks = chunks
            return NfcTapProtocol.buildSelectOkResponse()
        }
        if (!selected || !isActiveAndUnlocked) {
            reset()
            return NfcTapProtocol.SW_CONDITIONS_NOT_SATISFIED
        }
        if (cmd.cla != NfcTapProtocol.CLA_MEDROP) {
            reset()
            return NfcTapProtocol.SW_CLA_NOT_SUPPORTED
        }
        return when (cmd.ins) {
            NfcTapProtocol.INS_GET_CARD -> handleGetCard(cmd)
            NfcTapProtocol.INS_PUT_CARD -> handlePutCard(cmd, ownFingerprint, onPeerPayload, onRejected)
            else -> {
                reset()
                NfcTapProtocol.SW_INS_NOT_SUPPORTED
            }
        }
    }

    private fun handleGetCard(cmd: NfcTapProtocol.ApduCommand): ByteArray {
        if (cmd.p1 != 0 || cmd.data.isNotEmpty()) {
            reset()
            return NfcTapProtocol.SW_WRONG_P1P2
        }
        val idx = cmd.p2
        if (idx !in outgoingChunks.indices) {
            reset()
            return NfcTapProtocol.SW_WRONG_P1P2
        }
        return NfcTapProtocol.buildGetCardResponse(idx, outgoingChunks.size, outgoingChunks[idx])
    }

    private fun handlePutCard(
        cmd: NfcTapProtocol.ApduCommand,
        ownFingerprint: String,
        onPeerPayload: (NfcTapProtocol.TapPayload) -> Unit,
        onRejected: (NfcTapProtocol.RejectReason, String) -> Unit,
    ): ByteArray {
        val idx = cmd.p1
        val total = cmd.p2
        if (total !in 1..NfcTapProtocol.MAX_CHUNKS || idx !in 0 until total ||
            cmd.data.isEmpty() || cmd.data.size > NfcTapProtocol.MAX_CHUNK_BYTES
        ) {
            reset()
            return NfcTapProtocol.SW_WRONG_DATA
        }
        if (idx == 0) {
            incomingTotal = total
            incomingNextIndex = 0
            incomingBuffer = ByteArray(0)
        } else if (total != incomingTotal || idx != incomingNextIndex) {
            reset()
            return NfcTapProtocol.SW_WRONG_DATA
        }
        val nextSize = incomingBuffer.size + cmd.data.size
        if (nextSize > NfcTapProtocol.MAX_PAYLOAD_BYTES) {
            reset()
            return NfcTapProtocol.SW_WRONG_LENGTH
        }
        val merged = ByteArray(nextSize)
        System.arraycopy(incomingBuffer, 0, merged, 0, incomingBuffer.size)
        System.arraycopy(cmd.data, 0, merged, incomingBuffer.size, cmd.data.size)
        incomingBuffer = merged
        incomingNextIndex++
        if (incomingNextIndex < incomingTotal) {
            return NfcTapProtocol.SW_OK
        }
        // Final chunk received: validate before acknowledging and emitting.
        val parsed = NfcTapProtocol.parsePayload(
            bytes = incomingBuffer,
            nowSec = clockSec(),
            ownFingerprint = ownFingerprint,
            replayCache = replayCache,
        )
        reset()
        return when (parsed) {
            is NfcTapProtocol.ParseResult.Ok -> {
                onPeerPayload(parsed.value)
                NfcTapProtocol.SW_OK
            }
            is NfcTapProtocol.ParseResult.Err -> {
                onRejected(parsed.reason, parsed.detail)
                NfcTapProtocol.SW_WRONG_DATA
            }
        }
    }
}

/**
 * Stays a card most of the time, because that is all an iPhone can see, with
 * short turns as a reader to find another MeDrop phone, open or closed. The
 * lengths vary so two phones do not keep taking the same turn.
 */
internal class NfcRoleSwapper(
    private val cardMs: LongRange = 2000L..3200L,
    private val readerMs: LongRange = 500L..700L,
    private val nextRandomLong: (bound: Long) -> Long = { bound ->
        (Math.random() * bound).toLong().coerceIn(0L, bound - 1L)
    },
    private val onRoleChanged: (Role) -> Unit,
) {
    enum class Role { READER, HCE }

    var role: Role = Role.HCE
        private set
    private var running = false
    private var heldUntilMs = 0L

    fun start(nowMs: Long, initialRole: Role? = null): Long {
        running = true
        heldUntilMs = 0L
        role = initialRole ?: Role.HCE
        onRoleChanged(role)
        return nextSwapDelayMs()
    }

    val isRunning get() = running

    fun stop() {
        running = false
        heldUntilMs = 0L
    }

    fun holdForExchange(nowMs: Long, durationMs: Long = 3_000L) {
        heldUntilMs = nowMs + durationMs
    }

    fun releaseExchange() {
        heldUntilMs = 0L
    }

    fun onTick(nowMs: Long): Long? {
        if (!running) return null
        if (nowMs < heldUntilMs) {
            return (heldUntilMs - nowMs).coerceAtLeast(100L)
        }
        role = if (role == Role.READER) Role.HCE else Role.READER
        onRoleChanged(role)
        return nextSwapDelayMs()
    }

    private fun nextSwapDelayMs(): Long {
        val turn = if (role == Role.READER) readerMs else cardMs
        return turn.first + nextRandomLong(turn.last - turn.first + 1L)
    }
}
