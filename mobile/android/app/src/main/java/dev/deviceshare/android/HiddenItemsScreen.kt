package dev.deviceshare.android

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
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
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import bindings.Session
import dev.deviceshare.android.desk.DeskWallBackground
import dev.deviceshare.android.desk.LocalDeskPalette
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONArray

private data class ArchivedRow(
    val key: String,
    val digest: String,
    val name: String,
    val sender: String,
    val size: Long,
    val received: String,
)

@Composable
internal fun HiddenItemsScreen(
    session: Session?,
    onBack: () -> Unit,
) {
    val context = LocalContext.current
    val palette = LocalDeskPalette.current
    val scope = rememberCoroutineScope()

    var localHidden by remember { mutableStateOf(ReceivedFilesStore.hiddenRecords(context)) }
    var archived by remember(session) { mutableStateOf<List<ArchivedRow>>(emptyList()) }
    var message by remember { mutableStateOf("") }
    var shown by remember { mutableStateOf(20) }
    var confirmClear by remember { mutableStateOf(false) }

    LaunchedEffect(session) {
        val active = session ?: return@LaunchedEffect
        val loaded = withContext(Dispatchers.IO) {
            runCatching {
                val arr = JSONArray(active.archivedInbox())
                // Newest first; the engine lists oldest first.
                List(arr.length()) { i ->
                    val o = arr.getJSONObject(arr.length() - 1 - i)
                    ArchivedRow(
                        key = o.optString("transfer_key"),
                        digest = o.optString("digest"),
                        name = cleanUntrustedText(o.optString("name")),
                        sender = cleanUntrustedText(o.optString("sender")),
                        size = o.optLong("size"),
                        received = o.optString("received"),
                    )
                }
            }.getOrDefault(emptyList())
        }
        archived = loaded
    }

    Box(Modifier.fillMaxSize()) {
        DeskWallBackground()

        Column(
            Modifier
                .fillMaxSize()
                .safeDrawingPadding(),
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            Column(Modifier.widthIn(max = 680.dp).fillMaxSize()) {
                SubpageTopBar(title = "Hidden items", onBack = onBack)

                Column(
                    Modifier
                        .weight(1f)
                        .fillMaxWidth()
                        .verticalScroll(rememberScrollState())
                        .padding(horizontal = 16.dp, vertical = 8.dp),
                    verticalArrangement = Arrangement.spacedBy(16.dp),
                ) {
                    if (localHidden.isEmpty() && archived.isEmpty()) {
                        Text(
                            "No hidden items",
                            style = MaterialTheme.typography.bodyMedium,
                            color = palette.muted,
                            modifier = Modifier.padding(vertical = 24.dp),
                        )
                    } else {
                        if (localHidden.isNotEmpty()) {
                            Row(
                                Modifier.fillMaxWidth(),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.SpaceBetween,
                            ) {
                                Text("Hidden rows", style = MaterialTheme.typography.labelMedium, color = palette.muted)
                                TextButton(onClick = {
                                    ReceivedFilesStore.restoreAllHidden(context)
                                    localHidden = emptyList()
                                    message = "Restored"
                                }) { Text("Show all", color = palette.ink) }
                            }
                            Surface(
                                shape = RoundedCornerShape(16.dp),
                                color = palette.cardSurface,
                                border = BorderStroke(1.dp, palette.hairline),
                                modifier = Modifier.fillMaxWidth(),
                            ) {
                                Column {
                                    val rows = localHidden.take(shown)
                                    rows.forEachIndexed { index, item ->
                                        Row(
                                            Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 10.dp),
                                            verticalAlignment = Alignment.CenterVertically,
                                        ) {
                                            Column(Modifier.weight(1f)) {
                                                Text(receivedTitle(item), style = MaterialTheme.typography.bodyMedium, fontWeight = FontWeight.Medium, color = palette.ink, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                                Text("${cleanUntrustedText(item.sender)} · ${formatByteSize(item.size)}", style = MaterialTheme.typography.labelSmall, color = palette.muted)
                                            }
                                            TextButton(onClick = {
                                                ReceivedFilesStore.unhideItems(context, listOf(item.rowKey))
                                                localHidden = ReceivedFilesStore.hiddenRecords(context)
                                            }) { Text("Show", color = palette.ink) }
                                        }
                                        if (index < rows.lastIndex) HorizontalDivider(color = palette.hairline, modifier = Modifier.padding(horizontal = 16.dp))
                                    }
                                }
                            }
                        }
                        if (archived.isNotEmpty() && session != null) {
                            Text("Earlier items", style = MaterialTheme.typography.labelMedium, color = palette.muted)
                            Surface(
                                shape = RoundedCornerShape(16.dp),
                                color = palette.cardSurface,
                                border = BorderStroke(1.dp, palette.hairline),
                                modifier = Modifier.fillMaxWidth(),
                            ) {
                                Column {
                                    val rows = archived.take(shown)
                                    rows.forEachIndexed { index, row ->
                                        Row(
                                            Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 10.dp),
                                            verticalAlignment = Alignment.CenterVertically,
                                        ) {
                                            Column(Modifier.weight(1f)) {
                                                Text(row.name.ifBlank { "Item" }, style = MaterialTheme.typography.bodyMedium, fontWeight = FontWeight.Medium, color = palette.ink, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                                Text("${row.sender} · ${formatByteSize(row.size)}", style = MaterialTheme.typography.labelSmall, color = palette.muted)
                                            }
                                            TextButton(onClick = {
                                                scope.launch {
                                                    val ok = withContext(Dispatchers.IO) {
                                                        runCatching { session.restoreArchivedInbox(row.key, row.digest) }.getOrDefault(false)
                                                    }
                                                    if (ok) {
                                                        archived = archived.filterNot { it.key == row.key && it.digest == row.digest }
                                                        message = "Restored"
                                                    } else {
                                                        message = "Couldn’t restore"
                                                    }
                                                }
                                            }) { Text("Restore", color = palette.ink) }
                                        }
                                        if (index < rows.lastIndex) HorizontalDivider(color = palette.hairline, modifier = Modifier.padding(horizontal = 16.dp))
                                    }
                                }
                            }
                        }
                    }
                    if (localHidden.size > shown || archived.size > shown) {
                        TextButton(onClick = { shown += 20 }) { Text("Show more", color = palette.ink) }
                    }
                    if (localHidden.isNotEmpty() || archived.isNotEmpty()) {
                        Text("Forgotten after 30 days. Saved files stay where they are.", style = MaterialTheme.typography.bodySmall, color = palette.muted)
                        TextButton(onClick = {
                            if (!confirmClear) {
                                confirmClear = true
                                return@TextButton
                            }
                            confirmClear = false
                            scope.launch {
                                val ok = withContext(Dispatchers.IO) {
                                    ReceivedFilesStore.forgetHidden(context)
                                    runCatching { session?.forgetArchivedInbox() }.isSuccess
                                }
                                localHidden = ReceivedFilesStore.hiddenRecords(context)
                                if (ok) archived = emptyList()
                                message = if (ok) "Cleared" else "Couldn’t clear"
                            }
                        }) { Text(if (confirmClear) "Tap again to clear for good" else "Clear all", color = MaterialTheme.colorScheme.error) }
                    }
                    if (message.isNotBlank()) {
                        Text(message, style = MaterialTheme.typography.bodySmall, color = palette.muted)
                    }
                }
            }
        }
    }
}
