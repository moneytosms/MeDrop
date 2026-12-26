package dev.deviceshare.android

import android.content.Context
import android.content.pm.PackageManager
import android.os.Build
import android.provider.Settings

internal fun detectIsTablet(context: Context): Boolean {
    val hasHinge = Build.VERSION.SDK_INT >= 30 &&
        context.packageManager.hasSystemFeature(PackageManager.FEATURE_SENSOR_HINGE_ANGLE)
    val smallestWidthDp = context.resources.configuration.smallestScreenWidthDp
    return isTabletDevice(smallestWidthDp, hasHinge)
}

internal fun ownDeviceForm(context: Context): DeviceForm =
    if (detectIsTablet(context)) DeviceForm.Tablet else DeviceForm.Phone

internal fun defaultDeviceName(context: Context): String {
    val systemName = runCatching {
        Settings.Global.getString(context.contentResolver, Settings.Global.DEVICE_NAME)
    }.getOrNull()
    return resolveDefaultDeviceName(systemName, Build.MODEL)
}
