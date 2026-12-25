package io.github.blackkostia.networkmesh

import android.Manifest
import android.annotation.SuppressLint
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.Bitmap
import android.graphics.Canvas
import android.net.Uri
import android.net.VpnService
import android.os.Build
import android.os.Bundle
import android.provider.OpenableColumns
import android.provider.Settings
import android.view.ViewGroup
import android.view.WindowInsets
import android.webkit.JavascriptInterface
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.FrameLayout
import androidx.activity.ComponentActivity
import androidx.activity.OnBackPressedCallback
import androidx.activity.result.contract.ActivityResultContracts
import com.journeyapps.barcodescanner.ScanContract
import com.journeyapps.barcodescanner.ScanOptions
import org.json.JSONArray
import org.json.JSONObject
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import java.io.IOException
import java.util.concurrent.Executors

/** Shows the pages in assets/ui and does for them what only an app can do. */
class MainActivity : ComponentActivity() {
    private lateinit var web: WebView
    private val pool = Executors.newFixedThreadPool(4)
    private var waiting: Int? = null // the question of the page that a system window answers

    private val permit = registerForActivityResult(ActivityResultContracts.StartActivityForResult()) {
        val ok = it.resultCode == RESULT_OK
        if (ok) MeshService.turn(this, true)
        finish(JSONObject().put("ok", ok))
    }
    private val notify = registerForActivityResult(ActivityResultContracts.RequestPermission()) { }
    private val pick = registerForActivityResult(ActivityResultContracts.OpenDocument()) { finishFile(it) }
    private val scan = registerForActivityResult(ScanContract()) {
        finish(JSONObject().put("ok", it.contents?.let { t -> JSONObject().put("name", "").put("text", t) } ?: JSONObject.NULL))
    }

    @SuppressLint("SetJavaScriptEnabled")
    override fun onCreate(saved: Bundle?) {
        super.onCreate(saved)
        WebView.setWebContentsDebuggingEnabled(BuildConfig.DEBUG)
        web = WebView(this)
        web.setBackgroundColor(getColor(R.color.paper))
        web.settings.javaScriptEnabled = true
        web.settings.allowFileAccess = false
        web.settings.allowContentAccess = false
        web.addJavascriptInterface(Door(), "Android")
        web.webViewClient = Pages()
        val frame = FrameLayout(this)
        frame.setBackgroundColor(getColor(R.color.paper))
        frame.addView(web, ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT)
        frame.setOnApplyWindowInsetsListener { v, all ->
            if (Build.VERSION.SDK_INT >= 30) {
                val i = all.getInsets(WindowInsets.Type.systemBars() or WindowInsets.Type.displayCutout() or WindowInsets.Type.ime())
                v.setPadding(i.left, i.top, i.right, i.bottom)
                WindowInsets.CONSUMED
            } else {
                v.onApplyWindowInsets(all)
            }
        }
        setContentView(frame)
        onBackPressedDispatcher.addCallback(this, object : OnBackPressedCallback(true) {
            override fun handleOnBackPressed() {
                web.evaluateJavascript("typeof goBack === 'function' && goBack()") { if (it != "true") finish() }
            }
        })
        web.loadUrl("$HOME/index.html")
    }

    override fun onStart() {
        super.onStart()
        web.onResume()
        // The VPN should be on, but Android has ended it and not brought it back.
        (application as App).worker.post {
            if (!MeshService.running && Core.state().optBoolean("on")) {
                if (VpnService.prepare(this) == null) runOnUiThread { MeshService.turn(this, true) } else Core.power(false)
            }
        }
    }

    override fun onStop() {
        web.onPause() // stops the page's timers
        super.onStop()
    }

    override fun onDestroy() {
        web.destroy()
        pool.shutdown()
        super.onDestroy()
    }

    private fun answer(id: Int, json: String) = runOnUiThread {
        if (!isDestroyed) web.evaluateJavascript("answer($id, ${JSONObject.quote(json)})", null)
    }

    private fun finish(result: JSONObject) {
        waiting?.let { answer(it, result.toString()) }
        waiting = null
    }

    private fun finishFile(uri: Uri?) {
        if (uri == null) return finish(JSONObject().put("ok", JSONObject.NULL))
        val id = waiting ?: return
        waiting = null
        pool.execute {
            val result = try {
                var name = ""
                contentResolver.query(uri, arrayOf(OpenableColumns.DISPLAY_NAME), null, null, null)?.use {
                    if (it.moveToFirst()) name = it.getString(0) ?: ""
                }
                val bytes = contentResolver.openInputStream(uri)?.use { s ->
                    val out = ByteArrayOutputStream()
                    val b = ByteArray(8192)
                    while (out.size() <= MAX_FILE) {
                        val n = s.read(b)
                        if (n < 0) break
                        out.write(b, 0, n)
                    }
                    out.toByteArray()
                } ?: throw IOException()
                if (bytes.size > MAX_FILE) problem("unknown_file")
                else JSONObject().put("ok", JSONObject().put("name", name).put("text", String(bytes)))
            } catch (e: Exception) {
                problem("no_file")
            }
            answer(id, result.toString())
        }
    }

