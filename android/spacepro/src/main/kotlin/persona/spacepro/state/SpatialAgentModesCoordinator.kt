package persona.spacepro.state

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import persona.core.contracts.AgentState
import persona.core.contracts.DriverFamily
import persona.core.contracts.HubScope
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AgentCreationService
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.AgentModel
import persona.core.contracts.api.ChatAction
import persona.core.contracts.api.ChatActionResult
import persona.core.contracts.api.ChatActions
import persona.core.contracts.api.LauncherModels
import persona.core.contracts.api.isDone
import persona.core.contracts.api.modesApplied
import persona.core.demo.DemoHub
import persona.core.domain.models.AgentModelPanel
import persona.core.domain.models.ModeStep
import persona.core.domain.models.ModelList
import persona.core.domain.models.ModelPanel
import persona.core.domain.models.PanelConfig
import persona.core.domain.models.PanelData
import persona.core.domain.models.SessionSpeed
import persona.core.domain.models.SpeedOption
import persona.core.domain.sort.canAttach
import persona.core.domain.sort.canChangeEffortOnly
import persona.core.domain.sort.canChangeModes
import persona.core.domain.sort.canConfigureStoppedClaudeModes
import persona.core.domain.sort.canSend
import persona.core.domain.sort.canSwitchListedModes
import persona.core.domain.sort.canTerminal
import persona.core.domain.sort.hasSource
import persona.core.domain.sort.listedModes
import persona.core.domain.sort.stoppedClaudeModes
import persona.core.hub.HttpAgentCreationService
import persona.core.hub.HttpChatActions
import persona.core.hub.OkHttpHubConnection

/** Last confirmed mode-change receipt for one Agent session. */
data class SpatialModeFeedback(
    val applied: String,
    val seq: Long,
)

/**
 * Spatial state for Wave 15 native Agent runtime mode controls (strictly Agents-only per Super Rule 4):
 * per-machine launcher/model catalogs, in-flight mode mutations, ambiguous write locks, applied feedback,
 * partial-step notices, and per-session error banners.
 */
data class SpatialAgentModesState(
    val launchersByMachine: Map<String, List<AgentLauncher>> = emptyMap(),
    val launchersLoadingMachines: Set<String> = emptySet(),
    val launchersErrorByMachine: Map<String, String> = emptyMap(),
    val modelsByLauncherKey: Map<String, ModelList> = emptyMap(),
    val busySessionKeys: Set<SessionKey> = emptySet(),
    val uncertainOperations: Set<String> = emptySet(),
    val feedbackBySession: Map<SessionKey, SpatialModeFeedback> = emptyMap(),
    val errorsBySession: Map<SessionKey, String> = emptyMap(),
    val partialNoticeBySession: Map<SessionKey, Boolean> = emptyMap(),
    val feedbackCounter: Long = 0L,
) {
    fun isBusy(key: SessionKey?): Boolean = key != null && key in busySessionKeys

    fun isUncertain(op: String, key: SessionKey?): Boolean =
        key != null && SpatialAgentModesModel.operationKey(op, key) in uncertainOperations

    fun errorFor(key: SessionKey?): String? = key?.let(errorsBySession::get)

    fun hasPartialNotice(key: SessionKey?): Boolean = key != null && partialNoticeBySession[key] == true

    fun feedbackFor(key: SessionKey?): SpatialModeFeedback? = key?.let(feedbackBySession::get)

    fun launchersFor(machineId: String, host: String? = null): List<AgentLauncher>? =
        launchersByMachine[SpatialAgentModesModel.machineCatalogKey(machineId, host)]

    fun modelListFor(machineId: String, launcher: String, host: String? = null): ModelList =
        modelsByLauncherKey[SpatialAgentModesModel.launcherModelKey(machineId, launcher, host)] ?: ModelList()

    fun withSessionFeedback(
        key: SessionKey,
        applied: String,
        preservePartialNotice: Boolean = false,
    ): SpatialAgentModesState {
        val nextSeq = feedbackCounter + 1L
        return copy(
            feedbackCounter = nextSeq,
            feedbackBySession = feedbackBySession + (key to SpatialModeFeedback(applied = applied, seq = nextSeq)),
            errorsBySession = errorsBySession - key,
            partialNoticeBySession = if (preservePartialNotice) partialNoticeBySession else partialNoticeBySession - key,
        )
    }

    fun withSessionError(key: SessionKey, message: String, partialApplied: Boolean = false): SpatialAgentModesState =
        copy(
            errorsBySession = errorsBySession + (key to message),
            partialNoticeBySession = if (partialApplied) partialNoticeBySession + (key to true) else partialNoticeBySession - key,
        )
}

/** Pure domain rules & helpers for Wave 15 native Agent mode controls, aligned with Persona Core & ChatModes. */
object SpatialAgentModesModel {
    const val OP_MODES = "modes"
    const val OP_ATTACH = "attach"
    const val ULTRACODE_FEATURE = "ultracode"
    const val UNCERTAIN_ERROR_CODE = "__uncertain_mode__"
    const val BUSY_ERROR_CODE = "__agent_mode_busy__"
    const val APPLIED_ATTACHED = "attached"
    const val APPLIED_DISMISSED = "dismissed"
    const val APPLIED_QUEUED = "queued"

    /** Claude Code permission modes matching Persona Core (`AssistantSetup.MODES`). */
    val CLAUDE_PERMISSION_MODES: List<String> = listOf(
        "default",
        "acceptEdits",
        "plan",
        "auto",
        "bypassPermissions",
    )

    fun operationKey(op: String, key: SessionKey): String = "$op:${key.path}"

    fun machineCatalogKey(machineId: String, host: String? = null): String =
        if (host.isNullOrBlank()) machineId else "$machineId@$host"

    fun launcherModelKey(machineId: String, launcher: String, host: String? = null): String =
        if (host.isNullOrBlank()) "$machineId/$launcher" else "$machineId/$launcher@$host"

    /** Whether [session] runs on a companion runtime (AGY or driver declaring `dispatch.companion`). */
    fun isCompanionDriver(session: Session): Boolean =
        session.driver?.let { it.family == DriverFamily.Agy || it.dispatch?.companion == true }
            ?: (session.agent == "agy")

    /**
     * Whether a terminal Claude Code session started without bypass can restart into bypass after its turn
     * (matching Android `ChatModes.bypassRestarts`, #6476).
     */
    fun bypassRestarts(session: Session): Boolean =
        !session.assistant &&
            !session.stoppedClaudeModes &&
            !isCompanionDriver(session) &&
            session.canChangeModes &&
            session.isClaude &&
            !session.hasSource &&
            !session.paneId.isNullOrBlank() &&
            session.canSend &&
            session.canTerminal &&
            !session.bypassAvailable &&
            session.permissionMode != "bypassPermissions"

    /** Strictly Agents-only: everyday Assistant, archived rows, and unverified placeholders never expose mode controls. */
    fun isModePanelAvailable(
        session: Session?,
        features: Set<String> = emptySet(),
        isPreservedStub: Boolean = false,
    ): Boolean {
        if (session == null || session.assistant || session.isArchivedAgent || isPreservedStub) return false
        return permissionModeOptions(session).isNotEmpty() ||
            session.canChangeEffortOnly ||
            AgentModelPanel.canSwitchModel(session) ||
            SessionSpeed.canSwitch(session) ||
            canToggleUltracode(session, features) ||
            session.canAttach ||
            session.ultracodeLostAt != null
    }

    /**
     * Selectable permission modes for [session], aligned with Android `ChatModes.switchable`:
     * - Honors `listedModes` directly for listed-mode runtimes (Paseo/Codex).
     * - Filters `bypassPermissions` unless `bypassAvailable`, `bypassRestarts`, companion driver, or stopped Claude.
     * - Restricts to `capabilities.permissionModes` or driver descriptor's `knownChatPermissionModes`/`knownPermissionModes`.
     */
    fun permissionModeOptions(session: Session): List<String> {
        if (session.assistant || session.isArchivedAgent) return emptyList()
        if (session.listedModes != null) {
            return if (session.canSwitchListedModes) session.listedModes!!.distinct() else emptyList()
        }
        if (!session.canChangeModes && !session.canConfigureStoppedClaudeModes) return emptyList()

        val canBypass = isCompanionDriver(session) ||
            session.bypassAvailable ||
            bypassRestarts(session) ||
            session.canConfigureStoppedClaudeModes
        val base = if (canBypass) CLAUDE_PERMISSION_MODES else CLAUDE_PERMISSION_MODES.filterNot { it == "bypassPermissions" }

        val descriptorAllowed = session.driver?.let { d ->
            val modes = d.knownChatPermissionModes.ifEmpty { d.knownPermissionModes }
            modes.map { it.raw }.takeIf { it.isNotEmpty() }
        }
        val allowed = session.capabilities?.permissionModes?.takeIf { it.isNotEmpty() } ?: descriptorAllowed
        val filtered = if (allowed != null) base.filter { it in allowed } else base
        val current = session.permissionMode?.trim().orEmpty()
        if (current.isNotEmpty() && current !in filtered && (allowed == null || current in allowed)) {
            return (filtered + current).distinct()
        }
        return filtered.distinct()
    }

