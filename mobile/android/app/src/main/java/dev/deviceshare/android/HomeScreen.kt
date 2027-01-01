package dev.deviceshare.android

import android.graphics.Bitmap
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.layout.boundsInRoot
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.layout.positionInRoot
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import bindings.Session
import dev.deviceshare.android.desk.DeskDeviceStand
import dev.deviceshare.android.desk.DeskPillButton
import dev.deviceshare.android.desk.DeskRect
import dev.deviceshare.android.desk.DeskRoomBackground
import dev.deviceshare.android.desk.DeskScanBand
import dev.deviceshare.android.desk.DeskThingCard
import dev.deviceshare.android.desk.DeskThingKind
import dev.deviceshare.android.desk.DraggableDeskThing
import dev.deviceshare.android.desk.DraggedThingOverlay
import dev.deviceshare.android.desk.LocalDeskPalette
import dev.deviceshare.android.desk.computeDeskMetrics
import dev.deviceshare.android.desk.deskDropTargetIndex
import dev.deviceshare.android.desk.dragLeanDegrees
import dev.deviceshare.android.desk.rememberDeskHaptics
import dev.deviceshare.android.desk.thingKindFor

internal data class HomeScreenCallbacks(
    val onStartEngine: () -> Unit,
    val onSetReceiving: (Boolean) -> Unit,
    val onSetVisibility: (String) -> Unit,
    val onRenameSelf: (String) -> Unit,
    val onOpenAdd: () -> Unit,
    val onOpenSettings: () -> Unit,
    val onOpenPerson: (HomePerson) -> Unit,
    val onPairNearby: (HomeNearby) -> Unit,
    val onSendLocalSend: (HomeNearby) -> Unit,
    val onSendHeld: (List<HomePerson>) -> Unit,
    val onPickFor: (List<HomePerson>) -> Unit,
    val onClearHeld: () -> Unit,
    val onRetrySend: (String) -> Unit,
    val onSendReceivedTo: (HomeReceived, HomePerson) -> Unit,
    val onOpenReceived: (HomeReceived) -> Unit,
    val onCopyReceived: (HomeReceived) -> Unit,
    val onRetrySave: (HomeReceived) -> Unit,
    val onHideReceived: (List<HomeReceived>) -> Unit,
    val onClearReceived: (List<HomeReceived>) -> Unit,
    val onTakeSharedClipboard: () -> Unit,
    val onShareSharedClipboard: () -> Unit,
    val onOpenAppSettings: () -> Unit,
)

private fun Set<String>.toggled(value: String) = if (value in this) this - value else this + value

