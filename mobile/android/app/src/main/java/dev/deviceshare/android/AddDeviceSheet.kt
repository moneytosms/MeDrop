package dev.deviceshare.android

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.util.Base64
import androidx.camera.lifecycle.ProcessCameraProvider
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.FilterQuality
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import dev.deviceshare.android.desk.LocalDeskPalette
import kotlinx.coroutines.delay
import dev.deviceshare.android.desk.encodeLocalQrBitmap

private enum class AddSheetMode { Main, Scan, Guest }

/** The code shrinks on a short screen, so the choices under it stay in view. */
internal fun addCodeSizeDp(screenHeightDp: Int): Int = (screenHeightDp - 440).coerceIn(192, 264)

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun AddDeviceSheet(
    listening: HomeListening,
    nearby: List<HomeNearby>,
    guest: HomeGuest?,
    localNetworkDenied: Boolean,
    nfcDisabled: Boolean = false,
    error: String,
    onDismiss: () -> Unit,
    onPairNearby: (HomeNearby) -> Unit,
    onSendLocalSend: (HomeNearby) -> Unit,
    onPairCard: (String) -> Unit,
    onLoadCard: suspend () -> Pair<String, String>?,
    linkSupported: Boolean = false,
    onAllowLink: suspend () -> Boolean = { false },
    onStartGuest: (pickFiles: Boolean) -> Unit,
    onSetGuestNetwork: (String) -> Unit,
    onCloseGuest: () -> Unit,
    onTurnOnReceiving: () -> Unit,
    onOpenAppSettings: () -> Unit,
    onOpenNfcSettings: () -> Unit = {},
    onOpenNotShowingUp: () -> Unit,
) {
    val palette = LocalDeskPalette.current
    // A phone that can open a link of its own needs no network to be found.
    var linkAllowed by remember { mutableStateOf(false) }
    LaunchedEffect(linkSupported, listening.on) {
        linkAllowed = linkSupported && listening.on && onAllowLink()
    }
    val ready = (listening.on || listening.fixed) && listening.reachable || listening.on && linkAllowed
    var mode by remember { mutableStateOf(if (guest != null) AddSheetMode.Guest else AddSheetMode.Main) }
    var qrBitmap by remember { mutableStateOf<Bitmap?>(null) }

    LaunchedEffect(ready, mode, linkAllowed) {
        if (!ready || mode != AddSheetMode.Main) {
            qrBitmap = null
            return@LaunchedEffect
        }
        // The other device may only ask while the code is fresh, and addresses change.
        while (true) {
            val result = onLoadCard()
            if (result != null && result.second.isNotEmpty()) {
                val bytes = runCatching { Base64.decode(result.second, Base64.DEFAULT) }.getOrNull()
                qrBitmap = bytes?.let { runCatching { BitmapFactory.decodeByteArray(it, 0, it.size) }.getOrNull() }
            }
            delay(45_000)
        }
    }

    val context = LocalContext.current
    LaunchedEffect(Unit) { ProcessCameraProvider.getInstance(context) } // so the scanner opens at once
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    ModalBottomSheet(
        onDismissRequest = onDismiss,
        sheetState = sheetState,
        containerColor = palette.cardSurface,
        scrimColor = Color.Black.copy(alpha = 0.36f),
        shape = RoundedCornerShape(topStart = 20.dp, topEnd = 20.dp),
    ) {
        Column(
            Modifier
                .fillMaxWidth()
                .verticalScroll(rememberScrollState())
                .navigationBarsPadding()
                .padding(start = 20.dp, end = 20.dp, bottom = 20.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            SheetHeader(
                title = when (mode) {
                    AddSheetMode.Guest -> "A phone without MeDrop"
                    AddSheetMode.Scan -> "Scan a code"
                    AddSheetMode.Main -> "Add a device"
                },
                onClose = onDismiss,
            )

            when (mode) {
                AddSheetMode.Main -> {
                    // 1. Found devices first
                    if (nearby.isNotEmpty()) {
                        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                            Text(
                                "Found nearby",
                                style = MaterialTheme.typography.labelMedium,
                                color = palette.muted,
                            )
                            for (item in nearby.take(8)) {
                                Surface(
                                    modifier = Modifier
                                        .fillMaxWidth()
                                        .heightIn(min = 50.dp)
                                        .clip(RoundedCornerShape(12.dp))
                                        .clickable(role = Role.Button) {
                                            if (item.isLocalSend) onSendLocalSend(item)
                                            else onPairNearby(item)
                                        },
                                    shape = RoundedCornerShape(12.dp),
                                    color = palette.well,
                                    border = BorderStroke(1.dp, palette.hairline),
                                ) {
                                    Row(
                                        Modifier.padding(horizontal = 16.dp, vertical = 12.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                        horizontalArrangement = Arrangement.spacedBy(10.dp),
                                    ) {
                                        HomeIcon(HomeIconKind.Plus, size = 16.dp, tint = palette.ink)
                                        Text(
                                            cleanUntrustedText(item.name).ifBlank { "Nearby device" },
                                            style = MaterialTheme.typography.bodyMedium,
                                            fontWeight = FontWeight.Medium,
                                            color = palette.ink,
                                            modifier = Modifier.weight(1f),
                                        )
                                        if (item.isLocalSend) {
                                            Text(
                                                "LocalSend",
                                                style = MaterialTheme.typography.labelSmall,
                                                color = palette.muted,
                                            )
                                        }
                                    }
                                }
                            }
                        }
                    }

                    if (localNetworkDenied) {
                        LocalNetworkDeniedCard(onOpenSettings = onOpenAppSettings)
                    }

                    if (nfcDisabled) {
                        Surface(
                            shape = RoundedCornerShape(12.dp),
                            color = palette.well,
                            border = BorderStroke(1.dp, palette.hairline),
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(RoundedCornerShape(12.dp))
                                .clickable(role = Role.Button, onClick = onOpenNfcSettings),
                        ) {
                            Row(
                                Modifier.padding(horizontal = 16.dp, vertical = 10.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.SpaceBetween,
                            ) {
                                Text(
                                    "NFC is off for tap to send",
                                    style = MaterialTheme.typography.bodySmall,
                                    color = palette.muted,
                                    modifier = Modifier.weight(1f),
                                )
                                Text(
                                    "Turn on",
                                    style = MaterialTheme.typography.labelMedium,
                                    fontWeight = FontWeight.Medium,
                                    color = palette.ink,
                                )
                            }
                        }
                    }

                    // 2. Show my code
                    if (ready) {
                        Column(
                            Modifier.fillMaxWidth(),
                            horizontalAlignment = Alignment.CenterHorizontally,
                            verticalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            qrBitmap?.let { bmp ->
                                Surface(
                                    shape = RoundedCornerShape(14.dp),
                                    color = Color.White,
                                    border = BorderStroke(1.dp, palette.hairline),
                                    modifier = Modifier.size(addCodeSizeDp(LocalConfiguration.current.screenHeightDp).dp),
                                ) {
                                    Image(
                                        bitmap = bmp.asImageBitmap(),
                                        contentDescription = "Code to scan with the other device",
                                        filterQuality = FilterQuality.None,
                                        modifier = Modifier.fillMaxSize(),
                                    )
                                }
                            }
                            Text(
                                "Scan with MeDrop on the other device",
                                style = MaterialTheme.typography.bodySmall,
                                color = palette.muted,
                                textAlign = TextAlign.Center,
                            )
                        }
                    } else if (listening.on) {
                        Text(
                            "Turn on Wi-Fi first",
                            style = MaterialTheme.typography.bodyMedium,
                            color = palette.muted,
                            textAlign = TextAlign.Center,
                            modifier = Modifier.fillMaxWidth(),
                        )
                    } else {
                        Column(
                            Modifier.fillMaxWidth(),
                            horizontalAlignment = Alignment.CenterHorizontally,
                            verticalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            Text(
                                "Receiving is off. Turn it on so devices can find this one.",
                                style = MaterialTheme.typography.bodySmall,
                                color = palette.muted,
                                textAlign = TextAlign.Center,
                            )
                            Button(
                                onClick = onTurnOnReceiving,
                                shape = CircleShape,
                                colors = ButtonDefaults.buttonColors(
                                    containerColor = palette.ink,
                                    contentColor = if (palette.dark) Color(0xFF141413) else Color.White,
                                ),
                                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                            ) { Text("Turn on receiving", fontWeight = FontWeight.Medium) }
                        }
                    }

                    // 3. Scan its code
                    OutlinedButton(
                        onClick = { mode = AddSheetMode.Scan },
                        shape = CircleShape,
                        border = BorderStroke(1.dp, palette.hairline),
                        modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                    ) { Text("Scan its code", color = palette.ink, fontWeight = FontWeight.Medium) }

                    HorizontalDivider(color = palette.hairline)

                    // 4. Guest page ("A phone without MeDrop")
                    Surface(
                        shape = RoundedCornerShape(14.dp),
                        color = palette.well,
                        border = BorderStroke(1.dp, palette.hairline),
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(RoundedCornerShape(14.dp))
                            .clickable(role = Role.Button) { mode = AddSheetMode.Guest },
                    ) {
                        Column(Modifier.padding(horizontal = 16.dp, vertical = 12.dp)) {
                            Text(
                                "A phone without MeDrop",
                                style = MaterialTheme.typography.bodyMedium,
                                fontWeight = FontWeight.Medium,
                                color = palette.ink,
                            )
                            Text(
                                if (guest != null) "Page is open right now" else "They scan a code with their camera",
                                style = MaterialTheme.typography.labelSmall,
                                color = if (guest != null) palette.live else palette.muted,
                            )
                        }
                    }

                    // 5. Quiet "It isn't showing up?" link
                    Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
                        TextButton(
                            onClick = onOpenNotShowingUp,
                            modifier = Modifier.heightIn(min = 48.dp),
                        ) {
                            Text(
                                "It isn’t showing up?",
                                style = MaterialTheme.typography.labelMedium,
                                color = palette.muted,
                            )
                        }
                    }
                }

                AddSheetMode.Scan -> {
                    LaunchedEffect(Unit) { DirectLink.close() } // here this phone joins, it does not open one
                    QrScannerPanel(
                        onDecoded = { raw -> mode = AddSheetMode.Main; onPairCard(raw.trim()) },
                        onError = { mode = AddSheetMode.Main },
                        onCancel = { mode = AddSheetMode.Main },
                        fallback = "Show my code instead",
                    )
                    OutlinedButton(
                        onClick = { mode = AddSheetMode.Main },
                        shape = CircleShape,
                        border = BorderStroke(1.dp, palette.hairline),
                        modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                    ) { Text("Show my code", color = palette.ink) }
                }

                AddSheetMode.Guest -> {
                    val link by DirectLink.hosted.collectAsState()
                    val linkGuests by DirectLink.guests.collectAsState()
                    // On a direct link the other phone first joins, then opens the page.
                    var joinedByHand by remember(link) { mutableStateOf(false) }
                    val joining = guest?.network == "direct" && link != null && linkGuests == 0 && !joinedByHand && !guest.visited
                    val code = if (joining) link?.cameraCode else guest?.url
                    val guestQr = remember(code) { code?.let { encodeLocalQrBitmap(it, 512) } }
                    if (guest != null) {
                        Column(
                            Modifier.fillMaxWidth(),
                            horizontalAlignment = Alignment.CenterHorizontally,
                            verticalArrangement = Arrangement.spacedBy(12.dp),
                        ) {
                            if (guestQr != null) {
                                Surface(
                                    shape = RoundedCornerShape(14.dp),
                                    color = Color.White,
                                    border = BorderStroke(1.dp, palette.hairline),
                                    modifier = Modifier.size(216.dp),
                                ) {
                                    Image(
                                        bitmap = guestQr.asImageBitmap(),
                                        contentDescription = "Code for a phone without MeDrop",
                                        modifier = Modifier.fillMaxSize().padding(10.dp),
                                    )
                                }
                            }
                            val currentNetwork = guest.network.ifEmpty { "lan" }
                            val choices = listOf("lan" to "Same Wi-Fi", "mesh" to "Tailscale", "direct" to "No Wi-Fi")
                                .filter { (key, _) -> key in guest.networks || key == "direct" && linkSupported }
                            Text(
                                if (guest.phones.isNotEmpty()) guest.phones.joinToString("\n") { it.line }
                                else if (guest.visited) "Opened on the other phone"
                                else if (joining) "1. Point their camera here to join this phone"
                                else if (currentNetwork == "direct") "2. Now point it at this code"
                                else "Ask them to point their camera at this code",
                                style = MaterialTheme.typography.bodyMedium,
                                fontWeight = FontWeight.Medium,
                                color = if (guest.visited) palette.live else palette.ink,
                                textAlign = TextAlign.Center,
                            )
                            if (choices.size > 1) {
                                Row(
                                    Modifier
                                        .fillMaxWidth()
                                        .clip(RoundedCornerShape(10.dp))
                                        .background(palette.well)
                                        .padding(3.dp),
                                    horizontalArrangement = Arrangement.spacedBy(2.dp),
                                ) {
                                    for ((key, label) in choices) {
                                        val selected = currentNetwork == key
                                        Surface(
                                            modifier = Modifier
                                                .weight(1f)
                                                .heightIn(min = 48.dp)
                                                .clip(RoundedCornerShape(8.dp))
                                                .clickable(role = Role.RadioButton) {
                                                    if (!selected) onSetGuestNetwork(key)
                                                },
                                            shape = RoundedCornerShape(8.dp),
                                            color = if (selected) palette.cardSurface else Color.Transparent,
                                            border = if (selected) BorderStroke(1.dp, palette.hairline) else null,
                                        ) {
                                            Box(
                                                contentAlignment = Alignment.Center,
                                                modifier = Modifier.padding(horizontal = 6.dp, vertical = 4.dp),
                                            ) {
                                                Text(
                                                    label,
                                                    style = MaterialTheme.typography.labelSmall,
                                                    color = if (selected) palette.ink else palette.muted,
                                                    fontWeight = if (selected) FontWeight.Medium else FontWeight.Normal,
                                                    maxLines = 1,
                                                    overflow = TextOverflow.Ellipsis,
                                                    textAlign = TextAlign.Center,
                                                )
                                            }
                                        }
                                    }
                                }
                            }
                            Text(
                                when (currentNetwork) {
                                    "mesh" -> "It has to be on Tailscale."
                                    "direct" -> "It may say there is no internet. That is fine."
                                    else -> "It has to be on the same Wi-Fi."
                                },
                                style = MaterialTheme.typography.bodySmall,
                                color = palette.muted,
                                textAlign = TextAlign.Center,
                            )
                            if (joining) {
                                OutlinedButton(
                                    onClick = { joinedByHand = true },
                                    shape = CircleShape,
                                    border = BorderStroke(1.dp, palette.hairline),
                                    modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                                ) { Text("It has joined", color = palette.ink) }
                            } else Text(
                                guest.url,
                                style = MaterialTheme.typography.labelSmall,
                                color = palette.muted,
                                textAlign = TextAlign.Center,
                            )
                            if (guest.files.isNotEmpty()) {
                                Text(
                                    "Sharing ${countLabel(guest.files.size, "file")}: ${guest.files.joinToString(", ")}",
                                    style = MaterialTheme.typography.labelSmall,
                                    color = palette.muted,
                                    textAlign = TextAlign.Center,
                                )
                            }
                            OutlinedButton(
                                onClick = { onStartGuest(true) },
                                shape = CircleShape,
                                border = BorderStroke(1.dp, palette.hairline),
                                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                            ) { Text("Add files", color = palette.ink, fontWeight = FontWeight.Medium) }
                            OutlinedButton(
                                onClick = onCloseGuest,
                                shape = CircleShape,
                                border = BorderStroke(1.dp, palette.hairline),
                                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                            ) { Text("Close page", color = palette.ink, fontWeight = FontWeight.Medium) }
                        }
                    } else {
                        Column(
                            Modifier.fillMaxWidth(),
                            verticalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            Text(
                                "Share files with any phone using just its camera and browser, or let them send something to you. Nothing is uploaded to the internet.",
                                style = MaterialTheme.typography.bodySmall,
                                color = palette.muted,
                            )
                            Button(
                                onClick = { onStartGuest(true) },
                                shape = CircleShape,
                                colors = ButtonDefaults.buttonColors(
                                    containerColor = palette.ink,
                                    contentColor = if (palette.dark) Color(0xFF141413) else Color.White,
                                ),
                                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                            ) { Text("Choose files to share", fontWeight = FontWeight.Medium) }
                            OutlinedButton(
                                onClick = { onStartGuest(false) },
                                shape = CircleShape,
                                border = BorderStroke(1.dp, palette.hairline),
                                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                            ) { Text("Receive from them", color = palette.ink) }
                        }
                    }
                    TextButton(
                        onClick = { mode = AddSheetMode.Main },
                        modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                    ) { Text("Back to Add a device", color = palette.muted) }
                }
            }

            if (error.isNotBlank()) Text(error, color = palette.error, style = MaterialTheme.typography.bodySmall)
        }
    }
}

@Composable
internal fun SheetHeader(title: String, onClose: (() -> Unit)?) {
    val palette = LocalDeskPalette.current
    Row(
        Modifier.fillMaxWidth().heightIn(min = 32.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.SpaceBetween,
    ) {
        Text(
            title,
            style = MaterialTheme.typography.titleMedium,
            fontWeight = FontWeight.Medium,
            color = palette.ink,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier.weight(1f),
        )
        if (onClose != null) {
            IconButton(
                onClick = onClose,
                modifier = Modifier.size(48.dp).semantics { contentDescription = "Close" },
            ) {
                HomeIcon(HomeIconKind.Close, size = 18.dp, tint = palette.muted)
            }
        }
    }
}
