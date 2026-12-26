package dev.deviceshare.android

import android.graphics.Bitmap
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.toggleable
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
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import bindings.Session

/**
 * One clean Settings screen with short groups, no fold-outs, and no Advanced.
 * Matches look/m-settings.png in a phone layout.
 */
@Composable
internal fun SettingsScreen(
    self: HomeSelf,
    session: Session?,
    listening: HomeListening,
    saveToLabel: String,
    customSaveFolder: Boolean,
    notificationsEnabled: Boolean,
    bootStartEnabled: Boolean,
    bootError: String,
    appearance: String,
    error: String,
    onBack: () -> Unit,
    onRenameSelf: (String) -> Unit,
    onChooseMyPicture: () -> Unit,
    onResetMyPicture: () -> Unit,
    onSetReceiving: (Boolean) -> Unit,
    onPickSaveFolder: () -> Unit,
    onResetSaveFolder: () -> Unit,
    onSetPictureSharing: (Boolean) -> Unit,
    onToggleNotifications: (Boolean) -> Unit,
    onToggleBootStart: (Boolean) -> Unit,
    onSetAppearance: (String) -> Unit,
    onOpenHidden: () -> Unit,
    onOpenConnection: () -> Unit,
    onOpenAbout: () -> Unit,
) {
    val scheme = MaterialTheme.colorScheme
    val context = LocalContext.current
    val formWord = if (detectIsTablet(context)) "tablet" else "phone"

    var renameOpen by remember { mutableStateOf(false) }
    var bootConfirm by remember { mutableStateOf(false) }
    var saveDialog by remember { mutableStateOf(false) }
    var selfPic by remember(self.picture) {
        mutableStateOf<Bitmap?>(DevicePictureStore.getCached("", self.picture))
    }
    LaunchedEffect(session, self.picture) {
        if (self.picture.isNotEmpty() && selfPic == null) {
            selfPic = DevicePictureStore.load(context, session, "", self.picture)
        }
    }

    val switchColors = SwitchDefaults.colors(
        checkedThumbColor = scheme.onPrimary,
        checkedTrackColor = scheme.primary,
        uncheckedThumbColor = scheme.surface,
        uncheckedTrackColor = LocalWellColor.current,
        uncheckedBorderColor = scheme.outlineVariant,
        checkedBorderColor = Color.Transparent,
    )

    Column(
        Modifier
            .fillMaxSize()
            .background(scheme.background)
            .safeDrawingPadding(),
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        Column(Modifier.widthIn(max = 680.dp).fillMaxSize()) {
        SubpageTopBar(title = "Settings", onBack = onBack)

        Column(
            Modifier
                .weight(1f)
                .fillMaxWidth()
                .verticalScroll(rememberScrollState())
                .padding(horizontal = 16.dp, vertical = 8.dp),
            verticalArrangement = Arrangement.spacedBy(20.dp),
        ) {
            // Identity card: picture + name
            Surface(
                shape = RoundedCornerShape(16.dp),
                color = scheme.surface,
                border = BorderStroke(1.dp, scheme.outlineVariant),
                modifier = Modifier.fillMaxWidth(),
            ) {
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
                                .clip(RoundedCornerShape(6.dp))
                                .clickable(role = Role.Button) { renameOpen = true }
                                .padding(vertical = 2.dp),
                        ) {
                            Text(
                                cleanUntrustedText(self.name).ifBlank { brandAppName() },
                                style = MaterialTheme.typography.titleMedium,
                                fontWeight = FontWeight.Medium,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f, fill = false),
                            )
                            HomeIcon(HomeIconKind.Edit, size = 14.dp, tint = scheme.onSurfaceVariant)
                        }
                        Text(
                            "How others see this $formWord",
                            style = MaterialTheme.typography.labelSmall,
                            color = scheme.onSurfaceVariant,
                        )
                        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            OutlinedButton(
                                onClick = onChooseMyPicture,
                                shape = RoundedCornerShape(8.dp),
                                border = BorderStroke(1.dp, scheme.outlineVariant),
                                contentPadding = androidx.compose.foundation.layout.PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                                modifier = Modifier.height(32.dp),
                            ) {
                                Text("Choose a photo", style = MaterialTheme.typography.labelSmall, color = scheme.onSurface)
                            }
                            if (self.picture.isNotEmpty()) {
                                TextButton(
                                    onClick = onResetMyPicture,
                                    contentPadding = androidx.compose.foundation.layout.PaddingValues(horizontal = 6.dp, vertical = 4.dp),
                                    modifier = Modifier.height(32.dp),
                                ) {
                                    Text("Wallpaper", style = MaterialTheme.typography.labelSmall, color = scheme.onSurfaceVariant)
                                }
                            }
                        }
                    }
                }
            }

            // Main settings group
            Surface(
                shape = RoundedCornerShape(16.dp),
                color = scheme.surface,
                border = BorderStroke(1.dp, scheme.outlineVariant),
                modifier = Modifier.fillMaxWidth(),
            ) {
                Column {
                    SettingsSwitchRow(
                        label = "Receiving",
                        checked = listening.on || listening.fixed,
                        enabled = !listening.fixed,
                        colors = switchColors,
                        onCheckedChange = onSetReceiving,
                    )
                    GroupDivider()
                    ValueRow("Save to", saveToLabel) { saveDialog = true }
                    GroupDivider()
                    SettingsSwitchRow(
                        label = "Show my picture to my devices",
                        checked = self.pictureShared,
                        enabled = true,
                        colors = switchColors,
                        onCheckedChange = onSetPictureSharing,
                    )
                    GroupDivider()
                    SettingsSwitchRow(
                        label = "Notifications",
                        checked = notificationsEnabled,
                        enabled = true,
                        colors = switchColors,
                        onCheckedChange = onToggleNotifications,
                    )
                    GroupDivider()
                    SettingsSwitchRow(
                        label = "Start when the $formWord starts",
                        checked = bootStartEnabled,
                        enabled = true,
                        colors = switchColors,
                        onCheckedChange = { want ->
                            if (want) bootConfirm = true else onToggleBootStart(false)
                        },
                    )
                    if (bootError.isNotBlank()) {
                        Text(
                            bootError,
                            style = MaterialTheme.typography.labelSmall,
                            color = scheme.error,
                            modifier = Modifier.padding(start = 16.dp, end = 16.dp, bottom = 10.dp),
                        )
                    }
                    GroupDivider()
                    Row(
                        Modifier
                            .fillMaxWidth()
                            .heightIn(min = 52.dp)
                            .padding(horizontal = 16.dp, vertical = 8.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        Text(
                            "Appearance",
                            style = MaterialTheme.typography.bodyMedium,
                            modifier = Modifier.weight(1f),
                        )
                        Row(
                            Modifier
                                .clip(RoundedCornerShape(10.dp))
                                .background(scheme.background)
                                .padding(3.dp),
                            horizontalArrangement = Arrangement.spacedBy(2.dp),
                        ) {
                            for ((key, label) in listOf("system" to "System", "light" to "Light", "dark" to "Dark")) {
                                SettingsSegment(
                                    label = label,
                                    selected = appearance == key,
                                    onClick = { onSetAppearance(key) },
                                    modifier = Modifier.widthIn(min = 48.dp),
                                )
                            }
                        }
                    }
                }
            }

            // Subpage navigation group
            Surface(
                shape = RoundedCornerShape(16.dp),
                color = scheme.surface,
                border = BorderStroke(1.dp, scheme.outlineVariant),
                modifier = Modifier.fillMaxWidth(),
            ) {
                Column {
                    NavRow("Hidden items", onOpenHidden)
                    GroupDivider()
                    NavRow("Connection", onOpenConnection)
                    GroupDivider()
                    NavRow("About", onOpenAbout)
                }
            }

            if (error.isNotBlank()) {
                Text(error, color = scheme.error, style = MaterialTheme.typography.bodySmall)
            }
            Spacer(Modifier.height(16.dp))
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
            title = { Text("Start when the $formWord starts?") },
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
                TextButton(onClick = { saveDialog = false; onPickSaveFolder() }) { Text("Choose folder") }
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
}

