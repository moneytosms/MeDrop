package dev.deviceshare.android

import android.Manifest
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import android.service.quicksettings.Tile
import android.service.quicksettings.TileService
import android.widget.Toast
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.MainScope
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.collect
import kotlinx.coroutines.launch

/**
 * Quick Settings tile. Every start/stop is an explicit user click; there is no
 * boot or background-start shortcut here. Android may still refuse a
 * foreground-service start and that refusal is reported instead of bypassed.
 */
class TransferTileService : TileService() {
    private var scope: CoroutineScope? = null

    override fun onStartListening() {
        super.onStartListening()
        updateTile()
        val current = MainScope()
        scope = current
        current.launch {
            TransferService.sessions.collect { updateTile() }
        }
    }

    override fun onStopListening() {
        scope?.cancel()
        scope = null
        super.onStopListening()
    }

    private fun updateTile() {
        val tile = qsTile ?: return
        val running = TransferService.sessions.value != null
        tile.state = if (running) Tile.STATE_ACTIVE else Tile.STATE_INACTIVE
        tile.label = if (running) getString(R.string.tile_sharing_on) else getString(R.string.app_name)
        if (Build.VERSION.SDK_INT >= 29) {
            tile.contentDescription = getString(if (running) R.string.tile_description_on else R.string.tile_description_off)
        }
        tile.updateTile()
    }

    override fun onClick() {
        super.onClick()
        if (TransferService.sessions.value != null) {
            stopService(Intent(this, TransferService::class.java))
            return
        }
        if (!TransferService.isAllowedListen(AppSettings.listen(this))) {
            Toast.makeText(this, "Choose a private network or loopback address in MeDrop settings.",
                Toast.LENGTH_LONG).show()
            return
        }
        val start = Intent(this, TransferService::class.java)
            .setAction(TransferService.START)
            .putExtra("listen", AppSettings.listen(this))
            .putExtra("advertise", AppSettings.advertise(this))
            .apply {
                val chosen = AppSettings.chosenName(this@TransferTileService)
                if (chosen.isNotEmpty()) putExtra("name", chosen)
            }
        try {
            startForegroundService(start)
            if (Build.VERSION.SDK_INT >= 33 &&
                checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
                Toast.makeText(this, "Sharing started. Enable notifications in the app to see its status.",
                    Toast.LENGTH_LONG).show()
            }
        } catch (_: Exception) {
            Toast.makeText(this, "Android did not allow sharing to start. Open the app and start it there.",
                Toast.LENGTH_LONG).show()
        }
    }
}
