package persona.platform.phonetools.control

import android.Manifest
import android.content.Context
import android.content.pm.PackageManager
import android.provider.Settings

/** The system settings safe pause reads and writes; [canWrite] is WRITE_SECURE_SETTINGS. */
interface SafePauseSystemSettings {
    fun canWrite(): Boolean
    fun secureString(key: String): String?
    fun secureInt(key: String): Int
    fun globalInt(key: String): Int
    fun putSecureString(key: String, value: String): Boolean
    fun putSecureInt(key: String, value: Int): Boolean
    fun putGlobalInt(key: String, value: Int): Boolean

    companion object {
        fun of(context: Context): SafePauseSystemSettings = AndroidSafePauseSystemSettings(context.applicationContext)
    }
}

private class AndroidSafePauseSystemSettings(private val app: Context) : SafePauseSystemSettings {
    private val resolver get() = app.contentResolver
    override fun canWrite() = app.checkSelfPermission(Manifest.permission.WRITE_SECURE_SETTINGS) == PackageManager.PERMISSION_GRANTED
    override fun secureString(key: String): String? = Settings.Secure.getString(resolver, key)
    override fun secureInt(key: String) = Settings.Secure.getInt(resolver, key, 0)
    override fun globalInt(key: String) = Settings.Global.getInt(resolver, key, 0)
    override fun putSecureString(key: String, value: String) = Settings.Secure.putString(resolver, key, value)
    override fun putSecureInt(key: String, value: Int) = Settings.Secure.putInt(resolver, key, value)
    override fun putGlobalInt(key: String, value: Int) = Settings.Global.putInt(resolver, key, value)
}

/**
 * The values of every switch before a pause, kept in app-private storage until the restore. Only switches that were
 * on here are turned back on; one that was off stays off.
 */
data class SafePauseSnapshot(
    val accessibilityServices: String,
    val accessibilityEnabled: Int,
    val adbWifiEnabled: Int,
    val adbEnabled: Int,
    val developmentSettingsEnabled: Int,
    /** The TCP port adbd listened on for a computer (`adb tcpip 5555`), 0 when it did not. */
    val tcpAdbPort: Int,
    /** The switches this pause turned off. */
    val paused: Set<SafePauseSwitch>,
)

