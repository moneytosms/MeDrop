package dev.deviceshare.android

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.Image
import androidx.compose.foundation.clickable
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.layout.LayoutCoordinates
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import kotlin.math.roundToInt

private val Blue = Color(0xFF1D60AE)
private val Screen = Color(0xFFF6F8FB)
private val Ink = Color(0xFF172536)
private val MutedInk = Color(0xFF4D5E71)

@Composable
internal fun DeviceShareTheme(content: @Composable () -> Unit) {
    val colors = if (isSystemInDarkTheme()) darkColorScheme(
        primary = Color(0xFFA9CAFF), onPrimary = Color(0xFF10345E),
        primaryContainer = Color(0xFF203A5C), onPrimaryContainer = Color(0xFFDDEAFF),
        background = Color(0xFF101820), onBackground = Color(0xFFE7EEF7),
        surface = Color(0xFF17212D), onSurface = Color(0xFFE7EEF7),
        surfaceVariant = Color(0xFF25313F), onSurfaceVariant = Color(0xFFBCCBDC),
        outline = Color(0xFF8193A8), outlineVariant = Color(0xFF344354),
        secondary = Color(0xFFB8CBE2), onSecondary = Color(0xFF203346),
        secondaryContainer = Color(0xFF354659), onSecondaryContainer = Color(0xFFDCE8F6),
    ) else lightColorScheme(
        primary = Blue, onPrimary = Color.White,
        primaryContainer = Color(0xFFE7F0FD), onPrimaryContainer = Color(0xFF164775),
        background = Screen, onBackground = Ink,
        surface = Color.White, onSurface = Ink,
        surfaceVariant = Color(0xFFEBF0F6), onSurfaceVariant = MutedInk,
        outline = Color(0xFF6B7D90), outlineVariant = Color(0xFFD7E0EA),
        secondary = Color(0xFF45627F), onSecondary = Color.White,
        secondaryContainer = Color(0xFFE1EAF4), onSecondaryContainer = Ink,
    )
    MaterialTheme(colorScheme = colors, shapes = Shapes(
        small = RoundedCornerShape(10.dp), medium = RoundedCornerShape(16.dp),
        large = RoundedCornerShape(22.dp), extraLarge = RoundedCornerShape(28.dp),
    ), content = content)
}

/** Independent navigation destinations. Only the four ordinary workflows are in the dock. */
internal enum class ShareSection(val label: String) {
    Devices("Devices"), Send("Compose"), Queue("Transfers"), Inbox("Received"),
    Settings("Settings"), ReceivingSettings("Receiving settings"), Pair("Pair"), Clipboard("Clipboard"), Offer("Offer"),
    PeerSettings("Peer settings"), Tools("Tools"), TransferTools("Transfer tools"), InboxTools("Inbox tools"),
    SendTools("Send tools");
    companion object {
        val mainPages = listOf(Devices, Send, Queue, Inbox)
    }
}

@Composable
internal fun ShareDock(selected: ShareSection, onJump: (ShareSection) -> Unit) {
    Surface(Modifier.fillMaxWidth(), color = MaterialTheme.colorScheme.surface, shadowElevation = 3.dp) {
        Row(Modifier.fillMaxWidth().padding(horizontal = 10.dp, vertical = 2.dp),
            horizontalArrangement = Arrangement.SpaceEvenly) {
            ShareSection.mainPages.forEach { section ->
                val active = selected == section
                Column(
                    Modifier.weight(1f).heightIn(min = 64.dp).clip(RoundedCornerShape(12.dp))
                        .selectable(selected = active, role = Role.Tab, onClick = { onJump(section) })
                        .padding(horizontal = 2.dp, vertical = 4.dp),
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    Surface(shape = RoundedCornerShape(20.dp), color = if (active)
                        MaterialTheme.colorScheme.primaryContainer else MaterialTheme.colorScheme.surface) {
                        Box(Modifier.width(56.dp).height(32.dp), contentAlignment = Alignment.Center) { DockIcon(section) }
                    }
                    Text(section.label, style = MaterialTheme.typography.labelMedium,
                        textAlign = TextAlign.Center,
                        color = if (active) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurfaceVariant,
                        fontWeight = if (active) FontWeight.Bold else FontWeight.Normal)
                }
            }
        }
    }
}

