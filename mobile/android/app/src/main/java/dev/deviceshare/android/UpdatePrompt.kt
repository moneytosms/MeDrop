package dev.deviceshare.android

import android.content.Context
import android.content.Intent
import android.net.Uri
import android.provider.Settings
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.ui.platform.LocalContext
import androidx.core.content.FileProvider
import bindings.Session
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONObject
import java.io.File

internal sealed interface UpdateState {
    data object Idle : UpdateState
    data object Checking : UpdateState
    data object UpToDate : UpdateState
    data object CheckFailed : UpdateState
    data class Available(val version: String) : UpdateState
    data class Downloading(val version: String, val percent: Int) : UpdateState
    data class Ready(val version: String, val path: String) : UpdateState
    data class DownloadFailed(val version: String) : UpdateState
}

/** One check and one download at a time, for the daily prompt and for Settings. */
internal object Updates {
    val state = MutableStateFlow<UpdateState>(UpdateState.Idle)

    private fun installed(context: Context): String = runCatching {
        context.packageManager.getPackageInfo(context.packageName, 0).versionName
    }.getOrNull().orEmpty()

    /** Asks GitHub once; false if it got no answer. Only a check the person asked for says that nothing is new. */
    suspend fun check(context: Context, session: Session, asked: Boolean): Boolean {
        when (state.value) {
            is UpdateState.Checking, is UpdateState.Downloading, is UpdateState.Ready -> return true
            else -> Unit
        }
        if (asked) state.value = UpdateState.Checking
        val found = withContext(Dispatchers.IO) { runCatching { session.newerVersion(installed(context)) } }
        val version = cleanUntrustedText(found.getOrDefault(""))
        state.value = when {
            version.isNotEmpty() -> UpdateState.Available(version)
            !asked -> UpdateState.Idle
            found.isFailure -> UpdateState.CheckFailed
            else -> UpdateState.UpToDate
        }
        return found.isSuccess
    }

    /** Has the engine download and check the new version, then opens Android's installer. */
    fun download(scope: CoroutineScope, context: Context, session: Session, version: String) {
        state.value = UpdateState.Downloading(version, 0)
        scope.launch {
            try {
                var reply = withContext(Dispatchers.IO) {
                    session.call("POST", "update/download", JSONObject().put("version", version).toString())
                }
                while (true) {
                    val view = JSONObject(reply)
                    when (view.optString("state")) {
                        "ready" -> {
                            state.value = UpdateState.Ready(version, view.optString("path"))
                            install(context, view.optString("path"))
                            return@launch
                        }
                        "downloading" -> state.value = UpdateState.Downloading(version, view.optInt("percent"))
                        else -> error("download failed")
                    }
                    delay(500)
                    reply = withContext(Dispatchers.IO) { session.call("GET", "update/download", "") }
                }
            } catch (e: CancellationException) {
                state.value = UpdateState.Available(version)
                throw e
            } catch (_: Exception) {
                state.value = UpdateState.DownloadFailed(version)
            }
        }
    }

    /** Android asks the person, and refuses a file signed by anybody else. */
    fun install(context: Context, path: String) {
        if (!context.packageManager.canRequestPackageInstalls()) {
            runCatching {
                context.startActivity(
                    Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, Uri.parse("package:${context.packageName}")),
                )
            }
            return
        }
        runCatching {
            val uri = FileProvider.getUriForFile(context, "${context.packageName}.files", File(path))
            context.startActivity(
                Intent(Intent.ACTION_VIEW)
                    .setDataAndType(uri, "application/vnd.android.package-archive")
                    .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION),
            )
        }
    }
}

/** Asks once a day, unless switched off in settings, and offers the new version. The session must be answering. */
@Composable
internal fun UpdatePrompt(session: Session?, sending: Boolean) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val state by Updates.state.collectAsState()

    LaunchedEffect(session) {
        val active = session ?: return@LaunchedEffect
        while (true) {
            // Offline, it tries again within the hour rather than tomorrow.
            val answered = !AppSettings.updateCheck(context) || Updates.check(context, active, asked = false)
            delay(if (answered) 24L * 60 * 60 * 1000 else 60L * 60 * 1000)
        }
    }

    fun close() { Updates.state.value = UpdateState.Idle }
    @Composable
    fun Ask(title: String, text: String, action: String, onAction: () -> Unit) = AlertDialog(
        onDismissRequest = ::close,
        title = { Text(title) },
        text = { Text(text) },
        confirmButton = { TextButton(onClick = onAction) { Text(action) } },
        dismissButton = { TextButton(onClick = ::close) { Text("Later") } },
    )
    when (val now = state) {
        is UpdateState.Available -> Ask("MeDrop ${now.version} is out", "MeDrop downloads it and Android asks before installing.", "Update") {
            session?.let { Updates.download(scope, context, it, now.version) }
        }
        is UpdateState.Downloading -> AlertDialog(
            onDismissRequest = {},
            title = { Text("Downloading MeDrop ${now.version}") },
            text = { Text("${now.percent}%") },
            confirmButton = {},
        )
        is UpdateState.Ready -> Ask(
            "MeDrop ${now.version} is ready",
            if (sending) "Something is still being sent. Install when it’s done." else "Android may first ask you to let MeDrop install apps.",
            "Install",
        ) { Updates.install(context, now.path) }
        is UpdateState.DownloadFailed -> Ask("Couldn’t download the update", "Check your connection and try again.", "Try again") {
            session?.let { Updates.download(scope, context, it, now.version) }
        }
        else -> Unit
    }
}
