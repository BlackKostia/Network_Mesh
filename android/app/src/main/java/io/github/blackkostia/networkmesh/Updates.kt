package io.github.blackkostia.networkmesh

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.job.JobInfo
import android.app.job.JobParameters
import android.app.job.JobScheduler
import android.app.job.JobService
import android.content.BroadcastReceiver
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.SharedPreferences
import android.content.pm.PackageInstaller
import android.os.Build
import android.util.Log
import org.json.JSONObject
import java.io.File
import kotlin.concurrent.thread

/** New versions from the releases on GitHub. The Go part finds and checks them, Android installs them. */
object Updates {
    private const val JOB = 1
    private const val NOTE = 3
    private const val DAY = 24 * 3600 * 1000L

    /** What went wrong with the last installation, as an error of the pages. */
    @Volatile
    private var problem: JSONObject? = null

    @Volatile
    private var busy = false

    /** Whether the app is on the screen. Android lets nobody ask from behind. */
    @Volatile
    var visible = false
    private var question: Intent? = null

    fun prefs(c: Context): SharedPreferences = c.getSharedPreferences("app", Context.MODE_PRIVATE)
    private fun auto(c: Context) = prefs(c).getBoolean("updates", true)

    /** Looks once a day, if the user has not turned that off. */
    fun plan(c: Context) {
        val jobs = c.getSystemService(JobScheduler::class.java)
        if (!auto(c)) jobs.cancel(JOB)
        else if (jobs.getPendingJob(JOB) == null) jobs.schedule(
            JobInfo.Builder(JOB, ComponentName(c, Look::class.java)).setPeriodic(DAY)
                .setRequiredNetworkType(JobInfo.NETWORK_TYPE_ANY).setPersisted(true).build()
        )
    }

    fun setAuto(c: Context, on: Boolean) {
        prefs(c).edit().putBoolean("updates", on).apply()
        plan(c)
    }

    fun state(c: Context): JSONObject {
        val found = JSONObject(Core.call("update")).optJSONObject("ok")
        return JSONObject().put("version", BuildConfig.VERSION_NAME).put("auto", auto(c)).put("busy", busy).put("test", BuildConfig.DEBUG)
            .put("found", found ?: JSONObject.NULL).put("problem", problem ?: JSONObject.NULL)
            .put("from", prefs(c).getString("news", null) ?: JSONObject.NULL)
    }

    /** Asks GitHub. Returns the error, or null. */
    fun look(c: Context): JSONObject? {
        val answer = JSONObject(Core.call("findUpdate", JSONObject().put("name", BuildConfig.VERSION_NAME).toString()))
        return answer.optJSONObject("error")
    }

    /** For the opened app: not every time, GitHub counts the questions. */
    fun lookSometimes(c: Context) {
        if (auto(c) && System.currentTimeMillis() - prefs(c).getLong("tried", 0) > 6 * 3600 * 1000L) {
            prefs(c).edit().putLong("tried", System.currentTimeMillis()).apply()
            thread(name = "update") { look(c) }
        }
    }

    fun tellNew(c: Context) {
        val v = JSONObject(Core.call("update")).optJSONObject("ok")?.getString("version") ?: return
        if (prefs(c).getString("told", "") == v) return
        prefs(c).edit().putString("told", v).apply()
        notify(c, c.getString(R.string.update_new, v), c.getString(R.string.update_new_more), MainActivity.UPDATE)
    }

    /** At every start of the program: says so if it is another version than before. */
    fun tellDone(c: Context) {
        val before = prefs(c).getString("version", null)
        if (before == BuildConfig.VERSION_NAME) return
        prefs(c).edit().putString("version", BuildConfig.VERSION_NAME).apply()
        if (before == null) return
        // The pages say what is new since the version whose news the user has seen.
        if (!prefs(c).contains("news")) prefs(c).edit().putString("news", before).apply()
        notify(c, c.getString(R.string.update_done, BuildConfig.VERSION_NAME), "", null)
    }

