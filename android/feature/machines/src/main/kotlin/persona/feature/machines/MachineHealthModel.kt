package persona.feature.machines

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import persona.core.contracts.ComputerApp
import persona.core.contracts.MachineBrowser
import persona.core.contracts.MachineComputer
import persona.core.contracts.api.DoctorReport
import persona.core.contracts.api.MachineManagement
import persona.core.contracts.api.UsageAccount
import persona.core.domain.usage.*
import persona.core.contracts.api.hubCodedFailure
import persona.core.designsystem.UiText
import persona.core.designsystem.failureReasonText
import persona.core.designsystem.hubAnswer
import persona.core.designsystem.hubOriginal
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Job
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.*
import kotlinx.coroutines.launch

/** The self-check as the page shows it. */
internal sealed interface DoctorLoad {
    data object Loading : DoctorLoad
    data class Report(val report: DoctorReport) : DoctorLoad
    data class Unavailable(val why: DoctorUnavailable) : DoctorLoad
    data class Failed(val reason: UiText) : DoctorLoad
}

internal data class MachineHealthState(
    val doctor: DoctorLoad = DoctorLoad.Loading,
    /** A re-check or a fix runs over the report that is shown. */
    val checking: Boolean = false,
    val fixing: Boolean = false,
    /** ego lite as the node said last (the machine list's own until asked). */
    val browser: MachineBrowser? = null,
    val browserSaving: Boolean = false,
    val browserAsking: Boolean = false,
    val browserChecking: Boolean = false,
    /** Cua Driver / LCU status as the node said last (the machine list's own until asked). */
    val computerMachineId: String? = null,
    val computer: MachineComputer? = null,
    val computerSaving: Boolean = false,
    val computerAsking: Boolean = false,
    val computerChecking: Boolean = false,
    /** Persisted per-app computer-control approvals for the shown machine (null before first load). */
    val computerApps: List<ComputerApp>? = null,
    val computerAppsLoading: Boolean = false,
    val computerAppsVerified: Boolean = false,
    val computerAppsLoadError: ComputerAppsFailure? = null,
    val computerAppsRevoking: Boolean = false,
    val computerAppsRevokeError: ComputerAppsFailure? = null,
    val computerAppsRevokedNotice: Boolean = false,
    /** The selected hub's subscription accounts ("Subscription limits"); empty until it answers, and when it has none. */
    val usage: List<UsageAccount> = emptyList(),
)

/** What the page tells after an action, in the page's language (the route resolves it). */
internal sealed interface HealthNotice {
    data class Fixed(val count: Int) : HealthNotice
    data class FixFailed(val reason: UiText) : HealthNotice
    data class BrowserSwitchFailed(val on: Boolean, val reason: UiText) : HealthNotice
    data class BrowserJobFailed(val reason: UiText) : HealthNotice
    data class ComputerSwitchFailed(val on: Boolean, val reason: UiText) : HealthNotice
    data class ComputerJobFailed(val reason: UiText) : HealthNotice

    fun text(resources: android.content.res.Resources): String = when (this) {
        is Fixed -> if (count == 0) resources.getString(R.string.machines_health_fixed_none)
            else resources.getQuantityString(R.plurals.machines_health_fixed, count, count)
        is FixFailed -> resources.getString(R.string.machines_health_fix_failed, reason.resolve(resources))
        is BrowserSwitchFailed -> resources.getString(if (on) R.string.machines_browser_switch_failed_on else R.string.machines_browser_switch_failed_off, reason.resolve(resources))
        is BrowserJobFailed -> reason.resolve(resources)
        is ComputerSwitchFailed -> resources.getString(if (on) R.string.machines_computer_switch_failed_on else R.string.machines_computer_switch_failed_off, reason.resolve(resources))
        is ComputerJobFailed -> reason.resolve(resources)
    }
}

/**
 * A machine page's "What this computer can do" (the node's self-check, "Check again", "Fix") and "Browser" (ego lite: the switch, install,
 * first-run setup), and the overview's "Subscription limits" (web UsageBars, polled once a minute while the page is in front).
 */
internal class MachineHealthViewModel(private val management: MachineManagement) : ViewModel() {
    private val mutable = MutableStateFlow(MachineHealthState())
    val state = mutable.asStateFlow()
    private val noticeChannel = Channel<HealthNotice>(Channel.BUFFERED)
    val notices = noticeChannel.receiveAsFlow()
    private var seq = 0
    private var checkJob: Job? = null
    private var computerSeq = 0
    private var computerAppsSeq = 0
    private var computerAppsJob: Job? = null
    private var computerAppsScope: Pair<String, String?>? = null

