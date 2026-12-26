package dev.deviceshare.android

import android.content.Intent
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Checkbox
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.SwitchDefaults
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import bindings.Session
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject
import java.io.File

/**
 * Connection settings: automatic vs chosen private address, private QR pairing,
 * manual pairing by address + security code, Tailscale source, this device's
 * security code, connection check, and staged file cleanup.
 */
@Composable
internal fun ConnectionScreen(
    self: HomeSelf,
    session: Session?,
    listening: HomeListening,
    onBack: () -> Unit,
    onRestartWithListen: (String) -> Unit,
    onStopEngine: () -> Unit,
) {
    val context = LocalContext.current
    val scheme = MaterialTheme.colorScheme
    val scope = rememberCoroutineScope()

    var listenMode by remember { mutableStateOf(AppSettings.listen(context)) }
    var advertise by remember { mutableStateOf(AppSettings.advertise(context)) }
    var localEndpoints by remember { mutableStateOf<List<String>>(emptyList()) }
    var checkMessage by remember { mutableStateOf("") }
    var manualOpen by remember { mutableStateOf(false) }
    var pairName by remember { mutableStateOf("") }
    var pairAddr by remember { mutableStateOf("") }
    var pairPin by remember { mutableStateOf("") }
    var pairConfirmed by remember { mutableStateOf(false) }
    var pairMessage by remember { mutableStateOf("") }
    var cleanupConfirm by remember { mutableStateOf(false) }
    var cleanupMessage by remember { mutableStateOf("") }
    var tailnetSource by remember { mutableStateOf(AppSettings.tailnetSource(context)) }
    var trustedPeers by remember { mutableStateOf<List<JSONObject>>(emptyList()) }

    LaunchedEffect(Unit) {
        localEndpoints = withContext(Dispatchers.IO) { privateNetworkEndpoints() }
    }
    LaunchedEffect(session) {
        val active = session ?: return@LaunchedEffect
        trustedPeers = withContext(Dispatchers.IO) {
            runCatching {
                val raw = active.call("GET", "peers", "")
                val arr = if (raw.trim() == "null") JSONArray() else JSONArray(raw)
                List(arr.length()) { arr.getJSONObject(it) }
            }.getOrDefault(emptyList())
        }
    }

    Column(
        Modifier
            .fillMaxSize()
            .background(scheme.background)
            .safeDrawingPadding(),
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        Column(Modifier.widthIn(max = 680.dp).fillMaxSize()) {
        SubpageTopBar(title = "Connection", onBack = onBack)

        Column(
            Modifier
                .weight(1f)
                .fillMaxWidth()
                .verticalScroll(rememberScrollState())
                .padding(horizontal = 16.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(16.dp),
        ) {
            // Address mode
            Text("Address", style = MaterialTheme.typography.labelMedium, color = scheme.onSurfaceVariant)
            Surface(
                shape = RoundedCornerShape(16.dp),
                color = scheme.surface,
                border = BorderStroke(1.dp, scheme.outlineVariant),
                modifier = Modifier.fillMaxWidth(),
            ) {
                Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Text(
                        when {
                            listenMode == "auto" && listening.on -> "Automatic · ${self.address.ifBlank { "ready" }}"
                            listenMode == "auto" -> "Automatic"
                            else -> listenMode
                        },
                        style = MaterialTheme.typography.bodyMedium,
                        fontWeight = FontWeight.Medium,
                    )
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        OutlinedButton(
                            onClick = {
                                listenMode = "auto"
                                AppSettings.setListen(context, "auto")
                                onRestartWithListen("auto")
                            },
                            shape = RoundedCornerShape(10.dp),
                            border = BorderStroke(1.dp, if (listenMode == "auto") scheme.primary else scheme.outlineVariant),
                            contentPadding = PaddingValues(horizontal = 8.dp),
                            modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                        ) { Text("Automatic", color = scheme.onSurface, maxLines = 1) }
                        OutlinedButton(
                            onClick = {
                                listenMode = "127.0.0.1:49821"
                                AppSettings.setListen(context, "127.0.0.1:49821")
                                onRestartWithListen("127.0.0.1:49821")
                            },
                            shape = RoundedCornerShape(10.dp),
                            border = BorderStroke(1.dp, if (listenMode == "127.0.0.1:49821") scheme.primary else scheme.outlineVariant),
                            contentPadding = PaddingValues(horizontal = 8.dp),
                            modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                        ) { Text("This phone only", color = scheme.onSurface, maxLines = 1) }
                    }
                    for (ep in localEndpoints) {
                        OutlinedButton(
                            onClick = {
                                listenMode = ep
                                AppSettings.setListen(context, ep)
                                onRestartWithListen(ep)
                            },
                            shape = RoundedCornerShape(10.dp),
                            border = BorderStroke(1.dp, if (listenMode == ep) scheme.primary else scheme.outlineVariant),
                            modifier = Modifier.fillMaxWidth(),
                        ) { Text("Use $ep", color = scheme.onSurface) }
                    }
                    if (listenMode != "auto") {
                        Row(
                            Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.SpaceBetween,
                        ) {
                            Text("Share address nearby", style = MaterialTheme.typography.bodyMedium)
                            Switch(
                                checked = advertise,
                                colors = SwitchDefaults.colors(
                                    checkedThumbColor = scheme.onPrimary,
                                    checkedTrackColor = scheme.primary,
                                    uncheckedThumbColor = scheme.surface,
                                    uncheckedTrackColor = LocalWellColor.current,
                                    uncheckedBorderColor = scheme.outlineVariant,
                                    checkedBorderColor = androidx.compose.ui.graphics.Color.Transparent,
                                ),
                                onCheckedChange = { want ->
                                advertise = want
                                AppSettings.setAdvertise(context, want)
                                context.startService(
                                    Intent(context, TransferService::class.java)
                                        .setAction(TransferService.CONFIGURE)
                                        .putExtra("advertise", want),
                                )
                            })
                        }
                    }
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Button(
                            enabled = session != null,
                            onClick = {
                                val active = session ?: return@Button
                                scope.launch {
                                    checkMessage = withContext(Dispatchers.IO) {
                                        runCatching {
                                            val st = JSONObject(active.call("GET", "status", ""))
                                            val addr = st.optString("address").ifBlank { "not listening" }
                                            "Running · $addr"
                                        }.getOrElse { "Not responding" }
                                    }
                                }
                            },
                            shape = RoundedCornerShape(10.dp),
                            colors = ButtonDefaults.buttonColors(
                                containerColor = scheme.primary,
                                contentColor = scheme.onPrimary,
                            ),
                            modifier = Modifier.weight(1f),
                        ) { Text("Check connection") }
                        if (session != null) {
                            OutlinedButton(
                                onClick = onStopEngine,
                                shape = RoundedCornerShape(10.dp),
                                border = BorderStroke(1.dp, scheme.outlineVariant),
                            ) { Text("Stop", color = scheme.onSurface) }
                        }
                    }
                    if (checkMessage.isNotBlank()) {
                        Text(checkMessage, style = MaterialTheme.typography.labelSmall, color = scheme.onSurfaceVariant)
                    }
                }
            }

            // This device's security code
            if (self.fingerprint.isNotEmpty()) {
                Text("This device’s security code", style = MaterialTheme.typography.labelMedium, color = scheme.onSurfaceVariant)
                Surface(
                    shape = RoundedCornerShape(16.dp),
                    color = scheme.surface,
                    border = BorderStroke(1.dp, scheme.outlineVariant),
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Text(
                        self.fingerprint.chunked(4).joinToString(" "),
                        fontFamily = FontFamily.Monospace,
                        style = MaterialTheme.typography.bodySmall,
                        modifier = Modifier.padding(16.dp),
                    )
                }
            }

            // Private QR pairing
            if (session != null && isPrivatePairEndpoint(self.address)) {
                Surface(
                    shape = RoundedCornerShape(16.dp),
                    color = scheme.surface,
                    border = BorderStroke(1.dp, scheme.outlineVariant),
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Column(Modifier.padding(16.dp)) {
                        PrivatePairingPanel(
                            engine = session,
                            initialDraft = "",
                            isCurrent = { TransferService.sessions.value === session },
                            registerCleanup = {},
                            onReview = { name, addr, pin ->
                                pairName = name
                                pairAddr = addr
                                pairPin = pin
                                pairConfirmed = false
                                manualOpen = true
                            },
                        )
                    }
                }
            }

            // Manual pair by address + security code
            Surface(
                shape = RoundedCornerShape(16.dp),
                color = scheme.surface,
                border = BorderStroke(1.dp, scheme.outlineVariant),
                modifier = Modifier.fillMaxWidth(),
            ) {
                Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    Row(
                        Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween,
                    ) {
                        Text("Add by address", style = MaterialTheme.typography.bodyMedium, fontWeight = FontWeight.Medium)
                        TextButton(onClick = { manualOpen = !manualOpen }) {
                            Text(if (manualOpen) "Hide" else "Open", color = scheme.primary)
                        }
                    }
                    if (manualOpen) {
                        OutlinedTextField(pairName, { pairName = it.take(63) }, label = { Text("Device name") }, singleLine = true, modifier = Modifier.fillMaxWidth())
                        OutlinedTextField(pairAddr, { pairAddr = it.take(128) }, label = { Text("Address and port") }, singleLine = true, modifier = Modifier.fillMaxWidth())
                        OutlinedTextField(pairPin, { pairPin = it.trim().take(64) }, label = { Text("Security code") }, singleLine = true, modifier = Modifier.fillMaxWidth())
                        Row(
                            Modifier.fillMaxWidth().clickable { pairConfirmed = !pairConfirmed },
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Checkbox(checked = pairConfirmed, onCheckedChange = { pairConfirmed = it })
                            Text("I checked this code on the other device", style = MaterialTheme.typography.bodySmall)
                        }
                        val canPair = session != null && pairConfirmed && pairName.isNotBlank() &&
                            pairAddr.isNotBlank() && isSafeHexId(pairPin.lowercase())
                        Button(
                            enabled = canPair,
                            onClick = {
                                val active = session ?: return@Button
                                scope.launch {
                                    pairMessage = withContext(Dispatchers.IO) {
                                        runCatching {
                                            val payload = JSONObject()
                                                .put("name", pairName.trim())
                                                .put("address", pairAddr.trim())
                                                .put("fingerprint", pairPin.trim().lowercase())
                                                .put("permissions", JSONObject().put("files", true).put("text", true).put("clipboard", true))
                                            active.call("POST", "peers", payload.toString())
                                            "Added"
                                        }.getOrElse { friendlyErrorText(it.message.orEmpty()) }
                                    }
                                }
                            },
                            shape = RoundedCornerShape(10.dp),
                            colors = ButtonDefaults.buttonColors(containerColor = scheme.primary, contentColor = scheme.onPrimary),
                            modifier = Modifier.fillMaxWidth(),
                        ) { Text("Add device") }
                        if (pairMessage.isNotBlank()) Text(pairMessage, style = MaterialTheme.typography.bodySmall, color = scheme.onSurfaceVariant)
                    }
                }
            }

            // Tailscale source + approval + cleanup
            Surface(
                shape = RoundedCornerShape(16.dp),
                color = scheme.surface,
                border = BorderStroke(1.dp, scheme.outlineVariant),
                modifier = Modifier.fillMaxWidth(),
            ) {
                Column {
                    if (trustedPeers.isNotEmpty()) {
                        ValueRow("Tailscale list", tailnetSource?.name ?: "Off") {
                            val next = if (tailnetSource == null) {
                                val p = trustedPeers.first()
                                AppSettings.TailnetSource(p.optString("name"), p.optString("fingerprint"))
                            } else null
                            tailnetSource = next
                            AppSettings.setTailnetSource(context, next)
                        }
                        HorizontalDivider(color = scheme.outlineVariant, modifier = Modifier.padding(horizontal = 16.dp))
                    }
                    ValueRow("Clear temporary files", "Clean up") { cleanupConfirm = true }
                }
            }
            if (cleanupMessage.isNotBlank()) {
                Text(cleanupMessage, style = MaterialTheme.typography.bodySmall, color = scheme.onSurfaceVariant)
            }

            if (session != null) {
                Surface(
                    shape = RoundedCornerShape(16.dp),
                    color = scheme.surface,
                    border = BorderStroke(1.dp, scheme.outlineVariant),
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Column(Modifier.padding(16.dp)) {
                        IncomingApprovalPanel(session, true, false)
                    }
                }
            }

            Spacer(Modifier.height(16.dp))
        }
        }
    }

    if (cleanupConfirm && session != null) {
        AlertDialog(
            onDismissRequest = { cleanupConfirm = false },
            title = { Text("Clear temporary files?") },
            text = { Text("Only finished outgoing copies are removed.") },
            confirmButton = {
                TextButton(onClick = {
                    cleanupConfirm = false
                    scope.launch {
                        cleanupMessage = withContext(Dispatchers.IO) {
                            runCatching {
                                val raw = session.call("GET", "queue", "")
                                val arr = if (raw.trim() == "null") JSONArray() else JSONArray(raw)
                                val jobs = List(arr.length()) { arr.getJSONObject(it) }
                                val active = jobs.filter { it.optString("status") in setOf("queued", "sending", "paused", "failed") }
                                    .mapNotNull { it.optString("source_path").takeIf(String::isNotEmpty) }
                                    .toSet()
                                val outbox = File(context.filesDir, "outbox")
                                var removed = 0
                                val now = System.currentTimeMillis()
                                outbox.listFiles()?.forEach { child ->
                                    if (now - child.lastModified() > 60_000L && active.none { it.startsWith(child.absolutePath) }) {
                                        if (child.deleteRecursively()) removed++
                                    }
                                }
                                if (removed == 0) "Nothing to clear" else "Cleared ${countLabel(removed, "copy")}"
                            }.getOrElse { "Couldn’t clear" }
                        }
                    }
                }) { Text("Clear") }
            },
            dismissButton = { TextButton(onClick = { cleanupConfirm = false }) { Text("Cancel") } },
        )
    }
}