/** Turns the selected switches off after recording them, and puts them back from that record. */
class SafePauseSwitches(
    private val settings: SafePauseSystemSettings,
    /** Persona's own accessibility services (flattened component names), always turned off by a pause. */
    private val ownServices: () -> Set<String>,
) {
    fun canWrite(): Boolean = runCatching { settings.canWrite() }.getOrDefault(false)

    /** Which switches are on right now. */
    fun switchesOn(): Set<SafePauseSwitch> = buildSet {
        if (services(read { settings.secureString(ENABLED_ACCESSIBILITY_SERVICES) }.orEmpty()).isNotEmpty() &&
            read { settings.secureInt(ACCESSIBILITY_ENABLED) } == 1
        ) {
            add(SafePauseSwitch.Accessibility)
        }
        if (read { settings.globalInt(ADB_WIFI_ENABLED) } == 1) add(SafePauseSwitch.WirelessDebugging)
        if (read { settings.globalInt(ADB_ENABLED) } == 1) add(SafePauseSwitch.UsbDebugging)
        if (read { settings.globalInt(DEVELOPMENT_SETTINGS_ENABLED) } == 1) add(SafePauseSwitch.DeveloperOptions)
    }

    fun snapshot(tcpAdbPort: Int): SafePauseSnapshot = SafePauseSnapshot(
        accessibilityServices = read { settings.secureString(ENABLED_ACCESSIBILITY_SERVICES) }.orEmpty(),
        accessibilityEnabled = read { settings.secureInt(ACCESSIBILITY_ENABLED) } ?: 0,
        adbWifiEnabled = read { settings.globalInt(ADB_WIFI_ENABLED) } ?: 0,
        adbEnabled = read { settings.globalInt(ADB_ENABLED) } ?: 0,
        developmentSettingsEnabled = read { settings.globalInt(DEVELOPMENT_SETTINGS_ENABLED) } ?: 0,
        tcpAdbPort = tcpAdbPort,
        paused = emptySet(),
    )

    /**
     * Turns off the [selected] switches that are on in [before], in the order that keeps the phone consistent
     * (accessibility, wireless debugging, USB debugging, then developer options), and Persona's own accessibility
     * services in any case. Returns [before] with the switches that are now off, read back.
     */
    fun pause(before: SafePauseSnapshot, selected: Set<SafePauseSwitch>): SafePauseSnapshot {
        val off = mutableSetOf<SafePauseSwitch>()
        val enabled = services(before.accessibilityServices)
        val own = ownServices()
        val keep = if (SafePauseSwitch.Accessibility in selected) emptyList() else enabled.filter { it !in own }
        if (keep.size != enabled.size) {
            write { settings.putSecureString(ENABLED_ACCESSIBILITY_SERVICES, keep.joinToString(SEPARATOR)) }
            if (keep.isEmpty()) write { settings.putSecureInt(ACCESSIBILITY_ENABLED, 0) }
            if (SafePauseSwitch.Accessibility in selected &&
                services(read { settings.secureString(ENABLED_ACCESSIBILITY_SERVICES) }.orEmpty()).isEmpty()
            ) {
                off += SafePauseSwitch.Accessibility
            }
        }
        turnOff(selected, before.adbWifiEnabled, SafePauseSwitch.WirelessDebugging, ADB_WIFI_ENABLED, off)
        turnOff(selected, before.adbEnabled, SafePauseSwitch.UsbDebugging, ADB_ENABLED, off)
        turnOff(selected, before.developmentSettingsEnabled, SafePauseSwitch.DeveloperOptions, DEVELOPMENT_SETTINGS_ENABLED, off)
        return before.copy(paused = off)
    }

    /**
     * Turns back on what [snapshot] turned off, in reverse order (developer options first, accessibility last), and
     * nothing else. Accessibility services enabled during the pause are kept. Returns the switches now on again.
     */
    fun restore(snapshot: SafePauseSnapshot): Set<SafePauseSwitch> {
        val restored = mutableSetOf<SafePauseSwitch>()
        turnOn(snapshot, SafePauseSwitch.DeveloperOptions, snapshot.developmentSettingsEnabled, DEVELOPMENT_SETTINGS_ENABLED, restored)
        turnOn(snapshot, SafePauseSwitch.UsbDebugging, snapshot.adbEnabled, ADB_ENABLED, restored)
        turnOn(snapshot, SafePauseSwitch.WirelessDebugging, snapshot.adbWifiEnabled, ADB_WIFI_ENABLED, restored)
        val before = services(snapshot.accessibilityServices)
        val now = services(read { settings.secureString(ENABLED_ACCESSIBILITY_SERVICES) }.orEmpty())
        val merged = (before + now).distinct()
        if (before.isNotEmpty() && merged != now) {
            write { settings.putSecureString(ENABLED_ACCESSIBILITY_SERVICES, merged.joinToString(SEPARATOR)) }
            if (snapshot.accessibilityEnabled == 1) write { settings.putSecureInt(ACCESSIBILITY_ENABLED, 1) }
            if (SafePauseSwitch.Accessibility in snapshot.paused) restored += SafePauseSwitch.Accessibility
        }
        return restored
    }

    /**
     * For a pause that recorded nothing but turning wireless debugging off: turns it back on,
     * only while developer options are on. Returns whether it reads back on.
     */
    fun restoreWirelessAdb(): Boolean {
        if (read { settings.globalInt(DEVELOPMENT_SETTINGS_ENABLED) } != 1) return false
        if (read { settings.globalInt(ADB_WIFI_ENABLED) } != 1) write { settings.putGlobalInt(ADB_WIFI_ENABLED, 1) }
        return read { settings.globalInt(ADB_WIFI_ENABLED) } == 1
    }

    private fun turnOff(selected: Set<SafePauseSwitch>, before: Int, switch: SafePauseSwitch, key: String, off: MutableSet<SafePauseSwitch>) {
        if (switch !in selected || before != 1) return
        write { settings.putGlobalInt(key, 0) }
        if (read { settings.globalInt(key) } == 0) off += switch
    }

    private fun turnOn(snapshot: SafePauseSnapshot, switch: SafePauseSwitch, before: Int, key: String, restored: MutableSet<SafePauseSwitch>) {
        if (switch !in snapshot.paused || before != 1) return
        if (read { settings.globalInt(key) } != 1) write { settings.putGlobalInt(key, 1) }
        if (read { settings.globalInt(key) } == 1) restored += switch
    }

    private inline fun <T> read(block: () -> T): T? = runCatching(block).getOrNull()

    private inline fun write(block: () -> Boolean) {
        val _ = runCatching(block)
    }

    companion object {
        const val ENABLED_ACCESSIBILITY_SERVICES = "enabled_accessibility_services"
        const val ACCESSIBILITY_ENABLED = "accessibility_enabled"
        const val ADB_WIFI_ENABLED = "adb_wifi_enabled"
        const val ADB_ENABLED = "adb_enabled"
        const val DEVELOPMENT_SETTINGS_ENABLED = "development_settings_enabled"
        private const val SEPARATOR = ":"

        fun services(raw: String): List<String> = raw.split(SEPARATOR).map { it.trim() }.filter { it.isNotEmpty() }
    }
}
