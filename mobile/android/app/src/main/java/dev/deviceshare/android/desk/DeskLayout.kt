package dev.deviceshare.android.desk

import kotlin.math.abs
import kotlin.math.max
import kotlin.math.min
import kotlin.math.pow
import kotlin.math.roundToInt

/**
 * Pure Kotlin layout, color, contrast, and hit-test helpers for the Desk look.
 * Kept free of Android framework dependencies so every rule is JVM unit-testable.
 */
internal object DeskColors {
    // Light room
    const val LIGHT_WALL_TOP = 0xFFF6F5F2.toInt()
    const val LIGHT_WALL_BOTTOM = 0xFFE9E7E2.toInt()
    const val LIGHT_DESK_TOP = 0xFFD9D6CF.toInt()
    const val LIGHT_DESK_BOTTOM = 0xFFE6E4DE.toInt()
    const val LIGHT_TEXT = 0xFF171715.toInt()
    const val LIGHT_MUTED = 0xFF52514C.toInt()
    const val LIGHT_LIVE = 0xFF2C8A57.toInt()
    const val LIGHT_ERROR = 0xFFAA251D.toInt()
    const val LIGHT_PILL = 0xCCFBFBF9.toInt()
    const val LIGHT_PAPER = 0xFFFFFFFF.toInt()
    const val LIGHT_NOTE = 0xFFFAF7EE.toInt()

    // Dark room
    const val DARK_WALL_TOP = 0xFF141413.toInt()
    const val DARK_WALL_BOTTOM = 0xFF1B1A19.toInt()
    const val DARK_DESK_TOP = 0xFF2A2826.toInt()
    const val DARK_DESK_BOTTOM = 0xFF161514.toInt()
    const val DARK_TEXT = 0xFFF1F0EC.toInt()
    const val DARK_MUTED = 0xFFA8A6A0.toInt()
    const val DARK_LIVE = 0xFF5FC48C.toInt()
    const val DARK_ERROR = 0xFFFFB3AD.toInt()
    const val DARK_PILL = 0x1AFFFFFF
    const val DARK_PAPER = 0xFFF2F0EA.toInt()
    const val DARK_NOTE = 0xFFEEE8D8.toInt()

    // Fallback calm neutral glow when a device has no picture yet.
    const val NEUTRAL_GLOW_LIGHT = 0xFF9C988F.toInt()
    const val NEUTRAL_GLOW_DARK = 0xFF6B6862.toInt()
}

internal data class DeskRect(
    val left: Float,
    val top: Float,
    val right: Float,
    val bottom: Float,
) {
    val centerX: Float get() = (left + right) * 0.5f
    val centerY: Float get() = (top + bottom) * 0.5f

    fun contains(x: Float, y: Float, pad: Float = 0f): Boolean =
        x >= left - pad && x <= right + pad && y >= top - pad && y <= bottom + pad
}

/** Returns the index of the target whose padded rect contains (x, y), closest center first. */
internal fun deskDropTargetIndex(
    x: Float,
    y: Float,
    targets: List<DeskRect>,
    pad: Float = 0f,
): Int {
    var bestIndex = -1
    var bestDistSq = Float.POSITIVE_INFINITY
    for (i in targets.indices) {
        val r = targets[i]
        if (!r.contains(x, y, pad)) continue
        val dx = x - r.centerX
        val dy = y - r.centerY
        val distSq = dx * dx + dy * dy
        if (distSq < bestDistSq) {
            bestDistSq = distSq
            bestIndex = i
        }
    }
    return bestIndex
}

internal data class DeskMetrics(
    val isWide: Boolean,
    val isLandscape: Boolean,
    val deviceHeightDp: Float,
    val deviceSlotWidthDp: Float,
    val stageMinHeightDp: Float,
    val scrollSideways: Boolean,
    val columns: Int,
    val thingSizeDp: Float,
    val deskEdgeRatio: Float,
    val maxContentWidthDp: Float,
)

/**
 * Pure sizing rules for the Desk scene across phones, tablets, and landscape.
 * - 1 to 3 devices: large and proud along the desk edge.
 * - 4 to 6 devices: smaller so they stay legible together.
 * - More than 6 devices (or narrow overflow): sideways scrolling rail.
 * - Tablets and landscape get a wider desk stage, never a stretched phone column.
 */
