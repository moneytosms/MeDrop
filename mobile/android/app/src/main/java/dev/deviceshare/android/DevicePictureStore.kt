package dev.deviceshare.android

import android.app.WallpaperColors
import android.app.WallpaperManager
import android.content.Context
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Canvas
import android.graphics.Color
import android.graphics.LinearGradient
import android.graphics.Paint
import android.graphics.Shader
import android.net.Uri
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.util.LruCache
import bindings.Session
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import java.io.ByteArrayOutputStream
import java.io.File
import kotlin.math.max
import kotlin.math.roundToInt

/**
 * Fetches, caches, and generates device pictures without storage permissions.
 * Default phone picture uses WallpaperManager.getWallpaperColors (API 27+) to
 * build a calm vertical two-tone gradient. Chosen photos come from the system
 * Photo Picker only.
 */
internal object DevicePictureStore {
    private const val MAX_DIM = 1024
    private const val MAX_UPLOAD_BYTES = 2 * 1024 * 1024
    private const val WALLPAPER_W = 540
    private const val WALLPAPER_H = 960
    private const val DEFAULT_TOP = 0xFF3E4448.toInt()
    private const val DEFAULT_BOTTOM = 0xFF1F2224.toInt()

    private val memory = LruCache<String, Bitmap>(24)
    private var lastWallpaperCheck = 0L

    private fun cacheKey(pin: String, version: String): String =
        "${pin.ifEmpty { "self" }}|$version"

    private fun diskFile(context: Context, pin: String, version: String): File {
        val dir = File(context.cacheDir, "pictures").apply { mkdirs() }
        val safePin = pin.takeIf { isSafeHexId(it) } ?: "self"
        val safeVer = version.replace(Regex("[^A-Za-z0-9._-]"), "_").take(64).ifBlank { "v0" }
        return File(dir, "$safePin-$safeVer.jpg")
    }

    fun getCached(pin: String, version: String): Bitmap? {
        if (version.isEmpty()) return null
        return memory.get(cacheKey(pin, version))
    }

    suspend fun load(context: Context, session: Session?, pin: String, version: String): Bitmap? {
        if (version.isEmpty()) return null
        val key = cacheKey(pin, version)
        memory.get(key)?.let { return it }
        return withContext(Dispatchers.IO) {
            val file = diskFile(context, pin, version)
            if (file.isFile && file.length() > 0L) {
                val decoded = runCatching { BitmapFactory.decodeFile(file.absolutePath) }.getOrNull()
                if (decoded != null) {
                    memory.put(key, decoded)
                    return@withContext decoded
                }
            }
            val active = session ?: return@withContext null
            val bytes = runCatching { active.getPicture(pin) }.getOrNull() ?: return@withContext null
            if (bytes.isEmpty() || bytes.size > 4 * 1024 * 1024) return@withContext null
            val decoded = runCatching { BitmapFactory.decodeByteArray(bytes, 0, bytes.size) }.getOrNull()
                ?: return@withContext null
            runCatching {
                val tmp = File(file.parentFile, file.name + ".tmp")
                tmp.writeBytes(bytes)
                tmp.renameTo(file)
            }
            memory.put(key, decoded)
            decoded
        }
    }

    fun invalidate(context: Context, pin: String) {
        val prefix = "${pin.ifEmpty { "self" }}|"
        for (k in memory.snapshot().keys) {
            if (k.startsWith(prefix)) memory.remove(k)
        }
        val safePin = pin.takeIf { isSafeHexId(it) } ?: "self"
        runCatching {
            File(context.cacheDir, "pictures").listFiles()?.forEach { f ->
                if (f.name.startsWith("$safePin-")) f.delete()
            }
        }
    }

