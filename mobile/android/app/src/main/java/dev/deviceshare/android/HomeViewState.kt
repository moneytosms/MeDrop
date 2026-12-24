package dev.deviceshare.android

import java.text.DecimalFormat
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.util.Locale
import kotlin.math.floor
import kotlin.math.log10
import kotlin.math.min
import kotlin.math.pow

internal const val PERMISSION_ACCESS_LOCAL_NETWORK = "android.permission.ACCESS_LOCAL_NETWORK"
internal const val ANDROID_17_SDK_INT = 37
internal const val SHORTCUT_PEER_PREFIX = "peer-"

internal data class HomeSelf(
    val name: String = "",
    val fingerprint: String = "",
    val address: String = "",
)

internal data class HomeListening(
    val asked: Boolean = false,
    val on: Boolean = false,
    val reachable: Boolean = false,
    val fixed: Boolean = false,
)

internal data class HomePerson(
    val name: String,
    val device: String = "",
    val fingerprint: String,
    val mine: Boolean = false,
    val presence: String = "unknown", // ready, away, unknown
)

internal data class HomeNearby(
    val name: String,
    val address: String,
)

internal data class HomePairing(
    val id: String,
    val name: String,
    val device: String = "",
    val code: String = "",
    val state: String, // connecting, compare, waiting, done, declined, failed
    val reason: String = "",
    val incoming: Boolean = false,
    val known: Boolean = false,
)

internal data class HomeAsk(
    val id: String,
    val peer: String,
    val fingerprint: String,
    val name: String,
    val kind: String,
    val size: Long,
    val files: Int = 0,
    val bytes: Long = 0,
)

internal data class HomeSend(
    val id: String,
    val peer: String,
    val fingerprint: String,
    val kind: String,
    val name: String,
    val files: Int,
    val bytes: Long,
    val sent: Long,
    val state: String, // waiting, asking, sending, paused, done, declined, failed, cancelled, expired
    val error: String = "",
)

internal data class HomeReceived(
    val transferKey: String,
    val name: String,
    val path: String,
    val kind: String, // file, text, url, clipboard
    val size: Long,
    val sender: String,
    val received: String,
)

internal data class HomeView(
    val revision: String = "",
    val self: HomeSelf = HomeSelf(),
    val listening: HomeListening = HomeListening(),
    val people: List<HomePerson> = emptyList(),
    val nearby: List<HomeNearby> = emptyList(),
    val pairing: HomePairing? = null,
    val incoming: List<HomeAsk> = emptyList(),
    val sending: List<HomeSend> = emptyList(),
    val received: List<HomeReceived> = emptyList(),
    val folder: String = "",
)

internal data class DeviceStatus(
    val note: String = "",
    val bad: Boolean = false,
    val progress: Float? = null,
)

internal data class ReceivedGroup(
    val key: String,
    val items: List<HomeReceived>,
)

/** One OS-observed network address before filtering for ListenAuto. */
internal data class AndroidNetCandidate(
    val interfaceName: String,
    val address: String,
    val prefix: Int = 0,
    val isWifi: Boolean = false,
    val isEthernet: Boolean = false,
    val isVpn: Boolean = false,
    val isCellular: Boolean = false,
    val isHotspot: Boolean = false,
)

/** Filtered network entry sent to the engine's SetLocalNetworks binding. */
internal data class LocalNetEntry(
    val kind: String, // "lan" or "mesh"
    val iface: String,
    val address: String,
    val prefix: Int,
)

private val BLOCKED_IFACE_PREFIXES = listOf(
    "rmnet", "pdp_ip", "ccmni", "wwan", "docker", "br-", "veth",
    "virbr", "vmnet", "vboxnet", "bridge", "awdl", "llw",
)

private val TUNNEL_IFACE_PREFIXES = listOf("tailscale", "utun", "tun")

private val HEX_64 = Regex("^[0-9a-f]{64}$")
private val TRAILING_INDEX = Regex("-\\d+$")
private val SOURCE_ERROR = Regex("^(?:source|snapshotted|no such file|cannot find)")
private val REACH_ERROR = Regex("dial|connect|timeout|unreachable|deadline", RegexOption.IGNORE_CASE)

/**
 * Strips Unicode control (Cc), format (Cf), line/paragraph separators (Zl/Zp),
 * and lone surrogate code points from untrusted remote strings so names cannot
 * disguise themselves with bidi overrides or control sequences.
 */
