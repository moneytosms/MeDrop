package dev.deviceshare.android

import androidx.activity.compose.BackHandler
import bindings.Session
import androidx.compose.animation.animateContentSize
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.TransformOrigin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import dev.deviceshare.android.desk.DeskMotion
import dev.deviceshare.android.desk.LocalDeskPalette
import dev.deviceshare.android.desk.rememberDeskHaptics
import dev.deviceshare.android.desk.rememberReducedMotion
import kotlinx.coroutines.delay

/** A send to MeDrop devices that the screen follows until the person is done with it. */
internal data class PeerSend(
    val label: String,
    val ids: Set<String> = emptySet(), // empty while two phones are only connected
    val pin: String = "", // the one device, for Choose files
    val fromShare: Boolean = false,
)

/** What the send screen says. A null fraction means there is nothing to measure yet. */
internal data class SendStage(
    val title: String,
    val detail: String = "",
    val fraction: Float? = null,
    val done: Boolean = false,
    val failed: Boolean = false,
    val canChoose: Boolean = false,
    val stopsOnLeave: Boolean = false,
    val connected: String = "", // who is on the other end while nothing is moving yet
)

internal fun isFinishedSend(send: HomeSend): Boolean =
    isStoppedSend(send) || send.state == "done" || send.state == "cancelled"

internal fun peerSendStage(send: PeerSend, sending: List<HomeSend>): SendStage {
    if (send.ids.isEmpty()) return SendStage("Connected", send.label, canChoose = send.pin.isNotEmpty(), connected = send.label)
    val rows = sending.filter { it.id in send.ids }
    val bytes = rows.sumOf { it.bytes }
    // A finished row no longer counts what it streamed.
    val sent = rows.sumOf { if (it.state == "done") it.bytes else it.sent.coerceIn(0L, it.bytes) }
    val fraction = if (bytes > 0L) (sent.toFloat() / bytes).coerceIn(0f, 1f) else null
    return when {
        rows.isEmpty() -> SendStage("Sending", send.label)
        rows.all { it.state == "done" } -> SendStage("Sent", send.label, 1f, done = true)
        rows.all(::isFinishedSend) -> SendStage("Didn’t send", send.label, failed = true)
        rows.any { it.state == "sending" } -> SendStage("Sending", send.label, fraction)
        rows.any { it.state == "asking" } -> SendStage("Waiting for them to accept", send.label, fraction)
        rows.any { it.state == "paused" } -> SendStage("Paused", send.label, fraction)
        else -> SendStage("Waiting for ${send.label}", "It goes as soon as they’re reachable", fraction)
    }
}

/** The page a phone without MeDrop opened, or null while nobody has. */
internal fun pageSendStage(guest: HomeGuest?, held: Int): SendStage? {
    val phones = guest?.phones?.takeIf { it.isNotEmpty() } ?: return null
    val who = if (phones.size == 1) phones.first().name else countLabel(phones.size, "phone")
    val total = guest.files.size
    if (total == 0) {
        return if (held > 0) SendStage("Connected", "Getting your files ready for $who", stopsOnLeave = true, connected = who)
        else SendStage("$who connected", "Send something, or let them send to you", canChoose = true, connected = who)
    }
    val busy = phones.firstOrNull { it.file.isNotEmpty() && it.percent < 100 }
    val most = busy ?: phones.maxBy { it.sent }
    return when {
        busy == null && most.sent >= total -> SendStage("Sent", "$who has ${countLabel(total, "file")}", 1f, done = true, canChoose = true)
        busy == null && most.sent == 0 -> SendStage("$who connected", "Waiting for them to tap Download", 0f, stopsOnLeave = true)
        else -> {
            val part = if (busy != null) busy.percent / 100f else 0f
            SendStage(
                "Sending",
                busy?.let { "${it.file} to ${it.name}" } ?: who,
                ((most.sent + part) / total).coerceIn(0f, 1f),
                stopsOnLeave = true,
            )
        }
    }
}

/**
 * The one screen for a send: who was touched, connected, moving, sent. It rises
 * from where the phones met and leaves with Done or Back.
 */
