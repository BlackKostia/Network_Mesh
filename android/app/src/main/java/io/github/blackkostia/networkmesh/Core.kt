package io.github.blackkostia.networkmesh

import android.net.ConnectivityManager
import android.os.Build
import android.system.OsConstants
import org.json.JSONObject
import java.net.InetAddress
import java.net.InetSocketAddress

/** The Go part of the app, see android/core/main.go. */
object Core {
    init {
        System.loadLibrary("mesh")
    }

    private external fun start(dir: ByteArray, zone: ByteArray, id: ByteArray, key: ByteArray): ByteArray
    private external fun newKey(id: ByteArray, key: ByteArray): ByteArray
    private external fun call(method: ByteArray, args: ByteArray): ByteArray
    private external fun plan(gen: Int): ByteArray

    /** Gives the descriptor of the VPN away, or -1 when there is none. */
    external fun tun(fd: Int)

    /** [vault] is the key of the saved secrets, or says why there is none. */
    fun start(dir: String, zone: String, vault: Vault.Key) =
        String(start(dir.toByteArray(), zone.toByteArray(), vault.id.toByteArray(), vault.key))

    /** Begins with a new key after the user has read what that means. False if there is none. */
    fun renew(vault: Vault.Key) = vault.key.isNotEmpty() && String(newKey(vault.id.toByteArray(), vault.key)) == ""

    lateinit var app: App

    /**
     * The Go part asks whose a connection is: the packages with spaces between, empty for a
     * part of Android, null when nobody knows, or "?" when this Android does not tell. It then
     * asks again with the [uid] that it has found itself.
     */
    @Suppress("unused")
    private fun owner(udp: Boolean, src: ByteArray, srcPort: Int, dst: ByteArray, dstPort: Int, uid: Int): ByteArray? {
        var id = uid
        if (id < 0) {
            if (Build.VERSION.SDK_INT < 29) return "?".toByteArray()
            id = app.getSystemService(ConnectivityManager::class.java).getConnectionOwnerUid(
                if (udp) OsConstants.IPPROTO_UDP else OsConstants.IPPROTO_TCP,
                InetSocketAddress(InetAddress.getByAddress(src), srcPort), InetSocketAddress(InetAddress.getByAddress(dst), dstPort)
            )
            if (id < 0) return null // Process.INVALID_UID
        }
        // The advertisements inside a program run beside it, with a number of their own.
        if (id % 100_000 in 20_000..29_999) id -= 10_000
        val apps = app.packageManager.getPackagesForUid(id)
        if (apps == null && id % 100_000 >= 10_000) return null // a program, but which one?
        return apps.orEmpty().joinToString(" ").toByteArray()
    }

    /** Asks for something and returns the answer as it is. May take seconds. */
    fun call(method: String, args: String = "{}") = String(call(method.toByteArray(), args.toByteArray()))

    /** Waits until the VPN has to be another one than the one with number [gen]. */
    fun next(gen: Int) = JSONObject(String(plan(gen)))

    fun state(): JSONObject = JSONObject(call("state")).optJSONObject("ok") ?: JSONObject()

    fun power(on: Boolean) = call("power", JSONObject().put("on", on).toString())
}
