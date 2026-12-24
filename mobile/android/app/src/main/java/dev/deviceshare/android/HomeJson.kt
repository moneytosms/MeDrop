package dev.deviceshare.android

import org.json.JSONArray
import org.json.JSONObject

internal fun parseHomeView(raw: String): HomeView {
    val obj = JSONObject(raw)
    val selfObj = obj.optJSONObject("self") ?: JSONObject()
    val listenObj = obj.optJSONObject("listening") ?: JSONObject()
    val pairObj = obj.optJSONObject("pairing")

    return HomeView(
        revision = obj.optString("revision"),
        self = HomeSelf(
            name = cleanUntrustedText(selfObj.optString("name")),
            fingerprint = selfObj.optString("fingerprint"),
            address = selfObj.optString("address"),
        ),
        listening = HomeListening(
            asked = listenObj.optBoolean("asked"),
            on = listenObj.optBoolean("on"),
            reachable = listenObj.optBoolean("reachable"),
            fixed = listenObj.optBoolean("fixed"),
        ),
        people = obj.optJSONArray("people").toList { p ->
            HomePerson(
                name = cleanUntrustedText(p.optString("name")),
                device = p.optString("device"),
                fingerprint = p.optString("fingerprint"),
                mine = p.optBoolean("mine"),
                presence = p.optString("presence", "unknown"),
            )
        },
        nearby = obj.optJSONArray("nearby").toList { n ->
            HomeNearby(
                name = cleanUntrustedText(n.optString("name")),
                address = n.optString("address"),
            )
        },
        pairing = pairObj?.let { p ->
            HomePairing(
                id = p.optString("id"),
                name = cleanUntrustedText(p.optString("name")),
                device = p.optString("device"),
                code = p.optString("code"),
                state = p.optString("state"),
                reason = p.optString("reason"),
                incoming = p.optBoolean("incoming"),
                known = p.optBoolean("known"),
            )
        },
        incoming = obj.optJSONArray("incoming").toList { a ->
            HomeAsk(
                id = a.optString("id"),
                peer = cleanUntrustedText(a.optString("peer")),
                fingerprint = a.optString("fingerprint"),
                name = cleanUntrustedText(a.optString("name")),
                kind = a.optString("kind"),
                size = a.optLong("size"),
                files = a.optInt("files"),
                bytes = a.optLong("bytes"),
            )
        },
        sending = obj.optJSONArray("sending").toList { s ->
            HomeSend(
                id = s.optString("id"),
                peer = cleanUntrustedText(s.optString("peer")),
                fingerprint = s.optString("fingerprint"),
                kind = s.optString("kind"),
                name = cleanUntrustedText(s.optString("name")),
                files = s.optInt("files"),
                bytes = s.optLong("bytes"),
                sent = s.optLong("sent"),
                state = s.optString("state"),
                error = s.optString("error"),
            )
        },
        received = obj.optJSONArray("received").toList { r ->
            HomeReceived(
                transferKey = r.optString("transfer_key"),
                name = cleanUntrustedText(r.optString("name")),
                path = r.optString("path"),
                kind = r.optString("kind"),
                size = r.optLong("size"),
                sender = cleanUntrustedText(r.optString("sender")),
                received = r.optString("received"),
            )
        },
        folder = obj.optString("folder"),
    )
}

internal fun encodeLocalNetworksJson(entries: List<LocalNetEntry>): String {
    val arr = JSONArray()
    for (entry in entries) {
        arr.put(
            JSONObject()
                .put("kind", entry.kind)
                .put("interface", entry.iface)
                .put("address", entry.address)
                .put("prefix", entry.prefix),
        )
    }
    return arr.toString()
}

internal fun parsePairedEndpoints(peersJson: String): Set<String> {
    val trimmed = peersJson.trim()
    if (trimmed.isEmpty() || trimmed == "null") return emptySet()
    val arr = JSONArray(trimmed)
    val out = HashSet<String>()
    for (i in 0 until arr.length()) {
        val peer = arr.optJSONObject(i) ?: continue
        val addr = peer.optString("address").trim()
        if (addr.isNotEmpty()) out.add(addr)
        val eps = peer.optJSONArray("endpoints") ?: continue
        for (j in 0 until eps.length()) {
            val ep = eps.optString(j).trim()
            if (ep.isNotEmpty()) out.add(ep)
        }
    }
    return out
}

private inline fun <T> JSONArray?.toList(map: (JSONObject) -> T): List<T> {
    if (this == null) return emptyList()
    val out = ArrayList<T>(length())
    for (i in 0 until length()) {
        val item = optJSONObject(i) ?: continue
        out.add(map(item))
    }
    return out
}
