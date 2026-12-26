package dev.deviceshare.android.desk

import android.graphics.Bitmap
import android.util.LruCache
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.graphics.Color

@Immutable
internal data class DeskPalette(
    val dark: Boolean,
    val wallTop: Color,
    val wallBottom: Color,
    val deskTop: Color,
    val deskBottom: Color,
    val deskEdge: Color,
    val ink: Color,
    val muted: Color,
    val live: Color,
    val error: Color,
    val pillBg: Color,
    val pillEdge: Color,
    val pillShadow: Color,
    val hairline: Color,
    val cardSurface: Color,
    val well: Color,
    val paper: Color,
    val note: Color,
    val scanBand: Color,
    val neutralGlow: Color,
    val glowAlphaBase: Float,
    val glowAlphaActive: Float,
    val reflectionAlpha: Float,
)

internal val LightDeskPalette = DeskPalette(
    dark = false,
    wallTop = Color(DeskColors.LIGHT_WALL_TOP),
    wallBottom = Color(DeskColors.LIGHT_WALL_BOTTOM),
    deskTop = Color(DeskColors.LIGHT_DESK_TOP),
    deskBottom = Color(DeskColors.LIGHT_DESK_BOTTOM),
    deskEdge = Color(0x52FFFFFF),
    ink = Color(DeskColors.LIGHT_TEXT),
    muted = Color(DeskColors.LIGHT_MUTED),
    live = Color(DeskColors.LIGHT_LIVE),
    error = Color(DeskColors.LIGHT_ERROR),
    pillBg = Color(0xCCFBFBF9),
    pillEdge = Color(0xE6FFFFFF),
    pillShadow = Color(0x283C321E),
    hairline = Color(0x1F171715),
    cardSurface = Color(0xFFFBFBF8),
    well = Color(0xFFE7E5DF),
    paper = Color(DeskColors.LIGHT_PAPER),
    note = Color(DeskColors.LIGHT_NOTE),
    scanBand = Color(0x99FFFFFF),
    neutralGlow = Color(DeskColors.NEUTRAL_GLOW_LIGHT),
    glowAlphaBase = 0.40f,
    glowAlphaActive = 0.68f,
    reflectionAlpha = 0.16f,
)

internal val DarkDeskPalette = DeskPalette(
    dark = true,
    wallTop = Color(DeskColors.DARK_WALL_TOP),
    wallBottom = Color(DeskColors.DARK_WALL_BOTTOM),
    deskTop = Color(DeskColors.DARK_DESK_TOP),
    deskBottom = Color(DeskColors.DARK_DESK_BOTTOM),
    deskEdge = Color(0x18FFFFFF),
    ink = Color(DeskColors.DARK_TEXT),
    muted = Color(DeskColors.DARK_MUTED),
    live = Color(DeskColors.DARK_LIVE),
    error = Color(DeskColors.DARK_ERROR),
    pillBg = Color(0x1FFFFFFF),
    pillEdge = Color(0x29FFFFFF),
    pillShadow = Color(0x55000000),
    hairline = Color(0x24F1F0EC),
    cardSurface = Color(0xFF21201E),
    well = Color(0xFF2B2926),
    paper = Color(DeskColors.DARK_PAPER),
    note = Color(DeskColors.DARK_NOTE),
    scanBand = Color(0x24FFFFFF),
    neutralGlow = Color(DeskColors.NEUTRAL_GLOW_DARK),
    glowAlphaBase = 0.52f,
    glowAlphaActive = 0.80f,
    reflectionAlpha = 0.28f,
)

internal val LocalDeskPalette = staticCompositionLocalOf { LightDeskPalette }

/**
 * Extracts and caches the saturated average color of each device's wallpaper
 * bitmap so the wall glow behind every device belongs to its own screen.
 */
internal object WallGlowCache {
    private val cache = LruCache<String, Int>(48)

    fun colorFor(key: String, bitmap: Bitmap?, dark: Boolean): Color {
        val fallback = if (dark) DeskColors.NEUTRAL_GLOW_DARK else DeskColors.NEUTRAL_GLOW_LIGHT
        if (bitmap == null || bitmap.isRecycled) return Color(fallback)
        val cacheKey = if (key.isNotEmpty()) key else "bmp-${bitmap.generationId}"
        cache.get(cacheKey)?.let { return Color(it) }
        val argb = runCatching {
            val w = 24
            val h = 24
            val scaled = Bitmap.createScaledBitmap(bitmap, w, h, true)
            val pixels = IntArray(w * h)
            scaled.getPixels(pixels, 0, w, 0, 0, w, h)
            if (scaled !== bitmap) scaled.recycle()
            extractWallGlowRgb(pixels, fallback)
        }.getOrDefault(fallback)
        cache.put(cacheKey, argb)
        return Color(argb)
    }

    fun clear() {
        cache.evictAll()
    }
}
