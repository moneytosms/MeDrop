package dev.deviceshare.android

import android.provider.Settings
import android.view.HapticFeedbackConstants
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.FastOutSlowInEasing
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalView
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.unit.dp

/**
 * Brief haptic tick and expanding ring from the top edge where phones meet.
 * Respects system reduced motion (ANIMATOR_DURATION_SCALE == 0).
 */
@Composable
internal fun TapRingOverlay(triggerId: Long) {
    if (triggerId <= 0L) return
    val context = LocalContext.current
    val view = LocalView.current
    val liveColor = LocalLiveColor.current
    val progress = remember(triggerId) { Animatable(0f) }
    val reducedMotion = remember(triggerId) {
        runCatching {
            Settings.Global.getFloat(context.contentResolver, Settings.Global.ANIMATOR_DURATION_SCALE, 1f) == 0f
        }.getOrDefault(false)
    }

    LaunchedEffect(triggerId) {
        runCatching { view.performHapticFeedback(HapticFeedbackConstants.CONTEXT_CLICK) }
        if (!reducedMotion) {
            progress.animateTo(
                targetValue = 1f,
                animationSpec = tween(durationMillis = 520, easing = FastOutSlowInEasing),
            )
        }
    }

    if (reducedMotion || progress.value >= 1f) return
    Canvas(Modifier.fillMaxSize().clearAndSetSemantics {}) {
        val t = progress.value
        val origin = Offset(size.width / 2f, 0f)
        val maxRadius = size.maxDimension * 0.55f
        val radius = maxRadius * t
        val alpha = (1f - t) * 0.55f
        drawCircle(
            color = liveColor.copy(alpha = alpha),
            radius = radius,
            center = origin,
            style = Stroke(width = (3.dp.toPx() * (1f - t * 0.6f))),
        )
        if (t > 0.14f) {
            val innerT = ((t - 0.14f) / 0.86f).coerceIn(0f, 1f)
            drawCircle(
                color = liveColor.copy(alpha = (1f - innerT) * 0.28f),
                radius = maxRadius * innerT * 0.72f,
                center = origin,
                style = Stroke(width = 1.5.dp.toPx()),
            )
        }
    }
}
