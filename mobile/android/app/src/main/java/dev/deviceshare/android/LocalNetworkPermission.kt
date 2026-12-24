package dev.deviceshare.android

import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.provider.Settings

/**
 * Runtime helper for Android 17 (API level 37) ACCESS_LOCAL_NETWORK permission.
 * On API 36 and below this permission does not exist and is never requested.
 * Apps targeting API 35 still receive implicit local network access via INTERNET
 * on Android 17 until targetSdk is raised to 37+.
 */
internal object LocalNetworkPermission {
    fun isGranted(context: Context, sdkInt: Int = Build.VERSION.SDK_INT): Boolean {
        if (!needsLocalNetworkPermission(sdkInt)) return true
        return context.checkSelfPermission(PERMISSION_ACCESS_LOCAL_NETWORK) ==
            PackageManager.PERMISSION_GRANTED
    }

    fun openAppSettings(context: Context) {
        val intent = Intent(
            Settings.ACTION_APPLICATION_DETAILS_SETTINGS,
            Uri.fromParts("package", context.packageName, null),
        ).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        runCatching { context.startActivity(intent) }
    }
}
