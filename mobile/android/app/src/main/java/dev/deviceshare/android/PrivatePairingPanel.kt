package dev.deviceshare.android

import android.graphics.Bitmap
import androidx.compose.foundation.Image
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.Box
import androidx.compose.ui.Alignment
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.material3.Button
import androidx.compose.material3.OutlinedButton
import com.google.zxing.BarcodeFormat
import com.google.zxing.qrcode.QRCodeWriter
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import bindings.Bindings
import bindings.Session
import kotlinx.coroutines.*
import org.json.JSONObject
import java.time.Instant

private class PrivateOffer(val id: String, val card: String, val code: String, val deadline: Instant)
private class PrivateIdentity(val name: String, val address: String, val pin: String, val deadline: Instant)

private fun readPrivateIdentity(json: JSONObject, deadline: Instant) =
    PrivateIdentity(json.getString("name"), json.getString("address"), json.getString("fingerprint"), deadline)

@Composable
internal fun PrivatePairingPanel(
    engine: Session,
    initialDraft: String,
    initialPreview: String? = null,
    isCurrent: () -> Boolean,
    registerCleanup: ((() -> Unit)?) -> Unit,
    onReview: (String, String, String) -> Unit,
) {
    val scope = rememberCoroutineScope()
    val current by rememberUpdatedState(isCurrent)
    val cleanup by rememberUpdatedState(registerCleanup)
    var epoch by remember { mutableLongStateOf(0) }
    var disposed by remember { mutableStateOf(false) }
    var busy by remember { mutableStateOf(false) }
    var scanning by remember { mutableStateOf(false) }
    var message by remember {
        mutableStateOf(if (initialPreview != null) "Card read locally."
            else if (initialDraft.isNotBlank()) "Private card read locally. Select Inspect to review it." else "")
    }
    var draft by remember { mutableStateOf(initialDraft) }
    var pasteOpen by remember { mutableStateOf(initialDraft.isNotBlank() && initialPreview == null) }
    var revealCard by remember { mutableStateOf(false) }
    var localPin by remember(engine) { mutableStateOf("") }
    var preview by remember { mutableStateOf(initialPreview?.let { raw ->
        runCatching {
            val value = JSONObject(raw)
            require(value.optString("kind") == "private_offer" && initialDraft.isNotBlank())
            readPrivateIdentity(value, Instant.parse(value.getString("expires_at")))
                .takeIf { Instant.now().isBefore(it.deadline) }
        }.getOrNull()
    }) }
    var offer by remember { mutableStateOf<PrivateOffer?>(null) }
    var result by remember { mutableStateOf<PrivateIdentity?>(null) }

    fun alive(revision: Long) = !disposed && epoch == revision && current()
    fun cancel(id: String) {
        // Exact offer cleanup can outlive this panel, but never starts a listener or connects.
        CoroutineScope(Dispatchers.IO).launch { runCatching { engine.cancelPrivatePairing(id) } }
    }
    fun clear(reason: String = "") {
        epoch++
        offer?.id?.let(::cancel)
        offer = null
        result = null
        draft = ""
        preview = null
        scanning = false
        busy = false
        revealCard = false
        pasteOpen = false
        message = reason
    }

    DisposableEffect(engine) {
        cleanup { clear() }
        onDispose {
            disposed = true
            clear()
            cleanup(null)
        }
    }

    LaunchedEffect(engine) {
        try {
            val status = withContext(Dispatchers.IO) { JSONObject(engine.call("GET", "status", "")) }
            if (!disposed && current()) localPin = status.optString("fingerprint")
        } catch (error: CancellationException) {
            throw error
        } catch (_: Exception) {
            if (!disposed && current()) message = "Could not read this device’s fingerprint."
        }
    }

    LaunchedEffect(offer, result, preview) {
        val active = offer
        val pending = result
        val deadline = active?.deadline ?: pending?.deadline ?: preview?.deadline ?: return@LaunchedEffect
        val revision = epoch
        while (alive(revision) && Instant.now().isBefore(deadline)) {
            delay(750)
            if (!alive(revision) || !Instant.now().isBefore(deadline)) break
            if (active != null && pending == null) {
                try {
                    val state = withContext(Dispatchers.IO) { JSONObject(engine.privatePairingStatus(active.id)) }
                    if (!alive(revision) || !Instant.now().isBefore(deadline)) break
                    when (state.optString("status")) {
                        "waiting" -> Unit
                        "verify_fingerprints_on_both_devices" -> {
                            result = readPrivateIdentity(state.getJSONObject("peer"), deadline)
                            offer = PrivateOffer(active.id, "", "", deadline)
                            return@LaunchedEffect
                        }
                        else -> { clear("Private offer is no longer available."); return@LaunchedEffect }
                    }
                } catch (error: CancellationException) {
                    throw error
                } catch (_: Exception) {
                    if (alive(revision)) clear("Could not check this private offer.")
                    return@LaunchedEffect
                }
            }
        }
        if (alive(revision) && !Instant.now().isBefore(deadline)) clear("This private pairing card expired.")
    }

    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Text("Private QR pairing", style = MaterialTheme.typography.titleMedium)
        Text("On the same private network. Both devices must approve the fingerprints.",
            style = MaterialTheme.typography.bodyMedium)
        if (scanning) {
            val scanEpoch = epoch
            QrScannerPanel(
                fallback = "Paste the private pairing card text instead.",
                onDecoded = decoded@{ raw ->
                    if (!scanning || !alive(scanEpoch)) return@decoded
                    clear()
                    val revision = epoch
                    val card = raw.trim()
                    if (card.isEmpty() || card.length > 1024) {
                        message = "Could not read the private pairing QR. Paste the card text instead."
                        return@decoded
                    }
                    busy = true
                    scope.launch {
                        try {
                            val inspected = withContext(Dispatchers.IO) {
                                val local = JSONObject(Bindings.inspectPrivatePairCard(card))
                                readPrivateIdentity(local, Instant.parse(local.getString("expires_at")))
                            }
                            if (alive(revision)) {
                                if (!Instant.now().isBefore(inspected.deadline)) {
                                    message = "This private pairing card expired."
                                } else {
                                    // The scanner only previews the verified card structure, never connects or trusts.
                                    draft = card
                                    preview = inspected
                                    message = "Card read locally."
                                }
                            }
                        } catch (error: CancellationException) {
                            throw error
                        } catch (_: Exception) {
                            if (alive(revision)) message = "Could not read the private pairing QR. Paste the card text instead."
                        } finally {
                            if (alive(revision)) busy = false
                        }
                    }
                },
                onError = {
                    if (scanning && alive(scanEpoch)) clear(it)
                },
                onCancel = {
                    if (scanning && alive(scanEpoch)) clear()
                },
            )
        } else if (offer == null && result == null) {
            Button(enabled = !busy, modifier = Modifier.fillMaxWidth(), onClick = {
                if (!current() || busy || offer != null || result != null) return@Button
                clear()
                scanning = true
            }) { Text("Scan private pairing QR") }
            OutlinedButton(enabled = !busy, modifier = Modifier.fillMaxWidth(), onClick = {
                if (!current() || busy || offer != null || result != null) return@OutlinedButton
                clear()
                val revision = epoch
                busy = true
                scope.launch {
                    // Close a late successful start even after the panel/activity has gone away.
                    withContext(NonCancellable) {
                        if (!alive(revision)) return@withContext
                        var issued: String? = null
                        try {
                            val state = withContext(Dispatchers.IO) { JSONObject(engine.startPrivatePairing(true)) }
                            val id = state.getString("id")
                            issued = id
                            val value = PrivateOffer(id, state.getString("offer_card"),
                                state.getString("code"), Instant.parse(state.getString("expires_at")))
                            if (alive(revision) && Instant.now().isBefore(value.deadline)) {
                                offer = value
                                issued = null
                            }
                        } catch (_: Exception) {
                            if (alive(revision)) message = "Could not open private pairing. Check your private listen address."
                        } finally {
                            issued?.let(::cancel)
                            if (alive(revision)) busy = false
                        }
                    }
                }
            }) { Text("Show my one-time QR") }

            TextButton(enabled = !busy, onClick = { pasteOpen = !pasteOpen }) { Text("Paste a pairing card") }
            if (pasteOpen) {
            OutlinedTextField(draft, {
                epoch++
                draft = it.take(1024)
                preview = null
                message = ""
            }, enabled = !busy, label = { Text("Private pairing card") }, modifier = Modifier.fillMaxWidth())
            TextButton(enabled = !busy && draft.isNotBlank(), onClick = {
                if (!current() || busy || draft.isBlank()) return@TextButton
                val cards = draft.trim()
                val revision = ++epoch
                preview = null
                message = ""
                busy = true
                scope.launch {
                    try {
                        val state = withContext(Dispatchers.IO) { JSONObject(Bindings.inspectPrivatePairCard(cards)) }
                        val value = readPrivateIdentity(state, Instant.parse(state.getString("expires_at")))
                        if (alive(revision)) {
                            if (Instant.now().isBefore(value.deadline)) preview = value
                            else clear("This private pairing card expired.")
                        }
                    } catch (error: CancellationException) {
                        throw error
                    } catch (_: Exception) {
                        if (alive(revision)) message = "Could not read the private pairing card."
                    } finally {
                        if (alive(revision)) busy = false
                    }
                }
            }) { Text("Inspect card without connecting") }
            }
            preview?.let { inspected ->
                Text("Unverified: ${incomingLiteral(inspected.name)} · ${incomingLiteral(inspected.address)}")
                Text(inspected.pin)
                TextButton(enabled = !busy, onClick = {
                    // An obsolete click may still be queued after the draft changed.
                    if (!current() || busy || preview !== inspected) return@TextButton
                    if (!Instant.now().isBefore(inspected.deadline)) {
                        clear("This private pairing card expired.")
                        return@TextButton
                    }
                    val wire = draft.trim()
                    clear()
                    val revision = epoch
                    busy = true
                    scope.launch {
                        if (!alive(revision)) return@launch
                        try {
                            val state = withContext(Dispatchers.IO) { JSONObject(engine.redeemPrivatePairing(wire, true)) }
                            if (alive(revision) && Instant.now().isBefore(inspected.deadline)) {
                                if (state.optString("status") == "verify_fingerprints_on_both_devices") {
                                    result = readPrivateIdentity(state.getJSONObject("peer"), inspected.deadline)
                                } else message = "Private pairing claim unavailable."
                            }
                        } catch (error: CancellationException) {
                            throw error
                        } catch (_: Exception) {
                            if (alive(revision)) message = "Private pairing claim unavailable."
                        } finally {
                            if (alive(revision)) busy = false
                        }
                    }
                }) { Text("Connect using this private card") }
            }
        }

        offer?.takeIf { it.code.isNotEmpty() }?.let { active ->
            Text("Scan from the other device. Expires in 3 minutes.", style = MaterialTheme.typography.bodyMedium)
            PrivatePairQr(active.card)
            TextButton(onClick = { revealCard = !revealCard }) {
                Text(if (revealCard) "Close card text" else "Show card text")
            }
            if (revealCard) {
                OutlinedTextField(active.card, {}, readOnly = true, label = { Text("Card (select to copy)") },
                    modifier = Modifier.fillMaxWidth())
                Text("One-time code: ${active.code}")
            }
        }
        result?.let { pending ->
            Text("Compare these complete fingerprints on a separate trusted channel.")
            Text("This device: $localPin")
            Text("${pending.name}: ${pending.pin}")
            TextButton(enabled = localPin.matches(Regex("[0-9a-fA-F]{64}")), onClick = {
                if (!current() || result !== pending) return@TextButton
                if (!Instant.now().isBefore(pending.deadline)) {
                    clear("This private pairing card expired.")
                    return@TextButton
                }
                clear()
                onReview(pending.name, pending.address, pending.pin)
            }) { Text("Review in the manual trust form") }
        }
        if (offer != null || result != null || busy || draft.isNotEmpty()) {
            TextButton(onClick = { clear("Private pairing cancelled.") }) { Text("Cancel private pairing") }
        }
        if (message.isNotEmpty()) Text(message)
    }
}

/** Render the shared engine's validated, expiring card locally; never use a remote QR service. */
@Composable
private fun PrivatePairQr(card: String) {
    val bitmap = remember(card) {
        runCatching {
            require(card.length in 1..1024)
            val matrix = QRCodeWriter().encode(card, BarcodeFormat.QR_CODE, 512, 512)
            val pixels = IntArray(matrix.width * matrix.height) { index ->
                if (matrix[index % matrix.width, index / matrix.width]) 0xff000000.toInt() else 0xffffffff.toInt()
            }
            Bitmap.createBitmap(pixels, matrix.width, matrix.height, Bitmap.Config.ARGB_8888).asImageBitmap()
        }.getOrNull()
    }
    Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
        if (bitmap != null) Image(bitmap, contentDescription = "One-time private pairing QR code",
            modifier = Modifier.size(240.dp))
        else Text("QR unavailable. Share the card text privately.")
    }
}
