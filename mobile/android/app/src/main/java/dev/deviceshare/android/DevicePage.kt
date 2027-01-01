package dev.deviceshare.android

import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.foundation.relocation.bringIntoViewRequester
import androidx.compose.foundation.relocation.BringIntoViewRequester
import androidx.compose.foundation.layout.ime
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.animation.ExperimentalSharedTransitionApi
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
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
import androidx.compose.material3.Checkbox
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.layout.boundsInRoot
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import bindings.Session
import dev.deviceshare.android.desk.DeskRoomBackground
import dev.deviceshare.android.desk.DeviceWallGlow
import dev.deviceshare.android.desk.LocalAnimatedVisibilityScope
import dev.deviceshare.android.desk.LocalDeskPalette
import dev.deviceshare.android.desk.LocalSharedTransitionScope
import dev.deviceshare.android.desk.WallGlowCache
import dev.deviceshare.android.desk.clipBelowBottomEdge
import dev.deviceshare.android.desk.deskPressScale

internal data class PeerPermissions(
    val files: Boolean = true,
    val text: Boolean = true,
    val clipboard: Boolean = true,
) {
    fun summary(): String {
        val parts = mutableListOf<String>()
        if (files) parts.add("Files")
        if (text) parts.add("text")
        if (clipboard) parts.add("clipboard")
        return if (parts.isEmpty()) "Nothing" else parts.joinToString(", ")
    }
}

/**
 * Full-screen device page with Desk room lighting and shared-element arrival
 * from the home scene.
 */
