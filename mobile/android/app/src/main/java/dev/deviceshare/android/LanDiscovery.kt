package dev.deviceshare.android

import android.net.nsd.NsdManager
import android.net.nsd.NsdServiceInfo
import android.os.Handler
import android.os.Looper
import java.net.Inet6Address

data class LanCandidate(val label: String, val address: String)

/** Local DNS-SD only. Results populate an address field; they grant no trust. */
@Suppress("DEPRECATION")
class LanDiscovery(private val manager: NsdManager) {
    companion object { private const val TYPE = "_deviceshare._tcp." }
    private val main = Handler(Looper.getMainLooper())
    private var active: NsdManager.DiscoveryListener? = null

    fun stop() {
        val listener = active ?: return
        active = null
        runCatching { manager.stopServiceDiscovery(listener) }
    }

    fun start(onResults: (List<LanCandidate>) -> Unit, onFailure: (String) -> Unit) {
        stop()
        val pending = LinkedHashMap<String, NsdServiceInfo>()
        val found = LinkedHashMap<String, LanCandidate>()
        val present = HashSet<String>()
        var resolving = false
        val listener = object : NsdManager.DiscoveryListener {
            fun next() {
                if (active !== this || resolving || pending.isEmpty()) return
                val entry = pending.entries.first()
                val key = entry.key
                val info = entry.value
                pending.remove(key)
                resolving = true
                val discovery = this
                try {
                    manager.resolveService(info, object : NsdManager.ResolveListener {
                        override fun onResolveFailed(info: NsdServiceInfo, error: Int) {
                            main.post { resolving = false; next() }
                        }
                        override fun onServiceResolved(info: NsdServiceInfo) {
                            main.post {
                                resolving = false
                                if (active !== discovery) return@post
                                val ip = info.host
                                if (key in present && ip != null && !ip.isAnyLocalAddress &&
                                    !ip.isLoopbackAddress && !ip.isMulticastAddress && info.port in 1..65535) {
                                    val host = ip.hostAddress.orEmpty()
                                    if (host.isNotEmpty()) {
                                        val endpoint = if (ip is Inet6Address) "[$host]:${info.port}" else "$host:${info.port}"
                                        val label = key.filterNot { Character.isISOControl(it) || Character.getType(it) == Character.FORMAT.toInt() }.take(80)
                                        found[key] = LanCandidate(label.ifBlank { "Nearby device" }, endpoint)
                                        onResults(found.values.distinctBy { it.address }.toList())
                                    }
                                }
                                next()
                            }
                        }
                    })
                } catch (_: RuntimeException) {
                    resolving = false
                    main.post { next() }
                }
            }
            override fun onDiscoveryStarted(type: String) = Unit
            override fun onDiscoveryStopped(type: String) = Unit
            override fun onStartDiscoveryFailed(type: String, error: Int) {
                main.post {
                    if (active === this) {
                        stop()
                        onFailure("LAN discovery could not start ($error). Enter an address manually.")
                    }
                }
            }
            override fun onStopDiscoveryFailed(type: String, error: Int) = Unit
            override fun onServiceFound(info: NsdServiceInfo) {
                main.post {
                    if (active !== this || info.serviceType.trimEnd('.') != TYPE.trimEnd('.')) return@post
                    val key = info.serviceName
                    if (key.length > 256 || present.size >= 32 || !present.add(key)) return@post
                    pending[key] = info
                    next()
                }
            }
            override fun onServiceLost(info: NsdServiceInfo) {
                main.post {
                    if (active !== this) return@post
                    val key = info.serviceName
                    present.remove(key)
                    pending.remove(key)
                    found.remove(key)
                    onResults(found.values.distinctBy { it.address }.toList())
                }
            }
        }
        active = listener
        try {
            manager.discoverServices(TYPE, NsdManager.PROTOCOL_DNS_SD, listener)
        } catch (_: RuntimeException) {
            stop()
            onFailure("LAN discovery is unavailable. Enter an address manually.")
        }
    }
}
