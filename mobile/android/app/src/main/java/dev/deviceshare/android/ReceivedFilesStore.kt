package dev.deviceshare.android

import android.content.ContentValues
import android.content.Context
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.media.MediaMetadataRetriever
import android.net.Uri
import android.os.Build
import android.os.Environment
import android.provider.DocumentsContract
import android.provider.MediaStore
import android.util.LruCache
import android.util.Size
import android.webkit.MimeTypeMap
import androidx.core.content.FileProvider
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.security.MessageDigest
import java.util.Locale

/**
 * Auto-saves every completed received file from the engine's private inbox into
 * Downloads/MeDrop (via MediaStore.Downloads on API 29+) or a user-chosen SAF
 * folder. Copies are verified against size and SHA-256 before publishing and
 * before deleting the private copy. Keeps a small durable ledger so saved rows
 * stay visible and openable even after the engine prunes the missing private file.
 */
internal object ReceivedFilesStore {
    private const val LEDGER_FILE = "received-saved.json"
    private const val PENDING_FILE = "received-pending.json"
    private const val FILE_PROVIDER_AUTHORITY = "dev.deviceshare.android.files"
    private const val DOWNLOAD_SUBDIR = "MeDrop"

    private val lock = Any()
    private val saveLock = Any()
    private val thumbCache = LruCache<String, Bitmap>(48)

    private val _savedItems = MutableStateFlow<List<HomeReceived>>(emptyList())
    val savedItems = _savedItems.asStateFlow()

    private val _hiddenKeys = MutableStateFlow<Set<String>>(emptySet())
    val hiddenKeys = _hiddenKeys.asStateFlow()

    private val _errors = MutableStateFlow<Map<String, String>>(emptyMap())
    val errors = _errors.asStateFlow()

    @Volatile
    private var loaded = false

    fun ensureLoaded(context: Context) {
        if (loaded) return
        synchronized(lock) {
            if (loaded) return
            cleanupOrphanPendingLocked(context)
            loadLedgerLocked(context)
            loaded = true
        }
    }

    private fun ledgerFile(context: Context) = File(context.filesDir, LEDGER_FILE)
    private fun pendingFile(context: Context) = File(context.filesDir, PENDING_FILE)

    private fun loadLedgerLocked(context: Context) {
        val file = ledgerFile(context)
        if (!file.isFile) return
        runCatching {
            val root = JSONObject(file.readText(Charsets.UTF_8))
            val itemsArr = root.optJSONArray("items") ?: JSONArray()
            val items = mutableListOf<HomeReceived>()
            for (i in 0 until itemsArr.length()) {
                val o = itemsArr.optJSONObject(i) ?: continue
                items.add(
                    HomeReceived(
                        transferKey = o.optString("transfer_key"),
                        name = cleanUntrustedText(o.optString("name")),
                        path = o.optString("path"),
                        kind = o.optString("kind", "file"),
                        size = o.optLong("size"),
                        sender = cleanUntrustedText(o.optString("sender")),
                        received = o.optString("received"),
                        digest = o.optString("digest"),
                        savedUri = o.optString("uri"),
                    ),
                )
            }
            val hiddenArr = root.optJSONArray("hidden") ?: JSONArray()
            val hidden = LinkedHashSet<String>()
            for (i in 0 until hiddenArr.length()) {
                val k = hiddenArr.optString(i)
                if (k.isNotEmpty()) hidden.add(k)
            }
            _savedItems.value = items
            _hiddenKeys.value = hidden
        }
    }

    private fun writeLedgerLocked(context: Context) {
        val itemsArr = JSONArray()
        for (item in _savedItems.value.take(500)) {
            itemsArr.put(
                JSONObject()
                    .put("transfer_key", item.transferKey)
                    .put("digest", item.digest)
                    .put("uri", item.savedUri)
                    .put("name", item.name)
                    .put("path", item.path)
                    .put("kind", item.kind)
                    .put("size", item.size)
                    .put("sender", item.sender)
                    .put("received", item.received),
            )
        }
        val hiddenArr = JSONArray()
        for (key in _hiddenKeys.value.take(1000)) {
            hiddenArr.put(key)
        }
        val root = JSONObject().put("items", itemsArr).put("hidden", hiddenArr)
        val target = ledgerFile(context)
        val tmp = File(context.filesDir, "$LEDGER_FILE.tmp")
        tmp.writeText(root.toString(), Charsets.UTF_8)
        tmp.renameTo(target)
    }

