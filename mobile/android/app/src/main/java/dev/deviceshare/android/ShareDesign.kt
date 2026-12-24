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

private val Blue = Color(0xFF245FC4)
private val Screen = Color(0xFFF4F6F8)
private val Ink = Color(0xFF18212B)
private val MutedInk = Color(0xFF5C6875)

@Composable
internal fun DeviceShareTheme(darkTheme: Boolean = isSystemInDarkTheme(), content: @Composable () -> Unit) {
    val colors = if (darkTheme) darkColorScheme(
        primary = Color(0xFF85B2F7), onPrimary = Color(0xFF10243E),
        primaryContainer = Color(0xFF1E324C), onPrimaryContainer = Color(0xFFE9EEF4),
        background = Color(0xFF12181F), onBackground = Color(0xFFE9EEF4),
        surface = Color(0xFF1B232C), onSurface = Color(0xFFE9EEF4),
        surfaceVariant = Color(0xFF232D38), surfaceContainerHighest = Color(0xFF232D38), onSurfaceVariant = Color(0xFF9AA7B5),
        outline = Color(0xFF5C6875), outlineVariant = Color(0x1CE9EEF4),
        secondary = Color(0xFF9AA7B5), onSecondary = Color(0xFF10243E),
        secondaryContainer = Color(0xFF253241), onSecondaryContainer = Color(0xFFE9EEF4),
        error = Color(0xFFFFB3AD),
    ) else lightColorScheme(
        primary = Blue, onPrimary = Color.White,
        primaryContainer = Color(0xFFE7F0FD), onPrimaryContainer = Color(0xFF18212B),
        background = Screen, onBackground = Ink,
        surface = Color.White, onSurface = Ink,
        surfaceVariant = Color(0xFFEBEEF2), surfaceContainerHighest = Color(0xFFEBEEF2), onSurfaceVariant = MutedInk,
        outline = Color(0xFF5C6875), outlineVariant = Color(0x1C18212B),
        secondary = MutedInk, onSecondary = Color.White,
        secondaryContainer = Color(0xFFE7EEF6), onSecondaryContainer = Ink,
        error = Color(0xFFB3261E),
    )
    MaterialTheme(colorScheme = colors, shapes = Shapes(
        small = RoundedCornerShape(8.dp), medium = RoundedCornerShape(12.dp),
        large = RoundedCornerShape(16.dp), extraLarge = RoundedCornerShape(20.dp),
    ), content = content)
}

/** Independent navigation destinations. Only the four ordinary workflows are in the dock. */
internal enum class ShareSection(val label: String) {
    Devices("Devices"), Send("Send"), Queue("Activity"), Inbox("Inbox"),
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
internal fun ShareHeader(
    listening: Boolean,
    receiving: Boolean,
    onSettings: () -> Unit,
    onBack: (() -> Unit)?,
    showSettings: Boolean = onBack == null,
) {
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
                    Text(if (receiving) "Ready to receive" else if (listening) "Ready to send" else "Sharing paused",
                        style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
                }
            }
            if (showSettings) TextButton(onClick = onSettings) { Text("Settings") }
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

/** Compact empty state; no indication that an unavailable peer is trusted. */
@Composable
internal fun DeviceStageEmpty(listening: Boolean) {
    val scheme = MaterialTheme.colorScheme
    Column(Modifier.fillMaxWidth().padding(vertical = 18.dp),
        horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Surface(shape = CircleShape, color = scheme.primaryContainer, modifier = Modifier.size(64.dp)) {
            Box(contentAlignment = Alignment.Center) { DeviceGlyph(scheme.primary, Modifier.size(30.dp)) }
        }
        Text("No devices found", style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold)
        Text(if (listening) "Open MeDrop on another device, or add it by QR or address."
            else "Find nearby devices or add one by QR or address.",
            style = MaterialTheme.typography.bodyMedium, color = scheme.onSurfaceVariant, textAlign = TextAlign.Center)
    }
}

/** A single row layout for discovered and saved destinations. Source and
 * trust are text, not inferred from the network icon or availability. */
@Composable
internal fun DeviceListRow(name: String, subtitle: String, action: String, enabled: Boolean, onClick: () -> Unit) {
    val colors = MaterialTheme.colorScheme
    val shape = RoundedCornerShape(16.dp)
    Surface(Modifier.fillMaxWidth().clip(shape).clickable(enabled = enabled, role = Role.Button, onClick = onClick),
        shape = shape, color = colors.surface) {
        Row(Modifier.padding(12.dp).heightIn(min = 48.dp), verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            Surface(shape = CircleShape, color = colors.primaryContainer, modifier = Modifier.size(42.dp)) {
                Box(contentAlignment = Alignment.Center) { DeviceGlyph(colors.primary, Modifier.size(24.dp)) }
            }
            Column(Modifier.weight(1f)) {
                Text(displayLiteral(name), style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.SemiBold)
                Text(subtitle, style = MaterialTheme.typography.bodySmall, color = colors.onSurfaceVariant)
            }
            Text(action, style = MaterialTheme.typography.labelLarge, color = colors.primary, textAlign = TextAlign.End, modifier = Modifier.widthIn(max = 70.dp))
        }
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