@Composable
internal fun SubpageTopBar(title: String, onBack: () -> Unit) {
    val scheme = MaterialTheme.colorScheme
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
            HomeIcon(HomeIconKind.Back, size = 20.dp, tint = scheme.onSurface)
        }
        Spacer(Modifier.width(4.dp))
        Text(title, style = MaterialTheme.typography.titleLarge, fontWeight = FontWeight.Medium)
    }
}

@Composable
private fun GroupDivider() {
    HorizontalDivider(
        color = MaterialTheme.colorScheme.outlineVariant,
        modifier = Modifier.padding(horizontal = 16.dp),
    )
}

@Composable
private fun SettingsSwitchRow(
    label: String,
    checked: Boolean,
    enabled: Boolean,
    colors: androidx.compose.material3.SwitchColors,
    onCheckedChange: (Boolean) -> Unit,
) {
    Row(
        Modifier
            .fillMaxWidth()
            .heightIn(min = 52.dp)
            .toggleable(
                value = checked,
                enabled = enabled,
                role = Role.Switch,
                onValueChange = onCheckedChange,
            )
            .padding(horizontal = 16.dp, vertical = 8.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.SpaceBetween,
    ) {
        Text(
            label,
            style = MaterialTheme.typography.bodyMedium,
            modifier = Modifier.weight(1f).padding(end = 12.dp),
        )
        Switch(checked = checked, enabled = enabled, onCheckedChange = null, colors = colors)
    }
}

@Composable
private fun NavRow(label: String, onClick: () -> Unit) {
    Row(
        Modifier
            .fillMaxWidth()
            .heightIn(min = 52.dp)
            .clickable(role = Role.Button, onClick = onClick)
            .padding(horizontal = 16.dp, vertical = 12.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.SpaceBetween,
    ) {
        Text(label, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onSurface)
    }
}

@Composable
private fun SettingsSegment(
    label: String,
    selected: Boolean,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val scheme = MaterialTheme.colorScheme
    Surface(
        modifier = modifier
            .height(32.dp)
            .clip(RoundedCornerShape(8.dp))
            .clickable(role = Role.RadioButton, onClick = onClick),
        shape = RoundedCornerShape(8.dp),
        color = if (selected) scheme.surface else Color.Transparent,
        border = if (selected) BorderStroke(1.dp, scheme.outlineVariant) else null,
    ) {
        Box(contentAlignment = Alignment.Center, modifier = Modifier.padding(horizontal = 6.dp)) {
            Text(
                label,
                style = MaterialTheme.typography.labelSmall,
                color = if (selected) scheme.onSurface else scheme.onSurfaceVariant,
                fontWeight = if (selected) FontWeight.Medium else FontWeight.Normal,
                maxLines = 1,
            )
        }
    }
}
