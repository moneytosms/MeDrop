package dev.deviceshare.android

import android.content.Context
import android.net.wifi.WifiManager
import android.os.PowerManager
import bindings.Bindings
import bindings.BusyHost

/**
 * Keeps the processor and Wi-Fi awake while the engine sends or receives.
 * Without this a long transfer slows to a crawl once the screen is off.
 */
internal object TransferLocks {
    // Released by the engine long before this; only a guard against a lost report.
    private const val LIMIT_MS = 60L * 60 * 1000

    @Volatile
    var busy = false
        private set

    private var wake: PowerManager.WakeLock? = null
    private var wifi: WifiManager.WifiLock? = null

    fun start(context: Context) {
        val app = context.applicationContext
        @Suppress("DEPRECATION") // Android 14 maps it to the low-latency mode itself.
        synchronized(this) {
            wake = app.getSystemService(PowerManager::class.java)
                ?.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "medrop:transfer")
                ?.apply { setReferenceCounted(false) }
            wifi = app.getSystemService(WifiManager::class.java)
                ?.createWifiLock(WifiManager.WIFI_MODE_FULL_HIGH_PERF, "medrop:transfer")
                ?.apply { setReferenceCounted(false) }
        }
        Bindings.setBusyHost(object : BusyHost {
            override fun setBusy(busy: Boolean) = hold(busy)
        })
    }

    fun stop() {
        runCatching { Bindings.setBusyHost(null) }
        hold(false)
    }

    private fun hold(busy: Boolean) = synchronized(this) {
        this.busy = busy
        runCatching {
            if (busy) {
                wake?.acquire(LIMIT_MS)
                wifi?.acquire()
            } else {
                if (wake?.isHeld == true) wake?.release()
                if (wifi?.isHeld == true) wifi?.release()
            }
        }
        Unit
    }
}
