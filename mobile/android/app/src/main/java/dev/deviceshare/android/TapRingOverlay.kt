package dev.deviceshare.android

import android.content.Context
import android.graphics.RenderEffect
import android.graphics.RuntimeShader
import android.nfc.NfcAdapter
import android.os.Build
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.CubicBezierEasing
import androidx.compose.animation.core.FastOutSlowInEasing
import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.spring
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxScope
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
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asComposeRenderEffect
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.unit.dp
import dev.deviceshare.android.desk.LocalDeskPalette
import dev.deviceshare.android.desk.rememberDeskHaptics
import dev.deviceshare.android.desk.rememberReducedMotion
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/** Where this phone's NFC spot is, as a fraction of the screen. */
internal object TapSpot {
    val GUESS = Offset(0.5f, 0.2f)
    private var chosen by mutableStateOf<Offset?>(null)
    private var loaded = false

    fun chosen(context: Context): Offset? {
        if (!loaded) {
            loaded = true
            chosen = parseTapSpot(AppSettings.tapSpot(context))
        }
        return chosen
    }

    fun choose(context: Context, spot: Offset?) {
        chosen(context)
        chosen = spot
        AppSettings.setTapSpot(context, spot?.let { "${it.x},${it.y}" }.orEmpty())
    }

    /** What the phone itself reports. Only Android 14 and later can, and not every phone does. */
    fun reported(context: Context): Offset? {
        if (Build.VERSION.SDK_INT < 34) return null
        return runCatching {
            val info = NfcAdapter.getDefaultAdapter(context)?.nfcAntennaInfo ?: return null
            val antenna = info.availableNfcAntennas.firstOrNull() ?: return null
            if (info.deviceWidth <= 0 || info.deviceHeight <= 0) return null
            boundTapSpot(antenna.locationX.toFloat() / info.deviceWidth, antenna.locationY.toFloat() / info.deviceHeight)
        }.getOrNull()
    }
}

internal fun boundTapSpot(x: Float, y: Float) = Offset(x.coerceIn(0.1f, 0.9f), y.coerceIn(0.05f, 0.95f))

internal fun parseTapSpot(raw: String): Offset? {
    val parts = raw.split(',').mapNotNull { it.toFloatOrNull()?.takeIf(Float::isFinite) }
    return if (parts.size == 2) boundTapSpot(parts[0], parts[1]) else null
}

@Composable
internal fun rememberTapSpot(): Offset {
    val context = LocalContext.current
    val reported = remember { TapSpot.reported(context) }
    return TapSpot.chosen(context) ?: reported ?: TapSpot.GUESS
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

/**
 * What both phones show when they meet: the screen is drawn in towards the spot
 * where they touch, lights up there, and lets go in a wave that bends everything
 * it passes. Android 13 and later bend the real screen; before that only the
 * light is drawn.
 */
@Composable
internal fun TapWave(triggerId: Long, content: @Composable BoxScope.() -> Unit) {
    val palette = LocalDeskPalette.current
    val haptics = rememberDeskHaptics()
    val still = rememberReducedMotion()
    val spot = rememberTapSpot()
    val pull = remember { Animatable(0f) }
    val wave = remember { Animatable(0f) }

    LaunchedEffect(triggerId) {
        if (triggerId <= 0L) return@LaunchedEffect
        haptics.drop()
        if (still) return@LaunchedEffect
        try {
            wave.snapTo(0f)
            pull.animateTo(1f, tween(260, easing = FastOutSlowInEasing))
            launch { pull.animateTo(0f, spring(dampingRatio = 0.55f, stiffness = 260f)) }
            wave.animateTo(1f, tween(1150, easing = CubicBezierEasing(0.16f, 0.6f, 0.4f, 1f)))
        } finally {
            withContext(NonCancellable) {
                pull.snapTo(0f)
                wave.snapTo(0f)
            }
        }
    }

    val bends = Build.VERSION.SDK_INT >= 33
    val shader = remember { if (Build.VERSION.SDK_INT >= 33) RuntimeShader(WAVE_SHADER) else null }
    Box(
        Modifier.fillMaxSize().graphicsLayer {
            val p = pull.value
            val w = wave.value
            if (Build.VERSION.SDK_INT >= 33 && shader != null && (p != 0f || w > 0f)) {
                shader.setFloatUniform("size", size.width, size.height)
                shader.setFloatUniform("origin", size.width * spot.x, size.height * spot.y)
                shader.setFloatUniform("pull", p)
                shader.setFloatUniform("wave", w)
                shader.setFloatUniform("dark", if (palette.dark) 1f else 0f)
                renderEffect = RenderEffect.createRuntimeShaderEffect(shader, "content").asComposeRenderEffect()
                clip = true
            } else {
                renderEffect = null
            }
        },
        content = content,
    )
    if (bends) return
    Canvas(Modifier.fillMaxSize().clearAndSetSemantics {}) {
        val p = pull.value.coerceIn(0f, 1f)
        val w = wave.value
        if (p == 0f && w == 0f) return@Canvas
        val center = Offset(size.width * spot.x, size.height * spot.y)
        val tint = if (palette.dark) Color.White else palette.live
        val near = size.height * 0.28f
        drawCircle(Brush.radialGradient(listOf(tint.copy(alpha = 0.6f * p), Color.Transparent), center, near), near, center)
        val far = (size.height * 1.3f * w).coerceAtLeast(1f)
        drawCircle(
            Brush.radialGradient(
                0.7f to Color.Transparent,
                0.9f to tint.copy(alpha = 0.55f * (1f - w)),
                1f to Color.Transparent,
                center = center,
                radius = far,
            ),
            far,
            center,
        )
    }
}

/** Distances are in screen heights, so the wave is the same on every phone. */
private const val WAVE_SHADER = """
uniform shader content;
uniform float2 size;
uniform float2 origin;
uniform float pull;
uniform float wave;
uniform float dark;

half4 at(float2 p) { return content.eval(clamp(p, float2(0.5), size - 0.5)); }

half4 main(float2 p) {
    float2 d = p - origin;
    float len = max(length(d), 0.001);
    float2 dir = d / len;
    float r = len / size.y;

    // Drawn in: close to the spot the screen stretches towards it.
    float near = exp(-r * r * 9.0);
    float2 q = p + d * near * 0.45 * pull;

    // The wave: a lens that travels outwards and weakens.
    float left = 1.0 - wave;
    float width = 0.09 + 0.09 * wave;
    float band = (r - wave * 1.35) / width;
    float on = smoothstep(0.0, 0.04, wave);
    float ring = exp(-band * band) * left * on;
    float slope = -band * ring;
    // Less than its own width, or the picture would fold over itself.
    q += dir * slope * 0.75 * width * size.y;

    // Its edge splits the light a little, like glass.
    float2 split = dir * ring * 0.004 * size.y;
    half4 c = at(q);
    c.r = at(q - split).r;
    c.b = at(q + split).b;

    float core = exp(-r * r * 60.0) * clamp(pull, 0.0, 1.0);
    float bloom = exp(-r * r * 10.0) * left * left * on;
    float light = core * 0.9 + bloom * 0.42 + ring * mix(0.38, 0.24, dark);
    half3 lamp = half3(1.0, 0.985, 0.95);
    // On a light screen white light cannot show, so the ring also gets a soft shade behind it.
    float shade = clamp(band * ring, -1.0, 0.0) * mix(0.30, 0.0, dark);
    half3 rgb = c.rgb * half(1.0 + shade);
    rgb = mix(rgb, lamp, half(clamp(light, 0.0, 1.0)));
    return half4(rgb, 1.0);
}
"""