@Composable
private fun DockIcon(section: ShareSection) {
    val ink = MaterialTheme.colorScheme.primary
    Canvas(Modifier.size(24.dp).clearAndSetSemantics {}) {
        val w = size.width
        val stroke = Stroke(1.7.dp.toPx(), cap = StrokeCap.Round)
        fun line(x1: Float, y1: Float, x2: Float, y2: Float) {
            drawLine(ink, Offset(w*x1,w*y1), Offset(w*x2,w*y2), strokeWidth=stroke.width, cap=StrokeCap.Round)
        }
        when (section) {
            ShareSection.Devices -> {
                drawCircle(ink, w*0.36f, style=stroke)
                drawCircle(ink, w*0.21f, style=stroke)
                drawCircle(ink, w*0.07f)
            }
            ShareSection.Send -> {
                line(.15f,.45f,.83f,.17f); line(.83f,.17f,.58f,.86f)
                line(.58f,.86f,.43f,.58f); line(.43f,.58f,.15f,.45f)
                line(.43f,.58f,.83f,.17f)
            }
            ShareSection.Queue -> {
                line(.16f,.35f,.82f,.35f); line(.82f,.35f,.65f,.18f)
                line(.82f,.35f,.65f,.52f)
                line(.84f,.67f,.18f,.67f); line(.18f,.67f,.35f,.50f)
                line(.18f,.67f,.35f,.84f)
            }
            ShareSection.Inbox, ShareSection.Clipboard -> {
                line(.50f,.12f,.50f,.60f); line(.50f,.60f,.35f,.46f)
                line(.50f,.60f,.65f,.46f); line(.18f,.55f,.18f,.86f)
                line(.18f,.86f,.82f,.86f); line(.82f,.86f,.82f,.55f)
            }
            else -> Unit
        }
    }
}

@Composable
internal fun ListScreenHeading(title: String, onRefresh: (() -> Unit)?, action: String, onAction: () -> Unit) {
    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(4.dp)) {
        Text(title, style = MaterialTheme.typography.titleLarge, fontWeight = FontWeight.SemiBold,
            modifier = Modifier.weight(1f).semantics { heading() })
        TextButton(enabled = onRefresh != null, onClick = { onRefresh?.invoke() },
            contentPadding = PaddingValues(horizontal = 6.dp)) { Text("Refresh") }
        TextButton(onClick = onAction, contentPadding = PaddingValues(horizontal = 6.dp)) { Text(action) }
    }
}

@Composable
internal fun RefreshDevicesButton(onClick: () -> Unit) {
    val ink = MaterialTheme.colorScheme.primary
    IconButton(onClick = onClick, modifier = Modifier.semantics { contentDescription = "Refresh devices" }) {
        Canvas(Modifier.size(24.dp).clearAndSetSemantics {}) {
            val stroke = 1.8.dp.toPx()
            val diameter = size.minDimension * .72f
            val inset = (size.minDimension - diameter) / 2
            drawArc(ink, startAngle = 35f, sweepAngle = 290f, useCenter = false,
                topLeft = Offset(inset, inset), size = Size(diameter, diameter),
                style = Stroke(stroke, cap = StrokeCap.Round))
            val x = inset + diameter
            val y = inset + diameter * .18f
            drawLine(ink, Offset(x - diameter*.28f, y), Offset(x, y), strokeWidth = stroke, cap = StrokeCap.Round)
            drawLine(ink, Offset(x, y - diameter*.28f), Offset(x, y), strokeWidth = stroke, cap = StrokeCap.Round)
        }
    }
}

@Composable
internal fun ShareHeader(listening: Boolean, onSettings: () -> Unit, onBack: (() -> Unit)?) {
    Surface(color = MaterialTheme.colorScheme.surface, modifier = Modifier.fillMaxWidth()) {
        Row(Modifier.fillMaxWidth().heightIn(min = 64.dp).padding(horizontal = 12.dp, vertical = 4.dp),
            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            if (onBack != null) TextButton(onClick = onBack) { Text("Back") }
            Image(painter = painterResource(R.drawable.ic_medrop_mark), contentDescription = null,
                modifier = Modifier.size(38.dp))
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(stringResource(R.string.app_name), style = MaterialTheme.typography.titleMedium,
                    fontWeight = FontWeight.Bold)
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(5.dp)) {
                    Surface(shape = CircleShape, color = if (listening) MaterialTheme.colorScheme.primary
                        else MaterialTheme.colorScheme.outline, modifier = Modifier.size(6.dp)) {}
                    Text(if (listening) "Sharing is on" else "Sharing is off",
                        style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
            }
            if (onBack == null) TextButton(onClick = onSettings) { Text("Settings") }
        }
    }
}

