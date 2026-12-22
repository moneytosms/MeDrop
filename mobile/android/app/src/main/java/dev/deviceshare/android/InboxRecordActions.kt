package dev.deviceshare.android

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONObject

private val inboxKeyPattern = Regex("[a-f0-9]{64}-[a-f0-9]{64}-(0|[1-9][0-9]{0,3})")
private val inboxDigestPattern = Regex("[a-f0-9]{64}")
private data class ReviewedInboxRecord(
    val key: String, val digest: String, val name: String, val sender: String,
    val kind: String, val bytes: Long, val managed: Boolean
) {
    val canForward: Boolean get() = managed && when (kind) {
        "file" -> bytes in 0L..(512L * 1024L * 1024L)
        "text", "url", "clipboard" -> bytes in 0L..(1024L * 1024L)
        else -> false
    }
}
private data class ForwardInboxTarget(val name: String, val pin: String)
private data class InboxRecordReview(val record: ReviewedInboxRecord, val target: ForwardInboxTarget?)

private fun reviewedInboxRecord(item: JSONObject): ReviewedInboxRecord? {
    val key = item.optString("transfer_key")
    val digest = item.optString("digest")
    val size = item.optLong("size", -1L)
    if (!inboxKeyPattern.matches(key) || !inboxDigestPattern.matches(digest) || size < 0) return null
    // Only a UX eligibility hint. The daemon resolves and verifies the held
    // managed receipt, never a client-provided path.
    return ReviewedInboxRecord(key, digest, item.optString("name"), item.optString("sender"),
        item.optString("kind"), size, item.optString("path").startsWith("inbox/"))
}

private fun forwardInboxTargets(peers: List<JSONObject>): List<ForwardInboxTarget> {
    val parsed = peers.mapNotNull { p ->
        val name = p.optString("name")
        val pin = p.optString("fingerprint")
        if (name.isEmpty() || name.toByteArray(Charsets.UTF_8).size > 100 ||
            name.any { it.isISOControl() } || !inboxDigestPattern.matches(pin)) null
        else ForwardInboxTarget(name, pin)
    }
    val names = parsed.groupingBy { it.name }.eachCount()
    val pins = parsed.groupingBy { it.pin }.eachCount()
    return parsed.filter { names[it.name] == 1 && pins[it.pin] == 1 }
}

private fun inboxReviewText(r: InboxRecordReview): String {
    val n = r.record
    val details = "Name: ${reviewedDeviceLiteral(n.name)}\nSender: ${reviewedDeviceLiteral(n.sender)}\nKind: ${reviewedDeviceLiteral(n.kind)}\n" +
        "Bytes: ${n.bytes}\nTransfer key: ${n.key}\nSHA-256: ${n.digest}\n"
    return if (r.target == null) details +
        "Archives only this inbox record; it can be restored to Inbox. Saved content and the original completed-transfer receipt remain. No file is deleted."
    else details + "Forward to: ${reviewedDeviceLiteral(r.target.name)}\nDestination fingerprint: ${r.target.pin}\n" +
        "Creates a new verified snapshot from this exact managed inbox record. Queues a new transfer; delivery is not confirmed. " +
        "No files are opened, executed, or deleted."
}

