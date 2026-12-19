package persona.platform.phonetools.control

import android.accessibilityservice.AccessibilityServiceInfo
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.provider.Settings
import android.view.accessibility.AccessibilityManager
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import java.util.concurrent.CopyOnWriteArrayList

/**
 * Process-wide persistent store for Banking Safe Pause.
 *
 * Persists `paused`, `paused_at_ms`, the selected switches (`pause_switches`), the pre-pause [SafePauseSnapshot],
 * switches left on, the last restore's ADB-over-TCP outcome and the last `wireless_adb_outcome` in app-private
 * SharedPreferences so cold starts, package-update broadcasts, home-screen widgets, and background services stay
 * consistent while strictly suppressing accessibility auto-recovery and overlays during safe pause.
 */
object PrivacySafePauseStore {
    private const val PREFS_NAME = "privacy-safe-pause"
    private const val KEY_PAUSED = "paused"
    private const val KEY_PAUSED_AT_MS = "paused_at_ms"
    private const val KEY_WIRELESS_ADB_OUTCOME = "wireless_adb_outcome"
    private const val KEY_PAUSE_SWITCHES = "pause_switches"
    private const val KEY_SNAPSHOT = "snapshot_taken"
    private const val KEY_SNAPSHOT_A11Y_SERVICES = "snapshot_a11y_services"
    private const val KEY_SNAPSHOT_A11Y_ENABLED = "snapshot_a11y_enabled"
    private const val KEY_SNAPSHOT_ADB_WIFI = "snapshot_adb_wifi_enabled"
    private const val KEY_SNAPSHOT_ADB = "snapshot_adb_enabled"
    private const val KEY_SNAPSHOT_DEV = "snapshot_development_settings_enabled"
    private const val KEY_SNAPSHOT_TCP_PORT = "snapshot_tcp_adb_port"
    private const val KEY_SNAPSHOT_PAUSED = "snapshot_paused_switches"
    private const val KEY_LEFT_ON = "pause_left_on"
    private const val KEY_TCP_ADB_RESTORE = "tcp_adb_restore"
    private const val KEY_TCP_ADB_PORT = "tcp_adb_port"

    private val _paused = MutableStateFlow(false)
    val paused: StateFlow<Boolean> = _paused.asStateFlow()

    private val _pausedAtMillis = MutableStateFlow(0L)
    val pausedAtMillis: StateFlow<Long> = _pausedAtMillis.asStateFlow()

    private val _wirelessAdbOutcome = MutableStateFlow(WirelessAdbPauseOutcome.NotAttempted)
    val wirelessAdbOutcome: StateFlow<WirelessAdbPauseOutcome> = _wirelessAdbOutcome.asStateFlow()

    private val listeners = CopyOnWriteArrayList<() -> Unit>()