private data class ActiveThingDrag(
    val item: HomeReceived,
    val center: Offset,
    val thumb: Bitmap?,
    val kind: DeskThingKind,
    val title: String,
    val leanDegrees: Float = 0f,
)

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun HomeScreen(
    home: HomeView?,
    session: Session?,
    engineDown: Boolean,
    error: String,
    heldCount: Int,
    heldLabel: String,
    canTap: Boolean = false,
    highlightedPin: String?,
    sentRecently: Map<String, Long>,
    nearbyMerged: List<HomeNearby>,
    receivedItems: List<HomeReceived>,
    localNetworkDenied: Boolean,
    copiedKey: String?,
    sharedClipboardOn: Boolean = false,
    snackbarHostState: SnackbarHostState,
    callbacks: HomeScreenCallbacks,
) {
    val palette = LocalDeskPalette.current
    val haptics = rememberDeskHaptics()

    if (engineDown || home == null) {
        HomeBlankView(
            title = if (engineDown) "MeDrop stopped" else null,
            detail = if (engineDown) "Start it again to send and receive nearby." else null,
            primaryLabel = if (engineDown) "Start again" else null,
            onPrimary = callbacks.onStartEngine,
            error = error,
        )
        return
    }
    if (!home.listening.asked && !home.listening.fixed) {
        HomeBlankView(
            title = "Receive files here?",
            detail = "People nearby will see “${cleanUntrustedText(home.self.name)}”. You accept each time unless it’s one of your devices.",
            primaryLabel = "Turn on",
            onPrimary = { callbacks.onSetVisibility("everyone") },
            quietLabel = "Not now",
            onQuiet = { callbacks.onSetVisibility("off") },
            error = error,
        )
        return
    }

    var renameOpen by remember { mutableStateOf(false) }
    var visibilityMenuOpen by remember { mutableStateOf(false) }
    var activeDrag by remember { mutableStateOf<ActiveThingDrag?>(null) }
    var hoveredPin by remember { mutableStateOf<String?>(null) }
    val deviceBounds = remember { mutableStateMapOf<String, DeskRect>() }
    val dropPulses = remember { mutableStateMapOf<String, Int>() }
    var dragVelocityX by remember { mutableStateOf(0f) }
    // Long-pressed devices, to send to several at once.
    var picked by remember { mutableStateOf(emptySet<String>()) }
    val pickedPeople = home.people.filter { it.fingerprint in picked }
    BackHandler(pickedPeople.isNotEmpty()) { picked = emptySet() }

    val orderedPeople = remember(home.people) {
        home.people.filter { it.mine } + home.people.filter { !it.mine }
    }
    val receivedGroups = remember(receivedItems) { groupReceivedTransfers(receivedItems) }
    val shareMode = heldCount > 0
    val visibility = home.visibility
    val isReceivingOff = visibility == "off" && !home.listening.fixed
    val isNoNetwork = !isReceivingOff && home.listening.on && !home.listening.reachable && !home.listening.fixed
    val isSearching = !isReceivingOff && !isNoNetwork && orderedPeople.isEmpty() && nearbyMerged.isEmpty() && home.tailnet.isEmpty()

    val density = LocalDensity.current
    val hitPadPx = with(density) { 18.dp.toPx() }
    val captionHeightPx = with(density) { 56.dp.toPx() }
    val thingSizeCache = remember { mutableIntStateOf(88) }
    var measuredDeskEdgeY by remember { mutableStateOf<Float?>(null) }
    var receivedTopY by remember { mutableStateOf<Float?>(null) }
    var rootTopY by remember { mutableStateOf(0f) }

    fun resolveHoveredPerson(center: Offset): HomePerson? {
        val rects = orderedPeople.mapNotNull { p -> deviceBounds[p.fingerprint]?.let { p to it } }
        val idx = deskDropTargetIndex(center.x, center.y, rects.map { it.second }, hitPadPx)
        return if (idx >= 0) rects[idx].first else null
    }

    BoxWithConstraints(
        Modifier
            .fillMaxSize()
            .onGloballyPositioned { coords -> rootTopY = coords.boundsInRoot().top },
    ) {
        val metrics = computeDeskMetrics(
            widthDp = maxWidth.value,
            heightDp = maxHeight.value,
            deviceCount = orderedPeople.size,
            shareMode = shareMode,
            fontScale = density.fontScale,
        )
        thingSizeCache.intValue = metrics.thingSizeDp.toInt()
        val maxBarWidth = maxWidth

        DeskRoomBackground(
            deskEdgeFraction = metrics.deskEdgeRatio,
            deskEdgeYPx = when {
                orderedPeople.isNotEmpty() -> measuredDeskEdgeY
                // No device stands on the desk yet: received things still lie on it.
                receivedGroups.isNotEmpty() && (nearbyMerged.isNotEmpty() || home.tailnet.isNotEmpty()) -> receivedTopY
                else -> null
            },
        )
        DeskScanBand(active = isSearching)

        Scaffold(
            modifier = Modifier.fillMaxSize().statusBarsPadding(),
            containerColor = Color.Transparent,
            snackbarHost = { SnackbarHost(snackbarHostState, modifier = Modifier.navigationBarsPadding()) },
        ) { innerPadding ->
            Column(
                Modifier
                    .fillMaxSize()
                    .padding(innerPadding),
                horizontalAlignment = Alignment.CenterHorizontally,
            ) {
                Column(
                    Modifier
                        .widthIn(max = metrics.maxContentWidthDp.dp)
                        .fillMaxSize(),
                ) {
                    // Top bar: mark, device name (tap to rename), visibility pill, Add pill, Settings icon pill.
                        Row(
                        Modifier
                            .fillMaxWidth()
                            .heightIn(min = 58.dp)
                            .padding(start = 14.dp, end = 10.dp, top = 8.dp, bottom = 4.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        // A narrow screen gives the mark's room to this device's name.
                        if (maxBarWidth >= 360.dp) {
                            Image(
                                painter = brandMarkPainter(),
                                contentDescription = null,
                                modifier = Modifier.size(28.dp),
                            )
                        }
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(4.dp),
                            modifier = Modifier
                                .weight(1f)
                                .heightIn(min = 48.dp)
                                .clip(RoundedCornerShape(10.dp))
                                .clickable(role = Role.Button) { renameOpen = true }
                                .padding(horizontal = 4.dp, vertical = 6.dp),
                        ) {
                            Text(
                                text = cleanUntrustedText(home.self.name).ifBlank { brandAppName() },
                                style = MaterialTheme.typography.titleMedium,
                                fontWeight = FontWeight.Medium,
                                color = palette.ink,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f, fill = false),
                            )
                            HomeIcon(HomeIconKind.Edit, size = 13.dp, tint = palette.muted)
                        }

                        Box {
                            DeskPillButton(
                                onClick = { visibilityMenuOpen = true },
                                contentPadding = PaddingValues(horizontal = 10.dp, vertical = 7.dp),
                            ) {
                                Row(
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(5.dp),
                                ) {
                                    val (pillText, dotActive) = when {
                                        home.listening.fixed -> (if (metrics.isWide) "Private address" else "On") to true
                                        visibility == "off" -> "Off" to false
                                        isNoNetwork -> (if (metrics.isWide) "Not on Wi-Fi" else "No Wi-Fi") to false
                                        metrics.isWide -> visibilityLabel(visibility) to true
                                        visibility == "everyone" -> "All" to true
                                        else -> "Mine" to true
                                    }
                                    Box(
                                        Modifier
                                            .size(7.dp)
                                            .clip(CircleShape)
                                            .background(
                                                if (dotActive) palette.live
                                                else palette.muted.copy(alpha = 0.55f),
                                            ),
                                    )
                                    Text(
                                        text = pillText,
                                        style = MaterialTheme.typography.labelMedium,
                                        fontWeight = FontWeight.Medium,
                                        color = palette.ink,
                                        maxLines = 1,
                                    )
                                }
                            }
                            DropdownMenu(
                                expanded = visibilityMenuOpen,
                                onDismissRequest = { visibilityMenuOpen = false },
                                containerColor = palette.cardSurface,
                            ) {
                                for (mode in listOf("everyone", "mine", "off")) {
                                    DropdownMenuItem(
                                        text = {
                                            Column {
                                                Text(
                                                    visibilityLabel(mode),
                                                    fontWeight = if (visibility == mode) FontWeight.SemiBold else FontWeight.Normal,
                                                    color = palette.ink,
                                                )
                                                Text(
                                                    visibilityDescription(mode),
                                                    style = MaterialTheme.typography.labelSmall,
                                                    color = palette.muted,
                                                )
                                            }
                                        },
                                        onClick = {
                                            visibilityMenuOpen = false
                                            callbacks.onSetVisibility(mode)
                                        },
                                    )
                                }
                            }
                        }

                        DeskPillButton(
                            onClick = callbacks.onOpenAdd,
                            contentPadding = PaddingValues(horizontal = 11.dp, vertical = 7.dp),
                        ) {
                            Text(
                                "Add",
                                style = MaterialTheme.typography.labelMedium,
                                fontWeight = FontWeight.Medium,
                                color = palette.ink,
                                maxLines = 1,
                            )
                        }

                        DeskPillButton(
                            onClick = callbacks.onOpenSettings,
                            contentPadding = PaddingValues(9.dp),
                            visualModifier = Modifier.size(36.dp),
                            modifier = Modifier.semantics { contentDescription = "Settings" },
                        ) {
                            HomeIcon(HomeIconKind.Settings, size = 17.dp, tint = palette.ink)
                        }
                    }

                    if (pickedPeople.isNotEmpty()) {
                        Row(
                            Modifier.fillMaxWidth().padding(horizontal = 16.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            DeskPillButton(onClick = {
                                val to = pickedPeople
                                picked = emptySet()
                                if (heldCount > 0) {
                                    haptics.drop()
                                    callbacks.onSendHeld(to)
                                } else {
                                    callbacks.onPickFor(to)
                                }
                            }) {
                                val who = countLabel(pickedPeople.size, "device")
                                Text(
                                    if (heldCount > 0) "Send to $who" else "Choose files for $who",
                                    style = MaterialTheme.typography.labelMedium,
                                    fontWeight = FontWeight.Medium,
                                    color = palette.ink,
                                )
                            }
                            TextButton(onClick = { picked = emptySet() }, modifier = Modifier.heightIn(min = 48.dp)) {
                                Text("Cancel", color = palette.muted)
                            }
                        }
                    }

                    // Scrollable Desk scene (supports 200% font scaling cleanly).
                    Column(
                        Modifier
                            .weight(1f)
                            .fillMaxWidth()
                            .verticalScroll(rememberScrollState())
                            .navigationBarsPadding()
                            .padding(bottom = 24.dp),
                        verticalArrangement = Arrangement.spacedBy(16.dp),
                    ) {
                        // Quiet status banner lines for every engine state.
                        Column(
                            Modifier
                                .fillMaxWidth()
                                .padding(horizontal = 16.dp),
                            verticalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            if (isReceivingOff) {
                                QuietDeskNotice(
                                    title = "Receiving is off",
                                    detail = "Nothing can arrive.",
                                    actionLabel = "Turn on",
                                    onAction = { callbacks.onSetVisibility("everyone") },
                                )
                            } else if (isNoNetwork) {
                                QuietDeskNotice(
                                    title = "Not on Wi-Fi",
                                    detail = "Nearby devices need Wi-Fi, a hotspot, or Tailscale.",
                                    actionLabel = null,
                                    onAction = null,
                                )
                            }
                            if (localNetworkDenied) {
                                LocalNetworkDeniedCard(onOpenSettings = callbacks.onOpenAppSettings)
                            }
                            if (error.isNotBlank()) {
                                Text(
                                    text = error,
                                    color = palette.error,
                                    style = MaterialTheme.typography.bodySmall,
                                )
                            }
                        }

                        // Devices standing on the desk.
                        if (orderedPeople.isNotEmpty()) {
                            DeskDevicesRow(
                                people = orderedPeople,
                                session = session,
                                sending = home.sending,
                                sentRecently = sentRecently,
                                highlightedPin = highlightedPin,
                                picked = picked,
                                onLongPress = { person ->
                                    haptics.drop()
                                    picked = picked.toggled(person.fingerprint)
                                },
                                hoveredPin = hoveredPin,
                                anyDragActive = activeDrag != null,
                                dropPulses = dropPulses,
                                metrics = metrics,
                                onBoundsChanged = { pin, rect -> deviceBounds[pin] = rect },
                                onTap = { person ->
                                    if (pickedPeople.isNotEmpty()) {
                                        picked = picked.toggled(person.fingerprint)
                                    } else if (shareMode) {
                                        dropPulses[person.fingerprint] = (dropPulses[person.fingerprint] ?: 0) + 1
                                        haptics.drop()
                                        callbacks.onSendHeld(listOf(person))
                                    } else {
                                        callbacks.onOpenPerson(person)
                                    }
                                },
                                onRetryFailed = { jobId -> callbacks.onRetrySend(jobId) },
                                onRowBottomY = { wallBottomY ->
                                    measuredDeskEdgeY = (wallBottomY - rootTopY).coerceAtLeast(0f)
                                },
                            )
                        } else if (isSearching) {
                            DeskEmptyStage(
                                title = "Looking for devices nearby",
                                detail = "Open MeDrop on your other device, or add one with a code.",
                                actionLabel = "Add a device",
                                onAction = callbacks.onOpenAdd,
                            )
                        } else if (nearbyMerged.isEmpty() && home.tailnet.isEmpty()) {
                            DeskEmptyStage(
                                title = if (isReceivingOff) "Nothing can arrive right now" else "Waiting for a connection",
                                detail = if (isReceivingOff) {
                                    "Your devices can find this one once receiving is back on."
                                } else {
                                    "Nearby devices need Wi-Fi, a hotspot, or Tailscale."
                                },
                                actionLabel = null,
                                onAction = null,
                            )
                        }

                        // Share-sheet mode: held things lie prominently right in front of the devices.
                        if (shareMode) {
                            HeldShareDeskFront(
                                title = heldLabel,
                                count = heldCount,
                                canTap = canTap,
                                thingSize = metrics.thingSizeDp.dp,
                                onClear = callbacks.onClearHeld,
                                modifier = Modifier.padding(horizontal = 16.dp),
                            )
                        }

                        // Quiet shared clipboard pills (only when turned on in Settings).
                        // Taking runs strictly when tapped, never automatically.
                        if (sharedClipboardOn) {
                            Row(
                                Modifier
                                    .fillMaxWidth()
                                    .padding(horizontal = 16.dp),
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                DeskPillButton(
                                    onClick = callbacks.onTakeSharedClipboard,
                                    contentPadding = PaddingValues(horizontal = 13.dp, vertical = 8.dp),
                                ) {
                                    Row(
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                                    ) {
                                        HomeIcon(HomeIconKind.Clipboard, size = 14.dp, tint = palette.ink)
                                        Text(
                                            "Get copied",
                                            style = MaterialTheme.typography.labelMedium,
                                            fontWeight = FontWeight.Medium,
                                            color = palette.ink,
                                            maxLines = 1,
                                        )
                                    }
                                }
                                DeskPillButton(
                                    onClick = callbacks.onShareSharedClipboard,
                                    contentPadding = PaddingValues(horizontal = 13.dp, vertical = 8.dp),
                                ) {
                                    Text(
                                        "Share copy",
                                        style = MaterialTheme.typography.labelMedium,
                                        color = palette.muted,
                                        maxLines = 1,
                                    )
                                }
                            }
                        }

                        // Nearby & LocalSend devices discovered close by.
                        if (nearbyMerged.isNotEmpty() || home.tailnet.isNotEmpty()) {
                            Column(
                                Modifier
                                    .fillMaxWidth()
                                    .padding(horizontal = 16.dp),
                                verticalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                Text(
                                    text = if (home.tailnet.isNotEmpty()) "Nearby and on Tailscale" else "Nearby",
                                    style = MaterialTheme.typography.labelMedium,
                                    color = palette.muted,
                                )
                                FlowRow(
                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                    verticalArrangement = Arrangement.spacedBy(8.dp),
                                ) {
                                    for (item in nearbyMerged) {
                                        if (item.isLocalSend) {
                                            NearbyDeskChip(
                                                label = cleanUntrustedText(item.name).ifBlank { "Nearby device" },
                                                sub = "LocalSend",
                                                onClick = { callbacks.onSendLocalSend(item) },
                                            )
                                        } else {
                                            NearbyDeskChip(
                                                label = cleanUntrustedText(item.name).ifBlank { "Nearby device" },
                                                sub = null,
                                                onClick = { callbacks.onPairNearby(item) },
                                            )
                                        }
                                    }
                                    for (tail in home.tailnet) {
                                        TailnetDeskChip(tail)
                                    }
                                }
                            }
                        }

                        // Front of the desk: received prints, paper sheets, notes, and link slips.
                        if (receivedGroups.isNotEmpty()) {
                            Spacer(
                                Modifier.onGloballyPositioned { coords ->
                                    receivedTopY = (coords.positionInRoot().y - rootTopY).coerceAtLeast(0f)
                                },
                            )
                            DeskReceivedSection(
                                groups = receivedGroups,
                                people = orderedPeople,
                                copiedKey = copiedKey,
                                thingSize = metrics.thingSizeDp.dp,
                                isWide = metrics.isWide,
                                onOpen = callbacks.onOpenReceived,
                                onCopy = callbacks.onCopyReceived,
                                onRetrySave = callbacks.onRetrySave,
                                onHide = callbacks.onHideReceived,
                                onClearAll = { callbacks.onClearReceived(receivedItems) },
                                onSendToPerson = { item, person ->
                                    dropPulses[person.fingerprint] = (dropPulses[person.fingerprint] ?: 0) + 1
                                    haptics.drop()
                                    callbacks.onSendReceivedTo(item, person)
                                },
                                onDragStart = { item, origin, thumb, kind, title ->
                                    haptics.pickUp()
                                    dragVelocityX = 0f
                                    activeDrag = ActiveThingDrag(item, origin, thumb, kind, title)
                                },
                                onDragMove = { delta ->
                                    val cur = activeDrag ?: return@DeskReceivedSection
                                    val nextCenter = cur.center + delta
                                    dragVelocityX = dragVelocityX * 0.65f + delta.x * 22f
                                    val target = resolveHoveredPerson(nextCenter)
                                    val nextPin = target?.fingerprint
                                    if (nextPin != hoveredPin) {
                                        hoveredPin = nextPin
                                        if (nextPin != null) haptics.hoverDevice()
                                    }
                                    activeDrag = cur.copy(
                                        center = nextCenter,
                                        leanDegrees = dragLeanDegrees(dragVelocityX),
                                    )
                                },
                                onDragEnd = {
                                    val cur = activeDrag
                                    val target = cur?.let { resolveHoveredPerson(it.center) }
                                    activeDrag = null
                                    hoveredPin = null
                                    if (cur != null && target != null) {
                                        dropPulses[target.fingerprint] = (dropPulses[target.fingerprint] ?: 0) + 1
                                        haptics.drop()
                                        callbacks.onSendReceivedTo(cur.item, target)
                                    }
                                },
                                onDragCancel = {
                                    activeDrag = null
                                    hoveredPin = null
                                },
                            )
                        }
                    }
                }
            }
        }

        // Root overlay for the currently dragged desk thing.
        activeDrag?.let { drag ->
            DraggedThingOverlay(
                center = drag.center,
                leanDegrees = drag.leanDegrees,
                kind = drag.kind,
                title = drag.title,
                thumb = drag.thumb,
                size = thingSizeCache.intValue.dp,
            )
        }
    }

    if (renameOpen) {
        RenameDialog(
            title = "Device name",
            initial = cleanUntrustedText(home.self.name),
            onDismiss = { renameOpen = false },
            onSave = { next ->
                renameOpen = false
                callbacks.onRenameSelf(next)
            },
        )
    }
}

