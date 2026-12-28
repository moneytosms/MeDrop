package dev.deviceshare.android.desk

import androidx.compose.ui.semantics.selected
import androidx.compose.foundation.border
import android.graphics.Bitmap
import androidx.compose.animation.ExperimentalSharedTransitionApi
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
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
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.TransformOrigin
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.drawscope.clipRect
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.layout.boundsInRoot
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import dev.deviceshare.android.DeviceForm
import dev.deviceshare.android.widthRatio
import dev.deviceshare.android.DeviceFrame
import dev.deviceshare.android.DeviceStatus
import dev.deviceshare.android.HomePerson
import dev.deviceshare.android.viaLabel
import kotlinx.coroutines.delay

/**
 * Clips strictly at the bottom edge (the desk horizon) while letting wall light
 * spread freely left, right, and upward without a rectangular box edge.
 */
internal fun Modifier.clipBelowBottomEdge(): Modifier = drawWithContent {
    clipRect(
        left = -10_000f,
        top = -10_000f,
        right = size.width + 10_000f,
        bottom = size.height,
    ) {
        this@drawWithContent.drawContent()
    }
}

/**
 * Full-screen Desk room background: soft neutral wall curving down to a warm
 * physical desk surface with a crisp hairline highlight at the horizon edge.
 */
@Composable
internal fun DeskRoomBackground(
    deskEdgeFraction: Float,
    deskEdgeYPx: Float? = null,
    modifier: Modifier = Modifier,
) {
    val palette = LocalDeskPalette.current
    Canvas(modifier.fillMaxSize().clearAndSetSemantics {}) {
        val edgeY = (deskEdgeYPx ?: (size.height * deskEdgeFraction.coerceIn(0.30f, 0.85f)))
            .coerceIn(size.height * 0.14f, size.height * 0.85f)
        drawRect(
            brush = Brush.verticalGradient(
                colors = listOf(palette.wallTop, palette.wallBottom),
                startY = 0f,
                endY = edgeY,
            ),
            topLeft = Offset.Zero,
            size = androidx.compose.ui.geometry.Size(size.width, edgeY),
        )
        drawRect(
            brush = Brush.verticalGradient(
                colors = listOf(palette.deskTop, palette.deskBottom),
                startY = edgeY,
                endY = size.height,
            ),
            topLeft = Offset(0f, edgeY),
            size = androidx.compose.ui.geometry.Size(size.width, size.height - edgeY),
        )
        drawLine(
            color = palette.deskEdge,
            start = Offset(0f, edgeY),
            end = Offset(size.width, edgeY),
            strokeWidth = 1.2.dp.toPx(),
        )
    }
}

/** Smooth continuous wall background for scrolling form pages (no hard horizon bisecting cards). */
@Composable
internal fun DeskWallBackground(modifier: Modifier = Modifier) {
    val palette = LocalDeskPalette.current
    Canvas(modifier.fillMaxSize().clearAndSetSemantics {}) {
        drawRect(
            brush = Brush.verticalGradient(
                colors = listOf(palette.wallTop, palette.wallBottom),
                startY = 0f,
                endY = size.height,
            ),
            topLeft = Offset.Zero,
            size = size,
        )
    }
}

/**
 * Quiet, slightly raised pill matching DESIGN.md ("Controls are quiet and
 * slightly raised"). Zero neon, zero colored button fill.
 */
@Composable
internal fun DeskPillButton(
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    visualModifier: Modifier = Modifier,
    contentPadding: PaddingValues = PaddingValues(horizontal = 14.dp, vertical = 8.dp),
    content: @Composable () -> Unit,
) {
    val palette = LocalDeskPalette.current
    val interaction = remember { MutableInteractionSource() }
    // Keep at least a 48dp touch target while keeping the raised pill visually sleek.
    Box(
        modifier = modifier
            .heightIn(min = 48.dp)
            .widthIn(min = 48.dp)
            .clickable(
                interactionSource = interaction,
                indication = null,
                role = Role.Button,
                onClick = onClick,
            ),
        contentAlignment = Alignment.Center,
    ) {
        Surface(
            modifier = visualModifier.deskPressScale(interaction),
            shape = CircleShape,
            color = palette.pillBg,
            border = BorderStroke(1.dp, palette.pillEdge),
            shadowElevation = if (palette.dark) 2.dp else 4.dp,
        ) {
            Box(
                modifier = Modifier.padding(contentPadding),
                contentAlignment = Alignment.Center,
            ) {
                content()
            }
        }
    }
}

