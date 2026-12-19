package persona.spacepro.state

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.SwarmBoardResponse
import persona.core.contracts.SwarmGoal
import persona.core.contracts.SwarmMember
import persona.core.contracts.SwarmMessage
import persona.core.contracts.SwarmMeta
import persona.core.contracts.SwarmPlan
import persona.core.contracts.SwarmSummary
import persona.core.contracts.SwarmThread
import persona.core.contracts.api.SwarmBoardApi
import persona.core.contracts.api.SwarmBoardReadResult
import persona.core.demo.DemoHub
import persona.core.hub.HttpSwarmBoardApi
import persona.core.hub.OkHttpHubConnection

/** Identifies a Swarm Board target (either a Coding Agent session or an Assistant conversation). */
data class SpatialSwarmTarget(
    val sessionKey: SessionKey,
    val isAssistant: Boolean,
    val manager: String? = null,
) {
    val cacheKey: String
        get() = "${if (isAssistant) "a" else "s"}:${sessionKey.machineId}:${sessionKey.sessionId}:${manager.orEmpty()}"

    companion object {
        fun forSession(session: Session): SpatialSwarmTarget = SpatialSwarmTarget(
            sessionKey = session.key,
            isAssistant = session.assistant,
            manager = if (session.assistant) session.manager?.trim()?.takeIf(String::isNotEmpty) else null,
        )
    }
}

/** Sanitized error payload where `detail == null` renders the localized UI fallback resource. */
data class SpatialSwarmError(
    val detail: String? = null,
)

/** Explicit read status of the currently open Swarm Board panel. */
sealed interface SpatialSwarmReadStatus {
    data object Idle : SpatialSwarmReadStatus
    data object Loading : SpatialSwarmReadStatus
    data object Loaded : SpatialSwarmReadStatus
    data object Unsupported : SpatialSwarmReadStatus
    data class Forbidden(val detail: String? = null) : SpatialSwarmReadStatus
    data class Failed(val detail: String? = null) : SpatialSwarmReadStatus
}

/**
 * Spatial UI state for Wave 17 native Live Swarm Board monitor:
 * lightweight `summary=1` trigger badges per session, plus live incremental panel state when open.
 */
data class SpatialSwarmBoardState(
    val hubGeneration: Long = 0L,
    val summariesByTarget: Map<String, SwarmSummary> = emptyMap(),
    val unsupportedTargets: Set<String> = emptySet(),
    val reconnectEpoch: Long = 0L,
    val openTarget: SpatialSwarmTarget? = null,
    val openGeneration: Long = 0L,
    val readStatus: SpatialSwarmReadStatus = SpatialSwarmReadStatus.Idle,
    val refreshing: Boolean = false,
    val board: SwarmBoardResponse? = null,
    val messages: List<SwarmMessage> = emptyList(),
    val latestSeq: Long = 0L,
    val baselineSeq: Long = 0L,
    val baselineInitialized: Boolean = false,
    val selectedMember: String? = null,
    val selectedThreadKey: String? = null,
    val onlyNew: Boolean = false,
    val inlineError: SpatialSwarmError? = null,
    val goalExpanded: Boolean = false,
) {
    fun summaryFor(session: Session): SwarmSummary? =
        summariesByTarget[SpatialSwarmTarget.forSession(session).cacheKey]

    fun isOpenFor(session: Session): Boolean =
        openTarget?.cacheKey == SpatialSwarmTarget.forSession(session).cacheKey

    val newMessagesSinceOpenCount: Int
        get() = if (!baselineInitialized) 0 else messages.count { it.seq > baselineSeq }
}

/** Pure domain helpers for Wave 17 Swarm Board normalization, visibility, filtering, merging, and Demo fixtures. */
object SpatialSwarmBoardModel {
    const val POLL_ACTIVE_MS: Long = 3_000L
    const val POLL_CATCHUP_MS: Long = 250L
    const val PROBE_COOLDOWN_MS: Long = 15_000L
    const val PAGE_LIMIT: Int = 100
    const val MAX_CACHED_MESSAGES: Int = 500
    const val MAX_CONSECUTIVE_POLL_ERRORS: Int = 3
    const val READ_ONLY_SWARM_STUB_SOURCE_KIND: String = "swarm_stub"
    private const val MAX_SWARM_REPLACEMENT_RESETS: Int = 3

    /** Whether [session] is a temporary read-only Swarm worker stub awaiting authoritative session sync. */
    fun isReadOnlySwarmStub(session: Session?): Boolean =
        session?.sourceKind == READ_ONLY_SWARM_STUB_SOURCE_KIND

    /** Whether [session] may host an attached Swarm and warrants a lightweight `summary=1` probe. */
    fun isCandidateSession(session: Session?): Boolean {
        if (session == null) return false
        if (session.assistant || session.sourceKind == "runtime") return true
        val hay = "${session.agent} ${session.launcher} ${session.agentLabel}".lowercase()
        return "agy" in hay || "antigravity" in hay || !session.manager.isNullOrBlank()
    }

    fun normalizeMemberState(raw: String?): String = when (raw?.trim()?.lowercase()) {
        "working", "waiting", "stopped" -> raw.trim().lowercase()
        else -> "unknown"
    }

    /** Whether [board] has active workers (working or waiting) or backend-reported `active=true`. */
    fun isBoardActive(board: SwarmBoardResponse): Boolean {
        if (!board.present) return false
        if (board.active) return true
        return board.workers.any { m ->
            val st = normalizeMemberState(m.state)
            st == "working" || st == "waiting"
        }
    }

    /**
     * Resolves whether [member] can be opened as a separate worker Agent Inspector session.
     * Excludes coordinator self-jumps and jumps pointing back to the currently open conversation.
     */
    fun canOpenMemberSession(
        member: SwarmMember,
        board: SwarmBoardResponse?,
        currentSessionKey: SessionKey?,
    ): SessionKey? {
        if (member.isCoordinator) return null
        val resolved = member.openableSessionKey(
            boardMachineId = board?.machineId,
            fallbackMachineId = currentSessionKey?.machineId,
        ) ?: return null
        if (currentSessionKey != null && resolved == currentSessionKey) return null
        return resolved
    }

    /**
     * Fails closed on untrusted transport, JSON decoding, and server diagnostics (`null`) so raw payload snippets,
     * protocol traces, and internal terminology never reach user-facing UI and localized resources always render.
     */
    fun sanitizeErrorDetail(@Suppress("UNUSED_PARAMETER") raw: String?): String? = null

    /** Whether the currently open Swarm Board is rendered inside the Main Cockpit (not only in a detached window). */
    fun isOpenInMainCockpit(ui: SpatialUiState): Boolean {
        val open = ui.swarmBoard.openTarget ?: return false
        return open in visibleTargets(ui, detachedWindowKeys = emptySet(), mainCockpitVisible = true)
    }

