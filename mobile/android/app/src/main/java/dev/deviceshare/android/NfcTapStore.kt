package dev.deviceshare.android

import android.content.Context
import java.util.Locale

/**
 * Local-only mapping of random tap sticker IDs to paired device fingerprints.
 * Stickers themselves carry only the random ID and an AAR; never a key, address,
 * or device name. Unknown or unpaired IDs are ignored and grant no trust.
 */
internal object NfcTapStore {
    private const val FILE = "medrop-nfc-stickers"
    private const val MAX_STICKERS = 64
    private val HEX_64 = Regex("^[0-9a-f]{64}$")

    private fun prefs(context: Context) =
        context.applicationContext.getSharedPreferences(FILE, Context.MODE_PRIVATE)

    fun saveSticker(context: Context, stickerId: String, fingerprint: String): Boolean {
        val pin = fingerprint.lowercase(Locale.ROOT)
        if (!NfcTapProtocol.isValidStickerId(stickerId) || !HEX_64.matches(pin)) return false
        val p = prefs(context)
        val all = p.all
        if (!all.containsKey(stickerId) && all.size >= MAX_STICKERS) {
            return false
        }
        p.edit().putString(stickerId, pin).apply()
        return true
    }

    fun fingerprintForSticker(context: Context, stickerId: String?): String? {
        if (!NfcTapProtocol.isValidStickerId(stickerId)) return null
        val pin = prefs(context).getString(stickerId, null)?.lowercase(Locale.ROOT) ?: return null
        return pin.takeIf { HEX_64.matches(it) }
    }

    fun hasAnySticker(context: Context): Boolean = prefs(context).all.isNotEmpty()

    fun hasStickerFor(context: Context, fingerprint: String): Boolean {
        val pin = fingerprint.lowercase(Locale.ROOT)
        if (!HEX_64.matches(pin)) return false
        return prefs(context).all.values.any { (it as? String)?.lowercase(Locale.ROOT) == pin }
    }

    fun removeStickersFor(context: Context, fingerprint: String) {
        val pin = fingerprint.lowercase(Locale.ROOT)
        val p = prefs(context)
        val toRemove = p.all.entries
            .filter { (it.value as? String)?.lowercase(Locale.ROOT) == pin }
            .map { it.key }
        if (toRemove.isEmpty()) return
        val edit = p.edit()
        for (id in toRemove) edit.remove(id)
        edit.apply()
    }
}
