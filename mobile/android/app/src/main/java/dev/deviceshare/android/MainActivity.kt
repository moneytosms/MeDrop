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
import android.net.ConnectivityManager
import android.net.Network
import android.net.LinkProperties
import android.net.nsd.NsdManager
import android.os.Bundle
import android.os.ParcelFileDescriptor
import android.os.SystemClock
import android.provider.DocumentsContract
import android.system.Os
import android.system.OsConstants
import android.provider.OpenableColumns
import androidx.activity.ComponentActivity
import androidx.activity.enableEdgeToEdge
import androidx.activity.compose.BackHandler
import androidx.activity.compose.ManagedActivityResultLauncher
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.compose.setContent
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.core.view.WindowCompat
import bindings.Bindings
import kotlinx.coroutines.CoroutineScope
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
    private var startedFromShare by mutableStateOf(false)
    private var directSharePin by mutableStateOf<String?>(null)
    private var showAdvanced by mutableStateOf(false)
    private var appearance by mutableStateOf("system")
    private var foreground by mutableStateOf(false)
    private var networkEpoch by mutableLongStateOf(0)
    private val connectivity by lazy { getSystemService(ConnectivityManager::class.java) }
    private val networkChanges = object : ConnectivityManager.NetworkCallback() {
        private fun changed() = runOnUiThread { if (foreground) networkEpoch++ }
        override fun onAvailable(network: Network) = changed()
        override fun onLost(network: Network) = changed()
        override fun onLinkPropertiesChanged(network: Network, properties: LinkProperties) = changed()
    }
    private var privatePairResumed by mutableStateOf(false)
    private var privatePairEpoch = 0L
    private var closePrivatePairing: (() -> Unit)? = null
    private val stateDir get() = File(filesDir, "engine")
    private val clipboard get() = requireNotNull(getSystemService(ClipboardManager::class.java))

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        showAdvanced = savedInstanceState?.getBoolean("show_advanced") ?: false
        appearance = AppSettings.appearance(this)
        readShare(intent)
        setContent {
            val systemDark = isSystemInDarkTheme()
            val dark = when (appearance) {
                "dark" -> true
                "light" -> false
                else -> systemDark
            }
            DeviceShareTheme(darkTheme = dark) {
                SideEffect {
                    val insets = WindowCompat.getInsetsController(window, window.decorView)
                    insets.isAppearanceLightStatusBars = !dark
                    insets.isAppearanceLightNavigationBars = !dark
                }
                Surface(Modifier.fillMaxSize(), color = MaterialTheme.colorScheme.background) {
                    if (showAdvanced) {
                        Screen(onBackToHome = { showAdvanced = false })
                    } else {
                        HomeHost(
                            foreground = foreground,
                            sharedUris = sharedUris,
                            sharedText = sharedText,
                            startedFromShare = startedFromShare,
                            directSharePin = directSharePin,
                            appearance = appearance,
                            onAppearanceChange = { appearance = it },
                            onClearHeldShare = {
                                shareRevision++
                                sharedUris = emptyList()
                                sharedText = ""
                                startedFromShare = false
                                directSharePin = null
                                discardExternalIntent()
                            },
                            onShareSent = { finish() },
                            onOpenAdvanced = { showAdvanced = true },
                            stageDocuments = ::stageDocuments,
                            inboxFile = ::inboxFile,
                            saveInboxDocument = ::saveInboxDocument,
                        )
                    }
                }
            }
        }
    }

    override fun onSaveInstanceState(outState: Bundle) {
        outState.putBoolean("show_advanced", showAdvanced)
        super.onSaveInstanceState(outState)
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        readShare(intent)
    }

    override fun onStart() {
        super.onStart()
        foreground = true
        TransferService.setAppInForeground(true)
        runCatching { connectivity?.registerDefaultNetworkCallback(networkChanges) }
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
        TransferService.setAppInForeground(false)
        runCatching { connectivity?.unregisterNetworkCallback(networkChanges) }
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
        startedFromShare = sharedUris.isNotEmpty() || sharedText.isNotBlank()
        directSharePin = extractDirectShareFingerprint(value.getStringExtra("android.intent.extra.shortcut.ID"))
        if (startedFromShare) showAdvanced = false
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
            removed == 1 -> "Removed 1 staged folder (${DisplayBytes.format(bytes)})."
            else -> "Removed $removed staged folders (${DisplayBytes.format(bytes)})."
        }
    } catch (_: Exception) {
        "Staged files were checked."
    }

    /**
     * Keep unkeyed screen state in a single remembered owner. Preview.2's
     * giant Screen method reached 260 DEX registers and failed ART verification
     * before onCreate; independent composable entry points avoid that code shape.
     * This model lives only with the composition, not peer/queue storage.
     */
    private inner class ScreenState(val scope: CoroutineScope) {
        var listen by mutableStateOf(AppSettings.listen(this@MainActivity))
        var name by mutableStateOf(AppSettings.name(this@MainActivity))
        var advertise by mutableStateOf(AppSettings.advertise(this@MainActivity))
        var bootStart by mutableStateOf(AppSettings.bootStart(this@MainActivity))
        var bootConsent by mutableStateOf(false)
        var status by mutableStateOf("")
        var page by mutableStateOf(ShareSection.Devices)
        var networkDialog by mutableStateOf(false)
        var manualPairOpen by mutableStateOf(false)
        var legacyImportOpen by mutableStateOf(false)
        var localAddressChoices by mutableStateOf<List<String>>(emptyList())
        var pairingOpen by mutableStateOf(false)
        var privatePairOpen by mutableStateOf(false)
        var scannerOpen by mutableStateOf(false)
        var notice by mutableStateOf("")
        var pairingNoticeRecipient: Recipient? = null
        var busy by mutableStateOf(false)
        var cleanupConfirm by mutableStateOf(false)
        var conflictPolicy by mutableStateOf("reject")
        var defaultDir by mutableStateOf("")
        var preserveTimes by mutableStateOf(false)
        var preservePermissions by mutableStateOf(false)
        var perPeerDirs by mutableStateOf<Map<String, String>>(emptyMap())
        var configError by mutableStateOf("")
        var peer by mutableStateOf("")
        var address by mutableStateOf("")
        var fingerprint by mutableStateOf("")
        var pairCardText by mutableStateOf("")
        var cardPreview by mutableStateOf<JSONObject?>(null)
        var pinConfirmed by mutableStateOf(false)
        var cardRevision by mutableIntStateOf(0)
        var pendingQr by mutableStateOf<Int?>(null)
        var pendingPrivatePng by mutableStateOf<PrivateImageRequest?>(null)
        var readyPrivatePng by mutableStateOf<PrivateImageSelection?>(null)
        var privateSeed by mutableStateOf("")
        var privateSeedPreview by mutableStateOf<String?>(null)
        var readingQr by mutableStateOf(false)
        var candidates by mutableStateOf<List<LanCandidate>>(emptyList())
        var tailnetSource by mutableStateOf(AppSettings.tailnetSource(this@MainActivity))
        var tailnetHints by mutableStateOf<List<TailnetHint>>(emptyList())
        var hintsNetworkEpoch by mutableLongStateOf(-1L)
        var tailnetStatus by mutableStateOf("")
        var tailnetPicker by mutableStateOf(false)
        var tailnetAddressEpoch by mutableLongStateOf(-1L)
        var tailnetAddressHint by mutableStateOf(false)
        var searchNumber by mutableIntStateOf(0)
        var allowFiles by mutableStateOf(true)
        var allowText by mutableStateOf(true)
        var allowClipboard by mutableStateOf(false)
        var trustedPeers by mutableStateOf<List<JSONObject>>(emptyList())
        var clipboardOpen by mutableStateOf(false)
        var clipboardConsent by mutableStateOf<ClipboardDraft?>(null)
        var pendingOfferPNG by mutableStateOf<PNGOfferRequest?>(null)
        var readyOfferPNG by mutableStateOf<PNGOfferSelection?>(null)
        var offerPNGDraft by mutableStateOf<PNGOfferDraft?>(null)
        var readingOfferPNG by mutableStateOf(false)
        var revokeTarget by mutableStateOf<JSONObject?>(null)
        var editTarget by mutableStateOf<JSONObject?>(null)
        var editFiles by mutableStateOf(false)
        var editText by mutableStateOf(false)
        var editClipboard by mutableStateOf(false)
        var inbox by mutableStateOf<List<JSONObject>>(emptyList())
        var queue by mutableStateOf<List<JSONObject>>(emptyList())
        var exporting by mutableStateOf(false)
        var richPreview by mutableStateOf<RichClipboardPreview?>(null)
        var pendingPNG by mutableStateOf<RichClipboardPreview?>(null)
        var readyPNG by mutableStateOf<PNGSaveSelection?>(null)
        var savingPNG by mutableStateOf(false)

        fun navigate(next: ShareSection) {
            if (next == page) return
            // Acknowledged success belongs to the previous workflow. Keep
            // errors visible until explicitly dismissed, including async failures.
            if (notice == "Copied" || notice == "Draft cleared" ||
                notice.startsWith("Queued for ") || notice.startsWith("Device paired on this phone.") ||
                notice.startsWith("Saved verified ") || notice.startsWith("Inbox receipt restored.") ||
                notice.startsWith("Inbox record archived.")) notice = ""
            if (next != ShareSection.TransferTools) cleanupConfirm = false
            if (pairingOpen && next != ShareSection.Pair) {
                closePrivatePairing?.invoke()
                invalidateCard()
                manualPairOpen = false
                legacyImportOpen = false
                privatePairOpen = false
                scannerOpen = false
                pairingOpen = false
                pairCardText = ""
                peer = ""; address = ""; fingerprint = ""
                allowFiles = true; allowText = true; allowClipboard = false
            }
            if (next == ShareSection.Pair) pairingOpen = true
            if (next != ShareSection.Offer) {
                // Returning quickly to the same pinned peer must not revive
                // an old asynchronous offer/preview completion.
                if (page == ShareSection.Offer) clipboardUiEpoch++
                clipboardOpen = false
                clipboardSaveJob?.cancel()
                clipboardConsent = null
                richPreview = null
                pendingPNG = null
                readyPNG = null
                pendingOfferPNG = null
                readyOfferPNG = null
                dropPNGDraft()
            }
            if (next != ShareSection.PeerSettings) {
                editTarget = null
                revokeTarget = null
            }
            if (next == ShareSection.Offer) clipboardOpen = true
            page = next
        }

        fun selectTailnetSource(source: AppSettings.TailnetSource?) {
            tailnetHints = emptyList()
            tailnetStatus = ""
            tailnetSource = source
            AppSettings.setTailnetSource(this@MainActivity, source)
            tailnetPicker = false
        }

        fun findNearby() {
            candidates = emptyList()
            searchNumber++
            lan.start({ hints -> candidates = hints }, { notice = it })
        }

        fun invalidateCard() {
            cardRevision++
            readyPrivatePng = null
            privateSeed = ""
            privateSeedPreview = null
            cardPreview = null
            pinConfirmed = false
        }

        fun dropPNGDraft() {
            offerPNGDraft?.bytes?.fill(0)
            offerPNGDraft = null
        }
        fun offerTargetStillSelected(request: PNGOfferRequest): Boolean =
            clipboardOpen && recipient == request.recipient && selectionEpoch == request.selection &&
                shareRevision == request.share && TransferService.sessions.value === request.engine &&
                trustedPeers.any { it.optString("name") == request.recipient.name &&
                    it.optString("fingerprint") == request.recipient.pin }

        fun textOfferStillSelected(draft: ClipboardDraft, clipboardFormat: String, destinationTrusted: Boolean): Boolean =
            privatePairResumed && foreground && clipboardOpen && destinationTrusted &&
                draft.recipient == recipient && draft.selection == selectionEpoch &&
                draft.revision == shareRevision && draft.epoch == clipboardUiEpoch &&
                draft.text == sharedText && draft.format == clipboardFormat &&
                TransferService.sessions.value === draft.engine &&
                trustedPeers.any { it.optString("name") == draft.recipient.name &&
                    it.optString("fingerprint") == draft.recipient.pin }

        fun stillSelected(preview: RichClipboardPreview): Boolean =
            clipboardOpen && recipient == preview.recipient && selectionEpoch == preview.selectionEpoch &&
                shareRevision == preview.shareRevision && TransferService.sessions.value === preview.engine &&
                SystemClock.elapsedRealtime() < preview.expires &&
                trustedPeers.any { it.optString("name") == preview.recipient.name &&
                    it.optString("fingerprint") == preview.recipient.pin }

        fun list(json: String) = (if (json.trim() == "null") JSONArray() else JSONArray(json)).let {
            (0 until it.length()).map { i -> it.getJSONObject(i) }
        }
        fun perform(action: suspend () -> Unit) {
            if (busy) return
            busy = true
            scope.launch {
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
                conflictPolicy = AndroidReceiveCapability.readSavedConflictPolicy(receiving.optString("conflict_policy"))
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
        fun startSharing() = perform {
                val requested = listen.trim()
                require(TransferService.isAllowedListen(requested)) { "Choose a loopback or private network address and port." }
                AppSettings.setListen(this@MainActivity, listen.trim())
                AppSettings.setName(this@MainActivity, name.trim())
                AppSettings.setAdvertise(this@MainActivity, advertise)
                if (advertise && requested != "auto" && LanDiscovery.privateListenPort(listen.trim()) == null) {
                    notice = "LAN advertising needs an explicit private LAN or VPN address; sharing starts without it."
                }
                startForegroundService(Intent(this@MainActivity, TransferService::class.java)
                    .setAction(TransferService.START).putExtra("listen",listen.trim()).putExtra("name",name.trim())
                    .putExtra("advertise", advertise))
                for (attempt in 0..20) {
                    try { refresh(); loadConfig(); break } catch (e: Exception) {
                        if (e is kotlinx.coroutines.CancellationException || attempt == 20) throw e
                        kotlinx.coroutines.delay(100)
                    }
                }
        }
        fun stopSharing() = perform {
            stopService(Intent(this@MainActivity, TransferService::class.java))
            scannerOpen = false
            status = ""
            notice = ""
        }
        fun configureAdvertise(enabled: Boolean, listening: Boolean) {
            if (!listening) return
            runCatching {
                startService(Intent(this@MainActivity, TransferService::class.java)
                    .setAction(TransferService.CONFIGURE).putExtra("advertise", enabled))
            }
        }
    }

    /** The five sections share the same activity-result registrations and keyed
     * snapshot states; navigation never creates a second picker or recipient. */
    private class ScreenControls(
        val session: bindings.Session?,
        val serviceError: String,
        val bootError: String,
        val destination: String,
        val destinationPin: String,
        val destinationTrusted: Boolean,
        val peers: List<String>,
        val clipboardReceiptState: MutableState<ClipboardReceipt?>,
        val clipboardFormatState: MutableState<String>,
        val awaitingOfferPNGState: MutableState<Boolean>,
        val pendingExportState: MutableState<String?>,
        val awaitingPNGState: MutableState<Boolean>,
        val choosePairQr: ManagedActivityResultLauncher<String, Uri?>,
        val pickOfferPNG: ManagedActivityResultLauncher<String, Uri?>,
        val askNotifications: ManagedActivityResultLauncher<String, Boolean>,
        val pick: ManagedActivityResultLauncher<Array<String>, List<Uri>>,
        val export: ManagedActivityResultLauncher<String, Uri?>,
        val savePNG: ManagedActivityResultLauncher<String, Uri?>,
    )

    @Composable
    private fun Screen(onBackToHome: () -> Unit = {}) {
        val scope = rememberCoroutineScope()
        val state = remember { ScreenState(scope) }
        state.Render(onBackToHome)
    }

    @Composable
    private fun ScreenState.rememberPairingPicker(): ManagedActivityResultLauncher<String, Uri?> {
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

        LaunchedEffect(searchNumber) {
            if (searchNumber == 0) return@LaunchedEffect
            kotlinx.coroutines.delay(12_000)
            lan.stop()
        }
        return choosePairQr
    }

    @Composable
    private fun ScreenState.Render(onBackToHome: () -> Unit) {
        val session by TransferService.sessions.collectAsState()
        val listening = session != null
        val serviceError by TransferService.serviceError.collectAsState()
        val bootError = AppSettings.bootError(this@MainActivity)
        val destination = recipient?.name.orEmpty()
        val destinationPin = recipient?.pin.orEmpty()
        val choosePairQr = rememberPairingPicker()
        val peers = trustedPeers.map { it.optString("name") }
        val destinationTrusted = trustedPeers.any { it.optString("name") == destination &&
            it.optString("fingerprint") == destinationPin && destinationPin.isNotEmpty() }
        val clipboardReceiptState = remember(session) { mutableStateOf<ClipboardReceipt?>(null) }
        var clipboardReceipt by clipboardReceiptState
        val clipboardFormatState = remember(recipient, session) { mutableStateOf("text") }
        var clipboardFormat by clipboardFormatState
        val awaitingOfferPNGState = rememberSaveable { mutableStateOf(false) }
        var awaitingOfferPNG by awaitingOfferPNGState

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
        LaunchedEffect(foreground, privatePairResumed, clipboardOpen, destinationTrusted,
            session, selectionEpoch, shareRevision, clipboardUiEpoch, clipboardFormat) {
            clipboardConsent?.let { if (!textOfferStillSelected(it, clipboardFormat, destinationTrusted)) clipboardConsent = null }
        }
        LaunchedEffect(clipboardReceipt) {
            val active = clipboardReceipt ?: return@LaunchedEffect
            delay((active.expires.toEpochMilli() - System.currentTimeMillis()).coerceIn(0L, 60_000L))
            if (clipboardReceipt == active) clipboardReceipt = null
        }
        val askNotifications = rememberLauncherForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
            notice = if (granted) "Transfer notifications enabled." else "Notifications not enabled. Transfers still work."
        }
        val pick = rememberLauncherForActivityResult(ActivityResultContracts.OpenMultipleDocuments()) { sharedUris = it.take(32) }
        // A picker result may return after Activity recreation. Save only
        // the immutable receipt for the single outstanding picker.
        val pendingExportState = rememberSaveable { mutableStateOf<String?>(null) }
        var pendingExport by pendingExportState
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
        // The callback fence can survive recreation; PNG bytes and URIs cannot.
        val awaitingPNGState = rememberSaveable { mutableStateOf(false) }
        var awaitingPNG by awaitingPNGState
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
        LaunchedEffect(shareRevision) {
            if ((intent.action == Intent.ACTION_SEND || intent.action == Intent.ACTION_SEND_MULTIPLE) &&
                (sharedUris.isNotEmpty() || sharedText.isNotBlank())) navigate(ShareSection.Devices)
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

        Workspace(ScreenControls(session, serviceError, bootError,
            destination, destinationPin, destinationTrusted, peers,
            clipboardReceiptState, clipboardFormatState, awaitingOfferPNGState,
            pendingExportState, awaitingPNGState, choosePairQr, pickOfferPNG,
            askNotifications, pick, export, savePNG), onBackToHome)
    }

    @Composable
    private fun ScreenState.Workspace(controls: ScreenControls, onBackToHome: () -> Unit) {
        val listening = controls.session != null
        val topLevel = page in ShareSection.mainPages
        fun goBack() = navigate(when (page) {
            ShareSection.Offer, ShareSection.PeerSettings, ShareSection.SendTools -> ShareSection.Send
            ShareSection.ReceivingSettings -> ShareSection.Settings
            ShareSection.InboxTools -> ShareSection.Inbox
            ShareSection.TransferTools -> ShareSection.Queue
            else -> ShareSection.Devices
        })
        BackHandler {
            if (page == ShareSection.Devices) onBackToHome() else goBack()
        }
        // Lookup is foreground-only and bounded. Discovery never grants trust.
        LaunchedEffect(foreground, page, listening) {
            if (foreground && page == ShareSection.Devices) findNearby()
        }
        // This is just a local address-range hint, never proof Tailscale is
        // installed or connected. Inspect assigned interfaces off the UI thread.
        LaunchedEffect(foreground, page, networkEpoch) {
            tailnetAddressHint = false
            if (!foreground || page != ShareSection.Devices) return@LaunchedEffect
            val epoch = networkEpoch
            val detected = withContext(Dispatchers.IO) {
                hasAssignedTailscaleRangeAddress() || runCatching {
                    connectivity?.let { manager ->
                        manager.activeNetwork?.let { manager.getLinkProperties(it) }
                    }?.linkAddresses?.any { isTailscaleRangeAddress(it.address) } == true
                }.getOrDefault(false)
            }
            if (foreground && page == ShareSection.Devices && networkEpoch == epoch) {
                tailnetAddressEpoch = epoch
                tailnetAddressHint = detected
            }
        }
        // No cloud or key. Ask only the explicitly selected, exact pinned source
        // while Devices is visible. Never keep a stale roster after a failed query.
        LaunchedEffect(foreground, page, controls.session, tailnetSource, searchNumber, networkEpoch) {
            tailnetHints = emptyList()
            tailnetStatus = ""
            val source = tailnetSource
            val engine = controls.session
            if (!foreground || page != ShareSection.Devices || source == null || engine == null) return@LaunchedEffect
            val epoch = networkEpoch
            fun current() = foreground && page == ShareSection.Devices && networkEpoch == epoch &&
                TransferService.sessions.value === engine && tailnetSource == source
            while (current()) {
                tailnetStatus = "Checking Tailscale suggestions…"
                tailnetHints = emptyList()
                try {
                    val hints = withContext(Dispatchers.IO) {
                        val peers = list(engine.call("GET", "peers", ""))
                        require(peers.any {
                            it.optString("name") == source.name && it.optString("fingerprint") == source.pin
                        })
                        parseTailnetHints(engine.tailscaleCandidatesFromPeer(source.name, source.pin), privateNetworkEndpoints())
                    }
                    if (!current()) break
                    hintsNetworkEpoch = epoch
                    tailnetHints = hints
                    tailnetStatus = if (hints.isEmpty()) "No Tailscale suggestions" else ""
                    // A successful authenticated query proves the selected
                    // source already paired this phone. Retire only the
                    // obsolete pairing guidance, never an unrelated notice.
                    if (notice == "Device paired on this phone. Pair this phone on the other device too." &&
                        pairingNoticeRecipient == Recipient(source.name, source.pin)) {
                        notice = ""
                        pairingNoticeRecipient = null
                    }
                } catch (e: kotlinx.coroutines.CancellationException) {
                    throw e
                } catch (_: Exception) {
                    if (!current()) break
                    tailnetHints = emptyList()
                    tailnetStatus = "Tailscale suggestions unavailable"
                }
                delay(15_000)
            }
        }
        // A newly received item shouldn't require a trip to connection settings.
        LaunchedEffect(foreground, listening, busy, page) {
            if (foreground && listening && !busy && page == ShareSection.Inbox) {
                while (true) {
                    try { inbox = list(call("inbox")).asReversed() }
                    catch (e: kotlinx.coroutines.CancellationException) { throw e }
                    catch (_: Exception) { /* retain the last verified snapshot */ }
                    delay(2500)
                }
            }
        }
        Column(Modifier.fillMaxSize().safeDrawingPadding().imePadding(), horizontalAlignment = Alignment.CenterHorizontally) {
            ShareHeader(listening, receiving = listening && isPrivatePairEndpoint(status.substringBefore('\n')), onSettings = { navigate(ShareSection.Settings) },
                onBack = if (topLevel) onBackToHome else ({ goBack() }), showSettings = topLevel)
            if (controls.serviceError.isNotBlank()) ShareNotice(controls.serviceError, error = true)
            if (!AndroidReceiveCapability.supportsNativeReceive(Build.VERSION.SDK_INT) && page == ShareSection.Settings)
                ShareNotice(AndroidReceiveCapability.UNSUPPORTED_VERSION)
            key(page) {
                Box(Modifier.weight(1f).fillMaxWidth(), contentAlignment = Alignment.TopCenter) {
                    Column(Modifier.widthIn(max = 640.dp).fillMaxWidth().verticalScroll(rememberScrollState())
                        .padding(horizontal = 20.dp, vertical = 16.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
                        when (page) {
                            ShareSection.Devices -> DevicesSection(controls)
                            ShareSection.Pair -> PairSection(controls)
                            ShareSection.Send -> SendSection(controls)
                            ShareSection.SendTools -> SendToolsSection(controls)
                            ShareSection.Queue -> QueueSection(controls)
                            ShareSection.Inbox -> InboxSection(controls)
                            ShareSection.InboxTools -> InboxToolsSection(controls)
                            ShareSection.TransferTools -> TransferToolsSection(controls)
                            ShareSection.Clipboard -> ClipboardSection(controls)
                            ShareSection.Offer -> ClipboardOfferSection(controls)
                            ShareSection.PeerSettings -> PeerSettingsSection(controls)
                            ShareSection.Settings -> ConnectionSection(controls)
                            ShareSection.ReceivingSettings -> ReceivingSettingsSection(controls)
                            ShareSection.Tools -> DeviceToolsSection(controls)
                        }
                    }
                }
            }
            if (notice.isNotBlank()) ShareStatusPreview(notice, false, onDismiss = { notice = "" })
            if (page == ShareSection.Send) {
                Surface(color = MaterialTheme.colorScheme.background, modifier = Modifier.fillMaxWidth()) {
                    Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
                        Box(Modifier.widthIn(max = 640.dp).fillMaxWidth().padding(horizontal = 20.dp, vertical = 8.dp)) {
                            SendAction(controls)
                        }
                    }
                }
            }
            if (WindowInsets.ime.getBottom(LocalDensity.current) == 0) {
                ShareDock(page, onJump = { navigate(it) })
            }
        }
        if (networkDialog) NetworkDialog(listening)
        if (tailnetPicker) TailnetSourceDialog()
    }

    @Composable
    private fun ScreenState.TailnetSourceDialog() {
        AlertDialog(onDismissRequest = { tailnetPicker = false },
            title = { Text("Find Tailscale devices") },
            text = {
                Column(Modifier.heightIn(max = 360.dp).verticalScroll(rememberScrollState()),
                    verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text("Choose a paired computer with Tailscale. Enable suggestions there; its permission ends when MeDrop restarts.")
                    if (trustedPeers.isEmpty()) Text("Pair one computer by QR or address first. No API key needed.")
                    for (saved in trustedPeers.take(32)) {
                        val source = AppSettings.TailnetSource(saved.optString("name"), saved.optString("fingerprint"))
                        OutlinedButton(modifier = Modifier.fillMaxWidth(), onClick = {
                            selectTailnetSource(source)
                            navigate(ShareSection.Devices)
                        }) { Text(incomingLiteral(source.name).removeSurrounding("\"") + if (tailnetSource == source) " (selected)" else "") }
                    }
                }
            },
            confirmButton = {
                if (tailnetSource != null) TextButton(onClick = { selectTailnetSource(null) }) { Text("Turn off") }
                else TextButton(onClick = { tailnetPicker = false }) { Text("Done") }
            },
            dismissButton = { TextButton(onClick = { tailnetPicker = false }) { Text("Cancel") } })
    }

    @Composable
    private fun ScreenState.NetworkDialog(listening: Boolean) {
        AlertDialog(onDismissRequest = { networkDialog = false },
            title = { Text("Receive on your network") },
            text = {
                Column(Modifier.heightIn(max = 420.dp).verticalScroll(rememberScrollState()),
                    verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Text(if (listening) "Switching to receiving on your network may interrupt active transfers. Your queue is kept."
                        else "Choose where this phone can receive files.")
                    if (!listening && localAddressChoices.isEmpty()) Text("Connect to Wi-Fi or your VPN first.")
                    for (endpoint in if (listening) emptyList() else localAddressChoices) {
                        OutlinedButton(enabled = !busy, modifier = Modifier.fillMaxWidth(),
                            onClick = {
                                listen = endpoint
                                // No implicit mDNS publishing, including across a VPN.
                                advertise = false
                                networkDialog = false
                                startSharing()
                            }) { Text("Start on $endpoint") }
                    }
                }
            },
            confirmButton = {
                if (listening) TextButton(enabled = !busy, onClick = { stopSharing() }) { Text("Stop and choose network") }
                else TextButton(onClick = { networkDialog = false; navigate(ShareSection.Settings) }) { Text("Settings") }
            },
            dismissButton = { TextButton(onClick = { networkDialog = false }) { Text("Cancel") } })
    }

    private fun ScreenState.chooseNetwork() {
        perform {
            localAddressChoices = withContext(Dispatchers.IO) { privateNetworkEndpoints() }
            networkDialog = true
        }
    }

    @OptIn(ExperimentalLayoutApi::class)
    @Composable
    private fun ScreenState.ConnectionSection(controls: ScreenControls) {
        val listening = controls.session != null
        val bootError = controls.bootError
        SectionHeading("Connection settings", "Choose where this device can receive.")
        if(status.isNotBlank()){
            Text(status)
            TextButton(onClick={ clipboard.setPrimaryClip(ClipData.newPlainText("Device address and fingerprint",status)) }) { Text("Copy pairing details") }
        }
        TextButton(onClick = { navigate(ShareSection.Tools) }) { Text("Manage devices") }
        OutlinedTextField(name, {name=it}, enabled = !listening, label={Text("This device’s name")}, singleLine=true, modifier = Modifier.fillMaxWidth())
        OutlinedTextField(listen, {listen=it}, enabled = !listening, label={Text("Listen address")}, singleLine=true, modifier = Modifier.fillMaxWidth())
        Text("Loopback is this phone only. Use a private Wi-Fi or VPN address to receive on your network.",
            style = MaterialTheme.typography.bodySmall)
        FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            OutlinedButton(enabled = !listening && !busy, onClick = { chooseNetwork() }) { Text("Choose network address") }
            TextButton(enabled = !listening && !busy, onClick = {
                listen = "127.0.0.1:49821"
                advertise = false
            }) { Text("Use loopback only") }
        }
        Row(Modifier.fillMaxWidth().toggleable(value = advertise, role = Role.Checkbox, onValueChange = {
                advertise = it
                AppSettings.setAdvertise(this@MainActivity, it)
                configureAdvertise(it, listening)
            }), verticalAlignment = Alignment.CenterVertically) {
            Checkbox(checked = advertise, onCheckedChange = null)
            Text("Advertise this device on the local network", modifier = Modifier.padding(start = 8.dp))
        }
        Text("Optional LAN discovery; never grants trust.",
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
        Text("Optional. Android may restrict or stop background sharing.",
            style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        if (bootError.isNotBlank()) Text(bootError, color = MaterialTheme.colorScheme.error)
        if (bootConsent) AlertDialog(onDismissRequest = { bootConsent = false },
            title = { Text("Start sharing at boot?") },
            text = { Text("Android may refuse to start a dataSync foreground service at boot (Android 15+), stop it after a time limit, or restrict it for battery. Sharing is not guaranteed to stay on. You can turn this off at any time.") },
            confirmButton = { TextButton(onClick = {
                bootConsent = false
                bootStart = true
                AppSettings.setBootStart(this@MainActivity, true)
            }) { Text("Enable at boot") } },
            dismissButton = { TextButton(onClick = { bootConsent = false }) { Text("Cancel") } })
        FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            if (!listening) Button(modifier = Modifier.fillMaxWidth().heightIn(min = 52.dp),
                enabled = !busy, onClick = { startSharing() }) { Text("Start sharing") }
            if (listening) OutlinedButton(enabled=!busy,onClick={ perform { refresh() }}) { Text("Refresh") }
            if (listening) OutlinedButton(enabled = !busy, onClick = { stopSharing() }) { Text("Stop") }
        }
        if (listening) OutlinedButton(onClick = { navigate(ShareSection.ReceivingSettings) }, modifier = Modifier.fillMaxWidth()) {
            Text("Receiving settings")
        }
    }

    @OptIn(ExperimentalLayoutApi::class)
    @Composable
    private fun ScreenState.ReceivingSettingsSection(controls: ScreenControls) {
        if (controls.session == null) {
            SectionHeading("Receiving settings", "Start sharing to change this device’s settings.")
            return
        }
        SectionHeading("Receiving settings", "Received files stay inside the app until you export them.")
            if (configError.isNotBlank()) Text(configError, color = MaterialTheme.colorScheme.error)
            Text("When a file with the same name already exists", style = MaterialTheme.typography.titleSmall)
            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                for (policy in listOf("reject" to "Reject", "rename" to "Rename",
                    "skip" to "Skip", "compare" to "Compare")) {
                    FilterChip(
                        selected = conflictPolicy == policy.first,
                        onClick = { conflictPolicy = policy.first },
                        label = { Text(policy.second) },
                        modifier = Modifier.heightIn(min = 48.dp),
                    )
                }
            }
            Text("Reject declines a conflict. Rename saves a distinct copy. Skip keeps the existing file. Compare reuses identical content or saves a distinct copy. Replacing existing files is not supported on Android.",
                style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            if (!AndroidReceiveCapability.canSaveConflictPolicy(conflictPolicy)) {
                Text(if (AndroidReceiveCapability.isLegacyReplace(conflictPolicy))
                    AndroidReceiveCapability.LEGACY_OVERWRITE else AndroidReceiveCapability.UNKNOWN_POLICY,
                    style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
            }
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
            Button(enabled = !busy && AndroidReceiveCapability.canSaveConflictPolicy(conflictPolicy), onClick = {
                if (!AndroidReceiveCapability.canSaveConflictPolicy(conflictPolicy)) return@Button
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
    }

    @OptIn(ExperimentalLayoutApi::class)
    @Composable
    private fun ScreenState.DevicesSection(controls: ScreenControls) {
        val listening = controls.session != null
        val receiving = listening && isPrivatePairEndpoint(status.substringBefore('\n'))
        val savedEndpoints = buildSet {
            add(status.substringBefore('\n'))
            for (saved in trustedPeers) {
                add(saved.optString("address"))
                val alternatives = saved.optJSONArray("endpoints")
                if (alternatives != null) for (i in 0 until alternatives.length()) add(alternatives.optString(i))
            }
        }
        val discovered = candidates.filter { it.address !in savedEndpoints }.distinctBy { it.address }
        val visibleEndpoints = savedEndpoints + discovered.map { it.address }
        val suggested = tailnetHints.filter { hint ->
            foreground && listening && hintsNetworkEpoch == networkEpoch &&
                hint.addresses.none { it in visibleEndpoints }
        }
        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween) {
            Text("Devices", modifier = Modifier.weight(1f), style = MaterialTheme.typography.headlineSmall,
                maxLines = 1, overflow = TextOverflow.Ellipsis)
            TextButton(onClick = { navigate(ShareSection.Pair) }) { Text("Add device") }
            RefreshDevicesButton {
                findNearby()
                if (listening && !busy) perform { refresh() }
            }
        }
        if (sharedUris.isNotEmpty() || sharedText.isNotBlank()) {
            Text("Choose a device to send your draft.", style = MaterialTheme.typography.bodyMedium)
            if (sharedUris.isNotEmpty()) DraftFileCount(sharedUris.size)
        }
        if (trustedPeers.isEmpty() && discovered.isEmpty() && suggested.isEmpty()) {
            DeviceStageEmpty(listening)
        }
        if (!listening) {
            Button(enabled = !busy, onClick = { startForSending(); findNearby() },
                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp)) {
                Text("Find devices")
            }
        }
        for (saved in trustedPeers) {
            val target = saved.getString("name")
            val pin = saved.getString("fingerprint")
            DeviceListRow(target, "Paired", "Share", !busy && listening) {
                recipient = Recipient(target, pin)
                navigate(ShareSection.Send)
            }
        }
        for (candidate in discovered.take(12)) {
            DeviceListRow(candidate.label, "Nearby · not paired", "Pair", !busy) {
                invalidateCard()
                peer = candidate.label
                address = candidate.address
                fingerprint = ""
                navigate(ShareSection.Pair)
                manualPairOpen = true
                if (!listening) startForSending()
            }
        }
        for (hint in suggested.take(32)) {
            DeviceListRow(hint.name, "Tailscale · not paired", "Pair", !busy) {
                invalidateCard()
                peer = hint.name
                address = hint.addresses.first()
                fingerprint = ""
                navigate(ShareSection.Pair)
                manualPairOpen = true
            }
        }
        if (tailnetSource != null) {
            if (tailnetStatus.isNotBlank()) Text(tailnetStatus, style = MaterialTheme.typography.bodySmall)
            TextButton(onClick = { tailnetPicker = true }) { Text("Tailscale source") }
        } else if (trustedPeers.isNotEmpty() ||
            (foreground && tailnetAddressEpoch == networkEpoch && tailnetAddressHint)) {
            TextButton(onClick = { tailnetPicker = true }) { Text("Find Tailscale devices") }
        }
        ShareCard {
            Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                Column(Modifier.weight(1f)) {
                    Text(if (receiving) "Receiving is on" else "Receive files",
                        style = MaterialTheme.typography.titleSmall)
                    Text(if (receiving) "Private network" else "Off · choose a network",
                        style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
                if (!receiving) TextButton(enabled = !busy, onClick = { chooseNetwork() }) { Text("Enable") }
                if (listening) TextButton(enabled = !busy, onClick = { stopSharing() }) { Text("Stop") }
            }
        }
    }

    /** Starting discovery and outbound sharing must never reuse a stale private
     * listener setting or enable advertising without a fresh explicit choice. */
    private fun ScreenState.startForSending() {
        if (busy || TransferService.sessions.value != null) return
        listen = "127.0.0.1:49821"
        advertise = false
        startSharing()
    }

    @OptIn(ExperimentalLayoutApi::class)
    @Composable
    private fun ScreenState.PairSection(controls: ScreenControls) {
        val session = controls.session
        val listening = session != null
        SectionHeading("Pair a device", "Verify once, then send anytime.")
        if (!privatePairOpen && !manualPairOpen && scannerOpen) {
            PairingQrScanner()
            return
        }
        if (!privatePairOpen && !manualPairOpen) {
            if (!listening || !isPrivatePairEndpoint(status.substringBefore('\n'))) {
                Text("For two-way QR pairing, enable receiving on your network.",
                    style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            Button(enabled = !busy && !readingQr && pendingQr == null && pendingPrivatePng == null,
                onClick = { invalidateCard(); scannerOpen = true }, modifier = Modifier.fillMaxWidth().heightIn(min = 52.dp)) {
                Text("Scan QR")
            }
            OutlinedButton(enabled = !busy && privatePairResumed, onClick = {
                if (listening && isPrivatePairEndpoint(status.substringBefore('\n'))) {
                    invalidateCard(); privatePairOpen = true
                } else chooseNetwork()
            }, modifier = Modifier.fillMaxWidth().heightIn(min = 52.dp)) {
                Text("My pairing QR")
            }
            OutlinedButton(onClick = { manualPairOpen = true; if (!listening) startForSending() }, enabled = !busy, modifier = Modifier.fillMaxWidth()) {
                Text("Enter address or import QR")
            }
            TextButton(onClick = { tailnetPicker = true }) { Text("Find Tailscale devices") }
            if (listening) TextButton(onClick = { navigate(ShareSection.Settings) }) { Text("My address and fingerprint") }
            return
        }
        TextButton(onClick = {
            closePrivatePairing?.invoke()
            invalidateCard()
            scannerOpen = false
            privatePairOpen = false
            manualPairOpen = false
            legacyImportOpen = false
            peer = ""; address = ""; fingerprint = ""; pairCardText = ""
            allowFiles = true; allowText = true; allowClipboard = false
        }) { Text("Pairing methods") }
        if (privatePairOpen) {
            session?.let { active ->
                key(active) {
                    PrivatePairingPanel(
                        engine = active,
                        initialDraft = privateSeed,
                        initialPreview = privateSeedPreview,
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
                            manualPairOpen = true
                        },
                    )
                    SideEffect {
                        if (privateSeed.isNotEmpty()) privateSeed = ""
                        if (privateSeedPreview != null) privateSeedPreview = null
                    }
                }
            }
        } else {
            TextButton(onClick = {
                if (legacyImportOpen) { invalidateCard(); scannerOpen = false; pairCardText = "" }
                legacyImportOpen = !legacyImportOpen
            }) { Text(if (legacyImportOpen) "Enter address manually" else "Import an existing QR or card") }
            if (legacyImportOpen) LegacyPairImport(controls)
            if (!scannerOpen) ManualPairForm(controls)
        }
    }

    /** Both supported card formats enter the same explicit review routes. The
     * universal scanner only inspects data locally; neither branch trusts or
     * connects to the scanned device. */
    @Composable
    private fun ScreenState.PairingQrScanner() {
        TextButton(onClick = { invalidateCard(); scannerOpen = false }) { Text("Pairing methods") }
        QrScannerPanel(onDecoded = { raw ->
            scannerOpen = false
            val revision = cardRevision
            perform {
                val card = raw.trim()
                val preview = withContext(Dispatchers.IO) { runCatching {
                    JSONObject(Bindings.inspectAndroidPairingCard(card))
                }.getOrNull() }
                if (!pairingOpen || cardRevision != revision || !foreground || !privatePairResumed) return@perform
                val kind = preview?.optString("kind")
                when (kind) {
                    "identity", "local_offer_identity" -> {
                        pairCardText = ""
                        cardPreview = preview
                        pinConfirmed = false
                        manualPairOpen = true
                        legacyImportOpen = true
                        notice = if (kind == "local_offer_identity")
                            "Local-only card. Compare both fingerprints manually."
                            else "Card read locally. Verify the fingerprint."
                    }
                    "private_offer" -> {
                        if (TransferService.sessions.value == null || !isPrivatePairEndpoint(status.substringBefore('\n'))) {
                            notice = "Start on a private network, then scan the private QR again."
                        } else {
                            // Preserve the secret only in this foreground draft.
                            privateSeed = card
                            privateSeedPreview = preview?.toString()
                            privatePairOpen = true
                            manualPairOpen = false
                            legacyImportOpen = false
                        }
                    }
                    else -> notice = "Invalid or expired pairing QR."
                }
            }
        }, onError = { notice = it }, onCancel = { scannerOpen = false })
    }

    @Composable
    private fun ScreenState.LegacyPairImport(controls: ScreenControls) {
        val listening = controls.session != null
        val choosePairQr = controls.choosePairQr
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
            modifier = Modifier.fillMaxWidth(), label = { Text("Pairing card text (optional)") })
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
                legacyImportOpen = false
            }) { Text("Use these details") }
        }
    }

    @OptIn(ExperimentalLayoutApi::class)
    @Composable
    private fun ScreenState.ManualPairForm(controls: ScreenControls) {
        val listening = controls.session != null
        val peers = controls.peers
        if (!listening) {
            Button(enabled = !busy, onClick = { startForSending() }) { Text("Enable pairing") }
        }
        OutlinedTextField(peer,{invalidateCard(); peer=it},modifier=Modifier.fillMaxWidth(),label={Text("Peer name")},singleLine=true)
        OutlinedTextField(address,{invalidateCard(); address=it},modifier=Modifier.fillMaxWidth(),
            label={Text("Peer host and port")}, placeholder = { Text("IP or MagicDNS + port") }, singleLine=true)
        OutlinedTextField(fingerprint,{invalidateCard(); fingerprint=it},modifier=Modifier.fillMaxWidth(),label={Text("Verified full fingerprint")})
        Text("Let this new peer send", style=MaterialTheme.typography.titleSmall)
        FlowRow(horizontalArrangement=Arrangement.spacedBy(4.dp)) {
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
            Text("I verified the full fingerprint through a trusted channel.",
                modifier = Modifier.padding(start = 8.dp))
        }
        Button(modifier = Modifier.fillMaxWidth().heightIn(min = 52.dp),
            enabled=!busy && !readingQr && pendingQr == null && !scannerOpen && listening && pinConfirmed && peer.isNotBlank() && peer.trim() !in peers && address.isNotBlank() && fingerprint.trim().matches(Regex("[0-9a-fA-F]{64}")),
            onClick={
                if (busy || !pairingOpen || !manualPairOpen || !pinConfirmed || privatePairOpen ||
                    !privatePairResumed || readingQr || pendingQr != null || scannerOpen) return@Button
                val engine = controls.session ?: return@Button
                val revision = cardRevision
                val permissions = JSONObject().put("files",allowFiles).put("text",allowText).put("clipboard",allowClipboard)
                val request = JSONObject().put("name",peer.trim()).put("address",address.trim())
                    .put("fingerprint",fingerprint.trim()).put("permissions",permissions).put("require_new",true)
                perform {
                    require(TransferService.sessions.value === engine && pairingOpen && cardRevision == revision &&
                        pinConfirmed && privatePairResumed) { "Pairing review changed. Verify the fingerprint again." }
                    call("peers", request)
                    pinConfirmed = false
                    refresh()
                    if (pairingOpen && cardRevision == revision) navigate(ShareSection.Devices)
                    pairingNoticeRecipient = Recipient(request.getString("name"), request.getString("fingerprint").lowercase())
                    notice = "Device paired on this phone. Pair this phone on the other device too."
                }
            }) { Text("Trust verified peer") }
        if (peer.trim() in peers) Text("Already paired. Open that device to edit permissions.")
    }

    @OptIn(ExperimentalLayoutApi::class)
    @Composable
    private fun ScreenState.SendSection(controls: ScreenControls) {
        val session = controls.session
        val listening = session != null
        val destination = controls.destination
        val destinationTrusted = controls.destinationTrusted
        val pick = controls.pick
        SectionHeading("Send to a device", "")
        ShareCard {
            DraftDestination(if (destinationTrusted) destination else null,
                onChange = { navigate(ShareSection.Devices) })
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                FilledTonalButton(onClick={pick.launch(arrayOf("*/*"))},
                    modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                    contentPadding = PaddingValues(horizontal = 6.dp, vertical = 8.dp)) { Text("Choose files") }
                FilledTonalButton(onClick={
                    sharedText=clipboard.primaryClip?.getItemAt(0)?.text?.toString()?.take(16_384).orEmpty()
                }, modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                    contentPadding = PaddingValues(horizontal = 6.dp, vertical = 8.dp)) { Text("Paste clipboard") }
            }
            if(sharedUris.isNotEmpty()) DraftFileCount(sharedUris.size)
            OutlinedTextField(sharedText,{sharedText=it}, modifier=Modifier.fillMaxWidth(), label={Text("Text or link")})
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
        }
        TextButton(onClick = { navigate(ShareSection.SendTools) }) { Text("More actions") }
    }

    @Composable
    private fun ScreenState.SendToolsSection(controls: ScreenControls) {
        SectionHeading("More actions", "")
        if (controls.destinationTrusted && controls.session != null) {
            OutlinedButton(onClick = { navigate(ShareSection.Offer) }, modifier = Modifier.fillMaxWidth()) {
                Text("One-time clipboard sharing")
            }
            TextButton(onClick = { navigate(ShareSection.PeerSettings) }) { Text("Device permissions") }
        }
        TextButton(onClick = { navigate(ShareSection.Tools) }) { Text("Send to multiple devices") }
        TextButton(onClick = { navigate(ShareSection.Clipboard) }) { Text("More clipboard tools") }
    }

    /** Keep the explicit pinned send action in the viewport, even on a narrow
     * portrait display or while the editor scrolls. */
    @Composable
    private fun ScreenState.SendAction(controls: ScreenControls) {
        val listening = controls.session != null
        val destinationTrusted = controls.destinationTrusted
        Button(modifier = Modifier.fillMaxWidth().heightIn(min = 52.dp), enabled=!busy && listening && destinationTrusted && (sharedText.isNotBlank() || sharedUris.isNotEmpty()),onClick={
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
            }) { Text("Send now") }
    }

    @OptIn(ExperimentalLayoutApi::class)
    @Composable
    private fun ScreenState.ClipboardOfferSection(controls: ScreenControls) {
        val session = controls.session
        val listening = session != null
        val destination = controls.destination
        val destinationTrusted = controls.destinationTrusted
        var clipboardReceipt by controls.clipboardReceiptState
        var clipboardFormat by controls.clipboardFormatState
        var awaitingOfferPNG by controls.awaitingOfferPNGState
        var awaitingPNG by controls.awaitingPNGState
        var pendingExport by controls.pendingExportState
        val pickOfferPNG = controls.pickOfferPNG
        val savePNG = controls.savePNG
        SectionHeading("One-time clipboard sharing", "")
        DraftDestination(if (destinationTrusted) destination else null)
        if (destinationTrusted && listening && clipboardOpen) {
            OutlinedTextField(sharedText, { sharedText = it }, modifier = Modifier.fillMaxWidth(),
                label = { Text("Text or link") })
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
                        if (textOfferStillSelected(draft, clipboardFormat, destinationTrusted)) clipboardConsent = draft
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
        clipboardConsent?.takeIf { textOfferStillSelected(it, clipboardFormat, destinationTrusted) }?.let { draft ->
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
                confirmButton = { TextButton(enabled = reviewed && !busy && textOfferStillSelected(draft, clipboardFormat, destinationTrusted), onClick = {
                    if (!reviewed || busy || clipboardConsent !== draft || !textOfferStillSelected(draft, clipboardFormat, destinationTrusted)) return@TextButton
                    clipboardConsent = null
                    busy = true
                    scope.launch(start = CoroutineStart.UNDISPATCHED) {
                        try {
                            val receipt = withContext(Dispatchers.IO) {
                                withContext(Dispatchers.Main.immediate) { require(textOfferStillSelected(draft, clipboardFormat, destinationTrusted)) }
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
    }

    @OptIn(ExperimentalLayoutApi::class)
    @Composable
    private fun ScreenState.PeerSettingsSection(controls: ScreenControls) {
        val listening = controls.session != null
        val destinationTrusted = controls.destinationTrusted
        val destination = controls.destination
        SectionHeading("Device permissions", "")
        DraftDestination(if (destinationTrusted) destination else null)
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
    }

    @OptIn(ExperimentalLayoutApi::class)
    @Composable
    private fun ScreenState.QueueSection(controls: ScreenControls) {
        val listening = controls.session != null
        val askNotifications = controls.askNotifications
        ListScreenHeading("Transfers",
            onRefresh = if (listening && !busy) ({ perform { refresh() } }) else null,
            action = "Tools", onAction = { navigate(ShareSection.TransferTools) })
        if (queue.isEmpty()) EmptyRecord("Nothing queued", "Your outgoing transfers will appear here.")
        for (job in queue.take(30)) {
            ShareCard {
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
            RecordHeader(job.optString("peer"), stateLabel, job.optString("kind").ifBlank { "Transfer" })
            job.optString("error").takeIf { it.isNotBlank() }?.let {
                Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
            }
            if (stage == "sending") TransferProgress(job.optJSONObject("progress"))
            FlowRow(horizontalArrangement=Arrangement.spacedBy(8.dp)) {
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
        }
    }

    @Composable
    private fun ScreenState.TransferToolsSection(controls: ScreenControls) {
        val listening = controls.session != null
        val askNotifications = controls.askNotifications
        SectionHeading("Transfer tools", "")
        if (Build.VERSION.SDK_INT >= 33 &&
            checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
            TextButton(onClick={ askNotifications.launch(Manifest.permission.POST_NOTIFICATIONS) }) {
                Text("Enable transfer notifications")
            }
        }
        TextButton(enabled = !busy && listening, onClick = { cleanupConfirm = true }) { Text("Clear staged files") }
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
    }

    @OptIn(ExperimentalLayoutApi::class)
    @Composable
    private fun ScreenState.InboxSection(controls: ScreenControls) {
        val session = controls.session
        val listening = session != null
        val destination = controls.destination
        val destinationPin = controls.destinationPin
        val destinationTrusted = controls.destinationTrusted
        var awaitingPNG by controls.awaitingPNGState
        var pendingExport by controls.pendingExportState
        val export = controls.export
        ListScreenHeading("Received files",
            onRefresh = if (listening && !busy) ({ perform { refresh() } }) else null,
            action = "Manage", onAction = { navigate(ShareSection.InboxTools) })
        if (!AndroidReceiveCapability.supportsNativeReceive(Build.VERSION.SDK_INT))
            ShareNotice(AndroidReceiveCapability.UNSUPPORTED_VERSION)
        if (inbox.isEmpty()) EmptyRecord("Your inbox is clear", "Verified received items will appear here.")
        for (item in inbox.take(30)) {
            ShareCard {
            RecordHeader(item.optString("name"), "Received", DisplayBytes.format(item.optLong("size")))
            FlowRow(horizontalArrangement=Arrangement.spacedBy(8.dp)) {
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
        TextButton(onClick = { navigate(ShareSection.Clipboard) }) { Text("Clipboard tools") }
    }

    @Composable
    private fun ScreenState.InboxToolsSection(controls: ScreenControls) {
        val session = controls.session
        val listening = session != null
        val awaitingPNG = controls.awaitingPNGState.value
        val pendingExport = controls.pendingExportState.value
        SectionHeading("Inbox tools", "")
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
        TextButton(onClick = { navigate(ShareSection.Clipboard) }) { Text("Clipboard tools") }
    }

    @Composable
    private fun ScreenState.DeviceToolsSection(controls: ScreenControls) {
        SectionHeading("Device tools", "Manage your saved devices and send to several.")
        val session = controls.session
        val active = foreground && privatePairResumed && session != null
        val blocked = busy || exporting || controls.pendingExportState.value != null || savingPNG
        PeerBookPanel(session, active, blocked)
        MultiSendPanel(session, active, blocked)
    }

    @Composable
    private fun ScreenState.ClipboardSection(controls: ScreenControls) {
        val session = controls.session
        val listening = session != null
        val pendingExport = controls.pendingExportState.value
        val destinationTrusted = controls.destinationTrusted
        val destination = controls.destination
        val destinationPin = controls.destinationPin
        SectionHeading("Clipboard tools", "")
        ClipboardSourceInboxPanel(session, foreground && privatePairResumed && listening, busy || exporting || pendingExport != null || savingPNG)
        ClipboardRequestSenderPanel(session, foreground && privatePairResumed && listening, busy || exporting || pendingExport != null || savingPNG)
        ClipboardReferencePanel(session, foreground && privatePairResumed && listening, busy || exporting || pendingExport != null || savingPNG,
            if (destinationTrusted) destination else "", if (destinationTrusted) destinationPin else "")
        ClipboardHistoryPanel(session, foreground && privatePairResumed && listening, busy || exporting || pendingExport != null || savingPNG)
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