    /**
     * Returns all currently visible conversation sessions across Main Cockpit (when [mainCockpitVisible] is true:
     * Assistant or Agent Inspector Chat tab) and every attached Detached Agent Window, matching
     * `MainCockpitWindow` and `DetachedAgentWindow` exactly.
     */
    fun visibleSessions(
        ui: SpatialUiState,
        detachedWindowKeys: Set<SessionKey>,
        mainCockpitVisible: Boolean = true,
    ): List<Session> {
        if (ui.workspaceMode == WorkspaceMode.Unpaired) return emptyList()
        val seen = LinkedHashMap<String, Session>()
        if (mainCockpitVisible && !ui.settingsOpen) {
            when {
                ui.primaryDestination == PrimaryDestination.Agents &&
                    ui.subwindowMode is SubwindowMode.AgentInspector &&
                    ui.subwindowMode.tab == SubwindowTab.Chat -> {
                    val key = ui.subwindowMode.sessionKey
                    ui.sessions.firstOrNull { it.key == key }
                        ?.takeIf { !it.archived && it.key !in ui.agentLifecycle.pendingRemovals }
                        ?.let(ui.agentLifecycle::effectiveSession)
                        ?.let { seen[SpatialSwarmTarget.forSession(it).cacheKey] = it }
                }
                ui.primaryDestination == PrimaryDestination.Assistant && ui.activeWebDestination == null -> {
                    ui.activeAssistantSession
                        ?.takeIf { !it.archived && it.key !in ui.agentLifecycle.pendingRemovals }
                        ?.let { seen[SpatialSwarmTarget.forSession(it).cacheKey] = it }
                }
            }
        }
        for (detachedKey in detachedWindowKeys) {
            ui.sessions.firstOrNull { it.key == detachedKey }
                ?.takeIf { !it.archived && it.key !in ui.agentLifecycle.pendingRemovals }
                ?.let(ui.agentLifecycle::effectiveSession)
                ?.let { seen[SpatialSwarmTarget.forSession(it).cacheKey] = it }
        }
        return seen.values.toList()
    }

    /** Returns the exact set of visible [SpatialSwarmTarget]s (including assistant manager identity). */
    fun visibleTargets(
        ui: SpatialUiState,
        detachedWindowKeys: Set<SessionKey>,
        mainCockpitVisible: Boolean = true,
    ): Set<SpatialSwarmTarget> = visibleSessions(ui, detachedWindowKeys, mainCockpitVisible)
        .mapTo(LinkedHashSet()) { SpatialSwarmTarget.forSession(it) }

    fun threadKey(thread: SwarmThread, index: Int): String =
        thread.id.trim().takeIf(String::isNotEmpty) ?: "${thread.title.orEmpty().ifBlank { "thread" }}:$index"

    fun threadMemberNames(thread: SwarmThread?): List<String> =
        thread?.tasks.orEmpty().map(String::trim).filter(String::isNotEmpty).distinct()

    /** Sorts roster: coordinator first, then working -> waiting -> stopped -> unknown, then by name. */
    fun sortedMembers(members: List<SwarmMember>): List<SwarmMember> =
        members.sortedWith(
            compareBy<SwarmMember>(
                { if (it.isCoordinator) 0 else 1 },
                {
                    when (normalizeMemberState(it.state)) {
                        "working" -> 0
                        "waiting" -> 1
                        "stopped" -> 2
                        else -> 3
                    }
                },
                { it.name.lowercase() },
            ),
        )

    /**
     * Merges incremental messages by `seq` (newer entry wins on collision), ordered strictly ascending,
     * and bounded to the newest [maxCount] entries to keep memory finite on long-running swarms.
     */
    fun mergeMessages(
        existing: List<SwarmMessage>,
        incoming: List<SwarmMessage>,
        maxCount: Int = MAX_CACHED_MESSAGES,
    ): List<SwarmMessage> {
        if (incoming.isEmpty()) {
            return if (existing.size <= maxCount) existing else existing.takeLast(maxCount)
        }
        val bySeq = LinkedHashMap<Long, SwarmMessage>(existing.size + incoming.size)
        for (msg in existing) bySeq[msg.seq] = msg
        for (msg in incoming) bySeq[msg.seq] = msg
        val sorted = bySeq.values.sortedBy { it.seq }
        return if (sorted.size <= maxCount) sorted else sorted.takeLast(maxCount)
    }

    /** Filters board messages by selected member, selected plan thread's workers, and/or "only new". */
    fun filterMessages(
        messages: List<SwarmMessage>,
        selectedMember: String?,
        selectedThread: SwarmThread?,
        onlyNew: Boolean,
        baselineSeq: Long,
        baselineInitialized: Boolean = true,
    ): List<SwarmMessage> {
        val cleanMember = selectedMember?.trim()?.takeIf(String::isNotEmpty)
        val threadAgents = selectedThread?.let { threadMemberNames(it).toSet() }?.takeIf(Set<String>::isNotEmpty)
        return messages.filter { msg ->
            if (onlyNew && (!baselineInitialized || msg.seq <= baselineSeq)) return@filter false
            if (cleanMember != null && msg.agent != cleanMember) return@filter false
            if (threadAgents != null && msg.agent !in threadAgents) return@filter false
            true
        }
    }

    internal fun maxSwarmReplacementResets(): Int = MAX_SWARM_REPLACEMENT_RESETS

    /** Builds a deterministic Demo Mode Swarm Board linked to real Demo Agent sessions for 1-pinch worker jumps. */
    fun demoBoardFor(target: SpatialSwarmTarget, availableAgents: List<Session>): SwarmBoardResponse {
        val workerSessionA = availableAgents.firstOrNull { it.key != target.sessionKey }
            ?: availableAgents.firstOrNull()
        val workerSessionB = availableAgents.firstOrNull { it.key != target.sessionKey && it.key != workerSessionA?.key }
        val boardMachine = workerSessionA?.machineId ?: target.sessionKey.machineId
        return SwarmBoardResponse(
            present = true,
            active = true,
            machineId = boardMachine,
            sessionId = target.sessionKey.sessionId,
            latestSeq = 4L,
            hasMore = false,
            truncated = false,
            swarm = SwarmMeta(
                swarmId = "demo-swarm-spacepro",
                title = "Cloud Crystal Release Swarm",
                backend = "native",
                version = 1,
                createdAt = "2026-12-18 17:10:00",
            ),
            plan = SwarmPlan(
                goal = SwarmGoal(
                    title = "Ship Spatial Swarm Monitor & Verify Parity",
                    line = "Coordinate UI polish, incremental cursor verification, and Light/Dark legibility checks before merging.",
                ),
                tasks = mapOf(
                    "ui-builder" to "Build Cloud Crystal Swarm Board panel and roster chips",
                    "qa-verifier" to "Verify Light/Dark contrast, cursor fences, and worker session jumps",
                    "perf-audit" to "Confirm bounded memory & zero idle polling overhead",
                ),
                threads = listOf(
                    SwarmThread(
                        id = "thread-ui",
                        title = "Spatial UI",
                        goal = "Cloud Crystal card hierarchy & 3-locale parity",
                        tasks = listOf("ui-builder"),
                    ),
                    SwarmThread(
                        id = "thread-verify",
                        title = "Verification",
                        goal = "Cursor safety & Light/Dark visual QA",
                        tasks = listOf("qa-verifier", "perf-audit"),
                    ),
                ),
            ),
            members = listOf(
                SwarmMember(
                    name = "coordinator",
                    role = "coordinator",
                    state = "waiting",
                    appliedModel = "gpt-6.3-astra",
                    machineId = boardMachine,
                    sessionId = target.sessionKey.sessionId,
                    lastReadSeq = 4L,
                    lastPostSeq = 1L,
                ),
                SwarmMember(
                    name = "ui-builder",
                    role = "worker",
                    state = "working",
                    phase = "implementing",
                    appliedModel = "claude-sonnet-4-6",
                    machineId = workerSessionA?.machineId ?: boardMachine,
                    sessionId = workerSessionA?.sessionId,
                    lastReadSeq = 4L,
                    lastPostSeq = 3L,
                ),
                SwarmMember(
                    name = "qa-verifier",
                    role = "worker",
                    state = "waiting",
                    appliedModel = "gemini-2.5-pro",
                    machineId = workerSessionB?.machineId ?: boardMachine,
                    sessionId = workerSessionB?.sessionId,
                    lastReadSeq = 4L,
                    lastPostSeq = 4L,
                ),
                SwarmMember(
                    name = "perf-audit",
                    role = "worker",
                    state = "stopped",
                    appliedModel = "gpt-6.3-astra",
                    machineId = boardMachine,
                    lastReadSeq = 2L,
                    lastPostSeq = 2L,
                ),
            ),
            messages = listOf(
                SwarmMessage(
                    seq = 1L,
                    agent = "coordinator",
                    text = "Kicking off release verification. @ui-builder owns Cloud Crystal Swarm UI; @qa-verifier owns Light/Dark visual checks and incremental cursor tests.",
                    time = "17:10:12",
                    kind = "brief",
                ),
                SwarmMessage(
                    seq = 2L,
                    agent = "perf-audit",
                    text = "Confirmed: message cache capped at 500 entries, idle polling stops automatically when panel closes or swarm finishes.",
                    time = "17:12:04",
                    kind = "report",
                ),
                SwarmMessage(
                    seq = 3L,
                    agent = "ui-builder",
                    text = "Swarm Board panel and roster pills implemented with 48dp spatial targets and 1-pinch Jump-to-Worker routing.",
                    time = "17:14:38",
                ),
                SwarmMessage(
                    seq = 4L,
                    agent = "qa-verifier",
                    text = "Ready to run Light & Dark Cloud Crystal emulator checks and verify since_seq incremental catch-up.",
                    time = "17:16:05",
                ),
            ),
        )
    }
}

