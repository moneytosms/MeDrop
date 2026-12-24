package dev.deviceshare.android

import android.Manifest
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.net.nsd.NsdManager
import android.os.Build
import android.os.PersistableBundle
import android.provider.DocumentsContract
import android.provider.OpenableColumns
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.runtime.*
import androidx.compose.ui.platform.LocalContext
import bindings.Session
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject
import java.io.ByteArrayOutputStream
import java.io.File
import java.util.UUID

private sealed class PendingLocalNetAction {
    data object TurnOnReceiving : PendingLocalNetAction()
    data class PairNearby(val nearby: HomeNearby) : PendingLocalNetAction()
}

private const val MAX_TREE_FILES = 200
private const val MAX_TREE_DEPTH = 16

@Composable
internal fun HomeHost(
    foreground: Boolean,
    sharedUris: List<Uri>,
    sharedText: String,
    startedFromShare: Boolean,
    directSharePin: String?,
    appearance: String,
    onAppearanceChange: (String) -> Unit,
    onClearHeldShare: () -> Unit,
    onShareSent: () -> Unit,
    onOpenAdvanced: () -> Unit,
    stageDocuments: (List<Uri>) -> List<String>,
    inboxFile: (String) -> File,
    saveInboxDocument: (JSONObject, Uri) -> Unit,
) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val session by TransferService.sessions.collectAsState()
    val serviceError by TransferService.serviceError.collectAsState()

    var home by remember { mutableStateOf<HomeView?>(null) }
    var engineDown by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf("") }
    var sheet by remember { mutableStateOf<HomeSheetState>(HomeSheetState.None) }
    var sentRecently by remember { mutableStateOf<Map<String, Long>>(emptyMap()) }
    var copiedKey by remember { mutableStateOf<String?>(null) }
    var nsdCandidates by remember { mutableStateOf<List<HomeNearby>>(emptyList()) }
    var pairedEndpoints by remember { mutableStateOf<Set<String>>(emptySet()) }
    var localNetDenied by remember { mutableStateOf(false) }
    var pendingNetAction by remember { mutableStateOf<PendingLocalNetAction?>(null) }
    var notificationsEnabled by remember { mutableStateOf(AppSettings.notifications(context)) }
    var bootStartEnabled by remember { mutableStateOf(AppSettings.bootStart(context)) }
    var bootError by remember { mutableStateOf(AppSettings.bootError(context)) }
    var pendingSendTarget by remember { mutableStateOf<HomePerson?>(null) }
    var pendingSaveItem by remember { mutableStateOf<HomeReceived?>(null) }
    var startAttempted by remember { mutableStateOf(false) }

    val lan = remember {
        LanDiscovery(requireNotNull(context.getSystemService(NsdManager::class.java)))
    }
    val clipboard = remember {
        requireNotNull(context.getSystemService(ClipboardManager::class.java))
    }

    fun startAutoEngine() {
        engineDown = false
        error = ""
        val intent = Intent(context, TransferService::class.java)
            .setAction(TransferService.START)
            .putExtra("listen", "auto")
            .putExtra("name", AppSettings.name(context))
        runCatching { context.startForegroundService(intent) }
            .onFailure {
                engineDown = true
                error = "Android did not allow MeDrop to start"
            }
    }

    fun runAction(block: suspend (Session) -> Unit) {
        val active = TransferService.sessions.value
        if (active == null) {
            error = "MeDrop is stopped"
            return
        }
        error = ""
        scope.launch {
            try {
                block(active)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                error = friendlyErrorText(e.message.orEmpty())
            }
        }
    }

    fun performSetReceiving(on: Boolean) {
        if (on) localNetDenied = false
        runAction { active ->
            if (on) withContext(Dispatchers.IO) { AndroidLocalNetworks.push(context) }
            withContext(Dispatchers.IO) { active.setListening(on) }
        }
    }

    fun performPairNearby(nearby: HomeNearby) {
        runAction { active ->
            withContext(Dispatchers.IO) { active.pairNearbyStart(nearby.name, nearby.address, "") }
        }
    }

    val localNetLauncher = rememberLauncherForActivityResult(
        ActivityResultContracts.RequestPermission(),
    ) { granted ->
        val action = pendingNetAction
        pendingNetAction = null
        if (granted) {
            localNetDenied = false
            when (action) {
                PendingLocalNetAction.TurnOnReceiving -> performSetReceiving(true)
                is PendingLocalNetAction.PairNearby -> performPairNearby(action.nearby)
                null -> Unit
            }
        } else {
            localNetDenied = true
            error = "Allow nearby devices in Settings"
        }
    }

    fun withLocalNetworkPermission(action: PendingLocalNetAction, proceed: () -> Unit) {
        if (!needsLocalNetworkPermission(Build.VERSION.SDK_INT) ||
            LocalNetworkPermission.isGranted(context)
        ) {
            localNetDenied = false
            proceed()
            return
        }
        pendingNetAction = action
        localNetLauncher.launch(PERMISSION_ACCESS_LOCAL_NETWORK)
    }

    val notifLauncher = rememberLauncherForActivityResult(
        ActivityResultContracts.RequestPermission(),
    ) { granted ->
        notificationsEnabled = granted
        AppSettings.setNotifications(context, granted)
    }

    fun sendPathsTo(person: HomePerson, paths: List<String>, fromHeld: Boolean) {
        runAction { active ->
            val payload = JSONObject()
                .put("peer", person.name)
                .put("target_fingerprint", person.fingerprint)
                .put("kind", "file")
                .put("paths", JSONArray(paths))
            withContext(Dispatchers.IO) { active.call("POST", "send", payload.toString()) }
            sheet = HomeSheetState.None
            if (fromHeld) {
                onClearHeldShare()
                if (startedFromShare) onShareSent()
            }
        }
    }

    fun sendTextTo(person: HomePerson, text: String, fromHeld: Boolean) {
        runAction { active ->
            val payload = JSONObject()
                .put("peer", person.name)
                .put("target_fingerprint", person.fingerprint)
                .put("kind", "text")
                .put("text", text)
            withContext(Dispatchers.IO) { active.call("POST", "send", payload.toString()) }
            sheet = HomeSheetState.None
            if (fromHeld) {
                onClearHeldShare()
                if (startedFromShare) onShareSent()
            }
        }
    }

    val pickFiles = rememberLauncherForActivityResult(
        ActivityResultContracts.OpenMultipleDocuments(),
    ) { uris ->
        val target = pendingSendTarget
        pendingSendTarget = null
        if (target == null || uris.isEmpty()) return@rememberLauncherForActivityResult
        runAction { active ->
            val staged = withContext(Dispatchers.IO) { stageDocuments(uris.take(32)) }
            val payload = JSONObject()
                .put("peer", target.name)
                .put("target_fingerprint", target.fingerprint)
                .put("kind", "file")
                .put("paths", JSONArray(staged))
            withContext(Dispatchers.IO) { active.call("POST", "send", payload.toString()) }
            sheet = HomeSheetState.None
        }
    }

    val pickFolder = rememberLauncherForActivityResult(
        ActivityResultContracts.OpenDocumentTree(),
    ) { treeUri ->
        val target = pendingSendTarget
        pendingSendTarget = null
        if (target == null || treeUri == null) return@rememberLauncherForActivityResult
        runAction { active ->
            val root = withContext(Dispatchers.IO) { stageDocumentTree(context, treeUri) }
            val payload = JSONObject()
                .put("peer", target.name)
                .put("target_fingerprint", target.fingerprint)
                .put("kind", "file")
                .put("paths", JSONArray(listOf(root.absolutePath)))
            withContext(Dispatchers.IO) { active.call("POST", "send", payload.toString()) }
            sheet = HomeSheetState.None
        }
    }

    val saveFile = rememberLauncherForActivityResult(
        ActivityResultContracts.CreateDocument("application/octet-stream"),
    ) { uri ->
        val item = pendingSaveItem
        pendingSaveItem = null
        if (item == null || uri == null) return@rememberLauncherForActivityResult
        runAction { active ->
            withContext(Dispatchers.IO) {
                val rawInbox = active.call("GET", "inbox", "")
                val arr = if (rawInbox.trim() == "null") JSONArray() else JSONArray(rawInbox)
                val receipt = (0 until arr.length())
                    .map { arr.getJSONObject(it) }
                    .firstOrNull { it.optString("transfer_key") == item.transferKey && it.optString("path") == item.path }
                    ?: error("That file was moved or deleted")
                saveInboxDocument(receipt, uri)
            }
        }
    }

    // Start the shared engine in auto mode once when Home opens.
    LaunchedEffect(Unit) {
        if (!startAttempted && session == null) {
            startAttempted = true
            startAutoEngine()
        }
    }

    // Refresh permission/boot status when returning from Settings.
    LaunchedEffect(foreground) {
        if (foreground) {
            bootError = AppSettings.bootError(context)
            bootStartEnabled = AppSettings.bootStart(context)
            if (LocalNetworkPermission.isGranted(context)) localNetDenied = false
        }
    }

    // Clear "Sent" checkmarks after 4 seconds, matching desktop.
    LaunchedEffect(sentRecently) {
        if (sentRecently.isEmpty()) return@LaunchedEffect
        delay(4000)
        sentRecently = emptyMap()
    }

    LaunchedEffect(copiedKey) {
        if (copiedKey == null) return@LaunchedEffect
        delay(1500)
        copiedKey = null
    }

    // Long-poll /v1/home off the main thread; cancelled automatically when not visible.
    LaunchedEffect(foreground, session) {
        val active = session
        if (!foreground) return@LaunchedEffect
        if (active == null) {
            if (startAttempted && serviceError.isNotBlank()) engineDown = true
            return@LaunchedEffect
        }
        engineDown = false
        var since = ""
        var misses = 0
        var lastPeopleKey = ""
        while (foreground && TransferService.sessions.value === active) {
            try {
                val raw = withContext(Dispatchers.IO) { active.home(since) }
                if (!foreground || TransferService.sessions.value !== active) break
                val next = parseHomeView(raw)
                val before = home
                since = next.revision
                misses = 0
                home = next
                if (next.pairing != null && sheet is HomeSheetState.Add) {
                    sheet = HomeSheetState.None
                }
                if (before != null && before.revision != next.revision) {
                    val finishedNow = next.sending.filter { s ->
                        s.state == "done" && before.sending.find { it.id == s.id }?.state != "done"
                    }
                    if (finishedNow.isNotEmpty()) {
                        val now = System.currentTimeMillis()
                        sentRecently = sentRecently + finishedNow.associate { it.fingerprint to now }
                    }
                }
                val peopleKey = next.people.joinToString(",") { it.fingerprint }
                if (peopleKey != lastPeopleKey) {
                    lastPeopleKey = peopleKey
                    withContext(Dispatchers.IO) {
                        runCatching {
                            pairedEndpoints = parsePairedEndpoints(active.call("GET", "peers", ""))
                            DirectShareShortcuts.update(context, next.people)
                        }
                    }
                }
            } catch (e: CancellationException) {
                throw e
            } catch (_: Exception) {
                since = ""
                if (!foreground || TransferService.sessions.value !== active) break
                if (++misses > 1) engineDown = true
                delay(1500)
            }
        }
    }

    // Keep NsdManager discovery running only while Home is visible and permitted.
    DisposableEffect(foreground, localNetDenied) {
        if (foreground && LocalNetworkPermission.isGranted(context)) {
            lan.start(
                onResults = { found ->
                    nsdCandidates = found.map { HomeNearby(it.label, it.address) }
                },
                onFailure = { /* QR and manual pairing still work */ },
            )
        } else {
            lan.stop()
            nsdCandidates = emptyList()
        }
        onDispose { lan.stop() }
    }

    var selfAddresses by remember { mutableStateOf<Set<String>>(emptySet()) }
    LaunchedEffect(home?.self?.address) {
        val currentAddr = home?.self?.address.orEmpty()
        selfAddresses = withContext(Dispatchers.IO) {
            val list = mutableSetOf<String>()
            if (currentAddr.isNotBlank()) list.add(currentAddr)
            val port = parseEndpointPort(currentAddr)
            if (port != null) {
                for (net in runCatching { AndroidLocalNetworks.collect(context) }.getOrDefault(emptyList())) {
                    list.add("${net.address}:$port")
                }
            }
            list
        }
    }
    val nearbyMerged = remember(home?.nearby, nsdCandidates, selfAddresses, pairedEndpoints) {
        mergeNearbyDevices(
            engineNearby = home?.nearby.orEmpty(),
            nsdCandidates = nsdCandidates,
            selfAddresses = selfAddresses,
            pairedAddresses = pairedEndpoints,
        )
    }

    val heldCount = sharedUris.size + if (sharedText.isNotBlank()) 1 else 0
    val heldLabel = remember(sharedUris, sharedText) {
        when {
            sharedUris.size > 1 -> countLabel(sharedUris.size, "item")
            sharedUris.size == 1 -> displayNameForUri(context, sharedUris.first())
            sharedText.isNotBlank() -> "Text"
            else -> ""
        }
    }
    val highlightedPin = remember(directSharePin, home?.people, heldCount) {
        if (heldCount > 0 && directSharePin != null &&
            home?.people?.any { it.mine && it.fingerprint == directSharePin } == true
        ) directSharePin else null
    }

    val currentSharedUris by rememberUpdatedState(sharedUris)
    val currentSharedText by rememberUpdatedState(sharedText)
    val currentStartedFromShare by rememberUpdatedState(startedFromShare)
    val currentOnClearHeldShare by rememberUpdatedState(onClearHeldShare)
    val currentOnShareSent by rememberUpdatedState(onShareSent)
    val currentOnOpenAdvanced by rememberUpdatedState(onOpenAdvanced)
    val currentOnAppearanceChange by rememberUpdatedState(onAppearanceChange)

    val callbacks = remember(context) {
        HomeScreenCallbacks(
            onStartEngine = { startAutoEngine() },
            onSetReceiving = { on ->
                if (on) withLocalNetworkPermission(PendingLocalNetAction.TurnOnReceiving) {
                    performSetReceiving(true)
                } else {
                    performSetReceiving(false)
                }
            },
            onPairNearby = { nearby ->
                withLocalNetworkPermission(PendingLocalNetAction.PairNearby(nearby)) {
                    performPairNearby(nearby)
                }
            },
            onPairCard = { card ->
                runAction { active ->
                    withContext(Dispatchers.IO) { active.pairNearbyStart("", "", card) }
                }
            },
            onConfirmPairing = { id, mine ->
                runAction { active ->
                    val mode = if (mine) "automatic" else "manual"
                    withContext(Dispatchers.IO) { active.pairNearbyConfirm(id, mode) }
                }
            },
            onCancelPairing = { id ->
                runAction { active ->
                    withContext(Dispatchers.IO) { active.pairNearbyCancel(id) }
                }
            },
            onLoadPairingCard = {
                val active = TransferService.sessions.value ?: return@HomeScreenCallbacks null
                runCatching {
                    val raw = withContext(Dispatchers.IO) { active.pairNearbyCard() }
                    val obj = JSONObject(raw)
                    obj.optString("card") to obj.optString("qr_png")
                }.getOrNull()
            },
            onAnswerIncoming = { id, accept ->
                runAction { active ->
                    withContext(Dispatchers.IO) { active.answerIncoming(id, accept) }
                }
            },
            onPickFiles = { person ->
                pendingSendTarget = person
                runCatching { pickFiles.launch(arrayOf("*/*")) }
                    .onFailure { pendingSendTarget = null; error = "No file picker available" }
            },
            onPickFolder = { person ->
                pendingSendTarget = person
                runCatching { pickFolder.launch(null) }
                    .onFailure { pendingSendTarget = null; error = "No folder picker available" }
            },
            onSendText = { person, text -> sendTextTo(person, text, fromHeld = false) },
            onSendHeld = { person ->
                val uris = currentSharedUris
                val text = currentSharedText
                val fromShare = currentStartedFromShare
                if (uris.isNotEmpty()) {
                    runAction { active ->
                        val staged = withContext(Dispatchers.IO) { stageDocuments(uris.take(32)) }
                        val filePayload = JSONObject()
                            .put("peer", person.name)
                            .put("target_fingerprint", person.fingerprint)
                            .put("kind", "file")
                            .put("paths", JSONArray(staged))
                        withContext(Dispatchers.IO) { active.call("POST", "send", filePayload.toString()) }
                        if (text.isNotBlank()) {
                            val textPayload = JSONObject()
                                .put("peer", person.name)
                                .put("target_fingerprint", person.fingerprint)
                                .put("kind", "text")
                                .put("text", text)
                            withContext(Dispatchers.IO) { active.call("POST", "send", textPayload.toString()) }
                        }
                        currentOnClearHeldShare()
                        if (fromShare) currentOnShareSent()
                    }
                } else if (text.isNotBlank()) {
                    runAction { active ->
                        val payload = JSONObject()
                            .put("peer", person.name)
                            .put("target_fingerprint", person.fingerprint)
                            .put("kind", "text")
                            .put("text", text)
                        withContext(Dispatchers.IO) { active.call("POST", "send", payload.toString()) }
                        currentOnClearHeldShare()
                        if (fromShare) currentOnShareSent()
                    }
                }
            },
            onClearHeld = { currentOnClearHeldShare() },
            onQueueAction = { id, action ->
                runAction { active ->
                    val payload = JSONObject().put("id", id).put("action", action)
                    withContext(Dispatchers.IO) { active.call("POST", "queue", payload.toString()) }
                }
            },
            onSetMine = { person, mine ->
                runAction { active ->
                    withContext(Dispatchers.IO) { active.setDeviceMine(person.name, person.fingerprint, mine) }
                }
            },
            onRemovePerson = { person ->
                runAction { active ->
                    val payload = JSONObject()
                        .put("name", person.name)
                        .put("fingerprint", person.fingerprint)
                        .put("require_existing", true)
                    withContext(Dispatchers.IO) { active.call("POST", "revoke", payload.toString()) }
                }
            },
            onSaveReceived = { item ->
                pendingSaveItem = item
                val suggested = cleanUntrustedText(item.name).ifBlank { "received-file" }
                runCatching { saveFile.launch(suggested) }
                    .onFailure { pendingSaveItem = null; error = "No file picker available" }
            },
            onCopyReceived = { item ->
                runAction { _ ->
                    val text = withContext(Dispatchers.IO) {
                        inboxFile(item.path).inputStream().use { stream ->
                            val out = ByteArrayOutputStream()
                            val buf = ByteArray(4096)
                            while (true) {
                                val n = stream.read(buf)
                                if (n < 0) break
                                require(out.size() + n <= 1_048_576) { "Text item too large" }
                                out.write(buf, 0, n)
                            }
                            out.toByteArray().toString(Charsets.UTF_8)
                        }
                    }
                    val clip = ClipData.newPlainText("Received text", text)
                    clip.description.extras = PersistableBundle().apply {
                        putBoolean("android.content.extra.IS_SENSITIVE", true)
                    }
                    clipboard.setPrimaryClip(clip)
                    copiedKey = item.path
                }
            },
            onToggleNotifications = { want ->
                if (want && Build.VERSION.SDK_INT >= 33 &&
                    context.checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED
                ) {
                    notifLauncher.launch(Manifest.permission.POST_NOTIFICATIONS)
                } else {
                    notificationsEnabled = want
                    AppSettings.setNotifications(context, want)
                }
            },
            onToggleBootStart = { want ->
                bootStartEnabled = want
                AppSettings.setBootStart(context, want)
            },
            onSetAppearance = { mode ->
                AppSettings.setAppearance(context, mode)
                currentOnAppearanceChange(mode)
            },
            onOpenAdvanced = { currentOnOpenAdvanced() },
            onOpenAppSettings = { LocalNetworkPermission.openAppSettings(context) },
            onDismissError = { error = "" },
        )
    }

    HomeScreen(
        home = home,
        engineDown = engineDown,
        error = error.ifBlank { if (engineDown) serviceError else "" },
        heldCount = heldCount,
        heldLabel = heldLabel,
        highlightedPin = highlightedPin,
        sentRecently = sentRecently,
        nearbyMerged = nearbyMerged,
        localNetworkDenied = localNetDenied,
        notificationsEnabled = notificationsEnabled,
        bootStartEnabled = bootStartEnabled,
        bootError = bootError,
        appearance = appearance,
        copiedKey = copiedKey,
        sheet = sheet,
        onSheetChange = { sheet = it },
        callbacks = callbacks,
    )
}

