package dev.deviceshare.android

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.DialogProperties

/** First run: one question, whether to receive, with the name others will see. */
@Composable
internal fun WelcomeSheet(
    currentName: String,
    askReceive: Boolean, // false when receiving was already answered
    onSkip: (name: String) -> Unit,
    onDone: (name: String) -> Unit,
) {
    var name by rememberSaveable { mutableStateOf(currentName) }
    fun chosen() = name.trim().ifBlank { currentName }

    AlertDialog(
        onDismissRequest = { onSkip(chosen()) },
        // A stray touch outside must not answer it.
        properties = DialogProperties(dismissOnClickOutside = false),
        title = { Text(if (askReceive) "Receive files here?" else "Name this device") },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                OutlinedTextField(name, { if (it.toByteArray().size <= 63) name = it }, label = { Text("Name others see") }, singleLine = true)
                if (askReceive) Text("People nearby can send to you. You accept each time unless it’s your own device.")
            }
        },
        confirmButton = { TextButton(onClick = { onDone(chosen()) }) { Text(if (askReceive) "Turn on" else "Done") } },
        dismissButton = if (askReceive) {
            { TextButton(onClick = { onSkip(chosen()) }) { Text("Not now") } }
        } else null,
    )
}