    private fun prefs(context: Context) =
        context.applicationContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)

    fun initialize(context: Context) {
        val p = prefs(context)
        _paused.value = p.getBoolean(KEY_PAUSED, false)
        _pausedAtMillis.value = p.getLong(KEY_PAUSED_AT_MS, 0L)
        _wirelessAdbOutcome.value = parseOutcome(p.getString(KEY_WIRELESS_ADB_OUTCOME, null))
    }

    fun isPaused(context: Context): Boolean {
        val value = prefs(context).getBoolean(KEY_PAUSED, false)
        if (_paused.value != value) {
            _paused.value = value
        }
        return value
    }

    fun pausedAtMillis(context: Context): Long {
        val value = prefs(context).getLong(KEY_PAUSED_AT_MS, 0L)
        if (_pausedAtMillis.value != value) {
            _pausedAtMillis.value = value
        }
        return value
    }

    /** The switches a pause turns off; all four by default. */
    fun pauseSwitches(context: Context): Set<SafePauseSwitch> {
        val stored = prefs(context).getStringSet(KEY_PAUSE_SWITCHES, null)
            ?: return SafePauseSwitch.entries.toSet()
        return stored.mapNotNull { name -> SafePauseSwitch.entries.firstOrNull { it.name == name } }.toSet()
    }

    fun setPauseSwitch(context: Context, switch: SafePauseSwitch, enabled: Boolean) {
        val next = pauseSwitches(context).let { if (enabled) it + switch else it - switch }
        prefs(context).edit()
            .putStringSet(KEY_PAUSE_SWITCHES, next.map { it.name }.toSet())
            .apply()
        notifyListeners()
    }

    /** The values recorded before the current pause, or null when there is none to restore. */
    fun snapshot(context: Context): SafePauseSnapshot? {
        val p = prefs(context)
        if (!p.getBoolean(KEY_SNAPSHOT, false)) return null
        return SafePauseSnapshot(
            accessibilityServices = p.getString(KEY_SNAPSHOT_A11Y_SERVICES, "").orEmpty(),
            accessibilityEnabled = p.getInt(KEY_SNAPSHOT_A11Y_ENABLED, 0),
            adbWifiEnabled = p.getInt(KEY_SNAPSHOT_ADB_WIFI, 0),
            adbEnabled = p.getInt(KEY_SNAPSHOT_ADB, 0),
            developmentSettingsEnabled = p.getInt(KEY_SNAPSHOT_DEV, 0),
            tcpAdbPort = p.getInt(KEY_SNAPSHOT_TCP_PORT, 0),
            paused = p.getStringSet(KEY_SNAPSHOT_PAUSED, emptySet()).orEmpty()
                .mapNotNull { name -> SafePauseSwitch.entries.firstOrNull { it.name == name } }.toSet(),
        )
    }

    /** Written synchronously: the record must survive the process dying right after the switches go off. */
    fun saveSnapshot(context: Context, snapshot: SafePauseSnapshot) {
        val _ = prefs(context).edit()
            .putBoolean(KEY_SNAPSHOT, true)
            .putString(KEY_SNAPSHOT_A11Y_SERVICES, snapshot.accessibilityServices)
            .putInt(KEY_SNAPSHOT_A11Y_ENABLED, snapshot.accessibilityEnabled)
            .putInt(KEY_SNAPSHOT_ADB_WIFI, snapshot.adbWifiEnabled)
            .putInt(KEY_SNAPSHOT_ADB, snapshot.adbEnabled)
            .putInt(KEY_SNAPSHOT_DEV, snapshot.developmentSettingsEnabled)
            .putInt(KEY_SNAPSHOT_TCP_PORT, snapshot.tcpAdbPort)
            .putStringSet(KEY_SNAPSHOT_PAUSED, snapshot.paused.map { it.name }.toSet())
            .commit()
        notifyListeners()
    }

    fun clearSnapshot(context: Context) {
        val editor = prefs(context).edit()
        listOf(
            KEY_SNAPSHOT, KEY_SNAPSHOT_A11Y_SERVICES, KEY_SNAPSHOT_A11Y_ENABLED, KEY_SNAPSHOT_ADB_WIFI, KEY_SNAPSHOT_ADB,
            KEY_SNAPSHOT_DEV, KEY_SNAPSHOT_TCP_PORT, KEY_SNAPSHOT_PAUSED,
        ).forEach { editor.remove(it) }
        val _ = editor.commit()
    }

    /** Selected switches the current pause could not turn off. */
    fun switchesLeftOn(context: Context): Set<SafePauseSwitch> =
        prefs(context).getStringSet(KEY_LEFT_ON, emptySet()).orEmpty()
            .mapNotNull { name -> SafePauseSwitch.entries.firstOrNull { it.name == name } }.toSet()

    fun setSwitchesLeftOn(context: Context, switches: Set<SafePauseSwitch>) {
        prefs(context).edit().putStringSet(KEY_LEFT_ON, switches.map { it.name }.toSet()).apply()
        notifyListeners()
    }

    fun tcpAdbRestore(context: Context): Pair<TcpAdbRestoreOutcome, Int> {
        val p = prefs(context)
        val outcome = p.getString(KEY_TCP_ADB_RESTORE, null)
            ?.let { name -> TcpAdbRestoreOutcome.entries.firstOrNull { it.name == name } }
            ?: TcpAdbRestoreOutcome.NotNeeded
        return outcome to p.getInt(KEY_TCP_ADB_PORT, 0)
    }

    fun setTcpAdbRestore(context: Context, outcome: TcpAdbRestoreOutcome, port: Int) {
        prefs(context).edit()
            .putString(KEY_TCP_ADB_RESTORE, outcome.name)
            .putInt(KEY_TCP_ADB_PORT, port)
            .apply()
        notifyListeners()
    }

    fun wirelessAdbOutcome(context: Context): WirelessAdbPauseOutcome {
        val value = parseOutcome(prefs(context).getString(KEY_WIRELESS_ADB_OUTCOME, null))
        if (_wirelessAdbOutcome.value != value) {
            _wirelessAdbOutcome.value = value
        }
        return value
    }

    fun setWirelessAdbOutcome(context: Context, outcome: WirelessAdbPauseOutcome) {
        prefs(context).edit()
            .putString(KEY_WIRELESS_ADB_OUTCOME, outcome.name)
            .apply()
        _wirelessAdbOutcome.value = outcome
        notifyListeners()
    }

    fun setPaused(
        context: Context,
        paused: Boolean,
        nowMillis: Long = System.currentTimeMillis(),
    ) {
        val timestamp = if (paused) nowMillis else 0L
        val editor = prefs(context).edit()
            .putBoolean(KEY_PAUSED, paused)
            .putLong(KEY_PAUSED_AT_MS, timestamp)
        if (!paused) {
            editor.putString(KEY_WIRELESS_ADB_OUTCOME, WirelessAdbPauseOutcome.NotAttempted.name)
            editor.remove(KEY_LEFT_ON)
        }
        editor.apply()
        _paused.value = paused
        _pausedAtMillis.value = timestamp
        if (!paused) {
            _wirelessAdbOutcome.value = WirelessAdbPauseOutcome.NotAttempted
        }
        notifyListeners()
    }

    /**
     * Called from AccessibilityService.onServiceConnected() when the user manually re-enables any
     * Persona accessibility service in system settings, preventing paused-state drift. A pause that recorded a
     * snapshot stays paused: the other switches it turned off are still off and one tap restores them.
     */
    fun onAccessibilityServiceConnected(context: Context) {
        if (isPaused(context) && snapshot(context) == null) {
            setPaused(context, paused = false, nowMillis = 0L)
        } else {
            notifyListeners()
        }
    }

    /**
     * Called from AccessibilityService.onUnbind()/onDestroy() so placed Safe Pause widgets
     * immediately reflect manual accessibility toggles in system settings.
     */
    fun onAccessibilityServiceDisconnected() {
        notifyListeners()
    }

    fun registerListener(listener: () -> Unit) {
        if (!listeners.contains(listener)) {
            listeners.add(listener)
        }
    }

    fun unregisterListener(listener: () -> Unit) {
        listeners.remove(listener)
    }

    fun accessibilitySettingsIntent(): Intent =
        Intent(Settings.ACTION_ACCESSIBILITY_SETTINGS).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)

    fun developerOptionsIntent(): Intent =
        Intent(Settings.ACTION_APPLICATION_DEVELOPMENT_SETTINGS).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)

    /**
     * Checks live AccessibilityManager enabled services and Settings.Secure.ENABLED_ACCESSIBILITY_SERVICES
     * (plus an optional live-bound flag) to determine whether [component] is currently enabled.
     */
    fun isAccessibilityServiceEnabled(
        context: Context,
        component: ComponentName,
        liveBound: Boolean = false,
    ): Boolean {
        if (liveBound) return true
        val am = runCatching {
            context.getSystemService(Context.ACCESSIBILITY_SERVICE) as? AccessibilityManager
        }.getOrNull()
        val enabledByManager = runCatching {
            am?.getEnabledAccessibilityServiceList(AccessibilityServiceInfo.FEEDBACK_ALL_MASK)
                ?.any { info ->
                    val byId = info.id?.let { ComponentName.unflattenFromString(it) } == component
                    val si = info.resolveInfo?.serviceInfo
                    val byResolve = si != null &&
                        si.packageName == component.packageName &&
                        si.name == component.className
                    byId || byResolve
                } == true
        }.getOrDefault(false)
        if (enabledByManager) return true

        val enabledSetting = runCatching {
            Settings.Secure.getString(
                context.contentResolver,
                Settings.Secure.ENABLED_ACCESSIBILITY_SERVICES,
            ).orEmpty()
        }.getOrDefault("")
        return enabledSetting.split(':').any { entry ->
            entry.isNotBlank() && ComponentName.unflattenFromString(entry) == component
        }
    }

    private fun parseOutcome(raw: String?): WirelessAdbPauseOutcome =
        raw?.let { name -> WirelessAdbPauseOutcome.entries.firstOrNull { it.name == name } }
            ?: WirelessAdbPauseOutcome.NotAttempted

    private fun notifyListeners() {
        for (listener in listeners) {
            val _ = runCatching { listener() }
        }
    }

    fun resetForTest(context: Context? = null) {
        context?.let {
            prefs(it).edit().clear().apply()
        }
        _paused.value = false
        _pausedAtMillis.value = 0L
        _wirelessAdbOutcome.value = WirelessAdbPauseOutcome.NotAttempted
        listeners.clear()
    }
}