internal fun cleanUntrustedText(value: String): String = buildString(value.length) {
    var index = 0
    while (index < value.length) {
        val cp = Character.codePointAt(value, index)
        index += Character.charCount(cp)
        val category = Character.getType(cp)
        if (Character.isISOControl(cp) ||
            category == Character.FORMAT.toInt() ||
            category == Character.LINE_SEPARATOR.toInt() ||
            category == Character.PARAGRAPH_SEPARATOR.toInt() ||
            category == Character.SURROGATE.toInt()
        ) {
            continue
        }
        appendCodePoint(cp)
    }
}

internal fun isActiveSend(send: HomeSend): Boolean =
    send.state == "waiting" || send.state == "asking" || send.state == "sending" || send.state == "paused"

internal fun isStoppedSend(send: HomeSend): Boolean =
    send.state == "failed" || send.state == "declined" || send.state == "expired"

internal fun countLabel(n: Int, singular: String): String =
    if (n == 1) "1 $singular" else "$n ${singular}s"

internal fun firstInitial(name: String): String {
    val trimmed = cleanUntrustedText(name).trim()
    if (trimmed.isEmpty()) return "?"
    val cp = Character.codePointAt(trimmed, 0)
    return String(Character.toChars(cp)).uppercase(Locale.getDefault())
}

internal fun formatPairCode(code: String): String {
    val digits = code.filter { it.isDigit() }
    return if (digits.length == 6) "${digits.substring(0, 3)} ${digits.substring(3, 6)}" else digits
}

internal fun formatByteSize(bytes: Long): String {
    val safe = if (bytes < 0L) 0L else bytes
    val units = arrayOf("B", "KB", "MB", "GB", "TB")
    val step = if (safe < 1L) 0 else min(units.lastIndex, floor(log10(safe.toDouble()) / 3.0).toInt())
    val value = safe.toDouble() / 1000.0.pow(step.toDouble())
    val pattern = when {
        value >= 100.0 -> "0"
        value >= 10.0 -> "0.#"
        else -> "0.##"
    }
    val fmt = DecimalFormat(pattern)
    return "${fmt.format(value)} ${units[step]}"
}

internal fun formatRelativeTime(
    stamp: String,
    nowMillis: Long = System.currentTimeMillis(),
    zone: ZoneId = ZoneId.systemDefault(),
): String {
    val at = runCatching { Instant.parse(stamp) }.getOrNull() ?: return ""
    val minutes = (nowMillis - at.toEpochMilli()) / 60_000L
    if (minutes < 1L) return "now"
    if (minutes < 60L) return "$minutes min ago"
    val thenDate = at.atZone(zone).toLocalDate()
    val todayDate = Instant.ofEpochMilli(nowMillis).atZone(zone).toLocalDate()
    return if (thenDate == todayDate) {
        DateTimeFormatter.ofPattern("h:mm a", Locale.getDefault()).format(at.atZone(zone))
    } else {
        DateTimeFormatter.ofPattern("d MMM", Locale.getDefault()).format(at.atZone(zone))
    }
}

internal fun sendProblemText(send: HomeSend): String = when (send.state) {
    "declined" -> "Declined"
    "expired" -> "Took too long"
    else -> when {
        send.error == "no answer" -> "No answer"
        SOURCE_ERROR.containsMatchIn(send.error) -> "The file changed"
        REACH_ERROR.containsMatchIn(send.error) -> "Can’t reach it"
        else -> "Didn’t send"
    }
}

internal fun pairProblemText(reason: String): String = when (reason) {
    "not reachable" -> "Can’t reach it. Is MeDrop open there?"
    "a different device answered" -> "A different device answered"
    "busy, try again" -> "It’s busy. Try again in a moment"
    "needs a newer version" -> "Update MeDrop on that device first"
    else -> "Didn’t connect"
}

internal fun pairingStatusText(state: String, reason: String = ""): String = when (state) {
    "connecting" -> "Connecting"
    "compare" -> "Same code on both?"
    "waiting" -> "Now say yes on the other one"
    "done" -> "Connected"
    "declined" -> "Not connected"
    "failed" -> pairProblemText(reason)
    else -> ""
}

