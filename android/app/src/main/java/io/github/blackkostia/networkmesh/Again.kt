package io.github.blackkostia.networkmesh

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent

/** Turns the VPN on again after a restart of the phone or an update of the app, if it was on. */
class Again : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action != Intent.ACTION_BOOT_COMPLETED && intent.action != Intent.ACTION_MY_PACKAGE_REPLACED) return
        val wait = goAsync()
        if (intent.action == Intent.ACTION_MY_PACKAGE_REPLACED) Updates.tellDone(context)
        (context.applicationContext as App).resume { wait.finish() }
    }
}
