package dev.deviceshare.android

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONObject

private data class SavedClipboardSettings(val enabled: Boolean, val limit: Long, val ttl: Long)
private data class SavedClipboardEntry(
    val id: String, val digest: String, val peer: String, val format: String,
    val size: Long, val received: String, val preview: String, val width: Int, val height: Int
)
private data class SavedClipboardView(val enabled: Boolean, val entries: List<SavedClipboardEntry>)
private data class HistorySettingsReview(val expected: SavedClipboardSettings, val desired: SavedClipboardSettings)

private fun savedClipboardSettings(raw: String): SavedClipboardSettings {
    val obj = JSONObject(raw)
    return SavedClipboardSettings(obj.getBoolean("history_enabled"), obj.getLong("history_limit"), obj.getLong("history_ttl_seconds"))
}
private fun savedClipboardView(raw: String): SavedClipboardView {
    val obj = JSONObject(raw)
    val array = obj.getJSONArray("entries")
    require(array.length() <= 200)
    val enabled = obj.getBoolean("enabled")
    require(enabled || array.length() == 0)
    return SavedClipboardView(enabled, List(array.length()) { index ->
        val row = array.getJSONObject(index)
        SavedClipboardEntry(row.getString("id"), row.getString("digest"), row.getString("peer"),
            row.getString("format"), row.getLong("size"), row.getString("received"),
            row.optString("preview"), row.optInt("width"), row.optInt("height"))
    })
}

