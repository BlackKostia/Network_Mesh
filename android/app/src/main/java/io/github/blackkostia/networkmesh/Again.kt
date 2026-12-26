package io.github.blackkostia.networkmesh

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent

/** Turns the VPN on again after a restart of the phone or an update of the app, if it was on. */
class Again : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action !in setOf(Intent.ACTION_BOOT_COMPLETED, Intent.ACTION_MY_PACKAGE_REPLACED, OVER)) return
        val wait = goAsync()
        (context.applicationContext as App).resume { wait.finish() }
    }

    companion object {
        /** From App.startOver. */
        const val OVER = "over"
    }
}
