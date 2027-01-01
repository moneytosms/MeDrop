package dev.deviceshare.android

import org.json.JSONArray
import org.json.JSONObject

internal fun parseHomeView(raw: String): HomeView {
    val obj = JSONObject(raw)
    val selfObj = obj.optJSONObject("self") ?: JSONObject()
    val listenObj = obj.optJSONObject("listening") ?: JSONObject()
    val listening = HomeListening(
        asked = listenObj.optBoolean("asked"),
        on = listenObj.optBoolean("on"),
        reachable = listenObj.optBoolean("reachable"),
        fixed = listenObj.optBoolean("fixed"),
    )
    val pairObj = obj.optJSONObject("pairing")
    val remoteObj = obj.optJSONObject("remote")
    val guestObj = obj.optJSONObject("guest")

    return HomeView(
        revision = obj.optString("revision"),
        self = HomeSelf(
            name = cleanUntrustedText(selfObj.optString("name")),
            fingerprint = selfObj.optString("fingerprint"),
            address = selfObj.optString("address"),
            picture = selfObj.optString("picture"),
            kind = selfObj.optString("kind"),
            setup = selfObj.optBoolean("setup", false),
            pictureShared = if (selfObj.has("picture_shared")) selfObj.optBoolean("picture_shared", true) else true,
        ),
        listening = listening,
        people = obj.optJSONArray("people").toList { p ->
            HomePerson(
                name = cleanUntrustedText(p.optString("name")),
                label = cleanUntrustedText(p.optString("label")),
                device = p.optString("device"),
                os = p.optString("os"),
                picture = p.optString("picture"),
                fingerprint = p.optString("fingerprint"),
                mine = p.optBoolean("mine"),
                presence = p.optString("presence", "unknown"),
                via = p.optString("via"),
            )
        },
        nearby = obj.optJSONArray("nearby").toList { n ->
            HomeNearby(
                name = cleanUntrustedText(n.optString("name")),
                address = n.optString("address"),
                os = n.optString("os"),
                device = n.optString("device"),
                app = n.optString("app"),
                id = n.optString("id"),
            )
        },
        tailnet = obj.optJSONArray("tailnet").toList { t ->
            HomeTailnet(
                name = cleanUntrustedText(t.optString("name")),
                device = t.optString("device"),
                os = t.optString("os"),
                online = t.optBoolean("online"),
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
                fingerprint = p.optString("fingerprint"),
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
            val eta = if (s.has("eta_seconds") && !s.isNull("eta_seconds")) {
                s.optDouble("eta_seconds").takeIf { it.isFinite() && it > 0.0 }
            } else null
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
                etaSeconds = eta,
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
                digest = r.optString("digest"),
            )
        },
        folder = obj.optString("folder"),
        visibility = resolveVisibility(obj.optString("visibility"), listening),
        remote = remoteObj?.let { parseRemoteViewObject(it) } ?: HomeRemote(),
        guest = guestObj?.let { parseGuestViewObject(it) },
    )
}

internal fun parseRemoteView(raw: String): HomeRemote =
    runCatching { parseRemoteViewObject(JSONObject(raw)) }.getOrDefault(HomeRemote())

private fun parseRemoteViewObject(obj: JSONObject): HomeRemote = HomeRemote(
    on = obj.optBoolean("on", false),
    state = obj.optString("state", "off").lowercase().trim().ifBlank { "off" },
)

internal fun parseGuestView(raw: String): HomeGuest? {
    val trimmed = raw.trim()
    if (trimmed.isEmpty() || trimmed == "null") return null
    return runCatching { parseGuestViewObject(JSONObject(trimmed)) }.getOrNull()
}

internal fun parseGuestNetwork(raw: String): String =
    raw.lowercase().trim().takeIf { it == "lan" || it == "mesh" || it == "direct" }.orEmpty()

internal fun parseGuestNetworks(raw: List<String>): List<String> = buildList {
    for (entry in raw) {
        val kind = parseGuestNetwork(entry)
        if (kind.isNotEmpty() && kind !in this) add(kind)
    }
}

