package dev.deviceshare.android

import android.Manifest
import android.app.Activity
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
import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.SnackbarDuration
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.SnackbarResult
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import bindings.Session
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject

private sealed class AppRoute {
    data object Home : AppRoute()
    data class Device(val fingerprint: String) : AppRoute()
    data object Settings : AppRoute()
    data object Hidden : AppRoute()
    data object Connection : AppRoute()
    data object About : AppRoute()
}

private sealed class PendingLocalNetAction {
    data object TurnOnReceiving : PendingLocalNetAction()
    data class PairNearby(val nearby: HomeNearby) : PendingLocalNetAction()
}

@Composable
internal fun HomeHost(
    activity: Activity,
    foreground: Boolean,
    resumed: Boolean,
    sharedUris: List<Uri>,
    sharedText: String,
    startedFromShare: Boolean,
    directSharePin: String?,
    pendingOpenReceivedKey: String?,
    pendingStickerId: String?,
    appearance: String,
    onAppearanceChange: (String) -> Unit,
    onClearHeldShare: () -> Unit,
    onConsumeOpenReceived: () -> Unit,
    onConsumeSticker: () -> Unit,
    onShareSent: () -> Unit,
    stageDocuments: (List<Uri>) -> List<String>,
) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val session by TransferService.sessions.collectAsState()
    val serviceError by TransferService.serviceError.collectAsState()
    val savedLedger by ReceivedFilesStore.savedItems.collectAsState()
    val hiddenKeys by ReceivedFilesStore.hiddenKeys.collectAsState()
    val saveErrors by ReceivedFilesStore.errors.collectAsState()

    var route by remember { mutableStateOf<AppRoute>(AppRoute.Home) }
    var addSheetOpen by remember { mutableStateOf(false) }
    var home by remember { mutableStateOf<HomeView?>(null) }
    var engineDown by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf("") }
    var sentRecently by remember { mutableStateOf<Map<String, Long>>(emptyMap()) }
    var copiedKey by remember { mutableStateOf<String?>(null) }
    var nsdCandidates by remember { mutableStateOf<List<HomeNearby>>(emptyList()) }
    var pairedEndpoints by remember { mutableStateOf<Set<String>>(emptySet()) }
    var peerPerms by remember { mutableStateOf<Map<String, PeerPermissions>>(emptyMap()) }
    var localNetDenied by remember { mutableStateOf(false) }
    var pendingNetAction by remember { mutableStateOf<PendingLocalNetAction?>(null) }
    var notificationsEnabled by remember { mutableStateOf(true) }
    var bootStartEnabled by remember { mutableStateOf(false) }
    var bootError by remember { mutableStateOf("") }
    var saveTreeUri by remember { mutableStateOf("") }
    var saveTreeLabel by remember { mutableStateOf("") }
    var nfcAvailability by remember { mutableStateOf<NfcAvailability>(NfcAvailability.Unavailable) }
    var cachedPairCard by remember { mutableStateOf("") }
    var cachedPairAddrs by remember { mutableStateOf<List<String>>(emptyList()) }
    var tapRingTrigger by remember { mutableLongStateOf(0L) }
    var stickerWritePerson by remember { mutableStateOf<HomePerson?>(null) }
    var stickerOverwriteConfirm by remember { mutableStateOf(false) }
    var stickerAllowOverwrite by remember { mutableStateOf(false) }
    var stickerMessage by remember { mutableStateOf("") }
    var stickerVersion by remember { mutableLongStateOf(0L) }
    var pendingSendTarget by remember { mutableStateOf<HomePerson?>(null) }
    var pendingPeerPicTarget by remember { mutableStateOf<HomePerson?>(null) }
    var startAttempted by remember { mutableStateOf(false) }

    val snackbarHostState = remember { SnackbarHostState() }
    val lan = remember { LanDiscovery(requireNotNull(context.getSystemService(NsdManager::class.java))) }
    val clipboard = remember { requireNotNull(context.getSystemService(ClipboardManager::class.java)) }

    val defaultSaveLabel = if (Build.VERSION.SDK_INT >= 29) "Downloads/MeDrop" else "App inbox"
    val effectiveSaveLabel = saveTreeLabel.ifBlank { defaultSaveLabel }

    fun startEngine(listen: String? = null) {
        engineDown = false
        error = ""
        val intent = Intent(context, TransferService::class.java)
            .setAction(TransferService.START)
            .apply {
                if (listen != null) putExtra("listen", listen)
            }
        runCatching { context.startForegroundService(intent) }
            .onFailure {
                engineDown = true
                error = "Android did not allow MeDrop to start"
            }
    }

    fun restartWithListen(listen: String) {
        scope.launch {
            context.stopService(Intent(context, TransferService::class.java))
            repeat(40) {
                if (TransferService.sessions.value == null) return@repeat
                delay(100)
            }
            delay(150)
            startEngine(listen)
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

    fun showMessage(text: String) {
        scope.launch {
            snackbarHostState.showSnackbar(text, duration = SnackbarDuration.Short)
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
        if (!needsLocalNetworkPermission(Build.VERSION.SDK_INT) || LocalNetworkPermission.isGranted(context)) {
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
        }
    }

    val pickPhotos = rememberLauncherForActivityResult(
        ActivityResultContracts.PickMultipleVisualMedia(20),
    ) { uris ->
        val target = pendingSendTarget
        pendingSendTarget = null
        if (target == null || uris.isEmpty()) return@rememberLauncherForActivityResult
        runAction { active ->
            val staged = withContext(Dispatchers.IO) { stageDocuments(uris.take(20)) }
            val payload = JSONObject()
                .put("peer", target.name)
                .put("target_fingerprint", target.fingerprint)
                .put("kind", "file")
                .put("paths", JSONArray(staged))
            withContext(Dispatchers.IO) { active.call("POST", "send", payload.toString()) }
        }
    }

    val pickSelfPicture = rememberLauncherForActivityResult(
        ActivityResultContracts.PickVisualMedia(),
    ) { uri ->
        if (uri == null) return@rememberLauncherForActivityResult
        runAction { active ->
            withContext(Dispatchers.IO) {
                val jpeg = DevicePictureStore.transcodeChosenPhoto(context, uri)
                active.putSelfPicture(jpeg, "chosen")
                DevicePictureStore.invalidate(context, "")
            }
        }
    }

    val pickPeerPicture = rememberLauncherForActivityResult(
        ActivityResultContracts.PickVisualMedia(),
    ) { uri ->
        val target = pendingPeerPicTarget
        pendingPeerPicTarget = null
        if (target == null || uri == null) return@rememberLauncherForActivityResult
        runAction { active ->
            withContext(Dispatchers.IO) {
                val jpeg = DevicePictureStore.transcodeChosenPhoto(context, uri)
                active.putPeerPicture(target.fingerprint, jpeg)
                DevicePictureStore.invalidate(context, target.fingerprint)
            }
        }
    }

    val pickSaveFolder = rememberLauncherForActivityResult(
        ActivityResultContracts.OpenDocumentTree(),
    ) { treeUri ->
        if (treeUri == null) return@rememberLauncherForActivityResult
        runCatching {
            val flags = Intent.FLAG_GRANT_READ_URI_PERMISSION or Intent.FLAG_GRANT_WRITE_URI_PERMISSION
            context.contentResolver.takePersistableUriPermission(treeUri, flags)
            val docId = DocumentsContract.getTreeDocumentId(treeUri)
            val label = docId.substringAfterLast(':').substringAfterLast('/').ifBlank { "Chosen folder" }
            AppSettings.setSaveTree(context, treeUri.toString(), label)
            saveTreeUri = treeUri.toString()
            saveTreeLabel = label
        }.onFailure {
            showMessage("Couldn’t use that folder")
        }
    }

    BackHandler(enabled = route !is AppRoute.Home) {
        error = ""
        route = when (route) {
            AppRoute.Hidden, AppRoute.Connection, AppRoute.About -> AppRoute.Settings
            else -> AppRoute.Home
        }
    }

    // Start engine and load preferences/ledger off the main thread.
    LaunchedEffect(Unit) {
        if (!startAttempted && session == null) {
            startAttempted = true
            startEngine()
        }
        val (notifs, boot, bErr, treeUri, treeLabel) = withContext(Dispatchers.IO) {
            ReceivedFilesStore.ensureLoaded(context)
            listOf(
                AppSettings.notifications(context),
                AppSettings.bootStart(context),
                AppSettings.bootError(context),
                AppSettings.saveTreeUri(context),
                AppSettings.saveTreeLabel(context),
            )
        }
        notificationsEnabled = notifs as Boolean
        bootStartEnabled = boot as Boolean
        bootError = bErr as String
        saveTreeUri = treeUri as String
        saveTreeLabel = treeLabel as String
    }

    LaunchedEffect(foreground) {
        if (foreground) {
            val (bErr, bOn, nfc) = withContext(Dispatchers.IO) {
                ReceivedFilesStore.pruneMissing(context, force = true)
                Triple(
                    AppSettings.bootError(context),
                    AppSettings.bootStart(context),
                    NfcTapController.availability(context),
                )
            }
            bootError = bErr
            bootStartEnabled = bOn
            nfcAvailability = nfc
            if (LocalNetworkPermission.isGranted(context)) localNetDenied = false
        }
    }

    LaunchedEffect(resumed) {
        if (resumed) {
            nfcAvailability = withContext(Dispatchers.IO) { NfcTapController.availability(context) }
        }
    }

    LaunchedEffect(sentRecently) {
        if (sentRecently.isEmpty()) return@LaunchedEffect
        delay(4000)
        sentRecently = emptyMap()
    }

    LaunchedEffect(copiedKey) {
        if (copiedKey == null) return@LaunchedEffect
        delay(3000)
        copiedKey = null
    }

    // Long-poll /v1/home while app is visible.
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
                if (next.pairing != null && addSheetOpen) {
                    addSheetOpen = false
                }
                if (next.received.isNotEmpty()) {
                    withContext(Dispatchers.IO) {
                        ReceivedFilesStore.processIncoming(context, next.received)
                    }
                }
                withContext(Dispatchers.IO) {
                    ReceivedFilesStore.pruneMissing(context, force = false)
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
                val peopleKey = next.people.joinToString(",") { "${it.fingerprint}:${it.displayLabel}" }
                if (peopleKey != lastPeopleKey) {
                    lastPeopleKey = peopleKey
                    withContext(Dispatchers.IO) {
                        runCatching {
                            val peersRaw = active.call("GET", "peers", "")
                            pairedEndpoints = parsePairedEndpoints(peersRaw)
                            val arr = if (peersRaw.trim() == "null") JSONArray() else JSONArray(peersRaw)
                            val permsMap = HashMap<String, PeerPermissions>()
                            for (i in 0 until arr.length()) {
                                val p = arr.getJSONObject(i)
                                val pin = p.optString("fingerprint")
                                val pr = p.optJSONObject("permissions")
                                if (pin.isNotEmpty()) {
                                    permsMap[pin] = PeerPermissions(
                                        files = pr?.optBoolean("files", true) ?: true,
                                        text = pr?.optBoolean("text", true) ?: true,
                                        clipboard = pr?.optBoolean("clipboard", true) ?: true,
                                    )
                                }
                            }
                            peerPerms = permsMap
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

    // Watch wallpaper colors while foregrounded on API 27+.
    DisposableEffect(foreground, session) {
        val active = session
        val token = if (foreground && active != null) {
            DevicePictureStore.registerWallpaperListener(context) { colors ->
                Thread { DevicePictureStore.pushWallpaperIfChanged(context, active, colors) }.start()
            }
        } else null
        onDispose { DevicePictureStore.unregisterWallpaperListener(context, token) }
    }

    // NsdManager discovery while foregrounded & permitted.
    DisposableEffect(foreground, localNetDenied) {
        if (foreground && LocalNetworkPermission.isGranted(context)) {
            lan.start(
                onResults = { found -> nsdCandidates = found.map { HomeNearby(it.label, it.address) } },
                onFailure = {},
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
        val (addrs, pairAddrs) = withContext(Dispatchers.IO) {
            val list = mutableSetOf<String>()
            val candidates = mutableListOf<String>()
            if (currentAddr.isNotBlank()) {
                list.add(currentAddr)
                if (isPrivatePairEndpoint(currentAddr)) candidates.add(currentAddr)
            }
            val port = parseEndpointPort(currentAddr)
            if (port != null) {
                for (net in runCatching { AndroidLocalNetworks.collect(context) }.getOrDefault(emptyList())) {
                    val ep = "${net.address}:$port"
                    list.add(ep)
                    if (isPrivatePairEndpoint(ep)) candidates.add(ep)
                }
            }
            list to candidates.distinct().take(NfcTapProtocol.MAX_ADDR_CANDIDATES)
        }
        selfAddresses = addrs
        cachedPairAddrs = pairAddrs
    }

    // Keep the current v1 pairing card cached off-thread so NFC HCE answers immediately.
    LaunchedEffect(session, home?.self?.address, home?.listening?.on, home?.listening?.reachable) {
        val active = session
        val ready = home?.let { (it.listening.on || it.listening.fixed) && it.listening.reachable } ?: false
        if (active == null || !ready) {
            cachedPairCard = ""
            return@LaunchedEffect
        }
        cachedPairCard = withContext(Dispatchers.IO) {
            runCatching {
                val raw = active.prepareNearbyCard()
                JSONObject(raw).optString("card")
            }.getOrDefault("")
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

    val mergedReceived = remember(home?.received, savedLedger, hiddenKeys, saveErrors) {
        mergeReceivedItems(
            engineItems = home?.received.orEmpty(),
            savedItems = savedLedger,
            hiddenKeys = hiddenKeys,
        ).map { item ->
            val err = saveErrors[item.rowKey]
            if (err != null) item.copy(saveError = err) else item
        }
    }

    // Open a file if launched from a received-file notification.
    LaunchedEffect(pendingOpenReceivedKey, mergedReceived) {
        val key = pendingOpenReceivedKey ?: return@LaunchedEffect
        val item = mergedReceived.firstOrNull { it.rowKey == key } ?: return@LaunchedEffect
        onConsumeOpenReceived()
        val intent = ReceivedFilesStore.buildOpenIntent(context, item)
        if (intent != null) runCatching { context.startActivity(intent) }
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

    fun renameSelf(next: String) {
        AppSettings.setName(context, next)
        runAction { active ->
            withContext(Dispatchers.IO) { active.setSelfName(next) }
        }
    }

    fun sendClipboardTo(person: HomePerson) {
        val clip = clipboard.primaryClip
        if (clip == null || clip.itemCount == 0) {
            showMessage("Nothing copied")
            return
        }
        val first = clip.getItemAt(0)
        val uri = first.uri
        if (uri != null && uri.scheme == "content") {
            val mime = context.contentResolver.getType(uri).orEmpty()
            if (mime.startsWith("image/")) {
                runAction { active ->
                    val staged = withContext(Dispatchers.IO) { stageDocuments(listOf(uri)) }
                    val payload = JSONObject()
                        .put("peer", person.name)
                        .put("target_fingerprint", person.fingerprint)
                        .put("kind", "file")
                        .put("paths", JSONArray(staged))
                    withContext(Dispatchers.IO) { active.call("POST", "send", payload.toString()) }
                    showMessage("Sending image")
                }
                return
            }
        }
        val text = first.coerceToText(context)?.toString().orEmpty()
        if (text.isBlank()) {
            showMessage("Nothing copied")
            return
        }
        runAction { active ->
            val payload = JSONObject()
                .put("peer", person.name)
                .put("target_fingerprint", person.fingerprint)
                .put("kind", "text")
                .put("text", text)
            withContext(Dispatchers.IO) { active.call("POST", "send", payload.toString()) }
            showMessage("Sent clipboard")
        }
    }

    val homeCallbacks = remember(context) {
        HomeScreenCallbacks(
            onStartEngine = { startEngine() },
            onSetReceiving = { on ->
                if (on) withLocalNetworkPermission(PendingLocalNetAction.TurnOnReceiving) {
                    performSetReceiving(true)
                } else {
                    performSetReceiving(false)
                }
            },
            onRenameSelf = ::renameSelf,
            onOpenAdd = { error = ""; addSheetOpen = true },
            onOpenSettings = { error = ""; route = AppRoute.Settings },
            onOpenPerson = { person -> error = ""; route = AppRoute.Device(person.fingerprint) },
            onPairNearby = { nearby ->
                withLocalNetworkPermission(PendingLocalNetAction.PairNearby(nearby)) {
                    performPairNearby(nearby)
                }
            },
            onSendHeld = { person ->
                val uris = currentSharedUris
                val text = currentSharedText
                val fromShare = currentStartedFromShare
                runAction { active ->
                    if (uris.isNotEmpty()) {
                        val staged = withContext(Dispatchers.IO) { stageDocuments(uris.take(32)) }
                        val filePayload = JSONObject()
                            .put("peer", person.name)
                            .put("target_fingerprint", person.fingerprint)
                            .put("kind", "file")
                            .put("paths", JSONArray(staged))
                        withContext(Dispatchers.IO) { active.call("POST", "send", filePayload.toString()) }
                    }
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
            },
            onClearHeld = { currentOnClearHeldShare() },
            onOpenReceived = { item ->
                val intent = ReceivedFilesStore.buildOpenIntent(context, item)
                if (intent != null) {
                    runCatching { context.startActivity(intent) }
                        .onFailure { showMessage("No app to open this file") }
                } else {
                    showMessage("File is no longer here")
                }
            },
            onCopyReceived = { item ->
                scope.launch {
                    runCatching {
                        val text = withContext(Dispatchers.IO) { ReceivedFilesStore.readTextContent(context, item) }
                        val clip = ClipData.newPlainText("Received text", text)
                        clip.description.extras = PersistableBundle().apply {
                            putBoolean("android.content.extra.IS_SENSITIVE", true)
                        }
                        clipboard.setPrimaryClip(clip)
                        copiedKey = item.rowKey
                    }.onFailure {
                        showMessage("Couldn’t copy")
                    }
                }
            },
            onRetrySave = { item ->
                scope.launch {
                    val saved = withContext(Dispatchers.IO) { ReceivedFilesStore.retrySave(context, item) }
                    if (saved == null) showMessage("Couldn’t save")
                }
            },
            onHideReceived = { items ->
                val keys = items.map { it.rowKey }
                ReceivedFilesStore.hideItems(context, keys)
                scope.launch {
                    val res = snackbarHostState.showSnackbar(
                        message = "Hidden",
                        actionLabel = "Undo",
                        duration = SnackbarDuration.Short,
                    )
                    if (res == SnackbarResult.ActionPerformed) {
                        ReceivedFilesStore.unhideItems(context, keys)
                    }
                }
            },
            onClearReceived = { items ->
                val keys = items.map { it.rowKey }
                ReceivedFilesStore.hideItems(context, keys)
                scope.launch {
                    val res = snackbarHostState.showSnackbar(
                        message = "Cleared",
                        actionLabel = "Undo",
                        duration = SnackbarDuration.Short,
                    )
                    if (res == SnackbarResult.ActionPerformed) {
                        ReceivedFilesStore.unhideItems(context, keys)
                    } else {
                        TransferService.sessions.value?.let { active ->
                            withContext(Dispatchers.IO) { runCatching { active.clearInbox() } }
                        }
                    }
                }
            },
            onOpenAppSettings = { LocalNetworkPermission.openAppSettings(context) },
            onOpenNfcSettings = { NfcTapController.openNfcSettings(context) },
        )
    }

    val currentHome by rememberUpdatedState(home)
    val currentCachedCard by rememberUpdatedState(cachedPairCard)
    val currentCachedAddrs by rememberUpdatedState(cachedPairAddrs)
    val currentCallbacks by rememberUpdatedState(homeCallbacks)

    fun handleResolvedSticker(stickerId: String, fromLiveScan: Boolean) {
        val pin = NfcTapStore.fingerprintForSticker(context, stickerId)
        val person = if (pin != null) currentHome?.people?.firstOrNull { it.fingerprint == pin } else null
        if (person == null) {
            if (fromLiveScan) showMessage("Unknown sticker")
            return
        }
        tapRingTrigger++
        val held = currentSharedUris.size + if (currentSharedText.isNotBlank()) 1 else 0
        if (held > 0) {
            currentCallbacks.onSendHeld(person)
        } else {
            error = ""
            route = AppRoute.Device(person.fingerprint)
        }
    }

    LaunchedEffect(pendingStickerId, home?.people) {
        val id = pendingStickerId ?: return@LaunchedEffect
        if (home == null) return@LaunchedEffect
        onConsumeSticker()
        handleResolvedSticker(id, fromLiveScan = false)
    }

    LaunchedEffect(Unit) {
        NfcTapController.configureSession(
            ownFingerprint = { currentHome?.self?.fingerprint.orEmpty() },
            outgoingPayload = {
                val card = currentCachedCard
                if (card.isEmpty()) null
                else runCatching {
                    // Only a phone that touches this one may now ask to pair.
                    val active = TransferService.sessions.value
                    scope.launch(Dispatchers.IO) { runCatching { active?.pairNearbyCard() } }
                    NfcTapProtocol.encodePayload(
                        cardRaw = card,
                        candidates = currentCachedAddrs,
                        nonceHex = NfcTapProtocol.generateNonceHex(),
                        timestampSec = System.currentTimeMillis() / 1000L,
                    )
                }.getOrNull()
            },
            onPeer = { payload ->
                tapRingTrigger++
                val peerPin = payload.card.fingerprint
                val existing = currentHome?.people?.firstOrNull { it.fingerprint == peerPin }
                if (existing != null) {
                    val held = currentSharedUris.size + if (currentSharedText.isNotBlank()) 1 else 0
                    if (held > 0) {
                        currentCallbacks.onSendHeld(existing)
                    } else {
                        error = ""
                        route = AppRoute.Device(existing.fingerprint)
                    }
                } else {
                    val myPin = currentHome?.self?.fingerprint.orEmpty()
                    if (NfcTapProtocol.shouldInitiatePair(myPin, peerPin)) {
                        runAction { active ->
                            withContext(Dispatchers.IO) {
                                active.pairNearbyStart("", "", payload.card.raw)
                            }
                        }
                    }
                }
            },
            onSticker = { stickerId -> handleResolvedSticker(stickerId, fromLiveScan = true) },
            onFeedback = { message ->
                if (!message.isNullOrBlank()) showMessage(message)
            },
        )
    }

    val eligibleForTap = resumed &&
        route is AppRoute.Home &&
        stickerWritePerson == null &&
        !addSheetOpen &&
        nfcAvailability == NfcAvailability.Enabled

    LaunchedEffect(eligibleForTap, activity) {
        NfcTapController.setForegroundEligible(activity, eligibleForTap)
    }

    LaunchedEffect(stickerWritePerson, stickerOverwriteConfirm, stickerAllowOverwrite, activity) {
        val target = stickerWritePerson
        if (target == null || stickerOverwriteConfirm) {
            NfcTapController.stopStickerWrite(activity)
            return@LaunchedEffect
        }
        NfcTapController.startStickerWrite(
            activity = activity,
            targetFingerprint = target.fingerprint,
            allowOverwrite = stickerAllowOverwrite,
        ) { outcome ->
            when (outcome) {
                is NfcStickerWriteOutcome.Written -> {
                    tapRingTrigger++
                    stickerVersion++
                    stickerWritePerson = null
                    stickerOverwriteConfirm = false
                    stickerAllowOverwrite = false
                    stickerMessage = ""
                    showMessage("Sticker ready")
                }
                NfcStickerWriteOutcome.NeedsOverwriteConfirm -> {
                    stickerOverwriteConfirm = true
                }
                is NfcStickerWriteOutcome.Error -> {
                    stickerMessage = outcome.message
                }
            }
        }
    }

    Box(Modifier.fillMaxSize()) {
    when (val current = route) {
        AppRoute.Home -> HomeScreen(
            home = home,
            session = session,
            engineDown = engineDown,
            error = error.ifBlank { if (engineDown) serviceError else "" },
            heldCount = heldCount,
            heldLabel = heldLabel,
            highlightedPin = highlightedPin,
            sentRecently = sentRecently,
            nearbyMerged = nearbyMerged,
            receivedItems = mergedReceived,
            localNetworkDenied = localNetDenied,
            nfcDisabled = nfcAvailability == NfcAvailability.Disabled,
            copiedKey = copiedKey,
            snackbarHostState = snackbarHostState,
            callbacks = homeCallbacks,
        )
        is AppRoute.Device -> {
            val person = home?.people?.find { it.fingerprint == current.fingerprint }
            if (person == null) {
                route = AppRoute.Home
            } else {
                DevicePage(
                    person = person,
                    session = session,
                    sending = home?.sending.orEmpty(),
                    sentRecently = person.fingerprint in sentRecently,
                    permissions = peerPerms[person.fingerprint] ?: PeerPermissions(),
                    error = error,
                    onBack = { error = ""; route = AppRoute.Home },
                    onChangePicture = {
                        pendingPeerPicTarget = person
                        runCatching {
                            pickPeerPicture.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageOnly))
                        }.onFailure { pendingPeerPicTarget = null }
                    },
                    onResetPicture = {
                        runAction { active ->
                            withContext(Dispatchers.IO) {
                                active.deletePeerPicture(person.fingerprint)
                                DevicePictureStore.invalidate(context, person.fingerprint)
                            }
                        }
                    },
                    onRename = { next ->
                        runAction { active ->
                            withContext(Dispatchers.IO) { active.setPeerLabel(person.name, person.fingerprint, next) }
                        }
                    },
                    onPickFiles = {
                        pendingSendTarget = person
                        runCatching { pickFiles.launch(arrayOf("*/*")) }
                            .onFailure { pendingSendTarget = null; error = "No file picker available" }
                    },
                    onPickPhotos = {
                        pendingSendTarget = person
                        runCatching {
                            pickPhotos.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageAndVideo))
                        }.onFailure { pendingSendTarget = null; error = "No photo picker available" }
                    },
                    onSendText = { text ->
                        runAction { active ->
                            val payload = JSONObject()
                                .put("peer", person.name)
                                .put("target_fingerprint", person.fingerprint)
                                .put("kind", "text")
                                .put("text", text)
                            withContext(Dispatchers.IO) { active.call("POST", "send", payload.toString()) }
                        }
                    },
                    onOpenClipboard = { sendClipboardTo(person) },
                    onQueueAction = { id, action ->
                        runAction { active ->
                            val payload = JSONObject().put("id", id).put("action", action)
                            withContext(Dispatchers.IO) { active.call("POST", "queue", payload.toString()) }
                        }
                    },
                    onSetMine = { mineFlag ->
                        runAction { active ->
                            withContext(Dispatchers.IO) { active.setDeviceMine(person.name, person.fingerprint, mineFlag) }
                        }
                    },
                    onSavePermissions = { perms ->
                        runAction { active ->
                            val req = JSONObject()
                                .put("name", person.name)
                                .put("fingerprint", person.fingerprint)
                                .put("require_existing", true)
                                .put(
                                    "permissions",
                                    JSONObject()
                                        .put("files", perms.files)
                                        .put("text", perms.text)
                                        .put("clipboard", perms.clipboard),
                                )
                            withContext(Dispatchers.IO) { active.call("POST", "peers", req.toString()) }
                            peerPerms = peerPerms + (person.fingerprint to perms)
                        }
                    },
                    onRemove = {
                        runAction { active ->
                            val payload = JSONObject()
                                .put("name", person.name)
                                .put("fingerprint", person.fingerprint)
                                .put("require_existing", true)
                            withContext(Dispatchers.IO) {
                                active.call("POST", "revoke", payload.toString())
                                NfcTapStore.removeStickersFor(context, person.fingerprint)
                            }
                            stickerVersion++
                            route = AppRoute.Home
                        }
                    },
                    showTapSticker = nfcAvailability != NfcAvailability.Unavailable && person.form == DeviceForm.Computer,
                    hasTapSticker = remember(person.fingerprint, stickerVersion) {
                        NfcTapStore.hasStickerFor(context, person.fingerprint)
                    },
                    onSetupTapSticker = {
                        if (nfcAvailability == NfcAvailability.Disabled) {
                            NfcTapController.openNfcSettings(context)
                        } else {
                            stickerMessage = ""
                            stickerOverwriteConfirm = false
                            stickerAllowOverwrite = false
                            stickerWritePerson = person
                        }
                    },
                )
            }
        }
        AppRoute.Settings -> SettingsScreen(
            self = home?.self ?: HomeSelf(name = AppSettings.name(context)),
            session = session,
            listening = home?.listening ?: HomeListening(),
            saveToLabel = effectiveSaveLabel,
            customSaveFolder = saveTreeUri.isNotBlank(),
            notificationsEnabled = notificationsEnabled,
            bootStartEnabled = bootStartEnabled,
            bootError = bootError,
            appearance = appearance,
            error = error,
            onBack = { error = ""; route = AppRoute.Home },
            onRenameSelf = ::renameSelf,
            onChooseMyPicture = {
                runCatching {
                    pickSelfPicture.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageOnly))
                }
            },
            onResetMyPicture = {
                runAction { active ->
                    withContext(Dispatchers.IO) {
                        active.deleteSelfPicture()
                        DevicePictureStore.pushWallpaperIfChanged(context, active, force = true)
                    }
                }
            },
            onSetReceiving = homeCallbacks.onSetReceiving,
            onPickSaveFolder = { runCatching { pickSaveFolder.launch(null) } },
            onResetSaveFolder = {
                AppSettings.setSaveTree(context, "", "")
                saveTreeUri = ""
                saveTreeLabel = ""
            },
            onSetPictureSharing = { on ->
                runAction { active ->
                    withContext(Dispatchers.IO) { active.setPictureSharing(on) }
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
                onAppearanceChange(mode)
            },
            onOpenHidden = { route = AppRoute.Hidden },
            onOpenConnection = { route = AppRoute.Connection },
            onOpenAbout = { route = AppRoute.About },
        )
        AppRoute.Hidden -> HiddenItemsScreen(
            session = session,
            onBack = { route = AppRoute.Settings },
        )
        AppRoute.Connection -> ConnectionScreen(
            self = home?.self ?: HomeSelf(name = AppSettings.name(context)),
            session = session,
            listening = home?.listening ?: HomeListening(),
            onBack = { route = AppRoute.Settings },
            onRestartWithListen = ::restartWithListen,
            onStopEngine = { context.stopService(Intent(context, TransferService::class.java)) },
        )
        AppRoute.About -> AboutScreen(onBack = { route = AppRoute.Settings })
    }

    if (addSheetOpen && home != null) {
        AddDeviceSheet(
            listening = home!!.listening,
            nearby = nearbyMerged,
            localNetworkDenied = localNetDenied,
            error = error,
            onDismiss = { error = ""; addSheetOpen = false },
            onPairNearby = homeCallbacks.onPairNearby,
            onPairCard = { card ->
                runAction { active ->
                    withContext(Dispatchers.IO) { active.pairNearbyStart("", "", card) }
                }
            },
            onLoadCard = {
                val active = TransferService.sessions.value ?: return@AddDeviceSheet null
                runCatching {
                    val raw = withContext(Dispatchers.IO) { active.pairNearbyCard() }
                    val obj = JSONObject(raw)
                    obj.optString("card") to obj.optString("qr_png")
                }.getOrNull()
            },
            onTurnOnReceiving = { homeCallbacks.onSetReceiving(true) },
            onOpenAppSettings = { LocalNetworkPermission.openAppSettings(context) },
        )
    }

    val pairing = home?.pairing
    val ask = home?.incoming?.firstOrNull()
    if (pairing != null) {
        PairingRequestSheet(
            pairing = pairing,
            error = error,
            onConfirm = { isMine ->
                runAction { active ->
                    val mode = if (isMine) "automatic" else "manual"
                    withContext(Dispatchers.IO) { active.pairNearbyConfirm(pairing.id, mode) }
                }
            },
            onCancel = {
                runAction { active ->
                    withContext(Dispatchers.IO) { active.pairNearbyCancel(pairing.id) }
                }
            },
        )
    } else if (ask != null) {
        IncomingRequestSheet(
            ask = ask,
            error = error,
            onAnswer = { accept ->
                runAction { active ->
                    withContext(Dispatchers.IO) { active.answerIncoming(ask.id, accept) }
                }
            },
        )
    }

    stickerWritePerson?.let { target ->
        AlertDialog(
            onDismissRequest = {
                stickerWritePerson = null
                stickerOverwriteConfirm = false
                stickerAllowOverwrite = false
                stickerMessage = ""
            },
            title = {
                Text(if (stickerOverwriteConfirm) "Replace sticker?" else "Set up a tap sticker")
            },
            text = {
                Text(
                    when {
                        stickerOverwriteConfirm ->
                            "This sticker already has something on it. Replace it with ${target.displayLabel}?"
                        stickerMessage.isNotBlank() -> stickerMessage
                        else -> "Hold a blank sticker to the back of your phone."
                    },
                )
            },
            confirmButton = {
                if (stickerOverwriteConfirm) {
                    TextButton(onClick = {
                        stickerOverwriteConfirm = false
                        stickerAllowOverwrite = true
                        stickerMessage = "Hold the sticker to the back of your phone again."
                    }) { Text("Replace") }
                }
            },
            dismissButton = {
                TextButton(onClick = {
                    stickerWritePerson = null
                    stickerOverwriteConfirm = false
                    stickerAllowOverwrite = false
                    stickerMessage = ""
                }) { Text("Cancel") }
            },
        )
    }
    TapRingOverlay(triggerId = tapRingTrigger)
    }
}

private fun displayNameForUri(context: Context, uri: Uri): String {
    val raw = runCatching {
        context.contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use {
            if (it.moveToFirst()) it.getString(0) else null
        }
    }.getOrNull().orEmpty()
    return cleanUntrustedText(raw).trim().ifBlank { "1 item" }
}
