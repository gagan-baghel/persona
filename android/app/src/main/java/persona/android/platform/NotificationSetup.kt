package persona.android.platform

import android.Manifest
import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.os.PowerManager
import android.provider.Settings
import androidx.activity.ComponentActivity
import androidx.activity.result.contract.ActivityResultContracts
import androidx.core.content.ContextCompat
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.lifecycleScope
import androidx.lifecycle.withResumed
import kotlinx.coroutines.launch

/** Offers the two system grants once, in front of a paired app. Refusal stays a choice for Settings. */
internal class NotificationSetup(
    private val activity: ComponentActivity,
    private val paired: () -> Boolean,
) {
    // Share the notification-attempt flag with the existing readiness checklist.
    private val preferences = activity.getSharedPreferences("settings-readiness", Context.MODE_PRIVATE)
    private var pending = false
    private val notifications = activity.registerForActivityResult(ActivityResultContracts.RequestPermission()) { next() }
    private val battery = activity.registerForActivityResult(ActivityResultContracts.StartActivityForResult()) { next() }

    fun check() {
        if (!paired() || pending || !activity.lifecycle.currentState.isAtLeast(Lifecycle.State.RESUMED)) return
        if (Build.VERSION.SDK_INT >= 33 && !preferences.getBoolean("notification-requested", false)) {
            preferences.edit().putBoolean("notification-requested", true).apply()
            if (ContextCompat.checkSelfPermission(activity, Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED) {
                pending = true
                notifications.launch(Manifest.permission.POST_NOTIFICATIONS)
                return
            }
        }
        if (!preferences.getBoolean("battery-exemption-requested", false)) {
            preferences.edit().putBoolean("battery-exemption-requested", true).apply()
            val power = activity.getSystemService(PowerManager::class.java)
            if (!power.isIgnoringBatteryOptimizations(activity.packageName)) {
                pending = true
                try {
                    battery.launch(Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS,
                        Uri.parse("package:${activity.packageName}")))
                } catch (_: ActivityNotFoundException) {
                    pending = false
                } catch (_: SecurityException) {
                    pending = false
                }
            }
        }
    }

    private fun next() {
        pending = false
        activity.lifecycleScope.launch { activity.lifecycle.withResumed { check() } }
    }
}
