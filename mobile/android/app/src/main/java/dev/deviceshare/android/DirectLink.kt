package dev.deviceshare.android

import android.Manifest
import android.annotation.SuppressLint
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.content.pm.PackageManager
import android.net.wifi.WifiManager
import android.net.wifi.p2p.WifiP2pConfig
import android.net.wifi.p2p.WifiP2pManager
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.os.SystemClock
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.withTimeoutOrNull
import java.net.NetworkInterface
import java.security.MessageDigest
import java.security.SecureRandom

/** The name and password of a Wi-Fi that one phone opens just for the other. */
internal data class LinkKey(val name: String, val password: String) {
    val wire get() = "$name:$password"

    /** What a phone's own camera understands as "join this Wi-Fi". */
    val cameraCode get() = "WIFI:T:WPA;S:$name;P:$password;;"

    companion object {
        private const val ALPHABET = "23456789abcdefghjkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ"
        private val WIRE = Regex("DIRECT-[0-9A-Za-z-]{2,25}:[0-9A-Za-z]{8,63}")

        private fun of(bytes: ByteArray): LinkKey {
            val text = bytes.map { ALPHABET[(it.toInt() and 0xFF) % ALPHABET.length] }.joinToString("")
            return LinkKey("DIRECT-${text.take(2)}-MeDrop-${text.substring(2, 5)}", text.substring(5, 25))
        }

        fun fresh() = of(ByteArray(32).also { SecureRandom().nextBytes(it) })

        /** Both phones know both numbers of a tap, so each works out the same link. */
        fun ofTap(mine: String, theirs: String) = of(
            MessageDigest.getInstance("SHA-256").digest(
                ("medrop direct link 1\n" + listOf(mine, theirs).sorted().joinToString("\n")).toByteArray(),
            ),
        )

        /** The link offered in a scanned code, if there is one. */
        fun inCard(card: String): LinkKey? = card.substringAfter('?', "").split('&')
            .firstOrNull { it.startsWith("wifi=") }
            ?.let { runCatching { java.net.URLDecoder.decode(it.removePrefix("wifi="), "UTF-8") }.getOrNull() }
            ?.takeIf(WIRE::matches)
            ?.let { LinkKey(it.substringBefore(':'), it.substringAfter(':')) }
    }
}

/**
 * Wi-Fi straight between two phones, for when no network joins them. One phone
 * opens it, the other joins; both normally stay on their own Wi-Fi. It carries
 * no trust: pairing and encryption are the same as on any network. It closes
 * by itself when nothing has used it for two minutes;
 * it counts as used while phones are on it and MeDrop is open.
 */
@SuppressLint("MissingPermission") // usable() is asked before every use
internal object DirectLink {
    const val HOST = "192.168.49.1"
    private const val IDLE_MS = 120_000L

    private val main = Handler(Looper.getMainLooper())
    private var manager: WifiP2pManager? = null
    private var channel: WifiP2pManager.Channel? = null
    private var usedAt = 0L

    /** The link this phone has open for others, or null. */
    val hosted = MutableStateFlow<LinkKey?>(null)

    /** How many phones are on the link this phone opened. */
    val guests = MutableStateFlow(0)
    private var joined: LinkKey? = null

    /** Whether another phone is on the link, or this one is on another's. */
    val linked get() = joined != null || guests.value > 0

    val permission: String
        get() = if (Build.VERSION.SDK_INT >= 33) Manifest.permission.NEARBY_WIFI_DEVICES
        else Manifest.permission.ACCESS_FINE_LOCATION

    fun supported(context: Context): Boolean = Build.VERSION.SDK_INT >= 29 &&
        context.packageManager.hasSystemFeature(PackageManager.FEATURE_WIFI_DIRECT) &&
        context.applicationContext.getSystemService(WifiManager::class.java)?.isWifiEnabled == true

    fun allowed(context: Context): Boolean =
        context.checkSelfPermission(permission) == PackageManager.PERMISSION_GRANTED

    fun usable(context: Context) = supported(context) && allowed(context)

    /** Opens a link, or keeps the open one alive. Null when this phone cannot. */
    suspend fun host(context: Context, key: LinkKey? = null): LinkKey? {
        if (!usable(context)) return null
        usedAt = SystemClock.elapsedRealtime()
        hosted.value?.takeIf { key == null || key == it }?.let { return it }
        if (!prepare(context)) return null
        val wanted = key ?: LinkKey.fresh()
        if (!act { m, c, l -> m.createGroup(c, config(wanted), l) }) return null
        hosted.value = wanted
        if (awaitAddress(context)) return wanted
        close()
        return null
    }

