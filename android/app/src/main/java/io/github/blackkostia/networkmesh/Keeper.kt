package io.github.blackkostia.networkmesh

import android.app.Service
import android.content.Intent
import android.os.IBinder

/**
 * Brings the VPN back after Android has ended the whole program, for example for
 * its memory. Android promises that for MeshService too, but forgets a VpnService
 * whose interface goes away in the same moment. It does start this one again.
 */
class Keeper : Service() {
    override fun onStartCommand(intent: Intent?, flags: Int, id: Int): Int {
        if (intent == null) (application as App).resume()
        return START_STICKY
    }

    override fun onBind(intent: Intent?): IBinder? = null
}
