package dev.deviceshare.android

/**
 * The phone as a plain NFC tag (NFC Forum Type 4) holding one web link. A phone
 * without MeDrop opens it in its browser. It carries nothing else and grants no
 * trust.
 */
internal class NfcNdefTag private constructor(private val ndef: ByteArray) {
    private var file: ByteArray? = null
    private var read = false

    /** True once, after the other phone has read the whole link. */
    fun takeRead(): Boolean = read.also { read = false }

    /** Answers the file selects and reads that follow the application select. */
    fun handle(cmd: NfcTapProtocol.ApduCommand, le: Int): ByteArray {
        if (cmd.ins == NfcTapProtocol.INS_SELECT) {
            file = when {
                cmd.data.contentEquals(CC_ID) -> CAPABILITIES
                cmd.data.contentEquals(NDEF_ID) -> ndef
                else -> null
            }
            return if (file == null) NfcTapProtocol.SW_FILE_NOT_FOUND else NfcTapProtocol.SW_OK
        }
        val open = file ?: return NfcTapProtocol.SW_CONDITIONS_NOT_SATISFIED
        val from = (cmd.p1 shl 8) or cmd.p2
        if (from >= open.size) return NfcTapProtocol.SW_WRONG_P1P2
        val to = minOf(open.size, from + if (le == 0) 256 else le)
        if (open === ndef && to == open.size) read = true
        return open.copyOfRange(from, to) + NfcTapProtocol.SW_OK
    }

    companion object {
        const val LANDING = "https://moneytosms.github.io/MeDrop/"
        const val INS_READ_BINARY: Byte = 0xB0.toByte()
        private const val MAX_LINK_BYTES = 900

        private val AID = byteArrayOf(0xD2.toByte(), 0x76, 0x00, 0x00, 0x85.toByte(), 0x01, 0x01)
        private val CC_ID = byteArrayOf(0xE1.toByte(), 0x03)
        private val NDEF_ID = byteArrayOf(0xE1.toByte(), 0x04)

        // Version 2.0, 255-byte reads and writes, one 1 KiB NDEF file, read only.
        private val CAPABILITIES = byteArrayOf(
            0x00, 0x0F, 0x20, 0x00, 0xFF.toByte(), 0x00, 0xFF.toByte(),
            0x04, 0x06, 0xE1.toByte(), 0x04, 0x04, 0x00, 0x00, 0xFF.toByte(),
        )

        fun isSelect(cmd: NfcTapProtocol.ApduCommand): Boolean =
            cmd.cla == NfcTapProtocol.CLA_ISO && cmd.ins == NfcTapProtocol.INS_SELECT &&
                cmd.p1 == 0x04 && cmd.data.contentEquals(AID)

        /** The page's address as a tag gives it, so an installed MeDrop knows it. */
        fun tapLink(pageUrl: String): String = pageUrl.replaceFirst("/#", "/medrop#")

        /** Only a web link, short enough for the file above, may be offered. */
        fun isWebLink(link: String): Boolean =
            (link.startsWith("http://") || link.startsWith("https://")) &&
                link.length <= MAX_LINK_BYTES && link.all { it.code in 0x21..0x7E }

        fun of(link: String): NfcNdefTag? {
            if (!isWebLink(link)) return null
            val secure = link.startsWith("https://")
            val rest = link.substringAfter("://").toByteArray(Charsets.US_ASCII)
            // One URI record; the first payload byte stands for "http://" or "https://".
            val payload = byteArrayOf(if (secure) 0x04 else 0x03) + rest
            val header = if (payload.size < 256) {
                byteArrayOf(0xD1.toByte(), 0x01, payload.size.toByte(), 0x55)
            } else {
                byteArrayOf(0xC1.toByte(), 0x01, 0x00, 0x00, (payload.size shr 8).toByte(), payload.size.toByte(), 0x55)
            }
            val message = header + payload
            return NfcNdefTag(byteArrayOf((message.size shr 8).toByte(), message.size.toByte()) + message)
        }
    }
}
