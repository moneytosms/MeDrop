package dev.deviceshare.android

import android.content.Context
import android.net.ConnectivityManager
import android.net.LinkProperties
import android.net.Network
import android.net.NetworkCapabilities
import android.os.ParcelFileDescriptor
import bindings.Bindings
import bindings.NetworkPinner
import java.net.Inet4Address
import java.net.InetAddress
import java.net.NetworkInterface

/**
 * Collects Wi-Fi, Ethernet, hotspot and Tailscale VPN IPv4 addresses from
 * ConnectivityManager/LinkProperties and supplies them to the Go engine for
 * ListenAuto, where Go cannot enumerate interfaces on recent Android.
 */
internal object AndroidLocalNetworks {
    @Volatile
    private var lans: List<Pair<Network, LinkProperties>> = emptyList()

    @Volatile
    private var ownHotspots: List<(InetAddress) -> Boolean> = emptyList()

    /**
     * Ties the engine's connections to the Wi-Fi or Ethernet an address is on.
     * Without it Android sends them over mobile data when the Wi-Fi has no internet.
     * A VPN that forbids this leaves the connection as it was.
     */
    val pinner = NetworkPinner { fd, address ->
        runCatching {
            val to = InetAddress.getByName(address)
            val network = lans.firstOrNull { (_, props) ->
                props.routes.any { !it.isDefaultRoute && it.matches(to) }
            }?.first
                // A campus Wi-Fi can lead to other private ranges. This phone's own hotspot is not on it.
                ?: lans.firstOrNull { (_, props) -> props.routes.any { it.isDefaultRoute } }?.first
                    ?.takeIf { ownHotspots.none { inside -> inside(to) } }
                ?: return@runCatching
            ParcelFileDescriptor.fromFd(fd.toInt()).use { network.bindSocket(it.fileDescriptor) }
        }
    }

    @Suppress("DEPRECATION")
    fun collect(context: Context): List<LocalNetEntry> {
        val cm = context.getSystemService(ConnectivityManager::class.java) ?: return emptyList()
        val candidates = mutableListOf<AndroidNetCandidate>()
        val cellularIfaces = HashSet<String>()
        val cmIfaces = HashSet<String>()
        val ifaceIndices = HashMap<String, Int>()
        val hotspots = mutableListOf<(InetAddress) -> Boolean>()
        val found = mutableListOf<Pair<Network, LinkProperties>>()

        fun indexFor(name: String): Int = ifaceIndices.getOrPut(name) {
            runCatching { NetworkInterface.getByName(name)?.index ?: 0 }.getOrDefault(0)
        }

        runCatching {
            for (network in cm.allNetworks) {
                val caps = cm.getNetworkCapabilities(network) ?: continue
                val props = cm.getLinkProperties(network) ?: continue
                val iface = props.interfaceName.orEmpty().trim()
                if (iface.isEmpty()) continue
                val isCellular = caps.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR)
                val isWifi = caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI)
                val isEthernet = caps.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET)
                val isVpn = caps.hasTransport(NetworkCapabilities.TRANSPORT_VPN)
                if (isCellular && !isVpn) cellularIfaces.add(iface)
                cmIfaces.add(iface)
                if ((isWifi || isEthernet) && !isVpn) found += network to props
                val ifIndex = indexFor(iface)
                for (linkAddr in props.linkAddresses) {
                    val addr = linkAddr.address
                    if (addr !is Inet4Address) continue
                    val ip = addr.hostAddress.orEmpty()
                    candidates.add(
                        AndroidNetCandidate(
                            interfaceName = iface,
                            address = ip,
                            prefix = linkAddr.prefixLength,
                            index = ifIndex,
                            isWifi = isWifi,
                            isEthernet = isEthernet,
                            isVpn = isVpn,
                            isCellular = isCellular,
                        ),
                    )
                }
            }
        }

        // Hotspot (SoftAP / tethering) interfaces are often omitted from
        // ConnectivityManager.allNetworks. Check only hotspot-named interfaces
        // and never touch cellular or tunnel interfaces.
        runCatching {
            val ifaces = NetworkInterface.getNetworkInterfaces() ?: return@runCatching
            while (ifaces.hasMoreElements()) {
                val nic = ifaces.nextElement()
                val name = nic.name.orEmpty().trim()
                if (name.isEmpty() || name in cellularIfaces || name in cmIfaces) continue
                if (!runCatching { nic.isUp && !nic.isLoopback }.getOrDefault(false)) continue
                if (isBlockedInterfaceName(name) || isTunnelInterfaceName(name)) continue
                if (!isLikelyHotspotInterface(name)) continue
                val ifIndex = runCatching { nic.index }.getOrDefault(0)
                for (ifaceAddr in nic.interfaceAddresses) {
                    val addr = ifaceAddr.address
                    if (addr !is Inet4Address) continue
                    val ip = addr.hostAddress.orEmpty()
                    hotspots += { to -> sameSubnet(addr, to, ifaceAddr.networkPrefixLength.toInt()) }
                    candidates.add(
                        AndroidNetCandidate(
                            interfaceName = name,
                            address = ip,
                            prefix = ifaceAddr.networkPrefixLength.toInt(),
                            index = ifIndex,
                            isHotspot = true,
                        ),
                    )
                }
            }
        }

        lans = found
        ownHotspots = hotspots
        return filterAndroidLocalNetworks(candidates)
    }

    fun push(context: Context): List<LocalNetEntry> {
        val entries = collect(context)
        runCatching { Bindings.setLocalNetworks(encodeLocalNetworksJson(entries)) }
        return entries
    }
}

internal fun sameSubnet(a: InetAddress, b: InetAddress, prefix: Int): Boolean {
    val x = a.address
    val y = b.address
    if (x.size != y.size || prefix !in 0..x.size * 8) return false
    return (0 until prefix).all { (x[it / 8].toInt() xor y[it / 8].toInt()) and (0x80 shr it % 8) == 0 }
}
