package dev.deviceshare.android

import android.app.KeyguardManager
import android.nfc.cardemulation.HostApduService
import android.os.Bundle
import android.os.PowerManager
import android.os.SystemClock

/**
 * Host Card Emulation service for phone-to-phone MeDrop tap.
 * Answers strictly only while MeDrop is open, unlocked, on the home or share
 * screen, and in the HCE role. While it is closed, a touch from another MeDrop
 * phone only opens it. Never grants trust on its own.
 */
class NfcTapService : HostApduService() {
    override fun processCommandApdu(commandApdu: ByteArray?, extras: Bundle?): ByteArray? {
        val active = isDeviceUnlockedAndInteractive() && NfcTapController.isHceServingAllowed()
        if (!active) {
            val wanted = NfcTapProtocol.parseCommandApdu(commandApdu)
                ?.let(NfcTapProtocol::isSelectForMeDrop) == true
            if (wanted && isDeviceUnlockedAndInteractive() && openApp()) return NfcTapProtocol.SW_OPENING
            return NfcTapController.handleIncomingApdu(commandApdu, false)
        }
        NfcTapController.onHceApduActivity()
        val command = NfcTapProtocol.parseCommandApdu(commandApdu)
        if (command != null && NfcNdefTag.isSelect(command)) {
            // The page to offer may have to be opened first, which cannot happen here.
            NfcTapController.answerTagSelect(commandApdu, ::sendResponseApdu)
            return null
        }
        return NfcTapController.handleIncomingApdu(commandApdu, true)
    }

    /**
     * Another MeDrop phone touched this one while the app was closed. Android
     * lets a service the NFC system is bound to open its own app.
     */
    private fun openApp(): Boolean {
        val now = SystemClock.elapsedRealtime()
        if (NfcTapController.isAppOpen || now - openedAt < 5_000L) return false
        val launch = packageManager.getLaunchIntentForPackage(packageName) ?: return false
        openedAt = now
        return runCatching { startActivity(launch) }.isSuccess
    }

    override fun onDeactivated(reason: Int) {
        NfcTapController.onHceDeactivated()
    }

    private fun isDeviceUnlockedAndInteractive(): Boolean {
        val keyguard = getSystemService(KeyguardManager::class.java)
        val power = getSystemService(PowerManager::class.java)
        val unlocked = keyguard == null || !keyguard.isKeyguardLocked
        val screenOn = power == null || power.isInteractive
        return unlocked && screenOn
    }

    private companion object {
        var openedAt = -5_000L // only touched on the main thread
    }
}