    /** Once when the page opens (or the computer comes online); an offline computer has nothing to ask. */
    fun open(machineId: String, online: Boolean) {
        checkJob?.cancel()
        seq++
        mutable.update { it.copy(doctor = DoctorLoad.Loading, checking = false) }
        if (online) check(machineId)
    }

    fun check(machineId: String) {
        val mine = ++seq
        mutable.update { it.copy(checking = true) }
        checkJob = viewModelScope.launch {
            try {
                val report = management.doctor(machineId)
                if (mine == seq) mutable.update { it.copy(doctor = DoctorLoad.Report(report)) }
            } catch (cancelled: CancellationException) { throw cancelled }
            catch (error: Exception) {
                if (mine != seq) return@launch
                val answer = hubAnswer(error)
                val why = DoctorUnavailable.of(answer?.status, answer?.message ?: error.message, answer?.json ?: true, hubOriginal(error))
                mutable.update { it.copy(doctor = why?.let(DoctorLoad::Unavailable) ?: DoctorLoad.Failed(failureReasonText(error))) }
            } finally { if (mine == seq) mutable.update { it.copy(checking = false) } }
        }
    }

    fun fix(machineId: String) {
        if (state.value.fixing) return
        seq++ // a check still on its way would show the older report
        checkJob?.cancel()
        mutable.update { it.copy(fixing = true, checking = false) }
        viewModelScope.launch {
            try {
                val report = management.fixDoctor(machineId)
                mutable.update { it.copy(doctor = DoctorLoad.Report(report)) }
                // The node checks again after writing: the report is already the new one.
                val failed = report.checks.firstOrNull { it.name == "fix" && it.status == "fail" }
                noticeChannel.trySend(if (failed != null) HealthNotice.FixFailed(UiText.Plain(failed.detail)) else HealthNotice.Fixed(report.fixed.size))
            } catch (cancelled: CancellationException) { throw cancelled }
            catch (error: Exception) { noticeChannel.trySend(HealthNotice.FixFailed(failureReasonText(error))) }
            finally { mutable.update { it.copy(fixing = false) } }
        }
    }

    // ── Browser (ego lite)

    /**
     * The machine list's own until the node is asked; a newer answer from the node stays. Gone from the list (the hub's
     * ego plugin turned off) clears it, so nothing polls or switches a browser the hub no longer offers.
     */
    fun browserFromList(browser: MachineBrowser?) {
        if (browser == null || state.value.browser == null) mutable.update { it.copy(browser = browser) }
    }

    /** Asked again every few seconds while a job runs or the setup was opened on the Mac and is not done yet. */
    fun watchesBrowser(online: Boolean): Boolean {
        val b = state.value.browser ?: return false
        if (!online || !b.enabled) return false
        return b.job?.running == true || (b.installed && !b.setUp && b.job?.kind == "open")
    }

    suspend fun refreshBrowser(machineId: String) {
        try {
            val fresh = management.browser(machineId)
            mutable.update { it.copy(browser = fresh) }
        } catch (cancelled: CancellationException) { throw cancelled }
        catch (_: Exception) { /* the last answer stays */ }
    }

    fun recheckBrowser(machineId: String) {
        if (state.value.browserChecking) return
        mutable.update { it.copy(browserChecking = true) }
        viewModelScope.launch {
            try { refreshBrowser(machineId) } finally { mutable.update { it.copy(browserChecking = false) } }
        }
    }

    fun setBrowser(machineId: String, on: Boolean) {
        if (state.value.browserSaving) return
        mutable.update { it.copy(browserSaving = true) }
        viewModelScope.launch {
            try { mutable.update { it.copy(browser = management.setBrowser(machineId, on)) } }
            catch (cancelled: CancellationException) { throw cancelled }
            catch (error: Exception) { noticeChannel.trySend(HealthNotice.BrowserSwitchFailed(on, failureReasonText(error))) }
            finally { mutable.update { it.copy(browserSaving = false) } }
        }
    }

    /** install | cancel | open. */
    fun browserJob(machineId: String, action: String) {
        if (state.value.browserAsking) return
        mutable.update { it.copy(browserAsking = true) }
        viewModelScope.launch {
            try { mutable.update { it.copy(browser = management.browserJob(machineId, action)) } }
            catch (cancelled: CancellationException) { throw cancelled }
            catch (error: Exception) { noticeChannel.trySend(HealthNotice.BrowserJobFailed(failureReasonText(error))) }
            finally { mutable.update { it.copy(browserAsking = false) } }
        }
    }

