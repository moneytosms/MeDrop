package dev.deviceshare.android

import android.content.Intent
import android.graphics.Bitmap
import android.net.Uri
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.SwitchDefaults
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import bindings.Session
import dev.deviceshare.android.desk.DeskWallBackground
import dev.deviceshare.android.desk.LocalDeskPalette
import dev.deviceshare.android.desk.VisibilityDrawing
import kotlinx.coroutines.launch

/**
 * Single scrolling Settings screen matching SETTINGS.md order and plain words:
 * 1. This device
 * 2. Who can send to me
 * 3. When something arrives
 * 4. My devices, together
 * 5. (Folders kept the same is desktop-only)
 * 6. This app
 * 7. Hidden and blocked (shown only when non-empty)
 * 8. About
 *
 * No side tabs, no fold-outs, no Advanced page, no address or code entry.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun SettingsScreen(
    self: HomeSelf,
    session: Session?,
    listening: HomeListening,
    visibility: String,
    localNetworkDenied: Boolean,
    conflictPolicy: String,
    remote: HomeRemote,
    sharedClipboard: HomeSharedClipboard,
    hasHiddenItems: Boolean,
    blockedDevices: List<BlockedDevice>,
    saveToLabel: String,
    customSaveFolder: Boolean,
    notificationsEnabled: Boolean,
    bootStartEnabled: Boolean,
    bootError: String,
    appearance: String,
    error: String,
    statusNotice: String,
    onBack: () -> Unit,
    onRenameSelf: (String) -> Unit,
    onChooseMyPicture: () -> Unit,
    onResetMyPicture: () -> Unit,
    onSetVisibility: (String) -> Unit,
    onSetConflictPolicy: (String) -> Unit,
    onSetRemote: (Boolean) -> Unit,
    onSetSharedClipboard: (Boolean) -> Unit,
    onSetKind: (String) -> Unit,
    clipboardPeers: List<Pair<HomePerson, Boolean>>,
    onSetPeerClipboard: (HomePerson, Boolean) -> Unit,
    onPickSaveFolder: () -> Unit,
    onResetSaveFolder: () -> Unit,
    onSetPictureSharing: (Boolean) -> Unit,
    onToggleNotifications: (Boolean) -> Unit,
    onToggleBootStart: (Boolean) -> Unit,
    onSetAppearance: (String) -> Unit,
    onOpenHidden: () -> Unit,
    onOpenTapSpot: (() -> Unit)?,
    onUnblockDevice: (BlockedDevice) -> Unit,
    onOpenAppSettings: () -> Unit,
) {
    val palette = LocalDeskPalette.current
    val context = LocalContext.current
    val formWord = if (detectIsTablet(context)) "tablet" else "phone"
    val version = remember {
        runCatching {
            context.packageManager.getPackageInfo(context.packageName, 0).versionName
        }.getOrNull().orEmpty().ifBlank { "1.10.0" }
    }
    val licences = remember {
        runCatching {
            context.assets.list("licenses")?.sorted().orEmpty().map { file ->
                file.removeSuffix(".md") to context.assets.open("licenses/$file").bufferedReader().use { it.readText() }
            }
        }.getOrDefault(emptyList())
    }

    var renameOpen by remember { mutableStateOf(false) }
    var bootConfirm by remember { mutableStateOf(false) }
    var updateCheck by remember { mutableStateOf(AppSettings.updateCheck(context)) }
    var saveDialog by remember { mutableStateOf(false) }
    var blockedDialog by remember { mutableStateOf(false) }
    var openLicence by remember { mutableStateOf<Pair<String, String>?>(null) }
    var selfPic by remember(self.picture) {
        mutableStateOf<Bitmap?>(DevicePictureStore.getCached("", self.picture))
    }
    LaunchedEffect(session, self.picture) {
        if (self.picture.isNotEmpty() && selfPic == null) {
            selfPic = DevicePictureStore.load(context, session, "", self.picture)
        }
    }

    val switchColors = SwitchDefaults.colors(
        checkedThumbColor = if (palette.dark) Color(0xFF141413) else Color.White,
        checkedTrackColor = palette.ink,
        uncheckedThumbColor = palette.cardSurface,
        uncheckedTrackColor = palette.well,
        uncheckedBorderColor = palette.hairline,
        checkedBorderColor = Color.Transparent,
    )

    Box(Modifier.fillMaxSize()) {
        DeskWallBackground()

        Column(
            Modifier
                .fillMaxSize()
                .statusBarsPadding(),
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            Column(Modifier.widthIn(max = 700.dp).fillMaxSize()) {
                SubpageTopBar(title = "Settings", onBack = onBack)

                Column(
                    Modifier
                        .weight(1f)
                        .fillMaxWidth()
                        .verticalScroll(rememberScrollState())
                        .padding(horizontal = 16.dp, vertical = 8.dp),
                    verticalArrangement = Arrangement.spacedBy(20.dp),
                ) {
                    if (statusNotice.isNotBlank()) {
                        Text(
                            statusNotice,
                            style = MaterialTheme.typography.labelMedium,
                            color = palette.live,
                        )
                    }

                    // 1. This device
                    SettingsSectionTitle("This device")
                    SettingsCard {
                        Row(
                            Modifier.fillMaxWidth().padding(16.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(16.dp),
                        ) {
                            Box(
                                Modifier
                                    .clip(RoundedCornerShape(12.dp))
                                    .clickable(role = Role.Button, onClick = onChooseMyPicture),
                            ) {
                                val myForm = remember(context) { ownDeviceForm(context) }
                                DeviceFrame(
                                    name = self.name.ifBlank { brandAppName() },
                                    form = myForm,
                                    picture = selfPic,
                                    height = 84.dp,
                                )
                            }
                            Column(
                                Modifier.weight(1f),
                                verticalArrangement = Arrangement.spacedBy(4.dp),
                            ) {
                                Row(
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                                    modifier = Modifier
                                        .heightIn(min = 48.dp)
                                        .clip(RoundedCornerShape(6.dp))
                                        .clickable(role = Role.Button) { renameOpen = true }
                                        .padding(vertical = 2.dp),
                                ) {
                                    Text(
                                        cleanUntrustedText(self.name).ifBlank { brandAppName() },
                                        style = MaterialTheme.typography.titleMedium,
                                        fontWeight = FontWeight.Medium,
                                        color = palette.ink,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                        modifier = Modifier.weight(1f, fill = false),
                                    )
                                    HomeIcon(HomeIconKind.Edit, size = 14.dp, tint = palette.muted)
                                }
                                Text(
                                    "How others see this $formWord",
                                    style = MaterialTheme.typography.labelSmall,
                                    color = palette.muted,
                                )
                                FlowRow(
                                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                                    verticalArrangement = Arrangement.spacedBy(4.dp),
                                ) {
                                    Box(
                                        Modifier
                                            .heightIn(min = 48.dp)
                                            .clickable(role = Role.Button, onClick = onChooseMyPicture),
                                        contentAlignment = Alignment.Center,
                                    ) {
                                        Surface(
                                            shape = CircleShape,
                                            color = palette.cardSurface,
                                            border = BorderStroke(1.dp, palette.hairline),
                                        ) {
                                            Text(
                                                "Change picture",
                                                style = MaterialTheme.typography.labelSmall,
                                                fontWeight = FontWeight.Medium,
                                                color = palette.ink,
                                                maxLines = 1,
                                                modifier = Modifier.padding(horizontal = 12.dp, vertical = 7.dp),
                                            )
                                        }
                                    }
                                    if (self.picture.isNotEmpty()) {
                                        Box(
                                            Modifier
                                                .heightIn(min = 48.dp)
                                                .widthIn(min = 48.dp)
                                                .clickable(role = Role.Button, onClick = onResetMyPicture),
                                            contentAlignment = Alignment.Center,
                                        ) {
                                            Text(
                                                "Wallpaper",
                                                style = MaterialTheme.typography.labelSmall,
                                                color = palette.muted,
                                                maxLines = 1,
                                                modifier = Modifier.padding(horizontal = 8.dp, vertical = 7.dp),
                                            )
                                        }
                                    }
                                }
                            }
                        }
                    }

                    // 2. Who can send to me
                    SettingsSectionTitle("Who can send to me")
                    val visibilityDisabledReason = when {
                        listening.fixed -> "Set to a fixed address right now. Change it under Add device if you need to."
                        localNetworkDenied -> "Allow nearby devices in Android Settings first."
                        else -> ""
                    }
                    if (visibilityDisabledReason.isNotEmpty()) {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            Text(
                                visibilityDisabledReason,
                                style = MaterialTheme.typography.labelSmall,
                                color = palette.muted,
                                modifier = Modifier.weight(1f),
                            )
                            if (localNetworkDenied) {
                                TextButton(onClick = onOpenAppSettings) {
                                    Text("Open", color = palette.ink)
                                }
                            }
                        }
                    }
                    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                        val options = listOf("everyone", "mine", "off")
                        for (mode in options) {
                            VisibilityChoiceCard(
                                mode = mode,
                                selected = visibility == mode,
                                enabled = !listening.fixed,
                                onClick = { onSetVisibility(mode) },
                            )
                        }
                    }

                    // 3. When something arrives
                    SettingsSectionTitle("When something arrives")
                    SettingsCard {
                        Column {
                            ValueRow("Save to", "$saveToLabel · Change") { saveDialog = true }
                            GroupDivider()
                            Column(
                                Modifier
                                    .fillMaxWidth()
                                    .padding(horizontal = 16.dp, vertical = 12.dp),
                                verticalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                Text(
                                    "If a file with that name exists",
                                    style = MaterialTheme.typography.bodyMedium,
                                    color = palette.ink,
                                )
                                val stackConflict = LocalConfiguration.current.fontScale >= 1.5f
                                val conflictOptions = listOf(
                                    "rename" to "Keep both",
                                    "overwrite" to "Replace",
                                    "reject" to "Skip",
                                )
                                if (stackConflict) {
                                    Column(
                                        Modifier
                                            .fillMaxWidth()
                                            .clip(RoundedCornerShape(10.dp))
                                            .background(palette.well)
                                            .padding(3.dp),
                                        verticalArrangement = Arrangement.spacedBy(2.dp),
                                    ) {
                                        for ((key, label) in conflictOptions) {
                                            SettingsSegment(
                                                label = label,
                                                selected = conflictPolicy == key,
                                                onClick = { onSetConflictPolicy(key) },
                                                modifier = Modifier.fillMaxWidth(),
                                            )
                                        }
                                    }
                                } else {
                                    Row(
                                        Modifier
                                            .fillMaxWidth()
                                            .clip(RoundedCornerShape(10.dp))
                                            .background(palette.well)
                                            .padding(3.dp),
                                        horizontalArrangement = Arrangement.spacedBy(2.dp),
                                    ) {
                                        for ((key, label) in conflictOptions) {
                                            SettingsSegment(
                                                label = label,
                                                selected = conflictPolicy == key,
                                                onClick = { onSetConflictPolicy(key) },
                                                modifier = Modifier.weight(1f),
                                            )
                                        }
                                    }
                                }
                            }
                            GroupDivider()
                            SettingsSwitchRow(
                                label = "Notify me",
                                subtitle = "Show a notice when something arrives",
                                checked = notificationsEnabled,
                                enabled = true,
                                colors = switchColors,
                                onCheckedChange = onToggleNotifications,
                            )
                        }
                    }

                    // 4. My devices, together
                    SettingsSectionTitle("My devices, together")
                    SettingsCard {
                        Column {
                            val remoteStatus = remoteStateLabel(remote)
                            SettingsSwitchRow(
                                label = "Send over the internet",
                                subtitle = buildString {
                                    append("Reach your devices on other networks. Files go directly and stay private.")
                                    if (remoteStatus.isNotEmpty()) append(" $remoteStatus")
                                },
                                checked = remote.on,
                                enabled = true,
                                colors = switchColors,
                                onCheckedChange = onSetRemote,
                            )
                            GroupDivider()
                            val clipSubtitle = if (sharedClipboard.on && sharedClipboard.lastFrom.isNotEmpty()) {
                                "Copy on one device, paste on another. Last from ${sharedClipboard.lastFrom}"
                            } else {
                                "Copy on one device, paste on another"
                            }
                            SettingsSwitchRow(
                                label = "Shared clipboard",
                                subtitle = clipSubtitle,
                                checked = sharedClipboard.on,
                                enabled = true,
                                colors = switchColors,
                                onCheckedChange = onSetSharedClipboard,
                            )
                            if (sharedClipboard.on) {
                                clipboardPeers.forEach { (person, shares) ->
                                    GroupDivider()
                                    SettingsSwitchRow(
                                        label = "Share it with ${person.label.ifBlank { person.name }}",
                                        checked = shares,
                                        enabled = true,
                                        colors = switchColors,
                                        onCheckedChange = { onSetPeerClipboard(person, it) },
                                    )
                                }
                            }
                            if (onOpenTapSpot != null) {
                                GroupDivider()
                                ValueRow("Where to touch phones", "Show", onOpenTapSpot)
                            }
                            GroupDivider()
                            SettingsSwitchRow(
                                label = "This is a tablet",
                                subtitle = "How your other devices draw it",
                                checked = self.kind == "tablet",
                                enabled = true,
                                colors = switchColors,
                                onCheckedChange = { onSetKind(if (it) "tablet" else "phone") },
                            )
                            GroupDivider()
                            SettingsSwitchRow(
                                label = "Show my wallpaper on my other devices",
                                subtitle = "Lights up this $formWord behind its screen",
                                checked = self.pictureShared,
                                enabled = true,
                                colors = switchColors,
                                onCheckedChange = onSetPictureSharing,
                            )
                        }
                    }

                    // 5. Folders kept the same is desktop-only.

                    // 6. This app
                    SettingsSectionTitle("This app")
                    SettingsCard {
                        Column {
                            SettingsSwitchRow(
                                label = "Check for updates",
                                subtitle = "Once a day, asks GitHub for the latest version",
                                checked = updateCheck,
                                enabled = true,
                                colors = switchColors,
                                onCheckedChange = {
                                    updateCheck = it
                                    AppSettings.setUpdateCheck(context, it)
                                },
                            )
                            GroupDivider()
                            UpdateRow(session)
                            GroupDivider()
                            SettingsSwitchRow(
                                label = "Start with the $formWord",
                                subtitle = bootError.ifBlank { "Stay ready after a restart" },
                                checked = bootStartEnabled,
                                enabled = true,
                                isErrorSubtitle = bootError.isNotBlank(),
                                colors = switchColors,
                                onCheckedChange = { want ->
                                    if (want) bootConfirm = true else onToggleBootStart(false)
                                },
                            )
                            GroupDivider()
                            Column(
                                Modifier
                                    .fillMaxWidth()
                                    .padding(horizontal = 16.dp, vertical = 12.dp),
                                verticalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                Text("Appearance", style = MaterialTheme.typography.bodyMedium, color = palette.ink)
                                val stackAppearance = LocalConfiguration.current.fontScale >= 1.5f
                                val appearanceOptions = listOf(
                                    "system" to "System",
                                    "light" to "Light",
                                    "dark" to "Dark",
                                )
                                if (stackAppearance) {
                                    Column(
                                        Modifier
                                            .fillMaxWidth()
                                            .clip(RoundedCornerShape(10.dp))
                                            .background(palette.well)
                                            .padding(3.dp),
                                        verticalArrangement = Arrangement.spacedBy(2.dp),
                                    ) {
                                        for ((key, label) in appearanceOptions) {
                                            SettingsSegment(
                                                label = label,
                                                selected = appearance == key,
                                                onClick = { onSetAppearance(key) },
                                                modifier = Modifier.fillMaxWidth(),
                                            )
                                        }
                                    }
                                } else {
                                    Row(
                                        Modifier
                                            .fillMaxWidth()
                                            .clip(RoundedCornerShape(10.dp))
                                            .background(palette.well)
                                            .padding(3.dp),
                                        horizontalArrangement = Arrangement.spacedBy(2.dp),
                                    ) {
                                        for ((key, label) in appearanceOptions) {
                                            SettingsSegment(
                                                label = label,
                                                selected = appearance == key,
                                                onClick = { onSetAppearance(key) },
                                                modifier = Modifier.weight(1f),
                                            )
                                        }
                                    }
                                }
                            }
                        }
                    }

                    // 7. Hidden and blocked (only shown when there are any)
                    if (hasHiddenItems || blockedDevices.isNotEmpty()) {
                        SettingsSectionTitle("Hidden and blocked")
                        SettingsCard {
                            Column {
                                if (hasHiddenItems) {
                                    ValueRow("Hidden items", "Show") { onOpenHidden() }
                                }
                                if (hasHiddenItems && blockedDevices.isNotEmpty()) {
                                    GroupDivider()
                                }
                                if (blockedDevices.isNotEmpty()) {
                                    ValueRow(
                                        "Blocked devices",
                                        countLabel(blockedDevices.size, "device"),
                                    ) { blockedDialog = true }
                                }
                            }
                        }
                    }

                    // 8. About (version, website, licence — nothing else)
                    SettingsSectionTitle("About")
                    SettingsCard {
                        Column {
                            ValueRow("Version", version) {}
                            GroupDivider()
                            ValueRow("Website", "moneytosms.github.io/MeDrop") {
                                runCatching {
                                    context.startActivity(
                                        Intent(Intent.ACTION_VIEW, Uri.parse("https://moneytosms.github.io/MeDrop")),
                                    )
                                }
                            }
                            if (licences.isNotEmpty()) {
                                GroupDivider()
                                licences.forEachIndexed { idx, (name, text) ->
                                    ValueRow(name, "Licence") { openLicence = name to text }
                                    if (idx < licences.lastIndex) GroupDivider()
                                }
                            }
                        }
                    }

                    if (error.isNotBlank()) {
                        Text(error, color = palette.error, style = MaterialTheme.typography.bodySmall)
                    }
                    Spacer(Modifier.navigationBarsPadding().height(20.dp))
                }
            }
        }
    }

    if (renameOpen) {
        RenameDialog(
            title = "Device name",
            initial = cleanUntrustedText(self.name),
            onDismiss = { renameOpen = false },
            onSave = { next ->
                renameOpen = false
                onRenameSelf(next)
            },
        )
    }
    if (bootConfirm) {
        AlertDialog(
            onDismissRequest = { bootConfirm = false },
            title = { Text("Start with the $formWord?") },
            text = { Text("Android may pause background sharing after a time limit.") },
            confirmButton = {
                TextButton(onClick = { bootConfirm = false; onToggleBootStart(true) }) { Text("Turn on") }
            },
            dismissButton = {
                TextButton(onClick = { bootConfirm = false }) { Text("Cancel") }
            },
        )
    }
    if (saveDialog) {
        AlertDialog(
            onDismissRequest = { saveDialog = false },
            title = { Text("Save to") },
            text = { Text("Received files go to $saveToLabel.") },
            confirmButton = {
                TextButton(onClick = { saveDialog = false; onPickSaveFolder() }) { Text("Change") }
            },
            dismissButton = {
                if (customSaveFolder) {
                    TextButton(onClick = { saveDialog = false; onResetSaveFolder() }) { Text("Downloads") }
                } else {
                    TextButton(onClick = { saveDialog = false }) { Text("Close") }
                }
            },
        )
    }
    if (blockedDialog) {
        AlertDialog(
            onDismissRequest = { blockedDialog = false },
            title = { Text("Blocked devices") },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    if (blockedDevices.isEmpty()) {
                        Text("No blocked devices", color = palette.muted)
                    } else {
                        for (device in blockedDevices) {
                            Row(
                                Modifier.fillMaxWidth(),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.SpaceBetween,
                            ) {
                                Text(
                                    cleanUntrustedText(device.name).ifBlank { "Device" },
                                    style = MaterialTheme.typography.bodyMedium,
                                    modifier = Modifier.weight(1f),
                                )
                                TextButton(onClick = { onUnblockDevice(device) }) {
                                    Text("Unblock")
                                }
                            }
                        }
                    }
                }
            },
            confirmButton = {
                TextButton(onClick = { blockedDialog = false }) { Text("Done") }
            },
        )
    }
    openLicence?.let { (name, text) ->
        AlertDialog(
            onDismissRequest = { openLicence = null },
            title = { Text(name) },
            text = {
                Column(Modifier.verticalScroll(rememberScrollState())) {
                    Text(text, fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.labelSmall)
                }
            },
            confirmButton = { TextButton(onClick = { openLicence = null }) { Text("Close") } },
        )
    }
}

@Composable
private fun SettingsSectionTitle(text: String) {
    val palette = LocalDeskPalette.current
    Text(
        text = text,
        style = MaterialTheme.typography.labelMedium,
        fontWeight = FontWeight.Medium,
        color = palette.muted,
        modifier = Modifier.padding(start = 4.dp),
    )
}

@Composable
private fun SettingsCard(content: @Composable () -> Unit) {
    val palette = LocalDeskPalette.current
    Surface(
        shape = RoundedCornerShape(16.dp),
        color = palette.cardSurface,
        border = BorderStroke(1.dp, palette.hairline),
        modifier = Modifier.fillMaxWidth(),
        content = content,
    )
}

@Composable
private fun VisibilityChoiceCard(
    mode: String,
    selected: Boolean,
    enabled: Boolean,
    onClick: () -> Unit,
) {
    val palette = LocalDeskPalette.current
    Surface(
        shape = RoundedCornerShape(16.dp),
        color = if (selected) palette.cardSurface else palette.pillBg,
        border = BorderStroke(
            width = if (selected) 2.dp else 1.dp,
            color = if (selected) palette.ink else palette.hairline,
        ),
        modifier = Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(16.dp))
            .clickable(enabled = enabled, role = Role.RadioButton, onClick = onClick),
    ) {
        Row(
            Modifier.padding(horizontal = 14.dp, vertical = 14.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(14.dp),
        ) {
            VisibilityDrawing(
                mode = mode,
                tint = if (enabled) palette.ink else palette.muted,
                accent = when {
                    mode == "off" -> palette.muted
                    selected -> palette.live
                    else -> palette.muted
                },
            )
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(
                    visibilityLabel(mode),
                    style = MaterialTheme.typography.bodyLarge,
                    fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Medium,
                    color = if (enabled) palette.ink else palette.muted,
                )
                Text(
                    visibilityDescription(mode),
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.muted,
                )
            }
            if (selected) {
                HomeIcon(HomeIconKind.Check, size = 18.dp, tint = palette.ink)
            }
        }
    }
}

@Composable
internal fun SubpageTopBar(title: String, onBack: () -> Unit) {
    val palette = LocalDeskPalette.current
    Row(
        Modifier
            .fillMaxWidth()
            .heightIn(min = 56.dp)
            .padding(horizontal = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        IconButton(
            onClick = onBack,
            modifier = Modifier.semantics { contentDescription = "Back" },
        ) {
            HomeIcon(HomeIconKind.Back, size = 20.dp, tint = palette.ink)
        }
        Spacer(Modifier.width(4.dp))
        Text(
            title,
            style = MaterialTheme.typography.titleLarge,
            fontWeight = FontWeight.Medium,
            color = palette.ink,
        )
    }
}

/** Asks right now, whatever the daily switch says. A new version opens its own prompt. */
@Composable
private fun UpdateRow(session: Session?) {
    val context = LocalContext.current
    val palette = LocalDeskPalette.current
    val scope = rememberCoroutineScope()
    val state by Updates.state.collectAsState()
    Row(
        Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 6.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.SpaceBetween,
    ) {
        Text(
            when (state) {
                UpdateState.Checking -> "Checking…"
                UpdateState.UpToDate -> "Up to date"
                UpdateState.CheckFailed -> "Couldn’t check"
                else -> "MeDrop updates"
            },
            style = MaterialTheme.typography.bodyMedium,
            color = palette.ink,
        )
        TextButton(
            enabled = session != null && state != UpdateState.Checking,
            onClick = { session?.let { scope.launch { Updates.check(context, it, asked = true) } } },
        ) { Text("Check now") }
    }
}

