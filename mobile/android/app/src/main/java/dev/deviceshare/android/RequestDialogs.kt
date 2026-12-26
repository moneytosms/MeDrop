package dev.deviceshare.android

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.LocalTextStyle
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
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import kotlinx.coroutines.delay

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun PairingRequestSheet(
    pairing: HomePairing,
    error: String,
    onConfirm: (mine: Boolean) -> Unit,
    onCancel: () -> Unit,
) {
    val scheme = MaterialTheme.colorScheme
    LaunchedEffect(pairing.id, pairing.state) {
        if (pairing.state == "done") {
            delay(1400)
            onCancel()
        }
    }
    ModalBottomSheet(
        onDismissRequest = onCancel,
        containerColor = scheme.surface,
        scrimColor = androidx.compose.ui.graphics.Color.Black.copy(alpha = 0.32f),
        shape = RoundedCornerShape(topStart = 16.dp, topEnd = 16.dp),
    ) {
        Column(
            Modifier.fillMaxWidth().padding(start = 20.dp, end = 20.dp, bottom = 28.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(16.dp),
        ) {
            SheetHeader(title = cleanUntrustedText(pairing.name), onClose = onCancel)
            val pairForm = resolveDeviceForm(pairing.device, "")
            DeviceFrame(
                name = pairing.name,
                form = pairForm,
                picture = null,
                height = if (pairForm == DeviceForm.Computer) 56.dp else 72.dp,
            )
            if (pairing.code.isNotEmpty() && (pairing.state == "compare" || pairing.state == "waiting")) {
                Text(
                    formatPairCode(pairing.code),
                    fontSize = 40.sp,
                    lineHeight = 48.sp,
                    fontWeight = FontWeight.Medium,
                    letterSpacing = 2.sp,
                    style = LocalTextStyle.current.copy(fontFeatureSettings = "tnum"),
                )
            }
            Text(
                pairingStatusText(pairing.state, pairing.reason),
                style = MaterialTheme.typography.bodyMedium,
                color = scheme.onSurfaceVariant,
                textAlign = TextAlign.Center,
            )
            if (pairing.state == "compare") {
                Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Button(
                        onClick = { onConfirm(true) },
                        shape = RoundedCornerShape(10.dp),
                        colors = ButtonDefaults.buttonColors(
                            containerColor = scheme.primary,
                            contentColor = scheme.onPrimary,
                        ),
                        modifier = Modifier.fillMaxWidth().height(44.dp),
                    ) { Text("Yes, it’s mine", fontWeight = FontWeight.Medium) }
                    OutlinedButton(
                        onClick = { onConfirm(false) },
                        shape = RoundedCornerShape(10.dp),
                        border = BorderStroke(1.dp, scheme.outlineVariant),
                        modifier = Modifier.fillMaxWidth().height(44.dp),
                    ) { Text("Yes, it’s someone else’s", color = scheme.onSurface) }
                    TextButton(
                        onClick = onCancel,
                        modifier = Modifier.fillMaxWidth().height(40.dp),
                    ) { Text("No", color = scheme.onSurfaceVariant) }
                }
            } else if (pairing.state == "failed") {
                OutlinedButton(
                    onClick = onCancel,
                    shape = RoundedCornerShape(10.dp),
                    modifier = Modifier.fillMaxWidth().height(44.dp),
                ) { Text("Close", color = scheme.onSurface) }
            }
            if (error.isNotBlank()) Text(error, color = scheme.error, style = MaterialTheme.typography.bodySmall)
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
    val scheme = MaterialTheme.colorScheme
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
        containerColor = scheme.surface,
        scrimColor = androidx.compose.ui.graphics.Color.Black.copy(alpha = 0.32f),
        shape = RoundedCornerShape(topStart = 16.dp, topEnd = 16.dp),
        properties = ModalBottomSheetProperties(shouldDismissOnBackPress = false),
    ) {
        Column(
            Modifier.fillMaxWidth().padding(start = 20.dp, end = 20.dp, bottom = 28.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(16.dp),
        ) {
            SheetHeader(title = sender, onClose = null)
            DeviceFrame(name = sender, form = DeviceForm.Phone, picture = null, height = 72.dp)
            Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(itemTitle, style = MaterialTheme.typography.bodyLarge, fontWeight = FontWeight.Medium, textAlign = TextAlign.Center)
                Text(sizeText, style = MaterialTheme.typography.labelSmall, color = scheme.onSurfaceVariant)
            }
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                OutlinedButton(
                    enabled = !answered,
                    onClick = { answered = true; onAnswer(false) },
                    shape = RoundedCornerShape(10.dp),
                    border = BorderStroke(1.dp, scheme.outlineVariant),
                    modifier = Modifier.weight(1f).height(44.dp),
                ) { Text("Decline", color = scheme.onSurface) }
                Button(
                    enabled = !answered,
                    onClick = { answered = true; onAnswer(true) },
                    shape = RoundedCornerShape(10.dp),
                    colors = ButtonDefaults.buttonColors(
                        containerColor = scheme.primary,
                        contentColor = scheme.onPrimary,
                    ),
                    modifier = Modifier.weight(1f).height(44.dp),
                ) { Text("Accept", fontWeight = FontWeight.Medium) }
            }
            if (error.isNotBlank()) Text(error, color = scheme.error, style = MaterialTheme.typography.bodySmall)
        }
    }
}