@Composable
internal fun ShareCard(content: @Composable ColumnScope.() -> Unit) {
    Surface(Modifier.fillMaxWidth(), shape = RoundedCornerShape(22.dp),
        color = MaterialTheme.colorScheme.surface,
        border = BorderStroke(1.dp, MaterialTheme.colorScheme.outlineVariant)) {
        Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp), content = content)
    }
}

@Composable
internal fun ShareNotice(text: String, error: Boolean = false) {
    val scheme = MaterialTheme.colorScheme
    Surface(Modifier.fillMaxWidth().semantics { liveRegion = LiveRegionMode.Polite },
        shape = RoundedCornerShape(14.dp),
        color = if (error) scheme.errorContainer else scheme.secondaryContainer,
        contentColor = if (error) scheme.onErrorContainer else scheme.onSecondaryContainer) {
        Text(text, Modifier.padding(12.dp), style = MaterialTheme.typography.bodyMedium)
    }
}

/** Compact feedback while full details are deliberately opened in a modal. */
@Composable
internal fun ShareStatusPreview(text: String, error: Boolean, onDismiss: () -> Unit) {
    var details by remember(text) { mutableStateOf(false) }
    val colors = MaterialTheme.colorScheme
    Surface(Modifier.widthIn(max = 640.dp).fillMaxWidth(),
        color = if (error) colors.errorContainer else colors.secondaryContainer,
        contentColor = if (error) colors.onErrorContainer else colors.onSecondaryContainer) {
        Row(Modifier.padding(start = 12.dp, end = 4.dp), verticalAlignment = Alignment.CenterVertically) {
            Text(text, modifier = Modifier.weight(1f), maxLines = 2, overflow = TextOverflow.Ellipsis,
                style = MaterialTheme.typography.bodySmall)
            if (text.length > 70) TextButton(onClick = { details = true }) { Text("Details") }
            TextButton(onClick = onDismiss, colors = ButtonDefaults.textButtonColors(
                contentColor = if (error) colors.onErrorContainer else colors.onSecondaryContainer)) {
                Text("Dismiss")
            }
        }
    }
    if (details) AlertDialog(onDismissRequest = { details = false },
        title = { Text("Transfer status") },
        text = { Text(text) },
        confirmButton = { TextButton(onClick = { details = false; onDismiss() }) { Text("Dismiss") } })
}