    // ── Computer control (Cua Driver / LCU) and allowed apps

    /**
     * The machine list's copy until the node is asked; a newer answer from the node stays. Switching machines or turning
     * off the hub's `cua` extension clears the cached answer so nothing polls or toggles stale state.
     */
    fun computerFromList(machineId: String, computer: MachineComputer?) {
        val current = state.value
        val changedMachine = current.computerMachineId != machineId
        if (changedMachine) {
            computerSeq++
            computerAppsSeq++
            computerAppsJob?.cancel()
            computerAppsScope = null
            mutable.update {
                it.copy(
                    computerMachineId = machineId,
                    computer = computer,
                    computerSaving = false,
                    computerAsking = false,
                    computerChecking = false,
                    computerApps = null,
                    computerAppsLoading = false,
                    computerAppsVerified = false,
                    computerAppsLoadError = null,
                    computerAppsRevoking = false,
                    computerAppsRevokeError = null,
                    computerAppsRevokedNotice = false,
                )
            }
            return
        }
        if (computer == null) {
            computerSeq++
            mutable.update { it.copy(computer = null) }
        } else if (current.computer == null) {
            mutable.update { it.copy(computer = computer) }
        }
    }

    /** Polled every 2 seconds while a job runs or macOS permission dialogs wait on that Mac. */
    fun watchesComputer(online: Boolean): Boolean = watchesComputer(state.value.computer, online)

