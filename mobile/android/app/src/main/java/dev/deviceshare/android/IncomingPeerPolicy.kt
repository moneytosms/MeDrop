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

private data class IncomingPeerPolicyRow(val peer: String, val fingerprint: String, val mode: String, val review: Boolean)
private data class IncomingPolicyReview(val revision: String, val defaultReview: Boolean, val row: IncomingPeerPolicyRow, val desired: String) {
    val effectiveReview: Boolean get() = when (desired) { "manual" -> true; "automatic" -> false; else -> defaultReview }
}
private data class IncomingPolicyRows(val revision: String, val defaultReview: Boolean, val rows: List<IncomingPeerPolicyRow>)

private fun readPeerPolicyRows(raw: String): IncomingPolicyRows {
    val obj = JSONObject(raw)
    val peers = obj.getJSONArray("peers")
    require(peers.length() <= 1024)
    return IncomingPolicyRows(obj.getString("revision"), obj.getBoolean("default_require_approval"),
        List(peers.length()) { i ->
            val p = peers.getJSONObject(i)
            IncomingPeerPolicyRow(p.getString("peer"), p.getString("fingerprint"), p.getString("mode"), p.getBoolean("require_approval"))
        })
}

@Composable
internal fun IncomingPeerPolicyPanel(engine: bindings.Session, active: Boolean, blocked: Boolean, onChanged: () -> Unit) {
    var open by remember(engine, active) { mutableStateOf(false) }
    var view by remember(engine, active) { mutableStateOf<IncomingPolicyRows?>(null) }
    var draft by remember(engine, active) { mutableStateOf<IncomingPolicyReview?>(null) }
    var page by remember(engine, active) { mutableStateOf(0) }
    var busy by remember(engine, active) { mutableStateOf(false) }
    var message by remember(engine, active) { mutableStateOf("") }
    val currentActive by rememberUpdatedState(active)
    val onPolicyChanged by rememberUpdatedState(onChanged)
    val scope = rememberCoroutineScope()
    fun live() = currentActive && TransferService.sessions.value === engine
    fun run(action: suspend () -> Unit) {
        if (!live() || busy || blocked) return
        busy = true
        message = ""
        scope.launch {
            try {
                if (!live()) return@launch
                action()
            } catch (e: CancellationException) { throw e }
            catch (_: Exception) {
                if (live()) { view = null; message = "Peer policy not confirmed. Reload before retrying." }
            } finally {
                if (live()) busy = false
            }
        }
    }
    TextButton(enabled = active && !blocked && !busy, onClick = {
        open = !open
        if (!open) { view = null; draft = null; page = 0; message = "" }
    }) { Text(if (open) "Hide per-device receiving policies" else "Per-device receiving policies") }
    if (!open || !active) return
    Text("Inherit uses the default. Manual reviews every native item. Automatic accepts permitted native transfers from this exact trusted device.",
        style = MaterialTheme.typography.bodySmall)
    TextButton(enabled = !blocked && !busy, onClick = {
        view = null; page = 0
        run {
            val next = withContext(Dispatchers.IO) {
                check(TransferService.sessions.value === engine)
                readPeerPolicyRows(engine.incomingPeerPolicies())
            }
            if (live()) view = next
        }
    }) { Text("Load paired device policies") }
    if (message.isNotBlank()) Text(message, style = MaterialTheme.typography.bodySmall)
    view?.let { current ->
        Text("Default requires approval: ${current.defaultReview}")
        if (current.rows.isEmpty()) Text("No paired devices.")
        if (current.rows.size > 20) {
            Text("Page ${page + 1} / ${(current.rows.size + 19) / 20}")
            Row {
                TextButton(enabled = !busy && page > 0, onClick = { page-- }) { Text("Previous") }
                TextButton(enabled = !busy && (page + 1) * 20 < current.rows.size, onClick = { page++ }) { Text("Next") }
            }
        }
        for (p in current.rows.drop(page * 20).take(20)) {
            Text(incomingLiteral(p.peer))
            Text("${p.mode} · requires review: ${p.review}", style = MaterialTheme.typography.bodySmall)
            for ((mode, label) in listOf("inherit" to "Inherit default", "manual" to "Require review", "automatic" to "Allow automatic receiving")) {
                TextButton(enabled = !busy && !blocked && mode != p.mode, onClick = {
                    if (live()) draft = IncomingPolicyReview(current.revision, current.defaultReview, p, mode)
                }) { Text(label) }
            }
        }
    }
    draft?.let { r ->
        val scroll = rememberScrollState()
        val reviewed = scroll.maxValue != Int.MAX_VALUE && scroll.value >= scroll.maxValue
        AlertDialog(onDismissRequest = { draft = null }, title = { Text("Review exact device policy") },
            text = {
                Column(Modifier.heightIn(max = 420.dp).verticalScroll(scroll)) {
                    Text("Peer: ${incomingLiteral(r.row.peer)}\nFingerprint: ${r.row.fingerprint}\n" +
                        "Current override: ${r.row.mode} (require approval: ${r.row.review})\n" +
                        "New override: ${r.desired} (require approval: ${r.effectiveReview})\n" +
                        "Default requires approval: ${r.defaultReview}\n" +
                        "Existing incoming approval notices and leases will be invalidated.\n" +
                        "If effective approval is off, permitted native transfers from this exact peer can arrive automatically, including queued items. Other trust and separate sync/browser/clipboard-offer permissions are unchanged.")
                }
            }, confirmButton = { TextButton(enabled = reviewed && !busy && !blocked, onClick = {
                draft = null
                run {
                    val confirmed = withContext(Dispatchers.IO) {
                        check(TransferService.sessions.value === engine)
                        engine.setIncomingPeerPolicy(r.row.peer, r.row.fingerprint, r.revision, r.row.mode, r.desired)
                    }
                    check(confirmed == r.desired)
                    if (live()) { view = null; message = "Exact peer policy saved. Reload policies."; onPolicyChanged() }
                }
            }) { Text("Save exact policy") } },
            dismissButton = { TextButton(onClick = { draft = null }) { Text("Cancel") } })
    }
}
