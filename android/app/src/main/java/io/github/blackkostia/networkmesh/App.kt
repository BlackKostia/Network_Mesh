package io.github.blackkostia.networkmesh

import android.app.AlarmManager
import android.app.Application
import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.net.ConnectivityManager
import android.net.LinkProperties
import android.net.Network
import android.net.NetworkCapabilities
import android.net.NetworkRequest
import android.net.VpnService
import android.os.Build
import android.os.Handler
import android.os.HandlerThread
import android.os.PowerManager
import android.os.Process
import android.os.SystemClock
import android.util.Log
import org.json.JSONArray
import org.json.JSONObject
import java.net.NetworkInterface
import java.util.TimeZone

class App : Application() {
    /** What must not hold up the screen, one after another. */
    lateinit var worker: Handler
        private set
    private lateinit var connectivity: ConnectivityManager
    private val networks = HashMap<Network, NetworkCapabilities>()
    private val links = HashMap<Network, LinkProperties>()

    override fun onCreate() {
        super.onCreate()
        Theme.tell(this)
        worker = Handler(HandlerThread("worker").apply { start() }.looper)
        val dir = filesDir.resolve("core").apply { mkdirs() }
        Core.app = this
        Core.start(dir.path, TimeZone.getDefault().id, Vault.open(dir))
        connectivity = getSystemService(ConnectivityManager::class.java)
        tell()
        watchNetworks()
        watchScreen()
        Updates.plan(this)
        Updates.tellDone(this)
        // Android 11 starts the program again after its end, and then stops its
        // services at once, before they hear of it.
        resume()
    }

    /** Turns the VPN on if it should be on and is not, then calls [done]. */
    fun resume(done: () -> Unit = {}) {
        worker.post { resume(4, done) }
    }

    private fun resume(tries: Int, done: () -> Unit) {
        if (!MeshService.running && Core.state().optBoolean("on")) {
            if (VpnService.prepare(this) != null) {
                Log.w("NetworkMesh", "Android has forgotten that the user agreed to the VPN")
                if (tries > 0) { // just after a restart it may only not know yet
                    worker.postDelayed({ resume(tries - 1, done) }, 2000)
                    return
                }
                Core.power(false)
                MeshService.askUser(this)
            } else try {
                MeshService.turn(this, true)
            } catch (e: IllegalStateException) { // not allowed at this moment
                Log.w("NetworkMesh", e)
            }
        }
        done()
    }

    /** Follows the real connections of the phone, never a VPN. */
    private fun watchNetworks() {
        val request = NetworkRequest.Builder()
            .addCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
            .addCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN)
            .build()
        val changes = object : ConnectivityManager.NetworkCallback() {
            override fun onCapabilitiesChanged(network: Network, c: NetworkCapabilities) {
                val old = networks.put(network, c)
                if (old == null || rank(old) != rank(c)) soon()
            }

            override fun onLinkPropertiesChanged(network: Network, l: LinkProperties) {
                links[network] = l
                soon()
            }

            override fun onLost(network: Network) {
                networks.remove(network)
                links.remove(network)
                soon()
            }
        }
        try {
            connectivity.registerNetworkCallback(request, changes, worker)
        } catch (e: SecurityException) {
            startOver(e)
        }
    }

    /**
     * Right after an update Android 11 sometimes starts the program in a state
     * where it does not recognise it: "Package android does not belong to…". That
     * lasts as long as the process, so a new one has to take over.
     */
    private fun startOver(why: Exception) {
        Log.w("NetworkMesh", "starting over", why)
        val prefs = Updates.prefs(this)
        if (System.currentTimeMillis() - prefs.getLong("over", 0) in 0..60_000) { // it did not help
            worker.postDelayed({ watchNetworks() }, 5000)
            return
        }
        prefs.edit().putLong("over", System.currentTimeMillis()).commit()
        val again = PendingIntent.getBroadcast(this, 0, Intent(this, Again::class.java).setAction(Again.OVER), PendingIntent.FLAG_IMMUTABLE)
        val alarms = getSystemService(AlarmManager::class.java)
        val soon = SystemClock.elapsedRealtime() + 1000
        if (Build.VERSION.SDK_INT < 31) alarms.setExact(AlarmManager.ELAPSED_REALTIME_WAKEUP, soon, again)
        else alarms.set(AlarmManager.ELAPSED_REALTIME_WAKEUP, soon, again)
        Process.killProcess(Process.myPid())
    }

    /** Gives [done] the phone's own connections, on the worker. */
    fun ownLinks(done: (JSONArray) -> Unit) {
        worker.post {
            done(try {
                Links(this, connectivity).list(networks, links, best())
            } catch (e: Exception) { // it only fills a list, and phones of some makers have surprises
                Log.w("NetworkMesh", "connections", e)
                JSONArray()
            })
        }
    }

    private fun best() = networks.maxByOrNull { rank(it.value) }?.key

    private val tell = Runnable { tell() }

    /** Several changes come together, for example a new address and new servers. */
    private fun soon() {
        worker.removeCallbacks(tell)
        worker.postDelayed(tell, 300)
    }

    /** The phone itself prefers a checked and unmetered connection. */
    private fun rank(c: NetworkCapabilities): Int {
        var n = 0
        if (c.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED)) n += 4
        if (c.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET)) n += 3
        else if (c.hasTransport(NetworkCapabilities.TRANSPORT_WIFI)) n += 2
        else if (c.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR)) n += 1
        return n
    }

    private fun tell() {
        val best = best()
        val link = best?.let { links[it] ?: connectivity.getLinkProperties(it) }
        val list = JSONArray()
        try {
            for (i in NetworkInterface.getNetworkInterfaces() ?: return) {
                // The VPN itself is one of them.
                if (!i.isUp || i.name.startsWith("tun") || i.name.startsWith("dummy")) continue
                val addresses = JSONArray()
                for (a in i.interfaceAddresses) {
                    val text = a.address.hostAddress ?: continue
                    addresses.put(text.substringBefore('%') + "/" + a.networkPrefixLength)
                }
                // The numbers of net.Flags in Go.
                var flags = 1 or 32
                if (i.isLoopback) flags = flags or 4 else flags = flags or 2
                if (i.isPointToPoint) flags = flags or 8
                if (i.supportsMulticast()) flags = flags or 16
                list.put(
                    JSONObject().put("name", i.name).put("index", i.index).put("mtu", i.mtu)
                        .put("addrs", addresses).put("flags", flags)
                )
            }
        } catch (e: java.net.SocketException) {
            // An interface has gone in the middle of it; its loss comes as a change.
        }
        val dns = JSONArray()
        link?.dnsServers?.forEach { a -> a.hostAddress?.let { dns.put(it.substringBefore('%')) } }
        val info = JSONObject().put("interfaces", list).put("dns", dns)
            .put("default", link?.interfaceName ?: "").put("hostname", Build.MODEL)
        if (Build.VERSION.SDK_INT >= 28) info.put("privateDNS", link?.privateDnsServerName ?: "")
        Core.call("system", info.toString())
    }

    private fun watchScreen() {
        val say = { on: Boolean -> worker.post { Core.call("screen", JSONObject().put("on", on).toString()) } }
        say(getSystemService(PowerManager::class.java).isInteractive)
        registerReceiver(object : BroadcastReceiver() {
            override fun onReceive(context: Context, intent: Intent) {
                say(intent.action == Intent.ACTION_SCREEN_ON)
            }
        }, IntentFilter(Intent.ACTION_SCREEN_ON).apply { addAction(Intent.ACTION_SCREEN_OFF) })
    }
}
