package io.github.blackkostia.networkmesh

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.content.pm.ServiceInfo
import android.net.IpPrefix
import android.net.VpnService
import android.os.Build
import android.os.Handler
import android.os.Looper
import android.system.OsConstants
import android.util.Log
import org.json.JSONArray
import org.json.JSONObject
import java.net.InetAddress

/** The phone's one VPN. The Go part says what it should look like. */
class MeshService : VpnService() {
    private val main = Handler(Looper.getMainLooper())
    private var planner: Thread? = null
    private var shown = ""
    private var wanted = false
    private var last = 0

    @Volatile
    private var alive = true

    override fun onStartCommand(intent: Intent?, flags: Int, id: Int): Int {
        // Also when Android starts it, as an always-on VPN after a restart.
        foreground()
        last = id
        if (intent?.action == STOP) {
            wanted = false
            if (planner == null) leave() else stop()
            return START_NOT_STICKY
        }
        wanted = true
        if (planner == null) begin()
        return START_STICKY
    }

    /** With "Block connections without VPN" Android lets nothing past us, so we carry the rest too. */
    private fun lockdown() {
        val on = Build.VERSION.SDK_INT >= 29 && isLockdownEnabled
        (application as App).worker.post { Core.call("lockdown", JSONObject().put("on", on).toString()) }
    }

    private fun begin() {
        lockdown()
        running = true
        getSystemService(NotificationManager::class.java).cancel(ASK)
        try {
            startService(Intent(this, Keeper::class.java))
        } catch (e: IllegalStateException) { // not in the foreground yet; the VPN works without it
            Log.w("NetworkMesh", e)
        }
        // Behind the last press, else an "off" just before could get lost.
        val p = Thread({ follow() }, "planner")
        planner = p
        (application as App).worker.post {
            Core.power(true)
            p.start()
        }
        main.removeCallbacks(watch)
        main.post(watch)
    }

    /** The planner sees it and ends the service. */
    private fun stop() {
        (application as App).worker.post { Core.power(false) }
    }

    private fun leave() {
        planner = null
        if (wanted) return begin() // turned on again in the meantime
        running = false
        stopService(Intent(this, Keeper::class.java))
        stopForeground(STOP_FOREGROUND_REMOVE)
        stopSelfResult(last)
        Tile.refresh(this)
    }

    /** The end of the planner: off, or [lost] when Android does not give the VPN. */
    private fun end(lost: Boolean) {
        Core.tun(-1)
        main.post {
            if (lost) wanted = false
            leave()
        }
    }

    private fun follow() {
        var gen = 0
        while (alive) {
            val plan = Core.next(gen)
            if (!alive) return
            gen = plan.optInt("gen", gen)
            if (!plan.optBoolean("on")) return end(false)
            // The old interface stays until the new one is there, so nothing gets
            // past the VPN in between.
            val fd = try {
                establish(plan)
            } catch (e: Exception) {
                Log.e("NetworkMesh", "VPN", e)
                null
            }
            if (fd == null) { // another VPN has taken the place, or the user has withdrawn the right
                Core.power(false)
                return end(true)
            }
            Core.tun(fd)
        }
    }

    private fun establish(plan: JSONObject): Int? {
        val b = Builder().setSession(getString(R.string.app_name)).setMtu(plan.getInt("mtu")).setBlocking(false)
            .addDnsServer(plan.getString("dns")).addSearchDomain(plan.getString("search"))
            .setConfigureIntent(open(this))
            .allowFamily(OsConstants.AF_INET).allowFamily(OsConstants.AF_INET6)
        for (a in plan.getJSONArray("addrs").texts()) b.addAddress(a.substringBefore('/'), a.length())
        for (r in plan.getJSONArray("routes").texts()) b.addRoute(r.substringBefore('/'), r.length())
        if (Build.VERSION.SDK_INT >= 33) {
            for (r in plan.getJSONArray("exclude").texts()) {
                b.excludeRoute(IpPrefix(InetAddress.getByName(r.substringBefore('/')), r.length()))
            }
        }
        if (Build.VERSION.SDK_INT >= 29) b.setMetered(false) // as the connection below it
        // The app's own connections are the tunnels. In the VPN they would go in
        // circles.
        b.addDisallowedApplication(packageName)
        for (p in plan.getJSONArray("skip").texts()) {
            try {
                b.addDisallowedApplication(p)
            } catch (e: PackageManager.NameNotFoundException) {
                // removed from the phone since
            }
        }
        return b.establish()?.detachFd()
    }

