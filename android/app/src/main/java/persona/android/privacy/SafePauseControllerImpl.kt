package persona.android.privacy

import android.app.Application
import android.content.ComponentName
import android.content.Context
import android.util.Log
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import persona.android.capsule.CapsuleKeeper
import persona.android.capsule.CapsuleKeeperReminder
import persona.android.capsule.CapsuleKeeperService
import persona.android.capsule.CapsuleRuntime
import persona.platform.phonetools.control.PhoneControlAccessibilityService
import persona.platform.phonetools.control.PhoneControlGateState
import persona.platform.phonetools.control.PrivacySafePauseStore
import persona.platform.phonetools.control.SafePauseController
import persona.platform.phonetools.control.SafePauseSnapshot
import persona.platform.phonetools.control.SafePauseStatus
import persona.platform.phonetools.control.SafePauseSwitch
import persona.platform.phonetools.control.SafePauseSwitches
import persona.platform.phonetools.control.SafePauseSystemSettings
import persona.platform.phonetools.control.TcpAdbRestoreOutcome
import persona.platform.phonetools.control.TcpAdbRestorer
import persona.platform.phonetools.control.WirelessAdbDisabler
import persona.platform.phonetools.control.WirelessAdbPauseOutcome
import persona.platform.shortcuts.SafePauseWidget
import javax.inject.Inject
import javax.inject.Singleton

/** What one pause did: the switches it turned off, the selected ones still on, and whether Persona could write them. */
internal data class SafePauseReport(
    val turnedOff: Set<SafePauseSwitch>,
    val leftOn: Set<SafePauseSwitch>,
    val canWriteSecureSettings: Boolean,
)

/**
 * Banking Safe Pause: one tap on the home-screen widget turns off every switch banking apps check,
 * and one tap puts them back.
 *
 * With WRITE_SECURE_SETTINGS (granted once from a computer via `adb shell pm grant`):
 * 1. [pause] marks the pause (so CapsuleKeeper auto-recovery and overlays stay suppressed across restarts), hides
 *    Persona's overlays, records every selected switch in a [SafePauseSnapshot] (committed before anything changes),
 *    then turns off every accessibility service, third-party ones included, wireless debugging, USB debugging and
 *    developer options, and reads them back.
 * 2. [restore] turns back on exactly the switches that were on in the snapshot (never one that was off), then checks
 *    whether ADB over TCP came back for any computer that used it, and notifies when manual `adb tcpip` is needed.
 *
 * Without the permission, a pause turns off Persona's own services with `disableSelf()` and checks wireless debugging
 * through [WirelessAdbDisabler], reports remaining switches in the ongoing notification, and opens the system's
 * accessibility settings on restore. All system writes run one at a time, off the main thread, in tap order.
 */
