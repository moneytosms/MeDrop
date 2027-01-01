package dev.deviceshare.android

import android.Manifest
import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Intent
import android.content.pm.PackageManager
import android.net.ConnectivityManager
import android.net.LinkProperties
import android.net.Network
import android.net.NetworkCapabilities
import android.net.NetworkRequest
import android.net.nsd.NsdManager
import android.os.Build
import android.os.IBinder
import android.os.SystemClock
import bindings.Bindings
import bindings.Session
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import java.io.File
import java.util.concurrent.ConcurrentHashMap
import java.util.concurrent.Executors
import java.util.concurrent.atomic.AtomicBoolean

/** Explicit, user-started transfer operation. Android can stop this process. */
class TransferService : Service() {
    companion object {
        const val START = "dev.deviceshare.android.START"
        const val STOP = "dev.deviceshare.android.STOP"
        const val CONFIGURE = "dev.deviceshare.android.CONFIGURE"
        const val ACTION_INCOMING_APPROVE = "dev.deviceshare.android.INCOMING_APPROVE"
        const val ACTION_INCOMING_DECLINE = "dev.deviceshare.android.INCOMING_DECLINE"
        const val EXTRA_REQUEST_ID = "request_id"
        const val EXTRA_OPEN_REQUEST_ID = "open_request_id"
        const val EXTRA_OPEN_RECEIVED_KEY = "open_received_key"
        private val startExecutor = Executors.newSingleThreadExecutor { r ->
            Thread(r, "medrop-service-start").apply { isDaemon = true }
        }
        private const val CHANNEL = "file-transfer"
        private const val INCOMING_CHANNEL = "incoming-requests"
        private const val RECEIVED_CHANNEL = "received-files"
        private const val PAIRING_NOTIFICATION_ID = 2001
        private val current = MutableStateFlow<Session?>(null)
        val sessions = current.asStateFlow()
        private val errors = MutableStateFlow("")
        val serviceError = errors.asStateFlow()
        private val inForeground = AtomicBoolean(false)

        fun setAppInForeground(foreground: Boolean) {
            inForeground.set(foreground)
        }

        internal fun isAllowedListen(listen: String): Boolean =
            listen == "auto" || isSafeSharingEndpoint(listen)
    }

    private val lifecycleLock = Any()
    /** Rises only on shutdown, so a start still in progress knows it was stopped. */
    private var startGeneration = 0L
    private var owned: Session? = null
    @Volatile private var ownedListen: String = "auto"
    private var discovery: LanDiscovery? = null
    private var advertisedPort: Int? = null
    private var networkCallbackRegistered = false
    private var wallpaperToken: Any? = null
    private val watcherStop = AtomicBoolean(false)
    private var watcherThread: Thread? = null
    private val postedIncomingIds = ConcurrentHashMap<String, Int>()
    private val seenTextKeys = HashSet<String>()
    private var initializedTextKeys = false
    private var lastShortcutsKey: String = ""
    private var pairingNotifiedId: String = ""