@Composable
internal fun SectionHeading(title: String, detail: String, modifier: Modifier = Modifier) {
    Column(modifier.fillMaxWidth().padding(top = 6.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Text(title, style = MaterialTheme.typography.titleLarge, fontWeight = FontWeight.SemiBold,
            modifier = Modifier.semantics { heading() })
        if (detail.isNotBlank()) Text(detail, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
    }
}

/** Rings are decorative and never imply the network is scanning or a peer is reachable. */
@Composable
internal fun DeviceStageEmpty(listening: Boolean) {
    val scheme = MaterialTheme.colorScheme
    Column(Modifier.fillMaxWidth().padding(vertical = 8.dp),
        horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(10.dp)) {
        Box(Modifier.size(128.dp), contentAlignment = Alignment.Center) {
            Canvas(Modifier.matchParentSize().clearAndSetSemantics {}) {
                for (r in listOf(.25f, .37f, .48f)) {
                    drawCircle(scheme.primary.copy(alpha = .20f), size.minDimension*r, style = Stroke(1.dp.toPx()))
                }
            }
            Surface(shape = CircleShape, color = scheme.primaryContainer, modifier = Modifier.size(60.dp)) {
                Box(contentAlignment = Alignment.Center) { DeviceGlyph(scheme.primary, Modifier.size(30.dp)) }
            }
        }
        Text(if (listening) "No trusted devices yet" else "Your devices appear here",
            style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold, textAlign = TextAlign.Center)
    }
}

@Composable
private fun DeviceGlyph(ink: Color, modifier: Modifier = Modifier) {
    // A generic device glyph: saved peers do not supply a hardware type.
    Canvas(modifier.clearAndSetSemantics {}) {
        val w = size.width
        drawRoundRect(ink, Offset(w*.17f,w*.12f), Size(w*.66f,w*.55f), CornerRadius(w*.07f),
            style=Stroke(1.8.dp.toPx()))
        drawLine(ink, Offset(w*.50f,w*.69f), Offset(w*.50f,w*.86f), strokeWidth=1.8.dp.toPx(), cap=StrokeCap.Round)
        drawLine(ink, Offset(w*.32f,w*.86f), Offset(w*.68f,w*.86f), strokeWidth=1.8.dp.toPx(), cap=StrokeCap.Round)
    }
}

private fun displayLiteral(value: String): String = reviewedDeviceLiteral(value).removeSurrounding("\"")

@Composable
internal fun DeviceTile(name: String, selected: Boolean, enabled: Boolean, modifier: Modifier, onSelect: () -> Unit) {
    val colors = MaterialTheme.colorScheme
    val shape = RoundedCornerShape(18.dp)
    Surface(modifier.clip(shape).selectable(selected = selected, enabled = enabled, role = Role.RadioButton, onClick = onSelect)
        .semantics {
            stateDescription = when {
                !enabled -> "Trusted destination; unavailable for selection"
                selected -> "Selected, trusted device"
                else -> "Not selected, trusted device"
            }
        }, shape = shape, color = if (selected) colors.primaryContainer else colors.background,
        border = BorderStroke(if (selected) 2.dp else 1.dp, if (selected) colors.primary else colors.outlineVariant)) {
        Column(Modifier.fillMaxWidth().padding(12.dp), horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(6.dp)) {
            Box(Modifier.size(68.dp), contentAlignment = Alignment.Center) {
                Canvas(Modifier.matchParentSize().clearAndSetSemantics {}) {
                    drawCircle(if (selected) colors.primary else colors.outlineVariant, size.minDimension*.48f,
                        style=Stroke(if (selected) 2.dp.toPx() else 1.dp.toPx()))
                }
                Surface(shape = CircleShape, color = if (selected) colors.surface else colors.surfaceVariant,
                    modifier = Modifier.size(52.dp)) {
                    Box(contentAlignment = Alignment.Center) { DeviceGlyph(colors.primary, Modifier.size(28.dp)) }
                }
            }
            Text(displayLiteral(name), textAlign = TextAlign.Center, style = MaterialTheme.typography.titleSmall,
                fontWeight = FontWeight.SemiBold)
            Text(if (selected) "Selected · trusted" else "Trusted", style = MaterialTheme.typography.labelMedium,
                color = colors.primary, textAlign = TextAlign.Center)
        }
    }
}

@Composable
internal fun DraftDestination(name: String?, onChange: (() -> Unit)? = null) {
    val colors = MaterialTheme.colorScheme
    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        if (onChange == null) {
            Surface(color = colors.primaryContainer, shape = CircleShape, modifier = Modifier.size(44.dp)) {
                Box(contentAlignment = Alignment.Center) { DeviceGlyph(colors.primary, Modifier.size(24.dp)) }
            }
        }
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
            Text("TO", style = MaterialTheme.typography.labelSmall, color = colors.onSurfaceVariant)
            Text(name?.let(::displayLiteral) ?: "Select a trusted device", style = MaterialTheme.typography.titleMedium,
                fontWeight = FontWeight.SemiBold)
            if (name != null) Text("Trusted · delivery not yet confirmed",
                style = MaterialTheme.typography.bodySmall, color = colors.onSurfaceVariant)
        }
        if (onChange != null) TextButton(onClick = onChange, contentPadding = PaddingValues(horizontal = 6.dp)) {
            Text(if (name == null) "Choose" else "Change")
        }
    }
    HorizontalDivider(color = colors.outlineVariant)
}

@Composable
internal fun DraftFileCount(count: Int) {
    Surface(shape = RoundedCornerShape(12.dp), color = MaterialTheme.colorScheme.secondaryContainer,
        contentColor = MaterialTheme.colorScheme.onSecondaryContainer) {
        Text("$count documents selected", Modifier.padding(horizontal = 12.dp, vertical = 8.dp),
            style = MaterialTheme.typography.labelLarge)
    }
}

@Composable
internal fun RecordHeader(title: String, state: String, detail: String) {
    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Text(displayLiteral(title), style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold)
        Text("$state · ${displayLiteral(detail)}", color = MaterialTheme.colorScheme.onSurfaceVariant,
            style = MaterialTheme.typography.bodySmall)
    }
}

@Composable
internal fun EmptyRecord(title: String, detail: String) {
    ShareCard {
        Text(title, style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold)
        Text(detail, color = MaterialTheme.colorScheme.onSurfaceVariant, style = MaterialTheme.typography.bodyMedium)
    }
}
