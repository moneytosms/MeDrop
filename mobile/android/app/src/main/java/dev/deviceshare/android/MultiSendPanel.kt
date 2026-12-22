package dev.deviceshare.android

import android.net.Uri
import android.provider.OpenableColumns
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.util.UUID

private data class MultiSendPeer(val name: String, val pin: String)
private data class MultiSendDraft(val file: File, val size: Long, val peers: List<MultiSendPeer>) {
    // A source might have been queued when a receipt was lost. The existing
    // outbox cleanup knows which paths still belong to durable queue entries.
    var attempted = false
    fun discard() { if (!attempted) { file.delete(); file.parentFile?.delete() } }
}

@Composable
internal fun MultiSendPanel(engine: bindings.Session?, active: Boolean, blocked: Boolean) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val liveEngine by rememberUpdatedState(engine)
    val liveActive by rememberUpdatedState(active)
    var open by remember(engine) { mutableStateOf(false) }
    var busy by remember(engine) { mutableStateOf(false) }
    var peers by remember(engine) { mutableStateOf<List<MultiSendPeer>>(emptyList()) }
    var selected by remember(engine) { mutableStateOf<Set<MultiSendPeer>>(emptySet()) }
    var picking by remember(engine) { mutableStateOf(false) }
    var picked by remember(engine) { mutableStateOf<Uri?>(null) }
    var draft by remember(engine) { mutableStateOf<MultiSendDraft?>(null) }
    var result by remember(engine) { mutableStateOf("") }
    fun live() = liveActive && engine != null && liveEngine === engine && TransferService.sessions.value === engine
    DisposableEffect(draft) {
        val current = draft
        onDispose { current?.discard() }
    }
    LaunchedEffect(active, busy) {
        if (!active && !busy) { draft = null; if (!picking) picked = null }
    }
    val picker = rememberLauncherForActivityResult(ActivityResultContracts.GetContent()) { uri ->
        if (picking && engine != null && liveEngine === engine && TransferService.sessions.value === engine && uri?.scheme == "content") {
            picked = uri
        }
        picking = false
    }
    fun run(action: suspend (bindings.Session) -> Unit) {
        val session = engine ?: return
        if (!live() || blocked || busy) return
        busy = true; result = ""
        scope.launch {
            try { if (live()) action(session) }
            catch (e: CancellationException) { throw e }
            catch (_: Exception) { if (live()) result = "Operation not confirmed. Inspect the transfer queue before retrying." }
            finally { busy = false }
        }
    }
    TextButton(enabled = active && engine != null && !blocked && !busy && !picking, onClick = {
        open = !open
        if (!open) { selected = emptySet(); peers = emptyList(); picked = null; draft = null; result = "" }
    }) { Text(if (open) "Hide multi-device send" else "Send one file to multiple devices") }
    if (!open || !active || engine == null) return
    Text("Select at least two already trusted devices. One app-private staged copy is reused by their individual queue entries. No group or trust changes.", style = MaterialTheme.typography.bodySmall)
    TextButton(enabled = !blocked && !busy && !picking, onClick = {
        selected = emptySet(); peers = emptyList(); draft = null; picked = null
        run { session ->
            val raw = withContext(Dispatchers.IO) { session.listMultiSendPeers() }
            if (live()) {
                val array = JSONArray(raw)
                require(array.length() <= 64)
                peers = List(array.length()) { i ->
                    val item = array.getJSONObject(i)
                    MultiSendPeer(item.getString("name"), item.getString("fingerprint"))
                }
            }
        }
    }) { Text("Load trusted devices") }
    for (peer in peers) {
        Row {
            Checkbox(checked = peer in selected, enabled = !busy && !blocked && !picking && draft == null,
                onCheckedChange = { checked ->
                    selected = if (checked) selected + peer else selected - peer
                    picked = null
                })
            Text(reviewedDeviceLiteral(peer.name))
        }
    }
    TextButton(enabled = !busy && !blocked && !picking && selected.size >= 2 && draft == null,
        onClick = { picked = null; picking = true; picker.launch("*/*") }) { Text("Choose one file") }
    picked?.let { uri ->
        Text("Document selected. Prepare a private copy, up to 512 MiB, before reviewing recipients.")
        TextButton(enabled = !busy && !blocked && selected.size >= 2, onClick = {
            val reviewedPeers = selected.sortedBy { it.name }
            picked = null
            run { session ->
                var pending: MultiSendDraft? = null
                try {
                    val prepared = withContext(Dispatchers.IO) {
                        check(live())
                        val title = context.contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use {
                            if (it.moveToFirst()) it.getString(0) else null
                        }.orEmpty().replace(Regex("[^A-Za-z0-9._ -]"), "_").take(120).trim().takeUnless { it.isEmpty() || it == "." || it == ".." } ?: "document"
                        val root = File(context.filesDir, "outbox").apply { mkdirs() }
                        val limit = minOf(512L shl 20, root.usableSpace - 32L * 1024 * 1024)
                        require(limit >= 0)
                        val dir = File(root, "fanout-" + UUID.randomUUID().toString()).apply { check(mkdir()) }
                        val file = File(dir, title)
                        var retained = false
                        try {
                            var total = 0L
                            requireNotNull(context.contentResolver.openInputStream(uri)).use { input ->
                                file.outputStream().use { output ->
                                    val buffer = ByteArray(128 * 1024)
                                    while (true) {
                                        ensureActive(); check(live())
                                        val count = input.read(buffer)
                                        if (count < 0) break
                                        total += count
                                        require(total <= limit)
                                        output.write(buffer, 0, count)
                                    }
                                }
                            }
                            check(live())
                            retained = true
                            MultiSendDraft(file, total, reviewedPeers).also { pending = it }
                        } finally { if (!retained) { file.delete(); dir.delete() } }
                    }
                    if (live()) { draft = prepared; pending = null }
                } finally { pending?.discard() }
            }
        }) { Text("Prepare selected file") }
        TextButton(enabled = !busy, onClick = { picked = null }) { Text("Cancel selection") }
    }
    draft?.let { item ->
        val scroll = rememberScrollState()
        AlertDialog(onDismissRequest = { if (!busy) draft = null }, title = { Text("Review exact recipients") },
            text = {
                Column(Modifier.heightIn(max = 340.dp).verticalScroll(scroll), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text("File: ${reviewedDeviceLiteral(item.file.name)}")
                    Text("Size: ${item.size} bytes")
                    for (peer in item.peers) {
                        Text("Device: ${reviewedDeviceLiteral(peer.name)}")
                        Text("Fingerprint: ${peer.pin}")
                    }
                    Text("Each queue entry is separate and may succeed or fail independently. Review all results before manually retrying. Queueing is not delivery.")
                }
            }, confirmButton = {
                TextButton(enabled = !busy && !blocked && scroll.maxValue != Int.MAX_VALUE && scroll.value == scroll.maxValue, onClick = {
                    run { session ->
                        try {
                            val raw = withContext(Dispatchers.IO) {
                                check(live())
                                val identities = JSONArray()
                                for (peer in item.peers) identities.put(JSONObject().put("name", peer.name).put("fingerprint", peer.pin))
                                item.attempted = true
                                session.queueMultiSendFile(item.file.absolutePath, item.size, identities.toString())
                            }
                            if (live()) {
                                val obj = JSONObject(raw)
                                val entries = obj.getJSONArray("Receipts")
                                require(entries.length() == item.peers.size)
                                val lines = mutableListOf("Preflight: ${obj.getString("Preflight")}")
                                for (i in 0 until entries.length()) {
                                    val row = entries.getJSONObject(i)
                                    val state = row.getString("State")
                                    require(state in listOf("queued", "unconfirmed", "not_attempted"))
                                    lines.add("${reviewedDeviceLiteral(row.getString("Peer"))}: $state ${row.optString("JobID")}".trim())
                                }
                                if ((0 until entries.length()).all { entries.getJSONObject(it).getString("State") == "not_attempted" }) item.attempted = false
                                result = lines.joinToString("\n") + "\nInspect the queue before retrying. Delivery not confirmed."
                            }
                        } finally { draft = null }
                    }
                }) { Text("Queue to reviewed devices") }
            }, dismissButton = { TextButton(enabled = !busy, onClick = { draft = null }) { Text("Cancel") } })
    }
    if (result.isNotEmpty()) Text(result, style = MaterialTheme.typography.bodySmall)
}
