package dev.deviceshare.android

import android.net.nsd.NsdManager
import android.net.nsd.NsdServiceInfo
import android.os.Handler
import android.os.Looper
import java.net.Inet4Address
import java.net.Inet6Address
import java.net.InetAddress

data class LanCandidate(val label: String, val address: String)

/** Local DNS-SD only. Results populate an address field; they grant no trust. */
@Suppress("DEPRECATION")
class LanDiscovery(private val manager: NsdManager) {
    companion object {
        private const val TYPE = "_deviceshare._tcp."

        /**
         * Returns the port for an explicit, reachable private listener, or null
         * for loopback, wildcard, link-local, public or non-numeric addresses.
         * Advertising never runs for a loopback-only engine.
         */
        fun privateListenPort(listen: String): Int? {
            val value = listen.trim()
            val host: String
            val portText: String
            if (value.startsWith("[")) {
                val end = value.indexOf(']')
                if (end < 0 || end + 1 >= value.length || value[end + 1] != ':') return null
                host = value.substring(1, end)
                portText = value.substring(end + 2)
            } else {
                val separator = value.lastIndexOf(':')
                if (separator <= 0 || value.indexOf(':') != separator) return null
                host = value.substring(0, separator)
                portText = value.substring(separator + 1)
            }
            val port = portText.toIntOrNull() ?: return null
            if (port !in 1..65535 || !numericHost(host)) return null
            val address = try {
                InetAddress.getByName(host)
            } catch (_: Exception) {
                return null
            }
            if (address.isAnyLocalAddress || address.isLoopbackAddress ||
                address.isMulticastAddress || address.isLinkLocalAddress) return null
            if (address is Inet4Address) return port.takeIf { address.isSiteLocalAddress }
            val bytes = address.address
            return port.takeIf { bytes.size == 16 && (bytes[0].toInt() and 0xfe) == 0xfc }
        }

        private fun numericHost(host: String): Boolean {
            if (host.isEmpty() || host.length > 64) return false
            if (host.contains(':')) return host.all { it.isDigit() || it in "abcdefABCDEF:." }
            return host.all { it.isDigit() || it == '.' } && host.count { it == '.' } == 3
        }
    }

    private val main = Handler(Looper.getMainLooper())
    private var active: NsdManager.DiscoveryListener? = null
    private var registration: NsdManager.RegistrationListener? = null

    fun stop() {
        val listener = active ?: return
        active = null
        runCatching { manager.stopServiceDiscovery(listener) }
    }

    /**
     * Registers an untrusted discovery hint for the running private listener.
     * The caller must unregister on stop and on failure. Loopback is refused.
     */
    fun startAdvertising(serviceName: String, port: Int, onFailure: (String) -> Unit) {
        stopAdvertising()
        if (port !in 1..65535) {
            onFailure("LAN advertising needs a private listener port.")
            return
        }
        val label = serviceName.filterNot { Character.isISOControl(it) || Character.getType(it) == Character.FORMAT.toInt() }
            .trim().take(60).ifBlank { "Device Share" }
        val info = NsdServiceInfo().apply {
            this.serviceName = label
            serviceType = TYPE
            setPort(port)
        }
        val listener = object : NsdManager.RegistrationListener {
            override fun onServiceRegistered(info: NsdServiceInfo) = Unit
            override fun onRegistrationFailed(info: NsdServiceInfo, error: Int) {
                main.post {
                    if (registration === this) {
                        registration = null
                        onFailure("LAN advertising could not start ($error). Sharing continues without it.")
                    }
                }
            }
            override fun onServiceUnregistered(info: NsdServiceInfo) = Unit
            override fun onUnregistrationFailed(info: NsdServiceInfo, error: Int) = Unit
        }
        registration = listener
        try {
            manager.registerService(info, NsdManager.PROTOCOL_DNS_SD, listener)
        } catch (_: RuntimeException) {
            registration = null
            onFailure("LAN advertising is unavailable. Sharing continues without it.")
        }
    }

    fun stopAdvertising() {
        val listener = registration ?: return
        registration = null
        runCatching { manager.unregisterService(listener) }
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
