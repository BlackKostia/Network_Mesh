package io.github.blackkostia.networkmesh

import android.app.PendingIntent
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.net.VpnService
import android.os.Build
import android.service.quicksettings.Tile
import android.service.quicksettings.TileService

/** The switch in the panel that slides from the top of the screen. */
class Tile : TileService() {
    override fun onStartListening() = show(MeshService.running)

    private fun show(on: Boolean) {
        val tile = qsTile ?: return
        tile.state = if (on) Tile.STATE_ACTIVE else Tile.STATE_INACTIVE
        tile.updateTile()
    }

    override fun onClick() {
        val on = !MeshService.running
        if (on && VpnService.prepare(this) != null) { // the user has to agree first
            val i = Intent(this, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            if (Build.VERSION.SDK_INT >= 34) {
                startActivityAndCollapse(PendingIntent.getActivity(this, 2, i, PendingIntent.FLAG_IMMUTABLE))
            } else {
                @Suppress("DEPRECATION", "StartActivityAndCollapseDeprecated")
                startActivityAndCollapse(i)
            }
            return
        }
        MeshService.turn(this, on)
        show(on)
    }

    companion object {
        fun refresh(c: Context) = requestListeningState(c, ComponentName(c, io.github.blackkostia.networkmesh.Tile::class.java))
    }
}
