package dev.deviceshare.android

import android.app.KeyguardManager
import android.nfc.cardemulation.HostApduService
import android.os.Bundle
import android.os.PowerManager

/**
 * Host Card Emulation service for phone-to-phone MeDrop tap.
 * Answers strictly only while MeDrop is open, unlocked, on the home or share
 * screen, and in the HCE role. Never grants trust on its own.
 */
class NfcTapService : HostApduService() {
    override fun processCommandApdu(commandApdu: ByteArray?, extras: Bundle?): ByteArray {
        val active = isDeviceUnlockedAndInteractive() && NfcTapController.isHceServingAllowed()
        if (active) {
            NfcTapController.onHceApduActivity()
        }
        return NfcTapController.handleIncomingApdu(commandApdu, active)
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
}
