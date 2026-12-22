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
import java.io.File
import java.time.Instant
import java.util.UUID

private data class SenderNotice(val id: String, val peer: String, val pin: String, val name: String, val size: Long, val expiry: String)
private data class ChosenNoticeFile(val notice: SenderNotice, val uri: Uri)
private data class PreparedNoticeFile(val notice: SenderNotice, val file: File, val review: bindings.ReviewedRequestFile) {
    fun discard() { review.discard(); file.delete(); file.parentFile?.delete() }
}

@Composable
internal fun ClipboardRequestSenderPanel(engine: bindings.Session?, active: Boolean, blocked: Boolean) {
    val context = LocalContext.current
    var open by remember(engine) { mutableStateOf(false) }
    var notices by remember(engine) { mutableStateOf<List<SenderNotice>>(emptyList()) }
    var pickerNotice by remember(engine) { mutableStateOf<SenderNotice?>(null) }
    var selected by remember(engine) { mutableStateOf<ChosenNoticeFile?>(null) }
    var prepared by remember(engine) { mutableStateOf<PreparedNoticeFile?>(null) }
    var dismiss by remember(engine) { mutableStateOf<SenderNotice?>(null) }
    var busy by remember(engine) { mutableStateOf(false) }
    var message by remember(engine) { mutableStateOf("") }
    val currentActive by rememberUpdatedState(active)
    val currentEngine by rememberUpdatedState(engine)
    val scope = rememberCoroutineScope()
    fun live() = currentActive && engine != null && engine === currentEngine && TransferService.sessions.value === engine
    DisposableEffect(prepared) {
        val held = prepared
        onDispose { held?.discard() }
    }
    LaunchedEffect(active, busy) {
        if (!active && !busy) { prepared?.discard(); prepared = null; dismiss = null }
    }
    val picker = rememberLauncherForActivityResult(ActivityResultContracts.GetContent()) { uri ->
        val expected = pickerNotice
        pickerNotice = null
        // A picker result alone does not read anything or send. A separate
        // foreground review/approval is required after returning from SAF.
        if (expected != null && engine != null && engine === currentEngine &&
            TransferService.sessions.value === engine && uri?.scheme == "content" &&
            Instant.now().isBefore(Instant.parse(expected.expiry))) {
            selected = ChosenNoticeFile(expected, uri)
        }
    }
    fun run(action: suspend (bindings.Session) -> Unit) {
        val session = engine ?: return
        if (!live() || busy || blocked) return
        busy = true; message = ""
        scope.launch {
            try { if (live()) action(session) }
            catch (e: CancellationException) { throw e }
            catch (_: Exception) { if (live()) message = "Request action not confirmed. Reload before repeating." }
            finally { busy = false }
        }
    }
    TextButton(enabled = active && engine != null && !busy && !blocked && pickerNotice == null, onClick = {
        open = !open
        if (!open) { notices = emptyList(); selected = null; prepared = null; dismiss = null; message = "" }
    }) { Text(if (open) "Hide file requests" else "Received file requests") }
    if (!open || !active || engine == null) return
    Text("A request is metadata only. Select a matching file yourself; no source is ever inferred from its name.", style = MaterialTheme.typography.bodySmall)
    TextButton(enabled = !busy && !blocked && pickerNotice == null, onClick = {
        selected = null; prepared = null; dismiss = null; notices = emptyList()
        run { session ->
            val raw = withContext(Dispatchers.IO) { session.clipboardFileRequests() }
            if (live()) {
                val array = JSONArray(raw)
                require(array.length() <= 1)
                notices = List(array.length()) { i ->
                    val row = array.getJSONObject(i)
                    val ref = row.getJSONObject("file_ref")
                    SenderNotice(row.getString("id"), row.getString("peer"), row.getString("fingerprint"),
                        ref.getString("name"), ref.getLong("size_bytes"), row.getString("expires"))
                }
                if (notices.isEmpty()) message = "No active file requests."
            }
        }
    }) { Text("Load requests") }
    for (notice in notices) {
        Text("${incomingLiteral(notice.name)} · ${notice.size} bytes · from ${incomingLiteral(notice.peer)}")
        Text("Expires: ${notice.expiry}", style = MaterialTheme.typography.bodySmall)
        Row {
            TextButton(enabled = !busy && !blocked && pickerNotice == null && notice.size in 0..(512L shl 20),
                onClick = {
                    selected = null; prepared = null; pickerNotice = notice
                    picker.launch("*/*")
                }) { Text("Select matching file") }
            TextButton(enabled = !busy && !blocked && pickerNotice == null, onClick = { dismiss = notice }) { Text("Dismiss") }
        }
    }
    selected?.let { chosen ->
        val n = chosen.notice
        Text("Document selected for ${incomingLiteral(n.name)}. Prepare a local snapshot and verify its SHA-256 before any queue action.")
        Row {
            TextButton(enabled = !busy && !blocked, onClick = {
                selected = null
                run { session ->
                    var pendingSnapshot: PreparedNoticeFile? = null
                    try {
                        val snapshot = withContext(Dispatchers.IO) {
                        check(live() && Instant.now().isBefore(Instant.parse(n.expiry)))
                            val actualName = context.contentResolver.query(chosen.uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use {
                                if (it.moveToFirst()) it.getString(0) else null
                            }
                            require(actualName == n.name && n.size in 0..(512L shl 20))
                            val root = File(context.filesDir, "outbox").apply { mkdirs() }
                            require(n.size <= root.usableSpace - 32L * 1024 * 1024)
                            val dir = File(root, "reference-" + UUID.randomUUID().toString()).apply { check(mkdir()) }
                            val source = File(dir, n.name)
                            var retained = false
                            try {
                                require(source.parentFile == dir)
                                context.contentResolver.openInputStream(chosen.uri).let { requireNotNull(it) }.use { input ->
                                    source.outputStream().use { output ->
                                        val buffer = ByteArray(128 * 1024)
                                        var total = 0L
                                        while (true) {
                                            ensureActive()
                                            check(live() && Instant.now().isBefore(Instant.parse(n.expiry)))
                                            val count = input.read(buffer)
                                            if (count < 0) break
                                            total += count
                                            require(total <= n.size)
                                            output.write(buffer, 0, count)
                                        }
                                        require(total == n.size)
                                    }
                                }
                                check(live() && Instant.now().isBefore(Instant.parse(n.expiry)))
                                val review = session.prepareFileRequest(n.id, n.peer, n.pin, n.name, n.size, source.absolutePath)
                                check(live() && Instant.now().isBefore(Instant.parse(n.expiry)))
                                retained = true
                                PreparedNoticeFile(n, source, review).also { pendingSnapshot = it }
                            } finally { if (!retained) { source.delete(); dir.delete() } }
                    }
                        if (live()) { prepared = snapshot; pendingSnapshot = null }
                    } finally { pendingSnapshot?.discard() }
                }
            }) { Text("Prepare selected file for review") }
            TextButton(enabled = !busy, onClick = { selected = null }) { Text("Cancel selection") }
        }
    }
    prepared?.let { item ->
        val n = item.notice
        val scroll = rememberScrollState()
        AlertDialog(onDismissRequest = { if (!busy) prepared = null }, title = { Text("Approve exact reviewed snapshot?") },
            text = {
                Column(Modifier.heightIn(max = 320.dp).verticalScroll(scroll)) {
                    Text("Requester: ${incomingLiteral(n.peer)}")
                    Text("Fingerprint: ${n.pin}")
                    Text("Name: ${incomingLiteral(n.name)}")
                    Text("Size: ${item.review.size()} bytes")
                    Text("SHA-256: ${item.review.digest()}")
                    Text("Notice: ${n.id}")
                    Text("Expires: ${n.expiry}")
                    Text("Only these reviewed bytes may be queued. Changes will be rejected. Queuing is not delivery.")
                }
            }, confirmButton = {
                TextButton(enabled = !busy && !blocked && scroll.maxValue != Int.MAX_VALUE && scroll.value == scroll.maxValue, onClick = {
                    run { session ->
                        try {
                            val queue = withContext(Dispatchers.IO) {
                                check(live() && Instant.now().isBefore(Instant.parse(n.expiry)))
                                session.approveFileRequest(item.review, item.review.digest())
                            }
                            if (live()) { notices = notices.filterNot { it.id == n.id }; message = "File queued ($queue). Delivery not confirmed." }
                        } finally {
                            item.discard()
                            prepared = null
                        }
                    }
                }) { Text("Approve and queue reviewed bytes") }
            }, dismissButton = { TextButton(enabled = !busy, onClick = { prepared = null }) { Text("Cancel") } })
    }
    dismiss?.let { n ->
        AlertDialog(onDismissRequest = { dismiss = null }, title = { Text("Dismiss notice?") },
            text = { Text("${incomingLiteral(n.peer)}\n${n.pin}\n${incomingLiteral(n.name)} · ${n.size} bytes\nThis removes only the request. No local files are deleted.") },
            confirmButton = { TextButton(enabled = !busy && !blocked, onClick = {
                dismiss = null
                run { session ->
                    withContext(Dispatchers.IO) { check(live()); session.dismissFileRequest(n.id, n.peer, n.pin, n.name, n.size) }
                    if (live()) { notices = notices.filterNot { it.id == n.id }; message = "Request dismissed." }
                }
            }) { Text("Dismiss notice") } },
            dismissButton = { TextButton(onClick = { dismiss = null }) { Text("Cancel") } })
    }
    if (message.isNotEmpty()) Text(message, style = MaterialTheme.typography.bodySmall)
}