    /** Joins the link another phone opened. It may take that phone a moment to do so. */
    suspend fun join(context: Context, key: LinkKey): Boolean {
        if (!usable(context) || !prepare(context)) return false
        usedAt = SystemClock.elapsedRealtime()
        joined = key
        val until = SystemClock.elapsedRealtime() + 25_000L
        while (joined == key && SystemClock.elapsedRealtime() < until) {
            if (act { m, c, l -> m.connect(c, config(key), l) } && awaitAddress(context)) return true
            act { m, c, l -> m.cancelConnect(c, l) }
            delay(1_000)
        }
        if (joined == key) close()
        return false
    }

    /** Called while something is moving, so the link is not taken away under it. */
    fun used() {
        usedAt = SystemClock.elapsedRealtime()
    }

    fun close() {
        main.removeCallbacks(idle)
        if (hosted.value == null && joined == null) return
        hosted.value = null
        joined = null
        guests.value = 0
        val m = manager ?: return
        val c = channel ?: return
        runCatching { m.removeGroup(c, null) }
    }

    private val idle = object : Runnable {
        override fun run() {
            if (TransferLocks.busy) used()
            if (SystemClock.elapsedRealtime() - usedAt > IDLE_MS) close() else main.postDelayed(this, 15_000L)
        }
    }

    private fun config(key: LinkKey): WifiP2pConfig = WifiP2pConfig.Builder()
        .setNetworkName(key.name)
        .setPassphrase(key.password)
        .enablePersistentMode(false)
        .build()

    private suspend fun prepare(context: Context): Boolean {
        val app = context.applicationContext
        if (channel == null) {
            val m = app.getSystemService(WifiP2pManager::class.java) ?: return false
            channel = m.initialize(app, Looper.getMainLooper()) { channel = null } ?: return false
            if (manager == null) app.registerReceiver(object : BroadcastReceiver() {
                override fun onReceive(c: Context, intent: Intent) = changed(app)
            }, IntentFilter(WifiP2pManager.WIFI_P2P_CONNECTION_CHANGED_ACTION))
            manager = m
        }
        // Something else, such as a screen being cast, may be using it. Leave that alone.
        val current = CompletableDeferred<String?>()
        runCatching { manager?.requestGroupInfo(channel) { current.complete(it?.networkName) } }
            .onFailure { current.complete(null) }
        val name = withTimeoutOrNull(3_000L) { current.await() }
        if (name != null) {
            if ("-MeDrop-" !in name) return false
            act { m, c, l -> m.removeGroup(c, l) }
            delay(300)
        }
        hosted.value = null
        joined = null
        guests.value = 0
        main.removeCallbacks(idle)
        main.postDelayed(idle, 15_000L)
        return true
    }

    private suspend fun act(
        call: (WifiP2pManager, WifiP2pManager.Channel, WifiP2pManager.ActionListener) -> Unit,
    ): Boolean {
        val done = CompletableDeferred<Boolean>()
        val m = manager ?: return false
        val c = channel ?: return false
        runCatching {
            call(m, c, object : WifiP2pManager.ActionListener {
                override fun onSuccess() { done.complete(true) }
                override fun onFailure(reason: Int) { done.complete(false) }
            })
        }.onFailure { return false }
        return withTimeoutOrNull(5_000L) { done.await() } ?: false
    }

    /** Waits for an address on the link and tells the engine about it. */
    private suspend fun awaitAddress(context: Context): Boolean = withTimeoutOrNull(8_000L) {
        while (!hasAddress()) delay(200)
        AndroidLocalNetworks.push(context)
        true
    } ?: false

    private fun hasAddress(): Boolean = runCatching {
        NetworkInterface.getNetworkInterfaces().asSequence().any { nic ->
            nic.name.startsWith("p2p") && nic.isUp && nic.interfaceAddresses.any { it.address is java.net.Inet4Address }
        }
    }.getOrDefault(false)

    private fun changed(context: Context) {
        AndroidLocalNetworks.push(context)
        if (hosted.value == null) return
        runCatching { manager?.requestGroupInfo(channel) { guests.value = it?.clientList?.size ?: 0 } }
    }
}
