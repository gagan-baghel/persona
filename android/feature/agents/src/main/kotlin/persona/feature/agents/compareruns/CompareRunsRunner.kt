package persona.feature.agents.compareruns

import android.content.Context
import java.util.UUID
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import persona.core.contracts.Machine
import persona.core.contracts.api.OrchestratorConfig
import persona.core.contracts.Session
import persona.core.contracts.api.AgentCreationService
import persona.core.contracts.api.AgentStartRequest
import persona.core.contracts.api.AgentStartResult
import persona.core.contracts.api.MessageSender
import persona.core.contracts.api.WorktreeAdded
import persona.core.contracts.api.hubCodedFailure
import persona.core.designsystem.operationFeedback
import persona.core.domain.compareruns.COMPARE_MAX_RUNS
import persona.core.domain.compareruns.COMPARE_MIN_RUNS
import persona.core.domain.compareruns.CompareGroup
import persona.core.domain.compareruns.CompareLaunch
import persona.core.domain.compareruns.CompareLaunchPhase
import persona.core.domain.compareruns.CompareRun
import persona.core.domain.compareruns.CompareRunContext
import persona.core.domain.compareruns.CompareRunPhase
import persona.core.domain.compareruns.CompareRunSpec
import persona.core.domain.compareruns.CompareRunStatus
import persona.core.domain.compareruns.CompareRunnerState
import persona.core.domain.compareruns.runBranches
import persona.core.domain.compareruns.runStatus
import persona.feature.agents.R

/** Everything needed to launch a multi-worktree comparison; prompt/attachments stay strictly in memory. */
data class CompareStartInput(
    val machineId: String,
    val cwd: String,
    val baseBranch: String,
    val worktreeNameHint: String,
    val worktreeKind: String? = null,
    val hasWorkspace: Boolean = false,
    val count: Int,
    val spec: CompareRunSpec,
    val firstMessage: String? = null,
    val sessionNameHint: String? = null,
    val hasAttachments: Boolean = false,
    val orchestrator: OrchestratorConfig? = null,
)

/** Localized failure classes matching `web/src/i18n/locales/.../lib-compare-runs.json`. */
enum class CompareRunnerFailureCode {
    TaskGone,
    SignedOut,
    Offline,
}

/** Result of a read-only receipt check (`service.operation`) for an uncertain launch. */
sealed interface CompareReceiptCheck {
    data class Confirmed(val session: Session) : CompareReceiptCheck
    data object StillPending : CompareReceiptCheck
    data object StillUnknown : CompareReceiptCheck
    data class Rejected(val message: String) : CompareReceiptCheck
}

private data class HeldCompareTask(
    val worktreeNameHint: String,
    val worktreeKind: String?,
    val hasWorkspace: Boolean,
    val firstMessage: String?,
    val sessionNameHint: String?,
    val orchestrator: OrchestratorConfig?,
)

/**
 * Orchestrates multi-worktree parallel runs (`web/src/lib/compare-runner.ts`):
 * - Creates git worktrees **sequentially** per group so `git worktree add` never collides on repo locks.
 * - Starts each session **asynchronously** right after its worktree is ready, then moves to the next waiting run.
 * - Keeps task words / first-message payload / attachments strictly in memory (never written to [CompareRunsStore]).
 * - Never auto-retries an uncertain launch (`Pending`/`Unknown`); exposes [checkLaunchReceipt] to reconcile read-only.
 */