@Composable
internal fun SendPanel(
    stage: SendStage?,
    buzzWhenDone: Boolean,
    onChoose: () -> Unit,
    onDone: () -> Unit,
    meet: TapMeet? = null,
    pairing: HomePairing? = null,
    onConnect: () -> Unit = {},
    onNotNow: () -> Unit = {},
    person: HomePerson? = null, // the device this send is connected to, for its picture
    session: Session? = null,
) {
    if (stage == null && meet == null) return
    val palette = LocalDeskPalette.current
    val still = rememberReducedMotion()
    val haptics = rememberDeskHaptics()
    val spot = rememberTapSpot()
    val rise = remember { Animatable(0f) }
    var confirmStop by remember { mutableStateOf(false) }

    val fromTouch = remember { meet != null }

    LaunchedEffect(Unit) {
        if (fromTouch && !still) delay(240) // the wave lets go first, and the card comes out of its light
        if (still) rise.animateTo(1f, tween(DeskMotion.REDUCED_FADE_MS)) else rise.animateTo(1f, DeskMotion.arriveSpring())
    }
    LaunchedEffect(stage?.done) {
        if (stage?.done == true) confirmStop = false
        if (stage?.done == true && buzzWhenDone) haptics.done()
    }
    val leave = { if (stage == null) onNotNow() else if (stage.stopsOnLeave) confirmStop = true else onDone() }
    BackHandler { leave() }

    Box(
        Modifier
            .fillMaxSize()
            .graphicsLayer { alpha = rise.value.coerceIn(0f, 1f) }
            .background(palette.wallTop.copy(alpha = 0.94f))
            // Nothing underneath may be tapped through it.
            .clickable(remember { MutableInteractionSource() }, indication = null) {}
            .navigationBarsPadding()
            .padding(24.dp),
        contentAlignment = Alignment.Center,
    ) {
        Column(
            Modifier
                .widthIn(max = 380.dp)
                .fillMaxWidth()
                .graphicsLayer {
                    if (still) return@graphicsLayer
                    val t = rise.value
                    val small = if (fromTouch) 0.3f else 0.7f
                    scaleX = small + (1f - small) * t
                    scaleY = scaleX
                    translationY = (1f - t) * (spot.y - 0.5f) * 600.dp.toPx()
                    transformOrigin = TransformOrigin(spot.x, 0f)
                }
                .background(palette.cardSurface, RoundedCornerShape(28.dp))
                .then(if (still) Modifier else Modifier.animateContentSize())
                .padding(24.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            if (stage == null) {
                if (meet != null) MeetCard(meet, pairing, onConnect, onNotNow)
                return@Column
            }
            // Nothing to measure yet: show who is there, where the touch card showed it.
            val named = stage.connected.isNotEmpty() && stage.detail == stage.connected
            if (stage.connected.isEmpty()) SendRing(stage, still) else ConnectedDevice(stage.connected, person, session)
            Column(
                Modifier.semantics { liveRegion = LiveRegionMode.Polite },
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                // A connected device keeps the touch card's order: its name, then what it is doing.
                if (named) Text(stage.detail, style = MaterialTheme.typography.headlineSmall, color = palette.ink, textAlign = TextAlign.Center)
                Text(
                    stage.title,
                    style = if (named) MaterialTheme.typography.bodyMedium else MaterialTheme.typography.titleLarge,
                    color = if (named) palette.muted else palette.ink,
                    textAlign = TextAlign.Center,
                )
                if (!named && stage.detail.isNotEmpty()) {
                    Text(stage.detail, style = MaterialTheme.typography.bodyMedium, color = palette.muted, textAlign = TextAlign.Center)
                }
            }
            if (stage.canChoose) {
                val label = if (stage.done) "Send more" else "Choose files"
                if (stage.done) OutlinedButton(onClick = onChoose, modifier = Modifier.fillMaxWidth()) { Text(label) }
                else Button(onClick = onChoose, modifier = Modifier.fillMaxWidth()) { Text(label) }
            }
            if (stage.done || stage.failed) Button(onClick = onDone, modifier = Modifier.fillMaxWidth()) { Text("Done") }
            else OutlinedButton(onClick = leave, modifier = Modifier.fillMaxWidth()) {
                Text(if (stage.canChoose) "Done" else if (stage.stopsOnLeave) "Stop" else "Hide")
            }
        }
    }

    if (confirmStop) {
        AlertDialog(
            onDismissRequest = { confirmStop = false },
            title = { Text("Stop sending?") },
            text = { Text("The page closes on the other phone.") },
            confirmButton = { TextButton(onClick = { confirmStop = false; onDone() }) { Text("Stop") } },
            dismissButton = { TextButton(onClick = { confirmStop = false }) { Text("Keep sending") } },
        )
    }
}

/** The phone that was touched, and one button. */
@Composable
private fun ColumnScope.MeetCard(meet: TapMeet, pairing: HomePairing?, onConnect: () -> Unit, onNotNow: () -> Unit) {
    val palette = LocalDeskPalette.current
    val status = tapMeetStatus(meet, pairing)
    val session = meet.pairing(pairing)
    var slow by remember(session?.state) { mutableStateOf(false) }
    LaunchedEffect(session?.state) {
        delay(8_000)
        slow = true
    }
    DeviceFrame(name = meet.name, form = resolveDeviceForm(session?.device.orEmpty().ifEmpty { "phone" }, ""), picture = null, height = 128.dp)
    Text(meet.name, style = MaterialTheme.typography.headlineSmall, color = palette.ink, textAlign = TextAlign.Center)
    if (status.isNotEmpty()) {
        Text(
            status,
            style = MaterialTheme.typography.bodyMedium,
            color = if (meet.problem.isNotEmpty()) palette.error else palette.muted,
            textAlign = TextAlign.Center,
            modifier = Modifier.semantics { liveRegion = LiveRegionMode.Polite },
        )
    }
    // Versions before 1.10 still ask for the digits after a touch.
    if (slow && meet.problem.isEmpty() && session?.state == "waiting") {
        Text("If it asks for a code: ${session.code}", style = MaterialTheme.typography.bodySmall, color = palette.muted)
    }
    when {
        meet.done -> Unit
        meet.problem.isNotEmpty() -> OutlinedButton(onClick = onNotNow, modifier = Modifier.fillMaxWidth()) { Text("Close") }
        else -> {
            if (!meet.yes) Button(onClick = onConnect, modifier = Modifier.fillMaxWidth().heightIn(min = 52.dp)) { Text("Connect") }
            TextButton(onClick = onNotNow, modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp)) {
                Text(if (meet.yes) "Cancel" else "Not now", color = palette.muted)
            }
        }
    }
}