    private fun recordPendingLocked(context: Context, uriString: String) {
        runCatching {
            val file = pendingFile(context)
            val arr = if (file.isFile) runCatching { JSONArray(file.readText()) }.getOrDefault(JSONArray()) else JSONArray()
            arr.put(uriString)
            file.writeText(arr.toString(), Charsets.UTF_8)
        }
    }

    private fun clearPendingLocked(context: Context, uriString: String) {
        runCatching {
            val file = pendingFile(context)
            if (!file.isFile) return
            val arr = JSONArray(file.readText())
            val next = JSONArray()
            for (i in 0 until arr.length()) {
                val s = arr.optString(i)
                if (s.isNotEmpty() && s != uriString) next.put(s)
            }
            if (next.length() == 0) file.delete() else file.writeText(next.toString(), Charsets.UTF_8)
        }
    }

    private fun cleanupOrphanPendingLocked(context: Context) {
        val file = pendingFile(context)
        if (!file.isFile) return
        runCatching {
            val arr = JSONArray(file.readText())
            for (i in 0 until arr.length()) {
                val raw = arr.optString(i)
                if (raw.isEmpty()) continue
                val uri = Uri.parse(raw)
                runCatching {
                    if (uri.scheme == "content" && uri.authority == MediaStore.AUTHORITY) {
                        context.contentResolver.delete(uri, null, null)
                    } else if (DocumentsContract.isDocumentUri(context, uri)) {
                        DocumentsContract.deleteDocument(context.contentResolver, uri)
                    }
                }
            }
        }
        file.delete()
    }

    private fun inboxFile(context: Context, relativePath: String): File {
        val root = File(context.filesDir, "engine/inbox").canonicalFile
        require(relativePath.startsWith("inbox/")) { "Unexpected path" }
        val target = File(File(context.filesDir, "engine"), relativePath).canonicalFile
        require(target.path.startsWith(root.path + File.separator)) { "Unsafe path" }
        return target
    }

    private fun sanitizeDisplayName(raw: String): String =
        cleanUntrustedText(raw)
            .replace(Regex("[/\\\\:*?\"<>|\\x00-\\x1f]"), "_")
            .trim()
            .trim('.')
            .take(160)
            .ifBlank { "file" }

    private fun mimeForName(name: String): String {
        val ext = name.substringAfterLast('.', "").lowercase(Locale.ROOT)
        if (ext.isEmpty()) return "application/octet-stream"
        return MimeTypeMap.getSingleton().getMimeTypeFromExtension(ext) ?: "application/octet-stream"
    }

    /**
     * Auto-saves any new file items in [items] to Downloads/MeDrop (API 29+) or
     * the user-chosen SAF folder. Returns the list of newly saved items (for notifications).
     */
    fun processIncoming(context: Context, items: List<HomeReceived>): List<HomeReceived> {
        ensureLoaded(context)
        val newlySaved = mutableListOf<HomeReceived>()
        for (item in items) {
            if (item.kind != "file") continue
            val saved = saveOne(context, item)
            if (saved != null) newlySaved.add(saved)
        }
        return newlySaved
    }

    fun retrySave(context: Context, item: HomeReceived): HomeReceived? {
        ensureLoaded(context)
        synchronized(lock) {
            _errors.value = _errors.value - item.rowKey
        }
        return saveOne(context, item)
    }

    private fun saveOne(context: Context, item: HomeReceived): HomeReceived? = synchronized(saveLock) {
        val key = item.rowKey
        val already = synchronized(lock) {
            _savedItems.value.firstOrNull { it.rowKey == key && it.savedUri.isNotEmpty() }
        }
        if (already != null) {
            // Clean up any leftover private copy if we already published it.
            runCatching {
                val src = inboxFile(context, item.path)
                if (src.isFile) src.delete()
            }
            return@synchronized null
        }

        val treeUriRaw = AppSettings.saveTreeUri(context)
        val useSaf = treeUriRaw.isNotBlank()
        if (!useSaf && Build.VERSION.SDK_INT < 29) {
            // On API 26-28 without a chosen SAF folder, keep the private copy so FileProvider can open it.
            return@synchronized null
        }

        val src = runCatching { inboxFile(context, item.path) }.getOrNull() ?: return@synchronized null
        if (!src.isFile) return@synchronized null

        val destName = sanitizeDisplayName(item.name)
        val mime = mimeForName(destName)
        var createdUri: Uri? = null
        try {
            val uri = if (useSaf) {
                copyToSafTree(context, Uri.parse(treeUriRaw), src, destName, mime, item.size, item.digest) {
                    createdUri = it
                }
            } else {
                copyToMediaStoreDownloads(context, src, destName, mime, item.size, item.digest) {
                    createdUri = it
                }
            }
            // Verified and published: remove the private copy so storage is not doubled.
            src.delete()
            val entry = item.copy(savedUri = uri.toString(), saveError = "")
            synchronized(lock) {
                val next = _savedItems.value.filterNot { it.rowKey == key } + entry
                _savedItems.value = next.sortedByDescending { it.received }
                _errors.value = _errors.value - key
                writeLedgerLocked(context)
            }
            entry
        } catch (_: Exception) {
            createdUri?.let { uri ->
                runCatching {
                    if (useSaf) DocumentsContract.deleteDocument(context.contentResolver, uri)
                    else context.contentResolver.delete(uri, null, null)
                }
                synchronized(lock) { clearPendingLocked(context, uri.toString()) }
            }
            synchronized(lock) {
                _errors.value = _errors.value + (key to "Couldn’t save")
            }
            null
        }
    }