    private fun notify(c: Context, title: String, text: String, action: String?) {
        val m = c.getSystemService(NotificationManager::class.java)
        m.createNotificationChannel(NotificationChannel("update", c.getString(R.string.channel_update), NotificationManager.IMPORTANCE_LOW))
        val i = PendingIntent.getActivity(c, 4, Intent(c, MainActivity::class.java).setAction(action), PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
        m.notify(NOTE, Notification.Builder(c, "update").setSmallIcon(R.drawable.ic_mesh).setContentTitle(title)
            .setContentText(text).setContentIntent(i).setAutoCancel(true).build())
    }

    /** Downloads and hands over to Android, which asks the user and then ends this program. */
    fun install(c: Context) {
        if (busy) return
        busy = true
        problem = null
        thread(name = "update") {
            try {
                // Android may have restarted this program since the look.
                if (JSONObject(Core.call("update")).isNull("ok")) look(c)
                val answer = JSONObject(Core.call("fetchUpdate"))
                val path = answer.optString("ok")
                if (path.isEmpty()) problem = answer.optJSONObject("error") else hand(c, File(path))
            } catch (e: Exception) {
                Log.e("NetworkMesh", "update", e)
                fail(e.message ?: e.toString())
            } finally {
                prefs(c).edit().remove("install").apply()
                busy = false
            }
        }
    }

    private fun fail(why: String) {
        problem = JSONObject().put("code", "update_install").put("detail", why)
    }

    private fun hand(c: Context, file: File) {
        val installer = c.packageManager.packageInstaller
        for (old in installer.mySessions) runCatching { installer.abandonSession(old.sessionId) }
        val params = PackageInstaller.SessionParams(PackageInstaller.SessionParams.MODE_FULL_INSTALL)
        params.setSize(file.length())
        // From the second update on, Android can do without the question.
        if (Build.VERSION.SDK_INT >= 31) params.setRequireUserAction(PackageInstaller.SessionParams.USER_ACTION_NOT_REQUIRED)
        val id = installer.createSession(params)
        installer.openSession(id).use { s ->
            s.openWrite("app", 0, file.length()).use { out ->
                file.inputStream().use { it.copyTo(out) }
                s.fsync(out)
            }
            file.delete()
            // Android fills in the result, so the intent has to be changeable.
            val flags = PendingIntent.FLAG_UPDATE_CURRENT or if (Build.VERSION.SDK_INT >= 31) PendingIntent.FLAG_MUTABLE else 0
            s.commit(PendingIntent.getBroadcast(c, id, Intent(c, Installed::class.java), flags).intentSender)
        }
    }

    /** Shows the question of Android, now or as soon as the app is opened. */
    fun askNow(c: Context) {
        if (visible) question?.let { question = null; c.startActivity(it) }
    }

    fun result(c: Context, i: Intent) {
        when (val status = i.getIntExtra(PackageInstaller.EXTRA_STATUS, PackageInstaller.STATUS_FAILURE)) {
            PackageInstaller.STATUS_PENDING_USER_ACTION -> {
                @Suppress("DEPRECATION")
                val ask = i.getParcelableExtra<Intent>(Intent.EXTRA_INTENT) ?: return
                question = ask.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                askNow(c)
            }
            PackageInstaller.STATUS_SUCCESS, PackageInstaller.STATUS_FAILURE_ABORTED -> {} // done, or the user said no
            else -> fail(i.getStringExtra(PackageInstaller.EXTRA_STATUS_MESSAGE) ?: status.toString())
        }
    }
}

/** Hears from Android how the installation goes. */
class Installed : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) = Updates.result(context, intent)
}

/** The daily look for a new version. */
class Look : JobService() {
    override fun onStartJob(params: JobParameters): Boolean {
        thread(name = "update") {
            val error = Updates.look(applicationContext)
            if (error == null) Updates.tellNew(applicationContext) else Log.w("NetworkMesh", "looking for updates: $error")
            jobFinished(params, false)
        }
        return true
    }

    override fun onStopJob(params: JobParameters) = false
}