    suspend fun refreshComputer(machineId: String) {
        val mine = ++computerSeq
        try {
            val fresh = management.computer(machineId)
            if (mine == computerSeq && state.value.computerMachineId == machineId) {
                mutable.update { it.copy(computer = fresh) }
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            /* the last answer stays */
        }
    }

    fun recheckComputer(machineId: String) {
        if (state.value.computerChecking) return
        mutable.update { it.copy(computerChecking = true) }
        viewModelScope.launch {
            try { refreshComputer(machineId) } finally { mutable.update { it.copy(computerChecking = false) } }
        }
    }

    fun setComputer(machineId: String, on: Boolean) {
        if (state.value.computerSaving) return
        val mine = ++computerSeq
        mutable.update { it.copy(computerSaving = true) }
        viewModelScope.launch {
            try {
                val updated = management.setComputer(machineId, on)
                if (mine == computerSeq && state.value.computerMachineId == machineId) {
                    mutable.update { it.copy(computer = updated) }
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (state.value.computerMachineId == machineId) {
                    noticeChannel.trySend(HealthNotice.ComputerSwitchFailed(on, failureReasonText(error)))
                }
            } finally {
                mutable.update { it.copy(computerSaving = false) }
            }
        }
    }

    /** install | grant | cancel. */
    fun computerJob(machineId: String, action: String) {
        if (state.value.computerAsking) return
        val mine = ++computerSeq
        mutable.update { it.copy(computerAsking = true) }
        viewModelScope.launch {
            try {
                val updated = management.computerJob(machineId, action)
                if (mine == computerSeq && state.value.computerMachineId == machineId) {
                    mutable.update { it.copy(computer = updated) }
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (state.value.computerMachineId == machineId) {
                    noticeChannel.trySend(HealthNotice.ComputerJobFailed(failureReasonText(error)))
                }
            } finally {
                mutable.update { it.copy(computerAsking = false) }
            }
        }
    }

    suspend fun watchComputer(machineId: String, readFirst: Boolean = false, watching: () -> Boolean) {
        if (readFirst && watching()) refreshComputer(machineId)
        while (watching()) {
            delay(COMPUTER_POLL_MILLIS)
            refreshComputer(machineId)
        }
    }

    fun loadComputerApps(machineId: String, expectedManager: String?, reset: Boolean = false) {
        val scope = machineId to expectedManager
        val scopeChanged = computerAppsScope != scope
        if (state.value.computerAppsRevoking && !scopeChanged) return
        if (state.value.computerAppsLoading && !scopeChanged && !reset) return
        computerAppsJob?.cancel()
        computerAppsScope = scope
        val mine = ++computerAppsSeq
        mutable.update {
            it.copy(
                computerApps = if (scopeChanged) null else it.computerApps,
                computerAppsLoading = true,
                computerAppsVerified = false,
                computerAppsLoadError = null,
                computerAppsRevoking = if (scopeChanged) false else it.computerAppsRevoking,
                computerAppsRevokeError = null,
                computerAppsRevokedNotice = false,
            )
        }
        computerAppsJob = viewModelScope.launch {
            try {
                val answer = management.computerApps(machineId, expectedManager)
                if (mine == computerAppsSeq && computerAppsScope == scope) {
                    mutable.update {
                        it.copy(
                            computerApps = answer.apps,
                            computerAppsVerified = answer.ownerVerified,
                            computerAppsLoadError = if (!answer.ownerVerified) ComputerAppsFailure.RevokeUnsupported else null,
                        )
                    }
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (mine == computerAppsSeq && computerAppsScope == scope) {
                    mutable.update { it.copy(computerAppsLoadError = classifyComputerAppsFailure(error)) }
                }
            } finally {
                if (mine == computerAppsSeq && computerAppsScope == scope) {
                    mutable.update { it.copy(computerAppsLoading = false) }
                }
            }
        }
    }

    fun revokeComputerApp(machineId: String, app: ComputerApp, expectedManager: String?, onSuccess: () -> Unit = {}) {
        val current = state.value
        val scope = machineId to expectedManager
        if (current.computerAppsRevoking || !current.computerAppsVerified) return
        computerAppsJob?.cancel()
        computerAppsScope = scope
        val mine = ++computerAppsSeq
        mutable.update {
            it.copy(
                computerAppsLoading = false,
                computerAppsRevoking = true,
                computerAppsRevokeError = null,
                computerAppsRevokedNotice = false,
            )
        }
        viewModelScope.launch {
            try {
                val answer = management.revokeComputerApp(machineId, app.bundleId, expectedManager)
                if (mine != computerAppsSeq || computerAppsScope != scope) return@launch
                if (!answer.ownerVerified) {
                    mutable.update {
                        it.copy(
                            computerAppsVerified = false,
                            computerAppsLoadError = ComputerAppsFailure.RevokeUnsupported,
                            computerAppsRevokeError = ComputerAppsFailure.RevokeUnsupported,
                        )
                    }
                    return@launch
                }
                val removed = answer.apps.none { it.bundleId == app.bundleId }
                mutable.update {
                    it.copy(
                        computerApps = answer.apps,
                        computerAppsLoadError = null,
                        computerAppsRevokeError = null,
                        computerAppsRevokedNotice = removed,
                    )
                }
                onSuccess()
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (mine == computerAppsSeq && computerAppsScope == scope) {
                    mutable.update { it.copy(computerAppsRevokeError = classifyComputerAppsFailure(error)) }
                }
            } finally {
                if (mine == computerAppsSeq && computerAppsScope == scope) {
                    mutable.update { it.copy(computerAppsRevoking = false) }
                }
            }
        }
    }

    fun clearComputerAppsRevokeError() {
        mutable.update { it.copy(computerAppsRevokeError = null) }
    }

    // ── Subscription limits

    /**
     * Once a minute while the overview is in front (the route starts it only then). A failed refresh (the assistant away, the hub out
     * of reach) keeps the last answer, which liveAccounts ages by its `stale_at` (#1905); only an older hub without the route (404)
     * means there is nothing to show.
     */
    suspend fun pollUsage() = pollSubscriptionUsage(management) { accounts ->
        mutable.update { it.copy(usage = accounts) }
    }

    /**
     * The browser's state is watched while [watching] says so. [readFirst] asks at once instead of after the first pause: the page
     * coming back in front, when what is shown may be from before it was hidden (the job may have finished or failed meanwhile).
     */
    suspend fun watchBrowser(machineId: String, readFirst: Boolean = false, watching: () -> Boolean) {
        if (readFirst && watching()) refreshBrowser(machineId)
        while (watching()) {
            delay(BROWSER_POLL_MILLIS)
            refreshBrowser(machineId)
        }
    }
}

internal suspend fun pollSubscriptionUsage(management: MachineManagement, update: (List<UsageAccount>) -> Unit) {
    while (true) {
        try {
            update(management.usageWindows())
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            if (hubCodedFailure(error)?.status == 404) update(emptyList())
        }
        delay(USAGE_POLL_MILLIS)
    }
}

internal const val USAGE_POLL_MILLIS = 60_000L
private const val BROWSER_POLL_MILLIS = 2_000L
internal const val COMPUTER_POLL_MILLIS = 2_000L
