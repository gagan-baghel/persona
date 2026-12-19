package persona.platform.phonetools.control

import android.Manifest
import android.content.Context
import android.content.pm.PackageManager
import android.provider.Settings
import androidx.core.content.ContextCompat

/**
 * Compliant one-way wireless debugging disabler for Banking Safe Pause.
 *
 * Strictly disable-only (never re-enables wireless debugging):
 * 1. Read `Settings.Global.adb_wifi_enabled`; if already 0, return [WirelessAdbPauseOutcome.AlreadyOff].
 * 2. If `WRITE_SECURE_SETTINGS` is granted, write `adb_wifi_enabled = 0` and verify readback.
 * 3. Otherwise degrade safely to [WirelessAdbPauseOutcome.ManualRequired].
 */
class WirelessAdbDisabler internal constructor(
    private val readAdbWifiEnabled: () -> Int,
    private val hasWriteSecureSettings: () -> Boolean,
    private val writeAdbWifiDisabled: () -> Boolean,
) {
    fun disableIfEnabled(): WirelessAdbPauseOutcome {
        if (safeReadAdbWifiEnabled() == 0) {
            return WirelessAdbPauseOutcome.AlreadyOff
        }

        if (runCatching { hasWriteSecureSettings() }.getOrDefault(false)) {
            val wrote = runCatching { writeAdbWifiDisabled() }.getOrDefault(false)
            if (wrote && safeReadAdbWifiEnabled() == 0) {
                return WirelessAdbPauseOutcome.DisabledViaSecureSettings
            }
        }

        return WirelessAdbPauseOutcome.ManualRequired
    }

    private fun safeReadAdbWifiEnabled(): Int =
        runCatching { readAdbWifiEnabled() }.getOrDefault(0)

    companion object {
        fun create(context: Context): WirelessAdbDisabler {
            val app = context.applicationContext
            return WirelessAdbDisabler(
                readAdbWifiEnabled = {
                    Settings.Global.getInt(app.contentResolver, SafePauseSwitches.ADB_WIFI_ENABLED, 0)
                },
                hasWriteSecureSettings = {
                    ContextCompat.checkSelfPermission(app, Manifest.permission.WRITE_SECURE_SETTINGS) ==
                        PackageManager.PERMISSION_GRANTED
                },
                writeAdbWifiDisabled = {
                    Settings.Global.putInt(app.contentResolver, SafePauseSwitches.ADB_WIFI_ENABLED, 0)
                },
            )
        }
    }
}
