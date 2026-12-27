package dev.deviceshare.android

import android.graphics.Bitmap
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.TextUnit
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp

private val BezelBrush = Brush.linearGradient(
    colors = listOf(Color(0xFF4B4B49), Color(0xFF141413), Color(0xFF0A0A09), Color(0xFF3A3A38)),
)
private val BezelEdge = Color(0x36FFFFFF)
private val LaptopBaseBrush = Brush.verticalGradient(
    colors = listOf(Color(0xFFE6E4DF), Color(0xFF9C9A95), Color(0xFF7D7B77)),
)
private val ScreenOffColor = Color(0xFF111110)

/**
 * Draws a crafted phone, portrait tablet (3:4), or laptop frame with metal
 * bevel highlight, diagonal glass sheen, optional screen-wake opacity, and
 * optional drop ripple ring matching the Desk direction in DESIGN.md.
 */
@Composable
internal fun DeviceFrame(
    name: String,
    form: DeviceForm,
    picture: Bitmap?,
    modifier: Modifier = Modifier,
    height: Dp = 96.dp,
    maxWidth: Dp = Dp.Unspecified,
    large: Boolean = false,
    screenLit: Float = 1f,
    rippleProgress: Float = 0f,
) {
    val scheme = MaterialTheme.colorScheme
    val well = LocalWellColor.current
    val letterSize = if (large) 48.sp else 24.sp

    when (form) {
        DeviceForm.Phone -> {
            val bezelWidth = if (large) 5.dp else 3.dp
            val screenCorner = if (large) 20.dp else 10.dp
            val outerCorner = screenCorner + bezelWidth
            Box(
                modifier = modifier
                    .height(height)
                    .aspectRatio(0.495f)
                    .clip(RoundedCornerShape(outerCorner))
                    .background(BezelBrush)
                    .border(0.75.dp, BezelEdge, RoundedCornerShape(outerCorner))
                    .padding(bezelWidth),
                contentAlignment = Alignment.Center,
            ) {
                DeviceScreenContent(name, picture, well, scheme.onSurfaceVariant, screenCorner, letterSize, screenLit, rippleProgress)
            }
        }
        DeviceForm.Tablet -> {
            val bezelWidth = if (large) 4.5.dp else 3.dp
            val screenCorner = if (large) 14.dp else 9.dp
            val outerCorner = screenCorner + bezelWidth
            val maxHFromW = if (maxWidth != Dp.Unspecified) (maxWidth / 0.76f) else height
            val tabletHeight = minOf(height * 0.92f, maxHFromW)
            Box(
                modifier = modifier
                    .height(tabletHeight)
                    .aspectRatio(0.76f)
                    .clip(RoundedCornerShape(outerCorner))
                    .background(BezelBrush)
                    .border(0.75.dp, BezelEdge, RoundedCornerShape(outerCorner))
                    .padding(bezelWidth),
                contentAlignment = Alignment.Center,
            ) {
                DeviceScreenContent(name, picture, well, scheme.onSurfaceVariant, screenCorner, letterSize, screenLit, rippleProgress)
            }
        }
        DeviceForm.Desktop, DeviceForm.Server, DeviceForm.Nas, DeviceForm.Pi -> {
            val corner = if (form == DeviceForm.Pi) 4.dp else if (large) 16.dp else 9.dp
            val boxHeight = height * when (form) {
                DeviceForm.Server -> 0.95f
                DeviceForm.Nas -> 0.68f
                DeviceForm.Desktop -> 0.42f
                else -> 0.36f
            }
            val ratio = when (form) {
                DeviceForm.Server -> 0.6f
                DeviceForm.Nas -> 1.23f
                DeviceForm.Desktop -> 2.6f
                else -> 2.5f
            }
            val boxWidth = if (maxWidth != Dp.Unspecified) minOf(boxHeight * ratio, maxWidth) else boxHeight * ratio
            Box(modifier = modifier.height(height), contentAlignment = Alignment.BottomCenter) {
                Box(
                    Modifier
                        .width(boxWidth)
                        .height(boxHeight)
                        .clip(RoundedCornerShape(corner))
                        .background(BezelBrush)
                        .border(0.75.dp, BezelEdge, RoundedCornerShape(corner))
                        .padding(start = 3.dp, top = 3.dp, end = 3.dp, bottom = if (form == DeviceForm.Server) 14.dp else 7.dp),
                    contentAlignment = Alignment.Center,
                ) {
                    DeviceScreenContent(name, picture, well, scheme.onSurfaceVariant, corner, letterSize, screenLit, rippleProgress)
                }
            }
        }
        DeviceForm.Computer -> {
            val bezelWidth = if (large) 5.dp else 3.dp
            val screenCorner = if (large) 10.dp else 6.dp
            val outerCorner = RoundedCornerShape(
                topStart = screenCorner + bezelWidth,
                topEnd = screenCorner + bezelWidth,
                bottomStart = 4.dp,
                bottomEnd = 4.dp,
            )
            // Keep a true 1.54:1 wide laptop aspect ratio even inside narrow phone slots.
            val maxScreenHFromW = if (maxWidth != Dp.Unspecified) {
                (maxWidth / 1.16f) / 1.54f
            } else {
                height * 0.84f
            }
            val screenHeight = minOf(height * 0.84f, maxScreenHFromW).coerceAtLeast(36.dp)
            val lidWidth = screenHeight * 1.54f
            val baseWidth = lidWidth * 1.16f
            val baseHeight = if (large) 8.dp else 6.dp
            Column(
                modifier = modifier,
                horizontalAlignment = Alignment.CenterHorizontally,
            ) {
                Box(
                    Modifier
                        .width(lidWidth)
                        .height(screenHeight)
                        .clip(outerCorner)
                        .background(BezelBrush)
                        .border(0.75.dp, BezelEdge, outerCorner)
                        .padding(bezelWidth),
                    contentAlignment = Alignment.Center,
                ) {
                    DeviceScreenContent(name, picture, well, scheme.onSurfaceVariant, screenCorner, letterSize, screenLit, rippleProgress)
                }
                Box(
                    Modifier
                        .width(baseWidth)
                        .height(baseHeight)
                        .clip(
                            RoundedCornerShape(
                                topStart = 2.dp,
                                topEnd = 2.dp,
                                bottomStart = baseHeight,
                                bottomEnd = baseHeight,
                            ),
                        )
                        .background(LaptopBaseBrush),
                )
            }
        }
    }
}

