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
import android.os.ParcelFileDescriptor
import android.os.SystemClock
import android.provider.DocumentsContract
import android.system.Os
import android.system.OsConstants
import android.provider.OpenableColumns
import androidx.activity.ComponentActivity
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.compose.setContent
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.toggleable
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
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import bindings.Bindings
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.security.MessageDigest
import java.time.Instant
import java.util.Locale
import java.util.UUID

class MainActivity : ComponentActivity() {
    private data class Recipient(val name: String, val pin: String)
    private data class ClipboardDraft(
        val engine: bindings.Session, val recipient: Recipient, val text: String,
        val format: String, val size: Int, val digest: String,
        val selection: Long, val revision: Long, val epoch: Long,
    )
    private data class ClipboardReceipt(val id: String, val recipient: Recipient, val expires: Instant)
    private data class PrivateImageRequest(val engine: bindings.Session, val revision: Int)
    private data class PrivateImageSelection(val request: PrivateImageRequest, val uri: Uri)
    private data class PNGOfferRequest(
        val engine: bindings.Session,
        val recipient: Recipient,
        val selection: Long,
        val share: Long,
    )
    private data class PNGOfferSelection(val request: PNGOfferRequest, val uri: Uri)
    private data class PNGOfferDraft(
        val request: PNGOfferRequest,
        val epoch: Long,
        val label: String,
        val bytes: ByteArray,
        val digest: String,
        val width: Int,
        val height: Int,
    )
    private var dropPNGOfferReview: (() -> Unit)? = null
    private var selectedRecipient by mutableStateOf<Recipient?>(null)
    private var selectionEpoch by mutableLongStateOf(0)
    private var clipboardUiEpoch by mutableLongStateOf(0)
    private var recipient: Recipient?
        get() = selectedRecipient
        set(value) {
            if (value != selectedRecipient) {
                selectedRecipient = value
                selectionEpoch++
            }
        }

    private data class RichClipboardPreview(
        val engine: bindings.Session,
        val recipient: Recipient,
        val selectionEpoch: Long,
        val shareRevision: Long,
        val uiEpoch: Long,
        val expires: Long,
        val payload: bindings.ClipboardPreview,
    )
    private data class PNGSaveSelection(val preview: RichClipboardPreview, val uri: Uri)
    private var shareRevision by mutableLongStateOf(0)
    private var clipboardSaveJob: Job? = null
    private var sharedUris by mutableStateOf<List<Uri>>(emptyList())
    private val lan by lazy { LanDiscovery(requireNotNull(getSystemService(NsdManager::class.java))) }
    private var sharedText by mutableStateOf("")
    private var foreground by mutableStateOf(false)
    private var privatePairResumed by mutableStateOf(false)
    private var privatePairEpoch = 0L
    private var closePrivatePairing: (() -> Unit)? = null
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

    override fun onResume() {
        super.onResume()
        privatePairResumed = true
    }

    override fun onPause() {
        privatePairEpoch++
        clipboardUiEpoch++
        clipboardSaveJob?.cancel()
        dropPNGOfferReview?.invoke()
        privatePairResumed = false
        closePrivatePairing?.invoke()
        super.onPause()
    }

    override fun onStop() {
        foreground = false
        lan.stop()
        super.onStop()
    }