@Composable
private fun ConnectedDevice(name: String, person: HomePerson?, session: Session?) {
    val context = LocalContext.current
    var picture by remember(person?.fingerprint, person?.picture) {
        mutableStateOf(person?.let { DevicePictureStore.getCached(it.fingerprint, it.picture) })
    }
    LaunchedEffect(session, person?.fingerprint, person?.picture) {
        if (picture == null && person != null && person.picture.isNotEmpty()) {
            picture = DevicePictureStore.load(context, session, person.fingerprint, person.picture)
        }
    }
    DeviceFrame(name = name, form = person?.form ?: DeviceForm.Phone, picture = picture, height = 128.dp)
}

/** A ring that fills as the files go and closes into a check mark. */
@Composable
private fun SendRing(stage: SendStage, still: Boolean) {
    val palette = LocalDeskPalette.current
    val filled by animateFloatAsState(stage.fraction ?: 0f, if (still) tween(0) else DeskMotion.settleSpring(), label = "send-ring")
    val mark by animateFloatAsState(if (stage.done) 1f else 0f, if (still) tween(0) else DeskMotion.bounceSpring(), label = "send-mark")
    val color = if (stage.failed) palette.error else palette.live
    Box(Modifier.size(112.dp), contentAlignment = Alignment.Center) {
        Canvas(Modifier.fillMaxSize().clearAndSetSemantics {}) {
            val line = 8.dp.toPx()
            val box = Size(size.width - line, size.height - line)
            val at = Offset(line / 2, line / 2)
            drawArc(palette.well, 0f, 360f, false, at, box, style = Stroke(line))
            drawArc(color, -90f, 360f * filled.coerceIn(0f, 1f), false, at, box, style = Stroke(line, cap = StrokeCap.Round))
            if (mark > 0.01f) {
                val w = size.width * mark
                val c = center
                val check = Path().apply {
                    moveTo(c.x - w * 0.18f, c.y + w * 0.01f)
                    lineTo(c.x - w * 0.05f, c.y + w * 0.14f)
                    lineTo(c.x + w * 0.19f, c.y - w * 0.13f)
                }
                drawPath(check, color, style = Stroke(line, cap = StrokeCap.Round, join = StrokeJoin.Round))
            }
        }
        if (stage.fraction != null && !stage.done && !stage.failed) {
            Text("${(stage.fraction * 100).toInt()}%", style = MaterialTheme.typography.titleMedium, color = palette.ink)
        }
    }
}