internal fun computeDeskMetrics(
    widthDp: Float,
    heightDp: Float,
    deviceCount: Int,
    shareMode: Boolean,
    fontScale: Float = 1f,
): DeskMetrics {
    val safeW = widthDp.coerceAtLeast(320f)
    val safeH = heightDp.coerceAtLeast(320f)
    val isLandscape = safeW > safeH * 1.15f
    val isWide = safeW >= 600f || isLandscape
    val count = deviceCount.coerceAtLeast(0)
    val fontFactor = fontScale.coerceIn(1f, 2f)

    val maxContentWidth = when {
        safeW >= 1200f -> 1120f
        isWide -> safeW
        else -> safeW
    }

    val largeCount = count in 1..3
    val deviceHeight = when {
        shareMode && isLandscape -> if (largeCount) 138f else 112f
        shareMode && isWide -> if (largeCount) 168f else 132f
        shareMode -> if (largeCount) 142f else 112f
        isLandscape && isWide -> if (largeCount) 166f else 132f
        isWide -> if (largeCount) 192f else 148f
        else -> if (largeCount) 158f else 118f
    }

    val slotWidth = when {
        count == 1 -> if (isWide) 280f else 220f
        count == 2 && !isWide -> 154f
        count == 2 -> 240f
        count == 3 && !isWide -> 116f
        count == 3 -> 220f
        count in 4..6 && isWide -> ((maxContentWidth - 96f) / count.coerceAtLeast(4)).coerceIn(136f, 192f)
        count in 4..6 -> 116f
        else -> if (isWide) 156f else 124f
    }

    val neededWidth = if (count <= 0) 0f else count * slotWidth + (count - 1).coerceAtLeast(0) * 16f + 32f
    val scrollSideways = count > 6 || (count > 3 && neededWidth > maxContentWidth)

    val columns = when {
        scrollSideways -> count.coerceAtLeast(1)
        count <= 3 -> count.coerceAtLeast(1)
        isWide -> count.coerceAtMost(6)
        else -> 3
    }

    val stageMinHeight = (deviceHeight + 92f + (fontFactor - 1f) * 28f).coerceAtLeast(220f)
    val thingSize = when {
        shareMode && isWide -> 112f
        shareMode -> 96f
        isWide -> 104f
        else -> 88f
    }
    val deskEdgeRatio = when {
        shareMode -> 0.42f
        count == 0 -> 0.62f
        isLandscape -> 0.56f
        else -> 0.48f
    }

    return DeskMetrics(
        isWide = isWide,
        isLandscape = isLandscape,
        deviceHeightDp = deviceHeight,
        deviceSlotWidthDp = slotWidth,
        stageMinHeightDp = stageMinHeight,
        scrollSideways = scrollSideways,
        columns = columns,
        thingSizeDp = thingSize,
        deskEdgeRatio = deskEdgeRatio,
        maxContentWidthDp = maxContentWidth,
    )
}

/**
 * Computes an ambient wall-glow color from raw ARGB pixels of a device picture.
 * Averages non-transparent pixels with gentle saturation weighting, then nudges
 * saturation up modestly so every wallpaper lights its own slice of the wall.
 * Never returns a fixed hardcoded accent color when the image contains color.
 */
internal fun extractWallGlowRgb(
    pixels: IntArray,
    fallbackArgb: Int = DeskColors.NEUTRAL_GLOW_LIGHT,
): Int {
    if (pixels.isEmpty()) return fallbackArgb
    var sumR = 0.0
    var sumG = 0.0
    var sumB = 0.0
    var sumWeight = 0.0

    // Sample up to ~2048 pixels evenly for fast, predictable work.
    val step = max(1, pixels.size / 2048)
    var i = 0
    while (i < pixels.size) {
        val c = pixels[i]
        i += step
        val a = (c ushr 24) and 0xFF
        if (a < 32) continue
        val r = ((c ushr 16) and 0xFF) / 255.0
        val g = ((c ushr 8) and 0xFF) / 255.0
        val b = (c and 0xFF) / 255.0
        val mx = max(r, max(g, b))
        val mn = min(r, min(g, b))
        val chroma = mx - mn
        // Prefer mildly chromatic wallpaper areas over pure black/white corners.
        val weight = 0.15 + chroma * 1.4
        sumR += r * weight
        sumG += g * weight
        sumB += b * weight
        sumWeight += weight
    }
    if (sumWeight <= 0.0) return fallbackArgb

    val avgR = (sumR / sumWeight).coerceIn(0.0, 1.0)
    val avgG = (sumG / sumWeight).coerceIn(0.0, 1.0)
    val avgB = (sumB / sumWeight).coerceIn(0.0, 1.0)
    val hsl = rgbToHsl(avgR, avgG, avgB)
    val sat = if (hsl[1] < 0.04) hsl[1] else (hsl[1] * 1.45).coerceIn(0.28, 0.72)
    val light = hsl[2].coerceIn(0.42, 0.62)
    val boosted = hslToRgb(hsl[0], sat, light)
    val r = (boosted[0] * 255.0).roundToInt().coerceIn(0, 255)
    val g = (boosted[1] * 255.0).roundToInt().coerceIn(0, 255)
    val b = (boosted[2] * 255.0).roundToInt().coerceIn(0, 255)
    return (0xFF shl 24) or (r shl 16) or (g shl 8) or b
}

