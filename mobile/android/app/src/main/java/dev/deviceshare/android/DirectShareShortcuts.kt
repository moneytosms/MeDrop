package dev.deviceshare.android

import android.app.Person
import android.content.Context
import android.content.Intent
import android.content.pm.ShortcutInfo
import android.content.pm.ShortcutManager
import android.graphics.drawable.Icon
import android.os.Build

/**
 * Publishes the user's own paired devices as Direct Share targets in Android's
 * system share sheet. Shortcuts only identify pinned devices owned by the user;
 * incoming share intents are still checked against live engine state.
 */
internal object DirectShareShortcuts {
    private const val SHARE_CATEGORY = "dev.deviceshare.android.category.SHARE_TARGET"

    fun update(context: Context, people: List<HomePerson>) {
        val manager = context.getSystemService(ShortcutManager::class.java) ?: return
        val maxCount = manager.maxShortcutCountPerActivity.coerceAtMost(4).coerceAtLeast(0)
        val ownDevices = people.filter { it.mine && isSafeHexId(it.fingerprint) }.take(maxCount)
        if (ownDevices.isEmpty()) {
            runCatching { manager.removeAllDynamicShortcuts() }
            return
        }
        val icon = Icon.createWithResource(context, R.drawable.ic_medrop_mark)
        val shortcuts = ownDevices.map { device ->
            val label = cleanUntrustedText(device.name).trim().take(32).ifBlank { "Device" }
            val shortcutId = SHORTCUT_PEER_PREFIX + device.fingerprint
            val targetIntent = Intent(context, MainActivity::class.java)
                .setAction(Intent.ACTION_VIEW)
                .addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP)
            ShortcutInfo.Builder(context, shortcutId)
                .setShortLabel(label)
                .setLongLabel(label)
                .setIcon(icon)
                .setCategories(setOf(SHARE_CATEGORY))
                .setIntent(targetIntent)
                .apply {
                    if (Build.VERSION.SDK_INT >= 28) {
                        setPerson(Person.Builder().setName(label).setKey(device.fingerprint).build())
                    }
                    if (Build.VERSION.SDK_INT >= 29) {
                        setLongLived(true)
                    }
                }
                .build()
        }
        runCatching { manager.dynamicShortcuts = shortcuts }
    }
}
