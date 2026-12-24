package dev.deviceshare.android

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.util.Base64
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import kotlinx.coroutines.delay

internal sealed class HomeSheetState {
    data object None : HomeSheetState()
    data object Add : HomeSheetState()
    data object Settings : HomeSheetState()
    data class Person(val fingerprint: String) : HomeSheetState()
}

internal data class HomeScreenCallbacks(
    val onStartEngine: () -> Unit,
    val onSetReceiving: (Boolean) -> Unit,
    val onPairNearby: (HomeNearby) -> Unit,
    val onPairCard: (String) -> Unit,
    val onConfirmPairing: (id: String, mine: Boolean) -> Unit,
    val onCancelPairing: (id: String) -> Unit,
    val onLoadPairingCard: suspend () -> Pair<String, String>?,
    val onAnswerIncoming: (id: String, accept: Boolean) -> Unit,
    val onPickFiles: (HomePerson) -> Unit,
    val onPickFolder: (HomePerson) -> Unit,
    val onSendText: (HomePerson, String) -> Unit,
    val onSendHeld: (HomePerson) -> Unit,
    val onClearHeld: () -> Unit,
    val onQueueAction: (id: String, action: String) -> Unit,
    val onSetMine: (HomePerson, Boolean) -> Unit,
    val onRemovePerson: (HomePerson) -> Unit,
    val onSaveReceived: (HomeReceived) -> Unit,
    val onCopyReceived: (HomeReceived) -> Unit,
    val onToggleNotifications: (Boolean) -> Unit,
    val onToggleBootStart: (Boolean) -> Unit,
    val onSetAppearance: (String) -> Unit,
    val onOpenAdvanced: () -> Unit,
    val onOpenAppSettings: () -> Unit,
    val onDismissError: () -> Unit,
)