@Composable
private fun GroupDivider() {
    HorizontalDivider(
        color = LocalDeskPalette.current.hairline,
        modifier = Modifier.padding(horizontal = 16.dp),
    )
}

@Composable
private fun SettingsSwitchRow(
    label: String,
    subtitle: String = "",
    checked: Boolean,
    enabled: Boolean,
    isErrorSubtitle: Boolean = false,
    colors: androidx.compose.material3.SwitchColors,
    onCheckedChange: (Boolean) -> Unit,
) {
    val palette = LocalDeskPalette.current
    Row(
        Modifier
            .fillMaxWidth()
            .heightIn(min = 56.dp)
            .toggleable(
                value = checked,
                enabled = enabled,
                role = Role.Switch,
                onValueChange = onCheckedChange,
            )
            .padding(horizontal = 16.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.SpaceBetween,
    ) {
        Column(Modifier.weight(1f).padding(end = 12.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(label, style = MaterialTheme.typography.bodyMedium, color = palette.ink)
            if (subtitle.isNotEmpty()) {
                Text(
                    subtitle,
                    style = MaterialTheme.typography.labelSmall,
                    color = if (isErrorSubtitle) palette.error else palette.muted,
                )
            }
        }
        Switch(checked = checked, enabled = enabled, onCheckedChange = null, colors = colors)
    }
}

@Composable
private fun SettingsSegment(
    label: String,
    selected: Boolean,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = LocalDeskPalette.current
    Surface(
        modifier = modifier
            .heightIn(min = 48.dp)
            .clip(RoundedCornerShape(8.dp))
            .clickable(role = Role.RadioButton, onClick = onClick),
        shape = RoundedCornerShape(8.dp),
        color = if (selected) palette.cardSurface else Color.Transparent,
        border = if (selected) BorderStroke(1.dp, palette.hairline) else null,
    ) {
        Box(contentAlignment = Alignment.Center, modifier = Modifier.padding(horizontal = 6.dp, vertical = 4.dp)) {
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