private fun rgbToHsl(r: Double, g: Double, b: Double): DoubleArray {
    val mx = max(r, max(g, b))
    val mn = min(r, min(g, b))
    val d = mx - mn
    val l = (mx + mn) * 0.5
    if (d < 1e-6) return doubleArrayOf(0.0, 0.0, l)
    val s = if (l > 0.5) d / (2.0 - mx - mn) else d / (mx + mn)
    val h = when (mx) {
        r -> ((g - b) / d + (if (g < b) 6.0 else 0.0)) / 6.0
        g -> ((b - r) / d + 2.0) / 6.0
        else -> ((r - g) / d + 4.0) / 6.0
    }
    return doubleArrayOf(h, s, l)
}

private fun hslToRgb(h: Double, s: Double, l: Double): DoubleArray {
    if (s <= 1e-6) return doubleArrayOf(l, l, l)
    val q = if (l < 0.5) l * (1.0 + s) else l + s - l * s
    val p = 2.0 * l - q
    return doubleArrayOf(
        hueToRgb(p, q, h + 1.0 / 3.0),
        hueToRgb(p, q, h),
        hueToRgb(p, q, h - 1.0 / 3.0),
    )
}

private fun hueToRgb(p: Double, q: Double, tIn: Double): Double {
    var t = tIn
    if (t < 0.0) t += 1.0
    if (t > 1.0) t -= 1.0
    return when {
        t < 1.0 / 6.0 -> p + (q - p) * 6.0 * t
        t < 0.5 -> q
        t < 2.0 / 3.0 -> p + (q - p) * (2.0 / 3.0 - t) * 6.0
        else -> p
    }
}

/** Splits a 6-digit pairing code into visible slots with space after digit 3. */
internal fun formatCodeSlots(code: String): List<Char> =
    code.filter { it.isDigit() }.take(6).toList()

/** True when a digit changed relative to the previous code (for rolling transitions). */
internal fun changedCodeIndices(previous: String, next: String): Set<Int> {
    val oldDigits = formatCodeSlots(previous)
    val newDigits = formatCodeSlots(next)
    return newDigits.indices.filterTo(mutableSetOf()) { i ->
        i >= oldDigits.size || oldDigits[i] != newDigits[i]
    }
}

/** WCAG 2.1 relative luminance for an opaque ARGB color. */
internal fun relativeLuminance(argb: Int): Double {
    fun linear(channel: Int): Double {
        val c = (channel and 0xFF) / 255.0
        return if (c <= 0.03928) c / 12.92 else ((c + 0.055) / 1.055).pow(2.4)
    }
    val r = linear(argb ushr 16)
    val g = linear(argb ushr 8)
    val b = linear(argb)
    return 0.2126 * r + 0.7152 * g + 0.0722 * b
}

/** WCAG 2.1 contrast ratio (>= 4.5 for normal text). */
internal fun contrastRatio(fgArgb: Int, bgArgb: Int): Double {
    val l1 = relativeLuminance(fgArgb)
    val l2 = relativeLuminance(bgArgb)
    val hi = max(l1, l2)
    val lo = min(l1, l2)
    return (hi + 0.05) / (lo + 0.05)
}

/** Computes a subtle velocity-driven lean angle in degrees, clamped safely. */
internal fun dragLeanDegrees(velocityX: Float): Float =
    (velocityX / 1400f).coerceIn(-10f, 10f).let { if (abs(it) < 0.25f) 0f else it }