    private fun problem(code: String) = JSONObject().put("error", JSONObject().put("code", code))

    /** What the pages may call. The answer comes later through answer(id, …). */
    private inner class Door {
        @JavascriptInterface
        fun ask(id: Int, method: String, args: String) {
            if (!method.startsWith("phone.")) {
                pool.execute { answer(id, Core.call(method, args)) }
                return
            }
            runOnUiThread {
                try {
                    phone(id, method.removePrefix("phone."), JSONObject(args))
                } catch (e: Exception) {
                    answer(id, problem("no_app").toString())
                }
            }
        }
    }

    private fun phone(id: Int, method: String, args: JSONObject) {
        val done = { answer(id, "{\"ok\":true}") }
        when (method) {
            "turn" -> {
                if (!args.getBoolean("on")) {
                    MeshService.turn(this, false)
                    return done()
                }
                if (Build.VERSION.SDK_INT >= 33 && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
                    notify.launch(Manifest.permission.POST_NOTIFICATIONS)
                }
                val i = VpnService.prepare(this)
                if (i == null) {
                    MeshService.turn(this, true)
                    return done()
                }
                waiting = id
                permit.launch(i)
            }
            "file" -> {
                waiting = id
                pick.launch(arrayOf("*/*"))
            }
            "scan" -> {
                waiting = id
                scan.launch(
                    ScanOptions().setDesiredBarcodeFormats(ScanOptions.QR_CODE).setPrompt(getString(R.string.scan))
                        .setBeepEnabled(false).setOrientationLocked(false)
                )
            }
            "open" -> {
                val uri = Uri.parse(args.getString("url"))
                if (uri.scheme != "https" && uri.scheme != "http") return answer(id, problem("no_app").toString())
                startActivity(Intent(Intent.ACTION_VIEW, uri))
                done()
            }
            "settings" -> {
                startActivity(Intent(if (args.optString("page") == "vpn") Settings.ACTION_VPN_SETTINGS else Settings.ACTION_WIRELESS_SETTINGS))
                done()
            }
            "copy" -> {
                getSystemService(ClipboardManager::class.java).setPrimaryClip(ClipData.newPlainText("", args.getString("text")))
                done()
            }
            "share" -> {
                val i = Intent(Intent.ACTION_SEND).setType("text/plain").putExtra(Intent.EXTRA_TEXT, args.getString("text"))
                startActivity(Intent.createChooser(i, null))
                done()
            }
            "apps" -> pool.execute { answer(id, JSONObject().put("ok", apps()).toString()) }
            "about" -> answer(
                id, JSONObject().put(
                    "ok", JSONObject().put("version", BuildConfig.VERSION_NAME).put("android", Build.VERSION.RELEASE)
                        .put("model", Build.MANUFACTURER + " " + Build.MODEL).put("running", MeshService.running)
                ).toString()
            )
            else -> answer(id, problem("bad_request").toString())
        }
    }

    private fun apps(): JSONArray {
        val main = Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_LAUNCHER)
        val seen = HashSet<String>()
        val out = JSONArray()
        packageManager.queryIntentActivities(main, 0)
            .filter { it.activityInfo.packageName != packageName && seen.add(it.activityInfo.packageName) }
            .map { it.loadLabel(packageManager).toString() to it.activityInfo.packageName }
            .sortedBy { it.first.lowercase() }
            .forEach { out.put(JSONObject().put("name", it.first).put("id", it.second)) }
        return out
    }

    /** Serves the pages from the app itself and lets them go nowhere else. */
    private inner class Pages : WebViewClient() {
        override fun shouldOverrideUrlLoading(view: WebView, r: WebResourceRequest) = true

        override fun shouldInterceptRequest(view: WebView, r: WebResourceRequest): WebResourceResponse {
            val none = WebResourceResponse("text/plain", "utf-8", 404, "Not Found", emptyMap(), ByteArrayInputStream(ByteArray(0)))
            val url = r.url.toString()
            if (!url.startsWith("$HOME/")) return none
            val path = r.url.path!!.removePrefix("/")
            if (path.startsWith("icon/")) return icon(path.removePrefix("icon/")) ?: none
            val type = when (path.substringAfterLast('.')) {
                "html" -> "text/html"
                "js" -> "text/javascript"
                "css" -> "text/css"
                "svg" -> "image/svg+xml"
                else -> return none
            }
            return try {
                WebResourceResponse(type, "utf-8", assets.open("ui/$path"))
            } catch (e: IOException) {
                none
            }
        }
    }

    private fun icon(name: String): WebResourceResponse? = try {
        val d = packageManager.getApplicationIcon(name)
        val b = Bitmap.createBitmap(96, 96, Bitmap.Config.ARGB_8888)
        d.setBounds(0, 0, 96, 96)
        d.draw(Canvas(b))
        val out = ByteArrayOutputStream()
        b.compress(Bitmap.CompressFormat.PNG, 100, out)
        WebResourceResponse("image/png", null, ByteArrayInputStream(out.toByteArray()))
    } catch (e: PackageManager.NameNotFoundException) {
        null
    }

    private companion object {
        const val HOME = "https://network-mesh.invalid"
        const val MAX_FILE = 256 * 1024
    }
}