@OptIn(ExperimentalSharedTransitionApi::class)
@Composable
internal fun DevicePage(
    person: HomePerson,
    session: Session?,
    sending: List<HomeSend>,
    sentRecently: Boolean,
    permissions: PeerPermissions,
    error: String,
    onBack: () -> Unit,
    onChangePicture: () -> Unit,
    onResetPicture: () -> Unit,
    onRename: (String) -> Unit,
    onPickFiles: () -> Unit,
    onPickPhotos: () -> Unit,
    onSendText: (String) -> Unit,
    onOpenClipboard: () -> Unit,
    onQueueAction: (id: String, action: String) -> Unit,
    onSetMine: (Boolean) -> Unit,
    onSavePermissions: (PeerPermissions) -> Unit,
    onRemove: () -> Unit,
    showTapSticker: Boolean = false,
    hasTapSticker: Boolean = false,
    onSetupTapSticker: () -> Unit = {},
) {
    val scheme = MaterialTheme.colorScheme
    val palette = LocalDeskPalette.current
    val context = LocalContext.current
    val sharedScope = LocalSharedTransitionScope.current
    val visibilityScope = LocalAnimatedVisibilityScope.current
    val alreadyDelivered = sentRecently &&
        sending.firstOrNull { it.fingerprint == person.fingerprint }?.let {
            it.state == "done" && it.error == "Already delivered"
        } == true
    val status = deviceStatus(person, sending, sentRecently).let {
        if (alreadyDelivered) it.copy(note = "Already delivered") else it
    }
    val jobs = sending.filter { it.fingerprint == person.fingerprint }
    val activeJobs = jobs.filter(::isActiveSend)
    val failedJobs = jobs.filter(::isStoppedSend)

    var picture by remember(person.fingerprint, person.picture) {
        mutableStateOf(DevicePictureStore.getCached(person.fingerprint, person.picture))
    }
    LaunchedEffect(session, person.fingerprint, person.picture) {
        if (person.picture.isNotEmpty() && picture == null) {
            picture = DevicePictureStore.load(context, session, person.fingerprint, person.picture)
        }
    }

    val glowColor = remember(person.fingerprint, person.picture, picture, palette.dark) {
        WallGlowCache.colorFor("${person.fingerprint}|${person.picture}|${palette.dark}", picture, palette.dark)
    }

    var renameOpen by remember(person.fingerprint) { mutableStateOf(false) }
    var textOpen by remember(person.fingerprint) { mutableStateOf(false) }
    var textValue by remember(person.fingerprint) { mutableStateOf("") }
    var whoseOpen by remember(person.fingerprint) { mutableStateOf(false) }
    var permsOpen by remember(person.fingerprint) { mutableStateOf(false) }
    var showCode by remember(person.fingerprint) { mutableStateOf(false) }
    var confirmRemove by remember(person.fingerprint) { mutableStateOf(false) }

    val frameSharedModifier = if (sharedScope != null && visibilityScope != null) {
        with(sharedScope) {
            Modifier.sharedElement(
                sharedContentState = rememberSharedContentState(key = "device-frame-${person.fingerprint}"),
                animatedVisibilityScope = visibilityScope,
            )
        }
    } else Modifier

    val glowSharedModifier = if (sharedScope != null && visibilityScope != null) {
        with(sharedScope) {
            Modifier.sharedBounds(
                sharedContentState = rememberSharedContentState(key = "device-glow-${person.fingerprint}"),
                animatedVisibilityScope = visibilityScope,
            )
        }
    } else Modifier

    var measuredDeskEdgeY by remember { mutableStateOf<Float?>(null) }
    var rootTopY by remember { mutableStateOf(0f) }

    Box(
        Modifier
            .fillMaxSize()
            .onGloballyPositioned { coords -> rootTopY = coords.boundsInRoot().top },
    ) {
        DeskRoomBackground(deskEdgeFraction = 0.42f, deskEdgeYPx = measuredDeskEdgeY)

        Box(
            Modifier
                .fillMaxSize()
                .safeDrawingPadding(),
            contentAlignment = Alignment.TopCenter,
        ) {
            Box(Modifier.widthIn(max = 720.dp).fillMaxSize()) {
                Column(
                    Modifier
                        .fillMaxSize()
                        .verticalScroll(rememberScrollState())
                        .padding(horizontal = 16.dp, vertical = 4.dp),
                    verticalArrangement = Arrangement.spacedBy(20.dp),
                ) {
                    Spacer(Modifier.height(52.dp))
                    // Hero device standing flush on the desk edge with glow ending at the edge.
                    Column(
                        Modifier.fillMaxWidth(),
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        val heroHeight = when (person.form) {
                            DeviceForm.Phone -> 200.dp
                            DeviceForm.Tablet -> 182.dp
                            else -> 140.dp
                        }
                        Box(
                            Modifier
                                .fillMaxWidth()
                                .height(220.dp)
                                .onGloballyPositioned { coords ->
                                    measuredDeskEdgeY = coords.boundsInRoot().bottom - rootTopY
                                },
                            contentAlignment = Alignment.BottomCenter,
                        ) {
                            Box(
                                Modifier
                                    .fillMaxSize()
                                    .clipBelowBottomEdge(),
                                contentAlignment = Alignment.BottomCenter,
                            ) {
                                DeviceWallGlow(
                                    glowColor = glowColor,
                                    intensity = if (person.presence == "away") palette.glowAlphaBase * 0.55f else palette.glowAlphaActive,
                                    modifier = Modifier
                                        .size(216.dp)
                                        .then(glowSharedModifier),
                                )
                            }
                            // Grounding contact shadow directly along the bottom seam of the base.
                            Box(
                                Modifier
                                    .width(
                                        heroHeight * person.form.widthRatio(),
                                    )
                                    .height(7.dp)
                                    .graphicsLayer {
                                        alpha = if (palette.dark) 0.52f else 0.24f
                                        translationY = 2.dp.toPx()
                                    }
                                    .background(
                                        Brush.radialGradient(listOf(Color.Black, Color.Transparent)),
                                        shape = CircleShape,
                                    ),
                            )
                            DeviceFrame(
                                name = person.displayLabel,
                                form = person.form,
                                picture = picture,
                                height = heroHeight,
                                large = true,
                                modifier = frameSharedModifier,
                            )
                        }
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            OutlinedButton(
                                onClick = onChangePicture,
                                shape = CircleShape,
                                border = BorderStroke(1.dp, palette.pillEdge),
                                colors = ButtonDefaults.outlinedButtonColors(
                                    containerColor = palette.pillBg,
                                    contentColor = palette.ink,
                                ),
                                contentPadding = PaddingValues(horizontal = 16.dp, vertical = 8.dp),
                                modifier = Modifier.heightIn(min = 48.dp),
                            ) {
                                Text("Change picture", fontWeight = FontWeight.Medium)
                            }
                            if (person.picture.isNotEmpty()) {
                                TextButton(onClick = onResetPicture, modifier = Modifier.heightIn(min = 48.dp)) {
                                    Text("Reset", color = palette.muted)
                                }
                            }
                        }
                    }

                    // Label + status + via
                    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                            modifier = Modifier
                                .heightIn(min = 48.dp)
                                .clip(RoundedCornerShape(8.dp))
                                .clickable(role = Role.Button) { renameOpen = true }
                                .padding(vertical = 2.dp),
                        ) {
                            Text(
                                person.displayLabel,
                                style = MaterialTheme.typography.headlineSmall,
                                fontWeight = FontWeight.Medium,
                                color = palette.ink,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f, fill = false),
                            )
                            HomeIcon(HomeIconKind.Edit, size = 16.dp, tint = palette.muted)
                        }
                        val via = viaLabel(person.via)
                        val noteLine = buildString {
                            append(status.note)
                            if (via.isNotEmpty() && person.presence == "ready") {
                                if (isNotEmpty()) append(" · ")
                                append(via)
                            }
                        }
                        if (noteLine.isNotEmpty()) {
                            Row(
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                            ) {
                                if (status.live && status.progress == null) {
                                    Box(Modifier.size(7.dp).clip(CircleShape).background(palette.live))
                                }
                                Text(
                                    noteLine,
                                    style = MaterialTheme.typography.bodyMedium,
                                    color = if (status.bad) palette.error else palette.muted,
                                )
                            }
                        }
                    }

                    // Send actions
                    if (textOpen) {
                        // Opens below the device: take the keyboard and bring Send into view.
                        val focus = remember { FocusRequester() }
                        val intoView = remember { BringIntoViewRequester() }
                        val keyboard = WindowInsets.ime.getBottom(LocalDensity.current)
                        LaunchedEffect(Unit) { focus.requestFocus() }
                        LaunchedEffect(keyboard) { intoView.bringIntoView() }
                        Surface(
                            shape = RoundedCornerShape(16.dp),
                            color = palette.cardSurface,
                            border = BorderStroke(1.dp, palette.hairline),
                            modifier = Modifier.fillMaxWidth().bringIntoViewRequester(intoView),
                        ) {
                            Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                                OutlinedTextField(
                                    value = textValue,
                                    onValueChange = { textValue = it.take(16_384) },
                                    label = { Text("Text") },
                                    minLines = 3,
                                    maxLines = 6,
                                    modifier = Modifier.fillMaxWidth().focusRequester(focus),
                                )
                                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                    OutlinedButton(
                                        onClick = { textOpen = false; textValue = "" },
                                        shape = RoundedCornerShape(12.dp),
                                        border = BorderStroke(1.dp, palette.hairline),
                                        modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                                    ) { Text("Cancel", color = palette.ink) }
                                    Button(
                                        enabled = textValue.isNotEmpty(),
                                        onClick = {
                                            onSendText(textValue)
                                            textValue = ""
                                            textOpen = false
                                        },
                                        shape = RoundedCornerShape(12.dp),
                                        colors = ButtonDefaults.buttonColors(
                                            containerColor = palette.ink,
                                            contentColor = if (palette.dark) Color(0xFF141413) else Color.White,
                                        ),
                                        modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                                    ) { Text("Send", fontWeight = FontWeight.Medium) }
                                }
                            }
                        }
                    } else {
                        val sendFilesInteraction = remember { MutableInteractionSource() }
                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            Button(
                                onClick = onPickFiles,
                                interactionSource = sendFilesInteraction,
                                shape = RoundedCornerShape(12.dp),
                                colors = ButtonDefaults.buttonColors(
                                    containerColor = palette.ink,
                                    contentColor = if (palette.dark) Color(0xFF141413) else Color.White,
                                ),
                                contentPadding = PaddingValues(horizontal = 12.dp),
                                modifier = Modifier
                                    .weight(1.2f)
                                    .heightIn(min = 48.dp)
                                    .deskPressScale(sendFilesInteraction),
                            ) {
                                HomeIcon(HomeIconKind.File, size = 16.dp, tint = if (palette.dark) Color(0xFF141413) else Color.White)
                                Spacer(Modifier.width(6.dp))
                                Text("Send files", maxLines = 1, fontWeight = FontWeight.Medium)
                            }
                            ActionChipButton("Photos", HomeIconKind.Photo, onPickPhotos, Modifier.weight(1f))
                        }
                        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            ActionChipButton("Text", HomeIconKind.Text, { textOpen = true }, Modifier.weight(1f))
                            ActionChipButton("Clipboard", HomeIconKind.Clipboard, onOpenClipboard, Modifier.weight(1f))
                        }
                    }

                    // Running and failed sends
                    if (activeJobs.isNotEmpty() || failedJobs.isNotEmpty()) {
                        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                            Text("Sending", style = MaterialTheme.typography.labelMedium, color = palette.muted)
                            Surface(
                                shape = RoundedCornerShape(16.dp),
                                color = palette.cardSurface,
                                border = BorderStroke(1.dp, palette.hairline),
                                modifier = Modifier.fillMaxWidth(),
                            ) {
                                Column {
                                    val all = activeJobs + failedJobs
                                    all.forEachIndexed { index, job ->
                                        val label = when {
                                            job.kind != "file" -> "Text"
                                            job.files > 1 -> countLabel(job.files, "file")
                                            else -> cleanUntrustedText(job.name).ifBlank { "File" }
                                        }
                                        val isStopped = isStoppedSend(job)
                                        val sub = when {
                                            isStopped -> sendProblemText(job)
                                            job.state == "paused" -> "Paused"
                                            job.state == "asking" -> "Waiting for a yes"
                                            job.etaSeconds != null -> formatEta(job.etaSeconds)
                                            job.bytes > 0L && job.sent > 0L -> "${((job.sent.toFloat() / job.bytes.toFloat()) * 100).toInt().coerceAtMost(99)}%"
                                            else -> "Waiting"
                                        }
                                        Row(
                                            Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 10.dp),
                                            verticalAlignment = Alignment.CenterVertically,
                                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                                        ) {
                                            Column(Modifier.weight(1f)) {
                                                Text(
                                                    label,
                                                    style = MaterialTheme.typography.bodyMedium,
                                                    fontWeight = FontWeight.Medium,
                                                    color = palette.ink,
                                                    maxLines = 1,
                                                    overflow = TextOverflow.Ellipsis,
                                                )
                                                Text(
                                                    sub,
                                                    style = MaterialTheme.typography.labelSmall,
                                                    color = if (isStopped) palette.error else palette.muted,
                                                )
                                            }
                                            if (isStopped) {
                                                TextButton(onClick = { onQueueAction(job.id, "discard") }) { Text("Clear", color = palette.muted) }
                                                TextButton(onClick = { onQueueAction(job.id, "retry") }) { Text("Try again", color = palette.ink) }
                                            } else {
                                                if (job.state == "paused") {
                                                    TextButton(onClick = { onQueueAction(job.id, "resume") }) { Text("Resume", color = palette.ink) }
                                                } else {
                                                    TextButton(onClick = { onQueueAction(job.id, "pause") }) { Text("Pause", color = palette.muted) }
                                                }
                                                TextButton(onClick = { onQueueAction(job.id, "cancel") }) { Text("Cancel", color = palette.error) }
                                            }
                                        }
                                        if (index < all.lastIndex) HorizontalDivider(color = palette.hairline)
                                    }
                                }
                            }
                        }
                    }

                    // This device rows
                    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        Text("This device", style = MaterialTheme.typography.labelMedium, color = palette.muted)
                        Surface(
                            shape = RoundedCornerShape(16.dp),
                            color = palette.cardSurface,
                            border = BorderStroke(1.dp, palette.hairline),
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Column {
                                ValueRow("Whose is it", if (person.mine) "Mine" else "Someone else’s") { whoseOpen = true }
                                HorizontalDivider(color = palette.hairline, modifier = Modifier.padding(horizontal = 16.dp))
                                ValueRow("It can send", permissions.summary()) { permsOpen = true }
                                HorizontalDivider(color = palette.hairline, modifier = Modifier.padding(horizontal = 16.dp))
                                ValueRow("Security code", if (showCode) "Hide" else "Show") { showCode = !showCode }
                                if (showCode) {
                                    Text(
                                        person.fingerprint.chunked(4).joinToString(" "),
                                        fontFamily = FontFamily.Monospace,
                                        style = MaterialTheme.typography.labelSmall,
                                        color = palette.muted,
                                        modifier = Modifier.padding(start = 16.dp, end = 16.dp, bottom = 12.dp),
                                    )
                                }
                                if (showTapSticker) {
                                    HorizontalDivider(color = palette.hairline, modifier = Modifier.padding(horizontal = 16.dp))
                                    ValueRow(
                                        "Set up a tap sticker",
                                        if (hasTapSticker) "Replace" else "",
                                        onClick = onSetupTapSticker,
                                    )
                                }
                            }
                        }
                    }

                    TextButton(
                        onClick = { confirmRemove = true },
                        modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                    ) {
                        Text("Remove ${person.displayLabel}", color = palette.error, fontWeight = FontWeight.Medium)
                    }

                    if (error.isNotBlank()) {
                        Text(error, color = palette.error, style = MaterialTheme.typography.bodySmall)
                    }
                    Spacer(Modifier.height(16.dp))
                }

                // Back button floats above the scrollable wall so the glow is never cut below it.
                Row(
                    Modifier
                        .align(Alignment.TopStart)
                        .fillMaxWidth()
                        .heightIn(min = 56.dp)
                        .padding(horizontal = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    IconButton(
                        onClick = onBack,
                        modifier = Modifier.semantics { contentDescription = "Back" },
                    ) {
                        HomeIcon(HomeIconKind.Back, size = 20.dp, tint = palette.ink)
                    }
                }
            }
        }
    }

    if (renameOpen) {
        RenameDialog(
            title = "Device name",
            initial = person.displayLabel,
            onDismiss = { renameOpen = false },
            onSave = { next -> renameOpen = false; onRename(next) },
        )
    }
    if (whoseOpen) {
        AlertDialog(
            onDismissRequest = { whoseOpen = false },
            title = { Text("Whose is it") },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    ChoiceRow("Mine", "Saves without asking", person.mine) {
                        whoseOpen = false
                        onSetMine(true)
                    }
                    ChoiceRow("Someone else’s", "Asks before saving", !person.mine) {
                        whoseOpen = false
                        onSetMine(false)
                    }
                }
            },
            confirmButton = { TextButton(onClick = { whoseOpen = false }) { Text("Close") } },
        )
    }
    if (permsOpen) {
        var f by remember(permsOpen) { mutableStateOf(permissions.files) }
        var t by remember(permsOpen) { mutableStateOf(permissions.text) }
        var c by remember(permsOpen) { mutableStateOf(permissions.clipboard) }
        AlertDialog(
            onDismissRequest = { permsOpen = false },
            title = { Text("It can send") },
            text = {
                Column {
                    CheckRow("Files", f) { f = it }
                    CheckRow("Text", t) { t = it }
                    CheckRow("Clipboard", c) { c = it }
                }
            },
            confirmButton = {
                TextButton(onClick = {
                    permsOpen = false
                    onSavePermissions(PeerPermissions(f, t, c))
                }) { Text("Save") }
            },
            dismissButton = { TextButton(onClick = { permsOpen = false }) { Text("Cancel") } },
        )
    }
    if (confirmRemove) {
        AlertDialog(
            onDismissRequest = { confirmRemove = false },
            title = { Text("Remove ${person.displayLabel}?") },
            text = { Text("It won’t be able to send files until you add it again.") },
            confirmButton = {
                TextButton(onClick = { confirmRemove = false; onRemove() }) {
                    Text("Remove", color = scheme.error)
                }
            },
            dismissButton = { TextButton(onClick = { confirmRemove = false }) { Text("Cancel") } },
        )
    }
}

