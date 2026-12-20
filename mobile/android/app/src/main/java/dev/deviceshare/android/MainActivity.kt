package dev.deviceshare.android

import android.Manifest
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.content.pm.PackageManager
import android.os.Build
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Intent
import android.net.Uri
import android.net.nsd.NsdManager
import android.os.Bundle
import android.provider.OpenableColumns
import androidx.activity.ComponentActivity
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.compose.setContent
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import bindings.Bindings
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.security.MessageDigest
import java.time.Instant
import java.util.UUID

class MainActivity : ComponentActivity() {
    private data class Recipient(val name: String, val pin: String)
    private data class ClipboardDraft(val recipient: Recipient, val text: String, val revision: Long)
    private data class ClipboardReceipt(val id: String, val recipient: Recipient, val expires: Instant)
    private data class ClipboardPreview(val recipient: Recipient, val text: String)
    private var foregroundGeneration = 0L
    private var recipient by mutableStateOf<Recipient?>(null)
    private var shareRevision = 0L
    private var sharedUris by mutableStateOf<List<Uri>>(emptyList())
    private val lan by lazy { LanDiscovery(requireNotNull(getSystemService(NsdManager::class.java))) }
    private var sharedText by mutableStateOf("")
    private var foreground by mutableStateOf(false)
    private val stateDir get() = File(filesDir, "engine")
    private val clipboard get() = requireNotNull(getSystemService(ClipboardManager::class.java))

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        readShare(intent)
        setContent { MaterialTheme(colorScheme = if (androidx.compose.foundation.isSystemInDarkTheme()) darkColorScheme(primary = Color(0xFFABC7FF), surface = Color(0xFF101827),
            background = Color(0xFF101827), primaryContainer = Color(0xFF203B66),
            onPrimaryContainer = Color(0xFFE1EBFF))
            else lightColorScheme(primary = Color(0xFF1858AA), surface = Color(0xFFF5F8FD),
                background = Color(0xFFF5F8FD), primaryContainer = Color(0xFFE5EFFF),
                onPrimaryContainer = Color(0xFF172F52), surfaceVariant = Color(0xFFEAF0F8))) { Surface(Modifier.fillMaxSize()) { Screen() } } }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        readShare(intent)
    }

    override fun onStart() {
        super.onStart()
        foreground = true
    }

    override fun onStop() {
        foregroundGeneration++
        foreground = false
        lan.stop()
        super.onStop()
    }

    private fun readPairQr(uri: Uri): String {
        require(uri.scheme == "content")
        val bytes = requireNotNull(contentResolver.openInputStream(uri)).use { PairQrImage.read(it) }
        val (width, height) = PairQrImage.dimensions(bytes)
        val options = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        BitmapFactory.decodeByteArray(bytes, 0, bytes.size, options)
        require(options.outWidth == width && options.outHeight == height && options.outMimeType == "image/png")
        options.inJustDecodeBounds = false
        options.inPreferredConfig = Bitmap.Config.ARGB_8888
        val bitmap = requireNotNull(BitmapFactory.decodeByteArray(bytes, 0, bytes.size, options))
        try {
            require(bitmap.width == width && bitmap.height == height)
            val pixels = IntArray(width * height)
            bitmap.getPixels(pixels, 0, width, 0, 0, width, height)
            return PairQrImage.decode(width, height, pixels)
        } finally {
            bitmap.recycle()
        }
    }

    @Suppress("DEPRECATION")
    private fun readShare(value: Intent) {
        if (value.action != Intent.ACTION_SEND && value.action != Intent.ACTION_SEND_MULTIPLE) return
        setIntent(value)
        // A new external draft never inherits the previous draft's destination.
        // Do this synchronously before exposing its received content to Compose.
        recipient = null
        shareRevision++
        val selected = if (value.action == Intent.ACTION_SEND_MULTIPLE)
            value.getParcelableArrayListExtra<Uri>(Intent.EXTRA_STREAM).orEmpty()
        else listOfNotNull(value.getParcelableExtra<Uri>(Intent.EXTRA_STREAM))
        sharedUris = selected.filter { it.scheme == "content" }.take(32)
        sharedText = value.getCharSequenceExtra(Intent.EXTRA_TEXT)?.toString()?.take(16_384).orEmpty()
    }

    private fun discardExternalIntent() {
        if (intent.action == Intent.ACTION_SEND || intent.action == Intent.ACTION_SEND_MULTIPLE) {
            setIntent(Intent(this, MainActivity::class.java))
        }
    }

    private fun stageDocument(uri: Uri): File {
        require(uri.scheme == "content") { "Choose a document through Android’s file picker." }
        // Query the provider before allocating a spool directory. A provider can
        // lose its URI grant or throw from query(), not only from openInputStream().
        val title = contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use {
            if (it.moveToFirst()) it.getString(0) else null
        }.orEmpty().replace(Regex("[^A-Za-z0-9._ -]"), "_").take(120).trim().takeUnless { it.isEmpty() || it == "." || it == ".." } ?: "document"
        val root = File(filesDir, "outbox").apply { mkdirs() }
        val dir = File(root, UUID.randomUUID().toString()).apply { check(mkdir()) }
        val file = File(dir, title)
        try {
            val available = root.usableSpace - 32L * 1024 * 1024
            require(available > 0) { "Not enough free storage to queue a document." }
            val input = requireNotNull(contentResolver.openInputStream(uri)) { "Android could not open the document." }
            input.use { src ->
                file.outputStream().use { dst ->
                    val buf = ByteArray(128 * 1024)
                    var nBytes = 0L
                    while (true) {
                        val n = src.read(buf)
                        if (n < 0) break
                        nBytes += n
                        require(nBytes <= available) { "Not enough free storage to queue this document." }
                        dst.write(buf, 0, n)
                    }
                }
            }
        } catch (e: Exception) {
            file.delete()
            dir.delete()
            throw e
        }
        return file
    }

    private fun stageDocuments(uris: List<Uri>): List<String> {
        val staged = mutableListOf<File>()
        try {
            for (uri in uris) staged.add(stageDocument(uri))
            return staged.map { it.absolutePath }
        } catch (error: Exception) {
            // No queue request was made. These files belong only to this batch.
            for (file in staged) {
                file.delete()
                file.parentFile?.delete()
            }
            throw error
        }
    }

    private fun inboxFile(path: String): File {
        val dir = File(stateDir, "inbox").canonicalFile
        val file = File(stateDir, path).canonicalFile
        require(file.path.startsWith(dir.path + File.separator) && file.isFile) { "File is not in the inbox." }
        return file
    }

    private fun saveInboxDocument(receipt: JSONObject, uri: Uri) {
        require(uri.scheme == "content") { "Choose a document in the system picker." }
        val size = receipt.optLong("size", -1)
        val expected = receipt.optString("digest")
        require(receipt.optString("transfer_key").isNotBlank() && size >= 0 &&
            expected.matches(Regex("[0-9a-f]{64}"))) { "Refresh the inbox and try again." }
        val mismatch = "The received file no longer matches its verified receipt."
        inboxFile(receipt.getString("path")).inputStream().use { input ->
            val buffer = ByteArray(128 * 1024)
            fun readReceipt(output: java.io.OutputStream?) {
                val digest = MessageDigest.getInstance("SHA-256")
                var remaining = size
                while (remaining > 0) {
                    val n = input.read(buffer, 0, minOf(buffer.size.toLong(), remaining).toInt())
                    require(n > 0) { mismatch }
                    digest.update(buffer, 0, n)
                    output?.write(buffer, 0, n)
                    remaining -= n
                }
                require(input.read() < 0 && digest.digest().joinToString("") {
                    "%02x".format(it.toInt() and 0xff)
                } == expected) { mismatch }
            }
            // Verify before opening the destination and reuse the same private source.
            readReceipt(null)
            input.channel.position(0)
            requireNotNull(contentResolver.openOutputStream(uri)) { "Could not open the new document." }
                .use { readReceipt(it) }
        }
    }

    @Composable
    private fun Screen() {
        val scope = rememberCoroutineScope()
        val session by TransferService.sessions.collectAsState()
        val listening = session != null
        val serviceError by TransferService.serviceError.collectAsState()
        var listen by remember { mutableStateOf("127.0.0.1:49821") }
        var name by remember { mutableStateOf("Android") }
        var status by remember { mutableStateOf("") }
        var settingsOpen by remember { mutableStateOf(false) }
        var pairingOpen by remember { mutableStateOf(false) }
        var notice by remember { mutableStateOf("") }
        var busy by remember { mutableStateOf(false) }
        val destination = recipient?.name.orEmpty()
        val destinationPin = recipient?.pin.orEmpty()
        var peer by remember { mutableStateOf("") }
        var address by remember { mutableStateOf("") }
        var fingerprint by remember { mutableStateOf("") }
        var pairCardText by remember { mutableStateOf("") }
        var cardPreview by remember { mutableStateOf<JSONObject?>(null) }
        var pinConfirmed by remember { mutableStateOf(false) }
        var cardRevision by remember { mutableIntStateOf(0) }
        var pendingQr by remember { mutableStateOf<Int?>(null) }
        var readingQr by remember { mutableStateOf(false) }
        fun invalidateCard() {
            cardRevision++
            cardPreview = null
            pinConfirmed = false
        }
        val choosePairQr = rememberLauncherForActivityResult(ActivityResultContracts.GetContent()) { uri ->
            val revision = pendingQr
            pendingQr = null
            if (uri != null && pairingOpen && revision != null && revision == cardRevision) {
                readingQr = true
                scope.launch {
                    try {
                        val (text, preview) = withContext(Dispatchers.IO) {
                            val text = readPairQr(uri)
                            text to JSONObject(Bindings.inspectPairCard(text))
                        }
                        if (pairingOpen && cardRevision == revision) {
                            pairCardText = text
                            cardPreview = preview
                            notice = ""
                        }
                    } catch (e: kotlinx.coroutines.CancellationException) {
                        throw e
                    } catch (_: Exception) {
                        if (pairingOpen && cardRevision == revision)
                            notice = "Could not read a pairing card. Choose the original QR PNG (up to 4 MiB and 1024 × 1024)."
                    } finally {
                        readingQr = false
                    }
                }
            }
        }

        var candidates by remember { mutableStateOf<List<LanCandidate>>(emptyList()) }
        var searchNumber by remember { mutableIntStateOf(0) }
        LaunchedEffect(searchNumber) {
            if (searchNumber == 0) return@LaunchedEffect
            kotlinx.coroutines.delay(12_000)
            lan.stop()
        }
        var allowFiles by remember { mutableStateOf(true) }
        var allowText by remember { mutableStateOf(true) }
        var allowClipboard by remember { mutableStateOf(false) }
        var trustedPeers by remember { mutableStateOf<List<JSONObject>>(emptyList()) }
        val peers = trustedPeers.map { it.optString("name") }
        val destinationTrusted = trustedPeers.any { it.optString("name") == destination &&
            it.optString("fingerprint") == destinationPin && destinationPin.isNotEmpty() }
        var clipboardOpen by remember { mutableStateOf(false) }
        var clipboardConsent by remember { mutableStateOf<ClipboardDraft?>(null) }
        var clipboardReceipt by remember(session) { mutableStateOf<ClipboardReceipt?>(null) }
        var clipboardPreview by remember(recipient, session) { mutableStateOf<ClipboardPreview?>(null) }
        LaunchedEffect(foreground, clipboardOpen, destinationTrusted) {
            if (!foreground || !clipboardOpen || !destinationTrusted) {
                clipboardPreview = null
                clipboardConsent = null
            }
        }
        LaunchedEffect(clipboardReceipt) {
            val active = clipboardReceipt ?: return@LaunchedEffect
            delay((active.expires.toEpochMilli() - System.currentTimeMillis()).coerceIn(0L, 60_000L))
            if (clipboardReceipt == active) clipboardReceipt = null
        }
        var revokeTarget by remember { mutableStateOf<JSONObject?>(null) }
        var editTarget by remember { mutableStateOf<JSONObject?>(null) }
        var editFiles by remember { mutableStateOf(false) }
        var editText by remember { mutableStateOf(false) }
        var editClipboard by remember { mutableStateOf(false) }
        var inbox by remember { mutableStateOf<List<JSONObject>>(emptyList()) }
        var queue by remember { mutableStateOf<List<JSONObject>>(emptyList()) }
        val askNotifications = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
            notice = if (granted) "Transfer notifications enabled." else "Notifications not enabled. Transfers still work."
        }
        val pick = rememberLauncherForActivityResult(ActivityResultContracts.OpenMultipleDocuments()) { sharedUris = it.take(32) }
        // A picker result may return after Activity recreation. Save only
        // the immutable receipt for the single outstanding picker.
        var pendingExport by rememberSaveable { mutableStateOf<String?>(null) }
        var exporting by remember { mutableStateOf(false) }
        val export = rememberLauncherForActivityResult(ActivityResultContracts.CreateDocument("application/octet-stream")) { uri ->
            val receipt = pendingExport
            pendingExport = null
            if (uri != null) {
                if (receipt == null) notice = "The inbox selection expired. Choose Save as again."
                else {
                    exporting = true
                    scope.launch {
                        try {
                            withContext(Dispatchers.IO) { saveInboxDocument(JSONObject(receipt), uri) }
                            notice = "Saved"
                        } catch (e: kotlinx.coroutines.CancellationException) {
                            throw e
                        } catch (e: Exception) {
                            notice = e.message ?: "Could not save file"
                        } finally {
                            exporting = false
                        }
                    }
                }
            }
        }
        fun list(json: String) = (if (json.trim() == "null") JSONArray() else JSONArray(json)).let {
            (0 until it.length()).map { i -> it.getJSONObject(i) }
        }
        fun perform(action: suspend () -> Unit) {
            scope.launch {
                busy = true
                try { action() } catch (e: kotlinx.coroutines.CancellationException) { throw e }
                catch (e: Exception) { notice = e.message ?: "Operation failed" }
                finally { busy = false }
            }
        }
        suspend fun call(op: String, params: JSONObject? = null) = withContext(Dispatchers.IO) {
            requireNotNull(TransferService.sessions.value) { "Start the engine first." }
                .call(if (params == null) "GET" else "POST", op, params?.toString().orEmpty())
        }
        suspend fun queueAction(job: JSONObject, action: String) {
            call("queue", JSONObject().put("id", job.getString("id")).put("action",action))
        }
        suspend fun refresh() {
            val info = JSONObject(call("status"))
            status = info.optString("address") + "\n" + info.optString("fingerprint")
            trustedPeers = list(call("peers"))
            inbox = list(call("inbox")).asReversed()
            queue = list(call("queue")).asReversed()
        }
        LaunchedEffect(listening) {
            if (!listening) { status = ""; trustedPeers = emptyList(); recipient = null; pinConfirmed = false; revokeTarget = null; editTarget = null }
            else if (!busy) try { refresh() }
            catch (e: kotlinx.coroutines.CancellationException) { throw e }
            catch (e: Exception) { notice = e.message ?: "Refresh once the engine starts." }
        }
        val queueActive = queue.any { it.optString("status") in setOf("queued", "sending") }
        LaunchedEffect(foreground, listening, busy, queueActive) {
            // Snapshot polling is read-only, foreground-only and limited to active jobs.
            // It never refreshes or replaces the chosen device while the user is sharing.
            if (foreground && listening && !busy && queueActive) {
                var interval = if (queue.any { it.optString("status") == "sending" }) 750L else 2000L
                while (true) {
                    delay(interval)
                    if (busy || !foreground || !listening) break
                    try {
                        val updated = list(call("queue")).asReversed()
                        if (busy || !foreground || !listening) break
                        queue = updated
                        if (updated.none { it.optString("status") in setOf("queued", "sending") }) break
                        interval = if (updated.any { it.optString("status") == "sending" }) 750L else 2000L
                    } catch (e: kotlinx.coroutines.CancellationException) {
                        throw e
                    } catch (_: Exception) {
                        interval = (interval * 2).coerceAtMost(4000L)
                    }
                }
            }
        }
        Box(Modifier.fillMaxSize().safeDrawingPadding(), contentAlignment=Alignment.TopCenter) {
        Column(Modifier.widthIn(max=640.dp).fillMaxWidth().verticalScroll(rememberScrollState()).padding(horizontal=18.dp, vertical=12.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp)) {
            ShareHeader(listening)
            if (serviceError.isNotBlank()) Text(serviceError, color = MaterialTheme.colorScheme.error)
            if (notice.isNotBlank()) Text(notice)
            TextButton(onClick={settingsOpen=!settingsOpen}) {
                Text(if (settingsOpen) "Hide connection settings" else "Connection settings")
            }
            if (settingsOpen) {
            OutlinedTextField(name, {name=it}, label={Text("This device’s name")}, singleLine=true)
            OutlinedTextField(listen, {listen=it}, label={Text("Listen address")}, singleLine=true)
            Text("Loopback is private to this phone. Enter the phone’s private LAN or VPN address and port to receive from another device. Android can stop background transfers. Reopen the app to restart them.")
            }
            Row(horizontalArrangement=Arrangement.spacedBy(4.dp)) {
                if (!listening) Button(enabled=!busy, onClick={ perform {
                    startForegroundService(Intent(this@MainActivity, TransferService::class.java)
                        .setAction(TransferService.START).putExtra("listen",listen.trim()).putExtra("name",name.trim()))
                    for (attempt in 0..20) {
                        try { refresh(); break } catch (e: Exception) {
                            if (e is kotlinx.coroutines.CancellationException || attempt == 20) throw e
                            kotlinx.coroutines.delay(100)
                        }
                    }
                }}) { Text("Start sharing") }
                if (listening) OutlinedButton(enabled=!busy,onClick={ perform { refresh() }}) { Text("Refresh") }
                if (listening) OutlinedButton(enabled=!busy,onClick={ perform {
                    stopService(Intent(this@MainActivity,TransferService::class.java))
                    status=""
                }}) { Text("Stop") }
            }
            if(settingsOpen && status.isNotBlank()){
                Text(status)
                TextButton(onClick={ clipboard.setPrimaryClip(ClipData.newPlainText("Device address and fingerprint",status)) }) { Text("Copy pairing details") }
            }
            SectionHeading("Your devices", "Trusted devices can receive queued transfers. Reachability is checked when sending.")
            if (trustedPeers.isEmpty()) {
                Card(Modifier.fillMaxWidth(), colors=CardDefaults.cardColors(containerColor=MaterialTheme.colorScheme.primaryContainer)) {
                    Text(if (listening) "No trusted devices yet. Find nearby devices or verify a pairing card below."
                        else "Start sharing, then choose or pair a destination.", Modifier.padding(16.dp))
                }
            }
            BoxWithConstraints(Modifier.fillMaxWidth()) {
                val columns = if (maxWidth < 340.dp) 1 else 2
                Column(verticalArrangement=Arrangement.spacedBy(8.dp)) {
                    for (batch in trustedPeers.chunked(columns)) {
                        Row(horizontalArrangement=Arrangement.spacedBy(8.dp)) {
                            for (saved in batch) {
                                val target = saved.getString("name")
                                DeviceTile(target, destinationTrusted && target == destination, !busy && listening, Modifier.weight(1f)) {
                                    recipient = Recipient(target, saved.getString("fingerprint"))
                                }
                            }
                            repeat(columns - batch.size) { Spacer(Modifier.weight(1f)) }
                        }
                    }
                }
            }
            SectionHeading("Send", if (destinationTrusted) "Destination: $destination" else "Select a trusted device to queue a transfer.")
            OutlinedTextField(sharedText,{sharedText=it}, modifier=Modifier.fillMaxWidth(), label={Text("Text or link")})
            Row(horizontalArrangement=Arrangement.spacedBy(8.dp)) {
                OutlinedButton(onClick={pick.launch(arrayOf("*/*"))}) {Text("Choose files")}
                TextButton(onClick={ sharedText=clipboard.primaryClip?.getItemAt(0)?.text?.toString()?.take(16_384).orEmpty() }) {Text("Paste clipboard")}
            }
            if(sharedUris.isNotEmpty()) Text("${sharedUris.size} documents selected")
            Button(enabled=!busy && listening && destinationTrusted && (sharedText.isNotBlank() || sharedUris.isNotEmpty()),onClick={
                val chosen = recipient
                val revision = shareRevision
                val docs = sharedUris
                val msg = sharedText
                perform {
                    val selected = requireNotNull(chosen) { "Select a trusted destination" }
                    require(selected.pin.isNotEmpty() && trustedPeers.any {
                        it.optString("name") == selected.name && it.optString("fingerprint") == selected.pin
                    }) { "Select a trusted destination" }
                    val target = selected.name
                    val pin = selected.pin
                    if (docs.isNotEmpty()) {
                        val names = withContext(Dispatchers.IO) { stageDocuments(docs) }
                        call("send",JSONObject().put("peer",target).put("target_fingerprint",pin).put("kind","file").put("paths",JSONArray(names)))
                        if (shareRevision == revision && sharedUris == docs) sharedUris = emptyList()
                    }
                    if (msg.isNotBlank()) {
                        call("send",JSONObject().put("peer",target).put("target_fingerprint",pin).put("kind","text").put("text",msg))
                        if (shareRevision == revision && sharedText == msg) sharedText = ""
                    }
                    if (shareRevision == revision) {
                        notice = "Queued for $target"
                        if (sharedUris.isEmpty() && sharedText.isBlank()) discardExternalIntent()
                    }
                    refresh()
                }
            }) { Text("Queue transfer") }
            if (sharedText.isNotBlank() || sharedUris.isNotEmpty()) {
                TextButton(enabled = !busy, onClick = {
                    shareRevision++
                    sharedUris = emptyList()
                    sharedText = ""
                    recipient = null
                    // Avoid reviving a canceled external draft on activity recreation.
                    discardExternalIntent()
                    notice = "Draft cleared"
                }) { Text("Clear draft") }
            }
            if (destinationTrusted && listening) {
                TextButton(onClick = {
                    clipboardOpen = !clipboardOpen
                    if (!clipboardOpen) clipboardPreview = null
                }, enabled = !busy) { Text(if (clipboardOpen) "Hide one-time clipboard sharing" else "One-time clipboard sharing") }
                if (clipboardOpen) {
                    Text("Offer the text above for $destination to retrieve once within a minute. Pulling an offer shows a preview without changing your clipboard.",
                        style = MaterialTheme.typography.bodySmall)
                    TextButton(enabled = !busy && foreground && sharedText.isNotBlank(), onClick = {
                        val chosen = recipient ?: return@TextButton
                        val text = sharedText
                        if (text.toByteArray(Charsets.UTF_8).size > 65_536) notice = "One-time offers are limited to 64 KiB of text."
                        else clipboardConsent = ClipboardDraft(chosen, text, shareRevision)
                    }) { Text("Offer composer text") }
                    TextButton(enabled = !busy && foreground, onClick = {
                        val chosen = recipient ?: return@TextButton
                        val engine = session ?: return@TextButton
                        val generation = foregroundGeneration
                        val revision = shareRevision
                        clipboardPreview = null
                        perform {
                            val text = withContext(Dispatchers.IO) { engine.pullClipboard(chosen.name, chosen.pin) }
                            if (foreground && foregroundGeneration == generation && clipboardOpen &&
                                recipient == chosen && shareRevision == revision && TransferService.sessions.value === engine) {
                                clipboardPreview = ClipboardPreview(chosen, text)
                                notice = "Offer received. Nothing was copied."
                            }
                        }
                    }) { Text("Pull offered text") }
                    clipboardPreview?.takeIf { foreground && it.recipient == recipient }?.let { preview ->
                        Card(Modifier.fillMaxWidth()) {
                            Column(Modifier.padding(12.dp)) {
                                Text("From ${preview.recipient.name}", style = MaterialTheme.typography.titleSmall)
                                Text(preview.text.take(2_048), maxLines = 8, overflow = TextOverflow.Ellipsis)
                                if (preview.text.length > 2_048) Text("Preview shortened. Copy includes the full text.", style = MaterialTheme.typography.bodySmall)
                                TextButton(onClick = {
                                    if (foreground && recipient == preview.recipient) {
                                        val clip = ClipData.newPlainText("One-time clipboard text", preview.text)
                                        // Avoid exposing received text in Android's clipboard overlay.
                                        clip.description.extras = android.os.PersistableBundle().apply {
                                            putBoolean("android.content.extra.IS_SENSITIVE", true)
                                        }
                                        clipboard.setPrimaryClip(clip)
                                        clipboardPreview = null
                                        notice = "Copied offered text."
                                    }
                                }) { Text("Copy full text") }
                                TextButton(onClick = { clipboardPreview = null }) { Text("Dismiss preview") }
                            }
                        }
                    }
                }
            }
            clipboardConsent?.let { draft ->
                AlertDialog(onDismissRequest = { clipboardConsent = null },
                    title = { Text("Offer text to ${draft.recipient.name}?") },
                    text = { Text("Only this trusted device can retrieve the text. This replaces any current offer; it does not send your files or copy text to the other device automatically.") },
                    confirmButton = { TextButton(enabled = !busy && foreground && destinationTrusted &&
                        draft.recipient == recipient && draft.revision == shareRevision && draft.text == sharedText, onClick = {
                        val engine = session ?: return@TextButton
                        clipboardConsent = null
                        perform {
                            val json = withContext(Dispatchers.IO) { JSONObject(engine.offerClipboard(draft.recipient.name, draft.recipient.pin, draft.text)) }
                            val receipt = ClipboardReceipt(json.getString("offer_id"), draft.recipient, Instant.parse(json.getString("expires")))
                            if (TransferService.sessions.value === engine) {
                                clipboardReceipt = receipt
                                notice = "One-time offer created for ${draft.recipient.name}."
                            }
                        }
                    }) { Text("Create offer") } },
                    dismissButton = { TextButton(onClick = { clipboardConsent = null }) { Text("Back") } })
            }
            clipboardReceipt?.let { active ->
                Text("One-time offer for ${active.recipient.name}", style = MaterialTheme.typography.titleSmall)
                TextButton(enabled = !busy && listening, onClick = {
                    val engine = session ?: return@TextButton
                    perform {
                        val cancelled = withContext(Dispatchers.IO) { engine.cancelClipboardOffer(active.id) }
                        if (clipboardReceipt == active) clipboardReceipt = null
                        notice = if (cancelled) "Offer cancelled." else "Offer no longer available. It may have expired, been replaced, or already been retrieved."
                    }
                }) { Text("Cancel offer") }
            }
            for (saved in trustedPeers.filter { destinationTrusted && it.optString("name") == destination }) {
                Row(horizontalArrangement=Arrangement.spacedBy(8.dp)) {
                    TextButton(enabled=!busy, onClick={
                        val granted = saved.optJSONObject("permissions")
                        editFiles = granted?.optBoolean("files") ?: true
                        editText = granted?.optBoolean("text") ?: true
                        editClipboard = granted?.optBoolean("clipboard") ?: true
                        editTarget = saved
                    }) { Text("Permissions") }
                    TextButton(enabled=!busy, onClick={revokeTarget = saved}) { Text("Revoke") }
                }
            }
            editTarget?.let { target ->
                AlertDialog(onDismissRequest={editTarget=null}, title={Text("Receive permissions")},
                    text={Column {
                        Text(target.getString("name"))
                        Text(target.getString("fingerprint"))
                        FilterChip(editFiles, {editFiles=!editFiles}, label={Text("Files")})
                        FilterChip(editText, {editText=!editText}, label={Text("Text")})
                        FilterChip(editClipboard, {editClipboard=!editClipboard}, label={Text("Clipboard")})
                    }},
                    confirmButton={TextButton(enabled=!busy && listening, onClick={
                        val permissions = JSONObject().put("files",editFiles).put("text",editText).put("clipboard",editClipboard)
                        val request = JSONObject().put("name",target.getString("name"))
                            .put("fingerprint",target.getString("fingerprint")).put("permissions",permissions)
                            .put("require_existing",true)
                        editTarget=null
                        perform { call("peers",request); refresh() }
                    }) {Text("Save permissions")}},
                    dismissButton={TextButton(onClick={editTarget=null}) {Text("Cancel")}})
            }
            revokeTarget?.let { target ->
                val alias = target.getString("name")
                val pin = target.getString("fingerprint")
                AlertDialog(onDismissRequest={revokeTarget=null}, title={Text("Remove trust for $alias?")},
                    text={Text("This removes trust only for this saved fingerprint:\n$pin")},
                    confirmButton={TextButton(enabled=!busy && listening, onClick={
                        revokeTarget=null
                        perform {
                            call("revoke",JSONObject().put("name",alias).put("fingerprint",pin).put("require_existing",true))
                            if(peer==alias) peer=""
                            if (recipient == Recipient(alias, pin)) recipient = null
                            refresh()
                        }
                    }) {Text("Remove trust")}},
                    dismissButton={TextButton(onClick={revokeTarget=null}) {Text("Cancel")}})
            }
            TextButton(onClick={
                candidates = emptyList()
                searchNumber++
                lan.start({ candidates = it }, { notice = it })
            }) { Text("Find nearby devices") }
            if (candidates.isNotEmpty()) Text("Nearby · not verified")
            for (candidate in candidates.take(12)) {
                TextButton(onClick={
                    invalidateCard()
                    peer = candidate.label
                    pairingOpen = true
                    address = candidate.address
                    fingerprint = ""
                    pinConfirmed = false
                }) { Text(candidate.label + " · " + candidate.address) }
            }
            TextButton(onClick={
                invalidateCard()
                pairingOpen = !pairingOpen
            }) { Text(if (pairingOpen) "Hide pairing" else "Pair a device") }
            if (pairingOpen) {
            TextButton(enabled=!busy && !readingQr && pendingQr == null, onClick={
                invalidateCard()
                pairCardText = ""
                peer = ""
                address = ""
                fingerprint = ""
                notice = ""
                pendingQr = cardRevision
                try {
                    choosePairQr.launch("image/png")
                } catch (_: android.content.ActivityNotFoundException) {
                    pendingQr = null
                    notice = "No image picker is available. Paste the pairing card text instead."
                }
            }) { Text(if (readingQr) "Reading QR image…" else "Choose QR image") }
            OutlinedTextField(pairCardText, { invalidateCard(); pairCardText = it.take(1024) },
                label = { Text("Pairing card text (optional)") })
            TextButton(enabled=!busy && pairCardText.isNotBlank(), onClick={
                invalidateCard()
                val revision = cardRevision
                val card = pairCardText
                perform {
                    val preview = withContext(Dispatchers.IO) { JSONObject(Bindings.inspectPairCard(card.trim())) }
                    if (pairingOpen && cardRevision == revision) cardPreview = preview
                }
            }) { Text("Preview card") }
            cardPreview?.let { card ->
                Text("Unverified pairing card")
                Text(card.getString("name") + " · " + card.getString("address"))
                Text(card.getString("fingerprint"))
                TextButton(onClick={
                    peer = card.getString("name")
                    address = card.getString("address")
                    fingerprint = card.getString("fingerprint")
                    pinConfirmed = false
                    cardPreview = null
                }) { Text("Use these details") }
            }
            OutlinedTextField(peer,{invalidateCard(); peer=it},label={Text("Peer name")},singleLine=true)
            OutlinedTextField(address,{invalidateCard(); address=it},label={Text("Peer host and port")},singleLine=true)
            OutlinedTextField(fingerprint,{invalidateCard(); fingerprint=it},label={Text("Verified full fingerprint")})
            Text("Let this new peer send", style=MaterialTheme.typography.titleSmall)
            Row(horizontalArrangement=Arrangement.spacedBy(4.dp)) {
                FilterChip(allowFiles,{allowFiles=!allowFiles; pinConfirmed=false},label={Text("Files")})
                FilterChip(allowText,{allowText=!allowText; pinConfirmed=false},label={Text("Text")})
                FilterChip(allowClipboard,{allowClipboard=!allowClipboard; pinConfirmed=false},label={Text("Clipboard")})
            }
            trustedPeers.firstOrNull { it.optString("name") == peer.trim() }?.let { saved ->
                val granted = saved.optJSONObject("permissions")
                val labels = listOf("files" to "Files", "text" to "Text", "clipboard" to "Clipboard")
                    .filter { (key, _) -> granted?.optBoolean(key) ?: true }.joinToString { it.second }
                Text("Currently trusted fingerprint: ${saved.optString("fingerprint")}")
                Text("Currently allowed to send: ${labels.ifEmpty { "Nothing" }}")
            }
            Row {
                Checkbox(checked=pinConfirmed, enabled=!readingQr && pendingQr == null, onCheckedChange={pinConfirmed=it})
                Text("I compared the full fingerprint with the other device through a trusted channel.")
            }
            Button(enabled=!busy && !readingQr && pendingQr == null && listening && pinConfirmed && peer.isNotBlank() && peer.trim() !in peers && address.isNotBlank() && fingerprint.trim().matches(Regex("[0-9a-fA-F]{64}")),
                onClick={perform {
                    val permissions = JSONObject().put("files",allowFiles).put("text",allowText).put("clipboard",allowClipboard)
                    call("peers",JSONObject().put("name",peer.trim()).put("address",address.trim()).put("fingerprint",fingerprint.trim()).put("permissions",permissions).put("require_new",true))
                    pinConfirmed = false
                    refresh()
                }}) { Text("Trust verified peer") }
            if (peer.trim() in peers) Text("This alias is already trusted. Use Permissions above to edit it.")
            }
            HorizontalDivider()
            if (Build.VERSION.SDK_INT >= 33 &&
                checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
                TextButton(onClick={ askNotifications.launch(Manifest.permission.POST_NOTIFICATIONS) }) {
                    Text("Enable transfer notifications")
                }
            }
            Text("Queue",style=MaterialTheme.typography.titleLarge)
            for (job in queue.take(30)) {
                val stage=job.optString("status")
                val stateLabel = when (stage) {
                    "queued" -> "Queued"
                    "sending" -> "In progress"
                    "complete" -> "Transfer complete"
                    "paused" -> "Paused"
                    "failed" -> "Failed"
                    "cancelled" -> "Cancelled"
                    else -> stage
                }
                Text(job.optString("peer") + " · " + stateLabel)
                job.optString("error").takeIf { it.isNotBlank() }?.let {
                    Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
                }
                if (stage == "sending") TransferProgress(job.optJSONObject("progress"))
                Row(horizontalArrangement=Arrangement.spacedBy(8.dp)) {
                    if(stage == "sending" || stage == "queued" || stage == "paused")
                        TextButton(enabled=!busy && listening,onClick={perform{ queueAction(job,"cancel"); refresh() }}) { Text("Cancel") }
                    if(stage == "failed" || stage == "cancelled")
                        TextButton(enabled=!busy && listening,onClick={perform{ queueAction(job,"retry"); refresh() }}) { Text("Retry") }
                    if(stage == "queued")
                        TextButton(enabled=!busy && listening,onClick={perform{ queueAction(job,"prioritize"); refresh() }}) { Text("Prioritize") }
                }
                if(stage == "sending" || stage == "queued")
                    TextButton(enabled=!busy && listening,onClick={perform{ queueAction(job,"pause"); refresh() }}) { Text("Pause") }
                if(stage == "paused")
                    TextButton(enabled=!busy && listening,onClick={perform{ queueAction(job,"resume"); refresh() }}) { Text("Resume") }
            }
            Text("Inbox",style=MaterialTheme.typography.titleLarge)
            for (item in inbox.take(30)) {
                Text(item.optString("name") + " · " + item.optLong("size") + " bytes")
                Row(horizontalArrangement=Arrangement.spacedBy(8.dp)) {
                    TextButton(enabled = !busy && !exporting && pendingExport == null, onClick = {
                        if (!busy && !exporting && pendingExport == null) {
                            pendingExport = item.toString()
                            try { export.launch(item.optString("name", "received-file")) }
                            catch (_: Exception) {
                                pendingExport = null
                                notice = "Could not open the system file picker."
                            }
                        }
                    }) { Text("Save as…") }
                    if (item.optString("kind") in setOf("text","clipboard","url"))
                        TextButton(enabled=!busy,onClick={perform {
                            val content=withContext(Dispatchers.IO) { inboxFile(item.optString("path")).inputStream().use { stream ->
                                val bytes = java.io.ByteArrayOutputStream()
                                val buffer = ByteArray(4096)
                                while (true) {
                                    val n = stream.read(buffer)
                                    if (n < 0) break
                                    require(bytes.size() + n <= 1_048_576) { "Clipboard item too large." }
                                    bytes.write(buffer, 0, n)
                                }
                                bytes.toByteArray().toString(Charsets.UTF_8)
                            } }
                            clipboard.setPrimaryClip(ClipData.newPlainText("Received text",content))
                            notice="Copied"
                        }}) { Text("Copy") }
                }
            }
        }
        }
    }
}

