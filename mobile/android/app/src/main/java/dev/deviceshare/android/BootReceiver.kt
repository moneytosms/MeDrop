package dev.deviceshare.android

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent

/**
 * Starts the engine after boot only when the user explicitly enabled it in the
 * app. Android 15+ may refuse a dataSync foreground service from boot; that
 * refusal is recorded and shown in the app rather than bypassed.
 */
class BootReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action != Intent.ACTION_BOOT_COMPLETED) return
        if (!AppSettings.bootStart(context)) return
        val start = Intent(context, TransferService::class.java)
            .setAction(TransferService.START)
            .putExtra("listen", AppSettings.listen(context))
            .putExtra("advertise", AppSettings.advertise(context))
            .apply {
                val chosen = AppSettings.chosenName(context)
                if (chosen.isNotEmpty()) putExtra("name", chosen)
            }
        try {
            context.startForegroundService(start)
            AppSettings.setBootError(context, "")
        } catch (_: Exception) {
            AppSettings.setBootError(context,
                "Android did not allow sharing to start at boot. Open the app and start it manually.")
        }
    }
}
