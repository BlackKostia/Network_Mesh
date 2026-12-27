package io.github.blackkostia.networkmesh

import android.Manifest
import android.annotation.SuppressLint
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.content.pm.ShortcutInfo
import android.content.pm.ShortcutManager
import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.drawable.Icon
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
import androidx.lifecycle.Lifecycle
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
    private var showUpdate = false // the page of the new version, from the notification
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

    override fun attachBaseContext(base: Context) {
        super.attachBaseContext(base)
        Theme.own(base)?.let { applyOverrideConfiguration(it) }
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
        // After a choice of the colors the page is back where that was.
        val back = System.currentTimeMillis() - lookChosen in 0..5_000
        lookChosen = 0
        web.loadUrl("$HOME/index.html?theme=${Theme.chosen(this)}&dark=${Theme.isDark(this)}" + if (back) "&tab=more" else "")
        if (saved == null) opened(intent)
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        opened(intent)
    }

    private fun opened(i: Intent?) {
        if (i?.action == UPDATE) showUpdate = true
    }

    /**
     * Android puts an icon on the home screen by itself only for apps from a store,
     * and lets an app add one only through a question of the system.
     */
    private fun addIcon(): Boolean {
        val m = getSystemService(ShortcutManager::class.java)
        if (!m.isRequestPinShortcutSupported) return false
        val open = Intent(Intent.ACTION_MAIN).setClass(this, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        return m.requestPinShortcut(
            ShortcutInfo.Builder(this, "open").setShortLabel(getString(R.string.app_name))
                .setIcon(Icon.createWithResource(this, R.mipmap.ic_launcher)).setIntent(open).build(), null
        )
    }

    /** Android asks once whether this app may install, on a page of the settings. */
    private fun mayInstall(): Boolean {
        if (packageManager.canRequestPackageInstalls()) return true
        Updates.prefs(this).edit().putLong("install", System.currentTimeMillis()).apply()
        startActivity(Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, Uri.parse("package:$packageName")))
        return false
    }

    override fun onStart() {
        super.onStart()
        web.onResume()
        (application as App).resume()
        Updates.lookSometimes(applicationContext)
        Updates.visible = true
        Updates.askNow(this)
        val prefs = Updates.prefs(this)
        // Android may end the program when the user allows it to install, also a
        // moment after it is back on the screen. So the wish stays until it is done.
        val since = System.currentTimeMillis() - prefs.getLong("install", 0)
        if (since in 0..600_000 && packageManager.canRequestPackageInstalls()) Updates.install(applicationContext)
        // The first time, once the pages are there.
        if (!prefs.getBoolean("icon", false)) web.postDelayed({
            if (lifecycle.currentState.isAtLeast(Lifecycle.State.RESUMED) && !prefs.getBoolean("icon", false)) {
                prefs.edit().putBoolean("icon", true).apply()
                addIcon()
            }
        }, 1000)
    }

    override fun onStop() {
        Updates.visible = false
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
            "links" -> (application as App).ownLinks { answer(id, JSONObject().put("ok", it).toString()) }
            "settings" -> {
                if (args.optString("page") == "language" && Build.VERSION.SDK_INT >= 33) {
                    startActivity(Intent(Settings.ACTION_APP_LOCALE_SETTINGS, Uri.fromParts("package", packageName, null)))
                    return done()
                }
                startActivity(Intent(when (args.optString("page")) {
                    "vpn" -> Settings.ACTION_VPN_SETTINGS
                    "wifi" -> Settings.ACTION_WIFI_SETTINGS
                    // The panel has the switch for mobile data on every phone.
                    "mobile" -> if (Build.VERSION.SDK_INT >= 29) Settings.Panel.ACTION_INTERNET_CONNECTIVITY else Settings.ACTION_WIRELESS_SETTINGS
                    else -> Settings.ACTION_WIRELESS_SETTINGS
                }))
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
            "theme" -> {
                lookChosen = System.currentTimeMillis()
                done()
                Theme.choose(this, args.getString("theme"))
            }
            "icon" -> answer(id, JSONObject().put("ok", addIcon()).toString())
            "update" -> {
                val act = args.optString("act")
                if (act == "auto") Updates.setAuto(this, args.getBoolean("on"))
                if (act == "seen") Updates.prefs(this).edit().remove("news").apply()
                if (act == "install" && mayInstall()) Updates.install(applicationContext)
                val show = showUpdate
                showUpdate = false
                pool.execute {
                    val error = if (act == "look") Updates.look(applicationContext) else null
                    answer(id, (if (error != null) JSONObject().put("error", error) else JSONObject().put("ok", Updates.state(applicationContext).put("show", show))).toString())
                }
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

    companion object {
        const val UPDATE = "update"
        private const val HOME = "https://network-mesh.invalid"
        private const val MAX_FILE = 256 * 1024
        private var lookChosen = 0L
    }
}
