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
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONArray

private data class ArchivedReceipt(val key: String, val digest: String, val name: String, val sender: String, val kind: String, val size: Long, val received: String)

@Composable
internal fun InboxArchivePanel(engine: bindings.Session?, active: Boolean, blocked: Boolean, onRestored: () -> Unit) {
    var open by remember(engine, active) { mutableStateOf(false) }
    var rows by remember(engine, active) { mutableStateOf<List<ArchivedReceipt>>(emptyList()) }
    var page by remember(engine, active) { mutableIntStateOf(0) }
    var review by remember(engine, active) { mutableStateOf<ArchivedReceipt?>(null) }
    var message by remember(engine, active) { mutableStateOf("") }
    var busy by remember(engine, active) { mutableStateOf(false) }
    val currentActive by rememberUpdatedState(active)
    val currentRestored by rememberUpdatedState(onRestored)
    val scope = rememberCoroutineScope()
    fun live() = currentActive && engine != null && TransferService.sessions.value === engine
    fun run(action: suspend (bindings.Session) -> Unit) {
        val session = engine ?: return
        if (!live() || busy || blocked) return
        busy = true; message = ""
        scope.launch {
            try { if (live()) action(session) }
            catch (e: CancellationException) { throw e }
            catch (_: Exception) {
                if (live()) { rows = emptyList(); page = 0; message = "Archive action not confirmed. Reload before retrying." }
            } finally { if (live()) busy = false }
        }
    }
    TextButton(enabled = active && engine != null && !busy && !blocked, onClick = {
        open = !open
        if (!open) { rows = emptyList(); page = 0; review = null; message = "" }
    }) { Text(if (open) "Hide archived receipts" else "Archived inbox records") }
    if (!open || !active || engine == null) return
    Text("Archived records are hidden from Inbox. Restoring only changes receipt visibility, not saved files or transfer history.", style = MaterialTheme.typography.bodySmall)
    TextButton(enabled = !busy && !blocked, onClick = {
        rows = emptyList(); page = 0; review = null
        run { session ->
            val raw = withContext(Dispatchers.IO) {
                check(TransferService.sessions.value === session)
                session.archivedInbox()
            }
            if (live()) {
                val array = JSONArray(raw)
                require(array.length() <= 10000)
                rows = List(array.length()) { index ->
                    val row = array.getJSONObject(index)
                    ArchivedReceipt(row.getString("transfer_key"), row.getString("digest"), row.getString("name"),
                        row.getString("sender"), row.getString("kind"), row.getLong("size"), row.getString("received"))
                }
                if (rows.isEmpty()) message = "No archived records."
            }
        }
    }) { Text("Load archived receipts") }
    for (r in rows.drop(page * 20).take(20)) {
        Text("${reviewedDeviceLiteral(r.name)} · ${r.size} bytes · ${reviewedDeviceLiteral(r.sender)}")
        TextButton(enabled = !busy && !blocked, onClick = { review = r }) { Text("Review restore") }
    }
    if (rows.size > 20) Row {
        TextButton(enabled = page > 0 && !busy, onClick = { page-- }) { Text("Previous") }
        Text("Page ${page + 1} of ${(rows.size + 19) / 20}", modifier = Modifier.padding(8.dp))
        TextButton(enabled = (page + 1) * 20 < rows.size && !busy, onClick = { page++ }) { Text("Next") }
    }
    review?.let { r ->
        val scroll = rememberScrollState()
        AlertDialog(onDismissRequest = { review = null }, title = { Text("Restore exact receipt?") },
            text = {
                Column(Modifier.heightIn(max = 340.dp).verticalScroll(scroll), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Text("Name: ${reviewedDeviceLiteral(r.name)}")
                    Text("Sender: ${reviewedDeviceLiteral(r.sender)}")
                    Text("Kind: ${reviewedDeviceLiteral(r.kind)}")
                    Text("Bytes: ${r.size}")
                    Text("Received: ${r.received}")
                    Text("Transfer key: ${r.key}")
                    Text("SHA-256: ${r.digest}")
                    Text("Restore visibility only. This does not restore missing bytes, validate a changed file, open, execute or delete anything.")
                }
            }, confirmButton = {
                TextButton(enabled = !busy && !blocked && scroll.maxValue != Int.MAX_VALUE && scroll.value == scroll.maxValue, onClick = {
                    review = null
                    run { session ->
                        val confirmed = withContext(Dispatchers.IO) {
                            check(TransferService.sessions.value === session)
                            session.restoreArchivedInbox(r.key, r.digest)
                        }
                        check(confirmed)
                        if (live()) {
                            rows = rows.filterNot { it.key == r.key && it.digest == r.digest }
                            page = minOf(page, maxOf(0, (rows.size - 1) / 20))
                            message = "Receipt restored. Saved bytes unchanged."
                            currentRestored()
                        }
                    }
                }) { Text("Restore exact record") }
            }, dismissButton = { TextButton(onClick = { review = null }) { Text("Cancel") } })
    }
    if (message.isNotBlank()) Text(message, style = MaterialTheme.typography.bodySmall)
}