@Composable
private fun TransferProgress(progress: JSONObject?) {
    val total = progress?.optLong("total_bytes", -1) ?: -1
    val streamed = progress?.optLong("streamed_bytes", -1) ?: -1
    val phase = progress?.optString("phase")
    val hasEstimate = phase == "streaming" && total > 0 && streamed >= 0 && streamed < total
    val label = when {
        phase == "preparing" -> "Preparing transfer"
        phase == "awaiting_receipt" || (phase == "streaming" && total > 0 && streamed == total) ->
            "Confirming receipt"
        hasEstimate -> "${(100.0 * streamed / total).toInt().coerceAtMost(99)}% streamed. Delivery not confirmed."
        else -> "Sending. Delivery not confirmed."
    }
    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Text(label, style = MaterialTheme.typography.bodySmall)
        if (hasEstimate) {
            val percent = (100.0 * streamed / total).toInt().coerceAtMost(99)
            LinearProgressIndicator(progress = { percent / 100f }, modifier = Modifier.fillMaxWidth())
            val seconds = (progress?.opt("eta_seconds") as? Number)?.toDouble()
            if (seconds != null && seconds.isFinite() && seconds > 0 && seconds <= 24 * 60 * 60) {
                val rounded = kotlin.math.ceil(seconds).toInt()
                val duration = when {
                    rounded < 60 -> "$rounded s"
                    rounded < 3600 -> "${(rounded + 59) / 60} min"
                    else -> "${(rounded + 3599) / 3600} hr"
                }
                Text("About $duration left to stream", style = MaterialTheme.typography.bodySmall)
            }
        } else {
            LinearProgressIndicator(modifier = Modifier.fillMaxWidth())
        }
    }
}