/**
 * Pre-baked radial glow behind a device, tinted solely by that device's own
 * wallpaper colors. Animates alpha and scale only (never animated blur).
 */
@Composable
internal fun DeviceWallGlow(
    glowColor: Color,
    intensity: Float,
    modifier: Modifier = Modifier,
) {
    val clamped = intensity.coerceIn(0f, 1f)
    Canvas(
        modifier
            .clearAndSetSemantics {}
            .graphicsLayer {
                alpha = clamped
                val s = (0.90f + clamped * 0.14f) * 1.36f
                scaleX = s
                scaleY = s
            },
    ) {
        // The layer cuts off everything outside its bounds, so the light must end
        // inside them. The scale above makes it larger than the layer.
        val radius = size.minDimension * 0.5f
        drawCircle(
            brush = Brush.radialGradient(
                colors = listOf(
                    glowColor.copy(alpha = 0.82f),
                    glowColor.copy(alpha = 0.34f),
                    Color.Transparent,
                ),
                center = center,
                radius = radius,
            ),
            radius = radius,
            center = center,
        )
    }
}

/**
 * A single device standing on the desk with:
 * - Arrive spring (rises from behind the desk edge, screen wakes, then wall light blooms)
 * - Soft desk reflection & contact shadow beneath the bezel
 * - Hover / drag-over lean toward the held thing + sibling step-back
 * - Drop impact ripple + slight vertical dip
 * - Thin progress line under the name + done checkmark pulse + fail Try again
 * - Optional shared-element transition into DevicePage
 */
