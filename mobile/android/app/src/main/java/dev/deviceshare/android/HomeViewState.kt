package dev.deviceshare.android

import java.text.DecimalFormat
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.util.Locale
import kotlin.math.ceil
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
    val picture: String = "",
    val pictureShared: Boolean = true,
    val kind: String = "",
    val setup: Boolean = false,
)

internal data class HomeListening(
    val asked: Boolean = false,
    val on: Boolean = false,
    val reachable: Boolean = false,
    val fixed: Boolean = false,
)

internal enum class DeviceForm { Phone, Tablet, Computer, Desktop, Server, Nas, Pi }

/** Boxes without a screen of their own, drawn with the picture on the front. */
internal fun DeviceForm.isBox(): Boolean = this >= DeviceForm.Desktop

/** Width over height as drawn on the desk. */
internal fun DeviceForm.widthRatio(): Float = when (this) {
    DeviceForm.Phone -> 0.46f
    DeviceForm.Tablet -> 0.72f
    DeviceForm.Computer -> 1.45f
    DeviceForm.Desktop -> 1.1f
    DeviceForm.Server -> 0.56f
    DeviceForm.Nas -> 0.8f
    DeviceForm.Pi -> 0.9f
}

internal data class HomeRemote(
    val on: Boolean = false,
    val state: String = "off", // off, connecting, ready, blocked
)

internal data class HomeGuest(
    val url: String = "",
    val expires: String = "",
    val files: List<String> = emptyList(),
    val visited: Boolean = false,
    val network: String = "",
    val networks: List<String> = emptyList(),
    val phones: List<HomeGuestPhone> = emptyList(),
)

/** One browser on the page, and the download it last asked for. */
internal data class HomeGuestPhone(
    val name: String = "",
    val file: String = "",
    val percent: Int = 0,
    val sent: Int = 0, // different files it has in full
) {
    val line: String
        get() = when {
            file.isEmpty() -> "$name opened the page"
            percent >= 100 -> "Sent $file to $name"
            else -> "$name is getting $file · $percent%"
        }
}

internal data class HomeSharedClipboard(
    val on: Boolean = false,
    val lastFrom: String = "",
    val lastAt: String = "",
    val lastKind: String = "",
)

internal data class BlockedDevice(
    val fingerprint: String,
    val name: String = "",
    val revision: String = "",
)

internal data class HomePerson(
    val name: String,
    val label: String = "",
    val device: String = "",
    val os: String = "",
    val picture: String = "",
    val fingerprint: String,
    val mine: Boolean = false,
    val presence: String = "unknown", // ready, away, unknown
    val via: String = "", // lan, mesh, internet
) {
    val displayLabel: String
        get() = cleanUntrustedText(label.ifBlank { name }).ifBlank { "Device" }

    val form: DeviceForm
        get() = resolveDeviceForm(device, os)
}

internal data class HomeNearby(
    val name: String,
    val address: String,
    val os: String = "",
    val device: String = "",
    val app: String = "", // "localsend" or empty
    val id: String = "",
) {
    val isLocalSend: Boolean
        get() = app.equals("localsend", ignoreCase = true) && id.isNotEmpty()
}

internal data class HomeTailnet(
    val name: String,
    val device: String = "",
    val os: String = "",
    val online: Boolean = false,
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
    val fingerprint: String = "",
) {
    val live get() = state == "connecting" || state == "compare" || state == "waiting"
}

/**
 * A phone that was just touched. Both phones got the other's identity in that
 * touch, so a pairing under [pin] needs no digits. Any other one still does.
 */
internal data class TapMeet(
    val pin: String,
    val name: String,
    val at: Long,
    val yes: Boolean = false, // the person here tapped Connect
    val no: Boolean = false, // or Not now
    val mine: Boolean = false,
    val quiet: Boolean = false, // added here already, so there is nothing to ask
    val done: Boolean = false,
    val problem: String = "",
    val oldPairing: String = "", // left over from before this touch
) {
    fun pairing(now: HomePairing?): HomePairing? =
        now?.takeIf { pin.isNotEmpty() && it.fingerprint == pin && it.id != oldPairing }
}

internal const val TAP_MEET_MS = 45_000L

