package dev.deviceshare.android.desk

import android.os.Build
import android.provider.Settings
import android.view.HapticFeedbackConstants
import android.view.View
import androidx.compose.animation.AnimatedContent
import androidx.compose.animation.AnimatedVisibilityScope
import androidx.compose.animation.ExperimentalSharedTransitionApi
import androidx.compose.animation.SharedTransitionScope
import androidx.compose.animation.SizeTransform
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.FastOutSlowInEasing
import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.Spring
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.spring
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.slideInVertically
import androidx.compose.animation.slideOutVertically
import androidx.compose.animation.togetherWith
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.collectIsPressedAsState
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.material3.LocalTextStyle
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.PathMeasure
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp

@OptIn(ExperimentalSharedTransitionApi::class)
internal val LocalSharedTransitionScope = staticCompositionLocalOf<SharedTransitionScope?> { null }
internal val LocalAnimatedVisibilityScope = staticCompositionLocalOf<AnimatedVisibilityScope?> { null }

/** Centralized springs and motion policy matching DESIGN.md. */
internal object DeskMotion {
    fun <T> settleSpring() = spring<T>(
        dampingRatio = 0.78f,
        stiffness = 380f,
    )

    fun <T> arriveSpring() = spring<T>(
        dampingRatio = 0.72f,
        stiffness = 300f,
    )

    fun <T> reactSpring() = spring<T>(
        dampingRatio = Spring.DampingRatioNoBouncy,
        stiffness = 780f,
    )

    fun <T> bounceSpring() = spring<T>(
        dampingRatio = Spring.DampingRatioMediumBouncy,
        stiffness = 460f,
    )

    const val REDUCED_FADE_MS = 140
}

@Composable
internal fun rememberReducedMotion(): Boolean {
    val context = LocalContext.current
    return remember(context) {
        runCatching {
            Settings.Global.getFloat(
                context.contentResolver,
                Settings.Global.ANIMATOR_DURATION_SCALE,
                1f,
            ) == 0f
        }.getOrDefault(false)
    }
}

internal class DeskHaptics(private val view: View) {
    fun pickUp() {
        view.performHapticFeedback(HapticFeedbackConstants.LONG_PRESS)
    }

    fun hoverDevice() {
        view.performHapticFeedback(HapticFeedbackConstants.CLOCK_TICK)
    }

    fun drop() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            view.performHapticFeedback(HapticFeedbackConstants.GESTURE_END)
        } else {
            view.performHapticFeedback(HapticFeedbackConstants.VIRTUAL_KEY)
        }
    }

    fun done() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            view.performHapticFeedback(HapticFeedbackConstants.CONFIRM)
        } else {
            view.performHapticFeedback(HapticFeedbackConstants.VIRTUAL_KEY)
        }
    }

    fun error() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
            view.performHapticFeedback(HapticFeedbackConstants.REJECT)
        } else {
            view.performHapticFeedback(HapticFeedbackConstants.LONG_PRESS)
        }
    }
}

@Composable
internal fun rememberDeskHaptics(): DeskHaptics {
    val view = LocalView.current
    return remember(view) { DeskHaptics(view) }
}

/** Subtle press-in scale (<120ms reaction) using transform only. */
@Composable
internal fun Modifier.deskPressScale(
    interactionSource: MutableInteractionSource,
    pressedScale: Float = 0.965f,
): Modifier {
    val pressed by interactionSource.collectIsPressedAsState()
    val reduced = rememberReducedMotion()
    val scale by animateFloatAsState(
        targetValue = if (pressed) pressedScale else 1f,
        animationSpec = if (reduced) tween(60) else DeskMotion.reactSpring(),
        label = "press-scale",
    )
    return this.graphicsLayer {
        scaleX = scale
        scaleY = scale
    }
}

/**
 * One slow band of light traveling horizontally along the wall while MeDrop
 * looks for devices. Stops immediately when [active] is false or reduced
 * motion is enabled so zero animation runs when idle.
 */