@OptIn(ExperimentalSharedTransitionApi::class, ExperimentalFoundationApi::class)
@Composable
internal fun DeskDeviceStand(
    person: HomePerson,
    picture: Bitmap?,
    status: DeviceStatus,
    frameHeight: Dp,
    slotWidth: Dp,
    highlighted: Boolean,
    isDropTarget: Boolean,
    anyDragActive: Boolean,
    dropPulseToken: Int,
    sentRecently: Boolean,
    onTap: () -> Unit,
    onLongPress: (() -> Unit)? = null,
    selected: Boolean = false,
    onRetryFailed: (() -> Unit)? = null,
    onWallBottomY: ((Float) -> Unit)? = null,
    modifier: Modifier = Modifier,
) {
    val palette = LocalDeskPalette.current
    val reduced = rememberReducedMotion()
    val sharedScope = LocalSharedTransitionScope.current
    val visibilityScope = LocalAnimatedVisibilityScope.current
    val interaction = remember { MutableInteractionSource() }

    val glowColor = remember(person.fingerprint, person.picture, picture, palette.dark) {
        WallGlowCache.colorFor("${person.fingerprint}|${person.picture}|${palette.dark}", picture, palette.dark)
    }

    // Arrive choreography: rise -> settle -> screen wake -> wall glow blooms.
    val riseOffset = remember(person.fingerprint) { Animatable(if (reduced) 0f else 1f) }
    val screenWake = remember(person.fingerprint) { Animatable(if (reduced) 1f else 0.12f) }
    val glowBloom = remember(person.fingerprint) { Animatable(if (reduced) 1f else 0f) }

    LaunchedEffect(person.fingerprint, reduced) {
        if (reduced) {
            riseOffset.snapTo(0f)
            screenWake.snapTo(1f)
            glowBloom.snapTo(1f)
            return@LaunchedEffect
        }
        riseOffset.animateTo(0f, animationSpec = DeskMotion.arriveSpring())
        screenWake.animateTo(1f, animationSpec = tween(220))
        glowBloom.animateTo(1f, animationSpec = tween(320))
    }

    // Drop impact: subtle vertical dip + glass ripple.
    val dipOffset = remember { Animatable(0f) }
    val rippleProgress = remember { Animatable(0f) }
    LaunchedEffect(dropPulseToken) {
        if (dropPulseToken <= 0 || reduced) return@LaunchedEffect
        rippleProgress.snapTo(0f)
        dipOffset.snapTo(0f)
        dipOffset.animateTo(3.5f, animationSpec = tween(70))
        dipOffset.animateTo(0f, animationSpec = DeskMotion.bounceSpring())
    }
    LaunchedEffect(dropPulseToken) {
        if (dropPulseToken <= 0 || reduced) return@LaunchedEffect
        rippleProgress.snapTo(0.01f)
        rippleProgress.animateTo(1f, animationSpec = tween(420))
        rippleProgress.snapTo(0f)
    }

    // Done pulse once on completion.
    val donePulse = remember { Animatable(1f) }
    LaunchedEffect(sentRecently) {
        if (!sentRecently || reduced) return@LaunchedEffect
        delay(60)
        donePulse.animateTo(1.045f, animationSpec = tween(140))
        donePulse.animateTo(1f, animationSpec = DeskMotion.settleSpring())
    }

    val isSending = status.progress != null && status.progress < 1f
    val sendFill = (status.progress ?: 0f).coerceIn(0f, 1f)
    val animatedProgress by animateFloatAsState(
        targetValue = sendFill,
        animationSpec = if (reduced) tween(80) else tween(220),
        label = "desk-send-progress",
    )

    val hoverScale by animateFloatAsState(
        targetValue = when {
            isDropTarget -> 1.06f
            anyDragActive -> 0.95f
            highlighted -> 1.03f
            else -> 1f
        },
        animationSpec = if (reduced) tween(80) else DeskMotion.reactSpring(),
        label = "desk-hover-scale",
    )
    val hoverTilt by animateFloatAsState(
        targetValue = if (isDropTarget) 5f else 0f,
        animationSpec = if (reduced) tween(80) else DeskMotion.reactSpring(),
        label = "desk-hover-tilt",
    )
    val groupAlpha by animateFloatAsState(
        targetValue = when {
            isDropTarget -> 1f
            anyDragActive -> 0.78f
            person.presence == "away" && !isSending -> 0.72f
            else -> 1f
        },
        animationSpec = tween(140),
        label = "desk-alpha",
    )

    val baseGlow = when {
        person.presence == "away" && !isSending && !isDropTarget -> palette.glowAlphaBase * 0.4f
        isDropTarget -> palette.glowAlphaActive * 1.15f
        isSending -> palette.glowAlphaBase + (palette.glowAlphaActive - palette.glowAlphaBase) * animatedProgress
        highlighted -> palette.glowAlphaActive
        else -> palette.glowAlphaBase
    }
    val effectiveGlow = (baseGlow * glowBloom.value).coerceIn(0f, 0.92f)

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

    val subtitleText = when {
        sentRecently && status.note == "Already delivered" -> status.note
        sentRecently -> "Sent"
        status.note.isNotEmpty() -> status.note
        else -> ""
    }
    val viaText = if (person.presence == "ready" && !isSending && !sentRecently && !status.bad) {
        viaLabel(person.via)
    } else ""

    Column(
        modifier = modifier
            .width(slotWidth)
            .deskPressScale(interaction, pressedScale = 0.97f)
            .graphicsLayer {
                alpha = groupAlpha * (1f - riseOffset.value * 0.65f)
                translationY = riseOffset.value * 44.dp.toPx() + dipOffset.value.dp.toPx()
                val s = hoverScale * donePulse.value
                scaleX = s
                scaleY = s
                rotationX = hoverTilt
                cameraDistance = 14f * density
            }
            .combinedClickable(
                interactionSource = interaction,
                indication = null,
                role = Role.Button,
                onClick = onTap,
                onLongClickLabel = "Pick several",
                onLongClick = onLongPress,
            )
            .then(
                if (!selected) Modifier
                else Modifier
                    .background(palette.live.copy(alpha = 0.16f), RoundedCornerShape(14.dp))
                    .border(2.dp, palette.live, RoundedCornerShape(14.dp)),
            )
            .semantics(mergeDescendants = true) { if (selected) this.selected = true }
            .padding(horizontal = 4.dp, vertical = 4.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        // Wall zone: ambient glow clipped cleanly at the desk edge + device standing on it.
        Box(
            modifier = Modifier
                .fillMaxWidth()
                .height(frameHeight + 34.dp)
                .onGloballyPositioned { coords -> onWallBottomY?.invoke(coords.boundsInRoot().bottom) },
            contentAlignment = Alignment.BottomCenter,
        ) {
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .clipBelowBottomEdge(),
                contentAlignment = Alignment.Center,
            ) {
                DeviceWallGlow(
                    glowColor = glowColor,
                    intensity = effectiveGlow,
                    modifier = Modifier
                        .fillMaxWidth()
                        .height(frameHeight + 48.dp)
                        .then(glowSharedModifier),
                )
            }

            // Contact shadow directly under the base of the device on the desk edge.
            Box(
                Modifier
                    .width(
                        frameHeight * person.form.widthRatio(),
                    )
                    .height(6.dp)
                    .graphicsLayer {
                        alpha = if (palette.dark) 0.48f else 0.22f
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
                height = frameHeight,
                maxWidth = (slotWidth - 8.dp).coerceAtLeast(64.dp),
                screenLit = screenWake.value,
                rippleProgress = rippleProgress.value,
                modifier = frameSharedModifier,
            )
        }

        // Desk zone: name and status cleanly below the device base (no upward-flipped overlay).
        Box(
            modifier = Modifier
                .fillMaxWidth()
                .heightIn(min = 48.dp),
            contentAlignment = Alignment.TopCenter,
        ) {

            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(top = 8.dp),
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(2.dp),
            ) {
                Text(
                    text = person.displayLabel,
                    style = MaterialTheme.typography.bodyMedium,
                    fontWeight = FontWeight.Medium,
                    color = palette.ink,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    textAlign = TextAlign.Center,
                )
                if (isSending) {
                    Box(
                        Modifier
                            .padding(top = 3.dp)
                            .width((slotWidth * 0.55f).coerceIn(56.dp, 120.dp))
                            .height(3.dp)
                            .clip(CircleShape)
                            .background(palette.hairline),
                    ) {
                        Box(
                            Modifier
                                .fillMaxSize()
                                .graphicsLayer {
                                    transformOrigin = TransformOrigin(0f, 0.5f)
                                    scaleX = animatedProgress.coerceAtLeast(0.04f)
                                }
                                .background(if (status.live) palette.live else palette.muted),
                        )
                    }
                    if (subtitleText.isNotEmpty()) {
                        Text(
                            text = subtitleText,
                            style = MaterialTheme.typography.labelSmall,
                            color = palette.muted,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                } else if (subtitleText.isNotEmpty()) {
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(4.dp),
                    ) {
                        when {
                            sentRecently -> AnimatedCheckmark(
                                visible = true,
                                color = palette.live,
                                size = 14.dp,
                            )
                            status.live -> Box(
                                Modifier
                                    .size(6.dp)
                                    .clip(CircleShape)
                                    .background(palette.live),
                            )
                        }
                        Text(
                            text = subtitleText,
                            style = MaterialTheme.typography.labelSmall,
                            color = if (status.bad) palette.error else palette.muted,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                    if (status.bad && onRetryFailed != null) {
                        Box(
                            Modifier
                                .heightIn(min = 48.dp)
                                .widthIn(min = 48.dp)
                                .clip(RoundedCornerShape(8.dp))
                                .clickable(role = Role.Button, onClick = onRetryFailed)
                                .padding(horizontal = 6.dp),
                            contentAlignment = Alignment.Center,
                        ) {
                            Text(
                                text = "Try again",
                                style = MaterialTheme.typography.labelSmall,
                                fontWeight = FontWeight.Medium,
                                color = palette.ink,
                            )
                        }
                    } else if (viaText.isNotEmpty() && viaText != "Nearby") {
                        Text(
                            text = viaText,
                            style = MaterialTheme.typography.labelSmall,
                            color = palette.muted,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
            }
        }
    }
}

/** Small quiet badge image helper for DeviceFrame without needing extra files. */
@Composable
internal fun DeskPictureImage(
    bitmap: Bitmap,
    modifier: Modifier = Modifier,
) {
    Image(
        bitmap = bitmap.asImageBitmap(),
        contentDescription = null,
        contentScale = ContentScale.Crop,
        modifier = modifier,
    )
}