internal fun tapMeetStatus(meet: TapMeet, pairing: HomePairing?): String = when {
    meet.problem.isNotEmpty() -> meet.problem
    meet.done -> "Connected"
    !meet.yes -> ""
    meet.pairing(pairing)?.state == "waiting" -> "Waiting for them to tap Connect"
    else -> "Connecting"
}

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
    val etaSeconds: Double? = null,
)

internal data class HomeReceived(
    val transferKey: String,
    val name: String,
    val path: String,
    val kind: String, // file, text, url, clipboard
    val size: Long,
    val sender: String,
    val received: String,
    val digest: String = "",
    val savedUri: String = "",
    val saveError: String = "",
) {
    val rowKey: String
        get() = if (transferKey.isNotEmpty() && digest.isNotEmpty()) "$transferKey|$digest"
        else if (transferKey.isNotEmpty()) transferKey
        else "$path|$received"
}

internal data class HomeView(
    val revision: String = "",
    val self: HomeSelf = HomeSelf(),
    val listening: HomeListening = HomeListening(),
    val people: List<HomePerson> = emptyList(),
    val nearby: List<HomeNearby> = emptyList(),
    val tailnet: List<HomeTailnet> = emptyList(),
    val pairing: HomePairing? = null,
    val incoming: List<HomeAsk> = emptyList(),
    val sending: List<HomeSend> = emptyList(),
    val received: List<HomeReceived> = emptyList(),
    val folder: String = "",
    val visibility: String = "everyone", // everyone, mine, off
    val remote: HomeRemote = HomeRemote(),
    val guest: HomeGuest? = null,
)

