package dev.deviceshare.android

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject
import java.time.Instant

private data class IncomingRequest(
    val id: String, val peer: String, val fingerprint: String, val key: String,
    val name: String, val relative: String, val kind: String, val digest: String,
    val size: Long, val destination: String, val conflict: String,
    val times: Boolean, val permissions: Boolean, val mtime: String, val mode: String,
    val state: String, val expiry: Instant
)

private fun incomingRows(raw: String): List<IncomingRequest> {
    val values = JSONArray(raw)
    require(values.length() <= 64)
    return List(values.length()) { i ->
        val n = values.getJSONObject(i)
        IncomingRequest(n.getString("id"), n.getString("peer"), n.getString("fingerprint"),
            n.getString("transfer_key"), n.getString("name"), n.optString("relative"),
            n.getString("kind"), n.getString("sha256"), n.getLong("size"),
            n.optString("receiving_directory"), n.getString("conflict_policy"),
            n.getBoolean("preserve_times"), n.getBoolean("preserve_permissions"),
            n.optString("mtime"), n.optString("mode"), n.getString("state"),
            Instant.parse(n.getString("expires")))
    }.also { rows -> require(rows.map { it.id }.distinct().size == rows.size) }
}

// Keep directionality/format and control characters inert in the review.
internal fun incomingLiteral(value: String): String = buildString {
    append('"')
    var index = 0
    while (index < value.length) {
        val cp = Character.codePointAt(value, index)
        index += Character.charCount(cp)
        val category = Character.getType(cp)
        when {
            cp == '"'.code || cp == '\\'.code -> { append('\\'); appendCodePoint(cp) }
            Character.isISOControl(cp) || category == Character.FORMAT.toInt() ||
                category == Character.LINE_SEPARATOR.toInt() || category == Character.PARAGRAPH_SEPARATOR.toInt() ||
                category == Character.SURROGATE.toInt() ->
                append(if (cp <= 0xffff) "\\u" + cp.toString(16).padStart(4, '0')
                    else "\\U" + cp.toString(16).padStart(8, '0'))
            else -> appendCodePoint(cp)
        }
    }
    append('"')
}

private data class IncomingDecision(val request: IncomingRequest, val action: String)

private fun incomingReviewText(d: IncomingDecision): String = with(d.request) {
    listOf("Request: $id", "Peer: ${incomingLiteral(peer)}",
        "Fingerprint: $fingerprint", "Transfer key: ${incomingLiteral(key)}",
        "Name: ${incomingLiteral(name)}", "Relative path: ${incomingLiteral(relative)}",
        "Kind: $kind", "Bytes: $size", "SHA-256: $digest",
        "Destination: " + if (destination.isBlank()) "private inbox" else incomingLiteral(destination),
        "Conflict policy: $conflict", "Keep times: $times (${incomingLiteral(mtime)})",
        "Keep mode: $permissions (${incomingLiteral(mode)})", "State: $state", "Expires: $expiry",
        if (d.action == "approve") "Allows this item to arrive. Delivery is not confirmed." else
            "Blocks this request; does not delete saved or staged bytes.",
        if (d.action == "approve" && conflict == "replace") "Configured replacement policy can overwrite an existing file." else ""
    ).filter { it.isNotEmpty() }.joinToString("\n")
}

