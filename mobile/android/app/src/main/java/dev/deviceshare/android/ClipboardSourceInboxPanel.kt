package dev.deviceshare.android

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject
import java.time.Instant

private data class SourceSender(val name: String,val pin: String)
private data class SourceItem(val generation: String,val digest: String,val bytes: Long,val received: String,val expiry: String)
private data class SourceStatus(val review: bindings.SourceInboxReview,val enabled: Boolean,val peer: String,val pin: String,val item: SourceItem?)
private data class SourceAction(val kind: String,val status: SourceStatus,val sender: SourceSender? = null)
private data class SourceExcerpt(val text: String,val expires: String)

private fun sourceStatus(review: bindings.SourceInboxReview): SourceStatus {
    val v = JSONObject(review.metadata())
    require(v.getString("runtime") == "volatile_application_inbox")
    val item = v.optJSONObject("current")?.let {
        SourceItem(it.getString("generation"),it.getString("digest"),it.getLong("size"),it.getString("received"),it.getString("expires"))
    }
    return SourceStatus(review,v.getBoolean("enabled"),v.optString("peer"),v.optString("fingerprint"),item)
}

@Composable
internal fun ClipboardSourceInboxPanel(engine: bindings.Session?, active: Boolean, blocked: Boolean) {
    var open by remember(engine, active) { mutableStateOf(false) }
    var status by remember(engine, active) { mutableStateOf<SourceStatus?>(null) }
    var peers by remember(engine, active) { mutableStateOf<List<SourceSender>>(emptyList()) }
    var action by remember(engine, active) { mutableStateOf<SourceAction?>(null) }
    var excerpt by remember(engine, active) { mutableStateOf<SourceExcerpt?>(null) }
    var message by remember(engine, active) { mutableStateOf("") }
    var busy by remember(engine, active) { mutableStateOf(false) }
    val currentActive by rememberUpdatedState(active)
    val scope = rememberCoroutineScope()
    fun live() = currentActive && engine != null && TransferService.sessions.value === engine
    LaunchedEffect(excerpt) {
        excerpt?.let {
            val millis = (Instant.parse(it.expires).toEpochMilli() - Instant.now().toEpochMilli()).coerceIn(0L,61000L)
            delay(millis)
            excerpt = null
        }
    }
    fun run(block: suspend (bindings.Session) -> Unit) {
        val session = engine ?: return
        if (!live() || busy || blocked) return
        busy = true; message = ""; excerpt = null
        scope.launch {
            try { if (live()) block(session) }
            catch (e: CancellationException) { throw e }
            catch (_: Exception) {
                if (live()) { status = null; peers = emptyList(); message = "Action not confirmed. Reload before retrying." }
            } finally { if (live()) busy = false }
        }
    }
    TextButton(enabled = active && engine != null && !busy && !blocked, onClick = {
        open = !open
        if (!open) { status = null; peers = emptyList(); action = null; excerpt = null; message = "" }
    }) { Text(if (open) "Hide application-source inbox" else "Application-source inbox") }
    if (!open || !active || engine == null) return
    Text("Off until explicitly enabled for one trusted sender. Only explicitly designated application text may arrive while the engine is running, never ambient Android clipboard contents.", style = MaterialTheme.typography.bodySmall)
    Text("One volatile item, replaced by newer items and expiring within 60 seconds. Consent clears on engine restart; closing this panel alone does not pause it.", style = MaterialTheme.typography.bodySmall)
    TextButton(enabled = !busy && !blocked, onClick = {
        status = null; peers = emptyList(); action = null
        run { session ->
            val loaded = withContext(Dispatchers.IO) {
                check(TransferService.sessions.value === session)
                val value = sourceStatus(session.inspectSourceInbox())
                val senders = if (value.enabled) emptyList() else {
                    val a = JSONArray(session.listSourceInboxPeers())
                    require(a.length() <= 64)
                    List(a.length()) { index -> val p = a.getJSONObject(index); SourceSender(p.getString("name"),p.getString("fingerprint")) }
                }
                value to senders
            }
            if (live()) { status = loaded.first; peers = loaded.second }
        }
    }) { Text("Load source inbox status") }
    status?.let { value ->
        if (!value.enabled) {
            Text("Receive consent: off")
            for (peer in peers) TextButton(enabled = !busy && !blocked,onClick = { action = SourceAction("enable",value,peer) }) {
                Text("Review enable for ${reviewedDeviceLiteral(peer.name)}")
            }
        } else {
            Text("Receive consent: enabled for ${reviewedDeviceLiteral(value.peer)}")
            Text(value.pin,style = MaterialTheme.typography.bodySmall)
            TextButton(enabled = !busy && !blocked,onClick = { action = SourceAction("pause",value) }) { Text("Review pause and clear") }
            value.item?.let { item ->
                Text("Current text · ${item.bytes} bytes · expires ${item.expiry}")
                Row {
                    TextButton(enabled = !busy && !blocked,onClick = { action = SourceAction("read",value) }) { Text("Review literal preview") }
                    TextButton(enabled = !busy && !blocked,onClick = { action = SourceAction("clear",value) }) { Text("Review clear") }
                }
            } ?: Text("No current item.")
        }
    }
    action?.let { r ->
        val scroll = rememberScrollState()
        val item = r.status.item
        AlertDialog(onDismissRequest = { action = null }, title = { Text("Review source inbox ${r.kind}") },
            text = {
                Column(Modifier.heightIn(max = 340.dp).verticalScroll(scroll),verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Text("Sender: ${reviewedDeviceLiteral(r.sender?.name ?: r.status.peer)}")
                    Text("Fingerprint: ${r.sender?.pin ?: r.status.pin}")
                    if (r.kind == "enable") Text("Future explicitly designated application text from this exact sender may arrive without another prompt until paused or engine restart.")
                    if (r.kind == "pause") Text("Pause consent for this sender and clear the current volatile item.")
                    if (r.kind in setOf("read","clear") && item != null) {
                        Text("Generation: ${item.generation}")
                        Text("SHA-256: ${item.digest}")
                        Text("Bytes: ${item.bytes}")
                        Text("Received: ${item.received}")
                        Text("Expires: ${item.expiry}")
                        Text(if (r.kind == "read") "Reveal only this checked generation as a bounded literal preview." else "Clear only this exact generation. Not secure erasure.")
                    }
                    Text("No OS clipboard reads or writes. Nothing is persisted or added to history.")
                }
            }, confirmButton = {
                TextButton(enabled = !busy && !blocked && scroll.maxValue != Int.MAX_VALUE && scroll.value == scroll.maxValue,onClick = {
                    action = null
                    run { session ->
                        when(r.kind) {
                            "enable" -> {
                                val sender = requireNotNull(r.sender)
                                val next = withContext(Dispatchers.IO) { check(TransferService.sessions.value === session); sourceStatus(session.enableSourceInbox(sender.name,sender.pin)) }
                                if (live()) { status = next; peers = emptyList(); message = "Consent enabled for the exact sender." }
                            }
                            "pause" -> {
                                val next = withContext(Dispatchers.IO) { check(TransferService.sessions.value === session); sourceStatus(session.pauseSourceInbox(r.status.review,r.status.peer,r.status.pin)) }
                                if (live()) { status = next; peers = emptyList(); message = "Consent paused and volatile item cleared." }
                            }
                            "clear" -> {
                                val exact = requireNotNull(item)
                                val next = withContext(Dispatchers.IO) { check(TransferService.sessions.value === session); sourceStatus(session.clearSourceInbox(r.status.review,exact.generation,exact.digest)) }
                                if (live()) { status = next; message = "Checked volatile item cleared." }
                            }
                            "read" -> {
                                val exact = requireNotNull(item)
                                val text = withContext(Dispatchers.IO) { check(TransferService.sessions.value === session); session.readSourceInboxPreview(r.status.review,exact.generation,exact.digest) }
                                if (live()) {
                                    status = null
                                    if (Instant.now().isBefore(Instant.parse(exact.expiry))) excerpt = SourceExcerpt(reviewedDeviceLiteral(text),exact.expiry)
                                    message = "Checked literal excerpt read. Reload for current status. No clipboard write."
                                }
                            }
                        }
                    }
                }) { Text("Confirm ${r.kind}") }
            }, dismissButton = { TextButton(onClick = { action = null }) { Text("Cancel") } })
    }
    excerpt?.let {
        Text("Bounded escaped preview (up to 2048 characters)",style = MaterialTheme.typography.bodySmall)
        Text(it.text)
        TextButton(onClick = { excerpt = null }) { Text("Hide preview") }
    }
    if (message.isNotBlank()) Text(message,style = MaterialTheme.typography.bodySmall)
}
