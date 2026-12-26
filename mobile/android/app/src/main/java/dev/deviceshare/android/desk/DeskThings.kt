package dev.deviceshare.android.desk

import android.graphics.Bitmap
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectDragGesturesAfterLongPress
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.layout.boundsInRoot
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.semantics.CustomAccessibilityAction
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.customActions
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import dev.deviceshare.android.HomeIcon
import dev.deviceshare.android.HomeIconKind
import dev.deviceshare.android.HomePerson
import dev.deviceshare.android.HomeReceived
import dev.deviceshare.android.isImageFilename
import dev.deviceshare.android.isVideoFilename

internal enum class DeskThingKind { Print, Sheet, Note, Link }

internal fun thingKindFor(item: HomeReceived): DeskThingKind = when {
    item.kind == "url" -> DeskThingKind.Link
    item.kind != "file" -> DeskThingKind.Note
    isImageFilename(item.name) || isVideoFilename(item.name) -> DeskThingKind.Print
    else -> DeskThingKind.Sheet
}

/** Deterministic slight tilt angle (-4.5..4.5 deg) so things rest naturally on the desk. */
internal fun naturalRestAngle(key: String): Float {
    val hash = (key.hashCode() and 0x7FFFFFFF) % 9
    return (hash - 4) * 1.15f
}

/**
 * Physical representation of a received or held item on the front of the desk:
 * - Photos/videos are framed prints.
 * - Documents are sheets of paper with subtle folded corner and lines.
 * - Text is a slightly warm note card.
 * - Links are clean slips with a link mark.
 */
