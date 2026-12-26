package dev.deviceshare.android

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.util.Base64
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Image
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun AddDeviceSheet(
    listening: HomeListening,
    nearby: List<HomeNearby>,
    localNetworkDenied: Boolean,
    error: String,
    onDismiss: () -> Unit,
    onPairNearby: (HomeNearby) -> Unit,
    onPairCard: (String) -> Unit,
    onLoadCard: suspend () -> Pair<String, String>?,
    onTurnOnReceiving: () -> Unit,
    onOpenAppSettings: () -> Unit,
) {
    val scheme = MaterialTheme.colorScheme
    val ready = (listening.on || listening.fixed) && listening.reachable
    var scanning by remember { mutableStateOf(false) }
    var qrBitmap by remember { mutableStateOf<Bitmap?>(null) }

    LaunchedEffect(ready, scanning) {
        if (!ready || scanning) {
            qrBitmap = null
            return@LaunchedEffect
        }
        val result = onLoadCard()
        if (result != null && result.second.isNotEmpty()) {
            val bytes = runCatching { Base64.decode(result.second, Base64.DEFAULT) }.getOrNull()
            qrBitmap = bytes?.let { runCatching { BitmapFactory.decodeByteArray(it, 0, it.size) }.getOrNull() }
        }
    }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        containerColor = scheme.surface,
        scrimColor = Color.Black.copy(alpha = 0.32f),
        shape = RoundedCornerShape(topStart = 16.dp, topEnd = 16.dp),
    ) {
        Column(
            Modifier.fillMaxWidth().padding(start = 20.dp, end = 20.dp, bottom = 28.dp),
            verticalArrangement = Arrangement.spacedBy(16.dp),
        ) {
            SheetHeader(title = "Add a device", onClose = onDismiss)
            if (nearby.isNotEmpty() && !scanning) {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    for (item in nearby.take(6)) {
                        Surface(
                            modifier = Modifier
                                .fillMaxWidth()
                                .heightIn(min = 48.dp)
                                .clip(RoundedCornerShape(12.dp))
                                .clickable(role = Role.Button) { onPairNearby(item) },
                            shape = RoundedCornerShape(12.dp),
                            color = scheme.background,
                            border = BorderStroke(1.dp, scheme.outlineVariant),
                        ) {
                            Row(
                                Modifier.padding(horizontal = 16.dp, vertical = 12.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(10.dp),
                            ) {
                                HomeIcon(HomeIconKind.Plus, size = 16.dp, tint = scheme.onSurface)
                                Text(
                                    cleanUntrustedText(item.name).ifBlank { "Nearby device" },
                                    style = MaterialTheme.typography.bodyMedium,
                                    fontWeight = FontWeight.Medium,
                                )
                            }
                        }
                    }
                }
            }
            if (localNetworkDenied) {
                LocalNetworkDeniedCard(onOpenSettings = onOpenAppSettings)
            }
            if (scanning) {
                QrScannerPanel(
                    onDecoded = { raw -> scanning = false; onPairCard(raw.trim()) },
                    onError = { scanning = false },
                    onCancel = { scanning = false },
                    fallback = "Scan from the other device instead",
                )
            } else if (ready) {
                Column(
                    Modifier.fillMaxWidth(),
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    qrBitmap?.let { bmp ->
                        Surface(
                            shape = RoundedCornerShape(12.dp),
                            color = Color.White,
                            modifier = Modifier.size(208.dp),
                        ) {
                            Image(
                                bitmap = bmp.asImageBitmap(),
                                contentDescription = "Code to scan with the other device",
                                modifier = Modifier.fillMaxSize().padding(8.dp),
                            )
                        }
                    }
                    Text(
                        "Scan with MeDrop on the other device",
                        style = MaterialTheme.typography.bodyMedium,
                        color = scheme.onSurfaceVariant,
                        textAlign = TextAlign.Center,
                    )
                }
            } else if (listening.on) {
                Text(
                    "Connect to Wi-Fi first",
                    style = MaterialTheme.typography.bodyMedium,
                    color = scheme.onSurfaceVariant,
                    textAlign = TextAlign.Center,
                    modifier = Modifier.fillMaxWidth(),
                )
            } else {
                Column(
                    Modifier.fillMaxWidth(),
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(12.dp),
                ) {
                    Text(
                        "Others can’t find this device",
                        style = MaterialTheme.typography.bodyMedium,
                        color = scheme.onSurfaceVariant,
                    )
                    Button(
                        onClick = onTurnOnReceiving,
                        shape = RoundedCornerShape(10.dp),
                        colors = ButtonDefaults.buttonColors(
                            containerColor = scheme.primary,
                            contentColor = scheme.onPrimary,
                        ),
                        modifier = Modifier.fillMaxWidth().height(44.dp),
                    ) { Text("Turn on receiving", fontWeight = FontWeight.Medium) }
                }
            }
            OutlinedButton(
                onClick = { scanning = !scanning },
                shape = RoundedCornerShape(10.dp),
                border = BorderStroke(1.dp, scheme.outlineVariant),
                modifier = Modifier.fillMaxWidth().height(44.dp),
            ) { Text(if (scanning) "Show my code" else "Scan its code", color = scheme.onSurface) }
            if (error.isNotBlank()) Text(error, color = scheme.error, style = MaterialTheme.typography.bodySmall)
        }
    }
}

@Composable
internal fun SheetHeader(title: String, onClose: (() -> Unit)?) {
    val scheme = MaterialTheme.colorScheme
    Row(
        Modifier.fillMaxWidth().heightIn(min = 32.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.SpaceBetween,
    ) {
        Text(
            title,
            style = MaterialTheme.typography.titleMedium,
            fontWeight = FontWeight.Medium,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier.weight(1f),
        )
        if (onClose != null) {
            IconButton(
                onClick = onClose,
                modifier = Modifier.size(36.dp).semantics { contentDescription = "Close" },
            ) {
                HomeIcon(HomeIconKind.Close, size = 18.dp, tint = scheme.onSurfaceVariant)
            }
        }
    }
}
