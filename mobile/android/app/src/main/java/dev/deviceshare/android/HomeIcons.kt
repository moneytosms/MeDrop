package dev.deviceshare.android

import androidx.compose.animation.core.CubicBezierEasing
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp

internal val CalmEasing = CubicBezierEasing(0.22f, 1f, 0.36f, 1f)

internal enum class HomeIconKind {
    Computer, Phone, File, Folder, Text, Link, Settings, Plus, Close, Check,
}

@Composable
internal fun HomeIcon(
    kind: HomeIconKind,
    size: Dp = 18.dp,
    tint: Color = LocalContentColorOrInk(),
) {
    Canvas(Modifier.size(size).clearAndSetSemantics {}) {
        val s = this.size.minDimension / 24f
        val stroke = Stroke(width = 1.5f * s, cap = StrokeCap.Round, join = StrokeJoin.Round)
        fun p(x: Float, y: Float) = Offset(x * s, y * s)
        fun line(x1: Float, y1: Float, x2: Float, y2: Float) {
            drawLine(tint, p(x1, y1), p(x2, y2), strokeWidth = stroke.width, cap = StrokeCap.Round)
        }
        when (kind) {
            HomeIconKind.Computer -> {
                drawRoundRect(tint, p(4f, 5f), Size(16f * s, 11f * s), CornerRadius(1.5f * s), style = stroke)
                line(2f, 19f, 22f, 19f)
            }
            HomeIconKind.Phone -> {
                drawRoundRect(tint, p(7f, 3f), Size(10f * s, 18f * s), CornerRadius(2f * s), style = stroke)
                line(11f, 18f, 13f, 18f)
            }
            HomeIconKind.File -> {
                val path = Path().apply {
                    moveTo(7f * s, 3f * s)
                    lineTo(14f * s, 3f * s)
                    lineTo(18f * s, 7f * s)
                    lineTo(18f * s, 21f * s)
                    lineTo(7f * s, 21f * s)
                    close()
                }
                drawPath(path, tint, style = stroke)
                val fold = Path().apply {
                    moveTo(14f * s, 3f * s)
                    lineTo(14f * s, 7f * s)
                    lineTo(18f * s, 7f * s)
                }
                drawPath(fold, tint, style = stroke)
            }
            HomeIconKind.Folder -> {
                val path = Path().apply {
                    moveTo(3f * s, 7.5f * s)
                    quadraticTo(3f * s, 6f * s, 4.5f * s, 6f * s)
                    lineTo(9f * s, 6f * s)
                    lineTo(11f * s, 8.5f * s)
                    lineTo(19.5f * s, 8.5f * s)
                    quadraticTo(21f * s, 8.5f * s, 21f * s, 10f * s)
                    lineTo(21f * s, 17.5f * s)
                    quadraticTo(21f * s, 19f * s, 19.5f * s, 19f * s)
                    lineTo(4.5f * s, 19f * s)
                    quadraticTo(3f * s, 19f * s, 3f * s, 17.5f * s)
                    close()
                }
                drawPath(path, tint, style = stroke)
            }
            HomeIconKind.Text -> {
                line(5f, 6f, 19f, 6f)
                line(5f, 12f, 19f, 12f)
                line(5f, 18f, 13f, 18f)
            }
            HomeIconKind.Link -> {
                val left = Path().apply {
                    moveTo(10f * s, 14f * s)
                    lineTo(7f * s, 17f * s)
                    quadraticTo(4f * s, 17f * s, 4f * s, 14f * s)
                    lineTo(7f * s, 11f * s)
                    quadraticTo(10f * s, 8f * s, 13f * s, 11f * s)
                }
                val right = Path().apply {
                    moveTo(14f * s, 10f * s)
                    lineTo(17f * s, 7f * s)
                    quadraticTo(20f * s, 7f * s, 20f * s, 10f * s)
                    lineTo(17f * s, 13f * s)
                    quadraticTo(14f * s, 16f * s, 11f * s, 13f * s)
                }
                drawPath(left, tint, style = stroke)
                drawPath(right, tint, style = stroke)
            }
            HomeIconKind.Settings -> {
                line(4f, 8f, 13f, 8f)
                line(17f, 8f, 20f, 8f)
                line(4f, 16f, 7f, 16f)
                line(11f, 16f, 20f, 16f)
                drawCircle(tint, 2f * s, p(15f, 8f), style = stroke)
                drawCircle(tint, 2f * s, p(9f, 16f), style = stroke)
            }
            HomeIconKind.Plus -> {
                line(12f, 5f, 12f, 19f)
                line(5f, 12f, 19f, 12f)
            }
            HomeIconKind.Close -> {
                line(7f, 7f, 17f, 17f)
                line(17f, 7f, 7f, 17f)
            }
            HomeIconKind.Check -> {
                val path = Path().apply {
                    moveTo(6f * s, 12.5f * s)
                    lineTo(10f * s, 16.5f * s)
                    lineTo(18f * s, 7.5f * s)
                }
                drawPath(path, tint, style = stroke)
            }
        }
    }
}

@Composable
private fun LocalContentColorOrInk(): Color = MaterialTheme.colorScheme.onSurface

/**
 * Circular avatar with optional progress ring. The ring closes (1f) and turns
 * into a check mark only when the receiver has verified and kept the transfer.
 */
@Composable
internal fun DeviceAvatar(
    name: String,
    icon: HomeIconKind? = null,
    progress: Float? = null,
    size: Dp = 48.dp,
    alpha: Float = 1f,
) {
    val scheme = MaterialTheme.colorScheme
    val done = progress != null && progress >= 1f
    val targetSweep = (progress ?: 0f).coerceIn(0f, 1f) * 360f
    val animatedSweep by animateFloatAsState(
        targetValue = targetSweep,
        animationSpec = tween(durationMillis = 300, easing = CalmEasing),
        label = "ring-sweep",
    )
    val contentTint = (if (done) scheme.primary else scheme.onSurface).copy(alpha = alpha)
    Box(Modifier.size(size), contentAlignment = Alignment.Center) {
        Surface(
            modifier = Modifier.size(size),
            shape = CircleShape,
            color = scheme.background.copy(alpha = alpha),
            border = BorderStroke(1.dp, scheme.outlineVariant),
        ) {
            Box(contentAlignment = Alignment.Center) {
                when {
                    done -> HomeIcon(HomeIconKind.Check, size = size / 2, tint = contentTint)
                    icon != null -> HomeIcon(icon, size = size / 2, tint = contentTint)
                    else -> Text(
                        text = firstInitial(name),
                        fontSize = (size.value * 0.4f).sp,
                        fontWeight = FontWeight.Medium,
                        color = contentTint,
                    )
                }
            }
        }
        if (progress != null) {
            val accent = scheme.primary
            Canvas(Modifier.size(size).clearAndSetSemantics {}) {
                val strokeWidth = 3.dp.toPx()
                val inset = strokeWidth / 2f
                drawArc(
                    color = accent,
                    startAngle = -90f,
                    sweepAngle = animatedSweep,
                    useCenter = false,
                    topLeft = Offset(inset, inset),
                    size = Size(this.size.width - strokeWidth, this.size.height - strokeWidth),
                    style = Stroke(width = strokeWidth, cap = StrokeCap.Round),
                )
            }
        }
    }
}
