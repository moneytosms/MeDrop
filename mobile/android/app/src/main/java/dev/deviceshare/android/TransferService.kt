package dev.deviceshare.android

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Intent
import android.os.IBinder
import bindings.Bindings
import bindings.Session
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import java.io.File

/** Explicit, user-started transfer operation. Android can stop this process. */
class TransferService : Service() {
    companion object {
        const val START = "dev.deviceshare.android.START"
        const val STOP = "dev.deviceshare.android.STOP"
        private const val CHANNEL = "file-transfer"
        private val current = MutableStateFlow<Session?>(null)
        val sessions = current.asStateFlow()
        private val errors = MutableStateFlow("")
        val serviceError = errors.asStateFlow()
    }

    private var owned: Session? = null

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action != START) {
            stopSelf()
            return START_NOT_STICKY
        }
        val channel = NotificationChannel(CHANNEL, "Device transfers", NotificationManager.IMPORTANCE_LOW)
        requireNotNull(getSystemService(NotificationManager::class.java)).createNotificationChannel(channel)
        val pendingOpen = PendingIntent.getActivity(this, 1, Intent(this, MainActivity::class.java),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
        val pendingStop = PendingIntent.getService(this, 2, Intent(this, TransferService::class.java).setAction(STOP),
            PendingIntent.FLAG_IMMUTABLE)
        try { startForeground(1, Notification.Builder(this, CHANNEL)
            .setSmallIcon(android.R.drawable.stat_sys_upload)
            .setContentTitle("Device sharing is running")
            .setContentText("Transfers are limited to the configured address.")
            .setContentIntent(pendingOpen)
            .addAction(Notification.Action.Builder(null, "Stop", pendingStop).build())
            .setOngoing(true)
            .build())
        } catch (error: IllegalStateException) {
            errors.value = "Android did not allow the transfer service to start."
            stopSelf()
            return START_NOT_STICKY
        } catch (error: SecurityException) {
            errors.value = "Android denied permission for the transfer service."
            stopSelf()
            return START_NOT_STICKY
        }
        errors.value = ""
        if (owned == null) {
            owned = Bindings.start(File(filesDir, "engine").absolutePath,
                intent.getStringExtra("listen") ?: "127.0.0.1:49821",
                intent.getStringExtra("name") ?: "Android")
            current.value = owned
        }
        return START_NOT_STICKY
    }

    override fun onTimeout(startId: Int, fgsType: Int) {
        errors.value = "Android stopped the background transfer service at its time limit."
        stopForeground(STOP_FOREGROUND_REMOVE)
        stopSelf()
    }

    override fun onDestroy() {
        owned?.let { session ->
            Thread {
                session.stop()
                current.compareAndSet(session, null)
            }.start()
        }
        owned = null
        super.onDestroy()
    }
}
