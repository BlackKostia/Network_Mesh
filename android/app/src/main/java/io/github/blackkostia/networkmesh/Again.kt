package io.github.blackkostia.networkmesh

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.net.VpnService

/** Turns the VPN on again after a restart of the phone or an update of the app, if it was on. */
class Again : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action != Intent.ACTION_BOOT_COMPLETED && intent.action != Intent.ACTION_MY_PACKAGE_REPLACED) return
        val app = context.applicationContext as App
        val wait = goAsync()
        app.worker.post {
            if (Core.state().optBoolean("on") && VpnService.prepare(app) == null) MeshService.turn(app, true)
            wait.finish()
        }
    }
}
