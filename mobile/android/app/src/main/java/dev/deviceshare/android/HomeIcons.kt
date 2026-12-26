package dev.deviceshare.android

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.layout.size
import androidx.compose.material3.MaterialTheme
import androidx.compose.runtime.Composable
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
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp

internal enum class HomeIconKind {
    Computer, Phone, File, Folder, Photo, Text, Link, Settings, Plus, Close, Check, Back, Edit, Clipboard, Copy, Trash,
}

@Composable
internal fun HomeIcon(
    kind: HomeIconKind,
    size: Dp = 18.dp,
    tint: Color = MaterialTheme.colorScheme.onSurface,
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
            HomeIconKind.Photo -> {
                drawRoundRect(tint, p(3f, 5f), Size(18f * s, 14f * s), CornerRadius(2f * s), style = stroke)
                drawCircle(tint, 1.8f * s, p(8.5f, 10f), style = stroke)
                val path = Path().apply {
                    moveTo(3.5f * s, 16.5f * s)
                    lineTo(9f * s, 12f * s)
                    lineTo(13.5f * s, 16f * s)
                    lineTo(16.5f * s, 13.5f * s)
                    lineTo(20.5f * s, 17f * s)
                }
                drawPath(path, tint, style = stroke)
            }
            HomeIconKind.Text -> {
                line(6f, 6f, 18f, 6f)
                line(12f, 6f, 12f, 18f)
                line(9.5f, 18f, 14.5f, 18f)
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
            HomeIconKind.Back -> {
                val path = Path().apply {
                    moveTo(15f * s, 6f * s)
                    lineTo(9f * s, 12f * s)
                    lineTo(15f * s, 18f * s)
                }
                drawPath(path, tint, style = stroke)
            }
            HomeIconKind.Edit -> {
                val path = Path().apply {
                    moveTo(15.5f * s, 4.5f * s)
                    lineTo(19.5f * s, 8.5f * s)
                    lineTo(9f * s, 19f * s)
                    lineTo(5f * s, 19f * s)
                    lineTo(5f * s, 15f * s)
                    close()
                }
                drawPath(path, tint, style = stroke)
            }
            HomeIconKind.Clipboard, HomeIconKind.Copy -> {
                drawRoundRect(tint, p(6f, 6f), Size(12f * s, 15f * s), CornerRadius(2f * s), style = stroke)
                drawRoundRect(tint, p(9f, 3f), Size(6f * s, 3f * s), CornerRadius(1f * s), style = stroke)
            }
            HomeIconKind.Trash -> {
                line(5f, 7f, 19f, 7f)
                line(9f, 7f, 9f, 4f)
                line(9f, 4f, 15f, 4f)
                line(15f, 4f, 15f, 7f)
                val body = Path().apply {
                    moveTo(7f * s, 7f * s)
                    lineTo(8f * s, 20f * s)
                    lineTo(16f * s, 20f * s)
                    lineTo(17f * s, 7f * s)
                }
                drawPath(body, tint, style = stroke)
            }
        }
    }
}
