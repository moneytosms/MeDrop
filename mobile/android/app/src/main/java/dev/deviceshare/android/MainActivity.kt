package dev.deviceshare.android

import android.content.Intent
import android.net.Uri
import android.nfc.NfcAdapter
import android.nfc.Tag
import android.os.Build
import android.os.Bundle
import android.provider.OpenableColumns
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.core.view.WindowCompat
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import java.io.File
import java.util.UUID

/**
 * Small entry activity: handles intents (launcher, share sheet, direct share,
 * NFC sticker taps, notification taps), theme appearance, lifecycle, and
 * staging picked documents into app-private storage for the shared engine.
 */
class MainActivity : ComponentActivity() {
    private var sharedUris by mutableStateOf<List<Uri>>(emptyList())
    private var sharedText by mutableStateOf("")
    private var startedFromShare by mutableStateOf(false)
    private var directSharePin by mutableStateOf<String?>(null)
    private var openReceivedKey by mutableStateOf<String?>(null)
    private var pendingStickerId by mutableStateOf<String?>(null)
    private var appearance by mutableStateOf("system")
    private var foreground by mutableStateOf(false)
    private var resumed by mutableStateOf(false)

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        // A tag from before the screen was made again is long out of reach.
        if (savedInstanceState == null || !intent.hasExtra(NfcAdapter.EXTRA_TAG)) readIncomingIntent(intent)
        setContent {
            // Load appearance off the main thread so cold start never blocks on SharedPreferences.
            LaunchedEffect(Unit) {
                appearance = withContext(Dispatchers.IO) { AppSettings.appearance(this@MainActivity) }
            }
            val systemDark = isSystemInDarkTheme()
            val dark = when (appearance) {
                "dark" -> true
                "light" -> false
                else -> systemDark
            }
            DeviceShareTheme(darkTheme = dark) {
                SideEffect {
                    val insets = WindowCompat.getInsetsController(window, window.decorView)
                    insets.isAppearanceLightStatusBars = !dark
                    insets.isAppearanceLightNavigationBars = !dark
                }
                Surface(Modifier.fillMaxSize(), color = MaterialTheme.colorScheme.background) {
                    HomeHost(
                        activity = this@MainActivity,
                        foreground = foreground,
                        resumed = resumed,
                        sharedUris = sharedUris,
                        sharedText = sharedText,
                        startedFromShare = startedFromShare,
                        directSharePin = directSharePin,
                        pendingOpenReceivedKey = openReceivedKey,
                        pendingStickerId = pendingStickerId,
                        appearance = appearance,
                        onAppearanceChange = { appearance = it },
                        onClearHeldShare = {
                            sharedUris = emptyList()
                            sharedText = ""
                            startedFromShare = false
                            directSharePin = null
                            discardExternalIntent()
                        },
                        onConsumeOpenReceived = { openReceivedKey = null },
                        onConsumeSticker = { pendingStickerId = null },
                        onShareSent = { finish() },
                        stageDocuments = ::stageDocuments,
                    )
                }
            }
        }
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        // A tap must not replace the share this screen is holding.
        if (!intent.hasExtra(NfcAdapter.EXTRA_TAG)) setIntent(intent)
        readIncomingIntent(intent)
    }

    override fun onStart() {
        super.onStart()
        foreground = true
        TransferService.setAppInForeground(true)
        MulticastLockHolder.setScreenVisible(this, true)
    }

    override fun onResume() {
        super.onResume()
        resumed = true
        NfcTapController.onActivityResumed(this)
    }

    override fun onPause() {
        resumed = false
        NfcTapController.onActivityPaused(this)
        super.onPause()
    }

    override fun onStop() {
        foreground = false
        TransferService.setAppInForeground(false)
        MulticastLockHolder.setScreenVisible(this, false)
        super.onStop()
    }

    private fun readIncomingIntent(value: Intent) {
        val stickerId = NfcTapController.extractStickerIdFromIntent(value)
        if (stickerId != null) {
            pendingStickerId = stickerId
            return
        }
        @Suppress("DEPRECATION")
        val tag = value.getParcelableExtra<Tag>(NfcAdapter.EXTRA_TAG)
        if (tag != null) {
            NfcTapController.onDispatchedTag(tag, value.dataString)
            return
        }
        val recKey = value.getStringExtra(TransferService.EXTRA_OPEN_RECEIVED_KEY)
        if (!recKey.isNullOrBlank()) {
            openReceivedKey = recKey
            return
        }
        val uris = when (value.action) {
            Intent.ACTION_SEND -> {
                @Suppress("DEPRECATION")
                listOfNotNull(
                    if (Build.VERSION.SDK_INT >= 33) {
                        value.getParcelableExtra(Intent.EXTRA_STREAM, Uri::class.java)
                    } else {
                        value.getParcelableExtra(Intent.EXTRA_STREAM)
                    },
                )
            }
            Intent.ACTION_SEND_MULTIPLE -> {
                @Suppress("DEPRECATION")
                if (Build.VERSION.SDK_INT >= 33) {
                    value.getParcelableArrayListExtra(Intent.EXTRA_STREAM, Uri::class.java).orEmpty()
                } else {
                    value.getParcelableArrayListExtra<Uri>(Intent.EXTRA_STREAM).orEmpty()
                }
            }
            else -> emptyList()
        }.filter { it.scheme == "content" }.take(32)
        val text = if (value.action == Intent.ACTION_SEND || value.action == Intent.ACTION_SEND_MULTIPLE) {
            value.getStringExtra(Intent.EXTRA_TEXT).orEmpty().take(16_384)
        } else {
            ""
        }
        if (uris.isNotEmpty() || text.isNotBlank()) {
            sharedUris = uris
            sharedText = text
            startedFromShare = true
            directSharePin = if (Build.VERSION.SDK_INT >= 29) {
                extractDirectShareFingerprint(value.getStringExtra(Intent.EXTRA_SHORTCUT_ID))
            } else {
                null
            }
        }
    }

    private fun discardExternalIntent() {
        intent = Intent(this, MainActivity::class.java).setAction(Intent.ACTION_MAIN)
    }

    private fun stageDocuments(uris: List<Uri>): List<String> {
        val outbox = File(filesDir, "outbox").apply { mkdirs() }
        val batch = File(outbox, UUID.randomUUID().toString()).apply { check(mkdir()) }
        val used = HashSet<String>()
        val staged = mutableListOf<String>()
        try {
            var remaining = outbox.usableSpace - 32L * 1024 * 1024
            require(remaining > 0L) { "Not enough free storage" }
            for (uri in uris) {
                require(uri.scheme == "content") { "Unsupported source" }
                val rawName = contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use {
                    if (it.moveToFirst()) it.getString(0) else null
                }.orEmpty()
                val safe = cleanUntrustedText(rawName)
                    .replace(Regex("[^A-Za-z0-9._ -]"), "_")
                    .take(120)
                    .trim()
                    .takeUnless { it.isEmpty() || it == "." || it == ".." }
                    ?: "document"
                val name = uniqueSanitizedFilename(safe, used)
                used.add(name)
                val dest = File(batch, name)
                val input = contentResolver.openInputStream(uri) ?: continue
                input.use { src ->
                    dest.outputStream().use { dst ->
                        val buf = ByteArray(128 * 1024)
                        while (true) {
                            val n = src.read(buf)
                            if (n < 0) break
                            remaining -= n
                            require(remaining >= 0L) { "Not enough free storage" }
                            dst.write(buf, 0, n)
                        }
                    }
                }
                staged.add(dest.absolutePath)
            }
            require(staged.isNotEmpty()) { "No files selected" }
            return staged
        } catch (e: Exception) {
            batch.deleteRecursively()
            throw e
        }
    }
}
