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

    private fun prefs(context: Context) =
        context.applicationContext.getSharedPreferences(FILE, Context.MODE_PRIVATE)

    fun listen(context: Context): String =
        prefs(context).getString(KEY_LISTEN, "127.0.0.1:49821") ?: "127.0.0.1:49821"

    fun setListen(context: Context, value: String) {
        prefs(context).edit().putString(KEY_LISTEN, value).apply()
    }

    fun name(context: Context): String =
        prefs(context).getString(KEY_NAME, "Android") ?: "Android"

    fun setName(context: Context, value: String) {
        prefs(context).edit().putString(KEY_NAME, value).apply()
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
}
