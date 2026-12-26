package dev.deviceshare.android

import android.content.Context
import android.net.wifi.WifiManager
import bindings.Bindings
import java.util.concurrent.Executors

internal fun shouldHoldMulticastLock(
    screenVisible: Boolean,
    serviceNeedsIt: Boolean,
    hasLocalOrHotspotNetwork: Boolean,
): Boolean = hasLocalOrHotspotNetwork && (screenVisible || serviceNeedsIt)

/**
 * Holds a single WifiManager.MulticastLock (not reference counted) only while
 * a MeDrop screen is visible or TransferService needs LAN/hotspot discovery
 * (visibility == "everyone"). Calls Bindings.setMulticastAvailable(true) after
 * acquiring and false before releasing (or when acquiring fails).
 * Never blocks the main thread: updates run on a single background executor.
 */
internal object MulticastLockHolder {
    private const val TAG = "medrop"
    private val stateLock = Any()
    private val executor = Executors.newSingleThreadExecutor { r ->
        Thread(r, "medrop-multicast-lock").apply { isDaemon = true }
    }

    private var screenVisible = false
    private var serviceNeedsIt = false
    private var lock: WifiManager.MulticastLock? = null
    private var lastReported: Boolean? = null

    fun setScreenVisible(context: Context, visible: Boolean) {
        val appContext = context.applicationContext
        synchronized(stateLock) { screenVisible = visible }
        scheduleReconcile(appContext)
    }

    fun setServiceNeedsIt(context: Context, needed: Boolean) {
        val appContext = context.applicationContext
        synchronized(stateLock) { serviceNeedsIt = needed }
        scheduleReconcile(appContext)
    }

    fun refresh(context: Context) {
        scheduleReconcile(context.applicationContext)
    }

    private fun scheduleReconcile(appContext: Context) {
        runCatching {
            executor.execute { reconcile(appContext) }
        }
    }

    private fun reportAvailable(available: Boolean) {
        if (lastReported == available) return
        lastReported = available
        runCatching { Bindings.setMulticastAvailable(available) }
    }

    private fun reconcile(appContext: Context) {
        val (wantScreen, wantService) = synchronized(stateLock) { screenVisible to serviceNeedsIt }
        val shouldCheckNetwork = wantScreen || wantService
        val hasLocal = if (shouldCheckNetwork) {
            runCatching {
                AndroidLocalNetworks.collect(appContext).any { it.kind == "lan" }
            }.getOrDefault(false)
        } else {
            false
        }
        val wantHeld = shouldHoldMulticastLock(
            screenVisible = wantScreen,
            serviceNeedsIt = wantService,
            hasLocalOrHotspotNetwork = hasLocal,
        )
        synchronized(stateLock) {
            if (wantHeld) {
                val active = lock ?: createLock(appContext)?.also { lock = it }
                if (active == null) {
                    reportAvailable(false)
                    return
                }
                if (!active.isHeld) {
                    val acquired = runCatching {
                        active.acquire()
                        active.isHeld
                    }.getOrDefault(false)
                    reportAvailable(acquired)
                } else {
                    reportAvailable(true)
                }
            } else {
                // Tell the engine before releasing the multicast lock.
                reportAvailable(false)
                val active = lock ?: return
                if (active.isHeld) {
                    runCatching { active.release() }
                }
            }
        }
    }

    private fun createLock(appContext: Context): WifiManager.MulticastLock? = runCatching {
        val wifi = appContext.getSystemService(WifiManager::class.java) ?: return null
        wifi.createMulticastLock(TAG).apply { setReferenceCounted(false) }
    }.getOrNull()
}
