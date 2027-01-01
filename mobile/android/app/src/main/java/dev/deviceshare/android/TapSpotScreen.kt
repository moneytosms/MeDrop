package dev.deviceshare.android

import android.app.Activity
import android.nfc.NfcAdapter
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.gestures.detectDragGestures
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import dev.deviceshare.android.desk.DeskWallBackground
import dev.deviceshare.android.desk.LocalDeskPalette

/** Shows where this phone's NFC spot is, tries it out, and lets the user move it. */
@Composable
internal fun TapSpotScreen(resumed: Boolean, enabled: Boolean, onTouched: () -> Unit, onBack: () -> Unit) {
    val palette = LocalDeskPalette.current
    val context = LocalContext.current
    val screen = LocalConfiguration.current
    val saved = rememberTapSpot()
    val moved = TapSpot.chosen(context) != null
    val reported = remember { TapSpot.reported(context) != null }
    var dragged by remember { mutableStateOf<Offset?>(null) }
    var touched by remember { mutableStateOf(false) }
    val spot = dragged ?: saved
    val currentSpot by rememberUpdatedState(spot)

    // Any card, sticker or phone will do. Nothing is read from it.
    DisposableEffect(resumed, enabled) {
        val activity = context as? Activity
        val adapter = NfcAdapter.getDefaultAdapter(context)
        if (resumed && enabled && activity != null) runCatching {
            adapter?.enableReaderMode(
                activity,
                { activity.runOnUiThread { touched = true; onTouched() } },
                NfcAdapter.FLAG_READER_NFC_A or NfcAdapter.FLAG_READER_NFC_B or NfcAdapter.FLAG_READER_NFC_F or
                    NfcAdapter.FLAG_READER_NFC_V or NfcAdapter.FLAG_READER_SKIP_NDEF_CHECK or
                    NfcAdapter.FLAG_READER_NO_PLATFORM_SOUNDS,
                null,
            )
        }
        onDispose { if (activity != null) runCatching { adapter?.disableReaderMode(activity) } }
    }

    Box(Modifier.fillMaxSize()) {
        DeskWallBackground()
        Column(
            Modifier.fillMaxSize().statusBarsPadding().navigationBarsPadding(),
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            SubpageTopBar(title = "Where to touch phones", onBack = onBack)
            Text(
                when {
                    !enabled -> "Turn on NFC to try it."
                    touched -> "Felt it. That is the place."
                    else -> "Hold another phone or a card to the back, here."
                },
                style = MaterialTheme.typography.bodyLarge,
                color = if (touched && enabled) palette.live else palette.ink,
                textAlign = TextAlign.Center,
                modifier = Modifier.padding(horizontal = 24.dp, vertical = 12.dp),
            )
            BoxWithConstraints(
                Modifier.weight(1f).fillMaxWidth().padding(vertical = 8.dp),
                contentAlignment = Alignment.Center,
            ) {
                val ratio = screen.screenWidthDp.toFloat() / screen.screenHeightDp.coerceAtLeast(1)
                Canvas(
                    Modifier
                        .aspectRatio(ratio.coerceIn(0.4f, 1.6f), matchHeightConstraintsFirst = maxWidth / maxHeight > ratio)
                        .background(palette.cardSurface, RoundedCornerShape(32.dp))
                        .border(4.dp, palette.ink, RoundedCornerShape(32.dp))
                        .semantics { contentDescription = "This phone with its NFC spot marked. Drag to move the spot." }
                        .pointerInput(Unit) {
                            detectDragGestures(
                                onDragStart = { dragged = boundTapSpot(it.x / size.width, it.y / size.height) },
                                onDragCancel = { dragged = null },
                                onDragEnd = { TapSpot.choose(context, currentSpot); dragged = null; touched = false },
                            ) { change, _ ->
                                change.consume()
                                dragged = boundTapSpot(change.position.x / size.width, change.position.y / size.height)
                            }
                        },
                ) {
                    val center = Offset(size.width * spot.x, size.height * spot.y)
                    val reach = 64.dp.toPx()
                    drawCircle(
                        Brush.radialGradient(listOf(palette.live.copy(alpha = 0.45f), Color.Transparent), center, reach),
                        reach,
                        center,
                    )
                    drawCircle(palette.live, 12.dp.toPx(), center)
                }
            }
            Column(
                Modifier.padding(horizontal = 24.dp, vertical = 8.dp),
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                Text(
                    if (moved) "You placed this. Drag it to move it."
                    else if (reported) "Your phone says it is here. Drag it if another place works better."
                    else "This is a guess. Drag it to the place that works best.",
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.muted,
                    textAlign = TextAlign.Center,
                )
                if (moved) TextButton(onClick = { TapSpot.choose(context, null) }) { Text("Reset", color = palette.ink) }
            }
        }
    }
}
