package dev.deviceshare.android

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONObject

private data class LocalPeerBook(val peers: Map<String,String>, val favorites: Map<String,String>, val groups: Map<String,Map<String,String>>)
private data class FavoriteReview(val peer: String,val pin: String,val desired: Boolean)
private data class GroupReview(val name: String,val present: Boolean,val old: Map<String,String>,val next: Map<String,String>)

private fun pinMap(value: JSONObject): Map<String,String> = value.keys().asSequence().associateWith { value.getString(it) }
private fun localPeerBook(raw: String): LocalPeerBook {
    val obj = JSONObject(raw)
    val peers = obj.getJSONArray("peers")
    require(peers.length() <= 64)
    val pins = (0 until peers.length()).associate {
        val row = peers.getJSONObject(it)
        row.getString("name") to row.getString("fingerprint")
    }
    val groups = obj.getJSONObject("groups")
    return LocalPeerBook(pins, pinMap(obj.getJSONObject("favorites")),
        groups.keys().asSequence().associateWith { pinMap(groups.getJSONObject(it)) })
}

@Composable
internal fun PeerBookPanel(engine: bindings.Session?, active: Boolean, blocked: Boolean) {
    var open by remember(engine, active) { mutableStateOf(false) }
    var book by remember(engine, active) { mutableStateOf<LocalPeerBook?>(null) }
    var groupName by remember(engine, active) { mutableStateOf("") }
    var selected by remember(engine, active) { mutableStateOf<Set<String>>(emptySet()) }
    var favoriteReview by remember(engine, active) { mutableStateOf<FavoriteReview?>(null) }
    var groupReview by remember(engine, active) { mutableStateOf<GroupReview?>(null) }
    var busy by remember(engine, active) { mutableStateOf(false) }
    var message by remember(engine, active) { mutableStateOf("") }
    val currentActive by rememberUpdatedState(active)
    val scope = rememberCoroutineScope()
    fun live() = currentActive && engine != null && TransferService.sessions.value === engine
    fun run(action: suspend (bindings.Session) -> Unit) {
        val session = engine ?: return
        if (!live() || busy || blocked) return
        busy = true; message = ""
        scope.launch {
            try { if (live()) action(session) }
            catch (e: CancellationException) { throw e }
            catch (_: Exception) {
                if (live()) { book = null; selected = emptySet(); message = "Change not confirmed. Reload and review before retrying." }
            } finally { if (live()) busy = false }
        }
    }
    suspend fun reload(session: bindings.Session) {
        val loaded = withContext(Dispatchers.IO) {
            check(TransferService.sessions.value === session)
            localPeerBook(session.peerBook())
        }
        if (live()) { book = loaded; selected = loaded.groups[groupName]?.keys ?: emptySet() }
    }
    TextButton(enabled = active && engine != null && !busy && !blocked, onClick = {
        open = !open
        if (!open) { book = null; selected = emptySet(); favoriteReview = null; groupReview = null; message = ""; groupName = "" }
    }) { Text(if (open) "Hide favorites and groups" else "Manage favorites and groups") }
    if (!open || !active || engine == null) return
    Text("Local shortcuts only. They never grant trust, change permissions or contact another device.", style = MaterialTheme.typography.bodySmall)
    TextButton(enabled = !busy && !blocked, onClick = { book = null; run { reload(it) } }) { Text("Load trusted device book") }
    book?.let { loaded ->
        Text("Favorites", style = MaterialTheme.typography.titleSmall)
        if (loaded.peers.isEmpty()) Text("No trusted devices.")
        for ((name,pin) in loaded.peers.toSortedMap()) {
            Row {
                Text(reviewedDeviceLiteral(name), modifier = Modifier.weight(1f).padding(8.dp))
                TextButton(enabled = !busy && !blocked, onClick = {
                    favoriteReview = FavoriteReview(name,pin,name !in loaded.favorites)
                }) { Text(if (name in loaded.favorites) "Remove favorite" else "Add favorite") }
            }
        }
        Text("Groups", style = MaterialTheme.typography.titleSmall)
        for ((name,members) in loaded.groups.toSortedMap()) {
            TextButton(enabled = !busy && !blocked, onClick = { groupName = name; selected = members.keys }) {
                Text("${reviewedDeviceLiteral(name)} · ${members.size} devices")
            }
        }
        OutlinedTextField(value = groupName, onValueChange = { value ->
            groupName = value.take(32); selected = loaded.groups[groupName]?.keys ?: emptySet()
        }, label = { Text("Group name") }, singleLine = true, enabled = !busy && !blocked)
        Text("Choose exact currently paired members to create or replace this group.", style = MaterialTheme.typography.bodySmall)
        for ((name,_) in loaded.peers.toSortedMap()) Row {
            Checkbox(checked = name in selected, enabled = !busy && !blocked, onCheckedChange = { chosen ->
                selected = if (chosen) selected + name else selected - name
            })
            Text(reviewedDeviceLiteral(name))
        }
        val valid = Regex("[A-Za-z0-9][A-Za-z0-9_-]{0,31}").matches(groupName)
        TextButton(enabled = valid && selected.isNotEmpty() && !busy && !blocked, onClick = {
            val old = loaded.groups[groupName]
            groupReview = GroupReview(groupName, old != null, old ?: emptyMap(), selected.associateWith { requireNotNull(loaded.peers[it]) })
        }) { Text("Review group membership") }
        TextButton(enabled = groupName in loaded.groups && !busy && !blocked, onClick = {
            groupReview = GroupReview(groupName,true,requireNotNull(loaded.groups[groupName]),emptyMap())
        }) { Text("Review group removal") }
    }
    favoriteReview?.let { r ->
        val scroll = rememberScrollState()
        AlertDialog(onDismissRequest = { favoriteReview = null }, title = { Text(if (r.desired) "Add favorite?" else "Remove favorite?") },
            text = { Column(Modifier.heightIn(max = 260.dp).verticalScroll(scroll)) { Text("Device: ${reviewedDeviceLiteral(r.peer)}\nFingerprint: ${r.pin}\nNo trust or transfer changes.") } },
            confirmButton = { TextButton(enabled = !busy && !blocked && scroll.maxValue != Int.MAX_VALUE && scroll.value == scroll.maxValue, onClick = {
                favoriteReview = null
                run { session ->
                    val confirmed = withContext(Dispatchers.IO) { check(TransferService.sessions.value === session); session.setPeerFavorite(r.peer,r.pin,r.desired) }
                    check(confirmed); if (live()) { reload(session); message = "Favorite updated locally." }
                }
            }) { Text("Confirm favorite change") } }, dismissButton = { TextButton(onClick = { favoriteReview = null }) { Text("Cancel") } })
    }
    groupReview?.let { r ->
        val scroll = rememberScrollState()
        AlertDialog(onDismissRequest = { groupReview = null }, title = { Text("Review exact group change") },
            text = {
                Column(Modifier.heightIn(max = 340.dp).verticalScroll(scroll), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Text("Group: ${reviewedDeviceLiteral(r.name)}")
                    Text("Previous members:")
                    if (r.old.isEmpty()) Text("New group")
                    for ((name,pin) in r.old.toSortedMap()) Text("${reviewedDeviceLiteral(name)}\n$pin")
                    Text("New members:")
                    if (r.next.isEmpty()) Text("Remove group")
                    for ((name,pin) in r.next.toSortedMap()) Text("${reviewedDeviceLiteral(name)}\n$pin")
                    Text("Only local saved membership changes. Stale membership and changed identities are rejected.")
                }
            }, confirmButton = {
                TextButton(enabled = !busy && !blocked && scroll.maxValue != Int.MAX_VALUE && scroll.value == scroll.maxValue, onClick = {
                    groupReview = null
                    run { session ->
                        val confirmed = withContext(Dispatchers.IO) {
                            check(TransferService.sessions.value === session)
                            session.setPeerGroup(r.name,r.present,JSONObject(r.old).toString(),JSONObject(r.next).toString())
                        }
                        check(confirmed)
                        if (live()) { reload(session); message = "Group updated locally." }
                    }
                }) { Text("Confirm group change") }
            }, dismissButton = { TextButton(onClick = { groupReview = null }) { Text("Cancel") } })
    }
    if (message.isNotBlank()) Text(message, style = MaterialTheme.typography.bodySmall)
}
