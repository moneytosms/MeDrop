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
import dev.deviceshare.android.desk.DarkDeskPalette
import dev.deviceshare.android.desk.DeskColors
import dev.deviceshare.android.desk.LightDeskPalette
import dev.deviceshare.android.desk.LocalDeskPalette

// Desk palette from DESIGN.md: all color comes from device pictures and files.
// Green is reserved solely for "ready" and "sending".
private val LightCanvas = Color(DeskColors.LIGHT_WALL_BOTTOM)
private val LightSurface = Color(0xFFFBFBF8)
private val LightInk = Color(DeskColors.LIGHT_TEXT)
private val LightMuted = Color(DeskColors.LIGHT_MUTED)
private val LightLine = Color(0x1C171715)
private val LightWell = Color(0xFFE5E3DD)
private val LightLive = Color(DeskColors.LIGHT_LIVE)
private val LightError = Color(DeskColors.LIGHT_ERROR)

private val DarkCanvas = Color(DeskColors.DARK_WALL_TOP)
private val DarkSurface = Color(0xFF21201E)
private val DarkInk = Color(DeskColors.DARK_TEXT)
private val DarkMuted = Color(DeskColors.DARK_MUTED)
private val DarkLine = Color(0x22F1F0EC)
private val DarkWell = Color(0xFF2B2926)
private val DarkLive = Color(DeskColors.DARK_LIVE)
private val DarkError = Color(DeskColors.DARK_ERROR)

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
            // Dialogs and menus, which otherwise take Material's own tint.
            surfaceContainerLow = DarkSurface,
            surfaceContainer = DarkSurface,
            surfaceContainerHigh = DarkSurface,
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
            // Dialogs and menus, which otherwise take Material's own tint.
            surfaceContainerLow = LightSurface,
            surfaceContainer = LightSurface,
            surfaceContainerHigh = LightSurface,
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
        LocalDeskPalette provides if (darkTheme) DarkDeskPalette else LightDeskPalette,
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