    private suspend fun readPNGOfferSelection(
        selection: PNGOfferSelection,
        epoch: Long,
    ): PNGOfferDraft {
        val uri = selection.uri
        require(uri.scheme == "content")
        val allocation = ByteArray((8 shl 20) + 1)
        var payload: ByteArray? = null
        try {
            val size = requireNotNull(contentResolver.openInputStream(uri)).use { input ->
                var count = 0
                while (count < allocation.size) {
                    currentCoroutineContext().ensureActive()
                    val n = input.read(allocation, count, minOf(64 shl 10, allocation.size - count))
                    if (n < 0) break
                    require(n > 0)
                    count += n
                }
                count
            }
            require(ClipboardImageIntegrity.validSize(size.toLong()))
            val bytes = allocation.copyOf(size)
            payload = bytes
            // Pure verification using the same decoder and limits as the sender.
            val meta = JSONObject(Bindings.inspectClipboardPNG(bytes))
            val digest = meta.getString("digest")
            val width = meta.getInt("width")
            val height = meta.getInt("height")
            require(ClipboardImageIntegrity.matches(bytes, meta.getLong("size"), digest) &&
                width in 1..4096 && height in 1..4096 && width.toLong() * height <= (8L shl 20))
            val display = runCatching {
                contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use {
                    if (it.moveToFirst()) it.getString(0) else null
                }
            }.getOrNull().orEmpty()
            val label = display.asSequence().filterNot {
                Character.isISOControl(it) || Character.getType(it) == Character.FORMAT.toInt()
            }.take(100).joinToString("").trim().ifBlank { "Chosen PNG" }
            return PNGOfferDraft(selection.request, epoch, label, bytes, digest, width, height).also { payload = null }
        } finally {
            allocation.fill(0)
            payload?.fill(0)
        }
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

    private suspend fun saveClipboardPNG(selection: PNGSaveSelection, current: () -> Boolean) =
        withContext(Dispatchers.IO) {
            val (preview, uri) = selection
            require(uri.scheme == "content" && DocumentsContract.isDocumentUri(this@MainActivity, uri))
            fun requireLivePeer() {
                val peers = JSONArray(preview.engine.call("GET", "peers", ""))
                require((0 until peers.length()).any { i ->
                    val peer = peers.getJSONObject(i)
                    peer.optString("name") == preview.recipient.name &&
                        peer.optString("fingerprint") == preview.recipient.pin &&
                        (peer.optJSONObject("permissions")?.optBoolean("clipboard") ?: peer.isNull("permissions"))
                })
            }
            val payload = preview.payload
            require(payload.format() == "png" && ClipboardImageIntegrity.validSize(payload.size()))
            val bytes = payload.png()
            require(ClipboardImageIntegrity.matches(bytes, payload.size(), payload.digest()))
            requireLivePeer()
            withContext(Dispatchers.Main.immediate) { require(current()) }
            // CreateDocument chooses a new target. Refuse a nonempty or
            // uninspectable descriptor and never request a truncating mode.
            val descriptor = requireNotNull(contentResolver.openFileDescriptor(uri, "rw"))
            ParcelFileDescriptor.AutoCloseOutputStream(descriptor).use { output ->
                requireLivePeer()
                withContext(Dispatchers.Main.immediate) { require(current()) }
                val status = Os.fstat(descriptor.fileDescriptor)
                require(OsConstants.S_ISREG(status.st_mode) && status.st_size == 0L &&
                    output.channel.size() == 0L)
                output.channel.position(0L)
                for (offset in bytes.indices step (64 * 1024)) {
                    currentCoroutineContext().ensureActive()
                    output.write(bytes, offset, minOf(64 * 1024, bytes.size - offset))
                }
            }
        }

    /**
     * Completed staged copies are removed; queued, active, paused, failed and
     * cancelled jobs keep their sources because they can still be retried.
     * Recent entries are left alone so an in-flight picker cannot race cleanup.
     */
    private fun stagedCleanup(jobs: List<JSONObject>, manual: Boolean): String {
        val root = File(filesDir, "outbox")
        if (!root.isDirectory) return "{}"
        val keep = JSONArray()
        for (job in jobs) {
            if (job.optString("status") == "complete") continue
            val paths = job.optJSONArray("paths") ?: continue
            for (index in 0 until paths.length()) {
                val path = paths.optString(index)
                if (path.isNotBlank()) keep.put(path)
            }
        }
        val options = JSONObject()
            .put("max_age_seconds", if (manual) 0L else 7L * 24 * 60 * 60)
            .put("max_bytes", if (manual) 0L else 512L * 1024 * 1024)
            .put("keep_latest", if (manual) 0 else 25)
            .put("min_age_seconds", if (manual) 60L else 600L)
        return Bindings.cleanupStagedFiles(root.absolutePath, keep.toString(), options.toString())
    }

    private fun describeCleanup(raw: String): String = try {
        val result = JSONObject(raw)
        val removed = result.optInt("removed_entries")
        val bytes = result.optLong("removed_bytes")
        when {
            removed == 0 -> "No staged files needed clearing."
            removed == 1 -> "Removed 1 staged folder (${formatBytes(bytes)})."
            else -> "Removed $removed staged folders (${formatBytes(bytes)})."
        }
    } catch (_: Exception) {
        "Staged files were checked."
    }

    @Composable
    private fun Screen() {
        val scope = rememberCoroutineScope()
        val session by TransferService.sessions.collectAsState()
        val listening = session != null
        val serviceError by TransferService.serviceError.collectAsState()
        var listen by remember { mutableStateOf(AppSettings.listen(this@MainActivity)) }
        var name by remember { mutableStateOf(AppSettings.name(this@MainActivity)) }
        var advertise by remember { mutableStateOf(AppSettings.advertise(this@MainActivity)) }
        var bootStart by remember { mutableStateOf(AppSettings.bootStart(this@MainActivity)) }
        var bootConsent by remember { mutableStateOf(false) }
        val bootError = AppSettings.bootError(this@MainActivity)
        var status by remember { mutableStateOf("") }
        var settingsOpen by remember { mutableStateOf(false) }
        var pairingOpen by remember { mutableStateOf(false) }
        var privatePairOpen by remember { mutableStateOf(false) }
        var scannerOpen by remember { mutableStateOf(false) }
        var notice by remember { mutableStateOf("") }
        var busy by remember { mutableStateOf(false) }
        var cleanupConfirm by remember { mutableStateOf(false) }
        var conflictPolicy by remember { mutableStateOf("reject") }
        var defaultDir by remember { mutableStateOf("") }
        var preserveTimes by remember { mutableStateOf(false) }
        var preservePermissions by remember { mutableStateOf(false) }
        var perPeerDirs by remember { mutableStateOf<Map<String, String>>(emptyMap()) }
        var configError by remember { mutableStateOf("") }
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
        var pendingPrivatePng by remember { mutableStateOf<PrivateImageRequest?>(null) }
        var readyPrivatePng by remember { mutableStateOf<PrivateImageSelection?>(null) }
        var privateSeed by remember { mutableStateOf("") }
        var readingQr by remember { mutableStateOf(false) }
        fun invalidateCard() {
            cardRevision++
            readyPrivatePng = null
            privateSeed = ""
            cardPreview = null
            pinConfirmed = false
        }
        val choosePairQr = rememberLauncherForActivityResult(ActivityResultContracts.GetContent()) { uri ->
            val revision = pendingQr
            val privateRequest = pendingPrivatePng
            pendingQr = null
            pendingPrivatePng = null
            if (privateRequest != null) {
                if (uri != null && pairingOpen && !privatePairOpen && cardRevision == privateRequest.revision &&
                    TransferService.sessions.value === privateRequest.engine) {
                    // The ActivityResult can arrive before onResume. Keep only this selected URI until resumed.
                    readyPrivatePng = PrivateImageSelection(privateRequest, uri)
                }
            } else if (uri != null && pairingOpen && revision != null && revision == cardRevision) {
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

        LaunchedEffect(readyPrivatePng, privatePairResumed) {
            val selected = readyPrivatePng ?: return@LaunchedEffect
            if (!privatePairResumed) return@LaunchedEffect
            readyPrivatePng = null
            val routedEpoch = privatePairEpoch
            fun current() = privatePairResumed && routedEpoch == privatePairEpoch &&
                pairingOpen && !privatePairOpen && cardRevision == selected.request.revision &&
                TransferService.sessions.value === selected.request.engine
            if (!current()) return@LaunchedEffect
            readingQr = true
            scope.launch {
                try {
                    val raw = withContext(Dispatchers.IO) {
                        val candidate = readPairQr(selected.uri).trim()
                        require(candidate.length in 1..1024)
                        val local = JSONObject(Bindings.inspectPrivatePairCard(candidate))
                        require(Instant.now().isBefore(Instant.parse(local.getString("expires_at"))))
                        candidate
                    }
                    if (current()) {
                        scannerOpen = false
                        privateSeed = raw
                        privatePairOpen = true
                        notice = ""
                    }
                } catch (error: kotlinx.coroutines.CancellationException) {
                    throw error
                } catch (_: Exception) {
                    if (current()) notice = "Could not read this private pairing QR. Choose the original PNG or paste card text."
                } finally {
                    readingQr = false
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
        var clipboardFormat by remember(recipient, session) { mutableStateOf("text") }
        var awaitingOfferPNG by rememberSaveable { mutableStateOf(false) }
        var pendingOfferPNG by remember { mutableStateOf<PNGOfferRequest?>(null) }
        var readyOfferPNG by remember { mutableStateOf<PNGOfferSelection?>(null) }
        var offerPNGDraft by remember { mutableStateOf<PNGOfferDraft?>(null) }
        var readingOfferPNG by remember { mutableStateOf(false) }

        fun dropPNGDraft() {
            offerPNGDraft?.bytes?.fill(0)
            offerPNGDraft = null
        }
        fun offerTargetStillSelected(request: PNGOfferRequest): Boolean =
            clipboardOpen && recipient == request.recipient && selectionEpoch == request.selection &&
                shareRevision == request.share && TransferService.sessions.value === request.engine &&
                trustedPeers.any { it.optString("name") == request.recipient.name &&
                    it.optString("fingerprint") == request.recipient.pin }
        DisposableEffect(Unit) {
            dropPNGOfferReview = { dropPNGDraft() }
            onDispose {
                dropPNGDraft()
                dropPNGOfferReview = null
            }
        }
        val pickOfferPNG = rememberLauncherForActivityResult(ActivityResultContracts.GetContent()) { uri ->
            val request = pendingOfferPNG
            pendingOfferPNG = null
            awaitingOfferPNG = false
            if (uri != null && request != null && offerTargetStillSelected(request)) {
                // Provider result can arrive before onResume. Keep only the URI
                // and original exact recipient until foreground review is possible.
                readyOfferPNG = PNGOfferSelection(request, uri)
            }
        }
        LaunchedEffect(selectionEpoch, shareRevision, session, clipboardOpen, destinationTrusted) {
            pendingOfferPNG?.let { if (!offerTargetStillSelected(it)) pendingOfferPNG = null }
            readyOfferPNG?.let { if (!offerTargetStillSelected(it.request)) readyOfferPNG = null }
            offerPNGDraft?.let { if (!offerTargetStillSelected(it.request)) dropPNGDraft() }
        }
        LaunchedEffect(readyOfferPNG, privatePairResumed, clipboardUiEpoch, selectionEpoch, shareRevision, session, clipboardOpen) {
            val selection = readyOfferPNG ?: return@LaunchedEffect
            if (!privatePairResumed) return@LaunchedEffect
            // Keep the selection key stable during the read, so Compose does
            // not cancel its own effect. Any independent scope change is inert.
            val epoch = clipboardUiEpoch
            fun live() = privatePairResumed && clipboardUiEpoch == epoch && offerTargetStillSelected(selection.request)
            if (!live()) {
                readyOfferPNG = null
                return@LaunchedEffect
            }
            readingOfferPNG = true
            var prepared: PNGOfferDraft? = null
            try {
                withContext(Dispatchers.IO) { prepared = readPNGOfferSelection(selection, epoch) }
                if (live()) {
                    dropPNGDraft()
                    offerPNGDraft = prepared
                    prepared = null
                }
            } catch (e: kotlinx.coroutines.CancellationException) {
                throw e
            } catch (_: Exception) {
                if (live()) notice = "Could not review this PNG. Choose a supported image up to 8 MiB."
            } finally {
                prepared?.bytes?.fill(0)
                if (readyOfferPNG === selection) readyOfferPNG = null
                readingOfferPNG = false
            }
        }
        fun textOfferStillSelected(draft: ClipboardDraft): Boolean =
            privatePairResumed && foreground && clipboardOpen && destinationTrusted &&
                draft.recipient == recipient && draft.selection == selectionEpoch &&
                draft.revision == shareRevision && draft.epoch == clipboardUiEpoch &&
                draft.text == sharedText && draft.format == clipboardFormat &&
                TransferService.sessions.value === draft.engine &&
                trustedPeers.any { it.optString("name") == draft.recipient.name &&
                    it.optString("fingerprint") == draft.recipient.pin }
        LaunchedEffect(foreground, privatePairResumed, clipboardOpen, destinationTrusted,
            session, selectionEpoch, shareRevision, clipboardUiEpoch, clipboardFormat) {
            clipboardConsent?.let { if (!textOfferStillSelected(it)) clipboardConsent = null }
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
        var richPreview by remember { mutableStateOf<RichClipboardPreview?>(null) }
        // The callback fence can survive recreation; PNG bytes and URIs cannot.
        var awaitingPNG by rememberSaveable { mutableStateOf(false) }
        var pendingPNG by remember { mutableStateOf<RichClipboardPreview?>(null) }
        var readyPNG by remember { mutableStateOf<PNGSaveSelection?>(null) }
        var savingPNG by remember { mutableStateOf(false) }
        fun stillSelected(preview: RichClipboardPreview): Boolean =
            clipboardOpen && recipient == preview.recipient && selectionEpoch == preview.selectionEpoch &&
                shareRevision == preview.shareRevision && TransferService.sessions.value === preview.engine &&
                SystemClock.elapsedRealtime() < preview.expires &&
                trustedPeers.any { it.optString("name") == preview.recipient.name &&
                    it.optString("fingerprint") == preview.recipient.pin }

        val savePNG = rememberLauncherForActivityResult(ActivityResultContracts.CreateDocument("image/png")) { uri ->
            val preview = pendingPNG
            awaitingPNG = false
            pendingPNG = null
            if (uri != null) {
                if (preview == null || !stillSelected(preview)) notice = "The PNG selection expired. Nothing was saved."
                else readyPNG = PNGSaveSelection(preview, uri)
            }
        }
        LaunchedEffect(clipboardUiEpoch, selectionEpoch, shareRevision, session, clipboardOpen, destinationTrusted) {
            richPreview?.let { if (it.uiEpoch != clipboardUiEpoch || !stillSelected(it)) richPreview = null }
            pendingPNG?.let { if (!stillSelected(it)) pendingPNG = null }
            readyPNG?.let { if (!stillSelected(it.preview)) readyPNG = null }
        }
        LaunchedEffect(richPreview, pendingPNG, readyPNG) {
            val shown = richPreview
            val ticket = pendingPNG
            val ready = readyPNG
            val value = shown ?: ticket ?: ready?.preview ?: return@LaunchedEffect
            delay((value.expires - SystemClock.elapsedRealtime()).coerceAtLeast(0L))
            if (richPreview === shown) richPreview = null
            if (pendingPNG === ticket) pendingPNG = null
            if (readyPNG === ready) readyPNG = null
        }
        LaunchedEffect(readyPNG, privatePairResumed) {
            val selected = readyPNG ?: return@LaunchedEffect
            if (!privatePairResumed) return@LaunchedEffect
            readyPNG = null
            if (!stillSelected(selected.preview)) {
                notice = "The PNG selection expired. Nothing was saved."
                return@LaunchedEffect
            }
            val saveEpoch = clipboardUiEpoch
            fun current() = privatePairResumed && clipboardUiEpoch == saveEpoch && stillSelected(selected.preview)
            savingPNG = true
            clipboardSaveJob = scope.launch {
                try {
                    saveClipboardPNG(selected, ::current)
                    if (current()) notice = "Saved verified PNG."
                } catch (e: kotlinx.coroutines.CancellationException) {
                    throw e
                } catch (_: Exception) {
                    if (current()) notice = "Could not save the verified PNG. If the picker created a document, check it before using it."
                } finally {
                    savingPNG = false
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
            val jobs = list(call("queue")).asReversed()
            queue = jobs
            if (jobs.none { it.optString("status") in setOf("queued", "sending") }) {
                withContext(Dispatchers.IO) { runCatching { stagedCleanup(jobs, false) } }
            }
        }
        suspend fun loadConfig() {
            try {
                val config = JSONObject(call("config"))
                val receiving = config.optJSONObject("receiving") ?: JSONObject()
                conflictPolicy = receiving.optString("conflict_policy")
                    .takeIf { it in setOf("reject", "rename", "overwrite") } ?: "reject"
                defaultDir = receiving.optString("default_dir")
                preserveTimes = receiving.optBoolean("preserve_times", false)
                preservePermissions = receiving.optBoolean("preserve_permissions", false)
                val perPeer = config.optJSONObject("per_peer") ?: JSONObject()
                val folders = mutableMapOf<String, String>()
                for (peerName in perPeer.keys()) {
                    folders[peerName] = perPeer.optJSONObject(peerName)?.optString("receiving_dir").orEmpty()
                }
                perPeerDirs = folders
                configError = ""
            } catch (e: kotlinx.coroutines.CancellationException) {
                throw e
            } catch (_: Exception) {
                configError = "Receiving settings are unavailable in this engine build. Start sharing with a matching daemon."
            }
        }
        fun configureAdvertise(enabled: Boolean) {
            if (!listening) return
            runCatching {
                startService(Intent(this@MainActivity, TransferService::class.java)
                    .setAction(TransferService.CONFIGURE).putExtra("advertise", enabled))
            }
        }
        LaunchedEffect(listening) {
            if (!listening) {
                status = ""; trustedPeers = emptyList(); recipient = null; pinConfirmed = false
                revokeTarget = null; editTarget = null; scannerOpen = false; configError = ""
            } else if (!busy) try {
                refresh()
                loadConfig()
                withContext(Dispatchers.IO) { runCatching { stagedCleanup(queue, false) } }
            } catch (e: kotlinx.coroutines.CancellationException) { throw e }
            catch (e: Exception) { notice = e.message ?: "Refresh once the engine starts." }
        }
        LaunchedEffect(pairingOpen, foreground, privatePairResumed, listening) {
            if (!pairingOpen || !foreground) scannerOpen = false
            if (!pairingOpen || !privatePairResumed || !listening) privatePairOpen = false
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
                if (foreground && listening) {
                    // Recent staged entries are protected by the minimum age.
                    withContext(Dispatchers.IO) { runCatching { stagedCleanup(queue, false) } }
                }
            }
        }
        Box(Modifier.fillMaxSize().safeDrawingPadding(), contentAlignment=Alignment.TopCenter) {
        Column(Modifier.widthIn(max=640.dp).fillMaxWidth().verticalScroll(rememberScrollState()).padding(horizontal=18.dp, vertical=12.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp)) {
            ShareHeader(listening)
            if (serviceError.isNotBlank()) Text(serviceError, color = MaterialTheme.colorScheme.error,
                modifier = Modifier.semantics { liveRegion = LiveRegionMode.Polite })
            if (notice.isNotBlank()) Text(notice,
                modifier = Modifier.semantics { liveRegion = LiveRegionMode.Polite })
            TextButton(onClick={settingsOpen=!settingsOpen}) {
                Text(if (settingsOpen) "Hide connection settings" else "Connection settings")
            }
            if (settingsOpen) {
            OutlinedTextField(name, {name=it}, label={Text("This device’s name")}, singleLine=true)
            OutlinedTextField(listen, {listen=it}, label={Text("Listen address")}, singleLine=true)
            Text("Loopback is private to this phone. Enter the phone’s private LAN or VPN address and port to receive from another device. Android can stop background transfers. Reopen the app to restart them.")
            Row(Modifier.fillMaxWidth().toggleable(value = advertise, role = Role.Checkbox, onValueChange = {
                    advertise = it
                    AppSettings.setAdvertise(this@MainActivity, it)
                    configureAdvertise(it)
                }), verticalAlignment = Alignment.CenterVertically) {
                Checkbox(checked = advertise, onCheckedChange = null)
                Text("Advertise this device on the local network", modifier = Modifier.padding(start = 8.dp))
            }
            Text("Off by default. Only advertises when sharing uses an explicit private LAN or VPN address, never loopback. Nearby names are untrusted hints and grant no trust. Applies immediately while sharing is on.",
                style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            Row(Modifier.fillMaxWidth().toggleable(value = bootStart, role = Role.Checkbox, onValueChange = {
                    if (it) bootConsent = true else {
                        bootStart = false
                        AppSettings.setBootStart(this@MainActivity, false)
                    }
                }), verticalAlignment = Alignment.CenterVertically) {
                Checkbox(checked = bootStart, onCheckedChange = null)
                Text("Start sharing when this device boots", modifier = Modifier.padding(start = 8.dp))
            }
            Text("Off by default and not guaranteed. Android may refuse a dataSync service at boot (Android 15+), stop it at a time limit, or restrict it for battery. Enable battery-unrestricted use only through Android settings if you choose; the app never bypasses them.",
                style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            if (bootError.isNotBlank()) Text(bootError, color = MaterialTheme.colorScheme.error)
            }
            if (bootConsent) AlertDialog(onDismissRequest = { bootConsent = false },
                title = { Text("Start sharing at boot?") },
                text = { Text("Android may refuse to start a dataSync foreground service at boot (Android 15+), stop it after a time limit, or restrict it for battery. Sharing is not guaranteed to stay on. You can turn this off at any time.") },
                confirmButton = { TextButton(onClick = {
                    bootConsent = false
                    bootStart = true
                    AppSettings.setBootStart(this@MainActivity, true)
                }) { Text("Enable at boot") } },
                dismissButton = { TextButton(onClick = { bootConsent = false }) { Text("Cancel") } })
            Row(horizontalArrangement=Arrangement.spacedBy(4.dp)) {
                if (!listening) Button(enabled=!busy, onClick={ perform {
                    AppSettings.setListen(this@MainActivity, listen.trim())
                    AppSettings.setName(this@MainActivity, name.trim())
                    AppSettings.setAdvertise(this@MainActivity, advertise)
                    if (advertise && LanDiscovery.privateListenPort(listen.trim()) == null) {
                        notice = "LAN advertising needs an explicit private LAN or VPN address; sharing starts without it."
                    }
                    startForegroundService(Intent(this@MainActivity, TransferService::class.java)
                        .setAction(TransferService.START).putExtra("listen",listen.trim()).putExtra("name",name.trim())
                        .putExtra("advertise", advertise))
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
                    scannerOpen = false
                    status=""
                }}) { Text("Stop") }
            }
            if(settingsOpen && status.isNotBlank()){
                Text(status)
                TextButton(onClick={ clipboard.setPrimaryClip(ClipData.newPlainText("Device address and fingerprint",status)) }) { Text("Copy pairing details") }
            }
            if (listening) {
                HorizontalDivider()
                SectionHeading("Receiving settings", "Saved by the shared engine. Android can only receive into this app’s private storage; SAF folders are not supported.")
                if (configError.isNotBlank()) Text(configError, color = MaterialTheme.colorScheme.error)
                Text("When a file with the same name already exists", style = MaterialTheme.typography.titleSmall)
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    for (policy in listOf("reject" to "Reject", "rename" to "Rename", "overwrite" to "Overwrite")) {
                        FilterChip(
                            selected = conflictPolicy == policy.first,
                            onClick = { conflictPolicy = policy.first },
                            label = { Text(policy.second) },
                            modifier = Modifier.heightIn(min = 48.dp),
                        )
                    }
                }
                Text("Reject keeps both files safe. Rename adds a suffix to the incoming name. Overwrite replaces the existing local file.",
                    style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                OutlinedTextField(
                    value = defaultDir,
                    onValueChange = { defaultDir = it.take(4096) },
                    label = { Text("Default receiving folder (optional)") },
                    modifier = Modifier.fillMaxWidth(),
                    singleLine = true,
                )
                Text("Leave empty for the engine default, or enter an absolute folder inside ${filesDir.absolutePath}. Other paths are rejected. Android SAF folders cannot be used as receiving folders in this build.",
                    style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                Row(Modifier.fillMaxWidth().toggleable(value = preserveTimes, role = Role.Switch,
                        onValueChange = { preserveTimes = it }), verticalAlignment = Alignment.CenterVertically) {
                    Switch(checked = preserveTimes, onCheckedChange = null)
                    Text("Preserve file modification times", modifier = Modifier.padding(start = 8.dp))
                }
                Row(Modifier.fillMaxWidth().toggleable(value = preservePermissions, role = Role.Switch,
                        onValueChange = { preservePermissions = it }), verticalAlignment = Alignment.CenterVertically) {
                    Switch(checked = preservePermissions, onCheckedChange = null)
                    Text("Preserve file permissions when supported", modifier = Modifier.padding(start = 8.dp))
                }
                Button(enabled = !busy, onClick = {
                    val folder = defaultDir.trim()
                    val invalid = receivingDirError(folder, filesDir)
                    if (invalid != null) {
                        notice = invalid
                    } else perform {
                        call("config", JSONObject().put("receiving", JSONObject()
                            .put("conflict_policy", conflictPolicy)
                            .put("default_dir", folder)
                            .put("preserve_times", preserveTimes)
                            .put("preserve_permissions", preservePermissions)))
                        loadConfig()
                        notice = "Receiving settings saved."
                    }
                }) { Text("Save receiving settings") }
                Text("Per-device receiving folders", style = MaterialTheme.typography.titleSmall)
                if (trustedPeers.isEmpty()) Text("Trust a device to set its own receiving folder.", style = MaterialTheme.typography.bodySmall)
                for (saved in trustedPeers) {
                    val peerName = saved.optString("name")
                    OutlinedTextField(
                        value = perPeerDirs[peerName].orEmpty(),
                        onValueChange = { perPeerDirs = perPeerDirs + (peerName to it.take(4096)) },
                        label = { Text("Receiving folder for $peerName (optional)") },
                        modifier = Modifier.fillMaxWidth(),
                        singleLine = true,
                    )
                    TextButton(enabled = !busy, onClick = {
                        val folder = perPeerDirs[peerName].orEmpty().trim()
                        val invalid = receivingDirError(folder, filesDir)
                        if (invalid != null) {
                            notice = invalid
                        } else perform {
                            call("config", JSONObject().put("per_peer",
                                JSONObject().put(peerName, JSONObject().put("receiving_dir", folder))))
                            loadConfig()
                            notice = "Receiving folder saved for $peerName."
                        }
                    }) { Text("Save folder for $peerName") }
                }
                TextButton(enabled = !busy, onClick = { perform { loadConfig() } }) { Text("Reload receiving settings") }
                HorizontalDivider()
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
            PeerBookPanel(session, foreground && privatePairResumed && listening, busy || exporting || pendingExport != null || savingPNG)
            MultiSendPanel(session, foreground && privatePairResumed && listening, busy || exporting || pendingExport != null || savingPNG)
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
                    if (!clipboardOpen) {
                        richPreview = null
                        pendingPNG = null
                        readyPNG = null
                        pendingOfferPNG = null
                        readyOfferPNG = null
                        dropPNGDraft()
                    }
                }, enabled = !busy) { Text(if (clipboardOpen) "Hide one-time clipboard sharing" else "One-time clipboard sharing") }
                if (clipboardOpen) {
                    Text("Offer composer text, HTML source, HTTP(S) URL, or selected PNG once. Pulling shows an inert preview without changing your clipboard.",
                        style = MaterialTheme.typography.bodySmall)
                    TextButton(enabled = !busy && privatePairResumed && !awaitingOfferPNG &&
                        readyOfferPNG == null && !readingOfferPNG && offerPNGDraft == null &&
                        clipboardConsent == null && !awaitingPNG && !savingPNG && !exporting, onClick = {
                        if (!privatePairResumed || !clipboardOpen || busy || awaitingOfferPNG ||
                            readyOfferPNG != null || readingOfferPNG || offerPNGDraft != null ||
                            clipboardConsent != null || awaitingPNG || savingPNG || exporting) return@TextButton
                        val chosen = recipient ?: return@TextButton
                        val engine = TransferService.sessions.value ?: return@TextButton
                        val request = PNGOfferRequest(engine, chosen, selectionEpoch, shareRevision)
                        if (!offerTargetStillSelected(request)) return@TextButton
                        pendingOfferPNG = request
                        awaitingOfferPNG = true
                        try {
                            pickOfferPNG.launch("image/png")
                        } catch (_: Exception) {
                            pendingOfferPNG = null
                            awaitingOfferPNG = false
                            notice = "No system document picker is available. No offer was created."
                        }
                    }) { Text("Choose a PNG to offer…") }
                    Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        for ((format, title) in listOf("text" to "Text", "html" to "HTML", "url" to "URL")) {
                            FilterChip(selected = clipboardFormat == format, enabled = !busy && clipboardConsent == null,
                                onClick = { clipboardFormat = format }, label = { Text(title) })
                        }
                    }
                    Text("HTML is literal source. URLs are never opened automatically.", style = MaterialTheme.typography.bodySmall)
                    TextButton(enabled = !busy && foreground && privatePairResumed && sharedText.isNotEmpty() &&
                        clipboardConsent == null && !awaitingOfferPNG && readyOfferPNG == null &&
                        !readingOfferPNG && offerPNGDraft == null && !awaitingPNG && !savingPNG && !exporting, onClick = {
                        if (busy || !privatePairResumed || !clipboardOpen || clipboardConsent != null ||
                            awaitingOfferPNG || readyOfferPNG != null || readingOfferPNG || offerPNGDraft != null ||
                            awaitingPNG || savingPNG || exporting) return@TextButton
                        val chosen = recipient ?: return@TextButton
                        val engine = TransferService.sessions.value ?: return@TextButton
                        val text = sharedText
                        try {
                            val metadata = JSONObject(Bindings.inspectClipboardText(clipboardFormat, text))
                            val draft = ClipboardDraft(engine, chosen, text, metadata.getString("format"),
                                metadata.getInt("size"), metadata.getString("digest"), selectionEpoch, shareRevision, clipboardUiEpoch)
                            if (textOfferStillSelected(draft)) clipboardConsent = draft
                        } catch (_: Exception) {
                            notice = "Use valid composer text (up to 64 KiB) or an absolute HTTP(S) URL without credentials (up to 2 KiB)."
                        }
                    }) { Text("Offer composer text") }
                    TextButton(enabled = !busy && privatePairResumed && !awaitingPNG &&
                        readyPNG == null && !savingPNG && pendingExport == null && !exporting, onClick = {
                        if (busy || !privatePairResumed || !clipboardOpen || awaitingPNG ||
                            readyPNG != null || savingPNG || pendingExport != null || exporting) return@TextButton
                        val chosen = recipient ?: return@TextButton
                        val engine = TransferService.sessions.value ?: return@TextButton
                        val selected = selectionEpoch
                        val revision = shareRevision
                        val shownAt = clipboardUiEpoch
                        richPreview = null
                        perform {
                            val payload = withContext(Dispatchers.IO) { engine.pullClipboardPreview(chosen.name, chosen.pin) }
                            val next = RichClipboardPreview(engine, chosen, selected, revision, shownAt,
                                SystemClock.elapsedRealtime() + 120_000L, payload)
                            if (privatePairResumed && clipboardUiEpoch == shownAt && stillSelected(next)) {
                                richPreview = next
                                notice = "Offer received. Nothing was copied or saved."
                            }
                        }
                    }) { Text("Preview offered PNG or text") }
                    richPreview?.takeIf { privatePairResumed && it.uiEpoch == clipboardUiEpoch && stillSelected(it) }?.let { preview ->
                        Card(Modifier.fillMaxWidth()) {
                            Column(Modifier.padding(12.dp)) {
                                Text("From ${incomingLiteral(preview.recipient.name)}", style = MaterialTheme.typography.titleSmall)
                                if (preview.payload.format() == "png") {
                                    Text("Verified PNG · ${preview.payload.width()} × ${preview.payload.height()} · ${preview.payload.size()} bytes")
                                    TextButton(enabled = !busy && !awaitingPNG && readyPNG == null && !savingPNG &&
                                        pendingExport == null && !exporting, onClick = {
                                        if (richPreview !== preview || !privatePairResumed ||
                                            preview.uiEpoch != clipboardUiEpoch || !stillSelected(preview) ||
                                            busy || awaitingPNG || readyPNG != null || savingPNG ||
                                            pendingExport != null || exporting) return@TextButton
                                        pendingPNG = preview
                                        awaitingPNG = true
                                        richPreview = null
                                        try { savePNG.launch("clipboard-image.png") }
                                        catch (_: Exception) {
                                            awaitingPNG = false
                                            pendingPNG = null
                                            notice = "No system document picker is available. Nothing was saved."
                                        }
                                    }) { Text("Save PNG…") }
                                } else {
                                    val text = preview.payload.text()
                                    val formatLabel = when (preview.payload.format()) {
                                        "html" -> "HTML source (literal)"
                                        "url" -> "HTTP(S) URL (literal)"
                                        else -> "Plain text"
                                    }
                                    Text("$formatLabel · ${preview.payload.size()} bytes")
                                    if (preview.payload.digest().isNotBlank())
                                        Text("Verified SHA-256: ${preview.payload.digest()}", style = MaterialTheme.typography.bodySmall)
                                    else Text("Legacy text offer (no declared digest).", style = MaterialTheme.typography.bodySmall)
                                    Text(incomingLiteral(text.take(2_048)), maxLines = 8, overflow = TextOverflow.Ellipsis)
                                    Text("Preview may be shortened. Copy includes the exact full text.", style = MaterialTheme.typography.bodySmall)
                                    TextButton(enabled = !busy && privatePairResumed, onClick = {
                                        if (busy || richPreview !== preview || !privatePairResumed ||
                                            preview.uiEpoch != clipboardUiEpoch || !stillSelected(preview)) return@TextButton
                                        val clip = ClipData.newPlainText("One-time clipboard text", text)
                                        clip.description.extras = android.os.PersistableBundle().apply {
                                            putBoolean("android.content.extra.IS_SENSITIVE", true)
                                        }
                                        clipboard.setPrimaryClip(clip)
                                        richPreview = null
                                        notice = "Copied full literal text. No link was opened."
                                    }) { Text("Copy full text") }
                                }
                                TextButton(onClick = { if (richPreview === preview) richPreview = null }) {
                                    Text("Dismiss received preview")
                                }
                            }
                        }
                    }

                }
            }
            offerPNGDraft?.takeIf { privatePairResumed && it.epoch == clipboardUiEpoch &&
                offerTargetStillSelected(it.request) }?.let { draft ->
                val target = draft.request.recipient
                AlertDialog(onDismissRequest = { dropPNGDraft() },
                    title = { Text("Offer this PNG?") },
                    text = { Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        Text(draft.label)
                        Text("${draft.width} × ${draft.height} pixels · ${draft.bytes.size} bytes")
                        Text("Trusted device: ${target.name}")
                        Text(target.pin)
                        Text("This replaces the current offer. The recipient must retrieve it; nothing is sent, saved, or copied automatically.")
                    } },
                    confirmButton = { TextButton(enabled = !busy && privatePairResumed &&
                        draft.epoch == clipboardUiEpoch && offerTargetStillSelected(draft.request), onClick = {
                        if (busy || offerPNGDraft !== draft || !privatePairResumed || draft.epoch != clipboardUiEpoch ||
                            !offerTargetStillSelected(draft.request)) return@TextButton
                        // Confirm transfers ownership of these exact staged bytes to
                        // this coroutine, never to another draft or provider read.
                        offerPNGDraft = null
                        busy = true
                        scope.launch(start = CoroutineStart.UNDISPATCHED) {
                            try {
                                val receipt = withContext(Dispatchers.IO) {
                                    withContext(Dispatchers.Main.immediate) {
                                        require(privatePairResumed && draft.epoch == clipboardUiEpoch &&
                                            offerTargetStillSelected(draft.request))
                                    }
                                    currentCoroutineContext().ensureActive()
                                    require(TransferService.sessions.value === draft.request.engine)
                                    val result = JSONObject(draft.request.engine.offerClipboardPNG(target.name, target.pin, draft.bytes))
                                    require(result.getString("format") == "png" && result.getString("digest") == draft.digest &&
                                        result.getInt("size") == draft.bytes.size && result.getInt("width") == draft.width &&
                                        result.getInt("height") == draft.height)
                                    val id = result.getString("offer_id")
                                    require(id.length in 26..128 && id.all { it in 'A'..'Z' || it in '2'..'7' })
                                    ClipboardReceipt(id, target, Instant.parse(result.getString("expires")))
                                }
                                if (TransferService.sessions.value === draft.request.engine) {
                                    clipboardReceipt = receipt
                                    notice = "One-time PNG offer created. It has not been sent."
                                }
                            } catch (e: kotlinx.coroutines.CancellationException) {
                                throw e
                            } catch (_: Exception) {
                                if (TransferService.sessions.value === draft.request.engine)
                                    notice = "Could not confirm the PNG offer. Check offers before trying again."
                            } finally {
                                draft.bytes.fill(0)
                                busy = false
                            }
                        }
                    }) { Text("Create PNG offer") } },
                    dismissButton = { TextButton(onClick = { dropPNGDraft() }) { Text("Cancel") } })
            }
            clipboardConsent?.takeIf { textOfferStillSelected(it) }?.let { draft ->
                val reviewScroll = remember(draft) { androidx.compose.foundation.ScrollState(0) }
                val reviewed = reviewScroll.maxValue != Int.MAX_VALUE && reviewScroll.value >= reviewScroll.maxValue
                AlertDialog(onDismissRequest = { clipboardConsent = null },
                    title = { Text("Review one-time clipboard offer") },
                    text = { Column(Modifier.heightIn(max = 420.dp).verticalScroll(reviewScroll)) {
                        Text("Trusted device: ${incomingLiteral(draft.recipient.name)}")
                        Text(draft.recipient.pin)
                        Text("Format: ${draft.format} · ${draft.size} bytes")
                        Text("SHA-256: ${draft.digest}")
                        Text(incomingLiteral(draft.text.take(512)))
                        if (draft.text.length > 512) Text("Review shortened; the exact full composer text is offered.")
                        Text("Replaces any current offer. Only this trusted device may retrieve it once. HTML remains literal; URLs are never automatically opened or copied.")
                    } },
                    confirmButton = { TextButton(enabled = reviewed && !busy && textOfferStillSelected(draft), onClick = {
                        if (!reviewed || busy || clipboardConsent !== draft || !textOfferStillSelected(draft)) return@TextButton
                        clipboardConsent = null
                        busy = true
                        scope.launch(start = CoroutineStart.UNDISPATCHED) {
                            try {
                                val receipt = withContext(Dispatchers.IO) {
                                    withContext(Dispatchers.Main.immediate) { require(textOfferStillSelected(draft)) }
                                    currentCoroutineContext().ensureActive()
                                    require(TransferService.sessions.value === draft.engine)
                                    val result = JSONObject(draft.engine.offerClipboardText(draft.recipient.name,
                                        draft.recipient.pin, draft.format, draft.text))
                                    require(result.getString("format") == draft.format && result.getString("digest") == draft.digest &&
                                        result.getInt("size") == draft.size)
                                    val id = result.getString("offer_id")
                                    require(id.length in 26..128 && id.all { it in 'A'..'Z' || it in '2'..'7' })
                                    ClipboardReceipt(id, draft.recipient, Instant.parse(result.getString("expires")))
                                }
                                if (TransferService.sessions.value === draft.engine) {
                                    clipboardReceipt = receipt
                                    notice = "One-time clipboard offer created. It has not been sent."
                                }
                            } catch (e: kotlinx.coroutines.CancellationException) { throw e }
                            catch (_: Exception) {
                                if (TransferService.sessions.value === draft.engine)
                                    notice = "Could not confirm the clipboard offer. Check offers before trying again."
                            } finally { busy = false }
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
                        FilterChip(editFiles, {editFiles=!editFiles}, label={Text("Files")}, modifier=Modifier.heightIn(min=48.dp))
                        FilterChip(editText, {editText=!editText}, label={Text("Text")}, modifier=Modifier.heightIn(min=48.dp))
                        FilterChip(editClipboard, {editClipboard=!editClipboard}, label={Text("Clipboard")}, modifier=Modifier.heightIn(min=48.dp))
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
                    closePrivatePairing?.invoke()
                    privatePairOpen = false
                    peer = candidate.label
                    pairingOpen = true
                    address = candidate.address
                    fingerprint = ""
                    pinConfirmed = false
                }) { Text(candidate.label + " · " + candidate.address) }
            }
            TextButton(onClick={
                invalidateCard()
                if (pairingOpen) {
                    closePrivatePairing?.invoke()
                    privatePairOpen = false
                }
                pairingOpen = !pairingOpen
            }) { Text(if (pairingOpen) "Hide pairing" else "Pair a device") }
            if (pairingOpen) {
            TextButton(enabled = !busy && !readingQr && pendingQr == null && pendingPrivatePng == null &&
                readyPrivatePng == null && listening && privatePairResumed,
                onClick = {
                    if (privatePairOpen) closePrivatePairing?.invoke()
                    invalidateCard()
                    scannerOpen = false
                    privatePairOpen = !privatePairOpen
                }) { Text(if (privatePairOpen) "Back to manual pairing" else "Use a private one-time card") }
            if (privatePairOpen) {
                session?.let { active ->
                    key(active) {
                        PrivatePairingPanel(
                            engine = active,
                            initialDraft = privateSeed,
                            isCurrent = {
                                privatePairResumed && privatePairOpen && pairingOpen &&
                                    TransferService.sessions.value === active
                            },
                            registerCleanup = { closePrivatePairing = it },
                            onReview = { reviewName, reviewAddress, reviewPin ->
                                invalidateCard()
                                pairCardText = ""
                                peer = reviewName
                                address = reviewAddress
                                fingerprint = reviewPin
                                allowFiles = false
                                allowText = false
                                allowClipboard = false
                                privatePairOpen = false
                            },
                        )
                        SideEffect { if (privateSeed.isNotEmpty()) privateSeed = "" }
                    }
                }
            } else {
            TextButton(enabled = !busy && !readingQr && pendingQr == null && pendingPrivatePng == null &&
                readyPrivatePng == null && listening && privatePairResumed && !scannerOpen, onClick = {
                val active = TransferService.sessions.value ?: return@TextButton
                invalidateCard()
                notice = ""
                pendingPrivatePng = PrivateImageRequest(active, cardRevision)
                try {
                    choosePairQr.launch("image/png")
                } catch (_: android.content.ActivityNotFoundException) {
                    pendingPrivatePng = null
                    notice = "No image picker is available. Paste the private pairing card text instead."
                }
            }) { Text("Choose private QR PNG") }
            TextButton(enabled=!busy && !readingQr && pendingQr == null && pendingPrivatePng == null &&
                readyPrivatePng == null, onClick={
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
            TextButton(enabled = !busy && !readingQr && pendingQr == null && pendingPrivatePng == null &&
                readyPrivatePng == null, onClick = {
                if (scannerOpen) {
                    scannerOpen = false
                } else {
                    invalidateCard()
                    notice = ""
                    scannerOpen = true
                }
            }) { Text(if (scannerOpen) "Close camera scanner" else "Scan QR with camera") }
            if (scannerOpen) {
                QrScannerPanel(
                    onDecoded = { text ->
                        scannerOpen = false
                        val revision = cardRevision
                        perform {
                            val preview = withContext(Dispatchers.IO) { JSONObject(Bindings.inspectPairCard(text.trim())) }
                            if (pairingOpen && cardRevision == revision) {
                                pairCardText = text
                                cardPreview = preview
                                pinConfirmed = false
                                notice = "Scanned card read locally. Compare the full fingerprint before trusting."
                            }
                        }
                    },
                    onError = { notice = it },
                    onCancel = { scannerOpen = false },
                )
            }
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
                    scannerOpen = false
                    cardPreview = null
                }) { Text("Use these details") }
            }
            OutlinedTextField(peer,{invalidateCard(); peer=it},label={Text("Peer name")},singleLine=true)
            OutlinedTextField(address,{invalidateCard(); address=it},label={Text("Peer host and port")},singleLine=true)
            OutlinedTextField(fingerprint,{invalidateCard(); fingerprint=it},label={Text("Verified full fingerprint")})
            Text("Let this new peer send", style=MaterialTheme.typography.titleSmall)
            Row(horizontalArrangement=Arrangement.spacedBy(4.dp)) {
                FilterChip(allowFiles,{allowFiles=!allowFiles; pinConfirmed=false},label={Text("Files")}, modifier=Modifier.heightIn(min=48.dp))
                FilterChip(allowText,{allowText=!allowText; pinConfirmed=false},label={Text("Text")}, modifier=Modifier.heightIn(min=48.dp))
                FilterChip(allowClipboard,{allowClipboard=!allowClipboard; pinConfirmed=false},label={Text("Clipboard")}, modifier=Modifier.heightIn(min=48.dp))
            }
            trustedPeers.firstOrNull { it.optString("name") == peer.trim() }?.let { saved ->
                val granted = saved.optJSONObject("permissions")
                val labels = listOf("files" to "Files", "text" to "Text", "clipboard" to "Clipboard")
                    .filter { (key, _) -> granted?.optBoolean(key) ?: true }.joinToString { it.second }
                Text("Currently trusted fingerprint: ${saved.optString("fingerprint")}")
                Text("Currently allowed to send: ${labels.ifEmpty { "Nothing" }}")
            }
            Row(Modifier.fillMaxWidth().toggleable(value = pinConfirmed, enabled = !readingQr && pendingQr == null && !scannerOpen,
                    role = Role.Checkbox, onValueChange = { pinConfirmed = it }), verticalAlignment = Alignment.CenterVertically) {
                Checkbox(checked=pinConfirmed, enabled=!readingQr && pendingQr == null && !scannerOpen, onCheckedChange=null)
                Text("I compared the full fingerprint with the other device through a trusted channel.",
                    modifier = Modifier.padding(start = 8.dp))
            }
            Button(enabled=!busy && !readingQr && pendingQr == null && !scannerOpen && listening && pinConfirmed && peer.isNotBlank() && peer.trim() !in peers && address.isNotBlank() && fingerprint.trim().matches(Regex("[0-9a-fA-F]{64}")),
                onClick={perform {
                    val permissions = JSONObject().put("files",allowFiles).put("text",allowText).put("clipboard",allowClipboard)
                    call("peers",JSONObject().put("name",peer.trim()).put("address",address.trim()).put("fingerprint",fingerprint.trim()).put("permissions",permissions).put("require_new",true))
                    pinConfirmed = false
                    refresh()
                }}) { Text("Trust verified peer") }
            if (peer.trim() in peers) Text("This alias is already trusted. Use Permissions above to edit it.")
            }
            }
            HorizontalDivider()
            if (Build.VERSION.SDK_INT >= 33 &&
                checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
                TextButton(onClick={ askNotifications.launch(Manifest.permission.POST_NOTIFICATIONS) }) {
                    Text("Enable transfer notifications")
                }
            }
            Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                Text("Queue", style = MaterialTheme.typography.titleLarge, modifier = Modifier.weight(1f).semantics { heading() })
                TextButton(enabled = !busy && listening, onClick = { cleanupConfirm = true }) { Text("Clear staged files") }
            }
            Text("Delivered staged copies are removed automatically. Queued, active and retryable transfers keep their files; recent picker results are left alone.",
                style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            if (cleanupConfirm) {
                AlertDialog(onDismissRequest = { cleanupConfirm = false },
                    title = { Text("Clear staged files?") },
                    text = { Text("This removes app-private staged copies of files whose transfers already completed. Pending, active and retryable transfers keep their copies. Recently staged files are left for a short grace period.") },
                    confirmButton = { TextButton(enabled = !busy && listening, onClick = {
                        cleanupConfirm = false
                        perform {
                            val currentQueue = list(call("queue"))
                            queue = currentQueue.asReversed()
                            val result = withContext(Dispatchers.IO) { stagedCleanup(currentQueue, true) }
                            notice = describeCleanup(result)
                        }
                    }) { Text("Clear staged files") } },
                    dismissButton = { TextButton(onClick = { cleanupConfirm = false }) { Text("Cancel") } })
            }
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
            ClipboardRequestSenderPanel(session, foreground && privatePairResumed && listening, busy || exporting || pendingExport != null || savingPNG)
            ClipboardReferencePanel(session, foreground && privatePairResumed && listening, busy || exporting || pendingExport != null || savingPNG,
                if (destinationTrusted) destination else "", if (destinationTrusted) destinationPin else "")
            ClipboardSourceInboxPanel(session, foreground && privatePairResumed && listening, busy || exporting || pendingExport != null || savingPNG)
            ClipboardHistoryPanel(session, foreground && privatePairResumed && listening, busy || exporting || pendingExport != null || savingPNG)
            Text("Inbox",style=MaterialTheme.typography.titleLarge, modifier = Modifier.semantics { heading() })
            IncomingApprovalPanel(session, foreground && privatePairResumed && listening, busy)
            InboxArchivePanel(session, foreground && privatePairResumed && listening,
                busy || exporting || pendingExport != null || savingPNG || awaitingPNG || readyPNG != null,
                onRestored = {
                    notice = "Inbox receipt restored. Saved bytes unchanged."
                    if (!busy) perform {
                        try { refresh() } catch (e: kotlinx.coroutines.CancellationException) { throw e }
                        catch (_: Exception) { notice = "Receipt restored. Refresh Inbox to see it." }
                    }
                })
            for (item in inbox.take(30)) {
                Text(item.optString("name") + " · " + item.optLong("size") + " bytes")
                Row(horizontalArrangement=Arrangement.spacedBy(8.dp)) {
                    TextButton(enabled = !busy && !exporting && pendingExport == null &&
                        !awaitingPNG && readyPNG == null && !savingPNG, onClick = {
                        if (!busy && !exporting && pendingExport == null &&
                            !awaitingPNG && readyPNG == null && !savingPNG) {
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
                InboxRecordActions(item, trustedPeers, session,
                    foreground && privatePairResumed && listening,
                    busy || exporting || pendingExport != null || savingPNG || awaitingPNG || readyPNG != null,
                    onDismissed = { key, digest ->
                        inbox = inbox.filterNot { it.optString("transfer_key") == key && it.optString("digest") == digest }
                        notice = "Inbox record archived. Saved file unchanged."
                    },
                    onForwarded = { id ->
                        notice = "Forward queued. Delivery is not confirmed. Transfer ID: $id"
                        if (!busy) perform {
                            try { refresh() } catch (e: kotlinx.coroutines.CancellationException) { throw e }
                            catch (_: Exception) { notice = "Forward queued. Refresh Transfers to inspect delivery. Transfer ID: $id" }
                        }
                    })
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
        Text(title, style=MaterialTheme.typography.titleLarge, modifier=Modifier.semantics { heading() })
        Text(detail, style=MaterialTheme.typography.bodySmall, color=MaterialTheme.colorScheme.onSurfaceVariant)
    }
}

/** Only app-private paths are writable by this engine on Android; SAF URIs are not filesystem paths. */
private fun receivingDirError(value: String, filesDir: File): String? {
    if (value.isBlank()) return null
    if (value.length > 4096 || value.any { it == '\u0000' || it.isISOControl() })
        return "That folder path contains unsupported characters."
    if (!File(value).isAbsolute) return "Enter an absolute folder path or leave it empty."
    val root = try { filesDir.canonicalFile } catch (_: Exception) { filesDir.absoluteFile }
    val candidate = try { File(value).canonicalFile } catch (_: Exception) { return "That folder path is not valid." }
    if (candidate != root && !candidate.path.startsWith(root.path + File.separator))
        return "Android can only receive into this app’s private storage (${root.path}). SAF folders are not supported."
    return null
}

private fun formatBytes(bytes: Long): String {
    if (bytes < 1024) return "$bytes B"
    val units = listOf("KB", "MB", "GB")
    var value = bytes.toDouble()
    var unit = 0
    while (value >= 1024 && unit < units.size - 1) {
        value /= 1024
        unit++
    }
    return String.format(Locale.US, "%.1f %s", value, units[unit])
}

@Composable
private fun DeviceTile(name: String, selected: Boolean, enabled: Boolean, modifier: Modifier, onSelect: () -> Unit) {
    val scheme = MaterialTheme.colorScheme
    val shape = RoundedCornerShape(18.dp)
    Surface(modifier.clip(shape).selectable(selected=selected, enabled=enabled, role=Role.RadioButton, onClick=onSelect)
            .semantics { stateDescription = if (selected) "Selected, trusted device" else "Not selected, trusted device" },
        shape=shape, color=if (selected) scheme.primaryContainer else scheme.surfaceVariant) {
        Column(Modifier.padding(12.dp), horizontalAlignment=Alignment.CenterHorizontally,
            verticalArrangement=Arrangement.spacedBy(5.dp)) {
            Surface(shape=CircleShape, color=scheme.surface) {
                Box(Modifier.size(38.dp), contentAlignment=Alignment.Center) {
                    Text(name.trim().take(1).uppercase(), style=MaterialTheme.typography.titleMedium,
                        color=scheme.primary, modifier=Modifier.clearAndSetSemantics {})
                }
            }
            Text(name, maxLines=2, overflow=TextOverflow.Ellipsis, textAlign=TextAlign.Center,
                style=MaterialTheme.typography.titleSmall)
            Text(if (selected) "Selected · trusted" else "Trusted", style=MaterialTheme.typography.labelSmall)
        }
    }
}
