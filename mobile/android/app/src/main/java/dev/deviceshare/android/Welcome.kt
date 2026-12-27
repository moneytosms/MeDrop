package dev.deviceshare.android

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.FilterChip
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp

/** First run: what to call this device, what it is and who can send to it. */
@Composable
internal fun WelcomeSheet(
    currentName: String,
    tablet: Boolean,
    onSkip: () -> Unit,
    onDone: (name: String, kind: String, visibility: String, atBoot: Boolean) -> Unit,
) {
    var name by rememberSaveable { mutableStateOf(currentName) }
    var kind by rememberSaveable { mutableStateOf(if (tablet) "tablet" else "phone") }
    var who by rememberSaveable { mutableStateOf("everyone") }
    var atBoot by rememberSaveable { mutableStateOf(false) }

    AlertDialog(
        onDismissRequest = onSkip,
        title = { Text("Set up MeDrop") },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                OutlinedTextField(name, { if (it.toByteArray().size <= 63) name = it }, label = { Text("Name") }, singleLine = true)
                Text("This is a")
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    listOf("phone" to "Phone", "tablet" to "Tablet").forEach { (value, label) ->
                        FilterChip(selected = kind == value, onClick = { kind = value }, label = { Text(label) })
                    }
                }
                Text("Who can send to me")
                Column {
                    listOf("everyone" to "Everyone nearby", "mine" to "My devices", "off" to "Off").forEach { (value, label) ->
                        FilterChip(selected = who == value, onClick = { who = value }, label = { Text(label) })
                    }
                }
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                    Text("Start with the phone")
                    Switch(checked = atBoot, onCheckedChange = { atBoot = it })
                }
            }
        },
        confirmButton = { TextButton(onClick = { onDone(name.trim().ifBlank { currentName }, kind, who, atBoot) }) { Text("Add my first device") } },
        dismissButton = { TextButton(onClick = onSkip) { Text("Skip") } },
    )
}