@Composable
internal fun HomeScreen(
    home: HomeView?,
    engineDown: Boolean,
    error: String,
    heldCount: Int,
    heldLabel: String,
    highlightedPin: String?,
    sentRecently: Map<String, Long>,
    nearbyMerged: List<HomeNearby>,
    localNetworkDenied: Boolean,
    notificationsEnabled: Boolean,
    bootStartEnabled: Boolean,
    bootError: String,
    appearance: String,
    copiedKey: String?,
    sheet: HomeSheetState,
    onSheetChange: (HomeSheetState) -> Unit,
    callbacks: HomeScreenCallbacks,
) {
    val scheme = MaterialTheme.colorScheme
    if (engineDown || home == null) {
        HomeBlankView(
            title = if (engineDown) "MeDrop stopped" else null,
            detail = null,
            primaryLabel = if (engineDown) "Start again" else null,
            onPrimary = callbacks.onStartEngine,
            error = error,
        )
        return
    }
    if (!home.listening.asked && !home.listening.fixed) {
        HomeBlankView(
            title = "Receive files here?",
            detail = "People nearby will see “${cleanUntrustedText(home.self.name)}”. Only devices you add can send.",
            primaryLabel = "Turn on",
            onPrimary = { callbacks.onSetReceiving(true) },
            quietLabel = "Not now",
            onQuiet = { callbacks.onSetReceiving(false) },
            error = error,
        )
        return
    }

    val mine = home.people.filter { it.mine }
    val others = home.people.filter { !it.mine }
    val receivedGroups = groupReceivedTransfers(home.received)
    val openPerson = (sheet as? HomeSheetState.Person)?.let { ref ->
        home.people.find { it.fingerprint == ref.fingerprint }
    }

    Column(Modifier.fillMaxSize().background(scheme.background).safeDrawingPadding()) {
        // Header bar
        Row(
            Modifier.fillMaxWidth().heightIn(min = 56.dp).padding(start = 16.dp, end = 8.dp, top = 4.dp, bottom = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Image(
                painter = painterResource(R.drawable.ic_medrop_mark),
                contentDescription = null,
                modifier = Modifier.size(24.dp),
            )
            val canTurnOnReceiving = !home.listening.on && !home.listening.fixed
            Column(
                Modifier
                    .weight(1f)
                    .heightIn(min = 44.dp)
                    .clip(RoundedCornerShape(8.dp))
                    .then(
                        if (canTurnOnReceiving) {
                            Modifier.clickable(role = Role.Button) { callbacks.onSetReceiving(true) }
                        } else {
                            Modifier
                        },
                    )
                    .padding(horizontal = 4.dp),
                verticalArrangement = Arrangement.Center,
            ) {
                Text(
                    text = cleanUntrustedText(home.self.name).ifBlank { "MeDrop" },
                    style = MaterialTheme.typography.titleSmall,
                    fontWeight = FontWeight.Medium,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                when {
                    canTurnOnReceiving -> {
                        Text(
                            text = "Receiving is off",
                            color = scheme.primary,
                            style = MaterialTheme.typography.labelMedium,
                        )
                    }
                    !home.listening.reachable -> {
                        Text(
                            text = "No network",
                            color = scheme.onSurfaceVariant,
                            style = MaterialTheme.typography.labelMedium,
                        )
                    }
                }
            }
            OutlinedButton(
                onClick = { callbacks.onDismissError(); onSheetChange(HomeSheetState.Add) },
                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 0.dp),
                shape = RoundedCornerShape(8.dp),
                border = BorderStroke(1.dp, scheme.outlineVariant),
                colors = ButtonDefaults.outlinedButtonColors(
                    containerColor = scheme.surface,
                    contentColor = scheme.onSurface,
                ),
                modifier = Modifier.height(36.dp),
            ) {
                HomeIcon(HomeIconKind.Plus, size = 16.dp, tint = scheme.onSurface)
                Spacer(Modifier.width(6.dp))
                Text("Add", style = MaterialTheme.typography.labelLarge, fontWeight = FontWeight.Medium)
            }
            IconButton(
                onClick = { callbacks.onDismissError(); onSheetChange(HomeSheetState.Settings) },
                modifier = Modifier.size(36.dp).semantics { contentDescription = "Settings" },
            ) {
                HomeIcon(HomeIconKind.Settings, size = 18.dp, tint = scheme.onSurfaceVariant)
            }
        }
        HorizontalDivider(color = scheme.outlineVariant)

        Column(
            Modifier
                .weight(1f)
                .fillMaxWidth()
                .verticalScroll(rememberScrollState())
                .padding(horizontal = 16.dp, vertical = 20.dp),
            verticalArrangement = Arrangement.spacedBy(24.dp),
        ) {
            if (heldCount > 0) {
                HeldShareBanner(
                    title = heldLabel,
                    onClear = callbacks.onClearHeld,
                )
            }
            if (localNetworkDenied) {
                LocalNetworkDeniedCard(onOpenSettings = callbacks.onOpenAppSettings)
            }
            if (mine.isNotEmpty()) {
                DeviceTileSection(
                    title = "My devices",
                    people = mine,
                    sending = home.sending,
                    sentRecently = sentRecently,
                    highlightedPin = highlightedPin,
                    onTap = { person ->
                        if (heldCount > 0) callbacks.onSendHeld(person)
                        else {
                            callbacks.onDismissError()
                            onSheetChange(HomeSheetState.Person(person.fingerprint))
                        }
                    },
                )
            }
            if (others.isNotEmpty()) {
                DeviceTileSection(
                    title = "People",
                    people = others,
                    sending = home.sending,
                    sentRecently = sentRecently,
                    highlightedPin = highlightedPin,
                    onTap = { person ->
                        if (heldCount > 0) callbacks.onSendHeld(person)
                        else {
                            callbacks.onDismissError()
                            onSheetChange(HomeSheetState.Person(person.fingerprint))
                        }
                    },
                )
            }
            if (nearbyMerged.isNotEmpty()) {
                NearbyTileSection(
                    items = nearbyMerged,
                    onTap = callbacks.onPairNearby,
                )
            }
            if (home.people.isEmpty() && nearbyMerged.isEmpty()) {
                NobodyEmptyState()
            }
            if (error.isNotBlank() && sheet is HomeSheetState.None && home.pairing == null && home.incoming.isEmpty()) {
                Text(error, color = scheme.error, style = MaterialTheme.typography.bodySmall)
            }
            if (receivedGroups.isNotEmpty()) {
                ReceivedListSection(
                    groups = receivedGroups,
                    copiedKey = copiedKey,
                    onSave = callbacks.onSaveReceived,
                    onCopy = callbacks.onCopyReceived,
                )
            }
        }
    }

    // Main sheets
    when {
        openPerson != null -> PersonBottomSheet(
            person = openPerson,
            sending = home.sending,
            error = error,
            onDismiss = { callbacks.onDismissError(); onSheetChange(HomeSheetState.None) },
            onPickFiles = { callbacks.onPickFiles(openPerson) },
            onPickFolder = { callbacks.onPickFolder(openPerson) },
            onSendText = { text -> callbacks.onSendText(openPerson, text) },
            onQueueAction = callbacks.onQueueAction,
            onSetMine = { mineFlag -> callbacks.onSetMine(openPerson, mineFlag) },
            onRemove = { callbacks.onRemovePerson(openPerson); onSheetChange(HomeSheetState.None) },
        )
        sheet is HomeSheetState.Add -> AddBottomSheet(
            listening = home.listening,
            nearby = nearbyMerged,
            localNetworkDenied = localNetworkDenied,
            error = error,
            onDismiss = { callbacks.onDismissError(); onSheetChange(HomeSheetState.None) },
            onPairNearby = callbacks.onPairNearby,
            onPairCard = callbacks.onPairCard,
            onLoadCard = callbacks.onLoadPairingCard,
            onTurnOnReceiving = { callbacks.onSetReceiving(true) },
            onOpenAppSettings = callbacks.onOpenAppSettings,
        )
        sheet is HomeSheetState.Settings -> SettingsBottomSheet(
            listening = home.listening,
            folder = home.folder,
            notificationsEnabled = notificationsEnabled,
            bootStartEnabled = bootStartEnabled,
            bootError = bootError,
            appearance = appearance,
            error = error,
            onDismiss = { callbacks.onDismissError(); onSheetChange(HomeSheetState.None) },
            onSetReceiving = callbacks.onSetReceiving,
            onToggleNotifications = callbacks.onToggleNotifications,
            onToggleBootStart = callbacks.onToggleBootStart,
            onSetAppearance = callbacks.onSetAppearance,
            onOpenAdvanced = { onSheetChange(HomeSheetState.None); callbacks.onOpenAdvanced() },
        )
    }

    // Requests open on top so drafts or sheets underneath are never lost.
    val pairing = home.pairing
    val ask = home.incoming.firstOrNull()
    if (pairing != null) {
        PairingBottomSheet(
            pairing = pairing,
            error = error,
            onConfirm = { isMine -> callbacks.onConfirmPairing(pairing.id, isMine) },
            onCancel = { callbacks.onCancelPairing(pairing.id) },
        )
    } else if (ask != null) {
        AskBottomSheet(
            ask = ask,
            error = error,
            onAnswer = { accept -> callbacks.onAnswerIncoming(ask.id, accept) },
        )
    }
}

@Composable
private fun HomeBlankView(
    title: String?,
    detail: String?,
    primaryLabel: String?,
    onPrimary: () -> Unit,
    quietLabel: String? = null,
    onQuiet: (() -> Unit)? = null,
    error: String = "",
) {
    val scheme = MaterialTheme.colorScheme
    Box(
        Modifier.fillMaxSize().background(scheme.background).safeDrawingPadding().padding(32.dp),
        contentAlignment = Alignment.Center,
    ) {
        Column(
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(16.dp),
        ) {
            Image(
                painter = painterResource(R.drawable.ic_medrop_mark),
                contentDescription = null,
                modifier = Modifier.size(64.dp),
            )
            if (title != null) {
                Text(title, style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.Medium)
            }
            if (detail != null) {
                Text(
                    detail,
                    style = MaterialTheme.typography.bodyMedium,
                    color = scheme.onSurfaceVariant,
                    textAlign = TextAlign.Center,
                    modifier = Modifier.widthIn(max = 320.dp),
                )
            }
            if (primaryLabel != null) {
                Column(
                    Modifier.width(240.dp).padding(top = 8.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Button(
                        onClick = onPrimary,
                        shape = RoundedCornerShape(8.dp),
                        colors = ButtonDefaults.buttonColors(
                            containerColor = scheme.primary,
                            contentColor = scheme.onPrimary,
                        ),
                        modifier = Modifier.fillMaxWidth().height(44.dp),
                    ) {
                        Text(primaryLabel, fontWeight = FontWeight.Medium)
                    }
                    if (quietLabel != null && onQuiet != null) {
                        TextButton(
                            onClick = onQuiet,
                            modifier = Modifier.fillMaxWidth().height(40.dp),
                        ) {
                            Text(quietLabel, color = scheme.onSurfaceVariant)
                        }
                    }
                }
            }
            if (error.isNotBlank()) {
                Text(error, color = scheme.error, style = MaterialTheme.typography.bodySmall, textAlign = TextAlign.Center)
            }
        }
    }
}

@Composable
private fun HeldShareBanner(title: String, onClear: () -> Unit) {
    val scheme = MaterialTheme.colorScheme
    Surface(
        shape = RoundedCornerShape(12.dp),
        color = scheme.surface,
        border = BorderStroke(1.dp, scheme.primary),
        modifier = Modifier.fillMaxWidth(),
    ) {
        Row(
            Modifier.heightIn(min = 56.dp).padding(start = 16.dp, end = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            HomeIcon(HomeIconKind.File, size = 18.dp, tint = scheme.onSurface)
            Column(Modifier.weight(1f)) {
                Text(title, style = MaterialTheme.typography.bodyMedium, fontWeight = FontWeight.Medium, maxLines = 1, overflow = TextOverflow.Ellipsis)
                Text("Choose who gets it", style = MaterialTheme.typography.labelSmall, color = scheme.onSurfaceVariant)
            }
            IconButton(
                onClick = onClear,
                modifier = Modifier.size(36.dp).semantics { contentDescription = "Don’t send" },
            ) {
                HomeIcon(HomeIconKind.Close, size = 18.dp, tint = scheme.onSurfaceVariant)
            }
        }
    }
}

@Composable
private fun LocalNetworkDeniedCard(onOpenSettings: () -> Unit) {
    val scheme = MaterialTheme.colorScheme
    Surface(
        shape = RoundedCornerShape(12.dp),
        color = scheme.surface,
        border = BorderStroke(1.dp, scheme.outlineVariant),
        modifier = Modifier.fillMaxWidth(),
    ) {
        Row(
            Modifier.padding(horizontal = 16.dp, vertical = 12.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Text(
                "Allow nearby devices in Settings",
                style = MaterialTheme.typography.bodyMedium,
                modifier = Modifier.weight(1f),
            )
            TextButton(onClick = onOpenSettings) {
                Text("Open", color = scheme.primary)
            }
        }
    }
}

@Composable
private fun DeviceTileSection(
    title: String,
    people: List<HomePerson>,
    sending: List<HomeSend>,
    sentRecently: Map<String, Long>,
    highlightedPin: String?,
    onTap: (HomePerson) -> Unit,
) {
    val scheme = MaterialTheme.colorScheme
    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Text(
            title,
            style = MaterialTheme.typography.labelLarge,
            fontWeight = FontWeight.Medium,
            color = scheme.onSurfaceVariant,
        )
        BoxWithConstraints(Modifier.fillMaxWidth()) {
            val cols = (maxWidth / 220.dp).toInt().coerceAtLeast(1)
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                for (row in people.chunked(cols)) {
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        for (person in row) {
                            val status = deviceStatus(person, sending, person.fingerprint in sentRecently)
                            val icon = if (person.mine) {
                                if (person.device == "phone") HomeIconKind.Phone else HomeIconKind.Computer
                            } else null
                            DeviceTile(
                                name = cleanUntrustedText(person.name),
                                icon = icon,
                                note = status.note,
                                bad = status.bad,
                                progress = status.progress,
                                away = person.presence == "away",
                                highlighted = person.fingerprint == highlightedPin,
                                onClick = { onTap(person) },
                                modifier = Modifier.weight(1f),
                            )
                        }
                        repeat(cols - row.size) { Spacer(Modifier.weight(1f)) }
                    }
                }
            }
        }
    }
}

@Composable
private fun NearbyTileSection(items: List<HomeNearby>, onTap: (HomeNearby) -> Unit) {
    val scheme = MaterialTheme.colorScheme
    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Text(
            "Nearby",
            style = MaterialTheme.typography.labelLarge,
            fontWeight = FontWeight.Medium,
            color = scheme.onSurfaceVariant,
        )
        BoxWithConstraints(Modifier.fillMaxWidth()) {
            val cols = (maxWidth / 220.dp).toInt().coerceAtLeast(1)
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                for (row in items.chunked(cols)) {
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        for (item in row) {
                            DeviceTile(
                                name = cleanUntrustedText(item.name),
                                icon = HomeIconKind.Plus,
                                note = "",
                                bad = false,
                                progress = null,
                                away = false,
                                highlighted = false,
                                onClick = { onTap(item) },
                                modifier = Modifier.weight(1f),
                            )
                        }
                        repeat(cols - row.size) { Spacer(Modifier.weight(1f)) }
                    }
                }
            }
        }
    }
}