@Composable
internal fun InboxRecordActions(
    item: JSONObject,
    trustedPeers: List<JSONObject>,
    engine: bindings.Session?,
    active: Boolean,
    blocked: Boolean,
    onDismissed: (String, String) -> Unit,
    onForwarded: (String) -> Unit
) {
    val record = reviewedInboxRecord(item) ?: return
    val targets = forwardInboxTargets(trustedPeers)
    var chooser by remember(engine, active, record) { mutableStateOf<List<ForwardInboxTarget>?>(null) }
    var query by remember(engine, active, record) { mutableStateOf("") }
    var review by remember(engine, active, record) { mutableStateOf<InboxRecordReview?>(null) }
    var busy by remember(engine, active, record) { mutableStateOf(false) }
    var message by remember(engine, active, record) { mutableStateOf("") }
    val currentActive by rememberUpdatedState(active)
    val currentTargets by rememberUpdatedState(targets)
    val currentDismissed by rememberUpdatedState(onDismissed)
    val currentForwarded by rememberUpdatedState(onForwarded)
    val scope = rememberCoroutineScope()
    fun live() = currentActive && engine != null && TransferService.sessions.value === engine
    fun submit(r: InboxRecordReview) {
        val session = engine ?: return
        if (!live() || blocked || busy || r.record != record ||
            (r.target != null && (!record.canForward || r.target !in currentTargets))) {
            review = null
            message = "Record or destination changed. Refresh and review again."
            return
        }
        busy = true
        review = null
        message = ""
        scope.launch {
            try {
                if (!live()) return@launch
                if (r.target == null) {
                    val confirmed = withContext(Dispatchers.IO) {
                        check(TransferService.sessions.value === session)
                        session.dismissInbox(r.record.key, r.record.digest)
                    }
                    check(confirmed)
                    if (live()) currentDismissed(r.record.key, r.record.digest)
                } else {
                    val id = withContext(Dispatchers.IO) {
                        check(TransferService.sessions.value === session)
                        session.forwardInbox(r.record.key, r.record.digest, r.target.name, r.target.pin)
                    }
                    check(inboxDigestPattern.matches(id))
                    if (live()) currentForwarded(id)
                }
            } catch (e: CancellationException) { throw e }
            catch (_: Exception) {
                if (live()) message = "Inbox action not confirmed. Refresh Inbox and Transfers before retrying."
            } finally {
                if (live()) busy = false
            }
        }
    }
    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        TextButton(enabled = active && engine != null && !blocked && !busy, onClick = {
            if (live()) review = InboxRecordReview(record, null)
        }) { Text("Archive record") }
        TextButton(enabled = active && engine != null && !blocked && !busy && record.canForward && targets.isNotEmpty(), onClick = {
            if (live()) { query = ""; chooser = targets }
        }) { Text("Forward…") }
    }
    if (!record.canForward) Text("Forward requires a verified managed inbox item within the snapshot size limit.",
        style = MaterialTheme.typography.bodySmall)
    if (message.isNotBlank()) Text(message, style = MaterialTheme.typography.bodySmall)
    if (busy) Text("Submitting inbox action once…", style = MaterialTheme.typography.bodySmall)
    chooser?.let { choices ->
        val filtered = choices.filter { it.name.contains(query, ignoreCase = true) || it.pin.contains(query, ignoreCase = true) }
        AlertDialog(onDismissRequest = { chooser = null }, title = { Text("Choose an exact paired destination") },
            text = {
                Column(Modifier.heightIn(max = 420.dp).verticalScroll(rememberScrollState())) {
                    OutlinedTextField(value = query, onValueChange = { query = it.take(100) }, label = { Text("Filter devices") }, singleLine = true)
                    if (filtered.isEmpty()) Text("No matching paired devices.")
                    for (p in filtered.take(64)) TextButton(enabled = !blocked && !busy && p in currentTargets, onClick = {
                        if (live() && p in currentTargets) {
                            chooser = null
                            review = InboxRecordReview(record, p)
                        }
                    }) { Text("${reviewedDeviceLiteral(p.name)} · ${p.pin.take(12)}…") }
                    if (filtered.size > 64) Text("Filter further to select other paired devices.")
                }
            }, confirmButton = { TextButton(onClick = { chooser = null }) { Text("Cancel") } })
    }
    review?.let { r ->
        val scroll = rememberScrollState()
        val reviewed = scroll.maxValue != Int.MAX_VALUE && scroll.value >= scroll.maxValue
        AlertDialog(onDismissRequest = { review = null },
            title = { Text(if (r.target == null) "Review exact archive" else "Review exact forward") },
            text = { Column(Modifier.heightIn(max = 420.dp).verticalScroll(scroll)) { Text(inboxReviewText(r)) } },
            confirmButton = {
                TextButton(enabled = reviewed && active && !blocked && !busy && (r.target == null || r.target in currentTargets),
                    onClick = { submit(r) }) {
                    Text(if (r.target == null) "Archive exact record" else "Queue verified forward")
                }
            }, dismissButton = { TextButton(onClick = { review = null }) { Text("Cancel") } })
    }
}
