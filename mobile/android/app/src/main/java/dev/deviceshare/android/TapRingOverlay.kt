package dev.deviceshare.android

import android.nfc.NfcAdapter
import android.os.Build
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.FastOutSlowInEasing
import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.wrapContentWidth
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.unit.dp
import dev.deviceshare.android.desk.LocalDeskPalette
import dev.deviceshare.android.desk.rememberDeskHaptics
import dev.deviceshare.android.desk.rememberReducedMotion

/**
 * Where this phone's NFC antenna is, as a fraction of the screen. Android 14
 * and later report it; before that it is assumed to be near the top.
 */
@Composable
internal fun rememberTapSpot(): Offset {
    val context = LocalContext.current
    return remember {
        val reported = if (Build.VERSION.SDK_INT >= 34) {
            runCatching {
                val info = NfcAdapter.getDefaultAdapter(context)?.nfcAntennaInfo
                val antenna = info?.availableNfcAntennas?.firstOrNull()
                if (info == null || antenna == null || info.deviceWidth <= 0 || info.deviceHeight <= 0) {
                    null
                } else {
                    Offset(
                        (antenna.locationX.toFloat() / info.deviceWidth).coerceIn(0.2f, 0.8f),
                        (antenna.locationY.toFloat() / info.deviceHeight).coerceIn(0.1f, 0.85f),
                    )
                }
            }.getOrNull()
        } else {
            null
        }
        reported ?: Offset(0.5f, 0.2f)
    }
}

/**
 * Rings drawing in to the spot where the other phone goes, while something is
 * waiting to be sent. It takes no touches, so the devices underneath still work.
 */
@Composable
internal fun TapGuide(visible: Boolean, note: String) {
    if (!visible) return
    val palette = LocalDeskPalette.current
    val spot = rememberTapSpot()
    val still = rememberReducedMotion()
    val phase by rememberInfiniteTransition(label = "tap-guide").animateFloat(
        initialValue = 0f,
        targetValue = 1f,
        animationSpec = infiniteRepeatable(tween(2200, easing = LinearEasing), RepeatMode.Restart),
        label = "tap-guide-phase",
    )
    BoxWithConstraints(Modifier.fillMaxSize()) {
        Canvas(Modifier.fillMaxSize().clearAndSetSemantics {}) {
            val center = Offset(size.width * spot.x, size.height * spot.y)
            val reach = 96.dp.toPx()
            val core = 14.dp.toPx()
            drawCircle(
                brush = Brush.radialGradient(
                    listOf(palette.live.copy(alpha = 0.22f), palette.live.copy(alpha = 0f)),
                    center = center,
                    radius = reach,
                ),
                radius = reach,
                center = center,
            )
            for (i in 0 until 3) {
                val t = if (still) (i + 1) / 3.5f else (phase + i / 3f) % 1f
                drawCircle(
                    color = palette.live.copy(alpha = if (still) 0.3f else t * (1f - t) * 2.2f),
                    radius = core + (reach - core) * (1f - t),
                    center = center,
                    style = Stroke(width = 2.dp.toPx()),
                )
            }
            drawCircle(color = palette.live.copy(alpha = 0.85f), radius = core, center = center)
        }
        Text(
            text = note,
            style = MaterialTheme.typography.labelMedium,
            color = palette.ink,
            modifier = Modifier
                .offset(y = maxHeight * spot.y + 104.dp)
                .fillMaxWidth()
                .wrapContentWidth()
                .background(palette.pillBg, RoundedCornerShape(50))
                .padding(horizontal = 14.dp, vertical = 8.dp),
        )
    }
}

/** A haptic tick and a burst of light from the spot where the phones met. */
@Composable
internal fun TapRingOverlay(triggerId: Long) {
    if (triggerId <= 0L) return
    val palette = LocalDeskPalette.current
    val haptics = rememberDeskHaptics()
    val reducedMotion = rememberReducedMotion()
    val spot = rememberTapSpot()
    val progress = remember(triggerId) { Animatable(0f) }

    LaunchedEffect(triggerId, reducedMotion) {
        haptics.drop()
        if (!reducedMotion) {
            progress.animateTo(
                targetValue = 1f,
                animationSpec = tween(durationMillis = 1100, easing = FastOutSlowInEasing),
            )
        }
    }

    if (reducedMotion || progress.value >= 1f) return
    Canvas(Modifier.fillMaxSize().clearAndSetSemantics {}) {
        val t = progress.value
        val center = Offset(size.width * spot.x, size.height * spot.y)
        val far = size.maxDimension * 1.15f
        val glow = (far * t).coerceAtLeast(1f)
        // A soft flood of light with a bright leading edge, fading as it spreads.
        drawCircle(
            brush = Brush.radialGradient(
                0f to palette.live.copy(alpha = 0f),
                0.72f to palette.live.copy(alpha = 0.34f * (1f - t)),
                0.94f to palette.live.copy(alpha = 0.7f * (1f - t)),
                1f to palette.live.copy(alpha = 0f),
                center = center,
                radius = glow,
            ),
            radius = glow,
            center = center,
        )
        for (i in 0 until 3) {
            val ring = ((t - i * 0.12f) / (1f - i * 0.12f)).coerceIn(0f, 1f)
            if (ring <= 0f) continue
            drawCircle(
                color = palette.live.copy(alpha = (1f - ring) * 0.55f),
                radius = far * 0.6f * ring,
                center = center,
                style = Stroke(width = (4.dp.toPx() * (1f - ring * 0.7f))),
            )
        }
    }
}