    /**
     * Whether selecting [mode] requires a >= 24 dp dead-zone and 2-step confirmation:
     * - Always true for `bypassPermissions` ("Allow everything").
     * - Also true for `auto` on non-Claude runtimes (e.g., AGY/Cursor/unknown runtimes) where `auto` can
     *   automatically degrade to `bypassPermissions` on the node.
     */
    fun requiresElevatedConfirmation(session: Session, mode: String): Boolean {
        if (mode == "bypassPermissions") return true
        if (mode == "auto" && (!session.isClaude || isCompanionDriver(session) || session.hasSource)) return true
        return false
    }

    /** Actual active running permission mode (never conflates queued `bypassPending` with active bypass). */
    fun activePermissionMode(session: Session): String =
        session.permissionMode?.trim()?.takeIf(String::isNotEmpty) ?: "default"

    /**
     * Whether Claude Code ultracode toggle is offered for [session]:
     * honors negotiated `ultracode` feature OR an observed `ultracode` value on a terminal Claude session.
     */
    fun canToggleUltracode(session: Session, features: Set<String> = emptySet()): Boolean {
        if (session.assistant || session.isArchivedAgent) return false
        if (!session.isClaude || !session.canChangeModes || session.hasSource || !session.canTerminal) return false
        return session.ultracode != null || ULTRACODE_FEATURE in features
    }

    /**
     * Effective ultracode toggle intent displayed to the user:
     * when `ultracodePending` is true, the queued state is the inverse of the observed value, so tapping again
     * sends the observed value to cancel the queued request (`docs/protocol/protocol.md`).
     */
    fun effectiveUltracodeTarget(session: Session): Boolean {
        val observed = session.ultracode == true
        return if (session.ultracodePending) !observed else observed
    }

    /** Next wire value to send when the user toggles ultracode (handles queued-toggle cancellation). */
    fun nextUltracodeWireValue(session: Session): Boolean = !effectiveUltracodeTarget(session)

    /** Selectable effort levels for [session] given the own launcher's loaded [models]. */
    fun effortOptions(session: Session, models: LauncherModels?): List<String> {
        if (session.assistant || session.isArchivedAgent) return emptyList()
        val (_, canEffort) = AgentModelPanel.switches(session)
        if (!canEffort) return emptyList()
        if (session.efforts.isNotEmpty()) return session.efforts
        val active = AgentModelPanel.sessionDisplayModel(session)
        val row = if (active == null) null else AgentModelPanel.currentModelRow(models?.models.orEmpty(), active)
        val fromRow = row?.selectableEfforts.orEmpty()
        if (fromRow.isNotEmpty()) return fromRow
        val driverEfforts = session.driver?.knownEffortLevels?.map { it.raw }.orEmpty()
        if (driverEfforts.isNotEmpty()) return driverEfforts
        return if (session.isClaude) AgentModelPanel.CLAUDE_EFFORTS else emptyList()
    }

    /** Available live speed tiers for [session]; empty on older hubs or read-only/offline sessions. */
    fun speedOptions(session: Session): List<SpeedOption> =
        if (SessionSpeed.canSwitch(session)) SessionSpeed.options(session) else emptyList()

    /** Computes [PanelData] for [session] via Persona Core [AgentModelPanel.panel]. */
    fun panelData(
        session: Session,
        modesState: SpatialAgentModesState,
        features: Set<String>,
    ): PanelData {
        val host = AgentModelPanel.modelHost(session)
        val launchers = modesState.launchersFor(session.machineId, host)
        return AgentModelPanel.panel(
            s = session,
            launchers = launchers,
            listFor = { name -> modesState.modelListFor(session.machineId, name, host) },
            features = features,
        )
    }

    /** Compact pill text for Agent Inspector & Detached Agent window header triggers. */
    fun summaryBadge(
        session: Session,
        modesState: SpatialAgentModesState,
    ): String {
        val host = AgentModelPanel.modelHost(session)
        val own = AgentModelPanel.launcher(session)
        val pill = AgentModelPanel.pill(
            s = session,
            own = modesState.modelListFor(session.machineId, own, host),
            launchers = modesState.launchersFor(session.machineId, host),
        ).setup
        val parts = buildList {
            pill.model?.takeIf(String::isNotBlank)?.let(::add)
            pill.effort?.takeIf(String::isNotBlank)?.let { add(it.replaceFirstChar(Char::uppercaseChar)) }
            pill.speed?.takeIf(String::isNotBlank)?.let { add(it.replaceFirstChar(Char::uppercaseChar)) }
        }
        return parts.joinToString(" · ")
    }

    /** Whether [row] proves an uncertain [action] went through on the Hub/node. */
    fun matchesAction(
        row: Session?,
        action: ChatAction,
        cancellingQueuedUltracode: Boolean = false,
    ): Boolean {
        if (row == null) return false
        return when (action) {
            is ChatAction.Attach -> row.attached
            is ChatAction.Modes -> modesAppliedMatch(row, action, cancellingQueuedUltracode)
            else -> false
        }
    }

    /** Computes optimistic confirmed state after HTTP 200 so immediate reversal/downgrade never hits stale equality guards. */
    fun applyConfirmedAction(
        row: Session,
        action: ChatAction,
        applied: String?,
        optimisticAuto: Boolean = false,
    ): Session = when (action) {
        is ChatAction.Attach -> row.copy(
            attached = true,
            status = if (row.agentState == AgentState.Offline) "idle" else row.status,
        )
        is ChatAction.Modes -> {
            var next = row
            action.permissionMode?.let { mode ->
                next = when {
                    mode == "bypassPermissions" && applied == ChatActionResult.APPLIED_RESTART ->
                        next.copy(bypassPending = true)
                    // Never optimistically project "auto" in Live mode because the node may have degraded it
                    // to bypassPermissions + autoDegraded=true; wait for the authoritative snapshot (Astra R3 P1-#1).
                    mode == "auto" && !optimisticAuto ->
                        next.copy(bypassPending = false)
                    else ->
                        next.copy(permissionMode = mode, bypassPending = false, autoDegraded = false)
                }
            }
            action.model?.let { model ->
                if (applied != ChatActionResult.APPLIED_RESTART) {
                    next = next.copy(model = model, requestedModel = model)
                }
            }
            action.effort?.let { effort ->
                next = next.copy(effort = effort)
            }
            action.serviceTier?.let { tier ->
                next = next.copy(serviceTier = tier)
            }
            action.ultracode?.let { enabled ->
                next = when {
                    next.ultracode == enabled && next.ultracodePending ->
                        next.copy(ultracodePending = false)
                    applied == ChatActionResult.APPLIED_NOW ->
                        next.copy(ultracode = enabled, ultracodePending = false, ultracodeLostAt = if (enabled) null else next.ultracodeLostAt)
                    else ->
                        next.copy(ultracodePending = true)
                }
            }
            if (action.dismissUltracodeLost == true) {
                next = next.copy(ultracodeLostAt = null)
            }
            next
        }
        else -> row
    }