/**
 * Coordinates Wave 17 native Live Swarm Board monitoring for PICO Space Pro:
 * - Lightweight `summary=1` trigger probes for visible Assistant & Agent sessions (with reconnect/activity reprobing).
 * - Strictly fenced incremental `sinceSeq` polling while visible (`hubGen` + `boardSessionGen` + visibility reconciliation).
 * - Safe cursor advancement strictly by delivered `seq`, draining remaining incremental pages before stopping ended boards,
 *   and automatic full resync when a logical conversation replaces its swarm (`swarmId` change or restarted sequence).
 * - Graceful `Unsupported` / `Forbidden` / `Failed` degradation without leaking raw transport errors or `"Hub"` copy.
 * - Validated 1-pinch worker session jump with atomic generation-guarded stub creation.
 */
internal class SpatialSwarmBoardCoordinator(
    private val hubStorageLock: Any,
    private val state: MutableStateFlow<SpatialUiState>,
    private val defaultScope: CoroutineScope,
    private val currentGenLocked: () -> Long,
    private val activeScopeLocked: () -> CoroutineScope?,
    private val activeLiveConnectionLocked: () -> OkHttpHubConnection?,
    private val activeDemoHubLocked: () -> DemoHub?,
    private val isCurrentHubGen: (Long) -> Boolean,
    private val attachedDetachedWindowKeysLocked: () -> Set<SessionKey>,
    private val onOpenWorkerSession: (hubGen: Long, sessionKey: SessionKey, title: String) -> Boolean,
) {
    internal var swarmBoardApiOverride: SwarmBoardApi? = null
    internal var pollActiveDelayMs: Long = SpatialSwarmBoardModel.POLL_ACTIVE_MS
    internal var pollCatchupDelayMs: Long = SpatialSwarmBoardModel.POLL_CATCHUP_MS
    internal var probeCooldownMs: Long = SpatialSwarmBoardModel.PROBE_COOLDOWN_MS
    internal var clockMs: () -> Long = System::currentTimeMillis

    private var cachedApiGen: Long = -1L
    private var cachedApi: SwarmBoardApi? = null
    private var boardSessionGen: Long = 0L
    private var boardJob: Job? = null
    private var probeEpoch: Long = 0L
    private var lastDrainTargetKey: String? = null
    private var lastDrainCursorSeq: Long = 0L
    private var hasPendingDrain: Boolean = false
    private var lastDeliveredTargetKey: String? = null
    private var lastDeliveredCursorSeq: Long = 0L
    private var mainCockpitVisible: Boolean = true
    private val probeJobsByTarget = HashMap<String, Job>()
    private val trailingProbeJobsByTarget = HashMap<String, Job>()
    private val pendingReprobeTargets = HashSet<String>()
    private val probeSeqByTarget = HashMap<String, Long>()
    private val lastProbeAtMsByTarget = HashMap<String, Long>()
    private val demoBoardsByTarget = HashMap<String, SwarmBoardResponse>()

    /** Cancels all active probes/pollers and resets internal caches. Caller MUST hold [hubStorageLock]. */
    fun clearLocked() {
        boardSessionGen += 1L
        boardJob?.cancel()
        boardJob = null
        probeEpoch += 1L
        lastDrainTargetKey = null
        lastDrainCursorSeq = 0L
        hasPendingDrain = false
        lastDeliveredTargetKey = null
        lastDeliveredCursorSeq = 0L
        probeJobsByTarget.values.forEach { it.cancel() }
        probeJobsByTarget.clear()
        trailingProbeJobsByTarget.values.forEach { it.cancel() }
        trailingProbeJobsByTarget.clear()
        pendingReprobeTargets.clear()
        probeSeqByTarget.clear()
        lastProbeAtMsByTarget.clear()
        demoBoardsByTarget.clear()
        cachedApiGen = -1L
        cachedApi = null
    }

    /** Tracks Main Cockpit composition visibility so disposing the Main window stops Main-only polling. */
    fun setMainCockpitVisible(visible: Boolean) {
        synchronized(hubStorageLock) {
            if (mainCockpitVisible == visible) return
            mainCockpitVisible = visible
            if (!visible) {
                reconcileVisibilityLocked()
            }
        }
    }

    /** Caller MUST hold [hubStorageLock]. */
    private fun visibleTargetsLocked(): Set<SpatialSwarmTarget> =
        SpatialSwarmBoardModel.visibleTargets(
            ui = state.value,
            detachedWindowKeys = attachedDetachedWindowKeysLocked(),
            mainCockpitVisible = mainCockpitVisible,
        )

    /**
     * Validates [session] against the current workspace's authoritative session list under [hubStorageLock]
     * so stale snapshots from a replaced hub or removed/archived sessions can never dispatch probes or polls.
     */
    private fun resolveAuthoritativeSessionLocked(session: Session): Session? {
        val ui = state.value
        if (ui.workspaceMode == WorkspaceMode.Unpaired) return null
        val raw = ui.sessions.firstOrNull { it.key == session.key } ?: return null
        if (raw.archived || raw.key in ui.agentLifecycle.pendingRemovals) return null
        val effective = ui.agentLifecycle.effectiveSession(raw)
        if (effective.assistant != session.assistant) return null
        val requestedManager = if (session.assistant) session.manager?.trim()?.takeIf(String::isNotEmpty) else null
        val currentManager = if (effective.assistant) effective.manager?.trim()?.takeIf(String::isNotEmpty) else null
        if (requestedManager != currentManager) return null
        return effective
    }

    /** Caller MUST hold [hubStorageLock]. Invalidates any in-flight or trailing summary probe for [cacheKey]. */
    private fun cancelProbesForLocked(cacheKey: String) {
        probeJobsByTarget.remove(cacheKey)?.cancel()
        trailingProbeJobsByTarget.remove(cacheKey)?.cancel()
        pendingReprobeTargets.remove(cacheKey)
        probeSeqByTarget[cacheKey] = (probeSeqByTarget[cacheKey] ?: 0L) + 1L
    }

    /** Seeds lightweight Demo summaries on entering Demo mode. Caller MUST hold [hubStorageLock]. */
    fun seedDemoSummariesLocked() {
        demoBoardsByTarget.clear()
        val ui = state.value
        val agents = ui.agentSessions
        val seededTargets = buildList {
            ui.assistantSessions.firstOrNull()?.let { add(SpatialSwarmTarget.forSession(it)) }
            agents.firstOrNull()?.let { add(SpatialSwarmTarget.forSession(it)) }
        }
        val summaries = LinkedHashMap<String, SwarmSummary>()
        for (target in seededTargets) {
            val board = SpatialSwarmBoardModel.demoBoardFor(target, agents)
            demoBoardsByTarget[target.cacheKey] = board
            summaries[target.cacheKey] = board.toSummary()
        }
        val gen = currentGenLocked()
        state.update { current ->
            current.copy(
                swarmBoard = SpatialSwarmBoardState(
                    hubGeneration = gen,
                    summariesByTarget = summaries,
                ),
            )
        }
    }

    /**
     * Clears transient `unsupportedTargets` on hub reconnect, cancels & fences all pre-reconnect probes (even
     * for temporarily hidden sessions), bumps `reconnectEpoch`, fences and replaces ANY in-flight or stopped
     * open board request (preserving delivered cursor/drain state when applicable), and immediately re-probes
     * all currently visible candidate sessions pinned strictly to [expectedHubGen].
     */
    fun onHubReconnected(expectedHubGen: Long) {
        val sessionsToProbe: List<Session>
        var restartOpen: Triple<Long, SpatialSwarmTarget, Pair<SwarmBoardApi, CoroutineScope>>? = null
        var restartResumeCursor = 0L
        var restartIncremental = false
        var restartPendingDrain = false
        synchronized(hubStorageLock) {
            if (!isCurrentHubGen(expectedHubGen)) return
            probeEpoch += 1L
            probeJobsByTarget.values.forEach { it.cancel() }
            probeJobsByTarget.clear()
            trailingProbeJobsByTarget.values.forEach { it.cancel() }
            trailingProbeJobsByTarget.clear()
            pendingReprobeTargets.clear()
            probeSeqByTarget.clear()
            lastProbeAtMsByTarget.clear()
            state.update { current ->
                current.copy(
                    swarmBoard = current.swarmBoard.copy(
                        unsupportedTargets = emptySet(),
                        reconnectEpoch = current.swarmBoard.reconnectEpoch + 1L,
                    ),
                )
            }
            val openTarget = state.value.swarmBoard.openTarget
            if (openTarget != null && !isDemoModeLocked()) {
                if (openTarget !in visibleTargetsLocked()) {
                    closeBoardLocked()
                } else {
                    // Always invalidate and replace any active or stopped pre-reconnect board job so a
                    // suspended pre-reconnect Unsupported/Failed response can never overwrite post-reconnect state.
                    boardJob?.cancel()
                    boardJob = null
                    boardSessionGen += 1L
                    val openGen = boardSessionGen
                    val api = activeApiLocked(expectedHubGen)
                    if (api != null) {
                        val hasLoadedBoard = state.value.swarmBoard.board != null
                        val resumeDrain = hasLoadedBoard &&
                            hasPendingDrain &&
                            lastDrainTargetKey == openTarget.cacheKey &&
                            lastDrainCursorSeq > 0L
                        val resumeDelivered = hasLoadedBoard &&
                            lastDeliveredTargetKey == openTarget.cacheKey &&
                            lastDeliveredCursorSeq > 0L
                        restartPendingDrain = resumeDrain
                        restartIncremental = resumeDrain || resumeDelivered
                        restartResumeCursor = when {
                            resumeDrain -> lastDrainCursorSeq
                            resumeDelivered -> lastDeliveredCursorSeq
                            else -> 0L
                        }
                        val scope = activeScopeLocked() ?: defaultScope
                        state.update { current ->
                            val sb = current.swarmBoard
                            current.copy(
                                swarmBoard = sb.copy(
                                    openGeneration = openGen,
                                    refreshing = sb.board != null,
                                    inlineError = null,
                                    readStatus = if (sb.board == null) SpatialSwarmReadStatus.Loading else sb.readStatus,
                                ),
                            )
                        }
                        restartOpen = Triple(openGen, openTarget, api to scope)
                    } else {
                        state.update { current ->
                            current.copy(
                                swarmBoard = current.swarmBoard.copy(openGeneration = openGen),
                            )
                        }
                    }
                }
            }
            sessionsToProbe = SpatialSwarmBoardModel.visibleSessions(
                ui = state.value,
                detachedWindowKeys = attachedDetachedWindowKeysLocked(),
                mainCockpitVisible = mainCockpitVisible,
            )
        }
        restartOpen?.let { (openGen, target, apiScope) ->
            launchBoardLoop(
                hubGen = expectedHubGen,
                openGen = openGen,
                target = target,
                api = apiScope.first,
                activeScope = apiScope.second,
                initialIncremental = restartIncremental,
                initialCursorSeq = restartResumeCursor,
                initialPendingDrain = restartPendingDrain,
            )
        }
        for (session in sessionsToProbe) {
            probeSummary(session, force = true, expectedHubGen = expectedHubGen)
        }
    }

    /**
     * Throttled summary reprobe for all currently visible candidate sessions pinned strictly to [expectedHubGen]
     * so a hub replacement can never dispatch previous-workspace sessions to a new server.
     */
    fun reprobeVisibleSessions(expectedHubGen: Long? = null, force: Boolean = false) {
        val capturedGen: Long
        val sessionsToProbe: List<Session>
        synchronized(hubStorageLock) {
            capturedGen = expectedHubGen ?: currentGenLocked()
            if (!isCurrentHubGen(capturedGen)) return
            sessionsToProbe = SpatialSwarmBoardModel.visibleSessions(
                ui = state.value,
                detachedWindowKeys = attachedDetachedWindowKeysLocked(),
                mainCockpitVisible = mainCockpitVisible,
            )
        }
        for (session in sessionsToProbe) {
            probeSummary(session, force = force, expectedHubGen = capturedGen)
        }
    }

    /**
     * Reconciles open Swarm Board ownership against all currently visible surfaces (Main Assistant,
     * Main Agent Inspector Chat tab, and all attached Detached Agent Windows). Cancels background
     * polling immediately when the last visible consumer disappears, while keeping shared/detached
     * boards alive whenever another visible window still displays that target.
     */
    fun reconcileVisibility() {
        synchronized(hubStorageLock) {
            reconcileVisibilityLocked()
        }
    }

    /** Caller MUST hold [hubStorageLock]. */
    private fun reconcileVisibilityLocked(): Boolean {
        val visible = visibleTargetsLocked()
        val visibleCacheKeys = visible.mapTo(HashSet(visible.size)) { it.cacheKey }
        val staleTrailing = trailingProbeJobsByTarget.keys.filterNot { it in visibleCacheKeys }
        for (cacheKey in staleTrailing) {
            trailingProbeJobsByTarget.remove(cacheKey)?.cancel()
        }
        pendingReprobeTargets.retainAll(visibleCacheKeys)
        val open = state.value.swarmBoard.openTarget ?: return true
        if (open !in visible) {
            closeBoardLocked()
            return false
        }
        return true
    }

    private fun isDemoModeLocked(): Boolean =
        (activeDemoHubLocked() != null || state.value.workspaceMode == WorkspaceMode.Demo) &&
            activeLiveConnectionLocked() == null &&
            swarmBoardApiOverride == null

    private fun activeApiLocked(hubGen: Long): SwarmBoardApi? {
        swarmBoardApiOverride?.let { return it }
        if (cachedApiGen == hubGen && cachedApi != null) return cachedApi
        val conn = activeLiveConnectionLocked() ?: return null
        val created = HttpSwarmBoardApi(conn) { isCurrentHubGen(hubGen) }
        cachedApiGen = hubGen
        cachedApi = created
        return created
    }

    /**
     * Probes lightweight `summary=1` metadata for [session] so the Swarm trigger pill appears only
     * when a swarm is actually present (progressive disclosure). When [expectedHubGen] is supplied,
     * the probe is strictly pinned to that hub generation and rejected if the hub was replaced.
     */
    fun probeSummary(session: Session, force: Boolean = false, expectedHubGen: Long? = null) {
        if (!SpatialSwarmBoardModel.isCandidateSession(session)) return
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && !isCurrentHubGen(expectedHubGen)) return
            val authoritative = resolveAuthoritativeSessionLocked(session) ?: return
            if (!SpatialSwarmBoardModel.isCandidateSession(authoritative)) return
            val target = SpatialSwarmTarget.forSession(authoritative)
            val hubGen = expectedHubGen ?: currentGenLocked()
            val sb = state.value.swarmBoard
            // Never allow a background summary probe to race with an already-open board for the same target.
            if (sb.openTarget == target) return
            val nowMs = clockMs()
            val lastProbed = lastProbeAtMsByTarget[target.cacheKey]
            val withinCooldown = lastProbed != null && (nowMs - lastProbed) < probeCooldownMs
            val probeInFlight = probeJobsByTarget[target.cacheKey]?.isActive == true
            if (!force) {
                if (target.cacheKey in sb.unsupportedTargets) return
                if (probeInFlight) {
                    // Never cancel an active slow probe; record one pending reprobe to run after it finishes.
                    if (!isDemoModeLocked() && activeApiLocked(hubGen) != null && target in visibleTargetsLocked()) {
                        pendingReprobeTargets += target.cacheKey
                    }
                    return
                }
                if (withinCooldown) {
                    if (!isDemoModeLocked() && activeApiLocked(hubGen) != null && target in visibleTargetsLocked()) {
                        val remainingMs = (probeCooldownMs - (nowMs - lastProbed)).coerceIn(1L, probeCooldownMs)
                        scheduleTrailingProbeLocked(hubGen, target, authoritative, remainingMs)
                    }
                    return
                }
            }
            if (isDemoModeLocked()) {
                trailingProbeJobsByTarget.remove(target.cacheKey)?.cancel()
                pendingReprobeTargets.remove(target.cacheKey)
                val demoBoard = demoBoardsByTarget[target.cacheKey]
                if (demoBoard != null) {
                    state.update { cur ->
                        cur.copy(
                            swarmBoard = cur.swarmBoard.copy(
                                summariesByTarget = cur.swarmBoard.summariesByTarget + (target.cacheKey to demoBoard.toSummary()),
                            ),
                        )
                    }
                }
                return
            }
            startLiveProbeLocked(hubGen, target, authoritative, nowMs)
        }
    }

    /** Caller MUST hold [hubStorageLock]. Schedules at most one ownership- and visibility-fenced trailing probe. */
    private fun scheduleTrailingProbeLocked(
        hubGen: Long,
        target: SpatialSwarmTarget,
        authoritative: Session,
        delayMs: Long,
    ) {
        if (trailingProbeJobsByTarget[target.cacheKey]?.isActive == true) return
        val trailingEpoch = probeEpoch
        val trailingScope = activeScopeLocked() ?: defaultScope
        val trailingJob = trailingScope.launch {
            delay(delayMs)
            val selfJob = currentCoroutineContext()[Job]
            synchronized(hubStorageLock) {
                if (!isActive || selfJob == null || trailingProbeJobsByTarget[target.cacheKey] !== selfJob) {
                    return@launch
                }
                trailingProbeJobsByTarget.remove(target.cacheKey)
                if (!isCurrentHubGen(hubGen) || probeEpoch != trailingEpoch) return@launch
                val curSb = state.value.swarmBoard
                if (curSb.openTarget == target || target.cacheKey in curSb.unsupportedTargets) return@launch
                if (target !in visibleTargetsLocked()) return@launch
                if (probeJobsByTarget[target.cacheKey]?.isActive == true) {
                    pendingReprobeTargets += target.cacheKey
                    return@launch
                }
                val liveSession = resolveAuthoritativeSessionLocked(authoritative) ?: return@launch
                if (!SpatialSwarmBoardModel.isCandidateSession(liveSession)) return@launch
                startLiveProbeLocked(hubGen, target, liveSession, clockMs())
            }
        }
        if (trailingJob.isActive) {
            trailingProbeJobsByTarget[target.cacheKey] = trailingJob
        }
    }

    /** Caller MUST hold [hubStorageLock]. Dispatches a live `summary=1` probe and honors any pending reprobe on completion. */
    private fun startLiveProbeLocked(
        hubGen: Long,
        target: SpatialSwarmTarget,
        authoritative: Session,
        nowMs: Long,
    ) {
        val liveApi = activeApiLocked(hubGen) ?: return
        val activeScope = activeScopeLocked() ?: defaultScope
        val capturedProbeEpoch = probeEpoch
        trailingProbeJobsByTarget.remove(target.cacheKey)?.cancel()
        pendingReprobeTargets.remove(target.cacheKey)
        lastProbeAtMsByTarget[target.cacheKey] = nowMs
        probeJobsByTarget.remove(target.cacheKey)?.cancel()
        val seq = (probeSeqByTarget[target.cacheKey] ?: 0L) + 1L
        probeSeqByTarget[target.cacheKey] = seq
        val job = activeScope.launch {
            val result = fetchTarget(liveApi, target, sinceSeq = 0L, limit = null, summary = true)
            synchronized(hubStorageLock) {
                if (!isCurrentHubGen(hubGen) ||
                    probeEpoch != capturedProbeEpoch ||
                    probeSeqByTarget[target.cacheKey] != seq
                ) {
                    return@launch
                }
                probeJobsByTarget.remove(target.cacheKey)
                // If the board opened while this probe was in flight, never let the probe mutate it.
                if (state.value.swarmBoard.openTarget == target) {
                    pendingReprobeTargets.remove(target.cacheKey)
                    return@launch
                }
                state.update { current ->
                    val sb = current.swarmBoard
                    when (result) {
                        is SwarmBoardReadResult.Loaded -> {
                            val summary = result.board.toSummary()
                            val nextSummaries = if (summary.present) {
                                sb.summariesByTarget + (target.cacheKey to summary)
                            } else {
                                sb.summariesByTarget - target.cacheKey
                            }
                            current.copy(
                                swarmBoard = sb.copy(
                                    summariesByTarget = nextSummaries,
                                    unsupportedTargets = sb.unsupportedTargets - target.cacheKey,
                                ),
                            )
                        }
                        SwarmBoardReadResult.Unsupported -> current.copy(
                            swarmBoard = sb.copy(
                                summariesByTarget = sb.summariesByTarget - target.cacheKey,
                                unsupportedTargets = sb.unsupportedTargets + target.cacheKey,
                            ),
                        )
                        is SwarmBoardReadResult.Forbidden -> current.copy(
                            swarmBoard = sb.copy(
                                summariesByTarget = sb.summariesByTarget - target.cacheKey,
                            ),
                        )
                        is SwarmBoardReadResult.Failed -> current
                    }
                }
                // Honor at most one coalesced pending reprobe recorded while this request was in flight,
                // without ever canceling slow responses.
                if (pendingReprobeTargets.remove(target.cacheKey)) {
                    val curSb = state.value.swarmBoard
                    if (curSb.openTarget != target &&
                        target.cacheKey !in curSb.unsupportedTargets &&
                        target in visibleTargetsLocked()
                    ) {
                        val liveSession = resolveAuthoritativeSessionLocked(authoritative)
                        if (liveSession != null && SpatialSwarmBoardModel.isCandidateSession(liveSession)) {
                            val doneMs = clockMs()
                            val elapsed = doneMs - (lastProbeAtMsByTarget[target.cacheKey] ?: 0L)
                            if (elapsed >= probeCooldownMs) {
                                startLiveProbeLocked(hubGen, target, liveSession, doneMs)
                            } else {
                                val remainingMs = (probeCooldownMs - elapsed).coerceIn(1L, probeCooldownMs)
                                scheduleTrailingProbeLocked(hubGen, target, liveSession, remainingMs)
                            }
                        }
                    }
                }
            }
        }
        if (isCurrentHubGen(hubGen) &&
            probeEpoch == capturedProbeEpoch &&
            probeSeqByTarget[target.cacheKey] == seq &&
            job.isActive
        ) {
            probeJobsByTarget[target.cacheKey] = job
        } else if (!isCurrentHubGen(hubGen) || probeEpoch != capturedProbeEpoch || probeSeqByTarget[target.cacheKey] != seq) {
            job.cancel()
        }
    }

    /** Opens the Live Swarm Board panel for [session] and starts incremental `sinceSeq` polling if active. */
    fun openBoard(session: Session, initialMember: String? = null, expectedHubGen: Long? = null) {
        val cleanMember = initialMember?.trim()?.takeIf(String::isNotEmpty)
        val target: SpatialSwarmTarget
        val hubGen: Long
        val openGen: Long
        val api: SwarmBoardApi?
        val activeScope: CoroutineScope
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && !isCurrentHubGen(expectedHubGen)) return
            val authoritative = resolveAuthoritativeSessionLocked(session) ?: return
            target = SpatialSwarmTarget.forSession(authoritative)
            // Never open or poll a board whose target is not currently visible on any mounted window surface.
            if (target !in visibleTargetsLocked()) return
            hubGen = expectedHubGen ?: currentGenLocked()
            boardSessionGen += 1L
            openGen = boardSessionGen
            boardJob?.cancel()
            boardJob = null
            lastDrainTargetKey = null
            lastDrainCursorSeq = 0L
            hasPendingDrain = false
            lastDeliveredTargetKey = null
            lastDeliveredCursorSeq = 0L
            // Cancel any in-flight summary probe so a stale absent/unsupported probe can never overwrite this open board.
            cancelProbesForLocked(target.cacheKey)
            if (isDemoModeLocked()) {
                val demoBoard = demoBoardsByTarget.getOrPut(target.cacheKey) {
                    SpatialSwarmBoardModel.demoBoardFor(target, state.value.agentSessions)
                }
                val sortedMsgs = SpatialSwarmBoardModel.mergeMessages(emptyList(), demoBoard.messages)
                val latest = maxOf(demoBoard.latestSeq, sortedMsgs.maxOfOrNull { it.seq } ?: 0L)
                state.update { current ->
                    current.copy(
                        swarmBoard = current.swarmBoard.copy(
                            summariesByTarget = current.swarmBoard.summariesByTarget + (target.cacheKey to demoBoard.toSummary()),
                            openTarget = target,
                            openGeneration = openGen,
                            readStatus = SpatialSwarmReadStatus.Loaded,
                            refreshing = false,
                            board = demoBoard,
                            messages = sortedMsgs,
                            latestSeq = latest,
                            baselineSeq = latest,
                            baselineInitialized = true,
                            selectedMember = cleanMember,
                            selectedThreadKey = null,
                            onlyNew = false,
                            inlineError = null,
                            goalExpanded = false,
                        ),
                    )
                }
                return
            }
            api = activeApiLocked(hubGen)
            activeScope = activeScopeLocked() ?: defaultScope
            state.update { current ->
                current.copy(
                    swarmBoard = current.swarmBoard.copy(
                        openTarget = target,
                        openGeneration = openGen,
                        readStatus = if (api != null) SpatialSwarmReadStatus.Loading else SpatialSwarmReadStatus.Unsupported,
                        refreshing = false,
                        board = null,
                        messages = emptyList(),
                        latestSeq = 0L,
                        baselineSeq = 0L,
                        baselineInitialized = false,
                        selectedMember = cleanMember,
                        selectedThreadKey = null,
                        onlyNew = false,
                        inlineError = null,
                        goalExpanded = false,
                    ),
                )
            }
        }
        val liveApi = api ?: return
        launchBoardLoop(hubGen, openGen, target, liveApi, activeScope)
    }

    /** Manually resyncs the currently open Swarm Board from `sinceSeq = 0` without flickering empty. */
    fun refreshOpenBoard() {
        val hubGen: Long
        val openGen: Long
        val target: SpatialSwarmTarget
        val api: SwarmBoardApi?
        val activeScope: CoroutineScope
        val resumeIncremental: Boolean
        val resumeCursor: Long
        synchronized(hubStorageLock) {
            target = state.value.swarmBoard.openTarget ?: return
            if (target !in visibleTargetsLocked()) {
                closeBoardLocked()
                return
            }
            hubGen = currentGenLocked()
            boardSessionGen += 1L
            openGen = boardSessionGen
            boardJob?.cancel()
            boardJob = null
            cancelProbesForLocked(target.cacheKey)
            if (isDemoModeLocked()) {
                val existing = demoBoardsByTarget[target.cacheKey]
                    ?: SpatialSwarmBoardModel.demoBoardFor(target, state.value.agentSessions)
                val nextSeq = maxOf(existing.latestSeq, existing.messages.maxOfOrNull { it.seq } ?: 0L) + 1L
                val appended = SwarmMessage(
                    seq = nextSeq,
                    agent = "ui-builder",
                    text = "Refreshed board snapshot (#$nextSeq) — all checks green.",
                    time = "17:18:0${(nextSeq % 10)}",
                )
                val bounded = SpatialSwarmBoardModel.mergeMessages(existing.messages, listOf(appended))
                val updated = existing.copy(
                    latestSeq = nextSeq,
                    messages = bounded,
                )
                demoBoardsByTarget[target.cacheKey] = updated
                state.update { current ->
                    current.copy(
                        swarmBoard = current.swarmBoard.copy(
                            summariesByTarget = current.swarmBoard.summariesByTarget + (target.cacheKey to updated.toSummary()),
                            openGeneration = openGen,
                            readStatus = SpatialSwarmReadStatus.Loaded,
                            refreshing = false,
                            board = updated,
                            messages = bounded,
                            latestSeq = nextSeq,
                            inlineError = null,
                        ),
                    )
                }
                return
            }
            api = activeApiLocked(hubGen) ?: return
            activeScope = activeScopeLocked() ?: defaultScope
            // If retrying after transient drain errors on an already-loaded board, continue draining incrementally
            // from the last delivered cursor so intermediate accumulated pages are preserved without loss.
            val canResumeDrain = hasPendingDrain &&
                lastDrainTargetKey == target.cacheKey &&
                lastDrainCursorSeq > 0L &&
                state.value.swarmBoard.board != null
            resumeIncremental = canResumeDrain
            resumeCursor = if (canResumeDrain) lastDrainCursorSeq else 0L
            state.update { current ->
                current.copy(
                    swarmBoard = current.swarmBoard.copy(
                        openGeneration = openGen,
                        refreshing = true,
                        inlineError = null,
                        readStatus = if (current.swarmBoard.board == null) SpatialSwarmReadStatus.Loading else current.swarmBoard.readStatus,
                    ),
                )
            }
        }
        val liveApi = api ?: return
        launchBoardLoop(
            hubGen = hubGen,
            openGen = openGen,
            target = target,
            api = liveApi,
            activeScope = activeScope,
            initialIncremental = resumeIncremental,
            initialCursorSeq = resumeCursor,
        )
    }

    /** Closes the Swarm Board panel and immediately cancels any live polling job. */
    fun closeBoard() {
        synchronized(hubStorageLock) {
            closeBoardLocked()
        }
    }

    private fun closeBoardLocked() {
        boardSessionGen += 1L
        boardJob?.cancel()
        boardJob = null
        lastDrainTargetKey = null
        lastDrainCursorSeq = 0L
        hasPendingDrain = false
        lastDeliveredTargetKey = null
        lastDeliveredCursorSeq = 0L
        state.update { current ->
            if (current.swarmBoard.openTarget == null) current
            else current.copy(
                swarmBoard = current.swarmBoard.copy(
                    openTarget = null,
                    openGeneration = boardSessionGen,
                    readStatus = SpatialSwarmReadStatus.Idle,
                    refreshing = false,
                    inlineError = null,
                ),
            )
        }
    }

    fun selectMemberFilter(memberName: String?) {
        val clean = memberName?.trim()?.takeIf(String::isNotEmpty)
        synchronized(hubStorageLock) {
            state.update { current ->
                val next = if (current.swarmBoard.selectedMember == clean) null else clean
                current.copy(swarmBoard = current.swarmBoard.copy(selectedMember = next))
            }
        }
    }

    fun selectThreadFilter(threadKey: String?) {
        val clean = threadKey?.trim()?.takeIf(String::isNotEmpty)
        synchronized(hubStorageLock) {
            state.update { current ->
                val next = if (current.swarmBoard.selectedThreadKey == clean) null else clean
                current.copy(swarmBoard = current.swarmBoard.copy(selectedThreadKey = next))
            }
        }
    }

    fun toggleOnlyNew() {
        synchronized(hubStorageLock) {
            state.update { current ->
                current.copy(swarmBoard = current.swarmBoard.copy(onlyNew = !current.swarmBoard.onlyNew))
            }
        }
    }

    fun toggleGoalExpanded() {
        synchronized(hubStorageLock) {
            state.update { current ->
                current.copy(swarmBoard = current.swarmBoard.copy(goalExpanded = !current.swarmBoard.goalExpanded))
            }
        }
    }

    /**
     * One-pinch jump from a validated worker roster member on the currently open Swarm Board
     * directly into that worker's Agent Inspector session.
     */
    fun openMemberSession(member: SwarmMember, expectedOpenGeneration: Long? = null): Boolean {
        val hubGen: Long
        val targetKey: SessionKey
        val title: String
        synchronized(hubStorageLock) {
            hubGen = currentGenLocked()
            val sb = state.value.swarmBoard
            val openTarget = sb.openTarget ?: return false
            val board = sb.board ?: return false
            if (expectedOpenGeneration != null && sb.openGeneration != expectedOpenGeneration) return false
            val resolved = SpatialSwarmBoardModel.canOpenMemberSession(member, board, openTarget.sessionKey)
                ?: return false
            val verifiedMember = board.members.firstOrNull { candidate ->
                candidate.name == member.name &&
                    SpatialSwarmBoardModel.canOpenMemberSession(candidate, board, openTarget.sessionKey) == resolved
            } ?: return false
            targetKey = resolved
            title = verifiedMember.name.ifBlank { resolved.sessionId }
            closeBoardLocked()
        }
        return onOpenWorkerSession(hubGen, targetKey, title)
    }

    private fun launchBoardLoop(
        hubGen: Long,
        openGen: Long,
        target: SpatialSwarmTarget,
        api: SwarmBoardApi,
        activeScope: CoroutineScope,
        initialIncremental: Boolean = false,
        initialCursorSeq: Long = 0L,
        initialPendingDrain: Boolean = initialIncremental && initialCursorSeq > 0L,
    ) {
        val job = activeScope.launch {
            var incremental = initialIncremental
            var cursorSeq = initialCursorSeq
            var pendingDrain = initialPendingDrain
            var consecutiveErrors = 0
            var replacementResets = 0
            while (isActive) {
                val stillVisible = synchronized(hubStorageLock) {
                    if (!isCurrentHubGen(hubGen) || boardSessionGen != openGen || state.value.swarmBoard.openTarget != target) {
                        false
                    } else if (target !in visibleTargetsLocked()) {
                        closeBoardLocked()
                        false
                    } else {
                        true
                    }
                }
                if (!stillVisible) break
                val since = if (incremental) cursorSeq else 0L
                val result = fetchTarget(
                    api = api,
                    target = target,
                    sinceSeq = since,
                    limit = SpatialSwarmBoardModel.PAGE_LIMIT,
                    summary = false,
                )
                var nextDelayMs: Long? = null
                synchronized(hubStorageLock) {
                    if (!isCurrentHubGen(hubGen) || boardSessionGen != openGen || state.value.swarmBoard.openTarget != target) {
                        return@launch
                    }
                    if (target !in visibleTargetsLocked()) {
                        closeBoardLocked()
                        return@launch
                    }
                    when (result) {
                        is SwarmBoardReadResult.Loaded -> {
                            consecutiveErrors = 0
                            cancelProbesForLocked(target.cacheKey)
                            val incoming = result.board
                            val summary = incoming.toSummary()
                            if (!incoming.present) {
                                // Progressive disclosure: confirmed absence removes cached badge and closes panel.
                                state.update { current ->
                                    val sb = current.swarmBoard
                                    current.copy(
                                        swarmBoard = sb.copy(
                                            summariesByTarget = sb.summariesByTarget - target.cacheKey,
                                            unsupportedTargets = sb.unsupportedTargets - target.cacheKey,
                                            board = null,
                                            messages = emptyList(),
                                            latestSeq = 0L,
                                            baselineSeq = 0L,
                                            baselineInitialized = false,
                                        ),
                                    )
                                }
                                closeBoardLocked()
                                return@launch
                            }
                            val prevBoard = state.value.swarmBoard.board
                            val prevSwarmId = prevBoard?.swarm?.swarmId?.trim()?.takeIf(String::isNotEmpty)
                            val incomingSwarmId = incoming.swarm?.swarmId?.trim()?.takeIf(String::isNotEmpty)
                            val prevMaxSeq = maxOf(cursorSeq, state.value.swarmBoard.latestSeq)
                            val swarmReplaced = prevBoard != null && (
                                (prevSwarmId != null && incomingSwarmId != null && prevSwarmId != incomingSwarmId) ||
                                    (prevMaxSeq > 0L && incoming.latestSeq < prevMaxSeq)
                                )
                            if (swarmReplaced && incremental && replacementResets < SpatialSwarmBoardModel.maxSwarmReplacementResets()) {
                                // A new swarm replaced the previous one in the same logical conversation:
                                // reset cursor/history/filters/drain and immediately fetch the new swarm from sinceSeq = 0.
                                replacementResets += 1
                                cursorSeq = 0L
                                incremental = false
                                pendingDrain = false
                                hasPendingDrain = false
                                lastDrainTargetKey = null
                                lastDrainCursorSeq = 0L
                                lastDeliveredTargetKey = null
                                lastDeliveredCursorSeq = 0L
                                state.update { current ->
                                    val sb = current.swarmBoard
                                    current.copy(
                                        swarmBoard = sb.copy(
                                            summariesByTarget = sb.summariesByTarget + (target.cacheKey to summary),
                                            unsupportedTargets = sb.unsupportedTargets - target.cacheKey,
                                            readStatus = SpatialSwarmReadStatus.Loading,
                                            refreshing = false,
                                            board = null,
                                            messages = emptyList(),
                                            latestSeq = 0L,
                                            baselineSeq = 0L,
                                            baselineInitialized = false,
                                            selectedMember = null,
                                            selectedThreadKey = null,
                                            onlyNew = false,
                                            inlineError = null,
                                            goalExpanded = false,
                                        ),
                                    )
                                }
                                nextDelayMs = 0L
                            } else {
                                replacementResets = 0
                                val prevCursor = cursorSeq
                                val deliveredMax = incoming.messages.maxOfOrNull { it.seq } ?: 0L
                                // Preserve distinct initial-tail vs incremental cursor semantics:
                                // - Initial tail (`sinceSeq = 0`) returns the newest tail up to `incoming.latestSeq`.
                                // - Incremental (`sinceSeq > 0`) MUST advance strictly by delivered message seq
                                //   so remaining pages (`deliveredMax < incoming.latestSeq`, `hasMore = true`) are NEVER skipped.
                                val nextCursor = if (incremental && !swarmReplaced) {
                                    maxOf(prevCursor, deliveredMax)
                                } else {
                                    maxOf(incoming.latestSeq, deliveredMax)
                                }
                                cursorSeq = nextCursor
                                lastDeliveredTargetKey = target.cacheKey
                                lastDeliveredCursorSeq = nextCursor
                                val displayLatest = maxOf(incoming.latestSeq, deliveredMax)
                                val active = SpatialSwarmBoardModel.isBoardActive(incoming)
                                state.update { current ->
                                    val sb = current.swarmBoard
                                    val nextMessages = if (incremental && !swarmReplaced) {
                                        SpatialSwarmBoardModel.mergeMessages(sb.messages, incoming.messages)
                                    } else {
                                        SpatialSwarmBoardModel.mergeMessages(emptyList(), incoming.messages)
                                    }
                                    val nextBaselineInitialized = if (swarmReplaced) true else (sb.baselineInitialized || !incremental)
                                    val nextBaseline = when {
                                        swarmReplaced -> nextCursor
                                        !incremental && !sb.baselineInitialized -> nextCursor
                                        else -> sb.baselineSeq
                                    }
                                    current.copy(
                                        swarmBoard = sb.copy(
                                            summariesByTarget = sb.summariesByTarget + (target.cacheKey to summary),
                                            unsupportedTargets = sb.unsupportedTargets - target.cacheKey,
                                            readStatus = SpatialSwarmReadStatus.Loaded,
                                            refreshing = false,
                                            board = incoming,
                                            messages = nextMessages,
                                            latestSeq = displayLatest,
                                            baselineSeq = nextBaseline,
                                            baselineInitialized = nextBaselineInitialized,
                                            selectedMember = if (swarmReplaced) null else sb.selectedMember,
                                            selectedThreadKey = if (swarmReplaced) null else sb.selectedThreadKey,
                                            onlyNew = if (swarmReplaced) false else sb.onlyNew,
                                            goalExpanded = if (swarmReplaced) false else sb.goalExpanded,
                                            inlineError = null,
                                        ),
                                    )
                                }
                                // Drain all advancing incremental pages before stopping, even if the swarm just ended.
                                val hasMoreIncrementalToDrain = incremental && !swarmReplaced && incoming.hasMore && deliveredMax > prevCursor
                                pendingDrain = hasMoreIncrementalToDrain
                                hasPendingDrain = hasMoreIncrementalToDrain
                                if (hasMoreIncrementalToDrain) {
                                    lastDrainTargetKey = target.cacheKey
                                    lastDrainCursorSeq = cursorSeq
                                } else {
                                    lastDrainTargetKey = null
                                    lastDrainCursorSeq = 0L
                                }
                                when {
                                    hasMoreIncrementalToDrain -> {
                                        nextDelayMs = pollCatchupDelayMs
                                        incremental = true
                                    }
                                    active -> {
                                        nextDelayMs = pollActiveDelayMs
                                        incremental = true
                                    }
                                    else -> {
                                        nextDelayMs = null
                                    }
                                }
                            }
                        }
                        SwarmBoardReadResult.Unsupported -> {
                            cancelProbesForLocked(target.cacheKey)
                            pendingDrain = false
                            hasPendingDrain = false
                            lastDrainTargetKey = null
                            lastDrainCursorSeq = 0L
                            lastDeliveredTargetKey = null
                            lastDeliveredCursorSeq = 0L
                            boardSessionGen += 1L
                            val invalidatedGen = boardSessionGen
                            state.update { current ->
                                val sb = current.swarmBoard
                                current.copy(
                                    swarmBoard = sb.copy(
                                        summariesByTarget = sb.summariesByTarget - target.cacheKey,
                                        unsupportedTargets = sb.unsupportedTargets + target.cacheKey,
                                        openGeneration = invalidatedGen,
                                        readStatus = SpatialSwarmReadStatus.Unsupported,
                                        refreshing = false,
                                        board = null,
                                        messages = emptyList(),
                                        latestSeq = 0L,
                                        baselineSeq = 0L,
                                        baselineInitialized = false,
                                        selectedMember = null,
                                        selectedThreadKey = null,
                                        onlyNew = false,
                                        goalExpanded = false,
                                        inlineError = null,
                                    ),
                                )
                            }
                        }
                        is SwarmBoardReadResult.Forbidden -> {
                            cancelProbesForLocked(target.cacheKey)
                            pendingDrain = false
                            hasPendingDrain = false
                            lastDrainTargetKey = null
                            lastDrainCursorSeq = 0L
                            lastDeliveredTargetKey = null
                            lastDeliveredCursorSeq = 0L
                            boardSessionGen += 1L
                            val invalidatedGen = boardSessionGen
                            val detail = SpatialSwarmBoardModel.sanitizeErrorDetail(result.message)
                            state.update { current ->
                                val sb = current.swarmBoard
                                current.copy(
                                    swarmBoard = sb.copy(
                                        summariesByTarget = sb.summariesByTarget - target.cacheKey,
                                        openGeneration = invalidatedGen,
                                        readStatus = SpatialSwarmReadStatus.Forbidden(detail),
                                        refreshing = false,
                                        board = null,
                                        messages = emptyList(),
                                        latestSeq = 0L,
                                        baselineSeq = 0L,
                                        baselineInitialized = false,
                                        selectedMember = null,
                                        selectedThreadKey = null,
                                        onlyNew = false,
                                        goalExpanded = false,
                                        inlineError = null,
                                    ),
                                )
                            }
                        }
                        is SwarmBoardReadResult.Failed -> {
                            consecutiveErrors += 1
                            val detail = SpatialSwarmBoardModel.sanitizeErrorDetail(result.message)
                            val currentBoard = state.value.swarmBoard.board
                            val hasLoadedBoard = currentBoard != null
                            val keepPolling = hasLoadedBoard &&
                                (SpatialSwarmBoardModel.isBoardActive(currentBoard) || pendingDrain) &&
                                consecutiveErrors < SpatialSwarmBoardModel.MAX_CONSECUTIVE_POLL_ERRORS
                            if (pendingDrain) {
                                hasPendingDrain = true
                                lastDrainTargetKey = target.cacheKey
                                lastDrainCursorSeq = cursorSeq
                            }
                            state.update { current ->
                                val sb = current.swarmBoard
                                current.copy(
                                    swarmBoard = sb.copy(
                                        readStatus = if (hasLoadedBoard) sb.readStatus else SpatialSwarmReadStatus.Failed(detail),
                                        refreshing = false,
                                        inlineError = if (hasLoadedBoard) SpatialSwarmError(detail) else null,
                                    ),
                                )
                            }
                            if (keepPolling) {
                                nextDelayMs = pollActiveDelayMs * 2L
                            }
                        }
                    }
                }
                val waitMs = nextDelayMs ?: break
                if (waitMs > 0L) delay(waitMs)
            }
        }
        synchronized(hubStorageLock) {
            if (isCurrentHubGen(hubGen) && boardSessionGen == openGen && job.isActive) {
                boardJob = job
            } else if (!isCurrentHubGen(hubGen) || boardSessionGen != openGen) {
                job.cancel()
            }
        }
    }

    private suspend fun fetchTarget(
        api: SwarmBoardApi,
        target: SpatialSwarmTarget,
        sinceSeq: Long,
        limit: Int?,
        summary: Boolean,
    ): SwarmBoardReadResult = try {
        if (target.isAssistant) {
            api.assistantSwarm(
                conversationId = target.sessionKey.sessionId,
                machineId = target.sessionKey.machineId.takeIf(String::isNotBlank),
                manager = target.manager,
                sinceSeq = sinceSeq,
                limit = limit,
                summary = summary,
            )
        } else {
            api.sessionSwarm(
                session = target.sessionKey,
                sinceSeq = sinceSeq,
                limit = limit,
                summary = summary,
            )
        }
    } catch (cancelled: CancellationException) {
        throw cancelled
    } catch (err: Throwable) {
        SwarmBoardReadResult.Failed(SpatialSwarmBoardModel.sanitizeErrorDetail(err.message).orEmpty())
    }
}
