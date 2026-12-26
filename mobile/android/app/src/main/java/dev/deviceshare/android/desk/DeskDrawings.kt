package dev.deviceshare.android.desk

import android.graphics.Bitmap
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import com.google.zxing.BarcodeFormat
import com.google.zxing.qrcode.QRCodeWriter

/**
 * Quiet geometric drawings for the three Settings visibility choices:
 * - "everyone": open radiating arcs around a device dot
 * - "mine": two paired device outlines close together
 * - "off": quiet crossed-out circle
 */
@Composable
internal fun VisibilityDrawing(
    mode: String,
    tint: Color,
    accent: Color,
    size: Dp = 44.dp,
    modifier: Modifier = Modifier,
) {
    Canvas(modifier.size(size).clearAndSetSemantics {}) {
        val s = this.size.minDimension / 44f
        val stroke = Stroke(width = 1.8f * s, cap = StrokeCap.Round)
        val center = Offset(22f * s, 22f * s)
        when (mode) {
            "everyone" -> {
                drawCircle(tint.copy(alpha = 0.25f), 16f * s, center, style = stroke)
                drawCircle(tint.copy(alpha = 0.45f), 10.5f * s, center, style = stroke)
                drawCircle(accent, 4.5f * s, center)
            }
            "mine" -> {
                // Distinct phone beside a small laptop silhouette (no overlapping domino look).
                drawRoundRect(
                    color = tint,
                    topLeft = Offset(7f * s, 13f * s),
                    size = Size(10f * s, 18f * s),
                    cornerRadius = CornerRadius(2.5f * s),
                    style = stroke,
                )
                drawCircle(accent, 1.8f * s, Offset(12f * s, 27.5f * s))
                drawRoundRect(
                    color = tint,
                    topLeft = Offset(20.5f * s, 16f * s),
                    size = Size(15.5f * s, 11.5f * s),
                    cornerRadius = CornerRadius(2f * s),
                    style = stroke,
                )
                drawLine(
                    color = tint,
                    start = Offset(18.5f * s, 30.5f * s),
                    end = Offset(38f * s, 30.5f * s),
                    strokeWidth = 2f * s,
                    cap = StrokeCap.Round,
                )
                drawCircle(accent, 1.8f * s, Offset(28.25f * s, 21.75f * s))
            }
            else -> {
                drawCircle(tint.copy(alpha = 0.65f), 13f * s, center, style = stroke)
                drawLine(
                    color = tint.copy(alpha = 0.75f),
                    start = Offset(13f * s, 31f * s),
                    end = Offset(31f * s, 13f * s),
                    strokeWidth = 1.8f * s,
                    cap = StrokeCap.Round,
                )
            }
        }
    }
}

/** Renders a URL or card string into a crisp local QR bitmap using ZXing. */
internal fun encodeLocalQrBitmap(text: String, sizePx: Int = 512): Bitmap? {
    if (text.isBlank() || text.length > 1024) return null
    return runCatching {
        val matrix = QRCodeWriter().encode(text, BarcodeFormat.QR_CODE, sizePx, sizePx)
        val pixels = IntArray(matrix.width * matrix.height) { idx ->
            if (matrix[idx % matrix.width, idx / matrix.width]) 0xFF171715.toInt() else 0xFFFFFFFF.toInt()
        }
        Bitmap.createBitmap(pixels, matrix.width, matrix.height, Bitmap.Config.ARGB_8888)
    }.getOrNull()
}
