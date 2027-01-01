package dev.deviceshare.android

import android.Manifest
import android.app.Activity
import android.content.ClipData
import android.content.ClipDescription
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.net.Uri
import android.net.nsd.NsdManager
import android.os.Build
import android.os.PersistableBundle
import android.provider.DocumentsContract
import android.provider.OpenableColumns
import android.util.Base64
import androidx.core.content.FileProvider
import androidx.activity.compose.PredictiveBackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.ExperimentalSharedTransitionApi
import androidx.compose.animation.SharedTransitionLayout
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInHorizontally
import androidx.compose.animation.slideOutHorizontally
import androidx.compose.animation.togetherWith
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
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.platform.LocalContext
import bindings.Session
import dev.deviceshare.android.desk.DeskMotion
import dev.deviceshare.android.desk.ProvideSharedScopes
import dev.deviceshare.android.desk.SHARED_CLIPBOARD_EXTRA_SENSITIVE
import dev.deviceshare.android.desk.SHARED_CLIPBOARD_PICTURE_LIMIT
import dev.deviceshare.android.desk.computeClipSignature
import dev.deviceshare.android.desk.isValidSharedPng
import dev.deviceshare.android.desk.isWithinSharedTextLimit
import dev.deviceshare.android.desk.rememberDeskHaptics
import dev.deviceshare.android.desk.rememberReducedMotion
import dev.deviceshare.android.desk.shouldShareClipOnOpen
import dev.deviceshare.android.desk.shouldShareClipOnTap
import java.io.ByteArrayOutputStream
import kotlin.math.max
import kotlin.math.roundToInt
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.awaitCancellation
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.filterNotNull
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.util.concurrent.atomic.AtomicReference

private sealed class AppRoute {
    data object Home : AppRoute()
    data class Device(val fingerprint: String) : AppRoute()
    data object Settings : AppRoute()
    data object Hidden : AppRoute()
    data object Connection : AppRoute()
    data object TapSpot : AppRoute()
}

private sealed class PendingLocalNetAction {
    data class SetVisibility(val mode: String) : PendingLocalNetAction()
    data class PairNearby(val nearby: HomeNearby) : PendingLocalNetAction()
}