@Composable
internal fun DeskThingCard(
    kind: DeskThingKind,
    title: String,
    subtitle: String,
    thumb: Bitmap?,
    size: Dp,
    rotationDegrees: Float,
    lifted: Boolean = false,
    extraCount: Int = 0,
    modifier: Modifier = Modifier,
) {
    val palette = LocalDeskPalette.current
    val reduced = rememberReducedMotion()
    val liftScale by animateFloatAsState(
        targetValue = if (lifted) 1.1f else 1f,
        animationSpec = if (reduced) tween(60) else DeskMotion.reactSpring(),
        label = "thing-lift-scale",
    )
    val shape = RoundedCornerShape(8.dp)

    Box(
        modifier = modifier
            .size(size)
            .graphicsLayer {
                rotationZ = if (lifted) 0f else rotationDegrees
                scaleX = liftScale
                scaleY = liftScale
            },
        contentAlignment = Alignment.Center,
    ) {
        Surface(
            modifier = Modifier.fillMaxSize(),
            shape = shape,
            color = if (kind == DeskThingKind.Note) palette.note else palette.paper,
            shadowElevation = if (lifted) 14.dp else 4.dp,
            border = BorderStroke(0.5.dp, Color(0x18000000)),
        ) {
            when (kind) {
                DeskThingKind.Print -> {
                    Box(Modifier.fillMaxSize().padding(5.dp)) {
                        if (thumb != null) {
                            Image(
                                bitmap = thumb.asImageBitmap(),
                                contentDescription = null,
                                contentScale = ContentScale.Crop,
                                modifier = Modifier.fillMaxSize().clip(RoundedCornerShape(4.dp)),
                            )
                        } else {
                            Box(
                                Modifier
                                    .fillMaxSize()
                                    .clip(RoundedCornerShape(4.dp))
                                    .background(Color(0xFFDFDDD6)),
                                contentAlignment = Alignment.Center,
                            ) {
                                HomeIcon(HomeIconKind.Photo, size = 22.dp, tint = Color(0xFF6A6862))
                            }
                        }
                    }
                }
                DeskThingKind.Sheet -> {
                    Box(Modifier.fillMaxSize()) {
                        Canvas(Modifier.fillMaxSize().clearAndSetSemantics {}) {
                            val fold = 14.dp.toPx()
                            val corner = Path().apply {
                                moveTo(this@Canvas.size.width - fold, 0f)
                                lineTo(this@Canvas.size.width, fold)
                                lineTo(this@Canvas.size.width - fold, fold)
                                close()
                            }
                            drawPath(corner, Color(0x18000000))
                        }
                        Column(
                            Modifier.fillMaxSize().padding(10.dp),
                            verticalArrangement = Arrangement.SpaceBetween,
                        ) {
                            HomeIcon(HomeIconKind.File, size = 18.dp, tint = Color(0xFF52514C))
                            Column(verticalArrangement = Arrangement.spacedBy(3.dp)) {
                                Box(Modifier.fillMaxWidth(0.75f).height(2.dp).background(Color(0x26000000)))
                                Box(Modifier.fillMaxWidth(0.55f).height(2.dp).background(Color(0x1C000000)))
                                Text(
                                    text = title,
                                    style = MaterialTheme.typography.labelSmall,
                                    color = Color(0xFF171715),
                                    fontWeight = FontWeight.Medium,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                        }
                    }
                }
                DeskThingKind.Note -> {
                    Column(
                        Modifier.fillMaxSize().padding(10.dp),
                        verticalArrangement = Arrangement.SpaceBetween,
                    ) {
                        Text(
                            text = title,
                            style = MaterialTheme.typography.labelSmall,
                            color = Color(0xFF171715),
                            fontWeight = FontWeight.Medium,
                            maxLines = 3,
                            overflow = TextOverflow.Ellipsis,
                        )
                        if (subtitle.isNotEmpty()) {
                            Text(
                                text = subtitle,
                                style = MaterialTheme.typography.labelSmall,
                                color = Color(0xFF52514C),
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                }
                DeskThingKind.Link -> {
                    Column(
                        Modifier.fillMaxSize().padding(10.dp),
                        verticalArrangement = Arrangement.SpaceBetween,
                    ) {
                        HomeIcon(HomeIconKind.Link, size = 18.dp, tint = Color(0xFF52514C))
                        Text(
                            text = title,
                            style = MaterialTheme.typography.labelSmall,
                            color = Color(0xFF171715),
                            fontWeight = FontWeight.Medium,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
            }
        }

        if (extraCount > 0) {
            Surface(
                modifier = Modifier.align(Alignment.TopEnd).padding(4.dp),
                shape = RoundedCornerShape(6.dp),
                color = Color(0xDD171715),
            ) {
                Text(
                    text = "+$extraCount",
                    style = MaterialTheme.typography.labelSmall,
                    color = Color.White,
                    fontWeight = FontWeight.Medium,
                    modifier = Modifier.padding(horizontal = 5.dp, vertical = 1.dp),
                )
            }
        }
    }
}

/**
 * Wraps a desk thing with long-press drag-to-send onto any device, plus full
 * TalkBack custom actions so screen readers can send, hide, or open/copy.
 */
@Composable
internal fun DraggableDeskThing(
    itemKey: String,
    kind: DeskThingKind,
    title: String,
    subtitle: String,
    thumb: Bitmap?,
    size: Dp,
    extraCount: Int,
    people: List<HomePerson>,
    canForward: Boolean,
    errorText: String,
    onTap: () -> Unit,
    onRetrySave: () -> Unit,
    onHide: () -> Unit,
    onSendToPerson: (HomePerson) -> Unit,
    onDragStart: (rootOrigin: Offset, thumb: Bitmap?, kind: DeskThingKind, title: String) -> Unit,
    onDragMove: (delta: Offset) -> Unit,
    onDragEnd: () -> Unit,
    onDragCancel: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = LocalDeskPalette.current
    val interaction = remember { MutableInteractionSource() }
    var rootOrigin by remember { mutableStateOf(Offset.Zero) }
    var isDragging by remember(itemKey) { mutableStateOf(false) }
    val restAngle = remember(itemKey) { naturalRestAngle(itemKey) }

    val customA11yActions = remember(people, canForward, errorText) {
        buildList {
            if (canForward) {
                for (person in people.take(6)) {
                    add(
                        CustomAccessibilityAction("Send to ${person.displayLabel}") {
                            onSendToPerson(person)
                            true
                        },
                    )
                }
            }
            if (errorText.isNotEmpty()) {
                add(CustomAccessibilityAction("Try again") { onRetrySave(); true })
            }
            add(CustomAccessibilityAction("Hide") { onHide(); true })
        }
    }

    val desc = buildString {
        append(title)
        if (extraCount > 0) append(", and $extraCount more")
        if (errorText.isNotEmpty()) append(", $errorText")
        else if (subtitle.isNotEmpty()) append(", $subtitle")
        if (canForward && people.isNotEmpty()) append(". Long press to drag onto a device")
    }

    Column(
        modifier = modifier
            .width(size + 8.dp)
            .semantics {
                contentDescription = desc
                customActions = customA11yActions
            },
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(5.dp),
    ) {
        Box(
            modifier = Modifier
                .onGloballyPositioned { coords ->
                    val b = coords.boundsInRoot()
                    rootOrigin = Offset(b.center.x, b.center.y)
                }
                .graphicsLayer { alpha = if (isDragging) 0.28f else 1f }
                .deskPressScale(interaction)
                .clickable(
                    interactionSource = interaction,
                    indication = null,
                    role = Role.Button,
                    onClick = onTap,
                )
                .then(
                    if (canForward) {
                        Modifier.pointerInput(itemKey) {
                            detectDragGesturesAfterLongPress(
                                onDragStart = {
                                    isDragging = true
                                    onDragStart(rootOrigin, thumb, kind, title)
                                },
                                onDrag = { change, dragAmount ->
                                    change.consume()
                                    onDragMove(dragAmount)
                                },
                                onDragEnd = {
                                    isDragging = false
                                    onDragEnd()
                                },
                                onDragCancel = {
                                    isDragging = false
                                    onDragCancel()
                                },
                            )
                        }
                    } else Modifier,
                ),
            contentAlignment = Alignment.Center,
        ) {
            DeskThingCard(
                kind = kind,
                title = title,
                subtitle = subtitle,
                thumb = thumb,
                size = size,
                rotationDegrees = restAngle,
                extraCount = extraCount,
            )
        }

        Text(
            text = title,
            style = MaterialTheme.typography.labelSmall,
            color = palette.ink,
            fontWeight = FontWeight.Medium,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
        if (errorText.isNotEmpty()) {
            Text(
                text = "Try again",
                style = MaterialTheme.typography.labelSmall,
                color = palette.error,
                fontWeight = FontWeight.Medium,
                modifier = Modifier
                    .clip(RoundedCornerShape(6.dp))
                    .clickable(role = Role.Button, onClick = onRetrySave)
                    .padding(horizontal = 4.dp),
            )
        } else if (subtitle.isNotEmpty()) {
            Text(
                text = subtitle,
                style = MaterialTheme.typography.labelSmall,
                color = palette.muted,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
    }
}

/**
 * Floating ghost of the dragged desk thing rendered in the root overlay so it
 * glides freely across the wall and desk, leaning smoothly with drag speed.
 */
@Composable
internal fun DraggedThingOverlay(
    center: Offset,
    leanDegrees: Float,
    kind: DeskThingKind,
    title: String,
    thumb: Bitmap?,
    size: Dp,
) {
    val sizePx = with(androidx.compose.ui.platform.LocalDensity.current) { size.toPx() }
    val smoothLean by animateFloatAsState(
        targetValue = leanDegrees,
        animationSpec = DeskMotion.reactSpring(),
        label = "drag-lean",
    )

    Box(
        modifier = Modifier
            .graphicsLayer {
                translationX = center.x - sizePx * 0.5f
                translationY = center.y - sizePx * 0.5f
                rotationZ = smoothLean
            },
    ) {
        DeskThingCard(
            kind = kind,
            title = title,
            subtitle = "",
            thumb = thumb,
            size = size,
            rotationDegrees = 0f,
            lifted = true,
        )
    }
}
