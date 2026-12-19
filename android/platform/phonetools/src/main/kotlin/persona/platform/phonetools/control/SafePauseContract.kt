package persona.platform.phonetools.control

import kotlinx.coroutines.flow.StateFlow

/** Result of attempting to turn off system wireless debugging (`adb_wifi_enabled = 0`) during safe pause. */
enum class WirelessAdbPauseOutcome {
    /** Not attempted (not paused, or wireless debugging shutdown is excluded). */
    NotAttempted,
    /** Wireless debugging was already off (`adb_wifi_enabled == 0`). */
    AlreadyOff,
    /** Turned off directly via Settings.Global with WRITE_SECURE_SETTINGS. */
    DisabledViaSecureSettings,
    /** Could not turn off automatically; user should disable manually in Developer Options. */
    ManualRequired,
}

/** A system switch that banking apps check and that safe pause can turn off (and later restore). */
enum class SafePauseSwitch {
    /** Every enabled accessibility service, third-party ones included (`enabled_accessibility_services`). */
    Accessibility,
    /** Wireless debugging (`adb_wifi_enabled`). */
    WirelessDebugging,
    /** USB debugging (`adb_enabled`); turning it off also stops ADB over TCP. */
    UsbDebugging,
    /** Developer options (`development_settings_enabled`). */
    DeveloperOptions,
}

/** What one tap on the Safe Pause widget does. */
enum class SafePauseTapAction {
    Pause,
    Restore,
}

/** What happened to a computer's ADB-over-TCP connection (for example `adb connect <phone>:5555`) on restore. */
enum class TcpAdbRestoreOutcome {
    /** It was not on before the pause. */
    NotNeeded,
    /** The phone listens on the same TCP port again; the computer can reconnect. */
    Restored,
    /** The phone no longer listens on TCP; the computer has to run `adb tcpip <port>` over USB again. */
    ManualRequired,
}

/** Snapshot of Persona's banking/privacy safe-pause state, its switches and its two accessibility services. */
data class SafePauseStatus(
    val paused: Boolean = false,
    val pausedAtMillis: Long = 0L,
    val phoneControlAccessibilityEnabled: Boolean = false,
    val capsuleKeeperAccessibilityEnabled: Boolean = false,
    val wirelessAdbOutcome: WirelessAdbPauseOutcome = WirelessAdbPauseOutcome.NotAttempted,
    /** The switches a pause turns off; all four by default. */
    val pauseSwitches: Set<SafePauseSwitch> = SafePauseSwitch.entries.toSet(),
    /** The switches that are on right now. */
    val switchesOn: Set<SafePauseSwitch> = emptySet(),
    /** The switches the current pause turned off and a restore turns back on. */
    val switchesPaused: Set<SafePauseSwitch> = emptySet(),
    /** Selected switches the current pause could not turn off: they are still on, and the user is told how to handle them. */
    val switchesLeftOn: Set<SafePauseSwitch> = emptySet(),
    /** Persona may write system settings (WRITE_SECURE_SETTINGS), so it can pause and restore every switch itself. */
    val canWriteSecureSettings: Boolean = false,
    /** The last restore's outcome for a computer's ADB-over-TCP connection. */
    val tcpAdbRestore: TcpAdbRestoreOutcome = TcpAdbRestoreOutcome.NotNeeded,
    /** The TCP port the last restore was about (for example 5555 for `adb tcpip 5555`), 0 when none. */
    val tcpAdbPort: Int = 0,
    /** The current pause recorded every switch first, so a restore puts them back by itself. */
    val pauseRecorded: Boolean = false,
) {
    val anyAccessibilityEnabled: Boolean
        get() = phoneControlAccessibilityEnabled || capsuleKeeperAccessibilityEnabled

    val wirelessAdbDisabledByPause: Boolean
        get() = wirelessAdbOutcome == WirelessAdbPauseOutcome.DisabledViaSecureSettings

    /**
     * Restoring opens the system accessibility settings: Persona cannot write system settings, or the pause began
     * without a recorded snapshot.
     */
    val restoreOpensSettings: Boolean
        get() = paused && (!canWriteSecureSettings || !pauseRecorded)

    /** Paused: a tap restores. Anything else (Persona's accessibility on or already off): a tap pauses. */
    val tapAction: SafePauseTapAction
        get() = if (paused) SafePauseTapAction.Restore else SafePauseTapAction.Pause
}

/**
 * One-tap banking/privacy safe pause and restore, surfaced strictly as a home-screen widget.
 *
 * With WRITE_SECURE_SETTINGS (granted once from a computer via `adb shell pm grant`), a pause first records the
 * current value of every selected switch in app-private storage, then turns off every enabled accessibility service
 * (third-party ones included), wireless debugging, USB debugging and developer options, and hides Persona's overlays;
 * a restore puts back exactly what was on before, never turning on a switch that was off, and verifies whether ADB
 * over TCP came back. Without the permission it falls back to Persona's own services (`disableSelf()`), reports any
 * switches still on, and opens system accessibility settings on restore.
 */
interface SafePauseController {
    val status: StateFlow<SafePauseStatus>
    fun refresh(): SafePauseStatus
    fun pause(): SafePauseStatus
    /** Restores the switches from the pause snapshot; opens system settings only when Persona cannot write them. */
    fun restore(): SafePauseStatus
    /** Runs [SafePauseStatus.tapAction]: what a tap on the Safe Pause widget does. */
    fun tap(): SafePauseStatus = if (refresh().tapAction == SafePauseTapAction.Restore) restore() else pause()
    fun clearPauseState(): SafePauseStatus
}