@OptIn(ExperimentalSharedTransitionApi::class)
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
    val haptics = rememberDeskHaptics()
    val reducedMotion = rememberReducedMotion()
    val session by TransferService.sessions.collectAsState()
    val serviceError by TransferService.serviceError.collectAsState()
    val savedLedger by ReceivedFilesStore.savedItems.collectAsState()
    val hiddenKeys by ReceivedFilesStore.hiddenKeys.collectAsState()
    val saveErrors by ReceivedFilesStore.errors.collectAsState()

    var routeKey by rememberSaveable { mutableStateOf("home") }
    val route = remember(routeKey) {
        when {
            routeKey == "settings" -> AppRoute.Settings
            routeKey == "hidden" -> AppRoute.Hidden
            routeKey == "connection" -> AppRoute.Connection
            routeKey == "tapspot" -> AppRoute.TapSpot
            routeKey.startsWith("device:") -> AppRoute.Device(routeKey.removePrefix("device:"))
            else -> AppRoute.Home
        }
    }
    fun setRoute(next: AppRoute) {
        routeKey = when (next) {
            AppRoute.Home -> "home"
            AppRoute.Settings -> "settings"
            AppRoute.Hidden -> "hidden"
            AppRoute.Connection -> "connection"
            AppRoute.TapSpot -> "tapspot"
            is AppRoute.Device -> "device:${next.fingerprint}"
        }
    }
    var connectionReturnKey by rememberSaveable { mutableStateOf("home") }
    var backProgress by remember { mutableFloatStateOf(0f) }
    var addSheetOpen by rememberSaveable { mutableStateOf(false) }
    var home by remember { mutableStateOf<HomeView?>(null) }
    var engineDown by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf("") }
    var settingsNotice by remember { mutableStateOf("") }
    var sentRecently by remember { mutableStateOf<Map<String, Long>>(emptyMap()) }
    var copiedKey by remember { mutableStateOf<String?>(null) }
    var nsdCandidates by remember { mutableStateOf<List<HomeNearby>>(emptyList()) }
    var pairedEndpoints by remember { mutableStateOf<Set<String>>(emptySet()) }
    var welcomed by rememberSaveable { mutableStateOf(false) }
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
    var pendingLocalSendTarget by remember { mutableStateOf<HomeNearby?>(null) }
    var pendingGuestPick by remember { mutableStateOf(false) }
    var pendingSendGroup by remember { mutableStateOf<List<HomePerson>>(emptyList()) }
    var pendingPeerPicTarget by remember { mutableStateOf<HomePerson?>(null) }
    var startAttempted by remember { mutableStateOf(false) }

    // 1.1 settings state loaded from engine control routes
    var conflictPolicy by remember { mutableStateOf("rename") }
    var remoteOverride by remember { mutableStateOf<HomeRemote?>(null) }
    var sharedClipboard by remember { mutableStateOf(HomeSharedClipboard()) }
    var lastSharedClipSig by remember { mutableStateOf("") }
    var blockedDevices by remember { mutableStateOf<List<BlockedDevice>>(emptyList()) }
    var hasArchivedInbox by remember { mutableStateOf(false) }
    var guestOverride by remember { mutableStateOf<HomeGuest?>(null) }
    // Whether the guest page up now is the one made for tapping.
    var tapGuestReady by remember { mutableStateOf(false) }
    // The send to MeDrop devices the send screen follows, if any.
    var peerSend by remember { mutableStateOf<PeerSend?>(null) }
    // Another phone has read this one's link and shows a banner for it.
    var linkReadAt by remember { mutableLongStateOf(0L) }
    var lastRingAt by remember { mutableLongStateOf(0L) }
    // Counts up when the page holding the picked files has to be made again.
    var tapPageTurn by remember { mutableStateOf(0) }
    var tappedPin by remember { mutableStateOf("") }
    var tappedAt by remember { mutableLongStateOf(0L) }
    var tapMeet by remember { mutableStateOf<TapMeet?>(null) }

    val snackbarHostState = remember { SnackbarHostState() }
    val lan = remember { LanDiscovery(requireNotNull(context.getSystemService(NsdManager::class.java))) }
    val clipboard = remember { requireNotNull(context.getSystemService(ClipboardManager::class.java)) }

    val defaultSaveLabel = if (Build.VERSION.SDK_INT >= 29) "Downloads/MeDrop" else "App inbox"
    val effectiveSaveLabel = saveTreeLabel.ifBlank { defaultSaveLabel }

    fun flashSettingsNotice(text: String) {
        settingsNotice = text
    }

    LaunchedEffect(settingsNotice) {
        if (settingsNotice.isEmpty()) return@LaunchedEffect
        delay(2200)
        settingsNotice = ""
    }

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
                haptics.error()
            }
        }
    }

    /** Light and one tick where the phones met, once per touch. */
    fun ring() {
        val now = System.currentTimeMillis()
        if (now - lastRingAt < 2_500L) return
        lastRingAt = now
        tapRingTrigger++
    }

    /** Sends to each device and has the send screen follow it. */
    suspend fun sendAndFollow(active: Session, people: List<HomePerson>, paths: List<String>, text: String, fromShare: Boolean) {
        val ids = mutableSetOf<String>()
        for (person in people) {
            val to = JSONObject().put("peer", person.name).put("target_fingerprint", person.fingerprint)
            val parts = buildList {
                if (paths.isNotEmpty()) add(JSONObject(to.toString()).put("kind", "file").put("paths", JSONArray(paths)))
                if (text.isNotBlank()) add(JSONObject(to.toString()).put("kind", "text").put("text", text))
            }
            for (part in parts) {
                val job = withContext(Dispatchers.IO) { active.call("POST", "send", part.toString()) }
                ids += JSONObject(job).getString("id")
                peerSend = PeerSend(
                    label = if (people.size == 1) person.displayLabel else countLabel(people.size, "device"),
                    ids = ids.toSet(),
                    pin = if (people.size == 1) person.fingerprint else "",
                    fromShare = fromShare,
                )
            }
        }
    }

    fun showMessage(text: String) {
        scope.launch {
            snackbarHostState.showSnackbar(text, duration = SnackbarDuration.Short)
        }
    }

    fun performSetVisibility(mode: String) {
        if (mode != "off") localNetDenied = false
        runAction { active ->
            if (mode != "off") withContext(Dispatchers.IO) { AndroidLocalNetworks.push(context) }
            withContext(Dispatchers.IO) {
                val payload = JSONObject().put("mode", mode).toString()
                active.call("POST", "visibility", payload)
            }
            if (route == AppRoute.Settings) {
                flashSettingsNotice("Saved")
            }
        }
    }

    fun performPairNearby(nearby: HomeNearby) {
        tapMeet = null
        runAction { active ->
            withContext(Dispatchers.IO) { active.pairNearbyStart(nearby.name, nearby.address, "") }
        }
    }

    fun navigateBack() {
        error = ""
        backProgress = 0f
        routeKey = when (route) {
            AppRoute.Hidden, AppRoute.TapSpot -> "settings"
            AppRoute.Connection -> connectionReturnKey
            else -> "home"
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
                is PendingLocalNetAction.SetVisibility -> performSetVisibility(action.mode)
                is PendingLocalNetAction.PairNearby -> performPairNearby(action.nearby)
                null -> Unit
            }
        } else {
            localNetDenied = true
            error = "Allow nearby devices in Settings"
            haptics.error()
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

    var linkAnswer by remember { mutableStateOf<CompletableDeferred<Boolean>?>(null) }
    val linkLauncher = rememberLauncherForActivityResult(
        ActivityResultContracts.RequestPermission(),
    ) { granted -> linkAnswer?.complete(granted) }

    /** Whether phones can be linked without a network, asking for permission once if needed. */
    suspend fun linkReady(): Boolean {
        if (!DirectLink.supported(context)) return false
        if (DirectLink.allowed(context)) return true
        val answer = CompletableDeferred<Boolean>()
        linkAnswer = answer
        linkLauncher.launch(DirectLink.permission)
        return answer.await()
    }

    /** Just after Wi-Fi is lost a device still counts as ready, so this phone's own network is asked too. */
    fun reaches(pin: String) = home?.listening?.reachable == true &&
        home?.people?.any { it.fingerprint == pin && it.presence == "ready" } == true

    /** Joins [key] only if the phones have not reached each other by themselves. */
    fun joinIfNeeded(key: LinkKey, reached: () -> Boolean) {
        scope.launch {
            delay(3_000)
            if (!reached()) DirectLink.join(context, key)
        }
    }

    val notifLauncher = rememberLauncherForActivityResult(
        ActivityResultContracts.RequestPermission(),
    ) { granted ->
        notificationsEnabled = granted
        AppSettings.setNotifications(context, granted)
        flashSettingsNotice("Saved")
    }

    val pickFiles = rememberLauncherForActivityResult(
        ActivityResultContracts.OpenMultipleDocuments(),
    ) { uris ->
        val target = pendingSendTarget
        val lsTarget = pendingLocalSendTarget
        val forGuest = pendingGuestPick
        val group = pendingSendGroup
        pendingSendGroup = emptyList()
        pendingSendTarget = null
        pendingLocalSendTarget = null
        pendingGuestPick = false
        if (uris.isEmpty()) return@rememberLauncherForActivityResult
        when {
            target != null -> runAction { active ->
                val staged = withContext(Dispatchers.IO) { stageDocuments(uris.take(32)) }
                sendAndFollow(active, listOf(target), staged, "", fromShare = false)
            }
            lsTarget != null -> runAction { active ->
                val staged = withContext(Dispatchers.IO) { stageDocuments(uris.take(32)) }
                val payload = JSONObject()
                    .put("id", lsTarget.id)
                    .put("paths", JSONArray(staged))
                    .put("text", "")
                withContext(Dispatchers.IO) { active.call("POST", "localsend/send", payload.toString()) }
                showMessage("Sending to ${cleanUntrustedText(lsTarget.name)}")
            }
            group.isNotEmpty() -> runAction { active ->
                val staged = withContext(Dispatchers.IO) { stageDocuments(uris.take(32)) }
                sendAndFollow(active, group, staged, "", fromShare = false)
            }
            forGuest -> runAction { active ->
                val staged = withContext(Dispatchers.IO) { stageDocuments(uris.take(32)) }
                val payload = JSONObject().put("paths", JSONArray(staged))
                    .put("add", true)
                    .put("shared", nfcAvailability == NfcAvailability.Enabled)
                    .toString()
                val raw = withContext(Dispatchers.IO) { active.call("POST", "guest", payload) }
                guestOverride = parseGuestView(raw)
            }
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
            sendAndFollow(active, listOf(target), staged, "", fromShare = false)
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
            flashSettingsNotice("Saved")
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
            flashSettingsNotice("Saved")
        }.onFailure {
            showMessage("Couldn’t use that folder")
        }
    }

    PredictiveBackHandler(enabled = route !is AppRoute.Home) { events ->
        try {
            events.collect { event ->
                backProgress = event.progress
            }
            navigateBack()
        } catch (_: CancellationException) {
            backProgress = 0f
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

    fun isClipSensitive(desc: ClipDescription?): Boolean {
        val extras = desc?.extras ?: return false
        val key = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
            ClipDescription.EXTRA_IS_SENSITIVE
        } else {
            SHARED_CLIPBOARD_EXTRA_SENSITIVE
        }
        return extras.getBoolean(key, false)
    }

    fun readClipImageAsPng(uri: Uri): ByteArray? {
        if (uri.scheme != "content") return null
        val mime = context.contentResolver.getType(uri).orEmpty()
        if (!mime.startsWith("image/")) return null
        return runCatching {
            val resolver = context.contentResolver
            val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
            resolver.openInputStream(uri)?.use { BitmapFactory.decodeStream(it, null, bounds) }
            if (bounds.outWidth <= 0 || bounds.outHeight <= 0) return@runCatching null
            var sample = 1
            while (max(bounds.outWidth / sample, bounds.outHeight / sample) > 4096) {
                sample *= 2
            }
            val opts = BitmapFactory.Options().apply { inSampleSize = sample }
            var bmp = resolver.openInputStream(uri)?.use { BitmapFactory.decodeStream(it, null, opts) }
                ?: return@runCatching null
            try {
                repeat(8) {
                    val out = ByteArrayOutputStream()
                    bmp.compress(Bitmap.CompressFormat.PNG, 100, out)
                    val bytes = out.toByteArray()
                    if (bytes.size <= SHARED_CLIPBOARD_PICTURE_LIMIT) return@runCatching bytes
                    val nextW = (bmp.width * 0.7f).roundToInt()
                    val nextH = (bmp.height * 0.7f).roundToInt()
                    if (nextW < 64 || nextH < 64) return@runCatching null
                    val scaled = Bitmap.createScaledBitmap(bmp, nextW, nextH, true)
                    if (scaled !== bmp) bmp.recycle()
                    bmp = scaled
                }
                null
            } finally {
                if (!bmp.isRecycled) bmp.recycle()
            }
        }.getOrNull()
    }

    suspend fun shareCurrentClipboardIfAllowed(active: Session, onOpenOnly: Boolean): String? {
        val desc = clipboard.primaryClipDescription ?: return if (onOpenOnly) null else "Nothing copied"
        if (isClipSensitive(desc)) {
            return if (onOpenOnly) null else "Not shared. Your phone marked this as private."
        }
        val ts = desc.timestamp
        if (onOpenOnly && !shouldShareClipOnOpen(
                sharedOn = sharedClipboard.on,
                isSensitive = false,
                timestampMs = ts,
                nowMs = System.currentTimeMillis(),
                signature = "pending-$ts",
                lastSharedSignature = "",
            )
        ) {
            return null
        }
        val clip = clipboard.primaryClip ?: return if (onOpenOnly) null else "Nothing copied"
        if (clip.itemCount == 0) return if (onOpenOnly) null else "Nothing copied"
        val first = clip.getItemAt(0)
        val uri = first.uri
        if (uri != null && uri.scheme == "content" && context.contentResolver.getType(uri).orEmpty().startsWith("image/")) {
            val png = withContext(Dispatchers.IO) { readClipImageAsPng(uri) }
                ?: return if (onOpenOnly) null else "That picture couldn’t be shared"
            if (!isValidSharedPng(png)) return if (onOpenOnly) null else "That picture is too large"
            val sig = computeClipSignature("picture", png)
            if (onOpenOnly && !shouldShareClipOnOpen(sharedClipboard.on, false, ts, System.currentTimeMillis(), sig, lastSharedClipSig)) {
                return null
            }
            if (!onOpenOnly && !shouldShareClipOnTap(sharedClipboard.on, false, true)) return null
            withContext(Dispatchers.IO) { active.shareClipboardPicture(png) }
            lastSharedClipSig = sig
            return if (onOpenOnly) null else "Shared picture with your devices"
        }
        val text = first.coerceToText(context)?.toString().orEmpty()
        if (!isWithinSharedTextLimit(text)) {
            return if (onOpenOnly) null else if (text.isEmpty()) "Nothing copied" else "That text is too large"
        }
        val sig = computeClipSignature("text", text.toByteArray(Charsets.UTF_8))
        if (onOpenOnly && !shouldShareClipOnOpen(sharedClipboard.on, false, ts, System.currentTimeMillis(), sig, lastSharedClipSig)) {
            return null
        }
        if (!onOpenOnly && !shouldShareClipOnTap(sharedClipboard.on, false, true)) return null
        withContext(Dispatchers.IO) { active.shareClipboardText(text) }
        lastSharedClipSig = sig
        return if (onOpenOnly) null else "Shared with your devices"
    }

    fun takeSharedClipboardNow() {
        runAction { active ->
            val raw = withContext(Dispatchers.IO) { active.takeSharedClipboard() }
            val item = parseSharedClipboardTake(raw)
            if (!item.on) {
                sharedClipboard = sharedClipboard.copy(on = false)
                showMessage("Turn on Shared clipboard in Settings first")
                return@runAction
            }
            if (!item.hasContent) {
                showMessage("Nothing new on your other devices")
                return@runAction
            }
            val fromLabel = item.from.ifBlank { "your device" }
            if (item.kind == "picture") {
                val png = withContext(Dispatchers.IO) {
                    if (item.pictureBase64.length > 12 shl 20) null
                    else runCatching { Base64.decode(item.pictureBase64, Base64.DEFAULT) }.getOrNull()
                }
                if (png == null || !isValidSharedPng(png)) {
                    showMessage("That picture couldn’t be copied")
                    return@runAction
                }
                val uri = withContext(Dispatchers.IO) {
                    val dir = File(context.cacheDir, "shared-clipboard").apply { mkdirs() }
                    val file = File(dir, "clip.png")
                    val tmp = File(dir, "clip.png.tmp")
                    tmp.writeBytes(png)
                    if (!tmp.renameTo(file)) file.writeBytes(png)
                    FileProvider.getUriForFile(context, "${context.packageName}.files", file)
                }
                lastSharedClipSig = computeClipSignature("picture", png)
                clipboard.setPrimaryClip(ClipData.newUri(context.contentResolver, "Shared image", uri))
                showMessage("Copied picture from $fromLabel")
            } else {
                if (!isWithinSharedTextLimit(item.text)) {
                    showMessage("That text couldn’t be copied")
                    return@runAction
                }
                lastSharedClipSig = computeClipSignature("text", item.text.toByteArray(Charsets.UTF_8))
                clipboard.setPrimaryClip(ClipData.newPlainText("Shared clipboard", item.text))
                showMessage("Copied from $fromLabel")
            }
            haptics.done()
        }
    }

    // Load 1.1 Settings state whenever Settings opens or session becomes ready.
    LaunchedEffect(route, session) {
        val active = session ?: return@LaunchedEffect
        if (route != AppRoute.Settings) return@LaunchedEffect
        withContext(Dispatchers.IO) {
            runCatching { conflictPolicy = parseConflictPolicy(active.call("GET", "config", "")) }
            runCatching { remoteOverride = parseRemoteView(active.call("GET", "remote", "")) }
            runCatching { sharedClipboard = parseSharedClipboard(active.sharedClipboard()) }
            runCatching { blockedDevices = parseBlockedDevices(active.call("GET", "peers/blocked", "")) }
            runCatching {
                val arr = JSONArray(active.archivedInbox())
                hasArchivedInbox = arr.length() > 0
            }
        }
    }

    // When the app opens: check Shared clipboard state, and share only a non-sensitive
    // clip copied within the last 2 minutes. Never calls TakeSharedClipboard here.
    LaunchedEffect(foreground, session) {
        val active = session ?: return@LaunchedEffect
        if (!foreground) return@LaunchedEffect
        val latest = withContext(Dispatchers.IO) {
            runCatching { parseSharedClipboard(active.sharedClipboard()) }.getOrNull()
        }
        if (latest != null) {
            sharedClipboard = latest
            if (latest.on) {
                runCatching { shareCurrentClipboardIfAllowed(active, onOpenOnly = true) }
            }
        }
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
        delay(3600)
        sentRecently = emptyMap()
    }

    LaunchedEffect(copiedKey) {
        if (copiedKey == null) return@LaunchedEffect
        delay(2800)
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
                // What the engine lists is what is open. A page can end by itself.
                guestOverride = next.guest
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
                        haptics.done()
                    }
                    val failedNow = next.sending.any { s ->
                        isStoppedSend(s) && before.sending.find { it.id == s.id }?.let(::isStoppedSend) != true
                    }
                    if (failedNow) haptics.error()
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
        val ready = home?.let {
            it.listening.on && DirectLink.usable(context) ||
                (it.listening.on || it.listening.fixed) && it.listening.reachable
        } ?: false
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

    fun savePermissions(person: HomePerson, perms: PeerPermissions) {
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
    }

    fun renameSelf(next: String) {
        AppSettings.setName(context, next)
        runAction { active ->
            withContext(Dispatchers.IO) { active.setSelfName(next) }
            flashSettingsNotice("Saved")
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

    fun sendReceivedTo(item: HomeReceived, person: HomePerson) {
        runAction { active ->
            if (item.kind != "file") {
                val text = withContext(Dispatchers.IO) { ReceivedFilesStore.readTextContent(context, item) }
                val payload = JSONObject()
                    .put("peer", person.name)
                    .put("target_fingerprint", person.fingerprint)
                    .put("kind", "text")
                    .put("text", text)
                withContext(Dispatchers.IO) { active.call("POST", "send", payload.toString()) }
                showMessage("Sending to ${person.displayLabel}")
            } else {
                val paths = withContext(Dispatchers.IO) {
                    if (item.savedUri.isNotEmpty()) {
                        stageDocuments(listOf(Uri.parse(item.savedUri)))
                    } else {
                        val inboxRoot = File(context.filesDir, "engine/inbox").canonicalFile
                        val candidate = File(context.filesDir, "engine/${item.path}").canonicalFile
                        require(candidate.toPath().startsWith(inboxRoot.toPath()) && candidate.isFile) {
                            "That file was moved or deleted"
                        }
                        listOf(candidate.absolutePath)
                    }
                }
                val payload = JSONObject()
                    .put("peer", person.name)
                    .put("target_fingerprint", person.fingerprint)
                    .put("kind", "file")
                    .put("paths", JSONArray(paths))
                withContext(Dispatchers.IO) { active.call("POST", "send", payload.toString()) }
                showMessage("Sending to ${person.displayLabel}")
            }
        }
    }

    fun sendLocalSend(nearby: HomeNearby) {
        val uris = currentSharedUris
        val text = currentSharedText
        if (uris.isNotEmpty() || text.isNotBlank()) {
            val fromShare = currentStartedFromShare
            runAction { active ->
                val staged = if (uris.isNotEmpty()) {
                    withContext(Dispatchers.IO) { stageDocuments(uris.take(32)) }
                } else emptyList()
                val payload = JSONObject()
                    .put("id", nearby.id)
                    .put("paths", JSONArray(staged))
                    .put("text", text)
                withContext(Dispatchers.IO) { active.call("POST", "localsend/send", payload.toString()) }
                currentOnClearHeldShare()
                if (fromShare) currentOnShareSent()
                showMessage("Sending to ${cleanUntrustedText(nearby.name)}")
            }
        } else {
            pendingLocalSendTarget = nearby
            runCatching { pickFiles.launch(arrayOf("*/*")) }
                .onFailure { pendingLocalSendTarget = null; error = "No file picker available" }
        }
    }

    val homeCallbacks = remember(context) {
        HomeScreenCallbacks(
            onStartEngine = { startEngine() },
            onSetReceiving = { on ->
                val mode = if (on) "everyone" else "off"
                if (on) withLocalNetworkPermission(PendingLocalNetAction.SetVisibility(mode)) {
                    performSetVisibility(mode)
                } else {
                    performSetVisibility(mode)
                }
            },
            onSetVisibility = { mode ->
                if (mode != "off") withLocalNetworkPermission(PendingLocalNetAction.SetVisibility(mode)) {
                    performSetVisibility(mode)
                } else {
                    performSetVisibility(mode)
                }
            },
            onRenameSelf = ::renameSelf,
            onOpenAdd = { error = ""; addSheetOpen = true },
            onOpenSettings = { error = ""; setRoute(AppRoute.Settings) },
            onOpenPerson = { person -> error = ""; setRoute(AppRoute.Device(person.fingerprint)) },
            onPairNearby = { nearby ->
                withLocalNetworkPermission(PendingLocalNetAction.PairNearby(nearby)) {
                    performPairNearby(nearby)
                }
            },
            onSendLocalSend = ::sendLocalSend,
            onPickFor = { people ->
                pendingSendGroup = people
                runCatching { pickFiles.launch(arrayOf("*/*")) }
                    .onFailure { pendingSendGroup = emptyList(); error = "No file picker available" }
            },
            onSendHeld = { people ->
                val uris = currentSharedUris
                val text = currentSharedText
                val fromShare = currentStartedFromShare
                runAction { active ->
                    val staged = if (uris.isEmpty()) emptyList()
                    else withContext(Dispatchers.IO) { stageDocuments(uris.take(32)) }
                    sendAndFollow(active, people, staged, text, fromShare)
                    currentOnClearHeldShare()
                }
            },
            onClearHeld = { currentOnClearHeldShare() },
            onRetrySend = { jobId ->
                runAction { active ->
                    val payload = JSONObject().put("id", jobId).put("action", "retry")
                    withContext(Dispatchers.IO) { active.call("POST", "queue", payload.toString()) }
                }
            },
            onSendReceivedTo = ::sendReceivedTo,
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
            onTakeSharedClipboard = ::takeSharedClipboardNow,
            onShareSharedClipboard = {
                runAction { active ->
                    val note = shareCurrentClipboardIfAllowed(active, onOpenOnly = false)
                    if (!note.isNullOrEmpty()) showMessage(note)
                }
            },
            onOpenAppSettings = { LocalNetworkPermission.openAppSettings(context) },
        )
    }

    val currentHome by rememberUpdatedState(home)
    val currentCachedCard by rememberUpdatedState(cachedPairCard)
    val currentCachedAddrs by rememberUpdatedState(cachedPairAddrs)
    val currentCallbacks by rememberUpdatedState(homeCallbacks)
    val tapGuest = guestOverride ?: home?.guest
    val currentTapGuest by rememberUpdatedState(tapGuest)

    fun handleResolvedSticker(stickerId: String, fromLiveScan: Boolean) {
        val pin = NfcTapStore.fingerprintForSticker(context, stickerId)
        val person = if (pin != null) currentHome?.people?.firstOrNull { it.fingerprint == pin } else null
        if (person == null) {
            if (fromLiveScan) showMessage("Unknown sticker")
            return
        }
        ring()
        val held = currentSharedUris.size + if (currentSharedText.isNotBlank()) 1 else 0
        if (held > 0) {
            currentCallbacks.onSendHeld(listOf(person))
        } else {
            error = ""
            setRoute(AppRoute.Device(person.fingerprint))
        }
    }

    LaunchedEffect(pendingStickerId, home?.people) {
        val id = pendingStickerId ?: return@LaunchedEffect
        if (home == null) return@LaunchedEffect
        onConsumeSticker()
        handleResolvedSticker(id, fromLiveScan = false)
    }

    val ownTapNonce = remember { AtomicReference("") }
    val guestOnLink = (guestOverride ?: home?.guest)?.network == "direct"
    LaunchedEffect(guestOnLink, foreground) {
        while (guestOnLink || foreground) {
            if (guestOnLink || DirectLink.linked) DirectLink.used()
            delay(15_000)
        }
    }

    // A phone that is paired already scanned the code and came over the link: nothing more to add.
    val linkGuests by DirectLink.guests.collectAsState()
    LaunchedEffect(addSheetOpen, linkGuests) {
        if (!addSheetOpen || linkGuests == 0) return@LaunchedEffect
        val before = home?.people.orEmpty().filter { it.presence == "ready" }.map { it.fingerprint }
        val met = snapshotFlow { home?.people.orEmpty().firstOrNull { it.presence == "ready" && it.fingerprint !in before } }
            .filterNotNull().first()
        addSheetOpen = false
        peerSend = PeerSend(met.displayLabel, pin = met.fingerprint)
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
                    val nonce = NfcTapProtocol.generateNonceHex()
                    ownTapNonce.set(nonce)
                    NfcTapProtocol.encodePayload(
                        cardRaw = card,
                        candidates = currentCachedAddrs,
                        nonceHex = nonce,
                        timestampSec = System.currentTimeMillis() / 1000L,
                    )
                }.getOrNull()
            },
            onPeer = { payload ->
                ring()
                linkReadAt = 0L
                val peerPin = payload.card.fingerprint
                val existing = currentHome?.people?.firstOrNull { it.fingerprint == peerPin }
                // With no network between them, one phone opens a link and the other joins it.
                val starts = NfcTapProtocol.shouldInitiatePair(currentHome?.self?.fingerprint.orEmpty(), peerPin)
                val link = LinkKey.ofTap(ownTapNonce.get(), payload.nonce)
                tapMeet = TapMeet(
                    pin = peerPin,
                    name = existing?.displayLabel ?: cleanUntrustedText(payload.card.name),
                    at = System.currentTimeMillis(),
                    // Touching again while it connects does not ask again.
                    yes = existing != null || tapMeet?.let { it.pin == peerPin && it.yes && !it.no && it.problem.isEmpty() } == true,
                    mine = existing?.mine == true,
                    quiet = existing != null,
                    oldPairing = currentHome?.pairing?.takeIf { !it.live }?.id.orEmpty(),
                )
                scope.launch {
                    if (!linkReady()) return@launch
                    delay(2_500)
                    val met = if (existing != null) {
                        reaches(peerPin)
                    } else {
                        currentHome?.pairing?.state.let { it != null && it != "connecting" && it != "failed" } ||
                            currentHome?.people?.any { it.fingerprint == peerPin } == true
                    }
                    if (met) return@launch
                    if (starts) DirectLink.join(context, link) else DirectLink.host(context, link)
                }
                if (existing != null) {
                    val held = currentSharedUris.size + if (currentSharedText.isNotBlank()) 1 else 0
                    if (held > 0) {
                        currentCallbacks.onSendHeld(listOf(existing))
                    } else {
                        error = ""
                        peerSend = PeerSend(existing.displayLabel, pin = existing.fingerprint)
                    }
                } else {
                    // Once the two have paired, what is held goes without a second tap.
                    tappedPin = peerPin
                    tappedAt = System.currentTimeMillis()
                    val myPin = currentHome?.self?.fingerprint.orEmpty()
                    fun start() = runAction { active ->
                        withContext(Dispatchers.IO) {
                            val port = payload.card.address.substringAfterLast(':')
                            val all = listOf("${DirectLink.HOST}:$port") + payload.candidates
                            active.pairNearbyTap(payload.card.raw, all.joinToString(","))
                        }
                    }
                    val meet = tapMeet
                    if (NfcTapProtocol.shouldInitiatePair(myPin, peerPin)) start()
                    else scope.launch {
                        // The other phone may still have this one added and so ask for nothing.
                        delay(14_000)
                        val now = tapMeet
                        if (now != null && now.at == meet?.at && !now.no && now.problem.isEmpty() &&
                            currentHome?.pairing == null && DirectLink.guests.value == 0
                        ) start()
                    }
                }
            },
            onSticker = { stickerId -> handleResolvedSticker(stickerId, fromLiveScan = true) },
            onFeedback = { message ->
                if (!message.isNullOrBlank()) showMessage(message)
            },
            // What a phone without MeDrop opens: the download page, the link
            // being shared, or else where to get MeDrop.
            tapLink = {
                val text = currentSharedText.trim()
                if (currentSharedUris.isEmpty() && NfcNdefTag.isWebLink(text)) text
                else runCatching {
                    // The engine is asked every time: a page this screen remembers may have closed.
                    val active = requireNotNull(TransferService.sessions.value)
                    fun urlOf(raw: String) = if (raw.trim() == "null") "" else JSONObject(raw).optString("url")
                    val url = urlOf(active.call("GET", "guest", "")).ifEmpty {
                        if (currentSharedUris.isNotEmpty()) scope.launch { tapPageTurn++ }
                        val page = JSONObject().put("paths", JSONArray()).put("shared", true).put("brief", true)
                        urlOf(active.call("POST", "guest", page.toString()))
                    }
                    NfcNdefTag.tapLink(url).takeIf(NfcNdefTag::isWebLink)
                }.getOrNull() ?: NfcNdefTag.LANDING
            },
            linkRead = {
                ring()
                linkReadAt = System.currentTimeMillis()
            },
            onLink = { link ->
                ring()
                runCatching { context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(link))) }
                    .onFailure { showMessage("No app to open this link") }
            },
        )
    }

    LaunchedEffect(sharedUris, sharedText) {
        if (sharedUris.isEmpty() && sharedText.isBlank()) tappedPin = ""
    }

    // The send screen has taken over from the card.
    LaunchedEffect(peerSend != null, tapMeet?.done) {
        if (peerSend != null && tapMeet?.done == true) tapMeet = tapMeet?.copy(quiet = true)
    }

    LaunchedEffect(tapMeet, home?.pairing?.id, home?.pairing?.state) {
        val meet = tapMeet ?: return@LaunchedEffect
        val pairing = meet.pairing(home?.pairing)
        when {
            pairing == null -> {
                if (!meet.done && (!meet.no || meet.problem.isEmpty())) {
                    delay(meet.at + TAP_MEET_MS - System.currentTimeMillis())
                    if (!meet.no && !meet.quiet && meet.problem.isEmpty()) {
                        tapMeet = meet.copy(problem = "Didn’t connect. Touch again")
                        return@LaunchedEffect
                    }
                    if (meet.problem.isNotEmpty()) return@LaunchedEffect
                } else if (meet.done) delay(1_500)
                tapMeet = null
            }
            pairing.live && meet.no -> runAction { active ->
                withContext(Dispatchers.IO) { active.pairNearbyCancel(pairing.id) }
            }
            pairing.state == "compare" && meet.yes -> runAction { active ->
                withContext(Dispatchers.IO) { active.pairNearbyConfirm(pairing.id, if (meet.mine) "automatic" else "manual") }
            }
            pairing.state == "done" && !meet.done -> tapMeet = meet.copy(done = true)
            (pairing.state == "failed" || pairing.state == "declined") && meet.problem.isEmpty() ->
                tapMeet = meet.copy(problem = pairingStatusText(pairing.state, pairing.reason))
        }
    }

    LaunchedEffect(home?.people, tappedPin) {
        if (tappedPin.isEmpty()) return@LaunchedEffect
        val person = home?.people?.firstOrNull { it.fingerprint == tappedPin } ?: return@LaunchedEffect
        val recent = System.currentTimeMillis() - tappedAt < 2 * 60_000L
        tappedPin = ""
        if (recent) {
            if (heldCount > 0) currentCallbacks.onSendHeld(listOf(person))
            else peerSend = PeerSend(person.displayLabel, pin = person.fingerprint)
        }
    }

    // Picked files get their page at once, so a tap finds it, and the copies
    // follow. Copies of large files wait until a phone has opened the page.
    // This effect owns the page: it holds the lock for as long as the page is
    // up and takes it down when the files stop being held or the screen goes.
    val tapPageLock = remember { Mutex() }
    LaunchedEffect(sharedUris, nfcAvailability == NfcAvailability.Enabled, session, home != null, tapPageTurn) {
        val active = session ?: return@LaunchedEffect
        if (sharedUris.isEmpty() || nfcAvailability != NfcAvailability.Enabled || home == null) return@LaunchedEffect
        tapPageLock.withLock {
            if (currentTapGuest != null) return@withLock // the user's own page
            suspend fun addToPage(paths: List<String>): Boolean = withContext(NonCancellable + Dispatchers.IO) {
                runCatching {
                    val request = JSONObject().put("paths", JSONArray(paths)).put("shared", true).put("add", true)
                    parseGuestView(active.call("POST", "guest", request.toString()))?.let { guestOverride = it }
                }.isSuccess
            }
            try {
                // Not cancellable: a page that was asked for must be known about.
                if (!addToPage(emptyList())) return@withLock
                tapGuestReady = true
                val large = withContext(Dispatchers.IO) {
                    sharedUris.take(32).sumOf { sizeOfUri(context, it) } > TAP_GUEST_LIMIT
                }
                if (large) snapshotFlow { currentTapGuest?.phones.orEmpty().isNotEmpty() }.first { it }
                val staged = runCatching {
                    withContext(Dispatchers.IO) { stageDocuments(sharedUris.take(32)) }
                }.getOrElse { problem ->
                    if (problem is CancellationException) throw problem
                    error = friendlyErrorText(problem.message.orEmpty())
                    return@withLock
                }
                addToPage(staged)
                awaitCancellation()
            } finally {
                // Not ours to close once the user has started a page of their own.
                if (tapGuestReady) {
                    tapGuestReady = false
                    guestOverride = null
                    withContext(NonCancellable + Dispatchers.IO) {
                        runCatching { active.call("DELETE", "guest", "") }
                    }
                }
            }
        }
    }

    val eligibleForTap = resumed &&
        route is AppRoute.Home &&
        stickerWritePerson == null &&
        (!addSheetOpen || tapGuest != null) &&
        nfcAvailability == NfcAvailability.Enabled

    val offeringTap = heldCount > 0 || tapGuest != null
    LaunchedEffect(linkReadAt) {
        if (linkReadAt == 0L) return@LaunchedEffect
        delay(8_000)
        linkReadAt = 0L
    }

    // One screen for a send: a phone on the page first, else MeDrop devices.
    val pageStage = if (addSheetOpen) null else pageSendStage(tapGuest, heldCount)
    val sendStage = pageStage ?: peerSend?.let { peerSendStage(it, home?.sending.orEmpty()) }
    LaunchedEffect(eligibleForTap, offeringTap, activity) {
        NfcTapController.setForegroundEligible(activity, eligibleForTap, offeringTap)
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

    TapWave(tapRingTrigger) {
    SharedTransitionLayout(Modifier.fillMaxSize()) {
        AnimatedContent(
            targetState = route,
            transitionSpec = {
                if (reducedMotion) {
                    fadeIn(tween(DeskMotion.REDUCED_FADE_MS)) togetherWith fadeOut(tween(DeskMotion.REDUCED_FADE_MS))
                } else if (targetState is AppRoute.Home) {
                    (fadeIn(tween(200)) + slideInHorizontally(DeskMotion.settleSpring()) { -it / 10 }) togetherWith
                        (fadeOut(tween(150)) + slideOutHorizontally(tween(160)) { it / 8 })
                } else {
                    (fadeIn(tween(220)) + slideInHorizontally(DeskMotion.settleSpring()) { it / 10 }) togetherWith
                        (fadeOut(tween(140)) + slideOutHorizontally(tween(150)) { -it / 12 })
                }
            },
            label = "desk-route",
        ) { current ->
            val previewScale = if (current != AppRoute.Home) (1f - backProgress * 0.045f) else 1f
            val previewOffset = if (current != AppRoute.Home) backProgress * 42f else 0f

            ProvideSharedScopes(
                sharedTransitionScope = this@SharedTransitionLayout,
                animatedVisibilityScope = this@AnimatedContent,
            ) {
                Box(
                    Modifier
                        .fillMaxSize()
                        .graphicsLayer {
                            scaleX = previewScale
                            scaleY = previewScale
                            translationX = previewOffset * density
                        },
                ) {
                    when (current) {
                        AppRoute.Home -> HomeScreen(
                            home = home,
                            session = session,
                            engineDown = engineDown,
                            error = error.ifBlank { if (engineDown) serviceError else "" },
                            heldCount = heldCount,
                            heldLabel = heldLabel,
                            canTap = nfcAvailability == NfcAvailability.Enabled,
                            highlightedPin = highlightedPin,
                            sentRecently = sentRecently,
                            nearbyMerged = nearbyMerged,
                            receivedItems = mergedReceived,
                            localNetworkDenied = localNetDenied,
                            copiedKey = copiedKey,
                            sharedClipboardOn = sharedClipboard.on,
                            snackbarHostState = snackbarHostState,
                            callbacks = homeCallbacks,
                        )
                        is AppRoute.Device -> {
                            val person = home?.people?.find { it.fingerprint == current.fingerprint }
                            if (person == null) {
                                LaunchedEffect(current.fingerprint) { setRoute(AppRoute.Home) }
                            } else {
                                DevicePage(
                                    person = person,
                                    session = session,
                                    sending = home?.sending.orEmpty(),
                                    sentRecently = person.fingerprint in sentRecently,
                                    permissions = peerPerms[person.fingerprint] ?: PeerPermissions(),
                                    error = error,
                                    onBack = ::navigateBack,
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
                                            sendAndFollow(active, listOf(person), emptyList(), text, fromShare = false)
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
                                    onSavePermissions = { perms -> savePermissions(person, perms) },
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
                                            setRoute(AppRoute.Home)
                                        }
                                    },
                                    showTapSticker = nfcAvailability != NfcAvailability.Unavailable && (person.form == DeviceForm.Computer || person.form.isBox()),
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
                            visibility = home?.visibility ?: "everyone",
                            localNetworkDenied = localNetDenied,
                            conflictPolicy = conflictPolicy,
                            remote = remoteOverride ?: home?.remote ?: HomeRemote(),
                            sharedClipboard = sharedClipboard,
                            hasHiddenItems = savedLedger.any { it.rowKey in hiddenKeys } || hasArchivedInbox,
                            blockedDevices = blockedDevices,
                            saveToLabel = effectiveSaveLabel,
                            customSaveFolder = saveTreeUri.isNotBlank(),
                            notificationsEnabled = notificationsEnabled,
                            bootStartEnabled = bootStartEnabled,
                            bootError = bootError,
                            appearance = appearance,
                            error = error,
                            statusNotice = settingsNotice,
                            onBack = ::navigateBack,
                            onRenameSelf = ::renameSelf,
                            onSetKind = { kind ->
                                runAction { active ->
                                    withContext(Dispatchers.IO) { active.call("POST", "self/kind", JSONObject().put("kind", kind).toString()) }
                                    flashSettingsNotice("Saved")
                                }
                            },
                            clipboardPeers = home?.people.orEmpty().filter { it.mine }.map { it to (peerPerms[it.fingerprint]?.clipboard ?: true) },
                            onSetPeerClipboard = { person, on ->
                                savePermissions(person, (peerPerms[person.fingerprint] ?: PeerPermissions()).copy(clipboard = on))
                            },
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
                                    flashSettingsNotice("Saved")
                                }
                            },
                            onSetVisibility = homeCallbacks.onSetVisibility,
                            onSetConflictPolicy = { policy ->
                                runAction { active ->
                                    val payload = JSONObject()
                                        .put("receiving", JSONObject().put("conflict_policy", policy))
                                        .toString()
                                    withContext(Dispatchers.IO) { active.call("POST", "config", payload) }
                                    conflictPolicy = policy
                                    flashSettingsNotice("Saved")
                                }
                            },
                            onSetRemote = { on ->
                                runAction { active ->
                                    val payload = JSONObject().put("on", on).toString()
                                    val raw = withContext(Dispatchers.IO) { active.call("POST", "remote", payload) }
                                    remoteOverride = parseRemoteView(raw)
                                    flashSettingsNotice("Saved")
                                }
                            },
                            onSetSharedClipboard = { on ->
                                runAction { active ->
                                    val raw = withContext(Dispatchers.IO) { active.setSharedClipboard(on) }
                                    sharedClipboard = parseSharedClipboard(raw)
                                    flashSettingsNotice("Saved")
                                }
                            },
                            onPickSaveFolder = { runCatching { pickSaveFolder.launch(null) } },
                            onResetSaveFolder = {
                                AppSettings.setSaveTree(context, "", "")
                                saveTreeUri = ""
                                saveTreeLabel = ""
                                flashSettingsNotice("Saved")
                            },
                            onSetPictureSharing = { on ->
                                runAction { active ->
                                    withContext(Dispatchers.IO) { active.setPictureSharing(on) }
                                    flashSettingsNotice("Saved")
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
                                    flashSettingsNotice("Saved")
                                }
                            },
                            onToggleBootStart = { want ->
                                bootStartEnabled = want
                                AppSettings.setBootStart(context, want)
                                flashSettingsNotice("Saved")
                            },
                            onSetAppearance = { mode ->
                                AppSettings.setAppearance(context, mode)
                                onAppearanceChange(mode)
                                flashSettingsNotice("Saved")
                            },
                            onOpenHidden = { setRoute(AppRoute.Hidden) },
                            onOpenTapSpot = if (nfcAvailability == NfcAvailability.Unavailable) null else ({ setRoute(AppRoute.TapSpot) }),
                            onUnblockDevice = { device ->
                                runAction { active ->
                                    val payload = JSONObject()
                                        .put("fingerprint", device.fingerprint)
                                        .put("revision", device.revision)
                                        .toString()
                                    withContext(Dispatchers.IO) { active.call("POST", "peers/unblock", payload) }
                                    blockedDevices = blockedDevices.filterNot { it.fingerprint == device.fingerprint }
                                    flashSettingsNotice("Unblocked")
                                }
                            },
                            onOpenAppSettings = { LocalNetworkPermission.openAppSettings(context) },
                        )
                        AppRoute.Hidden -> HiddenItemsScreen(
                            session = session,
                            onBack = ::navigateBack,
                        )
                        AppRoute.TapSpot -> TapSpotScreen(
                            resumed = resumed,
                            enabled = nfcAvailability == NfcAvailability.Enabled,
                            onTouched = ::ring,
                            onBack = ::navigateBack,
                        )
                        AppRoute.Connection -> ConnectionScreen(
                            self = home?.self ?: HomeSelf(name = AppSettings.name(context)),
                            session = session,
                            listening = home?.listening ?: HomeListening(),
                            onBack = ::navigateBack,
                            onRestartWithListen = ::restartWithListen,
                            onStopEngine = { context.stopService(Intent(context, TransferService::class.java)) },
                        )
                    }
                }
            }
        }
    }

    fun saveSelfKind() {
        // Told apart from the screen size. Settings changes it.
        val kind = if (detectIsTablet(context)) "tablet" else "phone"
        runAction { active ->
            withContext(Dispatchers.IO) { active.call("POST", "self/kind", JSONObject().put("kind", kind).toString()) }
        }
    }

    if (home?.self?.setup == true && !welcomed) {
        WelcomeSheet(
            currentName = home!!.self.name,
            askReceive = !home!!.listening.asked && !home!!.listening.fixed,
            onSkip = { name ->
                welcomed = true
                if (name != home?.self?.name) renameSelf(name)
                if (home?.listening?.asked == false) homeCallbacks.onSetVisibility("off")
                // Saved, so the question does not come back at the next start.
                saveSelfKind()
            },
            onDone = { name ->
                welcomed = true
                if (name != home?.self?.name) renameSelf(name)
                if (home?.listening?.asked == false) homeCallbacks.onSetVisibility("everyone")
                saveSelfKind()
                addSheetOpen = true
            },
        )
    }

    if (addSheetOpen && home != null) {
        AddDeviceSheet(
            listening = home!!.listening,
            nearby = nearbyMerged,
            guest = guestOverride ?: home?.guest,
            localNetworkDenied = localNetDenied,
            nfcDisabled = nfcAvailability == NfcAvailability.Disabled,
            error = error,
            onDismiss = { error = ""; addSheetOpen = false },
            onPairNearby = homeCallbacks.onPairNearby,
            onSendLocalSend = { item ->
                addSheetOpen = false
                sendLocalSend(item)
            },
            onPairCard = { card ->
                tapMeet = null
                runAction { active ->
                    val known = home?.people?.firstOrNull { it.fingerprint.isNotEmpty() && it.fingerprint in card }
                    if (known != null) {
                        fun ready() = reaches(known.fingerprint)
                        addSheetOpen = false
                        peerSend = PeerSend(known.displayLabel, pin = known.fingerprint)
                        if (!ready()) LinkKey.inCard(card)?.takeIf { linkReady() }?.let { DirectLink.join(context, it) }
                        if (withTimeoutOrNull(12_000L) { while (!ready()) delay(200) } != null) return@runAction
                        peerSend = null // it may have removed this phone, so pair again
                    }
                    LinkKey.inCard(card)?.takeIf { linkReady() }?.let { key ->
                        DirectLink.close() // both would have the same address
                        joinIfNeeded(key) { home?.pairing?.state.let { it != null && it != "connecting" } }
                    }
                    withContext(Dispatchers.IO) { active.pairNearbyStart("", "", card) }
                }
            },
            onLoadCard = {
                val active = TransferService.sessions.value ?: return@AddDeviceSheet null
                runCatching {
                    val link = DirectLink.host(context)?.wire.orEmpty()
                    val raw = withContext(Dispatchers.IO) { active.pairNearbyCardDirect(link) }
                    val obj = JSONObject(raw)
                    obj.optString("card") to obj.optString("qr_png")
                }.getOrNull()
            },
            onStartGuest = { pick -> scope.launch {
                if (home?.listening?.reachable != true && linkReady()) DirectLink.host(context)
                tapGuestReady = false // now the user's own page, not to be closed for them
                val shared = nfcAvailability == NfcAvailability.Enabled
                // With a page already up, its own "Add files" always asks which.
                if (pick && sharedUris.isNotEmpty() && (guestOverride ?: home?.guest) == null) {
                    // Offer what was already shared to MeDrop, without asking again.
                    runAction { active ->
                        val staged = withContext(Dispatchers.IO) { stageDocuments(sharedUris.take(32)) }
                        val payload = JSONObject().put("paths", JSONArray(staged)).put("shared", shared).toString()
                        val raw = withContext(Dispatchers.IO) { active.call("POST", "guest", payload) }
                        guestOverride = parseGuestView(raw)
                    }
                } else if (pick) {
                    pendingGuestPick = true
                    runCatching { pickFiles.launch(arrayOf("*/*")) }
                        .onFailure { pendingGuestPick = false; error = "No file picker available" }
                } else {
                    runAction { active ->
                        val payload = JSONObject().put("paths", JSONArray()).put("shared", shared).toString()
                        val raw = withContext(Dispatchers.IO) { active.call("POST", "guest", payload) }
                        guestOverride = parseGuestView(raw)
                    }
                }
            } },
            linkSupported = DirectLink.supported(context),
            onAllowLink = { linkReady() },
            onSetGuestNetwork = { network ->
                runAction { active ->
                    if (network == "direct" && (!linkReady() || DirectLink.host(context) == null)) {
                        error = "This phone can’t open its own Wi-Fi right now"
                        return@runAction
                    }
                    val payload = JSONObject()
                        .put("network", network)
                        .put("keep_files", true)
                        .put("shared", nfcAvailability == NfcAvailability.Enabled)
                        .toString()
                    val raw = withContext(Dispatchers.IO) { active.call("POST", "guest", payload) }
                    guestOverride = parseGuestView(raw)
                }
            },
            onCloseGuest = {
                runAction { active ->
                    withContext(Dispatchers.IO) { active.call("DELETE", "guest", "") }
                    guestOverride = null
                }
            },
            onTurnOnReceiving = { homeCallbacks.onSetVisibility("everyone") },
            onOpenAppSettings = { LocalNetworkPermission.openAppSettings(context) },
            onOpenNfcSettings = { NfcTapController.openNfcSettings(context) },
            onOpenNotShowingUp = {
                error = ""
                addSheetOpen = false
                connectionReturnKey = "home"
                setRoute(AppRoute.Connection)
            },
        )
    }

    val pairing = home?.pairing
    val ask = home?.incoming?.firstOrNull()
    if (pairing != null && tapMeet?.pairing(pairing) != null) {
        // The card of the phone that was touched shows this one.
    } else if (pairing != null) {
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
    val shownMeet = tapMeet?.takeIf { !it.no && !it.quiet && sendStage == null }
    TapGuide(
        visible = eligibleForTap && (offeringTap || linkReadAt != 0L) && !addSheetOpen && sendStage == null && shownMeet == null,
        note = if (linkReadAt != 0L) "Tap the banner on the other phone" else "Hold the top of the other phone here",
    )
    SendPanel(
        stage = sendStage,
        person = home?.people?.firstOrNull { it.fingerprint == peerSend?.pin },
        session = session,
        buzzWhenDone = pageStage != null, // sends to devices buzz where they are watched
        meet = shownMeet,
        pairing = home?.pairing,
        onConnect = { tapMeet = tapMeet?.copy(yes = true) },
        onNotNow = {
            tapMeet = tapMeet?.copy(no = true)
            tappedPin = ""
        },
        onChoose = {
            val target = home?.people?.firstOrNull { it.fingerprint == peerSend?.pin }
            if (pageStage != null) pendingGuestPick = true else pendingSendTarget = target
            if (pageStage != null || target != null) {
                runCatching { pickFiles.launch(arrayOf("*/*")) }.onFailure {
                    pendingGuestPick = false
                    pendingSendTarget = null
                    error = "No file picker available"
                }
            }
        },
        onDone = {
            val fromShare = if (pageStage != null) startedFromShare else peerSend?.fromShare == true
            peerSend = null
            if (pageStage != null) {
                guestOverride = null
                home = home?.copy(guest = null)
                if (heldCount > 0) currentOnClearHeldShare() // its page closes with it
                if (!tapGuestReady) runAction { active ->
                    withContext(Dispatchers.IO) { active.call("DELETE", "guest", "") }
                }
            }
            setRoute(AppRoute.Home)
            if (fromShare) currentOnShareSent()
        },
    )
    UpdatePrompt(session.takeIf { home != null }, sending = home?.sending.orEmpty().any { it.state == "sending" })
    }
}

private const val TAP_GUEST_LIMIT = 200L * 1024 * 1024

/** The size a provider reports, or more than any limit when it reports none. */
private fun sizeOfUri(context: Context, uri: Uri): Long = runCatching {
    context.contentResolver.query(uri, arrayOf(OpenableColumns.SIZE), null, null, null)?.use {
        if (it.moveToFirst() && !it.isNull(0)) it.getLong(0) else null
    }
}.getOrNull() ?: (TAP_GUEST_LIMIT + 1)

private fun displayNameForUri(context: Context, uri: Uri): String {
    val raw = runCatching {
        context.contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use {
            if (it.moveToFirst()) it.getString(0) else null
        }
    }.getOrNull().orEmpty()
    return cleanUntrustedText(raw).trim().ifBlank { "1 item" }
}