@Composable
private fun DeviceScreenContent(
    name: String,
    picture: Bitmap?,
    well: Color,
    muted: Color,
    screenCorner: Dp,
    letterSize: TextUnit,
    screenLit: Float,
    rippleProgress: Float,
) {
    val lit = screenLit.coerceIn(0f, 1f)
    Box(
        Modifier
            .fillMaxSize()
            .clip(RoundedCornerShape(screenCorner))
            .background(ScreenOffColor),
        contentAlignment = Alignment.Center,
    ) {
        Box(
            Modifier
                .fillMaxSize()
                .graphicsLayer { alpha = lit }
                .background(well),
            contentAlignment = Alignment.Center,
        ) {
            if (picture != null) {
                Image(
                    bitmap = picture.asImageBitmap(),
                    contentDescription = null,
                    contentScale = ContentScale.Crop,
                    modifier = Modifier.fillMaxSize(),
                )
            } else {
                Text(
                    text = firstInitial(name),
                    fontSize = letterSize,
                    fontWeight = FontWeight.Medium,
                    color = muted,
                )
            }
        }

        // Diagonal soft glass sheen across the screen.
        Canvas(Modifier.fillMaxSize().clearAndSetSemantics {}) {
            val w = size.width
            val h = size.height
            val sheen = Path().apply {
                moveTo(0f, 0f)
                lineTo(w * 0.62f, 0f)
                lineTo(w * 0.14f, h)
                lineTo(0f, h)
                close()
            }
            drawPath(
                path = sheen,
                brush = Brush.linearGradient(
                    colors = listOf(Color(0x38FFFFFF), Color(0x0DFFFFFF), Color.Transparent),
                    start = Offset.Zero,
                    end = Offset(w * 0.56f, h * 0.72f),
                ),
            )
            if (rippleProgress > 0f && rippleProgress < 1f) {
                val radius = size.maxDimension * (0.12f + rippleProgress * 1.15f)
                val alpha = (1f - rippleProgress) * 0.8f
                drawCircle(
                    brush = Brush.radialGradient(
                        colors = listOf(
                            Color.White.copy(alpha = alpha),
                            Color.Transparent,
                        ),
                        center = Offset(w * 0.5f, h * 0.5f),
                        radius = radius,
                    ),
                    radius = radius,
                    center = Offset(w * 0.5f, h * 0.5f),
                )
            }
        }
    }
}