    private fun copyToMediaStoreDownloads(
        context: Context,
        src: File,
        displayName: String,
        mime: String,
        expectedSize: Long,
        expectedDigest: String,
        onCreated: (Uri) -> Unit,
    ): Uri {
        check(Build.VERSION.SDK_INT >= 29)
        val resolver = context.contentResolver
        val values = ContentValues().apply {
            put(MediaStore.Downloads.DISPLAY_NAME, displayName)
            put(MediaStore.Downloads.MIME_TYPE, mime)
            put(MediaStore.Downloads.RELATIVE_PATH, "${Environment.DIRECTORY_DOWNLOADS}/$DOWNLOAD_SUBDIR")
            put(MediaStore.Downloads.IS_PENDING, 1)
        }
        val collection = MediaStore.Downloads.getContentUri(MediaStore.VOLUME_EXTERNAL_PRIMARY)
        val uri = resolver.insert(collection, values) ?: error("MediaStore insert failed")
        onCreated(uri)
        synchronized(lock) { recordPendingLocked(context, uri.toString()) }

        val digest = MessageDigest.getInstance("SHA-256")
        var copied = 0L
        val out = resolver.openOutputStream(uri, "w") ?: error("Could not open Downloads stream")
        out.use { dst ->
            src.inputStream().use { input ->
                val buf = ByteArray(128 * 1024)
                while (true) {
                    val n = input.read(buf)
                    if (n < 0) break
                    dst.write(buf, 0, n)
                    digest.update(buf, 0, n)
                    copied += n
                }
            }
            dst.flush()
        }
        val actualHash = digest.digest().joinToString("") { "%02x".format(it) }
        if (expectedSize >= 0L && copied != expectedSize) error("Size mismatch")
        if (expectedDigest.matches(Regex("[0-9a-f]{64}")) && actualHash != expectedDigest) {
            error("Digest mismatch")
        }

        val publish = ContentValues().apply { put(MediaStore.Downloads.IS_PENDING, 0) }
        val updated = resolver.update(uri, publish, null, null)
        if (updated < 1) error("Failed to publish download")
        synchronized(lock) { clearPendingLocked(context, uri.toString()) }
        return uri
    }

    private fun copyToSafTree(
        context: Context,
        treeUri: Uri,
        src: File,
        displayName: String,
        mime: String,
        expectedSize: Long,
        expectedDigest: String,
        onCreated: (Uri) -> Unit,
    ): Uri {
        val resolver = context.contentResolver
        val parentDocId = DocumentsContract.getTreeDocumentId(treeUri)
        val parentDocUri = DocumentsContract.buildDocumentUriUsingTree(treeUri, parentDocId)
        val uri = DocumentsContract.createDocument(resolver, parentDocUri, mime, displayName)
            ?: error("Could not create document")
        onCreated(uri)
        synchronized(lock) { recordPendingLocked(context, uri.toString()) }

        val digest = MessageDigest.getInstance("SHA-256")
        var copied = 0L
        val out = resolver.openOutputStream(uri, "w") ?: error("Could not open folder stream")
        out.use { dst ->
            src.inputStream().use { input ->
                val buf = ByteArray(128 * 1024)
                while (true) {
                    val n = input.read(buf)
                    if (n < 0) break
                    dst.write(buf, 0, n)
                    digest.update(buf, 0, n)
                    copied += n
                }
            }
            dst.flush()
        }
        val actualHash = digest.digest().joinToString("") { "%02x".format(it) }
        if (expectedSize >= 0L && copied != expectedSize) error("Size mismatch")
        if (expectedDigest.matches(Regex("[0-9a-f]{64}")) && actualHash != expectedDigest) {
            error("Digest mismatch")
        }
        synchronized(lock) { clearPendingLocked(context, uri.toString()) }
        return uri
    }

