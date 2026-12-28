package dev.deviceshare.android

import android.content.Intent
import android.net.Uri
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.platform.LocalContext
import bindings.Session
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.withContext

private const val APK_URL =
    "https://github.com/moneytosms/MeDrop/releases/latest/download/MeDrop-android.apk"

/** Asks once a day, unless switched off in settings, and offers the new APK. */
@Composable
internal fun UpdatePrompt(session: Session?) {
    val context = LocalContext.current
    var version by remember { mutableStateOf("") }

    LaunchedEffect(session) {
        val active = session ?: return@LaunchedEffect
        val installed = runCatching {
            context.packageManager.getPackageInfo(context.packageName, 0).versionName
        }.getOrNull().orEmpty()
        // A development build has no release number to compare.
        if (installed.endsWith("-dev")) return@LaunchedEffect
        while (true) {
            if (AppSettings.updateCheck(context)) {
                version = withContext(Dispatchers.IO) {
                    runCatching { active.newerVersion(installed) }.getOrDefault("")
                }
            }
            delay(24L * 60 * 60 * 1000)
        }
    }

    if (version.isNotEmpty()) {
        AlertDialog(
            onDismissRequest = { version = "" },
            title = { Text("MeDrop ${cleanUntrustedText(version)} is out") },
            text = { Text("Download it, then open the file to install.") },
            confirmButton = {
                TextButton(onClick = {
                    version = ""
                    runCatching { context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(APK_URL))) }
                }) { Text("Download") }
            },
            dismissButton = { TextButton(onClick = { version = "" }) { Text("Later") } },
        )
    }
}