    private val connectivity by lazy { getSystemService(ConnectivityManager::class.java) }
    private val networkCallback = object : ConnectivityManager.NetworkCallback() {
        private fun refreshNetworks() {
            if (ownedListen == "auto") {
                AndroidLocalNetworks.push(this@TransferService)
            }
            MulticastLockHolder.refresh(this@TransferService)
        }
        override fun onAvailable(network: Network) = refreshNetworks()
        override fun onLost(network: Network) = refreshNetworks()
        override fun onLinkPropertiesChanged(network: Network, linkProperties: LinkProperties) = refreshNetworks()
        override fun onCapabilitiesChanged(network: Network, networkCapabilities: NetworkCapabilities) = refreshNetworks()
    }

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        val action = intent?.action
        if (action == START) return start(intent)
        if (action == CONFIGURE) {
            if (owned != null && intent.hasExtra("advertise")) {
                configureAdvertising(intent.getBooleanExtra("advertise", false))
            }
            return START_NOT_STICKY
        }
        if (action == ACTION_INCOMING_APPROVE || action == ACTION_INCOMING_DECLINE) {
            handleIncomingDecision(
                requestId = intent.getStringExtra(EXTRA_REQUEST_ID),
                approve = action == ACTION_INCOMING_APPROVE,
            )
            return START_NOT_STICKY
        }
        shutdown()
        return START_NOT_STICKY
    }

    private fun buildStatusNotification(statusText: String): Notification {
        val pendingOpen = PendingIntent.getActivity(
            this,
            1,
            Intent(this, MainActivity::class.java),
            PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
        )
        val pendingStop = PendingIntent.getService(
            this,
            2,
            Intent(this, TransferService::class.java).setAction(STOP),
            PendingIntent.FLAG_IMMUTABLE,
        )
        return Notification.Builder(this, CHANNEL)
            .setSmallIcon(R.drawable.ic_medrop_status)
            .setContentTitle(getString(R.string.transfer_notification_title))
            .setContentText(statusText)
            .setContentIntent(pendingOpen)
            .addAction(Notification.Action.Builder(null, "Stop", pendingStop).build())
            .setOngoing(true)
            .build()
    }

    private fun start(intent: Intent): Int {
        val explicitListen = intent.getStringExtra("listen")?.trim()
        val explicitName = intent.getStringExtra("name")?.trim().orEmpty().takeIf { it.isNotEmpty() && it != "Android" }
        val hasAdvertiseExtra = intent.hasExtra("advertise")
        val advertiseExtra = if (hasAdvertiseExtra) intent.getBooleanExtra("advertise", false) else false

        val nm = requireNotNull(getSystemService(NotificationManager::class.java))
        nm.createNotificationChannel(
            NotificationChannel(CHANNEL, getString(R.string.transfer_channel_name), NotificationManager.IMPORTANCE_LOW),
        )
        nm.createNotificationChannel(
            NotificationChannel(INCOMING_CHANNEL, getString(R.string.incoming_channel_name), NotificationManager.IMPORTANCE_HIGH),
        )
        nm.createNotificationChannel(
            NotificationChannel(RECEIVED_CHANNEL, getString(R.string.received_channel_name), NotificationManager.IMPORTANCE_DEFAULT),
        )

        // Call startForeground synchronously to satisfy Android's 5s limit,
        // without doing disk I/O, network enumeration, or libgojni.so loading on the main thread.
        val initialStatus = if (explicitListen == null || explicitListen == "auto") "MeDrop is ready." else "Using the chosen address."
        try {
            startForeground(1, buildStatusNotification(initialStatus))
        } catch (_: IllegalStateException) {
            errors.value = "Android did not allow MeDrop to start."
            stopSelf()
            return START_NOT_STICKY
        } catch (_: SecurityException) {
            errors.value = "Android denied permission for MeDrop."
            stopSelf()
            return START_NOT_STICKY
        }

        val gen = synchronized(lifecycleLock) { startGeneration }
        // One at a time: two quick starts must not open the same state twice.
        startExecutor.execute {
            initializeEngine(
                gen = gen,
                nm = nm,
                explicitListen = explicitListen,
                explicitName = explicitName,
                hasAdvertiseExtra = hasAdvertiseExtra,
                advertiseExtra = advertiseExtra,
            )
        }
        return START_NOT_STICKY
    }

    private fun isCurrentStart(gen: Long): Boolean = synchronized(lifecycleLock) {
        startGeneration == gen
    }

    private fun initializeEngine(
        gen: Long,
        nm: NotificationManager,
        explicitListen: String?,
        explicitName: String?,
        hasAdvertiseExtra: Boolean,
        advertiseExtra: Boolean,
    ) {
        val listen = (explicitListen ?: AppSettings.listen(this)).trim()
        val chosen = explicitName ?: AppSettings.chosenName(this)
        val name = chosen.ifEmpty { defaultDeviceName(this) }

        if (!isCurrentStart(gen)) return

        val existing = synchronized(lifecycleLock) { owned }
        if (existing != null) {
            if (!existing.ended()) {
                if (ownedListen == "auto") AndroidLocalNetworks.push(this)
                if (hasAdvertiseExtra) configureAdvertising(advertiseExtra)
                return
            }
            stopHomeWatcher()
            unregisterNetworkCallback()
            unregisterWallpaperListener()
            clearAllTransientNotifications()
            MulticastLockHolder.setServiceNeedsIt(this, false)
            advertisedPort = null
            discovery?.stopAdvertising()
            discovery = null
            synchronized(lifecycleLock) {
                if (owned === existing) owned = null
            }
            if (current.value === existing) current.value = null
        }

        if (!isAllowedListen(listen)) {
            errors.value = "Choose a loopback or private network address in MeDrop settings."
            stopSelf()
            return
        }

        AppSettings.setListen(this, listen)
        ReceivedFilesStore.ensureLoaded(this)
        clearLeftoverIncomingNotifications(nm)
        if (!isCurrentStart(gen)) return

        if (listen != "auto" && (explicitListen == null || explicitListen == "auto")) {
            runCatching { nm.notify(1, buildStatusNotification("Using the chosen address.")) }
        }

        errors.value = ""
        ownedListen = listen
        if (listen == "auto") {
            AndroidLocalNetworks.push(this)
            registerNetworkCallback()
        }
        TransferLocks.start(this)
        Bindings.setNetworkPinner(AndroidLocalNetworks.pinner)
        Bindings.setTablet(detectIsTablet(this))
        val session = Bindings.start(File(filesDir, "engine").absolutePath, listen, name)
        val accepted = synchronized(lifecycleLock) {
            if (startGeneration == gen) {
                owned = session
                true
            } else {
                false
            }
        }
        if (!accepted) {
            session.stop()
            return
        }
        current.value = session
        registerWallpaperListener(session)
        if (listen != "auto") {
            if (hasAdvertiseExtra) configureAdvertising(advertiseExtra)
            else configureAdvertising(AppSettings.advertise(this))
            MulticastLockHolder.setServiceNeedsIt(this, false)
        } else {
            MulticastLockHolder.setServiceNeedsIt(this, LocalNetworkPermission.isGranted(this))
        }
        startHomeWatcher(session)
    }

    private fun registerWallpaperListener(session: Session) {
        unregisterWallpaperListener()
        wallpaperToken = DevicePictureStore.registerWallpaperListener(this) { colors ->
            val active = synchronized(lifecycleLock) { owned } ?: return@registerWallpaperListener
            if (active === session) {
                Thread {
                    DevicePictureStore.pushWallpaperIfChanged(this@TransferService, active, colors)
                }.start()
            }
        }
        Thread {
            // Delay briefly so the engine finishes binding its control socket.
            runCatching { Thread.sleep(800) }
            if (synchronized(lifecycleLock) { owned } === session && !session.ended()) {
                DevicePictureStore.pushWallpaperIfChanged(this@TransferService, session)
            }
        }.start()
    }

    private fun unregisterWallpaperListener() {
        DevicePictureStore.unregisterWallpaperListener(this, wallpaperToken)
        wallpaperToken = null
    }

    private fun registerNetworkCallback() {
        if (networkCallbackRegistered) return
        val request = NetworkRequest.Builder()
            .addTransportType(NetworkCapabilities.TRANSPORT_WIFI)
            .addTransportType(NetworkCapabilities.TRANSPORT_ETHERNET)
            .addTransportType(NetworkCapabilities.TRANSPORT_VPN)
            .removeCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN)
            .build()
        runCatching {
            connectivity?.registerNetworkCallback(request, networkCallback)
            networkCallbackRegistered = true
        }
    }

    private fun unregisterNetworkCallback() {
        if (!networkCallbackRegistered) return
        networkCallbackRegistered = false
        runCatching { connectivity?.unregisterNetworkCallback(networkCallback) }
    }

    private fun clearLeftoverIncomingNotifications(nm: NotificationManager) {
        runCatching {
            for (active in nm.activeNotifications) {
                if (active.id != 1 && (active.id == PAIRING_NOTIFICATION_ID || active.id in 3000..9999)) {
                    nm.cancel(active.id)
                }
            }
        }
        postedIncomingIds.clear()
        pairingNotifiedId = ""
    }

    private fun handleIncomingDecision(requestId: String?, approve: Boolean) {
        if (!isSafeHexId(requestId)) return
        val id = requestId!!
        val nm = getSystemService(NotificationManager::class.java)
        postedIncomingIds.remove(id)
        runCatching { nm?.cancel(incomingNotificationId(id)) }
        val session = synchronized(lifecycleLock) { owned }
        if (session == null || session.ended()) {
            val openPending = PendingIntent.getActivity(
                this,
                incomingNotificationId(id),
                Intent(this, MainActivity::class.java)
                    .addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP),
                PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
            )
            runCatching { openPending.send() }
            if (session != null) {
                synchronized(lifecycleLock) {
                    if (owned === session) owned = null
                }
                if (current.value === session) current.value = null
            }
            stopSelf()
            return
        }
        Thread {
            runCatching { session.answerIncoming(id, approve) }
        }.start()
    }

    private fun startHomeWatcher(session: Session) {
        stopHomeWatcher()
        watcherStop.set(false)
        val thread = Thread({
            var since = ""
            var nextSweep = 0L
            while (!watcherStop.get() && synchronized(lifecycleLock) { owned } === session) {
                if (session.ended()) {
                    synchronized(lifecycleLock) {
                        if (owned === session) owned = null
                    }
                    if (current.value === session) current.value = null
                    MulticastLockHolder.setServiceNeedsIt(this@TransferService, false)
                    break
                }
                try {
                    val raw = session.homeQuiet(since)
                    if (watcherStop.get() || synchronized(lifecycleLock) { owned } !== session) break
                    val view = parseHomeView(raw)
                    since = view.revision
                    syncAutoAdvertising(view)
                    syncShortcuts(view)
                    val newlySaved = ReceivedFilesStore.processIncoming(this@TransferService, view.received)
                    notifyNewlySaved(newlySaved)
                    notifyNewText(view.received)
                    syncBackgroundNotifications(view)
                    if (view.sending.none { it.state == "sending" } && SystemClock.elapsedRealtime() >= nextSweep) {
                        nextSweep = SystemClock.elapsedRealtime() + 10 * 60_000L
                        runCatching { Outbox.sweep(this@TransferService, session, view) }
                    }
                } catch (_: Exception) {
                    since = ""
                    if (session.ended()) {
                        synchronized(lifecycleLock) {
                            if (owned === session) owned = null
                        }
                        if (current.value === session) current.value = null
                        MulticastLockHolder.setServiceNeedsIt(this@TransferService, false)
                        break
                    }
                    if (watcherStop.get() || synchronized(lifecycleLock) { owned } !== session) break
                    try {
                        Thread.sleep(1500)
                    } catch (_: InterruptedException) {
                        break
                    }
                }
            }
        }, "medrop-service-home")
        thread.isDaemon = true
        watcherThread = thread
        thread.start()
    }

    private fun stopHomeWatcher() {
        watcherStop.set(true)
        watcherThread?.interrupt()
        watcherThread = null
    }

    private fun syncAutoAdvertising(view: HomeView) {
        if (ownedListen != "auto") return
        val visibleEveryone = view.visibility == "everyone" ||
            (view.visibility.isEmpty() && view.listening.on)
        val shouldAdvertise = visibleEveryone && view.listening.reachable &&
            LocalNetworkPermission.isGranted(this)
        MulticastLockHolder.setServiceNeedsIt(this, shouldAdvertise)
        val port = if (shouldAdvertise) LanDiscovery.privateListenPort(view.self.address) else null
        if (port == null) {
            if (advertisedPort != null) {
                advertisedPort = null
                discovery?.stopAdvertising()
            }
            return
        }
        if (advertisedPort == port) return
        advertisedPort = port
        val lan = discovery ?: LanDiscovery(requireNotNull(getSystemService(NsdManager::class.java)))
            .also { discovery = it }
        lan.startAdvertising(view.self.name.ifBlank { AppSettings.name(this) }, port) {
            advertisedPort = null
        }
    }

    private fun syncShortcuts(view: HomeView) {
        val key = view.people.filter { it.mine }.joinToString(",") { "${it.fingerprint}:${it.displayLabel}" }
        if (key == lastShortcutsKey) return
        lastShortcutsKey = key
        DirectShareShortcuts.update(this, view.people)
    }

    private fun canPostNotifications(): Boolean =
        AppSettings.notifications(this) &&
            (Build.VERSION.SDK_INT < 33 || checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) == PackageManager.PERMISSION_GRANTED)

    private fun notifyNewlySaved(items: List<HomeReceived>) {
        if (items.isEmpty() || inForeground.get() || !canPostNotifications()) return
        val nm = getSystemService(NotificationManager::class.java) ?: return
        for (item in items) {
            val notifId = receivedNotificationId(item.rowKey)
            val openIntent = ReceivedFilesStore.buildOpenIntent(this, item)
                ?: Intent(this, MainActivity::class.java)
                    .putExtra(EXTRA_OPEN_RECEIVED_KEY, item.rowKey)
                    .addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP)
            val pending = PendingIntent.getActivity(
                this,
                notifId,
                openIntent,
                PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
            )
            val title = cleanUntrustedText(item.name).ifBlank { "File received" }
            val sender = cleanUntrustedText(item.sender).ifBlank { "MeDrop" }
            val notification = Notification.Builder(this, RECEIVED_CHANNEL)
                .setSmallIcon(R.drawable.ic_medrop_status)
                .setContentTitle(title)
                .setContentText("Saved from $sender")
                .setContentIntent(pending)
                .setAutoCancel(true)
                .build()
            runCatching { nm.notify(notifId, notification) }
        }
    }

    private fun notifyNewText(items: List<HomeReceived>) {
        val textItems = items.filter { it.kind != "file" }
        if (!initializedTextKeys) {
            initializedTextKeys = true
            seenTextKeys.addAll(textItems.map { it.rowKey })
            return
        }
        val fresh = textItems.filter { seenTextKeys.add(it.rowKey) }
        if (fresh.isEmpty() || inForeground.get() || !canPostNotifications()) return
        val nm = getSystemService(NotificationManager::class.java) ?: return
        for (item in fresh) {
            val notifId = receivedNotificationId(item.rowKey)
            val sender = cleanUntrustedText(item.sender).ifBlank { "Someone" }
            val pending = PendingIntent.getActivity(
                this,
                notifId,
                Intent(this, MainActivity::class.java)
                    .addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP),
                PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
            )
            // Never include the received text body itself in a notification.
            val notification = Notification.Builder(this, RECEIVED_CHANNEL)
                .setSmallIcon(R.drawable.ic_medrop_status)
                .setContentTitle("Text from $sender")
                .setContentIntent(pending)
                .setAutoCancel(true)
                .build()
            runCatching { nm.notify(notifId, notification) }
        }
    }

    private fun syncBackgroundNotifications(view: HomeView) {
        val nm = getSystemService(NotificationManager::class.java) ?: return
        val activeIds = view.incoming.map { it.id }.toSet()
        for (staleId in postedIncomingIds.keys.toList()) {
            if (staleId !in activeIds || inForeground.get()) {
                cancelIncomingNotification(staleId)
            }
        }
        if (inForeground.get() || !canPostNotifications()) {
            if (pairingNotifiedId.isNotEmpty()) {
                nm.cancel(PAIRING_NOTIFICATION_ID)
                pairingNotifiedId = ""
            }
            return
        }
        for (ask in view.incoming) {
            if (!isSafeHexId(ask.id) || postedIncomingIds.containsKey(ask.id)) continue
            val notifId = incomingNotificationId(ask.id)
            val sender = cleanUntrustedText(ask.peer).ifBlank { "Someone" }
            val itemLabel = when {
                ask.kind != "file" -> "A message"
                ask.files > 1 -> countLabel(ask.files, "file")
                else -> cleanUntrustedText(ask.name).ifBlank { "A file" }
            }
            val sizeLabel = formatByteSize(if (ask.bytes > 0L) ask.bytes else ask.size)
            val openPending = PendingIntent.getActivity(
                this,
                notifId,
                Intent(this, MainActivity::class.java)
                    .putExtra(EXTRA_OPEN_REQUEST_ID, ask.id)
                    .addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP),
                PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
            )
            val approvePending = PendingIntent.getService(
                this,
                notifId + 1,
                Intent(this, TransferService::class.java)
                    .setAction(ACTION_INCOMING_APPROVE)
                    .putExtra(EXTRA_REQUEST_ID, ask.id),
                PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
            )
            val declinePending = PendingIntent.getService(
                this,
                notifId + 2,
                Intent(this, TransferService::class.java)
                    .setAction(ACTION_INCOMING_DECLINE)
                    .putExtra(EXTRA_REQUEST_ID, ask.id),
                PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
            )
            val notification = Notification.Builder(this, INCOMING_CHANNEL)
                .setSmallIcon(R.drawable.ic_medrop_status)
                .setContentTitle("$sender wants to send you something")
                .setContentText("$itemLabel ($sizeLabel)")
                .setContentIntent(openPending)
                .setAutoCancel(false)
                .addAction(Notification.Action.Builder(null, "Decline", declinePending).build())
                .addAction(Notification.Action.Builder(null, "Accept", approvePending).build())
                .build()
            runCatching {
                nm.notify(notifId, notification)
                postedIncomingIds[ask.id] = notifId
            }
        }
        val pair = view.pairing
        if (pair != null && pair.incoming && pair.state == "compare") {
            if (pairingNotifiedId != pair.id) {
                val peerName = cleanUntrustedText(pair.name).ifBlank { "A device" }
                val openPending = PendingIntent.getActivity(
                    this,
                    PAIRING_NOTIFICATION_ID,
                    Intent(this, MainActivity::class.java)
                        .addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP),
                    PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
                )
                val notification = Notification.Builder(this, INCOMING_CHANNEL)
                    .setSmallIcon(R.drawable.ic_medrop_status)
                    .setContentTitle("$peerName wants to connect")
                    .setContentText("Open MeDrop to compare the code")
                    .setContentIntent(openPending)
                    .setAutoCancel(true)
                    .build()
                runCatching {
                    nm.notify(PAIRING_NOTIFICATION_ID, notification)
                    pairingNotifiedId = pair.id
                }
            }
        } else if (pairingNotifiedId.isNotEmpty()) {
            nm.cancel(PAIRING_NOTIFICATION_ID)
            pairingNotifiedId = ""
        }
    }

    private fun cancelIncomingNotification(requestId: String) {
        val notifId = postedIncomingIds.remove(requestId) ?: return
        runCatching { getSystemService(NotificationManager::class.java)?.cancel(notifId) }
    }

    private fun clearAllTransientNotifications() {
        val nm = getSystemService(NotificationManager::class.java) ?: return
        for (notifId in postedIncomingIds.values) {
            runCatching { nm.cancel(notifId) }
        }
        postedIncomingIds.clear()
        if (pairingNotifiedId.isNotEmpty()) {
            runCatching { nm.cancel(PAIRING_NOTIFICATION_ID) }
            pairingNotifiedId = ""
        }
    }

    private fun configureAdvertising(enabled: Boolean) {
        val lan = discovery ?: LanDiscovery(requireNotNull(getSystemService(NsdManager::class.java)))
            .also { discovery = it }
        if (!enabled) {
            advertisedPort = null
            lan.stopAdvertising()
            return
        }
        val listen = AppSettings.listen(this)
        val port = LanDiscovery.privateListenPort(listen)
        if (port == null) {
            advertisedPort = null
            lan.stopAdvertising()
            errors.value = "LAN advertising needs a private network address."
            return
        }
        errors.value = ""
        advertisedPort = port
        lan.startAdvertising(AppSettings.name(this), port) { message -> errors.value = message }
    }

    override fun onTimeout(startId: Int, fgsType: Int) {
        errors.value = "Android stopped sharing at its time limit."
        shutdown()
    }

    private fun shutdown() {
        MulticastLockHolder.setServiceNeedsIt(this, false)
        stopHomeWatcher()
        unregisterNetworkCallback()
        unregisterWallpaperListener()
        clearAllTransientNotifications()
        advertisedPort = null
        discovery?.stopAdvertising()
        discovery = null
        val session = synchronized(lifecycleLock) {
            startGeneration++
            val s = owned
            owned = null
            s
        }
        if (session != null) {
            if (current.value === session) current.value = null
            Thread { session.stop() }.start()
        }
        stopForeground(STOP_FOREGROUND_REMOVE)
        stopSelf()
    }

    override fun onDestroy() {
        DirectLink.close()
        TransferLocks.stop()
        MulticastLockHolder.setServiceNeedsIt(this, false)
        stopHomeWatcher()
        unregisterNetworkCallback()
        unregisterWallpaperListener()
        clearAllTransientNotifications()
        advertisedPort = null
        discovery?.stopAdvertising()
        discovery = null
        val session = synchronized(lifecycleLock) {
            startGeneration++
            val s = owned
            owned = null
            s
        }
        if (session != null) {
            if (current.value === session) current.value = null
            Thread { session.stop() }.start()
        }
        super.onDestroy()
    }
}