    private fun String.length() = substringAfter('/').toInt()
    private fun JSONArray.texts() = List(length()) { getString(it) }

    /** Another VPN took over, or the user turned this one off in the settings. */
    override fun onRevoke() {
        wanted = false
        stop()
    }

    override fun onDestroy() {
        alive = false
        running = false
        main.removeCallbacks(watch)
        Tile.refresh(this)
        super.onDestroy()
    }

    /** Keeps the notification true. The screen shows more, so rarely is enough. */
    private val watch = object : Runnable {
        override fun run() {
            lockdown()
            (application as App).worker.post {
                val text = summary()
                main.post {
                    if (alive && text != shown) {
                        shown = text
                        getSystemService(NotificationManager::class.java).notify(NOTE, note(text))
                        Tile.refresh(this@MeshService)
                    }
                }
            }
            main.postDelayed(this, if (shown.isEmpty() || shown == getString(R.string.starting)) 2000 else 15000)
        }
    }

    private fun summary(): String {
        val state = Core.state()
        if (state.optBoolean("offline")) return getString(R.string.offline)
        val nets = state.optJSONArray("nets") ?: JSONArray()
        val list = List(nets.length()) { nets.getJSONObject(it) }.filter { it.optBoolean("on") }
        val trouble = list.filter { it.optString("state") in setOf("error", "login", "approval", "noanswer") }
        val on = list.filter { it.optString("state") == "on" }
        return when {
            trouble.isNotEmpty() -> getString(R.string.attention, trouble.joinToString { it.optString("name") })
            on.isNotEmpty() -> getString(R.string.connected, on.joinToString { it.optString("name") })
            else -> getString(R.string.starting)
        }
    }

    private fun foreground() {
        getSystemService(NotificationManager::class.java).createNotificationChannel(
            NotificationChannel(CHANNEL, getString(R.string.channel), NotificationManager.IMPORTANCE_LOW)
                .apply { setShowBadge(false) }
        )
        val n = note(shown.ifEmpty { getString(R.string.starting) })
        if (Build.VERSION.SDK_INT >= 34) startForeground(NOTE, n, ServiceInfo.FOREGROUND_SERVICE_TYPE_SYSTEM_EXEMPTED)
        else startForeground(NOTE, n)
    }

    private fun note(text: String): Notification {
        val off = PendingIntent.getService(this, 1, Intent(this, MeshService::class.java).setAction(STOP), PendingIntent.FLAG_IMMUTABLE)
        return Notification.Builder(this, CHANNEL).setSmallIcon(R.drawable.ic_mesh).setContentTitle(getString(R.string.app_name))
            .setContentText(text).setOngoing(true).setShowWhen(false).setOnlyAlertOnce(true).setContentIntent(open(this))
            .addAction(Notification.Action.Builder(null, getString(R.string.turn_off), off).build()).build()
    }

    companion object {
        private const val STOP = "stop"
        private const val CHANNEL = "state"
        private const val NOTE = 1
        private const val ASK = 2

        @Volatile
        var running = false
            private set

        fun open(c: Context): PendingIntent =
            PendingIntent.getActivity(c, 0, Intent(c, MainActivity::class.java), PendingIntent.FLAG_IMMUTABLE)

        /** Says that the VPN is off, because only the user can let it start again. */
        fun askUser(c: Context) {
            val m = c.getSystemService(NotificationManager::class.java)
            m.createNotificationChannel(NotificationChannel("ask", c.getString(R.string.channel_ask), NotificationManager.IMPORTANCE_DEFAULT))
            m.notify(ASK, Notification.Builder(c, "ask").setSmallIcon(R.drawable.ic_mesh).setContentTitle(c.getString(R.string.ask))
                .setContentText(c.getString(R.string.ask_more)).setContentIntent(open(c)).setAutoCancel(true).build())
        }

        /** Only after VpnService.prepare has returned null. */
        fun turn(c: Context, on: Boolean) {
            val i = Intent(c, MeshService::class.java)
            if (on) c.startForegroundService(i) else if (running) c.startService(i.setAction(STOP))
        }
    }
}