@Composable
private fun QuietDeskNotice(
    title: String,
    detail: String,
    actionLabel: String?,
    onAction: (() -> Unit)?,
) {
    val palette = LocalDeskPalette.current
    Surface(
        shape = RoundedCornerShape(14.dp),
        color = palette.pillBg,
        border = BorderStroke(1.dp, palette.pillEdge),
        modifier = Modifier.fillMaxWidth(),
    ) {
        Row(
            Modifier.padding(horizontal = 14.dp, vertical = 10.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(1.dp)) {
                Text(
                    text = title,
                    style = MaterialTheme.typography.bodyMedium,
                    fontWeight = FontWeight.Medium,
                    color = palette.ink,
                )
                Text(
                    text = detail,
                    style = MaterialTheme.typography.labelSmall,
                    color = palette.muted,
                )
            }
            if (actionLabel != null && onAction != null) {
                Box(
                    Modifier
                        .heightIn(min = 48.dp)
                        .widthIn(min = 48.dp)
                        .clip(RoundedCornerShape(8.dp))
                        .clickable(role = Role.Button, onClick = onAction)
                        .padding(horizontal = 8.dp),
                    contentAlignment = Alignment.Center,
                ) {
                    Text(
                        text = actionLabel,
                        style = MaterialTheme.typography.labelMedium,
                        fontWeight = FontWeight.Medium,
                        color = palette.ink,
                        textDecoration = TextDecoration.Underline,
                    )
                }
            }
        }
    }
}