@Composable
private fun DeviceTile(
    name: String,
    icon: HomeIconKind?,
    note: String,
    bad: Boolean,
    progress: Float?,
    away: Boolean,
    highlighted: Boolean,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val scheme = MaterialTheme.colorScheme
    Surface(
        modifier = modifier
            .height(72.dp)
            .clip(RoundedCornerShape(12.dp))
            .clickable(role = Role.Button, onClick = onClick),
        shape = RoundedCornerShape(12.dp),
        color = scheme.surface,
        border = BorderStroke(1.dp, if (highlighted) scheme.primary else scheme.outlineVariant),
    ) {
        Row(
            Modifier.fillMaxSize().padding(horizontal = 12.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            DeviceAvatar(
                name = name,
                icon = icon,
                progress = progress,
                size = 48.dp,
                alpha = if (away) 0.55f else 1f,
            )
            Column(Modifier.weight(1f)) {
                Text(
                    name,
                    style = MaterialTheme.typography.bodyMedium,
                    fontWeight = FontWeight.Medium,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                if (note.isNotEmpty()) {
                    Text(
                        note,
                        style = MaterialTheme.typography.labelSmall,
                        color = if (bad) scheme.error else scheme.onSurfaceVariant,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
        }
    }
}

@Composable
private fun NobodyEmptyState() {
    val scheme = MaterialTheme.colorScheme
    val lineColor = scheme.outlineVariant
    Column(
        Modifier.fillMaxWidth().padding(vertical = 24.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(16.dp),
    ) {
        Box(Modifier.size(240.dp), contentAlignment = Alignment.Center) {
            Canvas(Modifier.size(240.dp).clearAndSetSemantics {}) {
                val s = Stroke(width = 1.5.dp.toPx())
                drawCircle(lineColor, 48.dp.toPx(), style = s)
                drawCircle(lineColor, 80.dp.toPx(), style = s)
                drawCircle(lineColor, 112.dp.toPx(), style = s)
            }
            Image(
                painter = painterResource(R.drawable.ic_medrop_mark),
                contentDescription = null,
                modifier = Modifier.size(48.dp),
            )
        }
        Text(
            "Open MeDrop on your other device",
            style = MaterialTheme.typography.bodyMedium,
            color = scheme.onSurfaceVariant,
        )
    }
}

@Composable
private fun ReceivedListSection(
    groups: List<ReceivedGroup>,
    copiedKey: String?,
    onSave: (HomeReceived) -> Unit,
    onCopy: (HomeReceived) -> Unit,
) {
    val scheme = MaterialTheme.colorScheme
    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Text(
            "Received",
            style = MaterialTheme.typography.labelLarge,
            fontWeight = FontWeight.Medium,
            color = scheme.onSurfaceVariant,
            modifier = Modifier.padding(bottom = 4.dp),
        )
        for (group in groups) {
            val item = group.items.first()
            val isText = item.kind != "file"
            val title = receivedTitle(item)
            val icon = when (item.kind) {
                "url" -> HomeIconKind.Link
                "file" -> HomeIconKind.File
                else -> HomeIconKind.Text
            }
            val extra = if (group.items.size > 1) "+${group.items.size - 1} · " else ""
            val whenLabel = formatRelativeTime(item.received)
            val subtitle = buildString {
                append(extra)
                append(cleanUntrustedText(item.sender))
                if (whenLabel.isNotEmpty()) append(", $whenLabel")
            }
            Row(
                Modifier.fillMaxWidth().heightIn(min = 56.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                HomeIcon(icon, size = 18.dp, tint = scheme.onSurfaceVariant)
                Column(Modifier.weight(1f)) {
                    Text(
                        title,
                        style = MaterialTheme.typography.bodyMedium,
                        fontWeight = FontWeight.Medium,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    Text(
                        subtitle,
                        style = MaterialTheme.typography.labelSmall,
                        color = scheme.onSurfaceVariant,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                TextButton(
                    onClick = { if (isText) onCopy(item) else onSave(item) },
                    contentPadding = PaddingValues(horizontal = 8.dp),
                ) {
                    Text(
                        when {
                            isText && copiedKey == item.path -> "Copied"
                            isText -> "Copy"
                            else -> "Save"
                        },
                        color = scheme.primary,
                    )
                }
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun PersonBottomSheet(
    person: HomePerson,
    sending: List<HomeSend>,
    error: String,
    onDismiss: () -> Unit,
    onPickFiles: () -> Unit,
    onPickFolder: () -> Unit,
    onSendText: (String) -> Unit,
    onQueueAction: (id: String, action: String) -> Unit,
    onSetMine: (Boolean) -> Unit,
    onRemove: () -> Unit,
) {
    val scheme = MaterialTheme.colorScheme
    var composingText by remember(person.fingerprint) { mutableStateOf(false) }
    var textValue by remember(person.fingerprint) { mutableStateOf("") }
    var showCode by remember(person.fingerprint) { mutableStateOf(false) }
    var confirmRemove by remember(person.fingerprint) { mutableStateOf(false) }
    val jobs = sending.filter { it.fingerprint == person.fingerprint }
    val activeJobs = jobs.filter(::isActiveSend)
    val failed = jobs.firstOrNull()?.takeIf(::isStoppedSend)

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
        containerColor = scheme.surface,
        shape = RoundedCornerShape(topStart = 16.dp, topEnd = 16.dp),
    ) {
        Column(
            Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(start = 20.dp, end = 20.dp, bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(16.dp),
        ) {
            SheetHeader(title = cleanUntrustedText(person.name), onClose = onDismiss)
            if (composingText) {
                OutlinedTextField(
                    value = textValue,
                    onValueChange = { textValue = it.take(16_384) },
                    label = { Text("Text") },
                    minLines = 4,
                    maxLines = 8,
                    modifier = Modifier.fillMaxWidth(),
                )
                Button(
                    enabled = textValue.isNotEmpty(),
                    onClick = { onSendText(textValue); textValue = ""; composingText = false },
                    shape = RoundedCornerShape(8.dp),
                    modifier = Modifier.fillMaxWidth().height(44.dp),
                ) { Text("Send", fontWeight = FontWeight.Medium) }
            } else {
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    ChoiceTile("Files", HomeIconKind.File, onPickFiles, Modifier.weight(1f))
                    ChoiceTile("Folder", HomeIconKind.Folder, onPickFolder, Modifier.weight(1f))
                    ChoiceTile("Text", HomeIconKind.Text, { composingText = true }, Modifier.weight(1f))
                }
                for (job in activeJobs) {
                    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                        val label = when {
                            job.kind != "file" -> "Text"
                            job.files > 1 -> countLabel(job.files, "file")
                            else -> cleanUntrustedText(job.name).ifBlank { "File" }
                        }
                        Text(label, modifier = Modifier.weight(1f), maxLines = 1, overflow = TextOverflow.Ellipsis)
                        TextButton(onClick = { onQueueAction(job.id, "cancel") }) { Text("Cancel", color = scheme.primary) }
                    }
                }
                if (failed != null) {
                    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                        Text(
                            sendProblemText(failed),
                            color = scheme.error,
                            modifier = Modifier.weight(1f),
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                        TextButton(onClick = { onQueueAction(failed.id, "discard") }) { Text("Clear", color = scheme.primary) }
                        TextButton(onClick = { onQueueAction(failed.id, "retry") }) { Text("Try again", color = scheme.primary) }
                    }
                }
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Row(
                        Modifier
                            .fillMaxWidth()
                            .clip(RoundedCornerShape(12.dp))
                            .background(scheme.background)
                            .padding(4.dp),
                        horizontalArrangement = Arrangement.spacedBy(4.dp),
                    ) {
                        SegmentButton("My device", person.mine, { onSetMine(true) }, Modifier.weight(1f))
                        SegmentButton("Someone else’s", !person.mine, { onSetMine(false) }, Modifier.weight(1f))
                    }
                    Text(
                        if (person.mine) "Files from it save by themselves" else "You’re asked before anything is saved",
                        style = MaterialTheme.typography.labelSmall,
                        color = scheme.onSurfaceVariant,
                    )
                }
                Row(
                    Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.Top,
                    horizontalArrangement = Arrangement.SpaceBetween,
                ) {
                    Column(Modifier.weight(1f)) {
                        Text(
                            "Security code",
                            style = MaterialTheme.typography.bodySmall,
                            color = scheme.onSurfaceVariant,
                            modifier = Modifier
                                .clip(RoundedCornerShape(6.dp))
                                .clickable { showCode = !showCode }
                                .padding(vertical = 4.dp),
                        )
                        if (showCode) {
                            Text(
                                person.fingerprint.chunked(4).joinToString(" "),
                                fontFamily = FontFamily.Monospace,
                                style = MaterialTheme.typography.labelSmall,
                                modifier = Modifier.padding(top = 4.dp),
                            )
                        }
                    }
                    TextButton(
                        onClick = { if (confirmRemove) onRemove() else confirmRemove = true },
                    ) {
                        Text(if (confirmRemove) "Really remove?" else "Remove", color = scheme.error)
                    }
                }
            }
            if (error.isNotBlank()) Text(error, color = scheme.error, style = MaterialTheme.typography.bodySmall)
        }
    }
}

@Composable
private fun ChoiceTile(label: String, icon: HomeIconKind, onClick: () -> Unit, modifier: Modifier = Modifier) {
    val scheme = MaterialTheme.colorScheme
    Surface(
        modifier = modifier
            .height(80.dp)
            .clip(RoundedCornerShape(12.dp))
            .clickable(role = Role.Button, onClick = onClick),
        shape = RoundedCornerShape(12.dp),
        color = scheme.background,
        border = BorderStroke(1.dp, scheme.outlineVariant),
    ) {
        Column(
            Modifier.fillMaxSize(),
            verticalArrangement = Arrangement.Center,
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            HomeIcon(icon, size = 24.dp, tint = scheme.onSurface)
            Spacer(Modifier.height(6.dp))
            Text(label, style = MaterialTheme.typography.labelLarge)
        }
    }
}

@Composable
private fun SegmentButton(label: String, selected: Boolean, onClick: () -> Unit, modifier: Modifier = Modifier) {
    val scheme = MaterialTheme.colorScheme
    Surface(
        modifier = modifier
            .height(34.dp)
            .clip(RoundedCornerShape(8.dp))
            .clickable(role = Role.RadioButton, onClick = onClick),
        shape = RoundedCornerShape(8.dp),
        color = if (selected) scheme.surface else Color.Transparent,
        border = if (selected) BorderStroke(1.dp, scheme.outlineVariant) else null,
    ) {
        Box(contentAlignment = Alignment.Center) {
            Text(
                label,
                style = MaterialTheme.typography.labelMedium,
                color = if (selected) scheme.onSurface else scheme.onSurfaceVariant,
                fontWeight = if (selected) FontWeight.Medium else FontWeight.Normal,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun PairingBottomSheet(
    pairing: HomePairing,
    error: String,
    onConfirm: (mine: Boolean) -> Unit,
    onCancel: () -> Unit,
) {
    val scheme = MaterialTheme.colorScheme
    LaunchedEffect(pairing.id, pairing.state) {
        if (pairing.state == "done") {
            delay(1600)
            onCancel()
        }
    }
    ModalBottomSheet(
        onDismissRequest = onCancel,
        containerColor = scheme.surface,
        shape = RoundedCornerShape(topStart = 16.dp, topEnd = 16.dp),
    ) {
        Column(
            Modifier.fillMaxWidth().padding(start = 20.dp, end = 20.dp, bottom = 28.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(16.dp),
        ) {
            SheetHeader(title = cleanUntrustedText(pairing.name), onClose = onCancel)
            DeviceAvatar(
                name = pairing.name,
                icon = if (pairing.device == "phone") HomeIconKind.Phone else HomeIconKind.Computer,
                size = 64.dp,
                progress = if (pairing.state == "done") 1f else null,
            )
            if (pairing.code.isNotEmpty() && (pairing.state == "compare" || pairing.state == "waiting")) {
                Text(
                    formatPairCode(pairing.code),
                    fontSize = 40.sp,
                    lineHeight = 48.sp,
                    fontWeight = FontWeight.Medium,
                    letterSpacing = 2.sp,
                    style = LocalTextStyle.current.copy(fontFeatureSettings = "tnum"),
                )
            }
            Text(
                pairingStatusText(pairing.state, pairing.reason),
                style = MaterialTheme.typography.bodyMedium,
                color = scheme.onSurfaceVariant,
                textAlign = TextAlign.Center,
            )
            if (pairing.state == "compare") {
                Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Button(
                        onClick = { onConfirm(true) },
                        shape = RoundedCornerShape(8.dp),
                        modifier = Modifier.fillMaxWidth().height(44.dp),
                    ) { Text("Yes, it’s mine", fontWeight = FontWeight.Medium) }
                    OutlinedButton(
                        onClick = { onConfirm(false) },
                        shape = RoundedCornerShape(8.dp),
                        border = BorderStroke(1.dp, scheme.outlineVariant),
                        modifier = Modifier.fillMaxWidth().height(44.dp),
                    ) { Text("Yes, it’s someone else’s", color = scheme.onSurface) }
                    TextButton(
                        onClick = onCancel,
                        modifier = Modifier.fillMaxWidth().height(40.dp),
                    ) { Text("No", color = scheme.onSurfaceVariant) }
                }
            } else if (pairing.state == "failed") {
                OutlinedButton(
                    onClick = onCancel,
                    shape = RoundedCornerShape(8.dp),
                    modifier = Modifier.fillMaxWidth().height(44.dp),
                ) { Text("Close") }
            }
            if (error.isNotBlank()) Text(error, color = scheme.error, style = MaterialTheme.typography.bodySmall)
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun AskBottomSheet(
    ask: HomeAsk,
    error: String,
    onAnswer: (accept: Boolean) -> Unit,
) {
    val scheme = MaterialTheme.colorScheme
    var answered by remember(ask.id) { mutableStateOf(false) }
    val sheetState = rememberModalBottomSheetState(
        skipPartiallyExpanded = true,
        confirmValueChange = { it != SheetValue.Hidden || answered },
    )
    val sender = cleanUntrustedText(ask.peer).ifBlank { "Someone" }
    val itemTitle = when {
        ask.kind != "file" -> "A message"
        ask.files > 1 -> countLabel(ask.files, "file")
        else -> cleanUntrustedText(ask.name).ifBlank { "File" }
    }
    val sizeText = formatByteSize(if (ask.bytes > 0L) ask.bytes else ask.size)

    ModalBottomSheet(
        onDismissRequest = {},
        sheetState = sheetState,
        containerColor = scheme.surface,
        shape = RoundedCornerShape(topStart = 16.dp, topEnd = 16.dp),
        properties = ModalBottomSheetProperties(shouldDismissOnBackPress = false),
    ) {
        Column(
            Modifier.fillMaxWidth().padding(start = 20.dp, end = 20.dp, bottom = 28.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(16.dp),
        ) {
            SheetHeader(title = sender, onClose = null)
            DeviceAvatar(name = sender, size = 64.dp)
            Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(itemTitle, style = MaterialTheme.typography.bodyLarge, fontWeight = FontWeight.Medium, textAlign = TextAlign.Center)
                Text(sizeText, style = MaterialTheme.typography.labelSmall, color = scheme.onSurfaceVariant)
            }
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                OutlinedButton(
                    enabled = !answered,
                    onClick = { answered = true; onAnswer(false) },
                    shape = RoundedCornerShape(8.dp),
                    border = BorderStroke(1.dp, scheme.outlineVariant),
                    modifier = Modifier.weight(1f).height(44.dp),
                ) { Text("Decline", color = scheme.onSurface) }
                Button(
                    enabled = !answered,
                    onClick = { answered = true; onAnswer(true) },
                    shape = RoundedCornerShape(8.dp),
                    modifier = Modifier.weight(1f).height(44.dp),
                ) { Text("Accept", fontWeight = FontWeight.Medium) }
            }
            if (error.isNotBlank()) Text(error, color = scheme.error, style = MaterialTheme.typography.bodySmall)
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun AddBottomSheet(
    listening: HomeListening,
    nearby: List<HomeNearby>,
    localNetworkDenied: Boolean,
    error: String,
    onDismiss: () -> Unit,
    onPairNearby: (HomeNearby) -> Unit,
    onPairCard: (String) -> Unit,
    onLoadCard: suspend () -> Pair<String, String>?,
    onTurnOnReceiving: () -> Unit,
    onOpenAppSettings: () -> Unit,
) {
    val scheme = MaterialTheme.colorScheme
    val ready = (listening.on || listening.fixed) && listening.reachable
    var scanning by remember { mutableStateOf(false) }
    var qrBitmap by remember { mutableStateOf<Bitmap?>(null) }

    LaunchedEffect(ready, scanning) {
        if (!ready || scanning) {
            qrBitmap = null
            return@LaunchedEffect
        }
        val result = onLoadCard()
        if (result != null && result.second.isNotEmpty()) {
            val bytes = runCatching { Base64.decode(result.second, Base64.DEFAULT) }.getOrNull()
            qrBitmap = bytes?.let { runCatching { BitmapFactory.decodeByteArray(it, 0, it.size) }.getOrNull() }
        }
    }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        containerColor = scheme.surface,
        shape = RoundedCornerShape(topStart = 16.dp, topEnd = 16.dp),
    ) {
        Column(
            Modifier.fillMaxWidth().padding(start = 20.dp, end = 20.dp, bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(16.dp),
        ) {
            SheetHeader(title = "Add a device", onClose = onDismiss)
            if (nearby.isNotEmpty() && !scanning) {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    for (item in nearby.take(6)) {
                        DeviceTile(
                            name = cleanUntrustedText(item.name),
                            icon = HomeIconKind.Plus,
                            note = "",
                            bad = false,
                            progress = null,
                            away = false,
                            highlighted = false,
                            onClick = { onPairNearby(item) },
                            modifier = Modifier.fillMaxWidth(),
                        )
                    }
                }
            }
            if (localNetworkDenied) {
                LocalNetworkDeniedCard(onOpenSettings = onOpenAppSettings)
            }
            if (scanning) {
                QrScannerPanel(
                    onDecoded = { raw -> scanning = false; onPairCard(raw.trim()) },
                    onError = { scanning = false },
                    onCancel = { scanning = false },
                    fallback = "Scan from the other device instead",
                )
            } else if (ready) {
                Column(
                    Modifier.fillMaxWidth(),
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    qrBitmap?.let { bmp ->
                        Surface(
                            shape = RoundedCornerShape(12.dp),
                            color = Color.White,
                            modifier = Modifier.size(208.dp),
                        ) {
                            Image(
                                bitmap = bmp.asImageBitmap(),
                                contentDescription = "Code to scan with the other device",
                                modifier = Modifier.fillMaxSize().padding(8.dp),
                            )
                        }
                    }
                    Text(
                        "Scan with MeDrop on the other device",
                        style = MaterialTheme.typography.bodyMedium,
                        color = scheme.onSurfaceVariant,
                        textAlign = TextAlign.Center,
                    )
                }
            } else if (listening.on) {
                Text(
                    "Connect to Wi-Fi first",
                    style = MaterialTheme.typography.bodyMedium,
                    color = scheme.onSurfaceVariant,
                    textAlign = TextAlign.Center,
                    modifier = Modifier.fillMaxWidth(),
                )
            } else {
                Column(
                    Modifier.fillMaxWidth(),
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    Text(
                        "Others can’t find this device",
                        style = MaterialTheme.typography.bodyMedium,
                        color = scheme.onSurfaceVariant,
                    )
                    Button(
                        onClick = onTurnOnReceiving,
                        shape = RoundedCornerShape(8.dp),
                        modifier = Modifier.fillMaxWidth().height(44.dp),
                    ) { Text("Turn on receiving", fontWeight = FontWeight.Medium) }
                }
            }
            OutlinedButton(
                onClick = { scanning = !scanning },
                shape = RoundedCornerShape(8.dp),
                border = BorderStroke(1.dp, scheme.outlineVariant),
                modifier = Modifier.fillMaxWidth().height(44.dp),
            ) { Text(if (scanning) "Show my code" else "Scan its code", color = scheme.onSurface) }
            if (error.isNotBlank()) Text(error, color = scheme.error, style = MaterialTheme.typography.bodySmall)
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun SettingsBottomSheet(
    listening: HomeListening,
    folder: String,
    notificationsEnabled: Boolean,
    bootStartEnabled: Boolean,
    bootError: String,
    appearance: String,
    error: String,
    onDismiss: () -> Unit,
    onSetReceiving: (Boolean) -> Unit,
    onToggleNotifications: (Boolean) -> Unit,
    onToggleBootStart: (Boolean) -> Unit,
    onSetAppearance: (String) -> Unit,
    onOpenAdvanced: () -> Unit,
) {
    val scheme = MaterialTheme.colorScheme
    var bootConfirm by remember { mutableStateOf(false) }
    var saveInfo by remember { mutableStateOf(false) }
    val folderLabel = folder.trimEnd('/').substringAfterLast('/').ifBlank { "App inbox" }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
        containerColor = scheme.surface,
        shape = RoundedCornerShape(topStart = 16.dp, topEnd = 16.dp),
    ) {
        Column(
            Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(start = 20.dp, end = 20.dp, bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            SheetHeader(title = "Settings", onClose = onDismiss)
            Spacer(Modifier.height(4.dp))
            SettingsSwitchRow(
                label = "Receiving",
                checked = listening.on || listening.fixed,
                enabled = !listening.fixed,
                onCheckedChange = onSetReceiving,
            )
            HorizontalDivider(color = scheme.outlineVariant)
            Row(
                Modifier.fillMaxWidth().heightIn(min = 48.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween,
            ) {
                Text("Save to", style = MaterialTheme.typography.bodyMedium)
                TextButton(onClick = { saveInfo = true }) {
                    Text(folderLabel, color = scheme.primary, maxLines = 1, overflow = TextOverflow.Ellipsis)
                }
            }
            HorizontalDivider(color = scheme.outlineVariant)
            SettingsSwitchRow(
                label = "Notifications",
                checked = notificationsEnabled,
                enabled = true,
                onCheckedChange = onToggleNotifications,
            )
            HorizontalDivider(color = scheme.outlineVariant)
            SettingsSwitchRow(
                label = "Start on boot",
                checked = bootStartEnabled,
                enabled = true,
                onCheckedChange = { want ->
                    if (want) bootConfirm = true else onToggleBootStart(false)
                },
            )
            if (bootError.isNotBlank()) {
                Text(bootError, style = MaterialTheme.typography.labelSmall, color = scheme.error)
            }
            HorizontalDivider(color = scheme.outlineVariant)
            Row(
                Modifier.fillMaxWidth().heightIn(min = 52.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween,
            ) {
                Text("Appearance", style = MaterialTheme.typography.bodyMedium)
                Row(
                    Modifier
                        .clip(RoundedCornerShape(10.dp))
                        .background(scheme.background)
                        .padding(3.dp),
                    horizontalArrangement = Arrangement.spacedBy(2.dp),
                ) {
                    for ((key, label) in listOf("system" to "System", "light" to "Light", "dark" to "Dark")) {
                        SegmentButton(
                            label = label,
                            selected = appearance == key,
                            onClick = { onSetAppearance(key) },
                            modifier = Modifier.widthIn(min = 60.dp),
                        )
                    }
                }
            }
            Spacer(Modifier.height(4.dp))
            TextButton(
                onClick = onOpenAdvanced,
                modifier = Modifier.fillMaxWidth().height(40.dp),
            ) {
                Text("Advanced", color = scheme.onSurfaceVariant)
            }
            if (error.isNotBlank()) Text(error, color = scheme.error, style = MaterialTheme.typography.bodySmall)
        }
    }

    if (bootConfirm) {
        AlertDialog(
            onDismissRequest = { bootConfirm = false },
            title = { Text("Start sharing at boot?") },
            text = { Text("Android may refuse to start a dataSync foreground service at boot (Android 15+), stop it after a time limit, or restrict it for battery. You can turn this off anytime.") },
            confirmButton = {
                TextButton(onClick = { bootConfirm = false; onToggleBootStart(true) }) { Text("Enable") }
            },
            dismissButton = {
                TextButton(onClick = { bootConfirm = false }) { Text("Cancel") }
            },
        )
    }
    if (saveInfo) {
        AlertDialog(
            onDismissRequest = { saveInfo = false },
            title = { Text("Save to") },
            text = { Text("Android saves verified files privately inside MeDrop first. Tap Save next to any received item to copy it to Downloads or another folder.") },
            confirmButton = {
                TextButton(onClick = { saveInfo = false }) { Text("OK") }
            },
            dismissButton = {
                TextButton(onClick = { saveInfo = false; onOpenAdvanced() }) { Text("Advanced") }
            },
        )
    }
}

@Composable
private fun SettingsSwitchRow(
    label: String,
    checked: Boolean,
    enabled: Boolean,
    onCheckedChange: (Boolean) -> Unit,
) {
    Row(
        Modifier
            .fillMaxWidth()
            .heightIn(min = 48.dp)
            .clip(RoundedCornerShape(8.dp))
            .toggleable(
                value = checked,
                enabled = enabled,
                role = Role.Switch,
                onValueChange = onCheckedChange,
            ),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.SpaceBetween,
    ) {
        Text(label, style = MaterialTheme.typography.bodyMedium)
        Switch(checked = checked, enabled = enabled, onCheckedChange = null)
    }
}

@Composable
private fun SheetHeader(title: String, onClose: (() -> Unit)?) {
    val scheme = MaterialTheme.colorScheme
    Row(
        Modifier.fillMaxWidth().heightIn(min = 32.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.SpaceBetween,
    ) {
        Text(
            title,
            style = MaterialTheme.typography.titleMedium,
            fontWeight = FontWeight.Medium,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier.weight(1f),
        )
        if (onClose != null) {
            IconButton(
                onClick = onClose,
                modifier = Modifier.size(36.dp).semantics { contentDescription = "Close" },
            ) {
                HomeIcon(HomeIconKind.Close, size = 18.dp, tint = scheme.onSurfaceVariant)
            }
        }
    }
}
