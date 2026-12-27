package io.github.blackkostia.networkmesh

import android.content.Context
import android.content.pm.PackageManager
import android.net.ConnectivityManager
import android.net.LinkProperties
import android.net.Network
import android.net.NetworkCapabilities
import android.net.TrafficStats
import android.net.wifi.WifiManager
import android.os.Build
import android.provider.Settings
import android.telephony.TelephonyManager
import org.json.JSONArray
import org.json.JSONObject
import java.net.InterfaceAddress
import java.net.NetworkInterface

/**
 * The connections of the phone itself, for the page with all networks. Wi-Fi and
 * the mobile one are always there, so that it is clear why they are not in use.
 * The name of the Wi-Fi is missing: Android gives it only to apps that may know
 * where the phone is.
 */
class Links(private val c: Context, private val connectivity: ConnectivityManager) {
    private val shared = Regex("(ap|swlan|softap|wlan|rndis|usb|ncm|bt-pan)\\d*")

    /** [best] is the one that the phone uses. */
    fun list(networks: Map<Network, NetworkCapabilities>, links: Map<Network, LinkProperties>, best: Network?): JSONArray {
        val out = JSONArray()
        val seen = HashSet<String>()
        val kinds = HashSet<String>()
        for ((n, caps) in networks) {
            val link = links[n] ?: connectivity.getLinkProperties(n) ?: continue
            val kind = kind(caps)
            kinds.add(kind)
            out.put(of(kind, link, seen).put("state", when {
                caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_CAPTIVE_PORTAL) -> "login"
                !caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED) -> "none"
                n == best -> "main"
                else -> "on"
            }).put("metered", !caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_METERED)))
        }
        val pm = c.packageManager
        if ("wifi" !in kinds && pm.hasSystemFeature(PackageManager.FEATURE_WIFI)) {
            val on = c.getSystemService(WifiManager::class.java)?.isWifiEnabled == true
            out.put(JSONObject().put("kind", "wifi").put("state", if (on) "away" else "off"))
        }
        if ("mobile" !in kinds) mobile(networks.isNotEmpty())?.let { out.put(it) }
        if (!MeshService.running) other(seen)?.let { out.put(it) }
        for (i in NetworkInterface.getNetworkInterfaces() ?: return out) {
            // Wi-Fi, USB or Bluetooth with an address and no connection on it: the phone gives its internet to others.
            if (i.name in seen || !shared.matches(i.name) || !i.isUp) continue
            val own = i.interfaceAddresses.filter { it.address.isSiteLocalAddress && it.address.address.size == 4 }
            if (own.isEmpty()) continue
            out.put(JSONObject().put("kind", "hotspot").put("state", "shares").put("dev", i.name)
                .put("ips", JSONArray(own.map { text(it) })).traffic(i.name))
        }
        return out
    }

    private fun kind(caps: NetworkCapabilities) = when {
        caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) -> "wifi"
        caps.hasTransport(NetworkCapabilities.TRANSPORT_CELLULAR) -> "mobile"
        caps.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET) -> "ethernet"
        caps.hasTransport(NetworkCapabilities.TRANSPORT_BLUETOOTH) -> "bluetooth"
        else -> "other"
    }

    private fun of(kind: String, link: LinkProperties, seen: MutableSet<String>): JSONObject {
        val dev = link.interfaceName ?: ""
        seen.add(dev)
        val x = JSONObject().put("kind", kind).put("dev", dev)
            .put("ips", JSONArray(link.linkAddresses.filter { !it.address.isLinkLocalAddress }.map { it.toString() }))
            .put("router", link.routes.filter { it.isDefaultRoute }.mapNotNull { it.gateway }.filter { !it.isAnyLocalAddress }
                .minByOrNull { it.address.size }?.hostAddress?.substringBefore('%') ?: "")
            .put("dns", JSONArray(link.dnsServers.mapNotNull { it.hostAddress?.substringBefore('%') }))
        if (kind == "mobile") x.put("name", phone()?.networkOperatorName ?: "")
        return x.traffic(dev)
    }

    private fun text(a: InterfaceAddress) = a.address.hostAddress + "/" + a.networkPrefixLength

    /** Since the phone has started. */
    private fun JSONObject.traffic(dev: String): JSONObject {
        if (Build.VERSION.SDK_INT >= 31 && dev.isNotEmpty()) {
            val got = TrafficStats.getRxBytes(dev)
            val sent = TrafficStats.getTxBytes(dev)
            if (got >= 0 && sent >= 0) put("in", got).put("out", sent)
        }
        return this
    }

    private fun phone() = c.getSystemService(TelephonyManager::class.java)

    /** Android turns the mobile connection on only when there is no Wi-Fi. */
    private fun mobile(others: Boolean): JSONObject? {
        val p = phone() ?: return null
        if (!c.packageManager.hasSystemFeature(PackageManager.FEATURE_TELEPHONY) || p.simState != TelephonyManager.SIM_STATE_READY) return null
        val plane = Settings.Global.getInt(c.contentResolver, Settings.Global.AIRPLANE_MODE_ON, 0) != 0
        val on = try {
            p.isDataEnabled
        } catch (e: SecurityException) { // some makers want more for it
            true
        }
        return JSONObject().put("kind", "mobile").put("name", p.networkOperatorName ?: "").put("state", if (!on || plane) "off" else if (others) "idle" else "away")
    }

    /** The VPN of another app, which has the one place that Android gives. */
    private fun other(seen: MutableSet<String>): JSONObject? {
        @Suppress("DEPRECATION")
        for (n in connectivity.allNetworks) {
            if (connectivity.getNetworkCapabilities(n)?.hasTransport(NetworkCapabilities.TRANSPORT_VPN) != true) continue
            return of("vpn", connectivity.getLinkProperties(n) ?: continue, seen).put("state", "on")
        }
        return null
    }
}