class CompareRunsRunner(
    private val scope: String,
    private val store: CompareRunsStore,
    private val service: AgentCreationService,
    private val machines: StateFlow<List<Machine>>,
    private val sender: MessageSender?,
    private val adopt: suspend (Session) -> Unit,
    private val coroutineScope: CoroutineScope,
    private val resolveFailure: (CompareRunnerFailureCode) -> String,
    private val formatError: (Throwable) -> String = { error ->
        error.message?.takeIf(String::isNotBlank) ?: error.javaClass.simpleName
    },
    private val onLaunched: () -> Unit = {},
    private val nowMillis: () -> Long = { System.currentTimeMillis() },
    private val newId: () -> String = { UUID.randomUUID().toString() },
    private val currentScope: () -> String = { scope },
) {
    private val _launches = MutableStateFlow<Map<String, CompareLaunch>>(emptyMap())
    val launches: StateFlow<Map<String, CompareLaunch>> = _launches.asStateFlow()

    private val _runnerStates = MutableStateFlow<Map<String, CompareRunnerState>>(emptyMap())
    val runnerStates: StateFlow<Map<String, CompareRunnerState>> = _runnerStates.asStateFlow()

    private val heldTasks = LinkedHashMap<String, HeldCompareTask>()
    private val activeLoops = LinkedHashMap<String, Job>()

    /** Records a new comparison group and immediately begins sequential worktree creation + session launches. */
    fun start(input: CompareStartInput): String {
        val count = input.count.coerceIn(COMPARE_MIN_RUNS, COMPARE_MAX_RUNS)
        val groupId = newId()
        val branches = runBranches(input.baseBranch, count)
        val group = CompareGroup(
            id = groupId,
            at = nowMillis(),
            machineId = input.machineId,
            cwd = input.cwd,
            spec = input.spec,
            attachments = input.hasAttachments,
            runs = branches.mapIndexed { index, branch ->
                CompareRun(n = index + 1, branch = branch, phase = CompareRunPhase.Waiting)
            },
        )
        heldTasks[groupId] = HeldCompareTask(
            worktreeNameHint = input.worktreeNameHint,
            worktreeKind = input.worktreeKind,
            hasWorkspace = input.hasWorkspace,
            firstMessage = input.firstMessage,
            sessionNameHint = input.sessionNameHint,
            orchestrator = input.orchestrator,
        )
        store.addGroup(group)
        ensureDrive(groupId)
        return groupId
    }

    /** Retries a failed worktree/stopped run, or re-starts a definitively failed session in its existing worktree. */
    fun retryRun(groupId: String, n: Int, currentSessions: List<Session> = emptyList()) {
        val group = store.group(groupId) ?: return
        val run = group.runs.firstOrNull { it.n == n } ?: return
        val held = heldTasks[groupId] ?: return
        val runnerState = _runnerStates.value[groupId] ?: CompareRunnerState(active = false, holds = true)
        val status = runStatus(
            run = run,
            group = group,
            ctx = CompareRunContext(
                sessions = currentSessions,
                launches = _launches.value,
                active = runnerState.active,
                holds = true,
            ),
        )
        when {
            status is CompareRunStatus.Failed && status.uncertain -> return
            run.phase == CompareRunPhase.Failed || status is CompareRunStatus.Stopped -> {
                store.updateRun(groupId, n) { it.copy(phase = CompareRunPhase.Waiting, error = null) }
                ensureDrive(groupId)
            }
            run.phase == CompareRunPhase.Launched -> {
                val existingPath = run.path?.takeIf(String::isNotBlank) ?: return
                val previous = run.launch?.let(_launches.value::get) ?: return
                if (previous.phase != CompareLaunchPhase.Failed || previous.uncertain) return
                val worktree = WorktreeAdded(
                    path = existingPath,
                    branch = run.branch,
                    workspaceId = run.workspaceId.orEmpty(),
                )
                dispatchLaunch(groupId, group, run.n, worktree, held)
            }
        }
    }

    /**
     * Read-only reconciliation for an uncertain launch (`Pending`/`Unknown`): checks the hub receipt via
     * `service.operation` without starting a duplicate session.
     */
    suspend fun checkLaunchReceipt(groupId: String, n: Int): CompareReceiptCheck {
        val group = store.group(groupId) ?: return CompareReceiptCheck.StillUnknown
        val run = group.runs.firstOrNull { it.n == n } ?: return CompareReceiptCheck.StillUnknown
        val launch = run.launch?.let(_launches.value::get) ?: return CompareReceiptCheck.StillUnknown
        val result = try {
            service.operation(launch.operationId, group.machineId)
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
            return CompareReceiptCheck.StillUnknown
        }
        return when (result) {
            is AgentStartResult.Created -> {
                adoptSafely(result.session)
                val held = heldTasks[groupId]
                val first = held?.firstMessage
                val msgId = launch.firstMessageId
                if (!group.spec.inlinePrompt && first != null && msgId != null) {
                    sendFirstMessageSafely(result.session, first, msgId)
                }
                updateLaunch(launch.id) {
                    it.copy(phase = CompareLaunchPhase.Ready, session = result.session, error = null, uncertain = false)
                }
                store.updateRun(groupId, n) { it.copy(sid = result.session.sessionId, error = null) }
                CompareReceiptCheck.Confirmed(result.session)
            }
            is AgentStartResult.Rejected -> {
                val message = result.message.shown
                updateLaunch(launch.id) {
                    it.copy(phase = CompareLaunchPhase.Failed, error = message, uncertain = false)
                }
                CompareReceiptCheck.Rejected(message)
            }
            AgentStartResult.Pending -> CompareReceiptCheck.StillPending
            AgentStartResult.Unknown -> CompareReceiptCheck.StillUnknown
        }
    }

    private fun ensureDrive(groupId: String) {
        if (activeLoops[groupId]?.isActive == true) return
        setRunnerState(groupId, active = true)
        val job = coroutineScope.launch {
            try {
                drive(groupId)
            } finally {
                activeLoops.remove(groupId)
                setRunnerState(groupId, active = false)
            }
        }
        activeLoops[groupId] = job
    }

    private suspend fun drive(groupId: String) {
        while (true) {
            val group = store.group(groupId) ?: return
            val next = group.runs.firstOrNull { it.phase == CompareRunPhase.Waiting } ?: return
            if (currentScope() != scope) {
                failRemainingWaiting(groupId, resolveFailure(CompareRunnerFailureCode.SignedOut))
                return
            }
            if (!isMachineOnline(group.machineId)) {
                failRemainingWaiting(groupId, resolveFailure(CompareRunnerFailureCode.Offline))
                return
            }
            val held = heldTasks[groupId]
            if (held == null) {
                store.updateRun(groupId, next.n) {
                    it.copy(phase = CompareRunPhase.Failed, error = resolveFailure(CompareRunnerFailureCode.TaskGone))
                }
                continue
            }
            store.updateRun(groupId, next.n) { it.copy(phase = CompareRunPhase.Worktree, error = null) }
            val worktree = try {
                service.addWorktree(
                    machineId = group.machineId,
                    cwd = group.cwd,
                    nameHint = held.worktreeNameHint,
                    branch = next.branch,
                    kind = held.worktreeKind,
                )
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                if (currentScope() != scope) {
                    val reason = resolveFailure(CompareRunnerFailureCode.SignedOut)
                    store.updateRun(groupId, next.n) { it.copy(phase = CompareRunPhase.Failed, error = reason) }
                    failRemainingWaiting(groupId, reason)
                    return
                }
                if (!isMachineOnline(group.machineId)) {
                    val reason = resolveFailure(CompareRunnerFailureCode.Offline)
                    store.updateRun(groupId, next.n) { it.copy(phase = CompareRunPhase.Failed, error = reason) }
                    failRemainingWaiting(groupId, reason)
                    return
                }
                // A refused worktree fails only this run; the remaining waiting runs keep going.
                store.updateRun(groupId, next.n) { it.copy(phase = CompareRunPhase.Failed, error = formatWorktreeError(e)) }
                continue
            }
            if (currentScope() != scope) {
                val reason = resolveFailure(CompareRunnerFailureCode.SignedOut)
                store.updateRun(groupId, next.n) { it.copy(phase = CompareRunPhase.Failed, error = reason) }
                failRemainingWaiting(groupId, reason)
                return
            }
            dispatchLaunch(groupId, group, next.n, worktree, held)
        }
    }

    private fun dispatchLaunch(
        groupId: String,
        group: CompareGroup,
        runNumber: Int,
        worktree: WorktreeAdded,
        held: HeldCompareTask,
    ) {
        val asyncStart = sender != null && !group.spec.inlinePrompt
        val launchId = newId()
        val opId = newId()
        val firstMessageId = newId().takeIf { asyncStart && !held.firstMessage.isNullOrEmpty() }
        val launch = CompareLaunch(
            id = launchId,
            machineId = group.machineId,
            cwd = worktree.path,
            operationId = opId,
            firstMessageId = firstMessageId,
            phase = CompareLaunchPhase.Starting,
        )
        _launches.update { it + (launchId to launch) }
        store.updateRun(groupId, runNumber) {
            it.copy(
                phase = CompareRunPhase.Launched,
                branch = worktree.branch.ifEmpty { it.branch },
                path = worktree.path,
                workspaceId = worktree.workspaceId?.takeIf(String::isNotEmpty),
                launch = launchId,
                error = null,
            )
        }
        val request = AgentStartRequest(
            machineId = group.machineId,
            cwd = worktree.path,
            launcher = group.spec.launcher,
            prompt = held.firstMessage.takeUnless { asyncStart },
            permissionMode = group.spec.permissionMode,
            effort = group.spec.effort,
            workspaceId = worktree.workspaceId?.takeIf { held.hasWorkspace && it.isNotEmpty() },
            agentType = group.spec.agentType?.takeIf { it != "claude" },
            async = true.takeIf { asyncStart },
            nameHint = held.sessionNameHint?.takeIf { asyncStart },
            model = group.spec.model,
            ultracode = true.takeIf { group.spec.ultracode && (group.spec.agentType == null || group.spec.agentType == "claude") },
            host = group.spec.host,
            orchestrator = held.orchestrator,
        )
        coroutineScope.launch {
            val result = try {
                service.start(request, opId)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                updateLaunch(launchId) {
                    it.copy(phase = CompareLaunchPhase.Failed, uncertain = true, error = formatError(e))
                }
                return@launch
            }
            when (result) {
                is AgentStartResult.Created -> {
                    adoptSafely(result.session)
                    try {
                        onLaunched()
                    } catch (e: CancellationException) {
                        throw e
                    } catch (_: Exception) {
                    }
                    if (asyncStart && !held.firstMessage.isNullOrEmpty() && firstMessageId != null) {
                        sendFirstMessageSafely(result.session, held.firstMessage, firstMessageId)
                    }
                    updateLaunch(launchId) {
                        it.copy(
                            phase = CompareLaunchPhase.Ready,
                            session = result.session,
                            error = null,
                            uncertain = false,
                        )
                    }
                    store.updateRun(groupId, runNumber) {
                        it.copy(sid = result.session.sessionId, error = null)
                    }
                }
                is AgentStartResult.Rejected -> {
                    updateLaunch(launchId) {
                        it.copy(
                            phase = CompareLaunchPhase.Failed,
                            error = result.message.shown,
                            uncertain = false,
                        )
                    }
                }
                AgentStartResult.Pending, AgentStartResult.Unknown -> {
                    // Never automatically re-POST /sessions when outcome is uncertain.
                    updateLaunch(launchId) {
                        it.copy(phase = CompareLaunchPhase.Failed, error = "", uncertain = true)
                    }
                }
            }
        }
    }

    private fun failRemainingWaiting(groupId: String, reason: String) {
        val group = store.group(groupId) ?: return
        group.runs.filter { it.phase == CompareRunPhase.Waiting }.forEach { waiting ->
            store.updateRun(groupId, waiting.n) { it.copy(phase = CompareRunPhase.Failed, error = reason) }
        }
    }

    private fun isMachineOnline(machineId: String): Boolean =
        machines.value.any { it.id == machineId && it.online }

    private fun formatWorktreeError(error: Throwable): String {
        val refused = error.message?.takeIf { hubCodedFailure(error)?.status == 409 && it.isNotBlank() }
        return refused ?: formatError(error)
    }

    private suspend fun adoptSafely(session: Session) {
        try {
            adopt(session)
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
        }
    }

    private suspend fun sendFirstMessageSafely(session: Session, text: String, messageId: String) {
        try {
            sender?.send(session.key, text, messageId)
        } catch (e: CancellationException) {
            throw e
        } catch (_: Exception) {
        }
    }

    private fun updateLaunch(launchId: String, transform: (CompareLaunch) -> CompareLaunch) {
        _launches.update { current ->
            val existing = current[launchId] ?: return@update current
            current + (launchId to transform(existing))
        }
    }

    private fun setRunnerState(groupId: String, active: Boolean) {
        _runnerStates.update { current ->
            current + (groupId to CompareRunnerState(active = active, holds = heldTasks.containsKey(groupId)))
        }
    }
}

fun compareRunnerFailureResolver(context: Context): (CompareRunnerFailureCode) -> String {
    val appContext = context.applicationContext
    return { code ->
        val resId = when (code) {
            CompareRunnerFailureCode.TaskGone -> R.string.agents_compare_err_task_gone
            CompareRunnerFailureCode.SignedOut -> R.string.agents_compare_err_signed_out
            CompareRunnerFailureCode.Offline -> R.string.agents_compare_err_offline
        }
        appContext.getString(resId)
    }
}

fun compareRunnerErrorFormatter(context: Context): (Throwable) -> String {
    val appContext = context.applicationContext
    return { error -> operationFeedback(error).text.resolve(appContext) }
}