@Composable
internal fun ClipboardHistoryPanel(engine: bindings.Session?, active: Boolean, blocked: Boolean) {
    // The visible excerpts are ephemeral and never automatically loaded.
    var open by remember(engine, active) { mutableStateOf(false) }
    var settings by remember(engine, active) { mutableStateOf<SavedClipboardSettings?>(null) }
    var view by remember(engine, active) { mutableStateOf<SavedClipboardView?>(null) }
    var desiredEnabled by remember(engine, active) { mutableStateOf(false) }
    var limitText by remember(engine, active) { mutableStateOf("") }
    var ttlText by remember(engine, active) { mutableStateOf("") }
    var settingsReview by remember(engine, active) { mutableStateOf<HistorySettingsReview?>(null) }
    var deleteReview by remember(engine, active) { mutableStateOf<SavedClipboardEntry?>(null) }
    var clearReview by remember(engine, active) { mutableStateOf(false) }
    var page by remember(engine, active) { mutableStateOf(0) }
    var message by remember(engine, active) { mutableStateOf("") }
    var busy by remember(engine, active) { mutableStateOf(false) }
    val currentActive by rememberUpdatedState(active)
    val scope = rememberCoroutineScope()
    fun live() = engine != null && currentActive && TransferService.sessions.value === engine
    fun resetDraft(value: SavedClipboardSettings) {
        desiredEnabled = value.enabled
        limitText = value.limit.toString()
        ttlText = value.ttl.toString()
    }
    fun run(action: suspend (bindings.Session) -> Unit) {
        val session = engine ?: return
        if (!live() || busy || blocked) return
        busy = true
        message = ""
        scope.launch {
            try {
                if (!live()) return@launch
                action(session)
            } catch (e: CancellationException) { throw e }
            catch (_: Exception) {
                if (live()) {
                    view = null
                    settings = null
                    message = "History operation not confirmed. Reload before retrying."
                }
            } finally { if (live()) busy = false }
        }
    }
    TextButton(enabled = active && engine != null && !busy && !blocked, onClick = {
        open = !open
        if (!open) {
            settings = null; view = null; deleteReview = null; settingsReview = null
            clearReview = false; page = 0; message = ""; limitText = ""; ttlText = ""; desiredEnabled = false
        }
    }) { Text(if (open) "Hide clipboard history" else "Clipboard history (local)") }
    if (!open || !active || engine == null) return
    Text("Off by default. Opt in to retain future manually pulled items in the local database. Bounded previews are shown only when you load history.",
        style = MaterialTheme.typography.bodySmall)
    TextButton(enabled = !busy && !blocked, onClick = {
        view = null; settings = null; page = 0
        run { session ->
            val loaded = withContext(Dispatchers.IO) {
                check(TransferService.sessions.value === session)
                savedClipboardSettings(session.clipboardHistorySettings()) to savedClipboardView(session.clipboardHistory())
            }
            check(loaded.first.enabled == loaded.second.enabled)
            if (live()) {
                settings = loaded.first
                resetDraft(loaded.first)
                view = loaded.second
            }
        }
    }) { Text("Load history and settings") }
    settings?.let { saved ->
        Text(if (saved.enabled) "Saved policy: history enabled" else "Saved policy: history disabled")
        Row(verticalAlignment = Alignment.CenterVertically) {
            Switch(checked = desiredEnabled, enabled = !busy && !blocked, onCheckedChange = { desiredEnabled = it })
            Text("Retain future manually pulled items", modifier = Modifier.padding(start = 8.dp))
        }
        OutlinedTextField(value = limitText, enabled = !busy && !blocked,
            onValueChange = { if (it.length <= 3 && it.all { c -> c in '0'..'9' }) limitText = it },
            label = { Text("Maximum items (1–200)") }, singleLine = true)
        OutlinedTextField(value = ttlText, enabled = !busy && !blocked,
            onValueChange = { if (it.length <= 7 && it.all { c -> c in '0'..'9' }) ttlText = it },
            label = { Text("Retention seconds (60–2,592,000)") }, singleLine = true)
        Text("Retention ranges from one minute to 30 days. The engine also enforces its byte cap.", style = MaterialTheme.typography.bodySmall)
        val limit = limitText.toLongOrNull()
        val ttl = ttlText.toLongOrNull()
        val desired = if (limit != null && ttl != null && limit in 1L..200L && ttl in 60L..2_592_000L)
            SavedClipboardSettings(desiredEnabled, limit, ttl) else null
        TextButton(enabled = !busy && !blocked && desired != null && desired != saved, onClick = {
            if (desired != null && live()) settingsReview = HistorySettingsReview(saved, desired)
        }) { Text("Review history settings") }
        TextButton(enabled = !busy && !blocked && desired != saved, onClick = { resetDraft(saved) }) { Text("Discard unsaved settings") }
        TextButton(enabled = !busy && !blocked, onClick = { clearReview = true }) { Text("Clear all saved history…") }
    }
    if (message.isNotBlank()) Text(message, style = MaterialTheme.typography.bodySmall)
    view?.let { loaded ->
        if (!loaded.enabled) Text("History is disabled.")
        else if (loaded.entries.isEmpty()) Text("No saved clipboard history.")
        else {
            if (loaded.entries.size > 20) {
                Text("Page ${page + 1} / ${(loaded.entries.size + 19) / 20}")
                Row {
                    TextButton(enabled = !busy && page > 0, onClick = { page-- }) { Text("Previous") }
                    TextButton(enabled = !busy && (page + 1) * 20 < loaded.entries.size, onClick = { page++ }) { Text("Next") }
                }
            }
            for (row in loaded.entries.drop(page * 20).take(20)) {
                Card(Modifier.fillMaxWidth()) {
                    Column(Modifier.padding(12.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        Text("${incomingLiteral(row.peer)} · ${row.format} · ${row.size} bytes")
                        Text(incomingLiteral(row.received), style = MaterialTheme.typography.bodySmall)
                        if (row.format == "png") Text("PNG ${row.width} × ${row.height} (metadata only)")
                        else if (row.preview.isNotEmpty()) Text("Excerpt: ${incomingLiteral(row.preview)}")
                        TextButton(enabled = !busy && !blocked, onClick = { deleteReview = row }) { Text("Review removal") }
                    }
                }
            }
        }
    }
    settingsReview?.let { review ->
        val scroll = rememberScrollState()
        val reviewed = scroll.maxValue != Int.MAX_VALUE && scroll.value >= scroll.maxValue
        AlertDialog(onDismissRequest = { settingsReview = null }, title = { Text("Review local history settings") },
            text = { Column(Modifier.heightIn(max = 420.dp).verticalScroll(scroll)) {
                Text("Currently enabled: ${review.expected.enabled}, max ${review.expected.limit}, TTL ${review.expected.ttl}s")
                Text("After save: enabled ${review.desired.enabled}, max ${review.desired.limit}, TTL ${review.desired.ttl}s")
                Text(if (review.desired.enabled)
                    "Manually pulled text, HTML source, URLs or PNG can be retained locally in plaintext. Heuristics skip some obvious secret-like text, but are not a privacy guarantee. Lowering limits can remove older entries."
                else "Turning history off stops new recording and hides saved history. Cleanup may remove stored entries; this is not guaranteed secure erasure.")
                Text("This does not read the operating system clipboard, copy an item, or enable automatic clipboard synchronization.")
            } },
            confirmButton = { TextButton(enabled = reviewed && !busy && !blocked, onClick = {
                if (!reviewed || !live() || busy || blocked) return@TextButton
                settingsReview = null
                run { session ->
                    val actual = withContext(Dispatchers.IO) {
                        check(TransferService.sessions.value === session)
                        savedClipboardSettings(session.setClipboardHistorySettings(review.expected.enabled, review.expected.limit,
                            review.expected.ttl, review.desired.enabled, review.desired.limit, review.desired.ttl))
                    }
                    check(actual == review.desired)
                    if (live()) { settings = actual; resetDraft(actual); view = null; page = 0; message = "History settings saved. Reload entries." }
                }
            }) { Text("Save reviewed settings") } },
            dismissButton = { TextButton(onClick = { settingsReview = null }) { Text("Cancel") } })
    }
    deleteReview?.let { row ->
        val scroll = rememberScrollState()
        val reviewed = scroll.maxValue != Int.MAX_VALUE && scroll.value >= scroll.maxValue
        AlertDialog(onDismissRequest = { deleteReview = null }, title = { Text("Remove exact saved item?") },
            text = { Column(Modifier.heightIn(max = 420.dp).verticalScroll(scroll)) {
                Text("Record: ${row.id}\nPeer: ${incomingLiteral(row.peer)}\nFormat: ${row.format}\nBytes: ${row.size}\nReceived: ${incomingLiteral(row.received)}\nSHA-256: ${row.digest}")
                Text("Removes this saved history record only. It does not change the system clipboard or current offers and does not guarantee secure erasure.")
            } },
            confirmButton = { TextButton(enabled = reviewed && !busy && !blocked, onClick = {
                if (!reviewed || !live() || busy || blocked) return@TextButton
                deleteReview = null
                run { session ->
                    val ok = withContext(Dispatchers.IO) {
                        check(TransferService.sessions.value === session)
                        session.removeClipboardHistory(row.id, row.digest)
                    }
                    check(ok)
                    if (live()) {
                        view = view?.let { old -> old.copy(entries = old.entries.filterNot { it.id == row.id && it.digest == row.digest }) }
                        page = 0
                        message = "Saved history entry removed."
                    }
                }
            }) { Text("Remove exact record") } },
            dismissButton = { TextButton(onClick = { deleteReview = null }) { Text("Cancel") } })
    }
    if (clearReview) {
        val scroll = rememberScrollState()
        val reviewed = scroll.maxValue != Int.MAX_VALUE && scroll.value >= scroll.maxValue
        AlertDialog(onDismissRequest = { clearReview = false }, title = { Text("Clear all saved clipboard history?") },
            text = { Column(Modifier.heightIn(max = 420.dp).verticalScroll(scroll)) { Text("Removes all saved history records, including those not presently visible. It does not change the system clipboard, current offers, or history settings. New items may be saved later if history remains enabled. This is not guaranteed secure erasure.") } },
            confirmButton = { TextButton(enabled = reviewed && !busy && !blocked, onClick = {
                if (!reviewed || !live() || busy || blocked) return@TextButton
                clearReview = false
                run { session ->
                    val removed = withContext(Dispatchers.IO) {
                        check(TransferService.sessions.value === session)
                        session.clearClipboardHistory()
                    }
                    check(removed in 0L..200L)
                    if (live()) { view = null; page = 0; message = "Saved history cleared. Reload to see later entries." }
                }
            }) { Text("Clear saved history") } },
            dismissButton = { TextButton(onClick = { clearReview = false }) { Text("Cancel") } })
    }
}
