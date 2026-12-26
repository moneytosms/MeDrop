package dev.deviceshare.android

import android.graphics.Bitmap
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
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp

private val BezelColor = Color(0xFF0E0E0D)
private val LaptopBaseLight = Color(0xFFC8C8C4)
private val LaptopBaseDark = Color(0xFF565652)

/**
 * Draws a phone, portrait tablet (3:4, thin even bezel, slightly shorter than a phone),
 * or laptop frame whose screen displays the device picture (or a neutral screen with the
 * first letter when no picture is available).
 */
@Composable
internal fun DeviceFrame(
    name: String,
    form: DeviceForm,
    picture: Bitmap?,
    modifier: Modifier = Modifier,
    height: Dp = 96.dp,
    large: Boolean = false,
) {
    val scheme = MaterialTheme.colorScheme
    val well = LocalWellColor.current
    val letterSize = if (large) 48.sp else 24.sp

    when (form) {
        DeviceForm.Phone -> {
            val bezelWidth = if (large) 5.dp else 2.5.dp
            val screenCorner = if (large) 20.dp else 9.dp
            val outerCorner = screenCorner + bezelWidth
            Box(
                modifier = modifier
                    .height(height)
                    .aspectRatio(0.49f)
                    .clip(RoundedCornerShape(outerCorner))
                    .background(BezelColor)
                    .padding(bezelWidth),
                contentAlignment = Alignment.Center,
            ) {
                DeviceScreenContent(name, picture, well, scheme.onSurfaceVariant, screenCorner, letterSize)
            }
        }
        DeviceForm.Tablet -> {
            val bezelWidth = if (large) 4.dp else 2.5.dp
            val screenCorner = if (large) 14.dp else 8.dp
            val outerCorner = screenCorner + bezelWidth
            Box(
                modifier = modifier
                    .height(height * 0.90f)
                    .aspectRatio(0.75f)
                    .clip(RoundedCornerShape(outerCorner))
                    .background(BezelColor)
                    .padding(bezelWidth),
                contentAlignment = Alignment.Center,
            ) {
                DeviceScreenContent(name, picture, well, scheme.onSurfaceVariant, screenCorner, letterSize)
            }
        }
        DeviceForm.Computer -> {
            val bezelWidth = if (large) 5.dp else 3.dp
            val screenCorner = if (large) 12.dp else 6.dp
            val outerCorner = screenCorner + bezelWidth
            val baseColor = if (scheme.background.red < 0.5f) LaptopBaseDark else LaptopBaseLight
            val screenHeight = height * 0.90f
            val lidWidth = screenHeight * 1.48f
            val baseWidth = lidWidth * 1.12f
            val baseHeight = if (large) 6.dp else 4.dp
            Column(
                modifier = modifier,
                horizontalAlignment = Alignment.CenterHorizontally,
            ) {
                Box(
                    Modifier
                        .width(lidWidth)
                        .height(screenHeight)
                        .clip(RoundedCornerShape(outerCorner))
                        .background(BezelColor)
                        .border(0.5.dp, Color(0x28FFFFFF), RoundedCornerShape(outerCorner))
                        .padding(bezelWidth),
                    contentAlignment = Alignment.Center,
                ) {
                    DeviceScreenContent(name, picture, well, scheme.onSurfaceVariant, screenCorner, letterSize)
                }
                Box(
                    Modifier
                        .padding(top = 2.dp)
                        .width(baseWidth)
                        .height(baseHeight)
                        .clip(RoundedCornerShape(bottomStart = baseHeight, bottomEnd = baseHeight))
                        .background(baseColor),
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
    letterSize: androidx.compose.ui.unit.TextUnit,
) {
    Box(
        Modifier
            .fillMaxSize()
            .clip(RoundedCornerShape(screenCorner))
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
}
