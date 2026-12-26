package dev.deviceshare.android.desk

import java.security.MessageDigest

internal const val SHARED_CLIPBOARD_FRESH_MS = 120_000L // 2 minutes
internal const val SHARED_CLIPBOARD_TEXT_LIMIT = 1 shl 20 // 1 MiB (UTF-8 bytes)
internal const val SHARED_CLIPBOARD_PICTURE_LIMIT = 8 shl 20 // 8 MiB (PNG bytes)
internal const val SHARED_CLIPBOARD_EXTRA_SENSITIVE = "android.content.extra.IS_SENSITIVE"

private val PNG_MAGIC = byteArrayOf(
    0x89.toByte(), 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A,
)

/**
 * Decoded result of Session.TakeSharedClipboard():
 * {"on","n","from","kind","text","picture"}.
 */
internal data class SharedClipboardTake(
    val on: Boolean = false,
    val seq: Long = 0L,
    val from: String = "",
    val kind: String = "",
    val text: String = "",
    val pictureBase64: String = "",
) {
    val hasContent: Boolean
        get() = when (kind) {
            "text", "link" -> text.isNotEmpty()
            "picture" -> pictureBase64.isNotEmpty()
            else -> false
        }
}

/**
 * On app open, share a clipboard item only if:
 * - Shared clipboard is turned on
 * - Android did not mark the clip as sensitive (EXTRA_IS_SENSITIVE)
 * - The clip timestamp is known, not in the future, and copied within the last 2 minutes
 * - Its in-memory signature differs from the last shared or taken clip
 */
internal fun shouldShareClipOnOpen(
    sharedOn: Boolean,
    isSensitive: Boolean,
    timestampMs: Long,
    nowMs: Long,
    signature: String,
    lastSharedSignature: String,
): Boolean {
    if (!sharedOn || isSensitive) return false
    if (timestampMs <= 0L) return false
    val ageMs = nowMs - timestampMs
    if (ageMs < 0L || ageMs > SHARED_CLIPBOARD_FRESH_MS) return false
    return signature.isNotEmpty() && signature != lastSharedSignature
}

/** Checks whether a clip copied right now may be shared on an explicit user tap. */
internal fun shouldShareClipOnTap(
    sharedOn: Boolean,
    isSensitive: Boolean,
    hasContent: Boolean,
): Boolean = sharedOn && !isSensitive && hasContent

/** Enforces the engine's 1 MiB UTF-8 byte cap for shared clipboard text. */
internal fun isWithinSharedTextLimit(text: String): Boolean =
    text.isNotEmpty() && text.toByteArray(Charsets.UTF_8).size <= SHARED_CLIPBOARD_TEXT_LIMIT

/** Enforces the engine's 8 MiB cap and PNG header check for shared clipboard pictures. */
internal fun isValidSharedPng(bytes: ByteArray): Boolean {
    if (bytes.size < PNG_MAGIC.size || bytes.size > SHARED_CLIPBOARD_PICTURE_LIMIT) return false
    for (i in PNG_MAGIC.indices) {
        if (bytes[i] != PNG_MAGIC[i]) return false
    }
    return true
}

/** Builds an in-memory SHA-256 signature without retaining raw clipboard text. */
internal fun computeClipSignature(kind: String, bytes: ByteArray): String {
    val digest = MessageDigest.getInstance("SHA-256")
    digest.update(kind.toByteArray(Charsets.UTF_8))
    digest.update(0)
    digest.update(bytes)
    return digest.digest().joinToString("") { "%02x".format(it) }
}