    fun hideItems(context: Context, keys: Collection<String>) {
        ensureLoaded(context)
        if (keys.isEmpty()) return
        synchronized(lock) {
            _hiddenKeys.value = _hiddenKeys.value + keys
            writeLedgerLocked(context)
        }
    }

    fun unhideItems(context: Context, keys: Collection<String>) {
        ensureLoaded(context)
        if (keys.isEmpty()) return
        synchronized(lock) {
            _hiddenKeys.value = _hiddenKeys.value - keys.toSet()
            writeLedgerLocked(context)
        }
    }

    fun hiddenRecords(context: Context): List<HomeReceived> {
        ensureLoaded(context)
        val hidden = _hiddenKeys.value
        return _savedItems.value.filter { it.rowKey in hidden }
    }

    fun restoreAllHidden(context: Context) {
        ensureLoaded(context)
        synchronized(lock) {
            _hiddenKeys.value = emptySet()
            writeLedgerLocked(context)
        }
    }

    fun uriForOpen(context: Context, item: HomeReceived): Pair<Uri, String>? {
        val mime = mimeForName(item.name)
        if (item.savedUri.isNotEmpty()) {
            return Uri.parse(item.savedUri) to mime
        }
        val file = runCatching { inboxFile(context, item.path) }.getOrNull() ?: return null
        if (!file.isFile) return null
        val uri = FileProvider.getUriForFile(context, FILE_PROVIDER_AUTHORITY, file)
        return uri to mime
    }

    fun buildOpenIntent(context: Context, item: HomeReceived): Intent? {
        val (uri, mime) = uriForOpen(context, item) ?: return null
        val view = Intent(Intent.ACTION_VIEW).apply {
            setDataAndType(uri, mime)
            addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
        }
        return Intent.createChooser(view, cleanUntrustedText(item.name).ifBlank { "Open file" })
            .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
    }

    fun readTextContent(context: Context, item: HomeReceived): String {
        val file = inboxFile(context, item.path)
        return file.inputStream().use { stream ->
            val buf = ByteArray(4096)
            val out = java.io.ByteArrayOutputStream()
            while (true) {
                val n = stream.read(buf)
                if (n < 0) break
                require(out.size() + n <= 1_048_576) { "Text item too large" }
                out.write(buf, 0, n)
            }
            out.toByteArray().toString(Charsets.UTF_8)
        }
    }

    suspend fun loadThumbnail(context: Context, item: HomeReceived): Bitmap? {
        if (item.kind != "file" || !isMediaFilename(item.name)) return null
        val cacheKey = item.rowKey
        thumbCache.get(cacheKey)?.let { return it }
        return withContext(Dispatchers.IO) {
            val bmp = runCatching {
                if (item.savedUri.isNotEmpty()) {
                    val uri = Uri.parse(item.savedUri)
                    if (Build.VERSION.SDK_INT >= 29) {
                        context.contentResolver.loadThumbnail(uri, Size(128, 128), null)
                    } else {
                        decodeStreamThumb(context, uri)
                    }
                } else {
                    val file = inboxFile(context, item.path)
                    if (!file.isFile) return@runCatching null
                    if (isVideoFilename(item.name)) {
                        val retriever = MediaMetadataRetriever()
                        try {
                            retriever.setDataSource(file.absolutePath)
                            retriever.getFrameAtTime(0)
                        } finally {
                            retriever.release()
                        }
                    } else {
                        decodeFileThumb(file)
                    }
                }
            }.getOrNull()
            if (bmp != null) thumbCache.put(cacheKey, bmp)
            bmp
        }
    }

    private fun decodeFileThumb(file: File): Bitmap? {
        val opts = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        BitmapFactory.decodeFile(file.absolutePath, opts)
        if (opts.outWidth <= 0 || opts.outHeight <= 0) return null
        var sample = 1
        while (opts.outWidth / sample > 256 || opts.outHeight / sample > 256) sample *= 2
        return BitmapFactory.decodeFile(file.absolutePath, BitmapFactory.Options().apply { inSampleSize = sample })
    }

    private fun decodeStreamThumb(context: Context, uri: Uri): Bitmap? {
        val opts = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        context.contentResolver.openInputStream(uri)?.use { BitmapFactory.decodeStream(it, null, opts) }
        if (opts.outWidth <= 0 || opts.outHeight <= 0) return null
        var sample = 1
        while (opts.outWidth / sample > 256 || opts.outHeight / sample > 256) sample *= 2
        return context.contentResolver.openInputStream(uri)?.use {
            BitmapFactory.decodeStream(it, null, BitmapFactory.Options().apply { inSampleSize = sample })
        }
    }
}
