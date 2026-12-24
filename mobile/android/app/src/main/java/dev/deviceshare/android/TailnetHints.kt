package dev.deviceshare.android

import org.json.JSONObject

internal data class TailnetHint(val name: String, val addresses: List<String>)

/** The Go bridge already strictly validates canonical numeric mesh endpoints.
 * Recheck display bounds and omit this phone's own addresses across all hints.
 * Nothing here performs a lookup, connects, persists network data or grants trust. */
internal fun parseTailnetHints(raw: String, localEndpoints: List<String>): List<TailnetHint> {
    require(raw.length <= 128 * 1024)
    val response = JSONObject(raw)
    require(response.optBoolean("available"))
    val rows = response.getJSONArray("candidates")
    require(rows.length() <= 128)
    fun host(endpoint: String): String {
        require(isPrivatePairEndpoint(endpoint))
        // Numeric literals only; byte comparison handles equivalent IPv6 forms.
        val value = endpoint.substringBeforeLast(':').removeSurrounding("[", "]")
        return java.net.InetAddress.getByName(value).address.joinToString(":")
    }
    val own = localEndpoints.filter(::isPrivatePairEndpoint).map(::host).toSet()
    return (0 until rows.length()).mapNotNull { i ->
        val row = rows.getJSONObject(i)
        val name = row.getString("name")
        require(name.isNotBlank() && name.length <= 256)
        val addresses = buildList {
            add(row.getString("address"))
            val more = row.optJSONArray("alternate_addresses")
            require((more?.length() ?: 0) <= 2)
            if (more != null) for (j in 0 until more.length()) add(more.getString(j))
        }.distinct()
        require(addresses.all(::isPrivatePairEndpoint))
        if (addresses.any { host(it) in own }) null else TailnetHint(name, addresses)
    }
}