    private fun modesAppliedMatch(
        current: Session,
        action: ChatAction.Modes,
        cancellingQueuedUltracode: Boolean = false,
    ): Boolean {
        val own = current.effectiveLauncher
        if (action.launcher != null && action.launcher != own) {
            val pending = current.pendingSwitch ?: return false
            return pending.launcher == action.launcher &&
                pending.model.orEmpty().equals(action.model.orEmpty(), ignoreCase = true) &&
                pending.effort.orEmpty() == action.effort.orEmpty()
        }
        val modelOk = action.model?.let { requested ->
            if (requested.equals(AgentModelPanel.LAUNCHER_DEFAULT_MODEL_ID, ignoreCase = true)) {
                current.requestedModel == "" || current.model.equals(requested, ignoreCase = true)
            } else {
                current.requestedModel.equals(requested, ignoreCase = true) ||
                    current.model.equals(requested, ignoreCase = true)
            }
        } != false
        val permissionOk = action.permissionMode == null ||
            (action.permissionMode == "bypassPermissions" && current.bypassPending) ||
            (action.permissionMode == "auto" && current.permissionMode == "bypassPermissions" && current.autoDegraded && !current.bypassPending) ||
            (current.permissionMode == action.permissionMode && !current.bypassPending)
        val effortOk = action.effort == null || ModelPanel.normalizeEffort(current.effort) == ModelPanel.normalizeEffort(action.effort)
        val ultracodeOk = when {
            action.ultracode == null -> true
            cancellingQueuedUltracode -> current.ultracode == action.ultracode && !current.ultracodePending
            else -> current.ultracode == action.ultracode || current.ultracodePending
        }
        val dismissLostOk = action.dismissUltracodeLost == null || current.ultracodeLostAt == null
        val speedOk = action.serviceTier == null || SessionSpeed.current(current) == SessionSpeed.speedId(action.serviceTier)
        return (action.launcher == null || current.pendingSwitch == null) &&
            modelOk && permissionOk && effortOk && ultracodeOk && dismissLostOk && speedOk
    }

    fun demoLaunchers(): List<AgentLauncher> = listOf(
        AgentLauncher(name = "claude", displayName = "Claude Code", agentType = "claude"),
        AgentLauncher(name = "codex", displayName = "Codex", agentType = "codex"),
    )

    fun demoModelsFor(launcher: String): LauncherModels = when (launcher.lowercase()) {
        "codex" -> LauncherModels(
            agent = "codex",
            models = listOf(
                AgentModel(
                    id = "gpt-5.3-codex",
                    name = "GPT-5.3 Codex",
                    isDefault = true,
                    efforts = listOf("low", "medium", "high", "xhigh"),
                    defaultEffort = "high",
                ),
                AgentModel(
                    id = "gpt-5.3-codex-mini",
                    name = "GPT-5.3 Codex Mini",
                    efforts = listOf("low", "medium", "high"),
                    defaultEffort = "medium",
                ),
            ),
        )
        else -> LauncherModels(
            agent = "claude",
            models = listOf(
                AgentModel(
                    id = "claude-opus-4-6",
                    name = "Claude Opus 4.6",
                    isDefault = true,
                    efforts = AgentModelPanel.CLAUDE_EFFORTS,
                    defaultEffort = "high",
                ),
                AgentModel(
                    id = "claude-sonnet-4-6",
                    name = "Claude Sonnet 4.6",
                    efforts = AgentModelPanel.CLAUDE_EFFORTS,
                    defaultEffort = "medium",
                ),
                AgentModel(
                    id = "claude-haiku-4-5",
                    name = "Claude Haiku 4.5",
                    efforts = listOf("low", "medium", "high"),
                    defaultEffort = "medium",
                ),
            ),
        )
    }
}

/**
 * Native Agent session mode control coordinator for PICO Space Pro (Wave 15).
 * Owns per-machine launcher/model catalog caching (route-failover aware + per-key sequence fenced),
 * per-session `HttpChatActions` isolation (preventing cross-mutation uncertainty drift), strict `hubGen`
 * fencing, busy revalidation before dispatch, partial multi-step reporting, and Demo mode parity.
 */
