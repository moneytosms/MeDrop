package dev.deviceshare.android

import java.net.Inet4Address
import java.net.Inet6Address
import java.net.InetAddress
import java.net.NetworkInterface

private fun isPrivateNetworkAddress(ip: InetAddress): Boolean {
    if (ip.isAnyLocalAddress || ip.isLoopbackAddress || ip.isMulticastAddress || ip.isLinkLocalAddress) return false
    val bytes = ip.address
    return when (ip) {
        is Inet4Address -> ip.isSiteLocalAddress ||
            ((bytes[0].toInt() and 255) == 100 && (bytes[1].toInt() and 192) == 64)
        is Inet6Address -> ip.scopeId == 0 && bytes.size == 16 && (bytes[0].toInt() and 0xfe) == 0xfc
        else -> false
    }
}

/** Actual assigned addresses only; no scan and no public/wildcard suggestion. */
internal fun privateNetworkEndpoints(): List<String> = runCatching {
    val interfaces = NetworkInterface.getNetworkInterfaces() ?: return@runCatching emptyList()
    interfaces.toList().filter { runCatching { it.isUp && !it.isLoopback }.getOrDefault(false) }
        .flatMap { it.inetAddresses.toList() }
        .filter(::isPrivateNetworkAddress)
        .mapNotNull {
            val host = it.hostAddress.orEmpty()
            if (host.isBlank() || '%' in host) null else if (it is Inet6Address) "[$host]:49821" else "$host:49821"
        }
        .distinct().sorted().take(12)
}.getOrDefault(emptyList())

/** Only numeric private address + port; no DNS lookup for a UI predicate. */
internal fun isPrivatePairEndpoint(endpoint: String): Boolean {
    val host: String
    val port: String
    if (endpoint.startsWith("[")) {
        val end = endpoint.indexOf(']')
        if (end < 0 || endpoint.getOrNull(end + 1) != ':') return false
        host = endpoint.substring(1, end)
        port = endpoint.substring(end + 2)
        if (':' !in host || host.any { it !in "0123456789abcdefABCDEF:." }) return false
    } else {
        host = endpoint.substringBeforeLast(':')
        port = endpoint.substringAfterLast(':')
        if (host.count { it == '.' } != 3 || host.any { it !in "0123456789." }) return false
    }
    if ((port.toIntOrNull() ?: 0) !in 1..65535 || host.length > 64) return false
    return runCatching {
        val address = if (':' in host) {
            // The previously checked colon-containing IPv6 literal is never a DNS name.
            InetAddress.getByName(host)
        } else {
            val parts = host.split('.')
            val bytes = parts.map {
                val n = it.toIntOrNull() ?: return@runCatching false
                if (n !in 0..255 || it != n.toString()) return@runCatching false
                n.toByte()
            }.toByteArray()
            InetAddress.getByAddress(bytes)
        }
        isPrivateNetworkAddress(address)
    }.getOrDefault(false)
}

/** No wildcard or public listener starts via a stale saved setting or quick action. */
internal fun isSafeSharingEndpoint(endpoint: String): Boolean {
    if (isPrivatePairEndpoint(endpoint)) return true
    val host = endpoint.substringBeforeLast(':')
    val port = endpoint.substringAfterLast(':').toIntOrNull() ?: return false
    return port in 1..65535 && host in listOf("127.0.0.1", "[::1]")
}

/** A contextual hint only: a CGNAT or ULA address does not identify the VPN
 * provider, a tailnet membership, a peer or trust. No DNS or network probes. */
internal fun isTailscaleRangeAddress(ip: InetAddress): Boolean {
    val b = ip.address.map { it.toInt() and 255 }
    return when (ip) {
        is Inet4Address -> b.size == 4 && b[0] == 100 && b[1] in 64..127
        is Inet6Address -> b.size == 16 && b.take(6) == listOf(0xfd, 0x7a, 0x11, 0x5c, 0xa1, 0xe0)
        else -> false
    }
}

internal fun hasAssignedTailscaleRangeAddress(): Boolean = runCatching {
    NetworkInterface.getNetworkInterfaces()?.toList().orEmpty().any { nic ->
        nic.isUp && !nic.isLoopback && nic.inetAddresses.toList().any(::isTailscaleRangeAddress)
    }
}.getOrDefault(false)