@Composable
private fun ShareHeader(listening: Boolean) {
    val accent = MaterialTheme.colorScheme.primary
    Surface(Modifier.fillMaxWidth(), shape=RoundedCornerShape(25.dp),
        color=MaterialTheme.colorScheme.primaryContainer) {
        Box {
            Canvas(Modifier.matchParentSize()) {
                val point = Offset(size.width * 0.87f, size.height * 0.42f)
                for (radius in listOf(0.36f, 0.54f, 0.72f)) {
                    drawCircle(accent.copy(alpha=0.15f), size.height * radius, point, style=Stroke(1.dp.toPx()))
                }
            }
            Column(Modifier.padding(20.dp), verticalArrangement=Arrangement.spacedBy(6.dp)) {
                Text("DEVICE SHARE", style=MaterialTheme.typography.labelMedium, color=accent)
                Text("Share nearby", style=MaterialTheme.typography.headlineMedium,
                    color=MaterialTheme.colorScheme.onPrimaryContainer)
                Text(if (listening) "Sharing is on" else "Sharing is off", color=MaterialTheme.colorScheme.onPrimaryContainer)
            }
        }
    }
}

@Composable
private fun SectionHeading(title: String, detail: String) {
    Column(verticalArrangement=Arrangement.spacedBy(3.dp)) {
        Text(title, style=MaterialTheme.typography.titleLarge)
        Text(detail, style=MaterialTheme.typography.bodySmall, color=MaterialTheme.colorScheme.onSurfaceVariant)
    }
}

@Composable
private fun DeviceTile(name: String, selected: Boolean, enabled: Boolean, modifier: Modifier, onSelect: () -> Unit) {
    val scheme = MaterialTheme.colorScheme
    val shape = RoundedCornerShape(18.dp)
    Surface(modifier.clip(shape).selectable(selected=selected, enabled=enabled, role=Role.RadioButton, onClick=onSelect),
        shape=shape, color=if (selected) scheme.primaryContainer else scheme.surfaceVariant) {
        Column(Modifier.padding(12.dp), horizontalAlignment=Alignment.CenterHorizontally,
            verticalArrangement=Arrangement.spacedBy(5.dp)) {
            Surface(shape=CircleShape, color=scheme.surface) {
                Box(Modifier.size(38.dp), contentAlignment=Alignment.Center) {
                    Text(name.trim().take(1).uppercase(), style=MaterialTheme.typography.titleMedium, color=scheme.primary)
                }
            }
            Text(name, maxLines=2, overflow=TextOverflow.Ellipsis, textAlign=TextAlign.Center,
                style=MaterialTheme.typography.titleSmall)
            Text(if (selected) "Selected · trusted" else "Trusted", style=MaterialTheme.typography.labelSmall)
        }
    }
}
