package dev.deviceshare.android

import android.graphics.Bitmap
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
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
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.Surface
import androidx.compose.material3.SwipeToDismissBox
import androidx.compose.material3.SwipeToDismissBoxValue
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberSwipeToDismissBoxState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import bindings.Session

internal data class HomeScreenCallbacks(
    val onStartEngine: () -> Unit,
    val onSetReceiving: (Boolean) -> Unit,
    val onRenameSelf: (String) -> Unit,
    val onOpenAdd: () -> Unit,
    val onOpenSettings: () -> Unit,
    val onOpenPerson: (HomePerson) -> Unit,
    val onPairNearby: (HomeNearby) -> Unit,
    val onSendHeld: (HomePerson) -> Unit,
    val onClearHeld: () -> Unit,
    val onOpenReceived: (HomeReceived) -> Unit,
    val onCopyReceived: (HomeReceived) -> Unit,
    val onRetrySave: (HomeReceived) -> Unit,
    val onHideReceived: (List<HomeReceived>) -> Unit,
    val onClearReceived: (List<HomeReceived>) -> Unit,
    val onOpenAppSettings: () -> Unit,
    val onOpenNfcSettings: () -> Unit = {},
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
    highlightedPin: String?,
    sentRecently: Map<String, Long>,
    nearbyMerged: List<HomeNearby>,
    receivedItems: List<HomeReceived>,
    localNetworkDenied: Boolean,
    nfcDisabled: Boolean = false,
    copiedKey: String?,
    snackbarHostState: SnackbarHostState,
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
            detail = "Devices nearby will see “${cleanUntrustedText(home.self.name)}”. Only devices you add can send.",
            primaryLabel = "Turn on",
            onPrimary = { callbacks.onSetReceiving(true) },
            quietLabel = "Not now",
            onQuiet = { callbacks.onSetReceiving(false) },
            error = error,
        )
        return
    }

    var renameOpen by remember { mutableStateOf(false) }
    val mine = home.people.filter { it.mine }
    val others = home.people.filter { !it.mine }
    val receivedGroups = groupReceivedTransfers(receivedItems)
    val canTurnOnReceiving = !home.listening.on && !home.listening.fixed

    Scaffold(
        modifier = Modifier.fillMaxSize().background(scheme.background).safeDrawingPadding(),
        containerColor = scheme.background,
        snackbarHost = { SnackbarHost(snackbarHostState) },
    ) { innerPadding ->
        Column(
            Modifier.fillMaxSize().padding(innerPadding),
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            Column(Modifier.widthIn(max = 960.dp).fillMaxSize()) {
            // Top bar: mark, device name (tap to rename), Add, Settings
            Row(
                Modifier
                    .fillMaxWidth()
                    .heightIn(min = 60.dp)
                    .padding(start = 16.dp, end = 8.dp, top = 4.dp, bottom = 4.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Image(
                    painter = brandMarkPainter(),
                    contentDescription = null,
                    modifier = Modifier.size(28.dp),
                )
                Column(
                    Modifier
                        .weight(1f)
                        .heightIn(min = 44.dp)
                        .clip(RoundedCornerShape(8.dp))
                        .padding(horizontal = 4.dp),
                    verticalArrangement = Arrangement.Center,
                ) {
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                        modifier = Modifier
                            .clip(RoundedCornerShape(8.dp))
                            .clickable(role = Role.Button) { renameOpen = true }
                            .padding(vertical = 2.dp, horizontal = 2.dp),
                    ) {
                        Text(
                            text = cleanUntrustedText(home.self.name).ifBlank { brandAppName() },
                            style = MaterialTheme.typography.titleMedium,
                            fontWeight = FontWeight.Medium,
                            color = scheme.onBackground,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f, fill = false),
                        )
                        HomeIcon(HomeIconKind.Edit, size = 14.dp, tint = scheme.onSurfaceVariant)
                    }
                    when {
                        canTurnOnReceiving -> {
                            Text(
                                text = "Receiving is off",
                                color = scheme.onBackground,
                                style = MaterialTheme.typography.labelMedium,
                                textDecoration = TextDecoration.Underline,
                                modifier = Modifier
                                    .clip(RoundedCornerShape(6.dp))
                                    .clickable(role = Role.Button) { callbacks.onSetReceiving(true) }
                                    .padding(horizontal = 2.dp, vertical = 2.dp),
                            )
                        }
                        home.listening.on && !home.listening.reachable && !home.listening.fixed -> {
                            Text(
                                text = "No network",
                                color = scheme.onSurfaceVariant,
                                style = MaterialTheme.typography.labelMedium,
                                modifier = Modifier.padding(horizontal = 2.dp),
                            )
                        }
                    }
                }
                OutlinedButton(
                    onClick = callbacks.onOpenAdd,
                    contentPadding = PaddingValues(horizontal = 12.dp, vertical = 0.dp),
                    shape = RoundedCornerShape(10.dp),
                    border = BorderStroke(1.dp, scheme.outlineVariant),
                    colors = ButtonDefaults.outlinedButtonColors(
                        containerColor = scheme.surface,
                        contentColor = scheme.onSurface,
                    ),
                    modifier = Modifier.height(36.dp),
                ) {
                    HomeIcon(HomeIconKind.Plus, size = 15.dp, tint = scheme.onSurface)
                    Spacer(Modifier.width(6.dp))
                    Text("Add", style = MaterialTheme.typography.labelLarge, fontWeight = FontWeight.Medium)
                }
                Surface(
                    shape = RoundedCornerShape(10.dp),
                    color = scheme.surface,
                    border = BorderStroke(1.dp, scheme.outlineVariant),
                    modifier = Modifier.size(36.dp),
                ) {
                    IconButton(
                        onClick = callbacks.onOpenSettings,
                        modifier = Modifier.fillMaxSize().semantics { contentDescription = "Settings" },
                    ) {
                        HomeIcon(HomeIconKind.Settings, size = 18.dp, tint = scheme.onSurfaceVariant)
                    }
                }
            }

            Column(
                Modifier
                    .weight(1f)
                    .fillMaxWidth()
                    .verticalScroll(rememberScrollState())
                    .padding(horizontal = 16.dp, vertical = 12.dp),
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
                if (nfcDisabled) {
                    Text(
                        text = "NFC is off. Turn on",
                        style = MaterialTheme.typography.bodySmall,
                        color = scheme.onSurfaceVariant,
                        textDecoration = TextDecoration.Underline,
                        modifier = Modifier
                            .clip(RoundedCornerShape(6.dp))
                            .clickable(role = Role.Button, onClick = callbacks.onOpenNfcSettings)
                            .padding(horizontal = 2.dp, vertical = 2.dp),
                    )
                }
                if (mine.isNotEmpty()) {
                    DeviceCardGrid(
                        title = "My devices",
                        people = mine,
                        session = session,
                        sending = home.sending,
                        sentRecently = sentRecently,
                        highlightedPin = highlightedPin,
                        onTap = { person ->
                            if (heldCount > 0) callbacks.onSendHeld(person)
                            else callbacks.onOpenPerson(person)
                        },
                    )
                }
                if (others.isNotEmpty()) {
                    DeviceCardGrid(
                        title = "People",
                        people = others,
                        session = session,
                        sending = home.sending,
                        sentRecently = sentRecently,
                        highlightedPin = highlightedPin,
                        onTap = { person ->
                            if (heldCount > 0) callbacks.onSendHeld(person)
                            else callbacks.onOpenPerson(person)
                        },
                    )
                }
                if (nearbyMerged.isNotEmpty() || home.tailnet.isNotEmpty()) {
                    Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
                        Text(
                            if (home.tailnet.isNotEmpty()) "Nearby and on Tailscale" else "Nearby",
                            style = MaterialTheme.typography.labelMedium,
                            color = scheme.onSurfaceVariant,
                        )
                        FlowRow(
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                            verticalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            for (item in nearbyMerged) {
                                NearbyChip(item = item, onClick = { callbacks.onPairNearby(item) })
                            }
                            for (tail in home.tailnet) {
                                TailnetChip(tail)
                            }
                        }
                    }
                }
                if (home.people.isEmpty() && nearbyMerged.isEmpty() && home.tailnet.isEmpty()) {
                    NobodyEmptyState()
                }
                if (error.isNotBlank()) {
                    Text(error, color = scheme.error, style = MaterialTheme.typography.bodySmall)
                }
                if (receivedGroups.isNotEmpty()) {
                    ReceivedSection(
                        groups = receivedGroups,
                        copiedKey = copiedKey,
                        onOpen = callbacks.onOpenReceived,
                        onCopy = callbacks.onCopyReceived,
                        onRetrySave = callbacks.onRetrySave,
                        onHide = callbacks.onHideReceived,
                        onClearAll = { callbacks.onClearReceived(receivedItems) },
                    )
                }
                Spacer(Modifier.height(12.dp))
            }
            }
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
internal fun HomeBlankView(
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
                painter = brandMarkPainter(),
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
                        shape = RoundedCornerShape(10.dp),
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
        shape = RoundedCornerShape(16.dp),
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
                Text(
                    title,
                    style = MaterialTheme.typography.bodyMedium,
                    fontWeight = FontWeight.Medium,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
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
internal fun LocalNetworkDeniedCard(onOpenSettings: () -> Unit) {
    val scheme = MaterialTheme.colorScheme
    Surface(
        shape = RoundedCornerShape(16.dp),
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
private fun DeviceCardGrid(
    title: String,
    people: List<HomePerson>,
    session: Session?,
    sending: List<HomeSend>,
    sentRecently: Map<String, Long>,
    highlightedPin: String?,
    onTap: (HomePerson) -> Unit,
) {
    val scheme = MaterialTheme.colorScheme
    Column(verticalArrangement = Arrangement.spacedBy(10.dp)) {
        Text(
            title,
            style = MaterialTheme.typography.labelMedium,
            color = scheme.onSurfaceVariant,
        )
        androidx.compose.foundation.layout.BoxWithConstraints(Modifier.fillMaxWidth()) {
            val cols = when {
                people.size == 1 -> 1
                maxWidth >= 900.dp -> 4
                maxWidth >= 600.dp -> 3
                else -> 2
            }
            Column(verticalArrangement = Arrangement.spacedBy(12.dp)) {
                for (row in people.chunked(cols)) {
                    Row(
                        Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        for (person in row) {
                            val status = deviceStatus(person, sending, person.fingerprint in sentRecently)
                            DeviceCard(
                                person = person,
                                session = session,
                                status = status,
                                wide = cols == 1,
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
private fun DeviceCard(
    person: HomePerson,
    session: Session?,
    status: DeviceStatus,
    wide: Boolean,
    highlighted: Boolean,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val scheme = MaterialTheme.colorScheme
    val liveColor = LocalLiveColor.current
    val context = androidx.compose.ui.platform.LocalContext.current
    var picture by remember(person.fingerprint, person.picture) {
        mutableStateOf(DevicePictureStore.getCached(person.fingerprint, person.picture))
    }
    LaunchedEffect(session, person.fingerprint, person.picture) {
        if (person.picture.isNotEmpty() && picture == null) {
            picture = DevicePictureStore.load(context, session, person.fingerprint, person.picture)
        }
    }

    val shape = RoundedCornerShape(16.dp)
    val animatedProgress by animateFloatAsState(
        targetValue = (status.progress ?: 0f).coerceIn(0f, 1f),
        animationSpec = tween(durationMillis = 250),
        label = "send-bar",
    )

    Surface(
        modifier = modifier
            .height(if (wide) 188.dp else 172.dp)
            .clip(shape)
            .clickable(role = Role.Button, onClick = onClick),
        shape = shape,
        color = scheme.surface,
        border = BorderStroke(
            width = if (highlighted) 1.5.dp else 1.dp,
            color = if (highlighted) scheme.primary else scheme.outlineVariant,
        ),
    ) {
        Box(Modifier.fillMaxSize()) {
            Column(
                Modifier
                    .fillMaxSize()
                    .padding(horizontal = 12.dp, vertical = 14.dp)
                    .alpha(if (person.presence == "away" && status.progress == null) 0.72f else 1f),
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.SpaceBetween,
            ) {
                Box(
                    Modifier.weight(1f).fillMaxWidth(),
                    contentAlignment = Alignment.Center,
                ) {
                    DeviceFrame(
                        name = person.displayLabel,
                        form = person.form,
                        picture = picture,
                        height = if (wide) 108.dp else 94.dp,
                    )
                }
                Column(
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(2.dp),
                    modifier = Modifier.padding(top = 8.dp),
                ) {
                    Text(
                        text = person.displayLabel,
                        style = MaterialTheme.typography.bodyMedium,
                        fontWeight = FontWeight.Medium,
                        color = scheme.onSurface,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                    if (status.note.isNotEmpty()) {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(5.dp),
                        ) {
                            if (status.live && status.progress == null) {
                                Box(
                                    Modifier
                                        .size(6.dp)
                                        .clip(CircleShape)
                                        .background(liveColor),
                                )
                            }
                            Text(
                                text = status.note,
                                style = MaterialTheme.typography.labelSmall,
                                color = if (status.bad) scheme.error else scheme.onSurfaceVariant,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                }
            }
            if (status.progress != null && status.progress < 1f) {
                val trackColor = scheme.outlineVariant
                val barColor = if (status.live) liveColor else scheme.onSurfaceVariant
                Box(
                    Modifier
                        .align(Alignment.BottomStart)
                        .fillMaxWidth()
                        .height(3.dp)
                        .background(trackColor),
                ) {
                    Box(
                        Modifier
                            .fillMaxWidth(animatedProgress.coerceAtLeast(0.03f))
                            .height(3.dp)
                            .background(barColor),
                    )
                }
            }
        }
    }
}

@Composable
private fun NearbyChip(item: HomeNearby, onClick: () -> Unit) {
    val scheme = MaterialTheme.colorScheme
    val shape = RoundedCornerShape(10.dp)
    Surface(
        modifier = Modifier
            .heightIn(min = 40.dp)
            .clip(shape)
            .clickable(role = Role.Button, onClick = onClick),
        shape = shape,
        color = scheme.surface,
        border = BorderStroke(1.dp, scheme.outlineVariant),
    ) {
        Row(
            Modifier.padding(horizontal = 12.dp, vertical = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            HomeIcon(HomeIconKind.Plus, size = 14.dp, tint = scheme.onSurface)
            Text(
                cleanUntrustedText(item.name).ifBlank { "Nearby device" },
                style = MaterialTheme.typography.bodyMedium,
                fontWeight = FontWeight.Medium,
                color = scheme.onSurface,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
    }
}

@Composable
private fun TailnetChip(item: HomeTailnet) {
    val scheme = MaterialTheme.colorScheme
    val shape = RoundedCornerShape(10.dp)
    Surface(
        modifier = Modifier.heightIn(min = 40.dp).alpha(0.6f),
        shape = shape,
        color = Color.Transparent,
        border = BorderStroke(1.dp, scheme.outlineVariant),
    ) {
        Row(
            Modifier.padding(horizontal = 12.dp, vertical = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(
                "${cleanUntrustedText(item.name)} · needs MeDrop",
                style = MaterialTheme.typography.bodyMedium,
                color = scheme.onSurfaceVariant,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
    }
}

@Composable
private fun NobodyEmptyState() {
    val scheme = MaterialTheme.colorScheme
    val lineColor = scheme.outlineVariant
    val context = androidx.compose.ui.platform.LocalContext.current
    Column(
        Modifier.fillMaxWidth().padding(vertical = 20.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Box(Modifier.size(200.dp), contentAlignment = Alignment.Center) {
            Canvas(Modifier.size(200.dp).clearAndSetSemantics {}) {
                val s = Stroke(width = 1.dp.toPx())
                drawCircle(lineColor, 40.dp.toPx(), style = s)
                drawCircle(lineColor, 68.dp.toPx(), style = s)
                drawCircle(lineColor, 96.dp.toPx(), style = s)
            }
            Image(
                painter = brandMarkPainter(),
                contentDescription = null,
                modifier = Modifier.size(40.dp),
            )
        }
        Text(
            "Open MeDrop on your other device",
            style = MaterialTheme.typography.bodyMedium,
            color = scheme.onSurfaceVariant,
        )
        Text(
            "moneytosms.github.io/MeDrop",
            style = MaterialTheme.typography.labelLarge,
            fontWeight = FontWeight.Medium,
            color = scheme.onSurface,
            modifier = Modifier
                .clip(RoundedCornerShape(8.dp))
                .clickable(role = Role.Button) {
                    val share = android.content.Intent(android.content.Intent.ACTION_SEND).apply {
                        type = "text/plain"
                        putExtra(android.content.Intent.EXTRA_TEXT, "https://moneytosms.github.io/MeDrop")
                    }
                    runCatching { context.startActivity(android.content.Intent.createChooser(share, "Share MeDrop")) }
                }
                .padding(horizontal = 12.dp, vertical = 6.dp),
        )
    }
}

@Composable
private fun ReceivedSection(
    groups: List<ReceivedGroup>,
    copiedKey: String?,
    onOpen: (HomeReceived) -> Unit,
    onCopy: (HomeReceived) -> Unit,
    onRetrySave: (HomeReceived) -> Unit,
    onHide: (List<HomeReceived>) -> Unit,
    onClearAll: () -> Unit,
) {
    val scheme = MaterialTheme.colorScheme
    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Row(
            Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            Text(
                "Received",
                style = MaterialTheme.typography.labelMedium,
                color = scheme.onSurfaceVariant,
            )
            TextButton(
                onClick = onClearAll,
                contentPadding = PaddingValues(horizontal = 8.dp, vertical = 0.dp),
                modifier = Modifier.height(32.dp),
            ) {
                Text("Clear", style = MaterialTheme.typography.labelLarge, fontWeight = FontWeight.Medium, color = scheme.onSurface)
            }
        }
        for (group in groups) {
            androidx.compose.runtime.key(group.key) {
                ReceivedRow(
                    group = group,
                    copied = copiedKey == group.items.first().rowKey,
                    onOpen = { onOpen(group.items.first()) },
                    onCopy = { onCopy(group.items.first()) },
                    onRetrySave = { onRetrySave(group.items.first()) },
                    onHide = { onHide(group.items) },
                )
            }
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalFoundationApi::class)
@Composable
private fun ReceivedRow(
    group: ReceivedGroup,
    copied: Boolean,
    onOpen: () -> Unit,
    onCopy: () -> Unit,
    onRetrySave: () -> Unit,
    onHide: () -> Unit,
) {
    val item = group.items.first()
    val isText = item.kind != "file"
    val scheme = MaterialTheme.colorScheme
    val well = LocalWellColor.current
    val context = androidx.compose.ui.platform.LocalContext.current
    var thumb by remember(item.rowKey, item.savedUri) { mutableStateOf<Bitmap?>(null) }
    var firstLine by remember(item.rowKey) { mutableStateOf("") }
    var menuHide by remember(group.key) { mutableStateOf(false) }

    LaunchedEffect(item.rowKey, item.savedUri) {
        if (!isText && isMediaFilename(item.name)) {
            thumb = ReceivedFilesStore.loadThumbnail(context, item)
        }
        if (isText) firstLine = ReceivedFilesStore.loadFirstLine(context, item)
    }

    val dismissState = rememberSwipeToDismissBoxState(
        confirmValueChange = { value ->
            if (value == SwipeToDismissBoxValue.EndToStart || value == SwipeToDismissBoxValue.StartToEnd) {
                onHide()
                true
            } else {
                false
            }
        },
    )

    val title = firstLine.ifEmpty { receivedTitle(item) }
    val extra = if (group.items.size > 1) "+${group.items.size - 1} · " else ""
    val whenLabel = formatRelativeTime(item.received)
    val subtitle = when {
        item.saveError.isNotEmpty() -> item.saveError
        copied -> "Copied"
        else -> buildString {
            append(extra)
            append(cleanUntrustedText(item.sender))
            if (whenLabel.isNotEmpty()) append(", $whenLabel")
        }
    }

    SwipeToDismissBox(
        state = dismissState,
        backgroundContent = {
            Box(
                Modifier
                    .fillMaxSize()
                    .clip(RoundedCornerShape(12.dp))
                    .background(well)
                    .padding(horizontal = 20.dp),
                contentAlignment = Alignment.CenterEnd,
            ) {
                Text("Hide", style = MaterialTheme.typography.labelMedium, color = scheme.onSurfaceVariant)
            }
        },
    ) {
        Row(
            Modifier
                .fillMaxWidth()
                .clip(RoundedCornerShape(12.dp))
                .background(scheme.background)
                .combinedClickable(
                    role = Role.Button,
                    onClick = { if (isText) onCopy() else onOpen() },
                    onLongClick = { menuHide = true },
                )
                .padding(vertical = 8.dp, horizontal = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Box(
                Modifier
                    .size(40.dp)
                    .clip(RoundedCornerShape(10.dp))
                    .background(well),
                contentAlignment = Alignment.Center,
            ) {
                when {
                    thumb != null -> Image(
                        bitmap = thumb!!.asImageBitmap(),
                        contentDescription = null,
                        contentScale = ContentScale.Crop,
                        modifier = Modifier.fillMaxSize(),
                    )
                    item.kind == "url" -> HomeIcon(HomeIconKind.Link, size = 18.dp, tint = scheme.onSurfaceVariant)
                    item.kind == "file" -> HomeIcon(HomeIconKind.File, size = 18.dp, tint = scheme.onSurfaceVariant)
                    else -> Text("T", style = MaterialTheme.typography.titleMedium, color = scheme.onSurfaceVariant)
                }
            }
            Column(Modifier.weight(1f)) {
                Text(
                    title,
                    style = MaterialTheme.typography.bodyMedium,
                    fontWeight = FontWeight.Medium,
                    color = scheme.onSurface,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                Text(
                    subtitle,
                    style = MaterialTheme.typography.labelSmall,
                    color = if (item.saveError.isNotEmpty()) scheme.error else scheme.onSurfaceVariant,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            if (item.saveError.isNotEmpty()) {
                TextButton(
                    onClick = onRetrySave,
                    contentPadding = PaddingValues(horizontal = 8.dp),
                ) {
                    Text("Try again", color = scheme.primary)
                }
            }
        }
    }

    if (menuHide) {
        AlertDialog(
            onDismissRequest = { menuHide = false },
            title = { Text(title, maxLines = 1, overflow = TextOverflow.Ellipsis) },
            text = { Text("Hide this row? The saved file stays.") },
            confirmButton = {
                TextButton(onClick = { menuHide = false; onHide() }) { Text("Hide") }
            },
            dismissButton = {
                TextButton(onClick = { menuHide = false }) { Text("Cancel") }
            },
        )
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