internal fun friendlyErrorText(raw: String): String = when {
    Regex("unsupported source|not a regular file|invalid filename|no regular files").containsMatchIn(raw) ->
        "Some of that can’t be sent"
    Regex("not a pairing code|invalid address").containsMatchIn(raw) ->
        "That code isn’t from MeDrop"
    raw.contains("receiving is off") ->
        "Turn on receiving first"
    raw.contains("finish the current request") ->
        "Finish the other request first"
    raw.contains("moved or deleted") ->
        "That file was moved or deleted"
    raw.contains("did not confirm this send") ->
        "Check before sending that again"
    else ->
        "That didn’t work. Try again"
}

internal fun deviceStatus(
    person: HomePerson,
    sending: List<HomeSend>,
    sentRecently: Boolean,
): DeviceStatus {
    val jobs = sending.filter { it.fingerprint == person.fingerprint }
    val active = jobs.filter(::isActiveSend)
    if (active.isNotEmpty()) {
        val total = active.sumOf { it.bytes }
        val done = active.sumOf { it.sent }
        val progress = if (total > 0L) min(done.toFloat() / total.toFloat(), 0.97f) else 0f
        return when {
            active.any { it.state == "sending" } ->
                DeviceStatus(
                    note = if (done > 0L) "${(progress * 100f).toInt()}%" else "Starting",
                    progress = progress,
                )
            active.any { it.state == "asking" } ->
                DeviceStatus(note = "Waiting for a yes", progress = progress)
            active.all { it.state == "paused" } ->
                DeviceStatus(note = "Paused", progress = progress)
            else ->
                DeviceStatus(
                    note = if (person.presence == "away") "Away, sends later" else "Waiting",
                    progress = progress,
                )
        }
    }
    if (sentRecently) return DeviceStatus(note = "Sent", progress = 1f)
    val latest = jobs.firstOrNull()
    if (latest != null && isStoppedSend(latest)) {
        return DeviceStatus(note = sendProblemText(latest), bad = true)
    }
    return if (person.presence == "away") DeviceStatus(note = "Away") else DeviceStatus()
}

internal fun groupReceivedTransfers(items: List<HomeReceived>): List<ReceivedGroup> {
    val groups = LinkedHashMap<String, MutableList<HomeReceived>>()
    for (item in items) {
        val key = if (item.kind == "file" && item.transferKey.isNotEmpty()) {
            item.transferKey.replace(TRAILING_INDEX, "")
        } else {
            item.path + item.received
        }
        groups.getOrPut(key) { mutableListOf() }.add(item)
    }
    return groups.entries.map { (key, list) -> ReceivedGroup(key, list) }
}

internal fun receivedTitle(item: HomeReceived): String = when (item.kind) {
    "url" -> "Link"
    "file" -> cleanUntrustedText(item.name).ifBlank { "File" }
    else -> "Text"
}

internal fun mergeNearbyDevices(
    engineNearby: List<HomeNearby>,
    nsdCandidates: List<HomeNearby>,
    selfAddresses: Set<String>,
    pairedAddresses: Set<String>,
): List<HomeNearby> {
    val seen = LinkedHashSet<String>()
    val result = mutableListOf<HomeNearby>()
    val excluded = selfAddresses + pairedAddresses
    for (candidate in engineNearby + nsdCandidates) {
        val address = candidate.address.trim()
        if (address.isEmpty() || address in excluded || !seen.add(address)) continue
        val label = cleanUntrustedText(candidate.name).trim().ifBlank { "Nearby device" }
        result.add(HomeNearby(name = label, address = address))
    }
    return result
}

internal fun parseEndpointPort(endpoint: String): Int? {
    val trimmed = endpoint.trim()
    val colon = trimmed.lastIndexOf(':')
    if (colon <= 0 || colon == trimmed.lastIndex) return null
    val port = trimmed.substring(colon + 1).toIntOrNull() ?: return null
    return port.takeIf { it in 1..65535 }
}

internal fun parseEndpointHost(endpoint: String): String {
    val trimmed = endpoint.trim()
    return if (trimmed.startsWith("[")) {
        trimmed.substringAfter('[').substringBefore(']')
    } else {
        trimmed.substringBeforeLast(':')
    }
}

internal fun isSafeHexId(id: String?): Boolean =
    id != null && HEX_64.matches(id)

internal fun incomingNotificationId(requestId: String): Int =
    3000 + (requestId.hashCode() and 0x0fffffff)