@Composable
internal fun IncomingApprovalPanel(engine: bindings.Session?, active: Boolean, blocked: Boolean) {
    // Never retain a reviewed request across foreground loss or engine switch.
    var open by remember(engine, active) { mutableStateOf(false) }
    var rows by remember(engine, active) { mutableStateOf<List<IncomingRequest>?>(null) }
    var policy by remember(engine, active) { mutableStateOf<Boolean?>(null) }
    var busy by remember(engine, active) { mutableStateOf(false) }
    var message by remember(engine, active) { mutableStateOf("") }
    var decision by remember(engine, active) { mutableStateOf<IncomingDecision?>(null) }
    var policyReview by remember(engine, active) { mutableStateOf<Boolean?>(null) }
    val currentActive by rememberUpdatedState(active)
    val scope = rememberCoroutineScope()
    fun live() = currentActive && engine != null && TransferService.sessions.value === engine
    fun run(action: suspend (bindings.Session) -> Unit) {
        val session = engine ?: return
        if (!live() || blocked || busy) return
        busy = true
        message = ""
        scope.launch {
            try {
                if (!live()) return@launch
                action(session)
            } catch (e: CancellationException) { throw e }
            catch (_: Exception) {
                if (live()) {
                    rows = null; policy = null
                    message = "Operation not confirmed. Reload incoming requests before retrying."
                }
            } finally {
                if (live()) busy = false
            }
        }
    }
    TextButton(enabled = active && engine != null && !blocked && !busy, onClick = {
        open = !open
        if (!open) { rows = null; policy = null; decision = null; policyReview = null; message = "" }
    }) { Text(if (open) "Hide native incoming requests" else "Native incoming requests") }
    if (!open || !active || engine == null) return
    Text("Review native transfers before receiving content when manual approval is enabled. Each item is reviewed separately.",
        style = MaterialTheme.typography.bodySmall)
    Text("Default policy: " + when (policy) {
        true -> "Review required for inheriting devices"
        false -> "Automatic for permitted inheriting trusted senders"
        null -> "Not loaded"
    })
    TextButton(enabled = !busy && !blocked, onClick = {
        rows = null; policy = null
        run { session ->
            val result = withContext(Dispatchers.IO) {
                check(TransferService.sessions.value === session)
                incomingRows(session.incomingRequests()) to session.incomingApprovalPolicy()
            }
            if (live()) { rows = result.first; policy = result.second }
        }
    }) { Text("Load incoming requests") }
    TextButton(enabled = !busy && !blocked && policy != null, onClick = { policyReview = policy?.not() }) {
        Text("Review default policy change")
    }
    IncomingPeerPolicyPanel(engine, active, blocked || busy) {
        rows = null
        message = "Peer policy changed. Reload incoming requests."
    }
    if (message.isNotBlank()) Text(message, style = MaterialTheme.typography.bodySmall)
    if (rows?.isEmpty() == true) Text("No incoming requests.")
    for (n in rows.orEmpty()) {
        Text("${incomingLiteral(n.name)} · ${n.size} bytes")
        Text("${incomingLiteral(n.peer)} · ${n.state}", style = MaterialTheme.typography.bodySmall)
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            val liveNotice = Instant.now().isBefore(n.expiry)
            if (n.state == "pending") TextButton(enabled = liveNotice && !busy && !blocked, onClick = {
                if (live() && Instant.now().isBefore(n.expiry)) decision = IncomingDecision(n, "approve")
            }) { Text("Review approval") }
            if (n.state == "pending" || n.state == "approved") TextButton(enabled = liveNotice && !busy && !blocked, onClick = {
                if (live() && Instant.now().isBefore(n.expiry)) decision = IncomingDecision(n, "decline")
            }) { Text("Review decline") }
        }
    }
    decision?.let { d ->
        val scroll = rememberScrollState()
        val fullyReviewed = scroll.maxValue != Int.MAX_VALUE && scroll.value >= scroll.maxValue
        AlertDialog(onDismissRequest = { decision = null },
            title = { Text("Review exact incoming item") },
            text = { Column(Modifier.heightIn(max = 420.dp).verticalScroll(scroll)) { Text(incomingReviewText(d)) } },
            confirmButton = { TextButton(enabled = fullyReviewed && !busy && !blocked && Instant.now().isBefore(d.request.expiry), onClick = {
                if (!live() || !Instant.now().isBefore(d.request.expiry)) { decision = null; message = "Request expired or engine changed. Reload."; return@TextButton }
                decision = null
                run { session ->
                    val reply = withContext(Dispatchers.IO) {
                        check(TransferService.sessions.value === session)
                        session.decideIncoming(d.request.id, d.action, d.request.state)
                    }
                    check(reply == if (d.action == "approve") "approved" else "declined")
                    if (live()) { rows = null; message = "Incoming decision confirmed. Delivery is not confirmed. Reload requests." }
                }
            }) { Text(if (d.action == "approve") "Approve exact item" else "Decline exact item") } },
            dismissButton = { TextButton(onClick = { decision = null }) { Text("Cancel") } })
    }
    policyReview?.let { required ->
        AlertDialog(onDismissRequest = { policyReview = null }, title = { Text("Change default native receiving policy?") },
            text = { Text(if (required) "Require explicit approval for each inheriting native incoming item. Device overrides still apply. Existing approval notices are invalidated." else
                "Turning default review off restores automatic acceptance for permitted inheriting trusted senders, including queued items. Device overrides still apply. Existing approval notices are invalidated.") },
            confirmButton = { TextButton(enabled = !busy && !blocked, onClick = {
                policyReview = null
                run { session ->
                    val reply = withContext(Dispatchers.IO) {
                        check(TransferService.sessions.value === session)
                        session.setIncomingApprovalPolicy(required)
                    }
                    check(reply == required)
                    if (live()) { policy = required; rows = null; message = "Receiving policy saved. Reload requests." }
                }
            }) { Text(if (required) "Require review" else "Allow automatic receiving") } },
            dismissButton = { TextButton(onClick = { policyReview = null }) { Text("Cancel") } })
    }
}