private fun displayNameForUri(context: Context, uri: Uri): String {
    val raw = runCatching {
        context.contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use {
            if (it.moveToFirst()) it.getString(0) else null
        }
    }.getOrNull().orEmpty()
    return cleanUntrustedText(raw).trim().ifBlank { "1 item" }
}

private fun sanitizeFileSegment(raw: String): String =
    cleanUntrustedText(raw)
        .replace(Regex("[^A-Za-z0-9._ -]"), "_")
        .take(120)
        .trim()
        .takeUnless { it.isEmpty() || it == "." || it == ".." }
        ?: "item"

/**
 * Copies a SAF document tree into a bounded app-private outbox folder so the
 * shared engine can send it with its directory structure intact.
 */
private fun stageDocumentTree(context: Context, treeUri: Uri): File {
    val resolver = context.contentResolver
    val rootDocId = DocumentsContract.getTreeDocumentId(treeUri)
    val rootName = runCatching {
        val docUri = DocumentsContract.buildDocumentUriUsingTree(treeUri, rootDocId)
        resolver.query(docUri, arrayOf(DocumentsContract.Document.COLUMN_DISPLAY_NAME), null, null, null)?.use {
            if (it.moveToFirst()) it.getString(0) else null
        }
    }.getOrNull().orEmpty()
    val outboxRoot = File(context.filesDir, "outbox").apply { mkdirs() }
    val batchDir = File(outboxRoot, UUID.randomUUID().toString()).apply { check(mkdir()) }
    val destRoot = File(batchDir, sanitizeFileSegment(rootName.ifBlank { "folder" })).apply { check(mkdir()) }
    var fileCount = 0
    val available = outboxRoot.usableSpace - 32L * 1024 * 1024
    var copiedBytes = 0L

    fun copyNode(docId: String, targetDir: File, depth: Int) {
        require(depth <= MAX_TREE_DEPTH) { "Folder is nested too deeply" }
        val childrenUri = DocumentsContract.buildChildDocumentsUriUsingTree(treeUri, docId)
        val projection = arrayOf(
            DocumentsContract.Document.COLUMN_DOCUMENT_ID,
            DocumentsContract.Document.COLUMN_DISPLAY_NAME,
            DocumentsContract.Document.COLUMN_MIME_TYPE,
        )
        resolver.query(childrenUri, projection, null, null, null)?.use { cursor ->
            val usedNames = HashSet<String>()
            while (cursor.moveToNext()) {
                val childId = cursor.getString(0) ?: continue
                val baseName = sanitizeFileSegment(cursor.getString(1).orEmpty())
                val mime = cursor.getString(2).orEmpty()
                if (baseName.startsWith(".")) continue
                val childName = uniqueSanitizedFilename(baseName, usedNames)
                usedNames.add(childName)
                if (mime == DocumentsContract.Document.MIME_TYPE_DIR) {
                    val sub = File(targetDir, childName)
                    if (!sub.exists()) sub.mkdir()
                    copyNode(childId, sub, depth + 1)
                } else {
                    require(++fileCount <= MAX_TREE_FILES) { "Too many files in folder" }
                    val fileUri = DocumentsContract.buildDocumentUriUsingTree(treeUri, childId)
                    val dstFile = File(targetDir, childName)
                    val input = resolver.openInputStream(fileUri) ?: continue
                    input.use { src ->
                        dstFile.outputStream().use { dst ->
                            val buf = ByteArray(128 * 1024)
                            while (true) {
                                val n = src.read(buf)
                                if (n < 0) break
                                copiedBytes += n
                                require(copiedBytes <= available) { "Not enough free storage" }
                                dst.write(buf, 0, n)
                            }
                        }
                    }
                }
            }
        }
    }

    return try {
        require(available > 0) { "Not enough free storage" }
        copyNode(rootDocId, destRoot, 0)
        require(fileCount > 0) { "No files in folder" }
        destRoot
    } catch (e: Exception) {
        batchDir.deleteRecursively()
        throw e
    }
}
