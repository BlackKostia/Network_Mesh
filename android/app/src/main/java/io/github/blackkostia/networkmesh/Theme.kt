package io.github.blackkostia.networkmesh

import android.app.UiModeManager
import android.content.Context
import android.content.res.Configuration
import android.os.Build

/** Light, dark, or as the phone has it. */
object Theme {
    fun chosen(c: Context): String = Updates.prefs(c).getString("theme", null) ?: ""

    fun isDark(c: Context) = c.resources.configuration.uiMode and Configuration.UI_MODE_NIGHT_MASK == Configuration.UI_MODE_NIGHT_YES

    fun choose(a: MainActivity, theme: String) {
        Updates.prefs(a).edit().putString("theme", if (theme == "light" || theme == "dark") theme else "").apply()
        // Android itself opens the activity again when its colors change.
        if (Build.VERSION.SDK_INT >= 31) tell(a) else a.recreate()
    }

    /** Since Android 12 the system knows the choice, so the first moment of a start fits too. */
    fun tell(c: Context) {
        if (Build.VERSION.SDK_INT < 31) return
        c.getSystemService(UiModeManager::class.java).setApplicationNightMode(
            when (chosen(c)) {
                "light" -> UiModeManager.MODE_NIGHT_NO
                "dark" -> UiModeManager.MODE_NIGHT_YES
                else -> UiModeManager.MODE_NIGHT_AUTO
            }
        )
    }

    /** For older phones: what differs from the configuration of the phone. */
    fun own(c: Context): Configuration? {
        if (Build.VERSION.SDK_INT >= 31 || chosen(c) == "") return null
        val o = Configuration()
        o.fontScale = 0f // not a wish of its own
        o.uiMode = if (chosen(c) == "dark") Configuration.UI_MODE_NIGHT_YES else Configuration.UI_MODE_NIGHT_NO
        return o
    }
}