    /** Generates a calm vertical two-tone JPEG from the system wallpaper colors (API 27+). */
    fun generateWallpaperJpeg(context: Context, colorsOverride: WallpaperColors? = null): Pair<String, ByteArray> {
        val (top, bottom) = extractWallpaperTonePair(context, colorsOverride)
        val sig = "%08x-%08x".format(top, bottom)
        val bmp = Bitmap.createBitmap(WALLPAPER_W, WALLPAPER_H, Bitmap.Config.ARGB_8888)
        val canvas = Canvas(bmp)
        val paint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
            shader = LinearGradient(
                0f, 0f, 0f, WALLPAPER_H.toFloat(),
                top, bottom, Shader.TileMode.CLAMP,
            )
        }
        canvas.drawRect(0f, 0f, WALLPAPER_W.toFloat(), WALLPAPER_H.toFloat(), paint)
        val out = ByteArrayOutputStream()
        bmp.compress(Bitmap.CompressFormat.JPEG, 86, out)
        bmp.recycle()
        return sig to out.toByteArray()
    }

    private fun extractWallpaperTonePair(context: Context, override: WallpaperColors?): Pair<Int, Int> {
        if (Build.VERSION.SDK_INT < 27) return DEFAULT_TOP to DEFAULT_BOTTOM
        val colors = override ?: runCatching {
            WallpaperManager.getInstance(context).getWallpaperColors(WallpaperManager.FLAG_SYSTEM)
        }.getOrNull() ?: return DEFAULT_TOP to DEFAULT_BOTTOM
        val primary = darkenSlightly(colors.primaryColor.toArgb(), 0.84f)
        val secondary = darkenSlightly(
            (colors.secondaryColor ?: colors.primaryColor).toArgb(),
            if (colors.secondaryColor != null) 0.78f else 0.58f,
        )
        return primary to secondary
    }

    private fun darkenSlightly(argb: Int, factor: Float): Int {
        val r = (Color.red(argb) * factor).roundToInt().coerceIn(0, 255)
        val g = (Color.green(argb) * factor).roundToInt().coerceIn(0, 255)
        val b = (Color.blue(argb) * factor).roundToInt().coerceIn(0, 255)
        return Color.argb(255, r, g, b)
    }

    /** Uploads the current wallpaper two-tone picture if its signature changed (or forced). */
    fun pushWallpaperIfChanged(context: Context, session: Session, colorsOverride: WallpaperColors? = null, force: Boolean = false) {
        val now = System.currentTimeMillis()
        if (!force && colorsOverride == null && now - lastWallpaperCheck < 5_000L) return
        lastWallpaperCheck = now
        runCatching {
            val (sig, jpeg) = generateWallpaperJpeg(context, colorsOverride)
            if (!force && AppSettings.wallpaperSig(context) == sig) return
            session.putSelfPicture(jpeg, "wallpaper")
            AppSettings.setWallpaperSig(context, sig)
            invalidate(context, "")
        }
    }

    /** Registers a WallpaperManager colors-changed listener on API 27+ (no permission needed). */
    fun registerWallpaperListener(
        context: Context,
        onColors: (WallpaperColors?) -> Unit,
    ): Any? {
        if (Build.VERSION.SDK_INT < 27) return null
        val wm = runCatching { WallpaperManager.getInstance(context) }.getOrNull() ?: return null
        val listener = WallpaperManager.OnColorsChangedListener { colors, which ->
            if ((which and WallpaperManager.FLAG_SYSTEM) != 0) {
                onColors(colors)
            }
        }
        val ok = runCatching {
            wm.addOnColorsChangedListener(listener, Handler(Looper.getMainLooper()))
            true
        }.getOrDefault(false)
        return if (ok) listener else null
    }

    fun unregisterWallpaperListener(context: Context, token: Any?) {
        if (Build.VERSION.SDK_INT < 27 || token == null) return
        runCatching {
            val wm = WallpaperManager.getInstance(context)
            wm.removeOnColorsChangedListener(token as WallpaperManager.OnColorsChangedListener)
        }
    }

    /** Reads a Photo Picker URI, downscales to max 1024px, and encodes as bounded JPEG. */
    fun transcodeChosenPhoto(context: Context, uri: Uri): ByteArray {
        val resolver = context.contentResolver
        val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        resolver.openInputStream(uri)?.use { BitmapFactory.decodeStream(it, null, bounds) }
        require(bounds.outWidth > 0 && bounds.outHeight > 0) { "Unsupported image" }
        var sample = 1
        while (max(bounds.outWidth / sample, bounds.outHeight / sample) > MAX_DIM * 2) {
            sample *= 2
        }
        val opts = BitmapFactory.Options().apply { inSampleSize = sample }
        val decoded = resolver.openInputStream(uri)?.use { BitmapFactory.decodeStream(it, null, opts) }
            ?: error("Could not read photo")
        val maxSide = max(decoded.width, decoded.height)
        val scaled = if (maxSide > MAX_DIM) {
            val ratio = MAX_DIM.toFloat() / maxSide.toFloat()
            val w = (decoded.width * ratio).roundToInt().coerceAtLeast(1)
            val h = (decoded.height * ratio).roundToInt().coerceAtLeast(1)
            Bitmap.createScaledBitmap(decoded, w, h, true).also {
                if (it !== decoded) decoded.recycle()
            }
        } else {
            decoded
        }
        try {
            var quality = 85
            while (quality >= 50) {
                val out = ByteArrayOutputStream()
                scaled.compress(Bitmap.CompressFormat.JPEG, quality, out)
                val bytes = out.toByteArray()
                if (bytes.size <= MAX_UPLOAD_BYTES) return bytes
                quality -= 10
            }
            error("Photo is too large")
        } finally {
            scaled.recycle()
        }
    }
}