internal class SpatialAgentModesCoordinator(
    private val hubStorageLock: Any,
    private val state: MutableStateFlow<SpatialUiState>,
    private val defaultScope: CoroutineScope,
    private val currentGenLocked: () -> Long,
    private val activeScopeLocked: () -> CoroutineScope?,
    private val activeLiveConnectionLocked: () -> OkHttpHubConnection?,
    private val activeDemoHubLocked: () -> DemoHub?,
    private val activeHubScopeLocked: () -> HubScope?,
    private val activeTokenLocked: () -> String?,
    private val activeHubUrlLocked: () -> String?,
    private val isCurrentHubGen: (Long) -> Boolean,
    private val onRequestSnapshotRefresh: (expectedHubGen: Long, onComplete: ((Boolean) -> Unit)?) -> Unit,
    private val isPreservedStubLocked: (SessionKey) -> Boolean = { false },
) {
    internal var chatActionsOverride: ChatActions? = null
    internal var creationServiceOverride: AgentCreationService? = null

    /** Per-session `HttpChatActions` so snapshot-confirmed clears never leave stale private `uncertain` state. */
    private var cachedChatActionsGen: Long = -1L
    private val chatActionsBySession = HashMap<SessionKey, ChatActions>()
    private var cachedCreationGen: Long = -1L
    private var cachedCreationUrl: String? = null
    private var cachedCreationService: AgentCreationService? = null

    private data class ExpectedUncertainMode(
        val sessionKey: SessionKey,
        val action: ChatAction,
        val cancellingQueuedUltracode: Boolean = false,
        val hadRemainingSteps: Boolean = false,
    )

    private var catalogEpoch: Long = 0L
    private val launcherRequestSeq = HashMap<String, Long>()
    private val modelRequestSeq = HashMap<String, Long>()
    private val launcherJobs = HashMap<String, Job>()
    private val modelJobs = HashMap<String, Job>()
    private val activeMutationJobs = HashMap<SessionKey, Job>()
    private val expectedUncertain = HashMap<String, ExpectedUncertainMode>()
    private val unreconciledPermissionBySession = HashMap<SessionKey, String>()
    private val queuedUltracodeTargetBySession = HashMap<SessionKey, Boolean>()
    private var authoritativeSessionsSeq: Long = 0L
    private var completeSnapshotAuthSeq: Long = 0L
    private val machineAuthSeq = HashMap<String, Long>()
    private val sessionAuthSeq = HashMap<SessionKey, Long>()

    private fun latestAuthSeqForLocked(key: SessionKey): Long =
        maxOf(completeSnapshotAuthSeq, machineAuthSeq[key.machineId] ?: 0L, sessionAuthSeq[key] ?: 0L)

    /** Cancels all in-flight catalog/mode jobs and resets internal reconciliation state. Caller MUST hold [hubStorageLock]. */
    fun clearLocked() {
        catalogEpoch += 1L
        launcherRequestSeq.clear()
        modelRequestSeq.clear()
        launcherJobs.values.forEach { it.cancel() }
        launcherJobs.clear()
        modelJobs.values.forEach { it.cancel() }
        modelJobs.clear()
        activeMutationJobs.values.forEach { it.cancel() }
        activeMutationJobs.clear()
        expectedUncertain.clear()
        unreconciledPermissionBySession.clear()
        queuedUltracodeTargetBySession.clear()
        authoritativeSessionsSeq = 0L
        completeSnapshotAuthSeq = 0L
        machineAuthSeq.clear()
        sessionAuthSeq.clear()
        cachedChatActionsGen = -1L
        chatActionsBySession.clear()
        cachedCreationGen = -1L
        cachedCreationUrl = null
        cachedCreationService = null
    }

    private fun invalidateCatalogForRouteLocked() {
        catalogEpoch += 1L
        launcherJobs.values.forEach { it.cancel() }
        launcherJobs.clear()
        modelJobs.values.forEach { it.cancel() }
        modelJobs.clear()
        cachedCreationGen = -1L
        cachedCreationUrl = null
        cachedCreationService = null
        state.update { current ->
            val am = current.agentModes
            val clearedModels = am.modelsByLauncherKey.mapValues { (_, list) ->
                if (list.loading) list.copy(loading = false) else list
            }
            if (am.launchersLoadingMachines.isEmpty() && clearedModels == am.modelsByLauncherKey) {
                current
            } else {
                current.copy(
                    agentModes = am.copy(
                        launchersLoadingMachines = emptySet(),
                        modelsByLauncherKey = clearedModels,
                    ),
                )
            }
        }
    }

    /**
     * Invalidates cached creation service & cancels any in-flight catalog requests targeting an obsolete
     * Hub endpoint when route failover occurs (Astra R2/R3 P2-#8). Caller MUST hold [hubStorageLock].
     */
    fun onHubRouteChangedLocked(hubGen: Long, newUrl: String) {
        if (!isCurrentHubGen(hubGen) || newUrl.isBlank()) return
        if (cachedCreationGen == hubGen && cachedCreationUrl == newUrl) return
        invalidateCatalogForRouteLocked()
    }

    private fun isDemoModeLocked(): Boolean =
        activeDemoHubLocked() != null &&
            activeLiveConnectionLocked() == null &&
            chatActionsOverride == null &&
            creationServiceOverride == null

    private fun activeChatActionsLocked(hubGen: Long, sessionKey: SessionKey): ChatActions? {
        chatActionsOverride?.let { return it }
        if (cachedChatActionsGen != hubGen) {
            chatActionsBySession.clear()
            cachedChatActionsGen = hubGen
        }
        chatActionsBySession[sessionKey]?.let { return it }
        val conn = activeLiveConnectionLocked() ?: return null
        val created = HttpChatActions(conn)
        chatActionsBySession[sessionKey] = created
        return created
    }

    private fun activeCreationServiceLocked(hubGen: Long): AgentCreationService? {
        creationServiceOverride?.let { return it }
        val conn = activeLiveConnectionLocked() ?: return null
        val scope = activeHubScopeLocked()?.hubId?.takeIf(String::isNotBlank) ?: return null
        val token = activeTokenLocked()?.takeIf(String::isNotBlank) ?: return null
        val url = (conn.route.value?.endpoint?.url ?: activeHubUrlLocked())?.takeIf(String::isNotBlank) ?: return null
        // Recreate on route failover or generation change and cancel any obsolete catalog jobs immediately
        // even if routeStateJob has not yet collected the StateFlow update (Astra R3 P2-#8).
        if (cachedCreationGen == hubGen && cachedCreationUrl == url && cachedCreationService != null) {
            return cachedCreationService
        }
        if (cachedCreationUrl != null && cachedCreationUrl != url) {
            invalidateCatalogForRouteLocked()
        }
        val created = HttpAgentCreationService(
            scope = scope,
            baseUrl = url,
            token = token,
            client = conn.http.client,
            isCurrent = { isCurrentHubGen(hubGen) },
        )
        cachedCreationGen = hubGen
        cachedCreationUrl = url
        cachedCreationService = created
        return created
    }

    /**
     * Reconciles uncertain mode/attach locks against authoritative Hub session rows, upgrades queued
     * ultracode receipts once confirmed, clears unreconciled permission overrides, and resets per-session
     * `HttpChatActions` once a session's pending uncertain entry is authoritatively confirmed.
     * Caller MUST hold [hubStorageLock].
     */
    fun reconcileSessionsLocked(
        incoming: List<Session>,
        complete: Boolean,
        machineId: String? = null,
    ) {
        if (isDemoModeLocked()) return
        authoritativeSessionsSeq += 1L
        val currentSeq = authoritativeSessionsSeq
        if (complete) {
            completeSnapshotAuthSeq = currentSeq
        } else if (machineId != null) {
            machineAuthSeq[machineId] = currentSeq
        }
        val byKey = incoming.associateBy { it.key }
        byKey.keys.forEach { sessionAuthSeq[it] = currentSeq }

        fun authoritativeFor(key: SessionKey): Boolean =
            complete || (machineId != null && key.machineId == machineId) || key in byKey

        // Clear unreconciled permission tracking once an authoritative snapshot covers that session.
        if (unreconciledPermissionBySession.isNotEmpty()) {
            val permIter = unreconciledPermissionBySession.keys.iterator()
            while (permIter.hasNext()) {
                if (authoritativeFor(permIter.next())) permIter.remove()
            }
        }

        // Upgrade queued Ultracode feedback to APPLIED_NOW ONLY when authoritative row confirms the requested target
        // with ultracodePending=false; drop stale queued feedback if observed value contradicts target (Astra R4 P2).
        val upgradedQueuedKeys = HashSet<SessionKey>()
        val contradictedQueuedKeys = HashSet<SessionKey>()
        state.value.agentModes.feedbackBySession.entries.forEach { (key, fb) ->
            if (fb.applied != SpatialAgentModesModel.APPLIED_QUEUED) return@forEach
            val row = byKey[key] ?: return@forEach
            if (!row.ultracodePending) {
                val target = queuedUltracodeTargetBySession.remove(key)
                if (target != null && row.ultracode == target) {
                    upgradedQueuedKeys += key
                } else {
                    contradictedQueuedKeys += key
                }
            }
        }

        val resolvedEntries = if (expectedUncertain.isEmpty()) {
            emptyMap()
        } else {
            expectedUncertain.filter { (_, entry) ->
                authoritativeFor(entry.sessionKey) && SpatialAgentModesModel.matchesAction(
                    row = byKey[entry.sessionKey],
                    action = entry.action,
                    cancellingQueuedUltracode = entry.cancellingQueuedUltracode,
                )
            }
        }
        if (resolvedEntries.isEmpty() && upgradedQueuedKeys.isEmpty() && contradictedQueuedKeys.isEmpty()) return

        val resolvedKeys = resolvedEntries.keys.toSet()
        val resolvedSessions = resolvedEntries.values.map { it.sessionKey }.toSet()
        val sessionsKeepingPartial = resolvedEntries.values
            .filter { it.hadRemainingSteps }
            .map { it.sessionKey }
            .toSet()
        expectedUncertain.keys.removeAll(resolvedKeys)
        // Drop per-session HttpChatActions instance once no uncertain actions remain for that session so
        // HttpChatActions' private uncertain map can never mismatch a subsequent mutation (Astra P1-#3).
        resolvedSessions.forEach { key ->
            if (expectedUncertain.values.none { it.sessionKey == key }) {
                chatActionsBySession.remove(key)
            }
        }
        state.update { current ->
            val am = current.agentModes
            val nextUncertain = am.uncertainOperations - resolvedKeys
            val nextErrors = am.errorsBySession.filterNot { (errKey, errCode) ->
                errCode == SpatialAgentModesModel.UNCERTAIN_ERROR_CODE &&
                    nextUncertain.none { it.endsWith(":${errKey.path}") }
            }
            // Keep partial-execution notice when an earlier step resolved while subsequent steps were never dispatched (Astra R2 P2-#6).
            val nextPartial = am.partialNoticeBySession - (resolvedSessions - sessionsKeepingPartial)
            val nextFeedback = if (upgradedQueuedKeys.isEmpty() && contradictedQueuedKeys.isEmpty()) {
                am.feedbackBySession
            } else {
                am.feedbackBySession.toMutableMap().apply {
                    upgradedQueuedKeys.forEach { key ->
                        this[key]?.let { existing ->
                            if (existing.applied == SpatialAgentModesModel.APPLIED_QUEUED) {
                                this[key] = existing.copy(applied = ChatActionResult.APPLIED_NOW)
                            }
                        }
                    }
                    contradictedQueuedKeys.forEach { key ->
                        if (this[key]?.applied == SpatialAgentModesModel.APPLIED_QUEUED) {
                            remove(key)
                        }
                    }
                }
            }
            current.copy(
                agentModes = am.copy(
                    uncertainOperations = nextUncertain,
                    errorsBySession = nextErrors,
                    partialNoticeBySession = nextPartial,
                    feedbackBySession = nextFeedback,
                ),
            )
        }
    }

    /** Lazily hydrates launchers and own-launcher model list for [sessionKey] when opening the modes tray. */
    fun prepareForSession(sessionKey: SessionKey, forceRefresh: Boolean = false) {
        val hubGen: Long
        val epoch: Long
        val session: Session
        val host: String?
        val ownLauncher: String
        val catalogKey: String
        val modelKey: String
        val service: AgentCreationService?
        val activeScope: CoroutineScope
        val shouldFetchLaunchers: Boolean
        val shouldFetchModels: Boolean
        val launcherSeq: Long
        val modelSeq: Long
        synchronized(hubStorageLock) {
            hubGen = currentGenLocked()
            val ui = state.value
            session = ui.sessions.firstOrNull { it.key == sessionKey } ?: return
            if (!SpatialAgentModesModel.isModePanelAvailable(session, ui.hubFeatures, isPreservedStubLocked(sessionKey))) return
            host = AgentModelPanel.modelHost(session)
            ownLauncher = AgentModelPanel.launcher(session)
            catalogKey = SpatialAgentModesModel.machineCatalogKey(session.machineId, host)
            modelKey = SpatialAgentModesModel.launcherModelKey(session.machineId, ownLauncher, host)

            if (isDemoModeLocked()) {
                val launchers = SpatialAgentModesModel.demoLaunchers()
                val demoModels = launchers.associate { l ->
                    SpatialAgentModesModel.launcherModelKey(session.machineId, l.name, host) to ModelList(
                        read = true,
                        list = SpatialAgentModesModel.demoModelsFor(l.name),
                    )
                }
                state.update { current ->
                    current.copy(
                        agentModes = current.agentModes.copy(
                            launchersByMachine = current.agentModes.launchersByMachine + (catalogKey to launchers),
                            launchersLoadingMachines = current.agentModes.launchersLoadingMachines - catalogKey,
                            launchersErrorByMachine = current.agentModes.launchersErrorByMachine - catalogKey,
                            modelsByLauncherKey = current.agentModes.modelsByLauncherKey + demoModels,
                        ),
                    )
                }
                return
            }

            service = activeCreationServiceLocked(hubGen)
            if (service == null) return
            epoch = catalogEpoch
            activeScope = activeScopeLocked() ?: defaultScope
            val freshUi = state.value

            val existingLaunchers = freshUi.agentModes.launchersByMachine[catalogKey]
            shouldFetchLaunchers = (forceRefresh || existingLaunchers == null) &&
                (forceRefresh || launcherJobs[catalogKey]?.isActive != true)
            val existingModels = freshUi.agentModes.modelsByLauncherKey[modelKey]
            shouldFetchModels = (forceRefresh || existingModels == null || (!existingModels.read && !existingModels.loading)) &&
                (forceRefresh || modelJobs[modelKey]?.isActive != true)

            if (shouldFetchLaunchers) {
                launcherJobs.remove(catalogKey)?.cancel()
                launcherSeq = (launcherRequestSeq[catalogKey] ?: 0L) + 1L
                launcherRequestSeq[catalogKey] = launcherSeq
            } else {
                launcherSeq = launcherRequestSeq[catalogKey] ?: 0L
            }
            if (shouldFetchModels) {
                modelJobs.remove(modelKey)?.cancel()
                modelSeq = (modelRequestSeq[modelKey] ?: 0L) + 1L
                modelRequestSeq[modelKey] = modelSeq
            } else {
                modelSeq = modelRequestSeq[modelKey] ?: 0L
            }

            if (shouldFetchLaunchers || shouldFetchModels) {
                state.update { current ->
                    val am = current.agentModes
                    current.copy(
                        agentModes = am.copy(
                            launchersLoadingMachines = if (shouldFetchLaunchers) am.launchersLoadingMachines + catalogKey else am.launchersLoadingMachines,
                            launchersErrorByMachine = if (shouldFetchLaunchers) am.launchersErrorByMachine - catalogKey else am.launchersErrorByMachine,
                            modelsByLauncherKey = if (shouldFetchModels) {
                                am.modelsByLauncherKey + (modelKey to (am.modelsByLauncherKey[modelKey] ?: ModelList()).copy(loading = true, error = null))
                            } else {
                                am.modelsByLauncherKey
                            },
                        ),
                    )
                }
            }
        }

        val liveService = service ?: return
        if (shouldFetchLaunchers) {
            val job = activeScope.launch {
                val result = runCatching { liveService.launcherList(session.machineId, host).launchers }
                val err = result.exceptionOrNull()
                if (err is CancellationException) throw err
                synchronized(hubStorageLock) {
                    if (!isCurrentHubGen(hubGen) || catalogEpoch != epoch || launcherRequestSeq[catalogKey] != launcherSeq) {
                        return@launch
                    }
                    launcherJobs.remove(catalogKey)
                    state.update { current ->
                        val am = current.agentModes
                        if (result.isSuccess) {
                            current.copy(
                                agentModes = am.copy(
                                    launchersByMachine = am.launchersByMachine + (catalogKey to result.getOrThrow()),
                                    launchersLoadingMachines = am.launchersLoadingMachines - catalogKey,
                                    launchersErrorByMachine = am.launchersErrorByMachine - catalogKey,
                                ),
                            )
                        } else {
                            current.copy(
                                agentModes = am.copy(
                                    launchersLoadingMachines = am.launchersLoadingMachines - catalogKey,
                                    launchersErrorByMachine = am.launchersErrorByMachine + (
                                        catalogKey to SpatialErrorFormatting.formatUserFacingError(err!!, current.selectedLanguageTag)
                                    ),
                                ),
                            )
                        }
                    }
                }
            }
            synchronized(hubStorageLock) {
                if (isCurrentHubGen(hubGen) && catalogEpoch == epoch && launcherRequestSeq[catalogKey] == launcherSeq && job.isActive) {
                    launcherJobs[catalogKey] = job
                } else if (!isCurrentHubGen(hubGen) || catalogEpoch != epoch || launcherRequestSeq[catalogKey] != launcherSeq) {
                    job.cancel()
                }
            }
        }

        if (shouldFetchModels) {
            val job = activeScope.launch {
                val result = runCatching {
                    liveService.launcherModels(session.machineId, ownLauncher, refresh = forceRefresh, host = host)
                }
                val err = result.exceptionOrNull()
                if (err is CancellationException) throw err
                synchronized(hubStorageLock) {
                    if (!isCurrentHubGen(hubGen) || catalogEpoch != epoch || modelRequestSeq[modelKey] != modelSeq) {
                        return@launch
                    }
                    modelJobs.remove(modelKey)
                    state.update { current ->
                        val am = current.agentModes
                        val updated = if (result.isSuccess) {
                            ModelList(read = true, list = result.getOrThrow(), loading = false, error = null)
                        } else {
                            val previous = am.modelsByLauncherKey[modelKey]
                            ModelList(
                                read = previous?.read == true,
                                list = previous?.list,
                                loading = false,
                                error = SpatialErrorFormatting.formatUserFacingError(err!!, current.selectedLanguageTag),
                            )
                        }
                        current.copy(
                            agentModes = am.copy(
                                modelsByLauncherKey = am.modelsByLauncherKey + (modelKey to updated),
                            ),
                        )
                    }
                }
            }
            synchronized(hubStorageLock) {
                if (isCurrentHubGen(hubGen) && catalogEpoch == epoch && modelRequestSeq[modelKey] == modelSeq && job.isActive) {
                    modelJobs[modelKey] = job
                } else if (!isCurrentHubGen(hubGen) || catalogEpoch != epoch || modelRequestSeq[modelKey] != modelSeq) {
                    job.cancel()
                }
            }
        }
    }

    fun setPermissionMode(sessionKey: SessionKey, mode: String, expectedHubGen: Long? = null) {
        val clean = mode.trim()
        if (clean.isEmpty()) return
        val session = synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            if (isPreservedStubLocked(sessionKey)) return
            val row = state.value.sessions.firstOrNull { it.key == sessionKey } ?: return
            val allowed = SpatialAgentModesModel.permissionModeOptions(row)
            if (clean !in allowed) return
            // Never block an immediate downgrade or cancellation of a queued bypass restart or unreconciled Auto change (Astra R3 P1-#1/#3).
            if (SpatialAgentModesModel.activePermissionMode(row) == clean &&
                !row.bypassPending &&
                unreconciledPermissionBySession[sessionKey] == null
            ) return
            row
        }
        val demoApplied = when {
            session.stoppedClaudeModes -> ChatActionResult.APPLIED_RESUME
            clean == "bypassPermissions" && SpatialAgentModesModel.bypassRestarts(session) -> ChatActionResult.APPLIED_RESTART
            else -> ChatActionResult.APPLIED_NOW
        }
        executeModeSteps(
            sessionKey = sessionKey,
            op = SpatialAgentModesModel.OP_MODES,
            expectedHubGen = expectedHubGen,
            buildStepsLocked = { listOf(ChatAction.Modes(permissionMode = clean)) },
            demoApply = { row ->
                SpatialAgentModesModel.applyConfirmedAction(
                    row = row,
                    action = ChatAction.Modes(permissionMode = clean),
                    applied = demoApplied,
                    optimisticAuto = true,
                )
            },
            demoApplied = demoApplied,
        )
    }

    fun setModelAndEffort(sessionKey: SessionKey, modelId: String, effort: String?, expectedHubGen: Long? = null) {
        val cleanModel = modelId.trim()
        if (cleanModel.isEmpty()) return
        var demoPlan: List<ModeStep> = emptyList()
        var demoStopped = false
        executeModeSteps(
            sessionKey = sessionKey,
            op = SpatialAgentModesModel.OP_MODES,
            expectedHubGen = expectedHubGen,
            buildStepsLocked = { row ->
                val ui = state.value
                val host = AgentModelPanel.modelHost(row)
                val own = AgentModelPanel.launcher(row)
                val config = PanelConfig(provider = own, model = cleanModel, effort = effort)
                val steps = AgentModelPanel.pickPlan(
                    s = row,
                    config = config,
                    listFor = { name -> ui.agentModes.modelListFor(row.machineId, name, host).list },
                    features = ui.hubFeatures,
                    providers = ui.agentModes.launchersFor(row.machineId, host),
                ) ?: return@executeModeSteps null
                if (steps.isEmpty()) return@executeModeSteps emptyList()
                val needsModelSwitch = steps.any { it is ModeStep.Model || it is ModeStep.Launcher }
                if (needsModelSwitch && (!AgentModelPanel.canSwitchModel(row) || AgentModelPanel.busy(row) != null)) {
                    return@executeModeSteps null
                }
                demoPlan = steps
                demoStopped = row.stoppedClaudeModes
                steps.map { step ->
                    when (step) {
                        is ModeStep.Model -> ChatAction.Modes(model = step.model)
                        is ModeStep.Effort -> ChatAction.Modes(effort = step.effort)
                        is ModeStep.Speed -> ChatAction.Modes(serviceTier = step.serviceTier)
                        is ModeStep.Launcher -> ChatAction.Modes(
                            launcher = step.launcher,
                            from = step.from,
                            model = step.model,
                            effort = step.effort,
                        )
                    }
                }
            },
            demoApply = { row ->
                var updated = row
                demoPlan.forEach { step ->
                    updated = when (step) {
                        is ModeStep.Model -> updated.copy(model = step.model, requestedModel = step.model)
                        is ModeStep.Effort -> updated.copy(effort = step.effort)
                        is ModeStep.Speed -> updated.copy(serviceTier = step.serviceTier)
                        is ModeStep.Launcher -> updated.copy(launcher = step.launcher)
                    }
                }
                updated
            },
            demoApplied = if (demoStopped) ChatActionResult.APPLIED_RESUME else ChatActionResult.APPLIED_NOW,
        )
    }

    fun setEffortOnly(sessionKey: SessionKey, effort: String, expectedHubGen: Long? = null) {
        val clean = ModelPanel.normalizeEffort(effort) ?: return
        var demoStopped = false
        executeModeSteps(
            sessionKey = sessionKey,
            op = SpatialAgentModesModel.OP_MODES,
            expectedHubGen = expectedHubGen,
            buildStepsLocked = { row ->
                val ui = state.value
                val host = AgentModelPanel.modelHost(row)
                val own = AgentModelPanel.launcher(row)
                val allowed = SpatialAgentModesModel.effortOptions(row, ui.agentModes.modelListFor(row.machineId, own, host).list)
                if (clean !in allowed) return@executeModeSteps null
                if (ModelPanel.normalizeEffort(row.effort) == clean) return@executeModeSteps emptyList()
                demoStopped = row.stoppedClaudeModes
                listOf(ChatAction.Modes(effort = clean))
            },
            demoApply = { row -> row.copy(effort = clean) },
            demoApplied = if (demoStopped) ChatActionResult.APPLIED_RESUME else ChatActionResult.APPLIED_NOW,
        )
    }

    fun setSpeedTier(sessionKey: SessionKey, speedId: String, expectedHubGen: Long? = null) {
        var resolvedTier = ""
        executeModeSteps(
            sessionKey = sessionKey,
            op = SpatialAgentModesModel.OP_MODES,
            expectedHubGen = expectedHubGen,
            buildStepsLocked = { row ->
                val step = SessionSpeed.step(row, speedId) ?: return@executeModeSteps null
                resolvedTier = step.serviceTier
                listOf(ChatAction.Modes(serviceTier = step.serviceTier))
            },
            demoApply = { row -> row.copy(serviceTier = resolvedTier) },
            demoApplied = ChatActionResult.APPLIED_NOW,
        )
    }

    fun setUltracode(sessionKey: SessionKey, enabled: Boolean, expectedHubGen: Long? = null) {
        executeModeSteps(
            sessionKey = sessionKey,
            op = SpatialAgentModesModel.OP_MODES,
            expectedHubGen = expectedHubGen,
            buildStepsLocked = { row ->
                if (!SpatialAgentModesModel.canToggleUltracode(row, state.value.hubFeatures)) return@executeModeSteps null
                // Allow sending the observed value while `ultracodePending` is true to cancel a queued toggle (Astra P2-#7).
                if (row.ultracode == enabled && !row.ultracodePending) return@executeModeSteps emptyList()
                listOf(ChatAction.Modes(ultracode = enabled))
            },
            demoApply = { row ->
                SpatialAgentModesModel.applyConfirmedAction(row, ChatAction.Modes(ultracode = enabled), ChatActionResult.APPLIED_NOW)
            },
            demoApplied = ChatActionResult.APPLIED_NOW,
        )
    }

    fun dismissUltracodeLost(sessionKey: SessionKey, expectedHubGen: Long? = null) {
        executeModeSteps(
            sessionKey = sessionKey,
            op = SpatialAgentModesModel.OP_MODES,
            expectedHubGen = expectedHubGen,
            buildStepsLocked = { row ->
                if (row.ultracodeLostAt == null) return@executeModeSteps null
                listOf(ChatAction.Modes(dismissUltracodeLost = true))
            },
            demoApply = { row -> row.copy(ultracodeLostAt = null) },
            demoApplied = SpatialAgentModesModel.APPLIED_DISMISSED,
        )
    }

    fun attachSession(sessionKey: SessionKey, expectedHubGen: Long? = null) {
        executeModeSteps(
            sessionKey = sessionKey,
            op = SpatialAgentModesModel.OP_ATTACH,
            expectedHubGen = expectedHubGen,
            buildStepsLocked = { row ->
                if (!row.canAttach) return@executeModeSteps null
                listOf(ChatAction.Attach)
            },
            demoApply = { row -> SpatialAgentModesModel.applyConfirmedAction(row, ChatAction.Attach, SpatialAgentModesModel.APPLIED_ATTACHED) },
            demoApplied = SpatialAgentModesModel.APPLIED_ATTACHED,
        )
    }

    /**
     * Explicit user verification after an ambiguous mode/attach write: calls `chatActions.verify(...)`
     * and requests a live snapshot refresh; unlocks ONLY when verified confirmed, and preserves
     * `APPLIED_RESTART` feedback when a queued bypass restart remains pending (Astra P2-#8).
     */
    fun verifyUncertainModeChange(sessionKey: SessionKey) {
        val hubGen: Long
        val session: Session
        val actionsApi: ChatActions?
        val activeScope: CoroutineScope
        val entriesToVerify: List<Pair<String, ExpectedUncertainMode>>
        synchronized(hubStorageLock) {
            hubGen = currentGenLocked()
            val ui = state.value
            if (sessionKey in ui.agentModes.busySessionKeys) return
            session = ui.sessions.firstOrNull { it.key == sessionKey } ?: return
            entriesToVerify = expectedUncertain.entries
                .filter { it.value.sessionKey == sessionKey }
                .map { it.key to it.value }
            if (entriesToVerify.isEmpty()) {
                onRequestSnapshotRefresh(hubGen, null)
                return
            }
            actionsApi = activeChatActionsLocked(hubGen, sessionKey)
            if (actionsApi == null) {
                onRequestSnapshotRefresh(hubGen, null)
                return
            }
            activeScope = activeScopeLocked() ?: defaultScope
            state.update { current ->
                current.copy(
                    agentModes = current.agentModes.copy(
                        busySessionKeys = current.agentModes.busySessionKeys + sessionKey,
                    ),
                )
            }
        }
        val liveActions = actionsApi ?: return
        val job = activeScope.launch {
            val verifiedOpKeys = HashSet<String>()
            val verifiedEntries = mutableListOf<ExpectedUncertainMode>()
            for ((opKey, entry) in entriesToVerify) {
                // HttpChatActions.verify accepts ultracodePending==true as confirmed (HttpChatActions.kt:643), so
                // queued-ultracode cancellations MUST reconcile exclusively via authoritative snapshot refresh (Astra R3 P2-#4).
                if (entry.cancellingQueuedUltracode) continue
                val outcome = runCatching { liveActions.verify(session, entry.action) }
                val err = outcome.exceptionOrNull()
                if (err is CancellationException) throw err
                if (outcome.getOrNull()?.isDone == true) {
                    verifiedOpKeys += opKey
                    verifiedEntries += entry
                }
            }
            synchronized(hubStorageLock) {
                if (!isCurrentHubGen(hubGen)) return@launch
                activeMutationJobs.remove(sessionKey)
                expectedUncertain.keys.removeAll(verifiedOpKeys)
                if (expectedUncertain.values.none { it.sessionKey == sessionKey }) {
                    chatActionsBySession.remove(sessionKey)
                }
                val keepPartialNotice = verifiedEntries.any { it.hadRemainingSteps }
                state.update { current ->
                    val am = current.agentModes
                    val currentRow = current.sessions.firstOrNull { it.key == sessionKey }
                    val nextUncertain = am.uncertainOperations - verifiedOpKeys
                    val stillUncertain = nextUncertain.any { it.endsWith(":${sessionKey.path}") }
                    val nextErrors = if (!stillUncertain && am.errorsBySession[sessionKey] == SpatialAgentModesModel.UNCERTAIN_ERROR_CODE) {
                        am.errorsBySession - sessionKey
                    } else {
                        am.errorsBySession
                    }
                    val verifiedBypassEntry = verifiedEntries.any {
                        it.action is ChatAction.Modes && it.action.permissionMode == "bypassPermissions"
                    }
                    val verifiedUltracodeEntry = verifiedEntries.firstOrNull {
                        it.action is ChatAction.Modes && it.action.ultracode != null && !it.cancellingQueuedUltracode
                    }
                    val verifiedUltracodeTarget = (verifiedUltracodeEntry?.action as? ChatAction.Modes)?.ultracode
                    val bypassWillRestart = verifiedBypassEntry && currentRow != null && (
                        currentRow.bypassPending ||
                            (SpatialAgentModesModel.bypassRestarts(currentRow) && currentRow.permissionMode != "bypassPermissions")
                        )
                    val ultracodeStillPending = verifiedUltracodeTarget != null &&
                        (currentRow == null || currentRow.ultracodePending || currentRow.ultracode != verifiedUltracodeTarget)
                    val verifiedApplied = when {
                        bypassWillRestart -> ChatActionResult.APPLIED_RESTART
                        currentRow?.stoppedClaudeModes == true -> ChatActionResult.APPLIED_RESUME
                        ultracodeStillPending -> SpatialAgentModesModel.APPLIED_QUEUED
                        else -> ChatActionResult.APPLIED_NOW
                    }
                    if (verifiedApplied == SpatialAgentModesModel.APPLIED_QUEUED && verifiedUltracodeTarget != null) {
                        queuedUltracodeTargetBySession[sessionKey] = verifiedUltracodeTarget
                    } else if (verifiedOpKeys.isNotEmpty()) {
                        queuedUltracodeTargetBySession.remove(sessionKey)
                    }
                    // Project verified action whenever local row still does not match (even if an intervening stale
                    // snapshot arrived during verify), and track unreconciled permission so immediate downgrades work (Astra R3 P1-#3).
                    val nextSessions = if (verifiedEntries.isNotEmpty() && currentRow != null) {
                        val projected = verifiedEntries.fold(currentRow) { acc, entry ->
                            (entry.action as? ChatAction.Modes)?.permissionMode?.let {
                                unreconciledPermissionBySession[sessionKey] = it
                            }
                            if (SpatialAgentModesModel.matchesAction(acc, entry.action, entry.cancellingQueuedUltracode)) {
                                acc
                            } else {
                                SpatialAgentModesModel.applyConfirmedAction(acc, entry.action, verifiedApplied)
                            }
                        }
                        current.sessions.map { if (it.key == sessionKey) projected else it }
                    } else {
                        current.sessions
                    }
                    // Only clear partialNoticeBySession when verification actually resolved entries without remaining steps (Astra R3 P2-#6).
                    val updated = am.copy(
                        busySessionKeys = am.busySessionKeys - sessionKey,
                        uncertainOperations = nextUncertain,
                        errorsBySession = nextErrors,
                        partialNoticeBySession = if (verifiedEntries.isNotEmpty() && !stillUncertain && !keepPartialNotice) {
                            am.partialNoticeBySession - sessionKey
                        } else {
                            am.partialNoticeBySession
                        },
                    )
                    current.copy(
                        sessions = nextSessions,
                        agentModes = if (!stillUncertain && verifiedOpKeys.isNotEmpty()) {
                            updated.withSessionFeedback(
                                key = sessionKey,
                                applied = verifiedApplied,
                                preservePartialNotice = keepPartialNotice,
                            )
                        } else {
                            updated
                        },
                    )
                }
            }
            onRequestSnapshotRefresh(hubGen, null)
        }
        registerMutationJob(hubGen, sessionKey, job)
    }

    fun dismissError(sessionKey: SessionKey) {
        synchronized(hubStorageLock) {
            state.update { current ->
                current.copy(
                    agentModes = current.agentModes.copy(
                        errorsBySession = current.agentModes.errorsBySession - sessionKey,
                        partialNoticeBySession = current.agentModes.partialNoticeBySession - sessionKey,
                    ),
                )
            }
        }
    }

    private fun executeModeSteps(
        sessionKey: SessionKey,
        op: String,
        expectedHubGen: Long? = null,
        buildStepsLocked: (Session) -> List<ChatAction>?,
        demoApply: (Session) -> Session,
        demoApplied: String,
    ) {
        val hubGen: Long
        val steps: List<ChatAction>
        val actionsApi: ChatActions?
        val activeScope: CoroutineScope
        val opKey = SpatialAgentModesModel.operationKey(op, sessionKey)
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            hubGen = currentGenLocked()
            val ui = state.value
            if (isPreservedStubLocked(sessionKey)) return
            val session = ui.sessions.firstOrNull { it.key == sessionKey } ?: return
            if (session.assistant || session.isArchivedAgent) return
            if (sessionKey in ui.agentModes.busySessionKeys) return
            if (opKey in ui.agentModes.uncertainOperations) {
                state.update { current ->
                    current.copy(
                        agentModes = current.agentModes.withSessionError(
                            sessionKey,
                            SpatialAgentModesModel.UNCERTAIN_ERROR_CODE,
                        ),
                    )
                }
                return
            }
            val built = buildStepsLocked(session) ?: return
            if (built.isEmpty()) return
            steps = built
            if (isDemoModeLocked()) {
                state.update { current ->
                    current.copy(
                        sessions = current.sessions.map { if (it.key == sessionKey) demoApply(it) else it },
                        agentModes = current.agentModes.withSessionFeedback(sessionKey, demoApplied),
                    )
                }
                return
            }
            actionsApi = activeChatActionsLocked(hubGen, sessionKey) ?: return
            activeScope = activeScopeLocked() ?: defaultScope
            state.update { current ->
                val am = current.agentModes
                current.copy(
                    agentModes = am.copy(
                        busySessionKeys = am.busySessionKeys + sessionKey,
                        errorsBySession = am.errorsBySession - sessionKey,
                        partialNoticeBySession = am.partialNoticeBySession - sessionKey,
                    ),
                )
            }
        }
        val liveActions = actionsApi ?: return
        val job = activeScope.launch {
            var lastApplied: String? = null
            var failedReason: String? = null
            var uncertainAction: ChatAction? = null
            var uncertainCancellingUltracode = false
            var uncertainStepStartSeq = 0L
            var completedCount = 0
            val languageTag = synchronized(hubStorageLock) { state.value.selectedLanguageTag }

            for (action in steps) {
                var stepStartAuthSeq = 0L
                var stepCancellingUltracode = false
                // Revalidate live session eligibility & busy state before EVERY step (Astra P2-#9, R2 P1-#2).
                val freshSession = synchronized(hubStorageLock) {
                    if (!isCurrentHubGen(hubGen)) return@launch
                    val ui = state.value
                    val row = ui.sessions.firstOrNull { it.key == sessionKey }
                    if (row == null || row.assistant || row.isArchivedAgent || isPreservedStubLocked(sessionKey)) {
                        failedReason = SpatialAgentModesModel.BUSY_ERROR_CODE
                        return@synchronized null
                    }
                    when (action) {
                        is ChatAction.Attach -> {
                            if (!row.canAttach) {
                                failedReason = SpatialAgentModesModel.BUSY_ERROR_CODE
                                return@synchronized null
                            }
                        }
                        is ChatAction.Modes -> {
                            if (action.permissionMode != null && action.permissionMode !in SpatialAgentModesModel.permissionModeOptions(row)) {
                                failedReason = SpatialAgentModesModel.BUSY_ERROR_CODE
                                return@synchronized null
                            }
                            if (action.model != null || action.launcher != null) {
                                if (!AgentModelPanel.canSwitchModel(row) || AgentModelPanel.busy(row) != null) {
                                    failedReason = SpatialAgentModesModel.BUSY_ERROR_CODE
                                    return@synchronized null
                                }
                            } else if (action.effort != null) {
                                val ownModels = ui.agentModes.modelListFor(
                                    row.machineId,
                                    AgentModelPanel.launcher(row),
                                    AgentModelPanel.modelHost(row),
                                ).list
                                if (!AgentModelPanel.switches(row).second ||
                                    action.effort !in SpatialAgentModesModel.effortOptions(row, ownModels)
                                ) {
                                    failedReason = SpatialAgentModesModel.BUSY_ERROR_CODE
                                    return@synchronized null
                                }
                            }
                            if (action.serviceTier != null) {
                                val tierStillOffered = SessionSpeed.canSwitch(row) &&
                                    SessionSpeed.options(row).any { SessionSpeed.step(row, it.id)?.serviceTier == action.serviceTier }
                                if (!tierStillOffered) {
                                    failedReason = SpatialAgentModesModel.BUSY_ERROR_CODE
                                    return@synchronized null
                                }
                            }
                            if (action.ultracode != null && !SpatialAgentModesModel.canToggleUltracode(row, ui.hubFeatures)) {
                                failedReason = SpatialAgentModesModel.BUSY_ERROR_CODE
                                return@synchronized null
                            }
                            stepCancellingUltracode = action.ultracode != null &&
                                row.ultracode == action.ultracode &&
                                row.ultracodePending
                        }
                        else -> Unit
                    }
                    stepStartAuthSeq = latestAuthSeqForLocked(sessionKey)
                    row
                }
                if (freshSession == null) break

                val res = try {
                    liveActions.execute(freshSession, action)
                } catch (cancelled: CancellationException) {
                    throw cancelled
                } catch (err: Exception) {
                    ChatActionResult.Failed(
                        persona.core.contracts.CoreText.plain(
                            SpatialErrorFormatting.formatUserFacingError(err, languageTag),
                        ),
                        cause = err,
                    )
                }
                when (res) {
                    is ChatActionResult.Done -> {
                        completedCount += 1
                        // Server returns `{ok: true}` (Done, no `applied` field) for queued Ultracode toggles (Astra R2 P2-#5).
                        val applied = when {
                            op == SpatialAgentModesModel.OP_ATTACH -> SpatialAgentModesModel.APPLIED_ATTACHED
                            action is ChatAction.Modes && action.ultracode != null && !stepCancellingUltracode ->
                                SpatialAgentModesModel.APPLIED_QUEUED
                            else -> ChatActionResult.APPLIED_NOW
                        }
                        lastApplied = applied
                        // Apply confirmed HTTP-200 state whenever local row does not yet reflect it (even if a stale
                        // unchanged snapshot arrived while the HTTP request was in-flight, Astra R4 P1).
                        synchronized(hubStorageLock) {
                            if (isCurrentHubGen(hubGen)) {
                                if (applied == SpatialAgentModesModel.APPLIED_QUEUED && action is ChatAction.Modes && action.ultracode != null) {
                                    queuedUltracodeTargetBySession[sessionKey] = action.ultracode!!
                                } else {
                                    queuedUltracodeTargetBySession.remove(sessionKey)
                                }
                                val currentRow = state.value.sessions.firstOrNull { it.key == sessionKey }
                                val alreadyReflected = latestAuthSeqForLocked(sessionKey) > stepStartAuthSeq &&
                                    SpatialAgentModesModel.matchesAction(currentRow, action, stepCancellingUltracode)
                                if (!alreadyReflected) {
                                    (action as? ChatAction.Modes)?.permissionMode?.let {
                                        unreconciledPermissionBySession[sessionKey] = it
                                    }
                                    state.update { cur ->
                                        cur.copy(
                                            sessions = cur.sessions.map { row ->
                                                if (row.key == sessionKey) SpatialAgentModesModel.applyConfirmedAction(row, action, applied) else row
                                            },
                                        )
                                    }
                                }
                            }
                        }
                    }
                    is ChatActionResult.ModesDone -> {
                        completedCount += 1
                        val applied = res.modesApplied ?: ChatActionResult.APPLIED_NOW
                        lastApplied = applied
                        synchronized(hubStorageLock) {
                            if (isCurrentHubGen(hubGen)) {
                                queuedUltracodeTargetBySession.remove(sessionKey)
                                val currentRow = state.value.sessions.firstOrNull { it.key == sessionKey }
                                val alreadyReflected = latestAuthSeqForLocked(sessionKey) > stepStartAuthSeq &&
                                    SpatialAgentModesModel.matchesAction(currentRow, action, stepCancellingUltracode)
                                if (!alreadyReflected) {
                                    (action as? ChatAction.Modes)?.permissionMode?.let {
                                        unreconciledPermissionBySession[sessionKey] = it
                                    }
                                    state.update { cur ->
                                        cur.copy(
                                            sessions = cur.sessions.map { row ->
                                                if (row.key == sessionKey) SpatialAgentModesModel.applyConfirmedAction(row, action, applied) else row
                                            },
                                        )
                                    }
                                }
                            }
                        }
                    }
                    ChatActionResult.Unknown -> {
                        uncertainAction = action
                        uncertainCancellingUltracode = stepCancellingUltracode
                        uncertainStepStartSeq = stepStartAuthSeq
                        break
                    }
                    is ChatActionResult.Failed -> {
                        failedReason = res.cause?.let {
                            SpatialErrorFormatting.formatUserFacingError(it, languageTag)
                        } ?: SpatialErrorFormatting.formatCoreText(res.reason, languageTag)
                        break
                    }
                }
            }
            val partialApplied = completedCount > 0 && (failedReason != null || uncertainAction != null)
            val shouldRefresh = completedCount > 0 || uncertainAction != null
            synchronized(hubStorageLock) {
                if (!isCurrentHubGen(hubGen)) return@launch
                activeMutationJobs.remove(sessionKey)
                state.update { current ->
                    val am = current.agentModes
                    when {
                        uncertainAction != null -> {
                            val currentRow = current.sessions.firstOrNull { it.key == sessionKey }
                            val remainingSteps = steps.size - completedCount - 1
                            val observedNewSnapshot = latestAuthSeqForLocked(sessionKey) > uncertainStepStartSeq
                            // Only confirm an uncertain write against a fresher authoritative snapshot (Astra R2 P2-#4).
                            if (observedNewSnapshot &&
                                remainingSteps == 0 &&
                                SpatialAgentModesModel.matchesAction(currentRow, uncertainAction, uncertainCancellingUltracode)
                            ) {
                                chatActionsBySession.remove(sessionKey)
                                val applied = when {
                                    uncertainAction is ChatAction.Modes &&
                                        uncertainAction.permissionMode == "bypassPermissions" &&
                                        currentRow?.bypassPending == true -> ChatActionResult.APPLIED_RESTART
                                    uncertainAction is ChatAction.Modes &&
                                        uncertainAction.ultracode != null &&
                                        !uncertainCancellingUltracode &&
                                        currentRow?.ultracodePending == true -> {
                                            queuedUltracodeTargetBySession[sessionKey] = uncertainAction.ultracode!!
                                            SpatialAgentModesModel.APPLIED_QUEUED
                                        }
                                    else -> lastApplied ?: ChatActionResult.APPLIED_NOW
                                }
                                am.copy(busySessionKeys = am.busySessionKeys - sessionKey)
                                    .withSessionFeedback(sessionKey, applied)
                            } else {
                                expectedUncertain[opKey] = ExpectedUncertainMode(
                                    sessionKey = sessionKey,
                                    action = uncertainAction,
                                    cancellingQueuedUltracode = uncertainCancellingUltracode,
                                    hadRemainingSteps = remainingSteps > 0,
                                )
                                am.copy(
                                    busySessionKeys = am.busySessionKeys - sessionKey,
                                    uncertainOperations = am.uncertainOperations + opKey,
                                ).withSessionError(
                                    sessionKey,
                                    SpatialAgentModesModel.UNCERTAIN_ERROR_CODE,
                                    partialApplied = partialApplied || remainingSteps > 0,
                                )
                            }
                        }
                        failedReason != null -> {
                            am.copy(busySessionKeys = am.busySessionKeys - sessionKey)
                                .withSessionError(sessionKey, failedReason, partialApplied = partialApplied)
                        }
                        else -> {
                            val applied = lastApplied ?: if (op == SpatialAgentModesModel.OP_ATTACH) {
                                SpatialAgentModesModel.APPLIED_ATTACHED
                            } else {
                                ChatActionResult.APPLIED_NOW
                            }
                            am.copy(busySessionKeys = am.busySessionKeys - sessionKey)
                                .withSessionFeedback(sessionKey, applied)
                        }
                    }.let { nextModes -> current.copy(agentModes = nextModes) }
                }
            }
            if (shouldRefresh) {
                onRequestSnapshotRefresh(hubGen, null)
            }
        }
        registerMutationJob(hubGen, sessionKey, job)
    }

    private fun registerMutationJob(hubGen: Long, sessionKey: SessionKey, job: Job) {
        synchronized(hubStorageLock) {
            if (!isCurrentHubGen(hubGen)) {
                job.cancel()
            } else if (job.isActive) {
                activeMutationJobs[sessionKey] = job
            }
        }
    }
}
