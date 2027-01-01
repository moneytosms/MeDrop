package dev.deviceshare.android

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.ModalBottomSheetProperties
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.SheetValue
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import dev.deviceshare.android.desk.AnimatedCheckmark
import dev.deviceshare.android.desk.LocalDeskPalette
import dev.deviceshare.android.desk.RollingCodeText
import kotlinx.coroutines.delay

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun PairingRequestSheet(
    pairing: HomePairing,
    error: String,
    onConfirm: (mine: Boolean) -> Unit,
    onCancel: () -> Unit,
) {
    val palette = LocalDeskPalette.current
    LaunchedEffect(pairing.id, pairing.state) {
        if (pairing.state == "done") {
            delay(1400)
            onCancel()
        }
    }
    ModalBottomSheet(
        onDismissRequest = onCancel,
        // Half open, a small screen hides two of the three answers.
        sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true),
        containerColor = palette.cardSurface,
        scrimColor = Color.Black.copy(alpha = 0.34f),
        shape = RoundedCornerShape(topStart = 20.dp, topEnd = 20.dp),
    ) {
        Column(
            Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(start = 20.dp, end = 20.dp, bottom = 28.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(16.dp),
        ) {
            SheetHeader(title = cleanUntrustedText(pairing.name), onClose = onCancel)
            val pairForm = resolveDeviceForm(pairing.device, "")
            DeviceFrame(
                name = pairing.name,
                form = pairForm,
                picture = null,
                height = if (pairForm == DeviceForm.Computer || pairForm.isBox()) 60.dp else 76.dp,
            )
            if (pairing.code.isNotEmpty() && (pairing.state == "compare" || pairing.state == "waiting")) {
                RollingCodeText(
                    code = pairing.code,
                    color = palette.ink,
                )
            }
            if (pairing.state == "done") {
                AnimatedCheckmark(visible = true, color = palette.live, size = 28.dp)
            }
            Text(
                pairingStatusText(pairing.state, pairing.reason),
                style = MaterialTheme.typography.bodyMedium,
                color = if (pairing.state == "failed") palette.error else palette.muted,
                textAlign = TextAlign.Center,
            )
            if (pairing.state == "compare") {
                Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Button(
                        onClick = { onConfirm(true) },
                        shape = CircleShape,
                        colors = ButtonDefaults.buttonColors(
                            containerColor = palette.ink,
                            contentColor = if (palette.dark) Color(0xFF141413) else Color.White,
                        ),
                        modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                    ) { Text("Yes, it’s mine", fontWeight = FontWeight.Medium) }
                    OutlinedButton(
                        onClick = { onConfirm(false) },
                        shape = CircleShape,
                        border = BorderStroke(1.dp, palette.hairline),
                        modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                    ) { Text("Yes, it’s someone else’s", color = palette.ink) }
                    TextButton(
                        onClick = onCancel,
                        modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                    ) { Text("No", color = palette.muted) }
                }
            } else if (pairing.state == "failed") {
                OutlinedButton(
                    onClick = onCancel,
                    shape = CircleShape,
                    border = BorderStroke(1.dp, palette.hairline),
                    modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                ) { Text("Close", color = palette.ink) }
            }
            if (error.isNotBlank()) Text(error, color = palette.error, style = MaterialTheme.typography.bodySmall)
        }
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun IncomingRequestSheet(
    ask: HomeAsk,
    error: String,
    onAnswer: (accept: Boolean) -> Unit,
) {
    val palette = LocalDeskPalette.current
    var answered by remember(ask.id) { mutableStateOf(false) }
    val sheetState = rememberModalBottomSheetState(
        skipPartiallyExpanded = true,
        confirmValueChange = { it != SheetValue.Hidden || answered },
    )
    val sender = cleanUntrustedText(ask.peer).ifBlank { "Someone" }
    val itemTitle = when {
        ask.kind != "file" -> "A message"
        ask.files > 1 -> countLabel(ask.files, "file")
        else -> cleanUntrustedText(ask.name).ifBlank { "File" }
    }
    val sizeText = formatByteSize(if (ask.bytes > 0L) ask.bytes else ask.size)

    ModalBottomSheet(
        onDismissRequest = {},
        sheetState = sheetState,
        containerColor = palette.cardSurface,
        scrimColor = Color.Black.copy(alpha = 0.34f),
        shape = RoundedCornerShape(topStart = 20.dp, topEnd = 20.dp),
        properties = ModalBottomSheetProperties(shouldDismissOnBackPress = false),
    ) {
        Column(
            Modifier.fillMaxWidth().verticalScroll(rememberScrollState()).padding(start = 20.dp, end = 20.dp, bottom = 28.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(16.dp),
        ) {
            SheetHeader(title = sender, onClose = null)
            DeviceFrame(name = sender, form = DeviceForm.Phone, picture = null, height = 74.dp)
            Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(itemTitle, style = MaterialTheme.typography.bodyLarge, fontWeight = FontWeight.Medium, color = palette.ink, textAlign = TextAlign.Center)
                Text(sizeText, style = MaterialTheme.typography.labelSmall, color = palette.muted)
            }
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                OutlinedButton(
                    enabled = !answered,
                    onClick = { answered = true; onAnswer(false) },
                    shape = CircleShape,
                    border = BorderStroke(1.dp, palette.hairline),
                    modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                ) { Text("Decline", color = palette.ink) }
                Button(
                    enabled = !answered,
                    onClick = { answered = true; onAnswer(true) },
                    shape = CircleShape,
                    colors = ButtonDefaults.buttonColors(
                        containerColor = palette.ink,
                        contentColor = if (palette.dark) Color(0xFF141413) else Color.White,
                    ),
                    modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                ) { Text("Accept", fontWeight = FontWeight.Medium) }
            }
            if (error.isNotBlank()) Text(error, color = palette.error, style = MaterialTheme.typography.bodySmall)
        }
    }
}
