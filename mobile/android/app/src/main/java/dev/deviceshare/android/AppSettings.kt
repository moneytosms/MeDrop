package dev.deviceshare.android

import android.content.Context

/**
 * Small, explicit preferences. Only values the user chose in the visible app
 * are stored here. Nothing here starts work on its own.
 */
object AppSettings {
    private const val FILE = "device-share-settings"
    private const val KEY_LISTEN = "listen"
    private const val KEY_NAME = "name"
    private const val KEY_ADVERTISE = "advertise"
    private const val KEY_BOOT_START = "boot_start"
    private const val KEY_BOOT_ERROR = "boot_error"
    private const val KEY_NOTIFICATIONS = "notifications"
    private const val KEY_APPEARANCE = "appearance"
    private const val KEY_SAVE_TREE_URI = "save_tree_uri"
    private const val KEY_SAVE_TREE_LABEL = "save_tree_label"
    private const val KEY_WALLPAPER_SIG = "wallpaper_sig"
    private const val KEY_TAILNET_SOURCE_NAME = "tailnet_source_name"
    private const val KEY_TAILNET_SOURCE_PIN = "tailnet_source_pin"

    internal data class TailnetSource(val name: String, val pin: String)

    /** Local opt-in is bound to both the saved name and exact peer identity. */
    internal fun tailnetSource(context: Context): TailnetSource? {
        val saved = prefs(context)
        val name = saved.getString(KEY_TAILNET_SOURCE_NAME, "").orEmpty()
        val pin = saved.getString(KEY_TAILNET_SOURCE_PIN, "").orEmpty()
        return if (name.isNotBlank() && pin.matches(Regex("[0-9a-f]{64}"))) TailnetSource(name, pin) else null
    }

    internal fun setTailnetSource(context: Context, source: TailnetSource?) {
        val edit = prefs(context).edit()
        if (source == null) edit.remove(KEY_TAILNET_SOURCE_NAME).remove(KEY_TAILNET_SOURCE_PIN)
        else edit.putString(KEY_TAILNET_SOURCE_NAME, source.name).putString(KEY_TAILNET_SOURCE_PIN, source.pin)
        edit.apply()
    }

    /** Where the user says this phone's NFC spot is, as "x,y" screen fractions, or empty. */
    fun tapSpot(context: Context): String = prefs(context).getString("tap_spot", "").orEmpty()

    fun setTapSpot(context: Context, value: String) {
        prefs(context).edit().putString("tap_spot", value).apply()
    }

    private fun prefs(context: Context) =
        context.applicationContext.getSharedPreferences(FILE, Context.MODE_PRIVATE)

    fun listen(context: Context): String =
        prefs(context).getString(KEY_LISTEN, "auto") ?: "auto"

    fun setListen(context: Context, value: String) {
        prefs(context).edit().putString(KEY_LISTEN, value).apply()
    }

    /** Returns only a name explicitly typed by the user in the app, or empty. */
    fun chosenName(context: Context): String {
        val stored = prefs(context).getString(KEY_NAME, "").orEmpty().trim()
        return if (stored == "Android") "" else stored
    }

    /** Returns the user-chosen name, or the live system device name when none is set. */
    fun name(context: Context): String =
        chosenName(context).ifEmpty { defaultDeviceName(context) }

    fun setName(context: Context, value: String) {
        val cleaned = cleanUntrustedText(value).trim()
        val edit = prefs(context).edit()
        if (cleaned.isEmpty() || cleaned == "Android") {
            edit.remove(KEY_NAME)
        } else {
            edit.putString(KEY_NAME, cleaned)
        }
        edit.apply()
    }

    /** Opt-in LAN advertisement. Default off: discovery hints grant no trust. */
    fun advertise(context: Context): Boolean = prefs(context).getBoolean(KEY_ADVERTISE, false)

    fun setAdvertise(context: Context, value: Boolean) {
        prefs(context).edit().putBoolean(KEY_ADVERTISE, value).apply()
    }

    /** Opt-in boot start. Default off; Android may still refuse or stop the service. */
    fun bootStart(context: Context): Boolean = prefs(context).getBoolean(KEY_BOOT_START, false)

    fun setBootStart(context: Context, value: Boolean) {
        prefs(context).edit().putBoolean(KEY_BOOT_START, value).apply()
    }

    fun bootError(context: Context): String = prefs(context).getString(KEY_BOOT_ERROR, "").orEmpty()

    fun setBootError(context: Context, value: String) {
        prefs(context).edit().putString(KEY_BOOT_ERROR, value.take(300)).apply()
    }

    fun notifications(context: Context): Boolean = prefs(context).getBoolean(KEY_NOTIFICATIONS, true)

    fun setNotifications(context: Context, value: Boolean) {
        prefs(context).edit().putBoolean(KEY_NOTIFICATIONS, value).apply()
    }

    /** "system", "light" or "dark". */
    fun appearance(context: Context): String =
        prefs(context).getString(KEY_APPEARANCE, "system")?.takeIf { it in setOf("system", "light", "dark") } ?: "system"

    fun setAppearance(context: Context, value: String) {
        val safe = value.takeIf { it in setOf("system", "light", "dark") } ?: "system"
        prefs(context).edit().putString(KEY_APPEARANCE, safe).apply()
    }

    /** Optional user-picked SAF folder URI for auto-saving received files. Empty = Downloads/MeDrop. */
    fun updateCheck(context: Context): Boolean = prefs(context).getBoolean("update_check", true)

    fun setUpdateCheck(context: Context, on: Boolean) {
        prefs(context).edit().putBoolean("update_check", on).apply()
    }

    fun saveTreeUri(context: Context): String =
        prefs(context).getString(KEY_SAVE_TREE_URI, "").orEmpty()

    fun saveTreeLabel(context: Context): String =
        prefs(context).getString(KEY_SAVE_TREE_LABEL, "").orEmpty()

    fun setSaveTree(context: Context, uri: String, label: String) {
        val edit = prefs(context).edit()
        if (uri.isBlank()) {
            edit.remove(KEY_SAVE_TREE_URI).remove(KEY_SAVE_TREE_LABEL)
        } else {
            edit.putString(KEY_SAVE_TREE_URI, uri).putString(KEY_SAVE_TREE_LABEL, label.take(80))
        }
        edit.apply()
    }

    fun wallpaperSig(context: Context): String =
        prefs(context).getString(KEY_WALLPAPER_SIG, "").orEmpty()

    fun setWallpaperSig(context: Context, sig: String) {
        prefs(context).edit().putString(KEY_WALLPAPER_SIG, sig.take(128)).apply()
    }
}