@Composable
private fun ActionChipButton(label: String, icon: HomeIconKind, onClick: () -> Unit, modifier: Modifier = Modifier) {
    val palette = LocalDeskPalette.current
    val interaction = remember { MutableInteractionSource() }
    OutlinedButton(
        onClick = onClick,
        interactionSource = interaction,
        shape = RoundedCornerShape(12.dp),
        border = BorderStroke(1.dp, palette.pillEdge),
        colors = ButtonDefaults.outlinedButtonColors(
            containerColor = palette.pillBg,
            contentColor = palette.ink,
        ),
        contentPadding = PaddingValues(horizontal = 12.dp),
        modifier = modifier
            .heightIn(min = 48.dp)
            .deskPressScale(interaction),
    ) {
        HomeIcon(icon, size = 16.dp, tint = palette.ink)
        Spacer(Modifier.width(6.dp))
        Text(label, maxLines = 1, fontWeight = FontWeight.Medium)
    }
}

@Composable
internal fun ValueRow(label: String, value: String, onClick: () -> Unit) {
    val palette = LocalDeskPalette.current
    Row(
        Modifier
            .fillMaxWidth()
            .heightIn(min = 52.dp)
            .clickable(role = Role.Button, onClick = onClick)
            .padding(horizontal = 16.dp, vertical = 12.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.SpaceBetween,
    ) {
        Text(label, style = MaterialTheme.typography.bodyMedium, color = palette.ink)
        Spacer(Modifier.width(12.dp))
        Text(
            value,
            style = MaterialTheme.typography.bodyMedium,
            color = palette.muted,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
    }
}

@Composable
private fun ChoiceRow(title: String, detail: String, selected: Boolean, onClick: () -> Unit) {
    val palette = LocalDeskPalette.current
    Surface(
        shape = RoundedCornerShape(12.dp),
        color = if (selected) palette.well else palette.cardSurface,
        border = BorderStroke(1.dp, if (selected) palette.ink else palette.hairline),
        modifier = Modifier.fillMaxWidth().clip(RoundedCornerShape(12.dp)).clickable(onClick = onClick),
    ) {
        Column(Modifier.padding(12.dp)) {
            Text(title, style = MaterialTheme.typography.bodyMedium, fontWeight = FontWeight.Medium, color = palette.ink)
            Text(detail, style = MaterialTheme.typography.labelSmall, color = palette.muted)
        }
    }
}

@Composable
private fun CheckRow(label: String, checked: Boolean, onCheckedChange: (Boolean) -> Unit) {
    Row(
        Modifier.fillMaxWidth().clickable { onCheckedChange(!checked) }.padding(vertical = 4.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Checkbox(checked = checked, onCheckedChange = onCheckedChange)
        Text(label, style = MaterialTheme.typography.bodyMedium)
    }
}