internal data class DeviceStatus(
    val note: String = "",
    val live: Boolean = false,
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
    val index: Int = 0,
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
    val index: Int = 0,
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

internal fun resolveDeviceForm(device: String, os: String): DeviceForm {
    return when (device.lowercase(Locale.ROOT).trim()) {
        "tablet" -> DeviceForm.Tablet
        "phone" -> DeviceForm.Phone
        "computer", "laptop" -> DeviceForm.Computer
        "desktop" -> DeviceForm.Desktop
        "server" -> DeviceForm.Server
        "nas" -> DeviceForm.Nas
        "pi" -> DeviceForm.Pi
        else -> when (os.lowercase(Locale.ROOT).trim()) {
            "android", "ios" -> DeviceForm.Phone
            else -> DeviceForm.Computer
        }
    }
}

internal fun isTabletDevice(smallestScreenWidthDp: Int, hasHingeSensor: Boolean): Boolean =
    smallestScreenWidthDp >= 600 && !hasHingeSensor

internal fun resolveDefaultDeviceName(settingsDeviceName: String?, buildModel: String?): String {
    for (candidate in listOf(settingsDeviceName, buildModel)) {
        val cleaned = cleanUntrustedText(candidate.orEmpty()).trim()
        if (cleaned.isNotEmpty()) {
            val capped = capUtf8Bytes(cleaned, 63).trim()
            if (capped.isNotEmpty()) return capped
        }
    }
    return "Android"
}

private fun capUtf8Bytes(text: String, maxBytes: Int): String {
    val out = StringBuilder()
    var bytes = 0
    var i = 0
    while (i < text.length) {
        val cp = Character.codePointAt(text, i)
        val charCount = Character.charCount(cp)
        val cpBytes = String(Character.toChars(cp)).toByteArray(Charsets.UTF_8).size
        if (bytes + cpBytes > maxBytes) break
        out.appendCodePoint(cp)
        bytes += cpBytes
        i += charCount
    }
    return out.toString()
}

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

internal fun formatEta(seconds: Double): String {
    val rounded = ceil(seconds).toInt().coerceAtLeast(1)
    return when {
        rounded < 60 -> "$rounded s left"
        rounded < 3600 -> "${(rounded + 59) / 60} min left"
        else -> "${(rounded + 3599) / 3600} hr left"
    }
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
    val yesterdayDate = todayDate.minusDays(1)
    return when (thenDate) {
        todayDate -> DateTimeFormatter.ofPattern("H:mm", Locale.getDefault()).format(at.atZone(zone))
        yesterdayDate -> "yesterday"
        else -> DateTimeFormatter.ofPattern("d MMM", Locale.getDefault()).format(at.atZone(zone))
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
    "not reachable" -> "Can’t reach it. Use the same Wi-Fi, or Tailscale on both"
    "a different device answered" -> "A different device answered"
    "busy, try again" -> "It’s busy. Try again in a moment"
    "not open to new devices" -> "Open Add a device on it, then try again"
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

internal fun resolveVisibility(raw: String, listening: HomeListening): String = when (raw.lowercase(Locale.ROOT).trim()) {
    "everyone", "mine", "off" -> raw.lowercase(Locale.ROOT).trim()
    else -> if (listening.on || listening.fixed) "everyone" else "off"
}

internal fun visibilityLabel(mode: String): String = when (mode) {
    "everyone" -> "Everyone nearby"
    "mine" -> "My devices"
    "off" -> "Off"
    else -> "Everyone nearby"
}

internal fun visibilityDescription(mode: String): String = when (mode) {
    "everyone" -> "People nearby see this device. You accept each time."
    "mine" -> "Only devices you added can see it."
    "off" -> "Nothing can arrive."
    else -> ""
}

internal fun remoteStateLabel(remote: HomeRemote): String = when {
    !remote.on -> ""
    remote.state == "ready" -> "Ready"
    remote.state == "connecting" -> "Connecting"
    remote.state == "blocked" -> "This network does not allow it"
    else -> "Connecting"
}

internal fun conflictPolicyLabel(policy: String): String = when (policy) {
    "overwrite" -> "Replace"
    "reject" -> "Skip"
    else -> "Keep both"
}

internal fun viaLabel(via: String): String = when (via.lowercase(Locale.ROOT).trim()) {
    "lan" -> "Nearby"
    "mesh" -> "Private network"
    "internet" -> "Over the internet"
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
    raw.contains("status 404") ->
        "Update MeDrop to use this"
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
            active.any { it.state == "sending" } -> {
                val eta = active.mapNotNull { it.etaSeconds }.filter { it.isFinite() && it > 0.0 && it <= 86400.0 }.maxOrNull()
                val note = when {
                    eta != null -> "Sending, ${formatEta(eta)}"
                    done > 0L -> "Sending, ${(progress * 100f).toInt()}%"
                    else -> "Sending"
                }
                DeviceStatus(note = note, live = true, progress = progress)
            }
            active.any { it.state == "asking" } ->
                DeviceStatus(note = "Waiting for a yes", progress = progress)
            active.all { it.state == "paused" } ->
                DeviceStatus(note = "Paused", progress = progress)
            else ->
                DeviceStatus(
                    note = if (person.presence == "away") "Away, sends when back" else "Waiting",
                    progress = progress,
                )
        }
    }
    if (sentRecently) return DeviceStatus(note = "Sent", progress = 1f)
    val latest = jobs.firstOrNull()
    if (latest != null && isStoppedSend(latest)) {
        return DeviceStatus(note = sendProblemText(latest), bad = true)
    }
    return when (person.presence) {
        "ready" -> DeviceStatus(note = "Ready", live = true)
        "away" -> DeviceStatus(note = "Away, sends when back")
        else -> DeviceStatus()
    }
}

internal enum class SavedExistence { EXISTS, GONE, UNKNOWN }

/**
 * Decision table for checking a SAF document URI.
 * If the document itself answered with a row, it EXISTS.
 * Otherwise, if the parent tree root is still accessible, the file is definitely GONE.
 * If the tree root is inaccessible (card ejected, permission lost, provider missing), keep UNKNOWN.
 */
internal fun resolveDocumentExistence(
    documentHasRow: Boolean,
    treeRootAccessible: Boolean?,
): SavedExistence = when {
    documentHasRow -> SavedExistence.EXISTS
    treeRootAccessible == true -> SavedExistence.GONE
    else -> SavedExistence.UNKNOWN
}

/**
 * Drops saved file rows only when [check] reports a definite GONE result.
 * Security errors, missing providers, or unmounted storage (UNKNOWN) keep rows.
 */
internal fun pruneMissingSavedItems(
    items: List<HomeReceived>,
    check: (HomeReceived) -> SavedExistence,
): Pair<List<HomeReceived>, Boolean> {
    var removed = false
    val kept = items.filter { item ->
        if (item.kind != "file" || item.savedUri.isEmpty()) {
            true
        } else if (check(item) == SavedExistence.GONE) {
            removed = true
            false
        } else {
            true
        }
    }
    return kept to removed
}

internal fun mergeReceivedItems(
    engineItems: List<HomeReceived>,
    savedItems: List<HomeReceived>,
    hiddenKeys: Set<String>,
): List<HomeReceived> {
    val byKey = LinkedHashMap<String, HomeReceived>()
    for (item in savedItems) {
        if (item.rowKey in hiddenKeys) continue
        byKey[item.rowKey] = item
    }
    for (item in engineItems) {
        if (item.rowKey in hiddenKeys) continue
        val existing = byKey[item.rowKey]
        if (existing != null && existing.savedUri.isNotEmpty()) {
            byKey[item.rowKey] = existing
        } else {
            byKey[item.rowKey] = item
        }
    }
    val seenFiles = HashSet<String>()
    return byKey.values.sortedByDescending { it.received }.filter { item ->
        if (item.kind != "file") return@filter true
        val loc = when {
            item.savedUri.isNotEmpty() -> "uri:${item.savedUri}"
            item.path.isNotEmpty() -> "path:${item.path}"
            else -> return@filter true
        }
        seenFiles.add(loc)
    }
}

internal fun groupReceivedTransfers(items: List<HomeReceived>): List<ReceivedGroup> {
    val groups = LinkedHashMap<String, MutableList<HomeReceived>>()
    for (item in items) {
        val key = if (item.kind == "file" && item.transferKey.isNotEmpty()) {
            item.transferKey.replace(TRAILING_INDEX, "")
        } else {
            item.rowKey
        }
        groups.getOrPut(key) { mutableListOf() }.add(item)
    }
    return groups.entries.map { (key, list) -> ReceivedGroup(key, list) }
}

/** The first line of received text that says something, safe to show in one row. */
internal fun firstLineOf(text: String): String =
    text.lineSequence().map { cleanUntrustedText(it.take(400)).trim() }.firstOrNull { it.isNotEmpty() }.orEmpty().take(200)

internal fun receivedTitle(item: HomeReceived): String = when (item.kind) {
    "url" -> cleanUntrustedText(item.name).ifBlank { "Link" }
    "file" -> cleanUntrustedText(item.name).ifBlank { "File" }
    else -> cleanUntrustedText(item.name).ifBlank { "Text" }
}

internal fun isMediaFilename(name: String): Boolean {
    val ext = name.substringAfterLast('.', "").lowercase(Locale.ROOT)
    return ext in IMAGE_EXTS || ext in VIDEO_EXTS
}

internal fun isImageFilename(name: String): Boolean =
    name.substringAfterLast('.', "").lowercase(Locale.ROOT) in IMAGE_EXTS

internal fun isVideoFilename(name: String): Boolean =
    name.substringAfterLast('.', "").lowercase(Locale.ROOT) in VIDEO_EXTS

private val IMAGE_EXTS = setOf("jpg", "jpeg", "png", "webp", "gif", "heic", "heif", "bmp")
private val VIDEO_EXTS = setOf("mp4", "mov", "mkv", "webm", "m4v", "3gp")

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
        val label = cleanUntrustedText(candidate.name).trim().ifBlank { "Nearby device" }
        if (candidate.isLocalSend) {
            val key = "localsend:${candidate.id}"
            if (!seen.add(key)) continue
            result.add(candidate.copy(name = label))
            continue
        }
        val address = candidate.address.trim()
        if (address.isEmpty() || address in excluded || !seen.add(address)) continue
        result.add(
            HomeNearby(
                name = label,
                address = address,
                os = candidate.os,
                device = candidate.device,
                app = candidate.app,
                id = candidate.id,
            ),
        )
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

internal fun receivedNotificationId(rowKey: String): Int =
    10_000 + (rowKey.hashCode() and 0x0fffffff)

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
        lower.startsWith("p2p") || // a direct link between two phones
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
        val isTunnel = c.isVpn || isTunnelInterfaceName(iface)
        // A VPN over mobile data is marked cellular too. Tailscale must survive that.
        if (c.isCellular && !c.isHotspot && !isTunnel) continue

        val safeIndex = if (c.index > 0) c.index else 0
        val entry = when {
            isTunnel && isTailscaleIpv4(ip) -> LocalNetEntry("mesh", iface, ip, c.prefix, safeIndex)
            !isTunnel && (c.isWifi || c.isEthernet || c.isHotspot) && isPrivateLanIpv4(ip) ->
                LocalNetEntry("lan", iface, ip, c.prefix, safeIndex)
            else -> null
        } ?: continue
        if (seen.add(entry.address)) out.add(entry)
    }
    return out
}
