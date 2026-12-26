package io.github.blackkostia.networkmesh

import org.json.JSONObject

/** The Go part of the app, see android/core/main.go. */
object Core {
    init {
        System.loadLibrary("mesh")
    }

    private external fun start(dir: ByteArray, zone: ByteArray): ByteArray
    private external fun call(method: ByteArray, args: ByteArray): ByteArray
    private external fun plan(gen: Int): ByteArray

    /** Gives the descriptor of the VPN away, or -1 when there is none. */
    external fun tun(fd: Int)

    fun start(dir: String, zone: String) = String(start(dir.toByteArray(), zone.toByteArray()))

    /** Asks for something and returns the answer as it is. May take seconds. */
    fun call(method: String, args: String = "{}") = String(call(method.toByteArray(), args.toByteArray()))

    /** Waits until the VPN has to be another one than the one with number [gen]. */
    fun next(gen: Int) = JSONObject(String(plan(gen)))

    fun state(): JSONObject = JSONObject(call("state")).optJSONObject("ok") ?: JSONObject()

    fun power(on: Boolean) = call("power", JSONObject().put("on", on).toString())
}