@Composable
internal fun DeskScanBand(
    active: Boolean,
    modifier: Modifier = Modifier,
) {
    val palette = LocalDeskPalette.current
    val reduced = rememberReducedMotion()
    if (!active || reduced) return

    val transition = rememberInfiniteTransition(label = "desk-scan")
    val progress by transition.animateFloat(
        initialValue = -0.35f,
        targetValue = 1.35f,
        animationSpec = infiniteRepeatable(
            animation = tween(durationMillis = 4200, easing = LinearEasing),
            repeatMode = RepeatMode.Restart,
        ),
        label = "desk-scan-x",
    )

    Canvas(modifier.fillMaxSize().clearAndSetSemantics {}) {
        val bandWidth = size.width * 0.34f
        val centerX = size.width * progress
        val brush = Brush.horizontalGradient(
            colors = listOf(Color.Transparent, palette.scanBand, Color.Transparent),
            startX = centerX - bandWidth * 0.5f,
            endX = centerX + bandWidth * 0.5f,
        )
        drawRect(
            brush = brush,
            topLeft = Offset(centerX - bandWidth * 0.5f, 0f),
            size = androidx.compose.ui.geometry.Size(bandWidth, size.height),
        )
    }
}

/** Draws a calm single-stroke checkmark when a send completes. */
@Composable
internal fun AnimatedCheckmark(
    visible: Boolean,
    color: Color,
    size: Dp = 18.dp,
    modifier: Modifier = Modifier,
) {
    val reduced = rememberReducedMotion()
    val progress = remember { Animatable(if (visible && reduced) 1f else 0f) }
    LaunchedEffect(visible, reduced) {
        if (!visible) {
            progress.snapTo(0f)
        } else if (reduced) {
            progress.snapTo(1f)
        } else {
            progress.snapTo(0f)
            progress.animateTo(1f, animationSpec = tween(340, easing = FastOutSlowInEasing))
        }
    }
    if (!visible && progress.value <= 0f) return

    val fullPath = remember { Path() }
    val drawPath = remember { Path() }
    val measure = remember { PathMeasure() }

    Canvas(modifier.size(size).clearAndSetSemantics {}) {
        val s = this.size.minDimension / 24f
        fullPath.reset()
        fullPath.moveTo(5f * s, 12.5f * s)
        fullPath.lineTo(10f * s, 17.2f * s)
        fullPath.lineTo(19f * s, 7.2f * s)
        measure.setPath(fullPath, false)
        drawPath.reset()
        measure.getSegment(0f, measure.length * progress.value, drawPath, true)
        drawPath(
            path = drawPath,
            color = color,
            style = Stroke(
                width = 2.4f * s,
                cap = StrokeCap.Round,
                join = StrokeJoin.Round,
            ),
        )
    }
}

/**
 * Displays a 6-digit pairing code where each changed digit rolls vertically
 * into place with tabular figures so widths never jump.
 */
@Composable
internal fun RollingCodeText(
    code: String,
    color: Color,
    style: TextStyle = LocalTextStyle.current,
    modifier: Modifier = Modifier,
) {
    val reduced = rememberReducedMotion()
    val digits = formatCodeSlots(code)
    val tabularStyle = style.copy(
        fontSize = 38.sp,
        lineHeight = 46.sp,
        fontWeight = FontWeight.Medium,
        fontFeatureSettings = "tnum",
        color = color,
    )
    Row(
        modifier = modifier,
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.Center,
    ) {
        digits.forEachIndexed { index, digit ->
            if (index == 3) Spacer(Modifier.width(14.dp))
            Box(contentAlignment = Alignment.Center) {
                AnimatedContent(
                    targetState = digit,
                    transitionSpec = {
                        if (reduced) {
                            fadeIn(tween(DeskMotion.REDUCED_FADE_MS)) togetherWith
                                fadeOut(tween(DeskMotion.REDUCED_FADE_MS))
                        } else {
                            (slideInVertically(DeskMotion.settleSpring()) { it / 2 } + fadeIn(tween(140)))
                                .togetherWith(slideOutVertically(tween(110)) { -it / 2 } + fadeOut(tween(90)))
                                .using(SizeTransform(clip = false))
                        }
                    },
                    label = "code-digit-$index",
                ) { target ->
                    Text(target.toString(), style = tabularStyle)
                }
            }
        }
    }
}

@OptIn(ExperimentalSharedTransitionApi::class)
@Composable
internal fun ProvideSharedScopes(
    sharedTransitionScope: SharedTransitionScope?,
    animatedVisibilityScope: AnimatedVisibilityScope?,
    content: @Composable () -> Unit,
) {
    CompositionLocalProvider(
        LocalSharedTransitionScope provides sharedTransitionScope,
        LocalAnimatedVisibilityScope provides animatedVisibilityScope,
        content = content,
    )
}