/**
 * Ensures sanitized filenames in one directory never collide or silently drop.
 * Duplicate names are numbered like "a_ (1)" or "photo_ (1).jpg".
 */
internal fun uniqueSanitizedFilename(target: String, used: Set<String>): String {
    if (target !in used) return target
    val dot = target.lastIndexOf('.')
    val hasExt = dot > 0 && dot < target.length - 1
    val stem = if (hasExt) target.substring(0, dot) else target
    val ext = if (hasExt) target.substring(dot) else ""
    var n = 1
    while (true) {
        val candidate = "$stem ($n)$ext"
        if (candidate !in used) return candidate
        n++
    }
}

internal fun extractDirectShareFingerprint(shortcutId: String?): String? {
    if (shortcutId == null || !shortcutId.startsWith(SHORTCUT_PEER_PREFIX)) return null
    val pin = shortcutId.removePrefix(SHORTCUT_PEER_PREFIX)
    return pin.takeIf { HEX_64.matches(it) }
}

/**
 * Android 17 (API level 37) introduces the runtime ACCESS_LOCAL_NETWORK permission
 * (in the NEARBY_DEVICES group) for apps targeting API 37+. Older versions do not
 * have this permission and must not prompt for it.
 */
internal fun needsLocalNetworkPermission(sdkInt: Int): Boolean = sdkInt >= ANDROID_17_SDK_INT

internal fun parseIpv4Octets(address: String): IntArray? {
    val parts = address.split('.')
    if (parts.size != 4) return null
    val octets = IntArray(4)
    for (i in 0..3) {
        val part = parts[i]
        if (part.isEmpty() || part.length > 3 || part.any { it !in '0'..'9' }) return null
        val v = part.toInt()
        if (v !in 0..255 || part != v.toString()) return null
        octets[i] = v
    }
    return octets
}

internal fun isPrivateLanIpv4(address: String): Boolean {
    val b = parseIpv4Octets(address) ?: return false
    return b[0] == 10 ||
        (b[0] == 172 && b[1] in 16..31) ||
        (b[0] == 192 && b[1] == 168)
}

internal fun isTailscaleIpv4(address: String): Boolean {
    val b = parseIpv4Octets(address) ?: return false
    return b[0] == 100 && b[1] in 64..127
}

internal fun isBlockedInterfaceName(name: String): Boolean {
    val lower = name.lowercase(Locale.ROOT)
    return BLOCKED_IFACE_PREFIXES.any { lower.startsWith(it) }
}

internal fun isTunnelInterfaceName(name: String): Boolean {
    val lower = name.lowercase(Locale.ROOT)
    return TUNNEL_IFACE_PREFIXES.any { lower.startsWith(it) }
}

internal fun isLikelyHotspotInterface(name: String): Boolean {
    val lower = name.lowercase(Locale.ROOT)
    return lower.startsWith("ap") ||
        lower.startsWith("softap") ||
        lower.startsWith("swlan") ||
        lower.startsWith("wlan") ||
        lower.startsWith("rndis") ||
        lower.startsWith("usb")
}

/**
 * Selects only Wi-Fi, Ethernet, hotspot and Tailscale VPN IPv4 addresses.
 * Mobile data, non-Tailscale VPNs, public addresses, loopback, link-local,
 * IPv6 and virtual bridges are strictly excluded.
 */
internal fun filterAndroidLocalNetworks(candidates: List<AndroidNetCandidate>): List<LocalNetEntry> {
    val seen = HashSet<String>()
    val out = mutableListOf<LocalNetEntry>()
    for (c in candidates) {
        if (out.size >= 64) break
        val iface = c.interfaceName.trim()
        val ip = c.address.trim()
        if (iface.isEmpty() || ip.isEmpty() || c.prefix !in 8..32 || isBlockedInterfaceName(iface)) continue
        if (c.isCellular && !c.isHotspot) continue

        val isTunnel = c.isVpn || isTunnelInterfaceName(iface)
        val entry = when {
            isTunnel && isTailscaleIpv4(ip) -> LocalNetEntry("mesh", iface, ip, c.prefix)
            !isTunnel && (c.isWifi || c.isEthernet || c.isHotspot) && isPrivateLanIpv4(ip) ->
                LocalNetEntry("lan", iface, ip, c.prefix)
            else -> null
        } ?: continue
        if (seen.add(entry.address)) out.add(entry)
    }
    return out
}
