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
import org.json.JSONObject

private data class ReferenceOffer(val name: String, val size: Long, val digest: String)

@Composable
internal fun ClipboardReferencePanel(engine: bindings.Session?, active: Boolean, blocked: Boolean, peer: String, pin: String) {
    var open by remember(engine, active, peer, pin) { mutableStateOf(false) }
    var name by remember(engine, active, peer, pin) { mutableStateOf("") }
    var size by remember(engine, active, peer, pin) { mutableStateOf("") }
    var offer by remember(engine, active, peer, pin) { mutableStateOf<ReferenceOffer?>(null) }
    var review by remember(engine, active, peer, pin) { mutableStateOf<bindings.FileReferenceReview?>(null) }
    var message by remember(engine, active, peer, pin) { mutableStateOf("") }
    var busy by remember(engine, active, peer, pin) { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    val currentActive by rememberUpdatedState(active)
    val currentPeer by rememberUpdatedState(peer)
    val currentPin by rememberUpdatedState(pin)
    val currentBlocked by rememberUpdatedState(blocked)
    fun live() = engine != null && currentActive && currentPeer == peer && currentPin == pin &&
        TransferService.sessions.value === engine
    // Dispose the private capability on selection, lifecycle or panel change.
    DisposableEffect(review) {
        val value = review
        onDispose { value?.discard() }
    }
    fun run(action: suspend (bindings.Session) -> Unit) {
        val session = engine ?: return
        if (!live() || busy || currentBlocked || pin.length != 64) return
        busy = true; message = ""
        scope.launch {
            try {
                if (live()) action(session)
            } catch (e: CancellationException) { throw e }
            catch (_: Exception) { if (live()) message = "Operation not confirmed. No automatic retry." }
            finally { if (live()) busy = false }
        }
    }
    TextButton(enabled = active && engine != null && pin.length == 64 && !busy && !blocked,
        onClick = {
            open = !open
            if (!open) { offer = null; review?.discard(); review = null; name = ""; size = ""; message = "" }
        }) { Text(if (open) "Hide file references" else "Clipboard file references") }
    if (!open || !active || engine == null || pin.length != 64) return
    Text("File references share a name and advertised byte count, not the file itself. A request is only a notice; it never reads or sends the source.", style = MaterialTheme.typography.bodySmall)
    OutlinedTextField(value = name, onValueChange = { name = it.take(240); offer = null },
        label = { Text("Portable file name (not a path)") }, enabled = !busy && !blocked, singleLine = true)
    OutlinedTextField(value = size, onValueChange = { size = it.take(19); offer = null },
        label = { Text("Advertised size in bytes") }, enabled = !busy && !blocked, singleLine = true)
    TextButton(enabled = !busy && !blocked, onClick = {
        try {
            val count = requireNotNull(size.toLongOrNull())
            require(count >= 0 && count.toString() == size)
            val meta = JSONObject(bindings.Bindings.inspectFileReference(name, count))
            offer = ReferenceOffer(name, count, meta.getString("digest"))
        } catch (_: Exception) { offer = null; message = "Use a portable basename and nonnegative decimal byte count." }
    }) { Text("Review metadata-only offer") }
    offer?.let { draft ->
        val scroll = rememberScrollState()
        AlertDialog(onDismissRequest = { offer = null }, title = { Text("Offer file reference?") },
            text = {
                Column(Modifier.heightIn(max = 260.dp).verticalScroll(scroll), verticalArrangement = Arrangement.spacedBy(7.dp)) {
                    Text("Device: ${incomingLiteral(peer)}")
                    Text("Fingerprint: $pin")
                    Text("Name: ${incomingLiteral(draft.name)}")
                    Text("Advertised bytes: ${draft.size}")
                    Text("Metadata digest: ${draft.digest}")
                    Text("This replaces the current offer. No file is read or sent.")
                }
            }, confirmButton = {
                TextButton(enabled = !busy && !blocked && scroll.maxValue != Int.MAX_VALUE && scroll.value == scroll.maxValue,
                    onClick = {
                        offer = null
                        run { session ->
                            withContext(Dispatchers.IO) {
                                check(TransferService.sessions.value === session)
                                session.offerFileReference(peer, pin, draft.name, draft.size)
                            }
                            if (live()) message = "Metadata offered once to the selected device. No file transfer was queued."
                        }
                    }) { Text("Offer metadata") }
            }, dismissButton = { TextButton(onClick = { offer = null }) { Text("Cancel") } })
    }
    TextButton(enabled = !busy && !blocked && review == null, onClick = {
        run { session ->
            val pulled = withContext(Dispatchers.IO) {
                check(TransferService.sessions.value === session)
                session.pullFileReference(peer, pin)
            }
            if (live()) review = pulled else pulled.discard()
        }
    }) { Text("Pull one offer for review") }
    Text("This consumes one current offer; text may be returned instead.", style = MaterialTheme.typography.bodySmall)
    review?.let { item ->
        val scroll = rememberScrollState()
        AlertDialog(onDismissRequest = { item.discard(); review = null },
            title = { Text(if (item.format() == "file-ref") "Review file reference" else "Literal text offer") },
            text = {
                Column(Modifier.heightIn(max = 280.dp).verticalScroll(scroll), verticalArrangement = Arrangement.spacedBy(7.dp)) {
                    Text("From: ${incomingLiteral(peer)}")
                    Text("Fingerprint: $pin")
                    if (item.format() == "file-ref") {
                        Text("Name: ${incomingLiteral(item.name())}")
                        Text("Advertised bytes: ${item.advertisedSize()}")
                        Text("Metadata digest: ${item.digest()}")
                        Text("Request expires: ${item.expires().ifEmpty { "Unavailable" }}")
                        Text("Notify only. The sender must separately select and approve a matching file. No download or clipboard write occurs.")
                    } else {
                        Text(incomingLiteral(item.text().take(2048)))
                        Text("Only the bounded literal preview is shown. Nothing is opened or copied.")
                    }
                }
            }, confirmButton = {
                if (item.format() == "file-ref" && item.canRequest()) {
                    TextButton(enabled = !busy && !blocked && scroll.maxValue != Int.MAX_VALUE && scroll.value == scroll.maxValue,
                        onClick = {
                            // Keep the reviewed object alive until the call consumes it.
                            run { session ->
                                try {
                                    withContext(Dispatchers.IO) {
                                        check(TransferService.sessions.value === session)
                                        session.notifyFileReference(item, peer, pin, item.digest())
                                    }
                                    if (live()) message = "Sender notified. No file transfer or delivery confirmed."
                                } finally {
                                    item.discard()
                                    if (live()) review = null
                                }
                            }
                        }) { Text("Notify sender") }
                }
            }, dismissButton = {
                TextButton(enabled = !busy, onClick = { item.discard(); review = null }) { Text("Close") }
            })
    }
    if (message.isNotEmpty()) Text(message, style = MaterialTheme.typography.bodySmall)
}