@Composable
private fun DeskDevicesRow(
    people: List<HomePerson>,
    session: Session?,
    sending: List<HomeSend>,
    sentRecently: Map<String, Long>,
    highlightedPin: String?,
    picked: Set<String>,
    onLongPress: (HomePerson) -> Unit,
    hoveredPin: String?,
    anyDragActive: Boolean,
    dropPulses: Map<String, Int>,
    metrics: dev.deviceshare.android.desk.DeskMetrics,
    onBoundsChanged: (String, DeskRect) -> Unit,
    onTap: (HomePerson) -> Unit,
    onRetryFailed: (String) -> Unit,
    onRowBottomY: (Float) -> Unit = {},
) {
    val context = LocalContext.current

    @Composable
    fun StandItem(person: HomePerson) {
        var picture by remember(person.fingerprint, person.picture) {
            mutableStateOf(DevicePictureStore.getCached(person.fingerprint, person.picture))
        }
        LaunchedEffect(session, person.fingerprint, person.picture) {
            if (person.picture.isNotEmpty() && picture == null) {
                picture = DevicePictureStore.load(context, session, person.fingerprint, person.picture)
            }
        }
        val alreadyDelivered = person.fingerprint in sentRecently &&
            sending.firstOrNull { it.fingerprint == person.fingerprint }?.let {
                it.state == "done" && it.error == "Already delivered"
            } == true
        val status = deviceStatus(person, sending, person.fingerprint in sentRecently).let {
            if (alreadyDelivered) it.copy(note = "Already delivered") else it
        }
        val latestFailed = sending.firstOrNull { it.fingerprint == person.fingerprint && isStoppedSend(it) }

        DeskDeviceStand(
            person = person,
            picture = picture,
            status = status,
            frameHeight = metrics.deviceHeightDp.dp,
            slotWidth = metrics.deviceSlotWidthDp.dp,
            highlighted = person.fingerprint == highlightedPin,
            selected = person.fingerprint in picked,
            onLongPress = { onLongPress(person) },
            isDropTarget = person.fingerprint == hoveredPin,
            anyDragActive = anyDragActive,
            dropPulseToken = dropPulses[person.fingerprint] ?: 0,
            sentRecently = person.fingerprint in sentRecently,
            onTap = { onTap(person) },
            onRetryFailed = latestFailed?.let { job -> { onRetryFailed(job.id) } },
            onWallBottomY = if (person == people.lastOrNull()) onRowBottomY else null,
            modifier = Modifier.onGloballyPositioned { coords ->
                val b = coords.boundsInRoot()
                onBoundsChanged(person.fingerprint, DeskRect(b.left, b.top, b.right, b.bottom))
            },
        )
    }

    if (metrics.scrollSideways) {
        Row(
            Modifier
                .fillMaxWidth()
                .horizontalScroll(rememberScrollState())
                .padding(horizontal = 16.dp, vertical = 8.dp),
            horizontalArrangement = Arrangement.spacedBy(12.dp),
            verticalAlignment = Alignment.Bottom,
        ) {
            for (person in people) {
                key(person.fingerprint) { StandItem(person) }
            }
        }
    } else {
        Column(
            Modifier
                .fillMaxWidth()
                .padding(horizontal = 12.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            for (rowPeople in people.chunked(metrics.columns.coerceAtLeast(1))) {
                Row(
                    Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceEvenly,
                    verticalAlignment = Alignment.Bottom,
                ) {
                    for (person in rowPeople) {
                        key(person.fingerprint) { StandItem(person) }
                    }
                }
            }
        }
    }
}

@Composable
private fun HeldShareDeskFront(
    title: String,
    count: Int,
    canTap: Boolean,
    thingSize: androidx.compose.ui.unit.Dp,
    onClear: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = LocalDeskPalette.current
    Surface(
        shape = RoundedCornerShape(18.dp),
        color = palette.pillBg,
        border = BorderStroke(1.dp, palette.pillEdge),
        shadowElevation = if (palette.dark) 2.dp else 5.dp,
        modifier = modifier.fillMaxWidth(),
    ) {
        Row(
            Modifier.padding(horizontal = 16.dp, vertical = 14.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(14.dp),
        ) {
            DeskThingCard(
                kind = if (count > 0 && title == "Text") DeskThingKind.Note else DeskThingKind.Sheet,
                title = title,
                subtitle = if (count > 1) countLabel(count, "item") else "",
                thumb = null,
                size = (thingSize * 0.72f).coerceAtMost(72.dp),
                rotationDegrees = -2.5f,
                extraCount = (count - 1).coerceAtLeast(0),
            )
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(
                    text = title,
                    style = MaterialTheme.typography.titleSmall,
                    fontWeight = FontWeight.Medium,
                    color = palette.ink,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
                Text(
                    text = if (canTap) "Tap, long-press for several, or touch phones"
                    else "Tap to send, long-press for several",
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.muted,
                )
                // Under the words: beside them it left a small screen one letter per line.
                TextButton(onClick = onClear, modifier = Modifier.align(Alignment.End).heightIn(min = 48.dp)) {
                    Text("Don’t send", color = palette.muted)
                }
            }
        }
    }
}

@Composable
private fun DeskEmptyStage(
    title: String,
    detail: String,
    actionLabel: String?,
    onAction: (() -> Unit)?,
) {
    val palette = LocalDeskPalette.current
    Column(
        Modifier
            .fillMaxWidth()
            .padding(horizontal = 24.dp, vertical = 48.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Image(
            painter = brandMarkPainter(),
            contentDescription = null,
            modifier = Modifier.size(48.dp).alpha(0.88f),
        )
        Text(
            text = title,
            style = MaterialTheme.typography.titleMedium,
            fontWeight = FontWeight.Medium,
            color = palette.ink,
            textAlign = TextAlign.Center,
        )
        Text(
            text = detail,
            style = MaterialTheme.typography.bodySmall,
            color = palette.muted,
            textAlign = TextAlign.Center,
            modifier = Modifier.widthIn(max = 300.dp),
        )
        if (actionLabel != null && onAction != null) {
            DeskPillButton(onClick = onAction) {
                Text(
                    actionLabel,
                    style = MaterialTheme.typography.labelMedium,
                    fontWeight = FontWeight.Medium,
                    color = palette.ink,
                )
            }
        }
    }
}

@Composable
private fun NearbyDeskChip(
    label: String,
    sub: String?,
    onClick: () -> Unit,
) {
    val palette = LocalDeskPalette.current
    DeskPillButton(
        onClick = onClick,
        contentPadding = PaddingValues(horizontal = 13.dp, vertical = 8.dp),
    ) {
        Row(
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            HomeIcon(HomeIconKind.Plus, size = 14.dp, tint = palette.ink)
            Text(
                text = label,
                style = MaterialTheme.typography.bodySmall,
                fontWeight = FontWeight.Medium,
                color = palette.ink,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            if (!sub.isNullOrEmpty()) {
                Text(
                    text = sub,
                    style = MaterialTheme.typography.labelSmall,
                    color = palette.muted,
                    maxLines = 1,
                )
            }
        }
    }
}

@Composable
private fun TailnetDeskChip(item: HomeTailnet) {
    val palette = LocalDeskPalette.current
    Surface(
        modifier = Modifier.heightIn(min = 36.dp).alpha(0.72f),
        shape = CircleShape,
        color = Color.Transparent,
        border = BorderStroke(1.dp, palette.hairline),
    ) {
        Box(
            contentAlignment = Alignment.Center,
            modifier = Modifier.padding(horizontal = 12.dp, vertical = 6.dp),
        ) {
            Text(
                "${cleanUntrustedText(item.name)} · needs MeDrop",
                style = MaterialTheme.typography.labelSmall,
                color = palette.muted,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun DeskReceivedSection(
    groups: List<ReceivedGroup>,
    people: List<HomePerson>,
    copiedKey: String?,
    thingSize: androidx.compose.ui.unit.Dp,
    isWide: Boolean,
    onOpen: (HomeReceived) -> Unit,
    onCopy: (HomeReceived) -> Unit,
    onRetrySave: (HomeReceived) -> Unit,
    onHide: (List<HomeReceived>) -> Unit,
    onClearAll: () -> Unit,
    onSendToPerson: (HomeReceived, HomePerson) -> Unit,
    onDragStart: (HomeReceived, Offset, Bitmap?, DeskThingKind, String) -> Unit,
    onDragMove: (Offset) -> Unit,
    onDragEnd: () -> Unit,
    onDragCancel: () -> Unit,
) {
    val palette = LocalDeskPalette.current
    val context = LocalContext.current

    Column(
        Modifier
            .fillMaxWidth()
            .padding(start = 16.dp, end = 16.dp, top = 16.dp, bottom = 10.dp),
        verticalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        Row(
            Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            Text(
                text = "Received",
                style = MaterialTheme.typography.labelMedium,
                color = palette.muted,
            )
            TextButton(
                onClick = onClearAll,
                contentPadding = PaddingValues(horizontal = 10.dp, vertical = 0.dp),
                modifier = Modifier.heightIn(min = 48.dp).widthIn(min = 48.dp),
            ) {
                Text(
                    "Clear",
                    style = MaterialTheme.typography.labelMedium,
                    fontWeight = FontWeight.Medium,
                    color = palette.ink,
                )
            }
        }

        val itemsContent: @Composable () -> Unit = {
            for (group in groups) {
                key(group.key) {
                    val item = group.items.first()
                    val isText = item.kind != "file"
                    val kind = thingKindFor(item)
                    var thumb by remember(item.rowKey, item.savedUri) { mutableStateOf<Bitmap?>(null) }
                    var firstLine by remember(item.rowKey) { mutableStateOf("") }
                    var menuHide by remember(group.key) { mutableStateOf(false) }

                    LaunchedEffect(item.rowKey, item.savedUri) {
                        if (!isText && isMediaFilename(item.name)) {
                            thumb = ReceivedFilesStore.loadThumbnail(context, item)
                        }
                        if (isText) firstLine = ReceivedFilesStore.loadFirstLine(context, item)
                    }

                    val title = firstLine.ifEmpty { receivedTitle(item) }
                    val whenLabel = formatRelativeTime(item.received)
                    val subtitle = when {
                        copiedKey == item.rowKey -> "Copied"
                        whenLabel.isNotEmpty() -> whenLabel
                        else -> cleanUntrustedText(item.sender)
                    }
                    val canForward = people.isNotEmpty() && (isText || item.savedUri.isNotEmpty() || item.path.isNotEmpty())

                    DraggableDeskThing(
                        itemKey = group.key,
                        kind = kind,
                        title = title,
                        subtitle = subtitle,
                        thumb = thumb,
                        size = thingSize,
                        extraCount = (group.items.size - 1).coerceAtLeast(0),
                        people = people,
                        canForward = canForward,
                        errorText = item.saveError,
                        onTap = { if (isText) onCopy(item) else onOpen(item) },
                        onRetrySave = { onRetrySave(item) },
                        onHide = { onHide(group.items) },
                        onSendToPerson = { person -> onSendToPerson(item, person) },
                        onDragStart = { origin, bmp, k, t -> onDragStart(item, origin, bmp, k, t) },
                        onDragMove = onDragMove,
                        onDragEnd = onDragEnd,
                        onDragCancel = onDragCancel,
                    )

                    if (menuHide) {
                        AlertDialog(
                            onDismissRequest = { menuHide = false },
                            title = { Text(title, maxLines = 1, overflow = TextOverflow.Ellipsis) },
                            text = { Text("Hide this row? The saved file stays.") },
                            confirmButton = {
                                TextButton(onClick = { menuHide = false; onHide(group.items) }) { Text("Hide") }
                            },
                            dismissButton = {
                                TextButton(onClick = { menuHide = false }) { Text("Cancel") }
                            },
                        )
                    }
                }
            }
        }

        FlowRow(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(if (isWide) 18.dp else 14.dp),
            verticalArrangement = Arrangement.spacedBy(14.dp),
        ) {
            itemsContent()
        }
    }
}

@Composable
internal fun HomeBlankView(
    title: String?,
    detail: String?,
    primaryLabel: String?,
    onPrimary: () -> Unit,
    quietLabel: String? = null,
    onQuiet: (() -> Unit)? = null,
    error: String = "",
) {
    val palette = LocalDeskPalette.current
    Box(Modifier.fillMaxSize()) {
        DeskRoomBackground(deskEdgeFraction = 0.78f)
        DeskScanBand(active = title == null)
        Column(
            Modifier
                .fillMaxSize()
                .safeDrawingPadding()
                .padding(horizontal = 32.dp, vertical = 40.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.Center,
        ) {
            Image(
                painter = brandMarkPainter(),
                contentDescription = null,
                modifier = Modifier.size(64.dp),
            )
            Spacer(Modifier.height(18.dp))
            if (title != null) {
                Text(
                    title,
                    style = MaterialTheme.typography.headlineSmall,
                    fontWeight = FontWeight.Medium,
                    color = palette.ink,
                    textAlign = TextAlign.Center,
                )
            }
            if (detail != null) {
                Spacer(Modifier.height(8.dp))
                Text(
                    detail,
                    style = MaterialTheme.typography.bodyMedium,
                    color = palette.muted,
                    textAlign = TextAlign.Center,
                    modifier = Modifier.widthIn(max = 310.dp),
                )
            }
            if (primaryLabel != null) {
                Spacer(Modifier.height(26.dp))
                Column(
                    Modifier.width(224.dp),
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Button(
                        onClick = onPrimary,
                        shape = CircleShape,
                        colors = ButtonDefaults.buttonColors(
                            containerColor = palette.ink,
                            contentColor = if (palette.dark) Color(0xFF141413) else Color.White,
                        ),
                        modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                    ) {
                        Text(primaryLabel, fontWeight = FontWeight.Medium)
                    }
                    if (quietLabel != null && onQuiet != null) {
                        TextButton(
                            onClick = onQuiet,
                            modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                        ) {
                            Text(quietLabel, color = palette.muted)
                        }
                    }
                }
            }
            if (error.isNotBlank()) {
                Spacer(Modifier.height(12.dp))
                Text(error, color = palette.error, style = MaterialTheme.typography.bodySmall, textAlign = TextAlign.Center)
            }
        }
    }
}

@Composable
internal fun LocalNetworkDeniedCard(onOpenSettings: () -> Unit) {
    val palette = LocalDeskPalette.current
    Surface(
        shape = RoundedCornerShape(14.dp),
        color = palette.pillBg,
        border = BorderStroke(1.dp, palette.pillEdge),
        modifier = Modifier.fillMaxWidth(),
    ) {
        Row(
            Modifier.padding(horizontal = 14.dp, vertical = 10.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Text(
                "Allow nearby devices in Settings",
                style = MaterialTheme.typography.bodySmall,
                color = palette.ink,
                modifier = Modifier.weight(1f),
            )
            OutlinedButton(
                onClick = onOpenSettings,
                shape = CircleShape,
                border = BorderStroke(1.dp, palette.hairline),
                contentPadding = PaddingValues(horizontal = 14.dp, vertical = 6.dp),
                modifier = Modifier.heightIn(min = 48.dp),
            ) {
                Text("Open", color = palette.ink, style = MaterialTheme.typography.labelMedium)
            }
        }
    }
}

@Composable
internal fun RenameDialog(
    title: String,
    initial: String,
    onDismiss: () -> Unit,
    onSave: (String) -> Unit,
) {
    var value by remember(initial) { mutableStateOf(initial) }
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(title) },
        text = {
            OutlinedTextField(
                value = value,
                onValueChange = { value = it.take(63) },
                singleLine = true,
                modifier = Modifier.fillMaxWidth(),
            )
        },
        confirmButton = {
            TextButton(onClick = { onSave(value.trim()) }) { Text("Save") }
        },
        dismissButton = {
            TextButton(onClick = onDismiss) { Text("Cancel") }
        },
    )
}
