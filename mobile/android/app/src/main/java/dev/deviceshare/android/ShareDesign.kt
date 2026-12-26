package dev.deviceshare.android

import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Shapes
import androidx.compose.material3.Typography
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp

// Approved neutral palette: all color comes from device pictures.
// Green is reserved solely for "ready" and "sending".
private val LightCanvas = Color(0xFFF4F4F3)
private val LightSurface = Color(0xFFFFFFFF)
private val LightInk = Color(0xFF1A1A19)
private val LightMuted = Color(0xFF65655F)
private val LightLine = Color(0x141A1A19)
private val LightWell = Color(0xFFEBEBE9)
private val LightLive = Color(0xFF2C8A57)
private val LightError = Color(0xFFB3261E)

private val DarkCanvas = Color(0xFF161615)
private val DarkSurface = Color(0xFF222221)
private val DarkInk = Color(0xFFF0F0EE)
private val DarkMuted = Color(0xFF9D9D98)
private val DarkLine = Color(0x1CF0F0EE)
private val DarkWell = Color(0xFF2B2B29)
private val DarkLive = Color(0xFF5FC48C)
private val DarkError = Color(0xFFFFB3AD)

internal val LocalLiveColor = staticCompositionLocalOf { LightLive }
internal val LocalWellColor = staticCompositionLocalOf { LightWell }

private val NeutralTypography = Typography(
    displaySmall = TextStyle(fontSize = 28.sp, lineHeight = 32.sp, fontWeight = FontWeight.Medium),
    headlineSmall = TextStyle(fontSize = 22.sp, lineHeight = 28.sp, fontWeight = FontWeight.Medium),
    titleLarge = TextStyle(fontSize = 20.sp, lineHeight = 26.sp, fontWeight = FontWeight.Medium),
    titleMedium = TextStyle(fontSize = 16.sp, lineHeight = 22.sp, fontWeight = FontWeight.Medium),
    titleSmall = TextStyle(fontSize = 15.sp, lineHeight = 20.sp, fontWeight = FontWeight.Medium),
    bodyLarge = TextStyle(fontSize = 15.sp, lineHeight = 22.sp, fontWeight = FontWeight.Normal),
    bodyMedium = TextStyle(fontSize = 14.sp, lineHeight = 20.sp, fontWeight = FontWeight.Normal),
    bodySmall = TextStyle(fontSize = 13.sp, lineHeight = 18.sp, fontWeight = FontWeight.Normal),
    labelLarge = TextStyle(fontSize = 14.sp, lineHeight = 20.sp, fontWeight = FontWeight.Medium),
    labelMedium = TextStyle(fontSize = 13.sp, lineHeight = 16.sp, fontWeight = FontWeight.Normal),
    labelSmall = TextStyle(fontSize = 12.sp, lineHeight = 16.sp, fontWeight = FontWeight.Normal),
)

@Composable
internal fun DeviceShareTheme(darkTheme: Boolean = isSystemInDarkTheme(), content: @Composable () -> Unit) {
    val colors = if (darkTheme) {
        darkColorScheme(
            primary = DarkInk,
            onPrimary = DarkCanvas,
            primaryContainer = DarkWell,
            onPrimaryContainer = DarkInk,
            secondary = DarkMuted,
            onSecondary = DarkCanvas,
            secondaryContainer = DarkWell,
            onSecondaryContainer = DarkInk,
            background = DarkCanvas,
            onBackground = DarkInk,
            surface = DarkSurface,
            onSurface = DarkInk,
            surfaceVariant = DarkWell,
            surfaceContainerHighest = DarkWell,
            onSurfaceVariant = DarkMuted,
            outline = DarkMuted,
            outlineVariant = DarkLine,
            error = DarkError,
        )
    } else {
        lightColorScheme(
            primary = LightInk,
            onPrimary = LightSurface,
            primaryContainer = LightWell,
            onPrimaryContainer = LightInk,
            secondary = LightMuted,
            onSecondary = LightSurface,
            secondaryContainer = LightWell,
            onSecondaryContainer = LightInk,
            background = LightCanvas,
            onBackground = LightInk,
            surface = LightSurface,
            onSurface = LightInk,
            surfaceVariant = LightWell,
            surfaceContainerHighest = LightWell,
            onSurfaceVariant = LightMuted,
            outline = LightMuted,
            outlineVariant = LightLine,
            error = LightError,
        )
    }
    CompositionLocalProvider(
        LocalLiveColor provides if (darkTheme) DarkLive else LightLive,
        LocalWellColor provides if (darkTheme) DarkWell else LightWell,
    ) {
        MaterialTheme(
            colorScheme = colors,
            typography = NeutralTypography,
            shapes = Shapes(
                small = RoundedCornerShape(8.dp),
                medium = RoundedCornerShape(12.dp),
                large = RoundedCornerShape(16.dp),
                extraLarge = RoundedCornerShape(20.dp),
            ),
            content = content,
        )
    }
}

@Composable
internal fun brandMarkPainter() = painterResource(R.drawable.ic_medrop_mark)

@Composable
internal fun brandAppName() = stringResource(R.string.app_name)
