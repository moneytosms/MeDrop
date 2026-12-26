package dev.deviceshare.android

import android.content.Context
import android.net.wifi.WifiManager
import java.util.concurrent.Executors

internal fun shouldHoldMulticastLock(
    screenVisible: Boolean,
    serviceNeedsIt: Boolean,
    hasLocalOrHotspotNetwork: Boolean,
): Boolean = hasLocalOrHotspotNetwork && (screenVisible || serviceNeedsIt)

/**
 * Holds a single WifiManager.MulticastLock only while a MeDrop screen is visible
 * or TransferService needs discovery/listening on Wi-Fi, Ethernet or hotspot.
 * Never blocks the main thread: updates run on a single background executor.
 */
internal object MulticastLockHolder {
    private const val TAG = "medrop-discovery"
    private val stateLock = Any()
    private val executor = Executors.newSingleThreadExecutor { r ->
        Thread(r, "medrop-multicast-lock").apply { isDaemon = true }
    }

    private var screenVisible = false
    private var serviceNeedsIt = false
    private var lock: WifiManager.MulticastLock? = null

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
                val active = lock ?: createLock(appContext)?.also { lock = it } ?: return
                if (!active.isHeld) {
                    runCatching { active.acquire() }
                }
            } else {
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
