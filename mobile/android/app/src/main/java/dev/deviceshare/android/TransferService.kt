package dev.deviceshare.android

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Intent
import android.net.nsd.NsdManager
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
        const val CONFIGURE = "dev.deviceshare.android.CONFIGURE"
        private const val CHANNEL = "file-transfer"
        private val current = MutableStateFlow<Session?>(null)
        val sessions = current.asStateFlow()
        private val errors = MutableStateFlow("")
        val serviceError = errors.asStateFlow()
    }

    private var owned: Session? = null
    private var discovery: LanDiscovery? = null

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        val action = intent?.action
        if (action == START && intent != null) return start(intent)
        if (action == CONFIGURE && intent != null) {
            if (owned != null && intent.hasExtra("advertise")) {
                configureAdvertising(intent.getBooleanExtra("advertise", false))
            }
            return START_NOT_STICKY
        }
        // STOP and unknown actions are safe and idempotent.
        shutdown()
        return START_NOT_STICKY
    }

    private fun start(intent: Intent): Int {
        val listen = (intent.getStringExtra("listen") ?: AppSettings.listen(this)).trim()
        val name = intent.getStringExtra("name")?.trim().orEmpty().ifEmpty { AppSettings.name(this) }
        if (owned != null) {
            // A repeated start must not replace the live engine or its queue.
            if (intent.hasExtra("advertise")) configureAdvertising(intent.getBooleanExtra("advertise", false))
            return START_NOT_STICKY
        }
        // Guard all entry points (including Quick Settings and opt-in boot).
        // Old saved wildcard/public values must not silently restart a listener.
        if (!isSafeSharingEndpoint(listen)) {
            errors.value = "Choose a loopback or private network address in MeDrop settings."
            stopSelf()
            return START_NOT_STICKY
        }
        AppSettings.setListen(this, listen)
        AppSettings.setName(this, name)
        val channel = NotificationChannel(CHANNEL, getString(R.string.transfer_channel_name), NotificationManager.IMPORTANCE_LOW)
        requireNotNull(getSystemService(NotificationManager::class.java)).createNotificationChannel(channel)
        val pendingOpen = PendingIntent.getActivity(this, 1, Intent(this, MainActivity::class.java),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
        val pendingStop = PendingIntent.getService(this, 2, Intent(this, TransferService::class.java).setAction(STOP),
            PendingIntent.FLAG_IMMUTABLE)
        try {
            startForeground(1, Notification.Builder(this, CHANNEL)
                .setSmallIcon(R.drawable.ic_medrop_status)
                .setContentTitle(getString(R.string.transfer_notification_title))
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
        owned = Bindings.start(File(filesDir, "engine").absolutePath, listen, name)
        current.value = owned
        if (intent.hasExtra("advertise")) configureAdvertising(intent.getBooleanExtra("advertise", false))
        else configureAdvertising(AppSettings.advertise(this))
        return START_NOT_STICKY
    }

    private fun configureAdvertising(enabled: Boolean) {
        val lan = discovery ?: LanDiscovery(requireNotNull(getSystemService(NsdManager::class.java)))
            .also { discovery = it }
        if (!enabled) {
            lan.stopAdvertising()
            return
        }
        val listen = AppSettings.listen(this)
        val port = LanDiscovery.privateListenPort(listen)
        if (port == null) {
            lan.stopAdvertising()
            errors.value = "LAN advertising is off: use an explicit private LAN or VPN address, not loopback."
            return
        }
        errors.value = ""
        lan.startAdvertising(AppSettings.name(this), port) { message -> errors.value = message }
    }

    override fun onTimeout(startId: Int, fgsType: Int) {
        errors.value = "Android stopped the background transfer service at its time limit."
        shutdown()
    }

    private fun shutdown() {
        discovery?.stopAdvertising()
        discovery = null
        val session = owned
        owned = null
        if (session != null) {
            if (current.value === session) current.value = null
            Thread { session.stop() }.start()
        }
        stopForeground(STOP_FOREGROUND_REMOVE)
        stopSelf()
    }

    override fun onDestroy() {
        discovery?.stopAdvertising()
        discovery = null
        val session = owned
        owned = null
        if (session != null) {
            if (current.value === session) current.value = null
            Thread { session.stop() }.start()
        }
        super.onDestroy()
    }
}