@Singleton
class SafePauseControllerImpl internal constructor(
    private val context: Context,
    private val disablePhoneControl: () -> Boolean,
    private val disableCapsuleKeeper: () -> Boolean,
    private val hideCapsule: () -> Unit,
    private val hideTaskOverlay: () -> Unit,
    private val clearKeeperReminder: (Context) -> Unit,
    private val refreshWidget: (Context) -> Unit = { SafePauseWidget.refreshAsync(it) },
    private val openAccessibilitySettings: (Context) -> Unit,
    private val checkPhoneControlEnabled: (Context) -> Boolean,
    private val checkCapsuleKeeperEnabled: (Context) -> Boolean,
    private val disableWirelessAdb: suspend () -> WirelessAdbPauseOutcome = {
        WirelessAdbDisabler.create(context).disableIfEnabled()
    },
    private val switches: SafePauseSwitches = SafePauseSwitches(SafePauseSystemSettings.of(context)) { ownServices(context) },
    private val listeningTcpPort: () -> Int = { TcpAdbRestorer.listeningPort() },
    private val restoreTcpAdb: suspend (Int) -> TcpAdbRestoreOutcome = { TcpAdbRestorer.create().restore(it) },
    private val notifyTcpAdb: (Context, TcpAdbRestoreOutcome, Int) -> Unit = SafePauseNotice::show,
    private val notifyPause: (Context, SafePauseReport?) -> Unit = SafePauseNotice::showPause,
    private val ioDispatcher: CoroutineDispatcher = Dispatchers.IO,
    private val clock: () -> Long,
) : SafePauseController {

    @Inject
    constructor(
        application: Application,
        capsuleRuntime: CapsuleRuntime,
    ) : this(
        context = application,
        disablePhoneControl = { PhoneControlAccessibilityService.requestDisableSelf() },
        disableCapsuleKeeper = { CapsuleKeeper.requestDisableSelf() },
        hideCapsule = { capsuleRuntime.hideForSafePause() },
        hideTaskOverlay = { PhoneControlGateState.hideActiveOverlay() },
        clearKeeperReminder = { CapsuleKeeperReminder.clear(it) },
        refreshWidget = { SafePauseWidget.refreshAsync(it) },
        openAccessibilitySettings = { ctx ->
            val _ = runCatching { ctx.startActivity(PrivacySafePauseStore.accessibilitySettingsIntent()) }
        },
        checkPhoneControlEnabled = { PhoneControlAccessibilityService.isEnabled(it) },
        checkCapsuleKeeperEnabled = { CapsuleKeeper.enabled(it) },
        disableWirelessAdb = { WirelessAdbDisabler.create(application).disableIfEnabled() },
        ioDispatcher = Dispatchers.IO,
        clock = { System.currentTimeMillis() },
    )

    private val backgroundScope = CoroutineScope(SupervisorJob() + ioDispatcher)
    /** Pauses and restores change system settings in tap order, never two at once. */
    private val operations = Mutex()
    @Volatile
    private var tcpAdbJob: Job? = null
    @Volatile
    private var scheduledRestoreJob: Job? = null

    private val _status = MutableStateFlow(readStatus())
    override val status: StateFlow<SafePauseStatus> = _status.asStateFlow()

    private val storeListener: () -> Unit = {
        _status.value = readStatus()
        refreshWidget(context)
    }

    init {
        PrivacySafePauseStore.initialize(context)
        _status.value = readStatus()
        PrivacySafePauseStore.registerListener(storeListener)
    }

    override fun refresh(): SafePauseStatus {
        val previous = _status.value
        val current = readStatus()
        _status.value = current
        if (current != previous) {
            refreshWidget(context)
        }
        return current
    }

    override fun pause(): SafePauseStatus {
        tcpAdbJob?.cancel()
        val alreadyRecorded = PrivacySafePauseStore.isPaused(context) && PrivacySafePauseStore.snapshot(context) != null
        val now = if (alreadyRecorded) PrivacySafePauseStore.pausedAtMillis(context) else clock()
        val selected = PrivacySafePauseStore.pauseSwitches(context)
        if (!alreadyRecorded) {
            PrivacySafePauseStore.setWirelessAdbOutcome(context, WirelessAdbPauseOutcome.NotAttempted)
            PrivacySafePauseStore.setTcpAdbRestore(context, TcpAdbRestoreOutcome.NotNeeded, 0)
            PrivacySafePauseStore.setSwitchesLeftOn(context, emptySet())
        }
        PrivacySafePauseStore.setPaused(context, paused = true, nowMillis = now)
        val _ = runCatching { hideCapsule() }
        val _ = runCatching { hideTaskOverlay() }
        val _ = runCatching { clearKeeperReminder(context) }
        val canWriteNow = switches.canWrite()
        val onBefore = runCatching { switches.switchesOn() }.getOrDefault(emptySet())
        if (!canWriteNow) {
            // Without WRITE_SECURE_SETTINGS these are the only ways to turn Persona's own services off.
            val _ = runCatching { disablePhoneControl() }
            val _ = runCatching { disableCapsuleKeeper() }
        }
        val pausedNow = readStatus().copy(paused = true, pausedAtMillis = now)
        _status.value = pausedNow
        refreshWidget(context)

        backgroundScope.launch {
            operations.withLock {
                if (!PrivacySafePauseStore.isPaused(context)) return@withLock
                val canWrite = switches.canWrite()
                val turnedOffWithPermission = if (canWrite) pauseSwitches(selected, alreadyRecorded) else null
                if (!canWrite && SafePauseSwitch.WirelessDebugging in selected) pauseWirelessAdbWithoutPermission()
                if (!PrivacySafePauseStore.isPaused(context)) return@withLock
                // Never a silent failure: whatever a tap could not turn off is reported, with what to do about it.
                val leftOn = selected intersect runCatching { switches.switchesOn() }.getOrDefault(emptySet())
                val turnedOff = turnedOffWithPermission ?: ((selected intersect onBefore) - leftOn)
                PrivacySafePauseStore.setSwitchesLeftOn(context, leftOn)
                Log.i(TAG, "pause report: turnedOff=$turnedOff leftOn=$leftOn canWrite=$canWrite")
                val _ = runCatching { notifyPause(context, SafePauseReport(turnedOff, leftOn, canWrite)) }
            }
            publish()
        }
        return pausedNow
    }

    /** Returns the switches this pause has turned off, read back. */
    private fun pauseSwitches(selected: Set<SafePauseSwitch>, alreadyRecorded: Boolean): Set<SafePauseSwitch> {
        val recorded = PrivacySafePauseStore.snapshot(context)
        val before = if (alreadyRecorded && recorded != null) {
            recorded
        } else {
            // Committed before any switch changes, with every selected switch as one to restore, so a process death
            // mid-pause still restores what was on.
            switches.snapshot(runCatching { listeningTcpPort() }.getOrDefault(0)).copy(paused = selected)
                .also { PrivacySafePauseStore.saveSnapshot(context, it) }
        }
        val after = switches.pause(before, selected)
        val paused = if (alreadyRecorded) before.paused + after.paused else after.paused
        PrivacySafePauseStore.saveSnapshot(context, before.copy(paused = paused))
        val wirelessOutcome = when {
            SafePauseSwitch.WirelessDebugging !in selected -> WirelessAdbPauseOutcome.NotAttempted
            SafePauseSwitch.WirelessDebugging in paused -> WirelessAdbPauseOutcome.DisabledViaSecureSettings
            before.adbWifiEnabled != 1 -> WirelessAdbPauseOutcome.AlreadyOff
            else -> WirelessAdbPauseOutcome.ManualRequired
        }
        PrivacySafePauseStore.setWirelessAdbOutcome(context, wirelessOutcome)
        Log.i(TAG, "pause: before=${describe(before)} turnedOff=$paused now=${switches.switchesOn()}")
        return paused
    }

    private suspend fun pauseWirelessAdbWithoutPermission() {
        val outcome = runCatching { disableWirelessAdb() }.getOrDefault(WirelessAdbPauseOutcome.ManualRequired)
        // Only persist if still paused (avoid a stale overwrite if the user restored in the meantime).
        if (PrivacySafePauseStore.isPaused(context)) {
            PrivacySafePauseStore.setWirelessAdbOutcome(context, outcome)
        }
    }

    override fun restore(): SafePauseStatus {
        // Cancelling it from its own run is fine: the restore below runs in its own coroutine.
        scheduledRestoreJob?.cancel()
        if (!switches.canWrite()) {
            // Persona cannot turn accessibility back on by itself: the user does it in system settings.
            val current = clearPauseState()
            openAccessibilitySettings(context)
            return current
        }
        backgroundScope.launch {
            var tcpPort = 0
            operations.withLock {
                val snapshot = PrivacySafePauseStore.snapshot(context)
                if (snapshot == null) {
                    // Paused before Persona had the permission: only system settings can turn its services back on.
                    finishPause()
                    openAccessibilitySettings(context)
                    return@withLock
                }
                val restored = switches.restore(snapshot)
                Log.i(TAG, "restore: snapshot=${describe(snapshot)} turnedOn=$restored now=${switches.switchesOn()}")
                finishPause()
                // Only turning USB debugging off ends a computer's ADB over TCP; otherwise it never went away.
                tcpPort = if (SafePauseSwitch.UsbDebugging in snapshot.paused) snapshot.tcpAdbPort else 0
            }
            publish()
            if (tcpPort > 0) {
                PrivacySafePauseStore.setTcpAdbRestore(context, TcpAdbRestoreOutcome.NotNeeded, tcpPort)
                tcpAdbJob = backgroundScope.launch { restoreTcpAdbConnection(tcpPort) }
            }
        }
        return _status.value
    }

    private suspend fun restoreTcpAdbConnection(port: Int) {
        val outcome = runCatching { restoreTcpAdb(port) }.getOrDefault(TcpAdbRestoreOutcome.ManualRequired)
        if (PrivacySafePauseStore.isPaused(context)) return
        PrivacySafePauseStore.setTcpAdbRestore(context, outcome, port)
        Log.i(TAG, "restore: adb over TCP port $port -> $outcome")
        val _ = runCatching { notifyTcpAdb(context, outcome, port) }
    }

    private fun finishPause() {
        restoreUnrecordedWirelessAdb()
        val _ = runCatching { notifyPause(context, null) }
        PrivacySafePauseStore.setPaused(context, paused = false, nowMillis = 0L)
        PrivacySafePauseStore.clearSnapshot(context)
    }

    /**
     * A pause from before Persona could write system settings recorded nothing, but it may have turned wireless
     * debugging off: with the permission now, put that one back; system settings take care of accessibility.
     */
    private fun restoreUnrecordedWirelessAdb() {
        if (!PrivacySafePauseStore.isPaused(context) || PrivacySafePauseStore.snapshot(context) != null) return
        val outcome = PrivacySafePauseStore.wirelessAdbOutcome(context)
        if (outcome != WirelessAdbPauseOutcome.DisabledViaSecureSettings) {
            return
        }
        if (!switches.canWrite()) return
        val restored = runCatching { switches.restoreWirelessAdb() }.getOrDefault(false)
        Log.i(TAG, "restore: unrecorded pause, wireless debugging back on=$restored")
    }

    override fun clearPauseState(): SafePauseStatus {
        scheduledRestoreJob?.cancel()
        finishPause()
        val current = readStatus()
        _status.value = current
        refreshWidget(context)
        return current
    }

    /**
     * For ADB automation (see [SafePauseShellReceiver]): after [delayMs], if paused, runs what a tap does then (restore).
     * A pause that follows keeps it, since that pause ends ADB; a restore or a cleared pause cancels it.
     */
    internal fun scheduleRestore(delayMs: Long) {
        scheduledRestoreJob?.cancel()
        scheduledRestoreJob = backgroundScope.launch {
            delay(delayMs)
            if (PrivacySafePauseStore.isPaused(context)) {
                Log.i(TAG, "scheduled restore after ${delayMs}ms")
                val _ = tap()
            }
        }
    }

    internal fun disposeForTest() {
        tcpAdbJob?.cancel()
        scheduledRestoreJob?.cancel()
        PrivacySafePauseStore.unregisterListener(storeListener)
    }

    private fun publish() {
        _status.value = readStatus()
        refreshWidget(context)
    }

    private fun readStatus(): SafePauseStatus {
        val paused = PrivacySafePauseStore.isPaused(context)
        val (tcpOutcome, tcpPort) = PrivacySafePauseStore.tcpAdbRestore(context)
        val canWrite = switches.canWrite()
        return SafePauseStatus(
            paused = paused,
            pausedAtMillis = PrivacySafePauseStore.pausedAtMillis(context),
            phoneControlAccessibilityEnabled = runCatching { checkPhoneControlEnabled(context) }.getOrDefault(false),
            capsuleKeeperAccessibilityEnabled = runCatching { checkCapsuleKeeperEnabled(context) }.getOrDefault(false),
            wirelessAdbOutcome = PrivacySafePauseStore.wirelessAdbOutcome(context),
            pauseSwitches = PrivacySafePauseStore.pauseSwitches(context),
            switchesOn = runCatching { switches.switchesOn() }.getOrDefault(emptySet()),
            switchesPaused = if (paused) PrivacySafePauseStore.snapshot(context)?.paused.orEmpty() else emptySet(),
            switchesLeftOn = if (paused) PrivacySafePauseStore.switchesLeftOn(context) else emptySet(),
            canWriteSecureSettings = canWrite,
            tcpAdbRestore = tcpOutcome,
            tcpAdbPort = tcpPort,
            pauseRecorded = paused && PrivacySafePauseStore.snapshot(context) != null,
        )
    }

    private fun describe(s: SafePauseSnapshot): String =
        "a11yServices=${SafePauseSwitches.services(s.accessibilityServices).size} a11y=${s.accessibilityEnabled} " +
            "adbWifi=${s.adbWifiEnabled} adb=${s.adbEnabled} dev=${s.developmentSettingsEnabled} tcpPort=${s.tcpAdbPort}"

    companion object {
        private const val TAG = "SafePause"

        private fun ownServices(context: Context): Set<String> = setOf(
            ComponentName(context, PhoneControlAccessibilityService::class.java).flattenToString(),
            ComponentName(context, CapsuleKeeperService::class.java).flattenToString(),
        )
    }
}