private fun parseGuestViewObject(obj: JSONObject): HomeGuest? {
    val url = cleanUntrustedText(obj.optString("url")).trim()
    // A page a tap opened means nothing until somebody looks at it.
    if (url.isEmpty() || obj.optBoolean("unopened")) return null
    val filesArr = obj.optJSONArray("files")
    val files = if (filesArr != null) {
        buildList(filesArr.length().coerceAtMost(64)) {
            for (i in 0 until filesArr.length().coerceAtMost(64)) {
                val f = cleanUntrustedText(filesArr.optString(i)).trim()
                if (f.isNotEmpty()) add(f)
            }
        }
    } else emptyList()
    val rawNetworks = obj.optJSONArray("networks")?.let { arr ->
        List(arr.length().coerceAtMost(8)) { i -> arr.optString(i) }
    }.orEmpty()
    val phonesArr = obj.optJSONArray("phones")
    val phones = List((phonesArr?.length() ?: 0).coerceAtMost(16)) { i ->
        val p = phonesArr?.optJSONObject(i)
        HomeGuestPhone(
            name = cleanUntrustedText(p?.optString("name").orEmpty()).trim(),
            file = cleanUntrustedText(p?.optString("file").orEmpty()).trim(),
            percent = (p?.optInt("percent") ?: 0).coerceIn(0, 100),
            sent = (p?.optInt("sent") ?: 0).coerceAtLeast(0),
        )
    }.filter { it.name.isNotEmpty() }
    return HomeGuest(
        url = url,
        phones = phones,
        expires = cleanUntrustedText(obj.optString("expires")),
        files = files,
        visited = obj.optBoolean("visited", false),
        network = parseGuestNetwork(obj.optString("network")),
        networks = parseGuestNetworks(rawNetworks),
    )
}

internal fun parseSharedClipboard(raw: String): HomeSharedClipboard =
    runCatching {
        val obj = JSONObject(raw)
        val last = obj.optJSONObject("last")
        HomeSharedClipboard(
            on = obj.optBoolean("on", false),
            lastFrom = cleanUntrustedText(last?.optString("from").orEmpty()).trim(),
            lastAt = last?.optString("at").orEmpty(),
            lastKind = last?.optString("kind").orEmpty(),
        )
    }.getOrDefault(HomeSharedClipboard())

internal fun parseSharedClipboardTake(raw: String): dev.deviceshare.android.desk.SharedClipboardTake =
    runCatching {
        val obj = JSONObject(raw)
        val kind = obj.optString("kind").lowercase().trim()
        dev.deviceshare.android.desk.SharedClipboardTake(
            on = obj.optBoolean("on", false),
            seq = obj.optLong("n", 0L),
            from = cleanUntrustedText(obj.optString("from")).trim(),
            kind = kind,
            text = if (kind == "text" || kind == "link") obj.optString("text") else "",
            pictureBase64 = if (kind == "picture") obj.optString("picture") else "",
        )
    }.getOrDefault(dev.deviceshare.android.desk.SharedClipboardTake())

internal fun parseConflictPolicy(raw: String): String =
    runCatching {
        val obj = JSONObject(raw)
        val rec = obj.optJSONObject("receiving") ?: return@runCatching "rename"
        when (rec.optString("conflict_policy")) {
            "overwrite" -> "overwrite"
            "reject" -> "reject"
            else -> "rename"
        }
    }.getOrDefault("rename")

internal fun parseBlockedDevices(raw: String): List<BlockedDevice> {
    val trimmed = raw.trim()
    if (trimmed.isEmpty() || trimmed == "null") return emptyList()
    return runCatching {
        val arr = JSONArray(trimmed)
        buildList(arr.length().coerceAtMost(256)) {
            for (i in 0 until arr.length().coerceAtMost(256)) {
                val obj = arr.optJSONObject(i) ?: continue
                val pin = obj.optString("fingerprint").trim().lowercase()
                if (!isSafeHexId(pin)) continue
                add(
                    BlockedDevice(
                        fingerprint = pin,
                        name = cleanUntrustedText(obj.optString("name")).trim().ifBlank { "Device" },
                        revision = obj.optString("revision").trim().lowercase(),
                    ),
                )
            }
        }
    }.getOrDefault(emptyList())
}

internal fun encodeLocalNetworksJson(entries: List<LocalNetEntry>): String {
    val arr = JSONArray()
    for (entry in entries) {
        val obj = JSONObject()
            .put("kind", entry.kind)
            .put("interface", entry.iface)
            .put("address", entry.address)
            .put("prefix", entry.prefix)
        if (entry.index > 0) obj.put("index", entry.index)
        arr.put(obj)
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
