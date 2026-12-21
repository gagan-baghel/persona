package persona.spacepro.state

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import persona.core.contracts.Machine
import persona.core.contracts.SessionKey
import persona.core.contracts.api.FinishedPane
import persona.core.contracts.api.FinishedPanes
import persona.core.contracts.api.HomeShellFailureKind
import persona.core.contracts.api.MAX_TAB_LABEL_LENGTH
import persona.core.contracts.api.NewPaneTab
import persona.core.contracts.api.PANE_CWD_FEATURE
import persona.core.contracts.api.PANE_HOME_SPACE_FEATURE
import persona.core.contracts.api.PaneAbilities
import persona.core.contracts.api.PaneHost
import persona.core.contracts.api.PaneItem
import persona.core.contracts.api.PaneSpace
import persona.core.contracts.api.PaneSpaceRole
import persona.core.contracts.api.PaneSplitDirection
import persona.core.contracts.api.PaneTab
import persona.core.contracts.api.PanesResponse
import persona.core.contracts.api.TerminalAddress
import persona.core.contracts.api.TerminalPanes
import persona.core.contracts.api.normalizeTabLabel
import persona.core.demo.DemoHub
import persona.core.domain.engines.HostAbilities
import persona.core.domain.engines.HostAbilitiesSnapshot
import persona.core.hub.HttpTerminalPanes
import persona.core.hub.OkHttpHubConnection

/** Last confirmed terminal-pane operation receipt for one computer. */
data class SpatialTerminalPaneFeedback(
    val code: String,
    val count: Int = 0,
    val seq: Long,
)

/** One tab bucket with all panes belonging to it (including synthetic buckets for unlisted tab IDs). */
data class GroupedTerminalTab(
    val tab: PaneTab,
    val panes: List<PaneItem>,
)

/** One workspace bucket with all tabs and panes belonging to it (including unlisted workspaces/tabs). */
data class GroupedTerminalSpace(
    val space: PaneSpace,
    val tabs: List<GroupedTerminalTab>,
    val isSyntheticEmpty: Boolean = false,
)

/**
 * Spatial state for Wave 16 native standalone terminal panes browser & Home Shell:
 * per-computer pane inventory, reported [HostAbilitiesSnapshot], in-flight load/mutation fences,
 * 2-step Close Finished preview candidates, and scoped error/feedback notices.
 */
data class SpatialTerminalPanesState(
    val available: Boolean = false,
    val homeSpaceAvailable: Boolean = false,
    val openInFolderAvailable: Boolean = false,
    val newSpaceAvailable: Boolean = true,
    val canWrite: Boolean = true,
    val panesByMachine: Map<String, PanesResponse> = emptyMap(),
    val hostAbilities: HostAbilitiesSnapshot = HostAbilitiesSnapshot.EMPTY,
    val loadingMachines: Set<String> = emptySet(),
    val busyMachines: Set<String> = emptySet(),
    val errorsByMachine: Map<String, String> = emptyMap(),
    val feedbackByMachine: Map<String, SpatialTerminalPaneFeedback> = emptyMap(),
    val finishedPreviewByMachine: Map<String, FinishedPanes> = emptyMap(),
    val feedbackCounter: Long = 0L,
) {
    fun isLoading(machineId: String): Boolean = machineId in loadingMachines

    fun isBusy(machineId: String): Boolean = machineId in busyMachines

    fun responseFor(machineId: String): PanesResponse? = panesByMachine[machineId]

    fun errorFor(machineId: String): String? = errorsByMachine[machineId]

    fun feedbackFor(machineId: String): SpatialTerminalPaneFeedback? = feedbackByMachine[machineId]

    fun finishedPreviewFor(machineId: String): FinishedPanes? = finishedPreviewByMachine[machineId]

    fun withMachineFeedback(machineId: String, code: String, count: Int = 0): SpatialTerminalPanesState {
        val nextSeq = feedbackCounter + 1L
        return copy(
            feedbackCounter = nextSeq,
            feedbackByMachine = feedbackByMachine + (machineId to SpatialTerminalPaneFeedback(code = code, count = count, seq = nextSeq)),
            errorsByMachine = errorsByMachine - machineId,
        )
    }

    fun withMachineError(machineId: String, message: String): SpatialTerminalPanesState =
        copy(errorsByMachine = errorsByMachine + (machineId to message))
}

/** Pure domain rules & display helpers for Wave 16 standalone terminal panes & Home Shell. */
object SpatialTerminalPanesModel {
    const val FEEDBACK_HOME_SHELL_OPENED = "home_shell_opened"
    const val FEEDBACK_TAB_OPENED = "tab_opened"
    const val FEEDBACK_PANE_SPLIT = "pane_split"
    const val FEEDBACK_TAB_RENAMED = "tab_renamed"
    const val FEEDBACK_PANE_CLOSED = "pane_closed"
    const val FEEDBACK_TAB_CLOSED = "tab_closed"
    const val FEEDBACK_FINISHED_CLOSED = "finished_closed"
    const val FEEDBACK_NO_FINISHED = "no_finished"

    const val ERROR_HOME_NODE_OUTDATED = "__terminal_home_node_outdated__"
    const val ERROR_HOME_FORBIDDEN = "__terminal_home_forbidden__"
    const val ERROR_INVALID_TAB_LABEL = "__terminal_invalid_tab_label__"
    const val ERROR_READ_ONLY = "__terminal_read_only__"

    /** Whether a computer can browse standalone terminal panes on the active Persona server. */
    fun canBrowseMachine(machine: Machine?, state: SpatialTerminalPanesState): Boolean =
        state.available && machine != null && machine.online && machine.engineHosts?.isEmpty() != true

    /** Whether a computer can open or reuse its personal Home Shell (`pane_home_space` + writable + host capability). */
    fun canOpenHomeShell(
        machine: Machine?,
        state: SpatialTerminalPanesState,
        hostKind: String? = null,
    ): Boolean {
        if (!canBrowseMachine(machine, state) || !state.homeSpaceAvailable || !state.canWrite) return false
        val mid = machine!!.id
        val loaded = state.panesByMachine[mid] ?: return false
        if (loaded.hosts.isEmpty()) return false
        if (hostKind != null) {
            val host = loaded.hosts.firstOrNull { it.kind.equals(hostKind, ignoreCase = true) } ?: return false
            return HostAbilities.of(host).homeSpace
        }
        return loaded.hosts.any { HostAbilities.of(it).homeSpace }
    }

    fun abilitiesForHost(host: PaneHost): HostAbilities = HostAbilities.of(host)

    fun paneDisplayTitle(pane: PaneItem): String =
        pane.title?.trim()?.takeIf(String::isNotEmpty)
            ?: pane.foreground?.trim()?.takeIf(String::isNotEmpty)
            ?: pane.agent?.trim()?.takeIf(String::isNotEmpty)
            ?: pane.pane

    fun paneSubtitle(pane: PaneItem): String {
        val parts = buildList {
            pane.agent?.trim()?.takeIf(String::isNotEmpty)?.let(::add)
            val status = pane.status?.trim()?.takeIf(String::isNotEmpty)
            val fg = pane.foreground?.trim()?.takeIf(String::isNotEmpty)
            (status ?: fg)?.let { if (it != paneDisplayTitle(pane)) add(it) }
            pane.cwd?.trim()?.takeIf(String::isNotEmpty)?.let { add(shortenPath(it)) }
        }
        return parts.joinToString(" · ")
    }

    fun tabDisplayLabel(tab: PaneTab): String =
        tab.label.trim().takeIf(String::isNotEmpty)
            ?: tab.number?.let { "#$it" }
            ?: tab.id

    fun workspaceDisplayLabel(space: PaneSpace): String =
        space.label.trim().takeIf(String::isNotEmpty)
            ?: space.cwd?.trim()?.substringAfterLast('/')?.takeIf(String::isNotEmpty)
            ?: space.id

    /**
     * Resolves the [SessionKey] to open for [pane]:
     * - When an Agent session is running in [pane], returns its session key (opens Agent Inspector -> Terminal).
     * - Otherwise returns its standalone `pane:<id>` [TerminalAddress] key.
     */
    fun targetKeyForPane(machineId: String, pane: PaneItem): SessionKey {
        val sid = pane.sessionId?.trim().orEmpty()
        if (sid.isNotEmpty()) return SessionKey(machineId, sid)
        val rawTerminal = pane.terminal.trim().ifEmpty { pane.pane.trim() }
        return TerminalAddress.key(machineId, rawTerminal)
    }

    fun isValidTabLabel(label: String): Boolean {
        val normalized = normalizeTabLabel(label)
        return normalized.isNotEmpty() && normalized.codePointCount(0, normalized.length) <= MAX_TAB_LABEL_LENGTH
    }

    fun shortenPath(path: String): String {
        val clean = path.trim()
        val parts = clean.split('/').filter(String::isNotEmpty)
        return if (parts.size <= 2) clean else "…/${parts.takeLast(2).joinToString("/")}"
    }

    fun formatHomeShellError(err: Throwable, languageTag: String): String = when (HomeShellFailureKind.from(err)) {
        HomeShellFailureKind.NodeOutdated -> ERROR_HOME_NODE_OUTDATED
        HomeShellFailureKind.Forbidden -> ERROR_HOME_FORBIDDEN
        HomeShellFailureKind.Other -> SpatialErrorFormatting.formatUserFacingError(err, languageTag)
    }

    /**
     * Groups [host]'s workspaces, tabs, and panes while preserving EVERY pane whose workspace or tab
     * was not explicitly listed by the host (aligned with `TerminalPanesTree.kt` and `web/src/lib/terminals.ts`).
     */
    fun groupHostSpacesAndTabs(host: PaneHost): List<GroupedTerminalSpace> {
        val listedSpaceIds = host.workspaces.map { it.id }.toSet()
        val orphanWorkspaceIds = buildList {
            for (tab in host.tabs) {
                if (tab.workspaceId !in listedSpaceIds && tab.workspaceId !in this) add(tab.workspaceId)
            }
            for (pane in host.panes) {
                if (pane.workspaceId !in listedSpaceIds && pane.workspaceId !in this) add(pane.workspaceId)
            }
        }
        val spaces: List<Pair<PaneSpace, Boolean>> = when {
            host.workspaces.isEmpty() && orphanWorkspaceIds.isEmpty() -> listOf(
                PaneSpace(id = "", label = host.kind.ifBlank { "Terminal" }) to true,
            )
            else -> host.workspaces.map { it to false } + orphanWorkspaceIds.map { wsId ->
                PaneSpace(id = wsId, label = wsId.ifBlank { host.kind.ifBlank { "Terminal" } }) to false
            }
        }
        return spaces.map { (space, isSyntheticEmpty) ->
            val spaceTabs = host.tabs.filter { it.workspaceId == space.id }
            val spacePanes = host.panes.filter { it.workspaceId == space.id }
            val listedTabIds = spaceTabs.map { it.id }.toSet()
            val orphanTabIds = buildList {
                for (pane in spacePanes) {
                    if (pane.tabId !in listedTabIds && pane.tabId !in this) add(pane.tabId)
                }
            }
            val tabs = spaceTabs.map { tab ->
                GroupedTerminalTab(tab = tab, panes = spacePanes.filter { it.tabId == tab.id })
            } + orphanTabIds.map { tabId ->
                GroupedTerminalTab(
                    tab = PaneTab(id = tabId, workspaceId = space.id, label = ""),
                    panes = spacePanes.filter { it.tabId == tabId },
                )
            }
            GroupedTerminalSpace(space = space, tabs = tabs, isSyntheticEmpty = isSyntheticEmpty)
        }
    }

    /**
     * Selects the newest eligible plain Home shell pane matching `server/internal/node/panes_home.go:newestHomeShell`:
     * the tab in [homeSpaceId] with the highest `tab.number` (tie-broken by `tab.id` descending) whose EVERY pane
     * is a plain shell (no active or stopped agent), and returns its FIRST pane.
     */
    fun selectNewestPlainHomePane(host: PaneHost, homeSpaceId: String): PaneItem? {
        val byTab = LinkedHashMap<String, MutableList<PaneItem>>()
        val allPlainByTab = HashMap<String, Boolean>()
        for (pane in host.panes) {
            if (pane.pane.isBlank() || pane.workspaceId != homeSpaceId || pane.tabId.isBlank()) continue
            val isPlain = pane.agent.isNullOrBlank() && pane.sessionId.isNullOrBlank() && pane.agentSession.isNullOrBlank()
            allPlainByTab[pane.tabId] = (allPlainByTab[pane.tabId] ?: true) && isPlain
            byTab.getOrPut(pane.tabId) { mutableListOf() }.add(pane)
        }
        val tabNumbers = host.tabs.associate { it.id to (it.number ?: 0) }
        var winningTabId: String? = null
        var winningNum = Int.MIN_VALUE
        for (tabId in byTab.keys.sorted()) {
            if (allPlainByTab[tabId] != true) continue
            val num = tabNumbers[tabId] ?: 0
            if (winningTabId == null || num > winningNum || (num == winningNum && tabId > winningTabId)) {
                winningTabId = tabId
                winningNum = num
            }
        }
        return winningTabId?.let { byTab[it]?.firstOrNull() }
    }

    fun demoPanesFor(machine: Machine, sessions: List<SessionKey> = emptyList()): PanesResponse {
        val mid = machine.id
        val firstAgentSid = sessions.firstOrNull { it.machineId == mid }?.sessionId
        val fullAbilities = PaneAbilities(
            rename = true,
            closePane = true,
            split = true,
            closeTab = true,
            git = true,
            runHere = true,
            homeSpace = true,
        )
        return PanesResponse(
            hosts = listOf(
                PaneHost(
                    kind = "herdr",
                    stream = true,
                    control = true,
                    newTab = true,
                    worktree = true,
                    abilities = fullAbilities,
                    workspaces = listOf(
                        PaneSpace(
                            id = "ws-home-$mid",
                            label = "Home",
                            number = 0,
                            cwd = "~",
                            role = PaneSpaceRole.WIRE_HOME,
                        ),
                        PaneSpace(
                            id = "ws-persona-$mid",
                            label = "persona",
                            number = 1,
                            cwd = "/Users/alex/Projects/persona",
                            branch = "main",
                        ),
                    ),
                    tabs = listOf(
                        PaneTab(id = "tab-home-$mid", workspaceId = "ws-home-$mid", label = "shell", number = 1),
                        PaneTab(id = "tab-main-$mid", workspaceId = "ws-persona-$mid", label = "build", number = 1),
                        PaneTab(id = "tab-done-$mid", workspaceId = "ws-persona-$mid", label = "logs", number = 2),
                    ),
                    panes = listOf(
                        PaneItem(
                            pane = "w0:p1",
                            terminal = "pane:w0:p1",
                            tabId = "tab-home-$mid",
                            workspaceId = "ws-home-$mid",
                            title = "zsh",
                            cwd = "~",
                            foreground = "zsh",
                        ),
                        PaneItem(
                            pane = "w1:p1",
                            terminal = "pane:w1:p1",
                            tabId = "tab-main-$mid",
                            workspaceId = "ws-persona-$mid",
                            agent = if (firstAgentSid != null) "claude" else null,
                            status = if (firstAgentSid != null) "working" else null,
                            title = if (firstAgentSid != null) "Claude Code" else "gradle watch",
                            cwd = "/Users/alex/Projects/persona",
                            sessionId = firstAgentSid,
                            foreground = if (firstAgentSid == null) "zsh" else null,
                        ),
                        PaneItem(
                            pane = "w1:p2",
                            terminal = "pane:w1:p2",
                            tabId = "tab-done-$mid",
                            workspaceId = "ws-persona-$mid",
                            title = "Finished build shell",
                            cwd = "/Users/alex/Projects/persona",
                            foreground = "zsh",
                            agentSession = "stopped-agent-1",
                        ),
                    ),
                ),
            ),
        )
    }
}

/**
 * Native standalone terminal panes & Home Shell coordinator for PICO Space Pro (Wave 16).
 * Reuses Persona Core [HttpTerminalPanes] and [HostAbilitiesSnapshot], with strict `hubGen` + per-machine
 * sequence fencing, 2-step Close Finished preview/confirm, standalone `pane:` terminal opening, and Demo parity.
 */
internal class SpatialTerminalPanesCoordinator(
    private val hubStorageLock: Any,
    private val state: MutableStateFlow<SpatialUiState>,
    private val defaultScope: CoroutineScope,
    private val currentGenLocked: () -> Long,
    private val activeScopeLocked: () -> CoroutineScope?,
    private val activeLiveConnectionLocked: () -> OkHttpHubConnection?,
    private val activeDemoHubLocked: () -> DemoHub?,
    private val isCurrentHubGen: (Long) -> Boolean,
    private val advanceNavTokenLocked: () -> Long = { 0L },
    private val onOpenAgentTerminal: (hubGen: Long, sessionKey: SessionKey) -> Unit,
    private val onOpenStandaloneTerminal: (
        hubGen: Long,
        paneKey: SessionKey,
        title: String,
        hostKind: String?,
        workspaceId: String?,
        tabId: String?,
        paneId: String,
        isHomeSpace: Boolean,
        onlyIfStillOnMachinesOrTerminal: Boolean,
        expectedNavigationToken: Long?,
    ) -> Unit,
    private val onCloseStandaloneTerminals: (hubGen: Long, paneKeys: Set<SessionKey>) -> Unit,
) {
    internal var terminalPanesOverride: TerminalPanes? = null

    private var cachedPanesGen: Long = -1L
    private var cachedPanesApi: TerminalPanes? = null
    private val loadSeqByMachine = HashMap<String, Long>()
    private val loadJobsByMachine = HashMap<String, Job>()
    private val mutationJobsByMachine = HashMap<String, Job>()
    private val demoPanesByMachine = HashMap<String, PanesResponse>()
    private var demoPaneCounter: Int = 10

    /** Cancels all in-flight pane requests and resets internal state. Caller MUST hold [hubStorageLock]. */
    fun clearLocked() {
        loadJobsByMachine.values.forEach { it.cancel() }
        loadJobsByMachine.clear()
        mutationJobsByMachine.values.forEach { it.cancel() }
        mutationJobsByMachine.clear()
        loadSeqByMachine.clear()
        demoPanesByMachine.clear()
        demoPaneCounter = 10
        cachedPanesGen = -1L
        cachedPanesApi = null
    }

    /** Synchronizes server feature flags & read-only status into [SpatialUiState.terminalPanes]. */
    fun onHubFeaturesChanged(features: Set<String>, expectedHubGen: Long) {
        synchronized(hubStorageLock) {
            if (!isCurrentHubGen(expectedHubGen)) return
            val conn = activeLiveConnectionLocked()
            val override = terminalPanesOverride
            val available = when {
                isDemoModeLocked() -> true
                override != null -> HttpTerminalPanes.TERMINAL_PANES in features
                else -> HttpTerminalPanes.TERMINAL_PANES in features
            }
            val homeAvailable = isDemoModeLocked() || PANE_HOME_SPACE_FEATURE in features
            val openInFolder = isDemoModeLocked() || PANE_CWD_FEATURE in features
            val newSpace = isDemoModeLocked() || HttpTerminalPanes.offersNewSpace(features)
            val writable = when {
                isDemoModeLocked() -> true
                override != null -> state.value.machines.firstOrNull()?.let { override.canWrite(it.id) } ?: true
                else -> conn?.currentHello?.value?.hello?.readOnly != true
            }
            if (!available) {
                loadJobsByMachine.values.forEach { it.cancel() }
                loadJobsByMachine.clear()
                mutationJobsByMachine.values.forEach { it.cancel() }
                mutationJobsByMachine.clear()
            }
            state.update { current ->
                current.copy(
                    terminalPanes = if (!available) {
                        SpatialTerminalPanesState(
                            available = false,
                            homeSpaceAvailable = false,
                            openInFolderAvailable = false,
                            newSpaceAvailable = false,
                            canWrite = writable,
                        )
                    } else {
                        current.terminalPanes.copy(
                            available = true,
                            homeSpaceAvailable = homeAvailable,
                            openInFolderAvailable = openInFolder,
                            newSpaceAvailable = newSpace,
                            canWrite = writable,
                        )
                    },
                )
            }
        }
    }

    private fun isDemoModeLocked(): Boolean =
        (activeDemoHubLocked() != null || state.value.workspaceMode == WorkspaceMode.Demo) &&
            activeLiveConnectionLocked() == null &&
            terminalPanesOverride == null

    private fun activePanesApiLocked(hubGen: Long): TerminalPanes? {
        terminalPanesOverride?.let { return it }
        if (cachedPanesGen == hubGen && cachedPanesApi != null) return cachedPanesApi
        val conn = activeLiveConnectionLocked() ?: return null
        val created = HttpTerminalPanes(conn)
        cachedPanesGen = hubGen
        cachedPanesApi = created
        return created
    }

    private fun ensureDemoPanesLocked(machineId: String): PanesResponse {
        demoPanesByMachine[machineId]?.let { return it }
        val machine = state.value.machines.firstOrNull { it.id == machineId }
            ?: Machine(id = machineId, name = machineId, online = true)
        val seeded = SpatialTerminalPanesModel.demoPanesFor(
            machine = machine,
            sessions = state.value.agentSessions.map { it.key },
        )
        demoPanesByMachine[machineId] = seeded
        return seeded
    }

    private fun publishDemoPanesLocked(machineId: String, updated: PanesResponse, feedbackCode: String? = null, count: Int = 0) {
        demoPanesByMachine[machineId] = updated
        state.update { current ->
            val tp = current.terminalPanes.copy(
                panesByMachine = current.terminalPanes.panesByMachine + (machineId to updated),
                hostAbilities = current.terminalPanes.hostAbilities.remember(machineId, updated),
                loadingMachines = current.terminalPanes.loadingMachines - machineId,
                busyMachines = current.terminalPanes.busyMachines - machineId,
                finishedPreviewByMachine = current.terminalPanes.finishedPreviewByMachine - machineId,
            )
            current.copy(
                terminalPanes = if (feedbackCode != null) tp.withMachineFeedback(machineId, feedbackCode, count) else tp,
            )
        }
    }

    fun refreshMachinePanes(machineId: String, expectedHubGen: Long? = null) {
        val cleanId = machineId.trim()
        if (cleanId.isEmpty()) return
        val hubGen: Long
        val seq: Long
        val api: TerminalPanes?
        val activeScope: CoroutineScope
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            hubGen = currentGenLocked()
            val ui = state.value
            val machine = ui.machines.firstOrNull { it.id == cleanId }
            if (!SpatialTerminalPanesModel.canBrowseMachine(machine, ui.terminalPanes)) return
            if (isDemoModeLocked()) {
                val resp = ensureDemoPanesLocked(cleanId)
                publishDemoPanesLocked(cleanId, resp)
                return
            }
            api = activePanesApiLocked(hubGen) ?: return
            activeScope = activeScopeLocked() ?: defaultScope
            loadJobsByMachine.remove(cleanId)?.cancel()
            seq = (loadSeqByMachine[cleanId] ?: 0L) + 1L
            loadSeqByMachine[cleanId] = seq
            state.update { current ->
                current.copy(
                    terminalPanes = current.terminalPanes.copy(
                        loadingMachines = current.terminalPanes.loadingMachines + cleanId,
                        errorsByMachine = current.terminalPanes.errorsByMachine - cleanId,
                    ),
                )
            }
        }
        val liveApi = api ?: return
        val job = activeScope.launch {
            val result = runCatching { liveApi.panes(cleanId) }
            val err = result.exceptionOrNull()
            if (err is CancellationException) throw err
            synchronized(hubStorageLock) {
                if (!isCurrentHubGen(hubGen) || loadSeqByMachine[cleanId] != seq) return@launch
                loadJobsByMachine.remove(cleanId)
                state.update { current ->
                    val tp = current.terminalPanes
                    if (result.isSuccess) {
                        val response = result.getOrThrow()
                        current.copy(
                            terminalPanes = tp.copy(
                                panesByMachine = tp.panesByMachine + (cleanId to response),
                                hostAbilities = tp.hostAbilities.remember(cleanId, response),
                                loadingMachines = tp.loadingMachines - cleanId,
                                errorsByMachine = tp.errorsByMachine - cleanId,
                                finishedPreviewByMachine = tp.finishedPreviewByMachine - cleanId,
                                canWrite = liveApi.canWrite(cleanId),
                            ),
                        )
                    } else {
                        current.copy(
                            terminalPanes = tp.copy(
                                loadingMachines = tp.loadingMachines - cleanId,
                            ).withMachineError(
                                cleanId,
                                SpatialErrorFormatting.formatUserFacingError(err!!, current.selectedLanguageTag),
                            ),
                        )
                    }
                }
            }
        }
        synchronized(hubStorageLock) {
            if (isCurrentHubGen(hubGen) && loadSeqByMachine[cleanId] == seq && job.isActive) {
                loadJobsByMachine[cleanId] = job
            } else if (!isCurrentHubGen(hubGen) || loadSeqByMachine[cleanId] != seq) {
                job.cancel()
            }
        }
    }

    /** Opens an existing pane from a computer's terminal tree (Agent terminal if running an Agent, else standalone `pane:`). */
    fun openPane(
        machineId: String,
        pane: PaneItem,
        hostKind: String? = null,
        expectedHubGen: Long? = null,
    ) {
        val cleanId = machineId.trim()
        if (cleanId.isEmpty()) return
        val (hubGen, inHomeSpace) = synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            val loaded = state.value.terminalPanes.panesByMachine[cleanId]
            val isHome = loaded?.hosts.orEmpty().any { h ->
                (hostKind == null || h.kind.equals(hostKind, ignoreCase = true)) &&
                    h.workspaces.any { it.id == pane.workspaceId && it.isHome }
            }
            currentGenLocked() to isHome
        }
        val target = SpatialTerminalPanesModel.targetKeyForPane(cleanId, pane)
        val sid = pane.sessionId?.trim().orEmpty()
        if (sid.isNotEmpty()) {
            onOpenAgentTerminal(hubGen, target)
        } else {
            onOpenStandaloneTerminal(
                hubGen,
                target,
                SpatialTerminalPanesModel.paneDisplayTitle(pane),
                hostKind,
                pane.workspaceId.takeIf(String::isNotBlank),
                pane.tabId.takeIf(String::isNotBlank),
                pane.pane,
                inHomeSpace,
                false,
                null,
            )
        }
    }

    fun openHomeShell(
        machineId: String,
        reuse: Boolean = true,
        kind: String? = null,
        expectedHubGen: Long? = null,
    ) {
        val cleanId = machineId.trim()
        if (cleanId.isEmpty()) return
        val hubGen: Long
        var startNavToken: Long? = null
        val api: TerminalPanes?
        val activeScope: CoroutineScope
        var demoOpened: Pair<SessionKey, String>? = null
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            hubGen = currentGenLocked()
            val ui = state.value
            val machine = ui.machines.firstOrNull { it.id == cleanId }
            if (!SpatialTerminalPanesModel.canOpenHomeShell(machine, ui.terminalPanes, kind)) {
                if (SpatialTerminalPanesModel.canBrowseMachine(machine, ui.terminalPanes) && !ui.terminalPanes.canWrite) {
                    state.update { it.copy(terminalPanes = it.terminalPanes.withMachineError(cleanId, SpatialTerminalPanesModel.ERROR_READ_ONLY)) }
                }
                return
            }
            if (cleanId in ui.terminalPanes.busyMachines) return
            if (isDemoModeLocked()) {
                val current = ensureDemoPanesLocked(cleanId)
                val host = current.hosts.firstOrNull {
                    (kind == null || it.kind.equals(kind, ignoreCase = true)) && HostAbilities.of(it).homeSpace
                } ?: return
                val homeSpace = host.workspaces.firstOrNull { it.isHome }
                // Reuse the highest-numbered plain Home tab's first pane (matching server/internal/node/panes_home.go).
                val existingHomePane = if (reuse && homeSpace != null) {
                    SpatialTerminalPanesModel.selectNewestPlainHomePane(host, homeSpace.id)
                } else null
                if (existingHomePane != null) {
                    publishDemoPanesLocked(cleanId, current, SpatialTerminalPanesModel.FEEDBACK_HOME_SHELL_OPENED)
                    demoOpened = TerminalAddress.key(cleanId, existingHomePane.terminal.ifBlank { existingHomePane.pane }) to existingHomePane.pane
                } else if (homeSpace != null) {
                    demoPaneCounter += 1
                    val newPaneId = "w0:p$demoPaneCounter"
                    val newTabId = "tab-home-$demoPaneCounter"
                    val nextNum = (host.tabs.filter { it.workspaceId == homeSpace.id }.maxOfOrNull { it.number ?: 0 } ?: 0) + 1
                    val newTab = PaneTab(id = newTabId, workspaceId = homeSpace.id, label = "shell-$demoPaneCounter", number = nextNum)
                    val newPane = PaneItem(
                        pane = newPaneId,
                        terminal = "pane:$newPaneId",
                        tabId = newTabId,
                        workspaceId = homeSpace.id,
                        title = "zsh",
                        cwd = "~",
                        foreground = "zsh",
                    )
                    val updatedHost = host.copy(tabs = host.tabs + newTab, panes = host.panes + newPane)
                    val updated = current.copy(hosts = current.hosts.map { if (it === host) updatedHost else it })
                    publishDemoPanesLocked(cleanId, updated, SpatialTerminalPanesModel.FEEDBACK_HOME_SHELL_OPENED)
                    demoOpened = TerminalAddress.key(cleanId, newPane.terminal) to newPaneId
                }
                api = null
                activeScope = defaultScope
            } else {
                val live = activePanesApiLocked(hubGen) ?: return
                if (!live.canWrite(cleanId) || !live.supportsHomeSpace(cleanId)) return
                api = live
                activeScope = activeScopeLocked() ?: defaultScope
                startNavToken = advanceNavTokenLocked()
                state.update { current ->
                    current.copy(
                        terminalPanes = current.terminalPanes.copy(
                            busyMachines = current.terminalPanes.busyMachines + cleanId,
                            errorsByMachine = current.terminalPanes.errorsByMachine - cleanId,
                        ),
                    )
                }
            }
        }
        demoOpened?.let { (paneKey, paneId) ->
            onOpenStandaloneTerminal(hubGen, paneKey, "", kind ?: "herdr", "ws-home-$cleanId", null, paneId, true, false, null)
            return
        }
        val liveApi = api ?: return
        val expectedNavToken = startNavToken
        val job = activeScope.launch {
            val result = runCatching { liveApi.openHomeShell(cleanId, reuse = reuse, kind = kind) }
            val err = result.exceptionOrNull()
            if (err is CancellationException) throw err
            var openedToLaunch: NewPaneTab? = null
            synchronized(hubStorageLock) {
                if (!isCurrentHubGen(hubGen)) return@launch
                mutationJobsByMachine.remove(cleanId)
                state.update { current ->
                    val tp = current.terminalPanes.copy(busyMachines = current.terminalPanes.busyMachines - cleanId)
                    if (result.isSuccess) {
                        val opened = result.getOrThrow()
                        if (opened.terminal.isNotBlank() || opened.pane.isNotBlank()) {
                            openedToLaunch = opened
                        }
                        current.copy(terminalPanes = tp.withMachineFeedback(cleanId, SpatialTerminalPanesModel.FEEDBACK_HOME_SHELL_OPENED))
                    } else {
                        current.copy(
                            terminalPanes = tp.withMachineError(
                                cleanId,
                                SpatialTerminalPanesModel.formatHomeShellError(err!!, current.selectedLanguageTag),
                            ),
                        )
                    }
                }
            }
            openedToLaunch?.let { opened ->
                val rawTerminal = opened.terminal.trim().ifEmpty { opened.pane.trim() }
                if (rawTerminal.isNotEmpty()) {
                    onOpenStandaloneTerminal(
                        hubGen,
                        TerminalAddress.key(cleanId, rawTerminal),
                        "",
                        kind,
                        null,
                        opened.tabId,
                        opened.pane.ifBlank { rawTerminal.removePrefix(TerminalAddress.PREFIX) },
                        true,
                        true,
                        expectedNavToken,
                    )
                }
                refreshMachinePanes(cleanId, expectedHubGen = hubGen)
            }
        }
        registerMutationJob(hubGen, cleanId, job)
    }

    fun openNewTab(
        machineId: String,
        workspaceId: String,
        kind: String? = null,
        cwd: String? = null,
        expectedHubGen: Long? = null,
    ) {
        val cleanId = machineId.trim()
        val cleanWs = workspaceId.trim()
        val cleanCwd = cwd?.trim()?.takeIf(String::isNotEmpty)
        if (cleanId.isEmpty()) return
        val hubGen: Long
        var startNavToken: Long? = null
        val api: TerminalPanes?
        val activeScope: CoroutineScope
        var effectiveCwd = cleanCwd
        var newSpaceAllowed = false
        var demoOpened: Triple<SessionKey, String, String?>? = null
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            hubGen = currentGenLocked()
            val ui = state.value
            val machine = ui.machines.firstOrNull { it.id == cleanId }
            if (!SpatialTerminalPanesModel.canBrowseMachine(machine, ui.terminalPanes) || !ui.terminalPanes.canWrite) return
            if (cleanId in ui.terminalPanes.busyMachines) return
            newSpaceAllowed = ui.terminalPanes.newSpaceAvailable
            val loaded = ui.terminalPanes.panesByMachine[cleanId]
            if (loaded != null) {
                val targetHost = when {
                    kind != null -> loaded.hosts.firstOrNull { it.kind.equals(kind, ignoreCase = true) }
                    cleanWs.isNotEmpty() -> loaded.hosts.firstOrNull { h -> h.workspaces.any { it.id == cleanWs } }
                        ?: loaded.hosts.firstOrNull { it.newTab }
                    else -> loaded.hosts.firstOrNull { it.newTab }
                }
                if (targetHost == null || !targetHost.newTab) return
            }
            if (cleanWs.isEmpty()) {
                if (effectiveCwd == null) {
                    if (!newSpaceAllowed) return
                    effectiveCwd = "~"
                } else if (!newSpaceAllowed && !ui.terminalPanes.openInFolderAvailable) {
                    return
                }
            }
            if (isDemoModeLocked()) {
                val current = ensureDemoPanesLocked(cleanId)
                val host = current.hosts.firstOrNull {
                    (kind == null || it.kind.equals(kind, ignoreCase = true)) && it.newTab
                } ?: return
                val wsId = cleanWs.ifEmpty { host.workspaces.firstOrNull()?.id ?: "ws-home-$cleanId" }
                val updatedWorkspaces = if (host.workspaces.any { it.id == wsId }) {
                    host.workspaces
                } else {
                    host.workspaces + PaneSpace(id = wsId, label = effectiveCwd ?: "~", cwd = effectiveCwd ?: "~")
                }
                demoPaneCounter += 1
                val paneId = "w1:p$demoPaneCounter"
                val tabId = "tab-$demoPaneCounter"
                val newTab = PaneTab(id = tabId, workspaceId = wsId, label = "tab-$demoPaneCounter", number = host.tabs.size + 1)
                val newPane = PaneItem(
                    pane = paneId,
                    terminal = "pane:$paneId",
                    tabId = tabId,
                    workspaceId = wsId,
                    title = "zsh",
                    cwd = effectiveCwd ?: host.workspaces.firstOrNull { it.id == wsId }?.cwd ?: "~",
                    foreground = "zsh",
                )
                val updatedHost = host.copy(
                    workspaces = updatedWorkspaces,
                    tabs = host.tabs + newTab,
                    panes = host.panes + newPane,
                )
                val updated = current.copy(hosts = current.hosts.map { if (it === host) updatedHost else it })
                publishDemoPanesLocked(cleanId, updated, SpatialTerminalPanesModel.FEEDBACK_TAB_OPENED)
                demoOpened = Triple(TerminalAddress.key(cleanId, newPane.terminal), paneId, tabId)
                api = null
                activeScope = defaultScope
            } else {
                val live = activePanesApiLocked(hubGen) ?: return
                if (!live.canWrite(cleanId)) return
                api = live
                activeScope = activeScopeLocked() ?: defaultScope
                startNavToken = advanceNavTokenLocked()
                state.update { current ->
                    current.copy(
                        terminalPanes = current.terminalPanes.copy(
                            busyMachines = current.terminalPanes.busyMachines + cleanId,
                            errorsByMachine = current.terminalPanes.errorsByMachine - cleanId,
                        ),
                    )
                }
            }
        }
        demoOpened?.let { (paneKey, paneId, tabId) ->
            onOpenStandaloneTerminal(hubGen, paneKey, "zsh", kind ?: "herdr", cleanWs.takeIf(String::isNotBlank), tabId, paneId, false, false, null)
            return
        }
        val liveApi = api ?: return
        val expectedNavToken = startNavToken
        val requestCwd = effectiveCwd
        val job = activeScope.launch {
            val result = runCatching {
                if (cleanWs.isEmpty() && cleanCwd != null && !newSpaceAllowed && liveApi.opensInFolder(cleanId)) {
                    liveApi.openInFolder(cleanId, cleanCwd, null)
                } else {
                    liveApi.newTab(cleanId, cleanWs, kind = kind, cwd = requestCwd)
                }
            }
            val err = result.exceptionOrNull()
            if (err is CancellationException) throw err
            var openedToLaunch: NewPaneTab? = null
            synchronized(hubStorageLock) {
                if (!isCurrentHubGen(hubGen)) return@launch
                mutationJobsByMachine.remove(cleanId)
                state.update { current ->
                    val tp = current.terminalPanes.copy(busyMachines = current.terminalPanes.busyMachines - cleanId)
                    if (result.isSuccess) {
                        openedToLaunch = result.getOrThrow()
                        current.copy(terminalPanes = tp.withMachineFeedback(cleanId, SpatialTerminalPanesModel.FEEDBACK_TAB_OPENED))
                    } else {
                        current.copy(
                            terminalPanes = tp.withMachineError(
                                cleanId,
                                SpatialErrorFormatting.formatUserFacingError(err!!, current.selectedLanguageTag),
                            ),
                        )
                    }
                }
            }
            openedToLaunch?.let { opened ->
                val rawTerminal = opened.terminal.trim().ifEmpty { opened.pane.trim() }
                if (rawTerminal.isNotEmpty()) {
                    onOpenStandaloneTerminal(
                        hubGen,
                        TerminalAddress.key(cleanId, rawTerminal),
                        "zsh",
                        kind,
                        cleanWs.takeIf(String::isNotBlank),
                        opened.tabId,
                        opened.pane.ifBlank { rawTerminal.removePrefix(TerminalAddress.PREFIX) },
                        false,
                        true,
                        expectedNavToken,
                    )
                }
                refreshMachinePanes(cleanId, expectedHubGen = hubGen)
            }
        }
        registerMutationJob(hubGen, cleanId, job)
    }

    fun splitPane(
        machineId: String,
        pane: String,
        direction: PaneSplitDirection,
        hostKind: String? = null,
        expectedHubGen: Long? = null,
    ) {
        val cleanId = machineId.trim()
        val cleanPane = pane.trim()
        if (cleanId.isEmpty() || cleanPane.isEmpty()) return
        val hubGen: Long
        var startNavToken: Long? = null
        val api: TerminalPanes?
        val activeScope: CoroutineScope
        var demoOpened: Triple<SessionKey, String, PaneItem>? = null
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            hubGen = currentGenLocked()
            val ui = state.value
            val machine = ui.machines.firstOrNull { it.id == cleanId }
            if (!SpatialTerminalPanesModel.canBrowseMachine(machine, ui.terminalPanes) || !ui.terminalPanes.canWrite) return
            if (!ui.terminalPanes.hostAbilities.forHost(cleanId, hostKind).split) return
            if (cleanId in ui.terminalPanes.busyMachines) return
            if (isDemoModeLocked()) {
                val current = ensureDemoPanesLocked(cleanId)
                val host = current.hosts.firstOrNull { h -> h.panes.any { it.pane == cleanPane } } ?: return
                val source = host.panes.first { it.pane == cleanPane }
                demoPaneCounter += 1
                val newPaneId = "w1:p$demoPaneCounter"
                val newPane = PaneItem(
                    pane = newPaneId,
                    terminal = "pane:$newPaneId",
                    tabId = source.tabId,
                    workspaceId = source.workspaceId,
                    title = "zsh (split)",
                    cwd = source.cwd,
                    foreground = "zsh",
                )
                val updatedHost = host.copy(panes = host.panes + newPane)
                val updated = current.copy(hosts = current.hosts.map { if (it === host) updatedHost else it })
                publishDemoPanesLocked(cleanId, updated, SpatialTerminalPanesModel.FEEDBACK_PANE_SPLIT)
                demoOpened = Triple(TerminalAddress.key(cleanId, newPane.terminal), host.kind, newPane)
                api = null
                activeScope = defaultScope
            } else {
                val live = activePanesApiLocked(hubGen) ?: return
                if (!live.canWrite(cleanId)) return
                api = live
                activeScope = activeScopeLocked() ?: defaultScope
                startNavToken = advanceNavTokenLocked()
                state.update { current ->
                    current.copy(
                        terminalPanes = current.terminalPanes.copy(
                            busyMachines = current.terminalPanes.busyMachines + cleanId,
                            errorsByMachine = current.terminalPanes.errorsByMachine - cleanId,
                        ),
                    )
                }
            }
        }
        demoOpened?.let { (paneKey, kind, newPane) ->
            onOpenStandaloneTerminal(
                hubGen,
                paneKey,
                SpatialTerminalPanesModel.paneDisplayTitle(newPane),
                kind,
                newPane.workspaceId.takeIf(String::isNotBlank),
                newPane.tabId.takeIf(String::isNotBlank),
                newPane.pane,
                false,
                false,
                null,
            )
            return
        }
        val liveApi = api ?: return
        val expectedNavToken = startNavToken
        val job = activeScope.launch {
            val result = runCatching { liveApi.splitPane(cleanId, cleanPane, direction) }
            val err = result.exceptionOrNull()
            if (err is CancellationException) throw err
            var openedKey: SessionKey? = null
            var openedPaneId = ""
            synchronized(hubStorageLock) {
                if (!isCurrentHubGen(hubGen)) return@launch
                mutationJobsByMachine.remove(cleanId)
                state.update { current ->
                    val tp = current.terminalPanes.copy(busyMachines = current.terminalPanes.busyMachines - cleanId)
                    if (result.isSuccess) {
                        val split = result.getOrThrow()
                        val raw = split.terminal.trim().ifEmpty { split.pane.trim() }
                        if (raw.isNotEmpty()) {
                            openedKey = TerminalAddress.key(cleanId, raw)
                            openedPaneId = split.pane.ifBlank { raw.removePrefix(TerminalAddress.PREFIX) }
                        }
                        current.copy(terminalPanes = tp.withMachineFeedback(cleanId, SpatialTerminalPanesModel.FEEDBACK_PANE_SPLIT))
                    } else {
                        current.copy(
                            terminalPanes = tp.withMachineError(
                                cleanId,
                                SpatialErrorFormatting.formatUserFacingError(err!!, current.selectedLanguageTag),
                            ),
                        )
                    }
                }
            }
            openedKey?.let { key ->
                onOpenStandaloneTerminal(hubGen, key, "zsh", hostKind, null, null, openedPaneId, false, true, expectedNavToken)
                refreshMachinePanes(cleanId, expectedHubGen = hubGen)
            }
        }
        registerMutationJob(hubGen, cleanId, job)
    }

    fun renameTab(
        machineId: String,
        tabId: String,
        label: String,
        hostKind: String? = null,
        expectedHubGen: Long? = null,
    ) {
        val cleanId = machineId.trim()
        val cleanTab = tabId.trim()
        val normalized = normalizeTabLabel(label)
        if (cleanId.isEmpty() || cleanTab.isEmpty()) return
        if (!SpatialTerminalPanesModel.isValidTabLabel(normalized)) {
            synchronized(hubStorageLock) {
                if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
                state.update { it.copy(terminalPanes = it.terminalPanes.withMachineError(cleanId, SpatialTerminalPanesModel.ERROR_INVALID_TAB_LABEL)) }
            }
            return
        }
        val hubGen: Long
        val api: TerminalPanes?
        val activeScope: CoroutineScope
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            hubGen = currentGenLocked()
            val ui = state.value
            val machine = ui.machines.firstOrNull { it.id == cleanId }
            if (!SpatialTerminalPanesModel.canBrowseMachine(machine, ui.terminalPanes) || !ui.terminalPanes.canWrite) return
            if (!ui.terminalPanes.hostAbilities.forHost(cleanId, hostKind).rename) return
            if (cleanId in ui.terminalPanes.busyMachines) return
            if (isDemoModeLocked()) {
                val current = ensureDemoPanesLocked(cleanId)
                val updated = current.copy(
                    hosts = current.hosts.map { host ->
                        host.copy(tabs = host.tabs.map { tab -> if (tab.id == cleanTab) tab.copy(label = normalized) else tab })
                    },
                )
                publishDemoPanesLocked(cleanId, updated, SpatialTerminalPanesModel.FEEDBACK_TAB_RENAMED)
                return
            }
            val live = activePanesApiLocked(hubGen) ?: return
            if (!live.canWrite(cleanId)) return
            api = live
            activeScope = activeScopeLocked() ?: defaultScope
            state.update { current ->
                current.copy(
                    terminalPanes = current.terminalPanes.copy(
                        busyMachines = current.terminalPanes.busyMachines + cleanId,
                        errorsByMachine = current.terminalPanes.errorsByMachine - cleanId,
                    ),
                )
            }
        }
        val liveApi = api ?: return
        val job = activeScope.launch {
            val result = runCatching { liveApi.renameTab(cleanId, cleanTab, normalized, hostKind) }
            val err = result.exceptionOrNull()
            if (err is CancellationException) throw err
            var succeeded = false
            synchronized(hubStorageLock) {
                if (!isCurrentHubGen(hubGen)) return@launch
                mutationJobsByMachine.remove(cleanId)
                state.update { current ->
                    val tp = current.terminalPanes.copy(busyMachines = current.terminalPanes.busyMachines - cleanId)
                    if (result.isSuccess) {
                        succeeded = true
                        current.copy(terminalPanes = tp.withMachineFeedback(cleanId, SpatialTerminalPanesModel.FEEDBACK_TAB_RENAMED))
                    } else {
                        current.copy(
                            terminalPanes = tp.withMachineError(
                                cleanId,
                                SpatialErrorFormatting.formatUserFacingError(err!!, current.selectedLanguageTag),
                            ),
                        )
                    }
                }
            }
            if (succeeded) refreshMachinePanes(cleanId, expectedHubGen = hubGen)
        }
        registerMutationJob(hubGen, cleanId, job)
    }

    fun closePane(
        machineId: String,
        pane: String,
        terminalAddress: String? = null,
        hostKind: String? = null,
        expectedHubGen: Long? = null,
    ) {
        val cleanId = machineId.trim()
        val cleanPane = pane.trim()
        if (cleanId.isEmpty() || cleanPane.isEmpty()) return
        val paneKey = TerminalAddress.key(cleanId, terminalAddress?.trim()?.takeIf(String::isNotEmpty) ?: cleanPane)
        val hubGen: Long
        val api: TerminalPanes?
        val activeScope: CoroutineScope
        var demoClosed = false
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            hubGen = currentGenLocked()
            val ui = state.value
            val machine = ui.machines.firstOrNull { it.id == cleanId }
            if (!SpatialTerminalPanesModel.canBrowseMachine(machine, ui.terminalPanes) || !ui.terminalPanes.canWrite) return
            if (!ui.terminalPanes.hostAbilities.forHost(cleanId, hostKind).closePane) return
            if (cleanId in ui.terminalPanes.busyMachines) return
            if (isDemoModeLocked()) {
                val current = ensureDemoPanesLocked(cleanId)
                val updated = current.copy(
                    hosts = current.hosts.map { host ->
                        val remainingPanes = host.panes.filterNot { it.pane == cleanPane }
                        val remainingTabIds = remainingPanes.map { it.tabId }.toSet()
                        host.copy(
                            panes = remainingPanes,
                            tabs = host.tabs.filter { it.id in remainingTabIds },
                        )
                    },
                )
                publishDemoPanesLocked(cleanId, updated, SpatialTerminalPanesModel.FEEDBACK_PANE_CLOSED)
                demoClosed = true
                api = null
                activeScope = defaultScope
            } else {
                val live = activePanesApiLocked(hubGen) ?: return
                if (!live.canWrite(cleanId)) return
                api = live
                activeScope = activeScopeLocked() ?: defaultScope
                state.update { current ->
                    current.copy(
                        terminalPanes = current.terminalPanes.copy(
                            busyMachines = current.terminalPanes.busyMachines + cleanId,
                            errorsByMachine = current.terminalPanes.errorsByMachine - cleanId,
                        ),
                    )
                }
            }
        }
        if (demoClosed) {
            onCloseStandaloneTerminals(hubGen, setOf(paneKey))
            return
        }
        val liveApi = api ?: return
        val job = activeScope.launch {
            val result = runCatching { liveApi.close(cleanId, cleanPane) }
            val err = result.exceptionOrNull()
            if (err is CancellationException) throw err
            var succeeded = false
            synchronized(hubStorageLock) {
                if (!isCurrentHubGen(hubGen)) return@launch
                mutationJobsByMachine.remove(cleanId)
                state.update { current ->
                    val tp = current.terminalPanes.copy(busyMachines = current.terminalPanes.busyMachines - cleanId)
                    if (result.isSuccess) {
                        succeeded = true
                        current.copy(terminalPanes = tp.withMachineFeedback(cleanId, SpatialTerminalPanesModel.FEEDBACK_PANE_CLOSED))
                    } else {
                        current.copy(
                            terminalPanes = tp.withMachineError(
                                cleanId,
                                SpatialErrorFormatting.formatUserFacingError(err!!, current.selectedLanguageTag),
                            ),
                        )
                    }
                }
            }
            if (succeeded) {
                onCloseStandaloneTerminals(hubGen, setOf(paneKey))
                refreshMachinePanes(cleanId, expectedHubGen = hubGen)
            }
        }
        registerMutationJob(hubGen, cleanId, job)
    }

    fun closeTab(
        machineId: String,
        tabId: String,
        hostKind: String? = null,
        paneTerminalsInTab: List<String> = emptyList(),
        expectedHubGen: Long? = null,
    ) {
        val cleanId = machineId.trim()
        val cleanTab = tabId.trim()
        if (cleanId.isEmpty() || cleanTab.isEmpty()) return
        val closedKeys = paneTerminalsInTab.mapNotNull { raw ->
            raw.trim().takeIf(String::isNotEmpty)?.let { TerminalAddress.key(cleanId, it) }
        }.toSet()
        val hubGen: Long
        val api: TerminalPanes?
        val activeScope: CoroutineScope
        var demoClosedKeys: Set<SessionKey>? = null
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            hubGen = currentGenLocked()
            val ui = state.value
            val machine = ui.machines.firstOrNull { it.id == cleanId }
            if (!SpatialTerminalPanesModel.canBrowseMachine(machine, ui.terminalPanes) || !ui.terminalPanes.canWrite) return
            if (!ui.terminalPanes.hostAbilities.forHost(cleanId, hostKind).closeTab) return
            if (cleanId in ui.terminalPanes.busyMachines) return
            if (isDemoModeLocked()) {
                val current = ensureDemoPanesLocked(cleanId)
                val removedKeys = current.hosts.flatMap { it.panes }
                    .filter { it.tabId == cleanTab }
                    .map { TerminalAddress.key(cleanId, it.terminal.ifBlank { it.pane }) }
                    .toSet()
                val updated = current.copy(
                    hosts = current.hosts.map { host ->
                        host.copy(
                            tabs = host.tabs.filterNot { it.id == cleanTab },
                            panes = host.panes.filterNot { it.tabId == cleanTab },
                        )
                    },
                )
                publishDemoPanesLocked(cleanId, updated, SpatialTerminalPanesModel.FEEDBACK_TAB_CLOSED)
                demoClosedKeys = closedKeys + removedKeys
                api = null
                activeScope = defaultScope
            } else {
                val live = activePanesApiLocked(hubGen) ?: return
                if (!live.canWrite(cleanId)) return
                api = live
                activeScope = activeScopeLocked() ?: defaultScope
                state.update { current ->
                    current.copy(
                        terminalPanes = current.terminalPanes.copy(
                            busyMachines = current.terminalPanes.busyMachines + cleanId,
                            errorsByMachine = current.terminalPanes.errorsByMachine - cleanId,
                        ),
                    )
                }
            }
        }
        demoClosedKeys?.let { keys ->
            if (keys.isNotEmpty()) onCloseStandaloneTerminals(hubGen, keys)
            return
        }
        val liveApi = api ?: return
        val job = activeScope.launch {
            val result = runCatching { liveApi.closeTab(cleanId, cleanTab, hostKind) }
            val err = result.exceptionOrNull()
            if (err is CancellationException) throw err
            var succeeded = false
            synchronized(hubStorageLock) {
                if (!isCurrentHubGen(hubGen)) return@launch
                mutationJobsByMachine.remove(cleanId)
                state.update { current ->
                    val tp = current.terminalPanes.copy(busyMachines = current.terminalPanes.busyMachines - cleanId)
                    if (result.isSuccess) {
                        succeeded = true
                        current.copy(terminalPanes = tp.withMachineFeedback(cleanId, SpatialTerminalPanesModel.FEEDBACK_TAB_CLOSED))
                    } else {
                        current.copy(
                            terminalPanes = tp.withMachineError(
                                cleanId,
                                SpatialErrorFormatting.formatUserFacingError(err!!, current.selectedLanguageTag),
                            ),
                        )
                    }
                }
            }
            if (succeeded) {
                if (closedKeys.isNotEmpty()) onCloseStandaloneTerminals(hubGen, closedKeys)
                refreshMachinePanes(cleanId, expectedHubGen = hubGen)
            }
        }
        registerMutationJob(hubGen, cleanId, job)
    }

    /** Step 1 of 2-step Close Finished: previews finished candidates without closing anything. */
    fun previewCloseFinished(machineId: String, expectedHubGen: Long? = null) {
        val cleanId = machineId.trim()
        if (cleanId.isEmpty()) return
        val hubGen: Long
        val api: TerminalPanes?
        val activeScope: CoroutineScope
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            hubGen = currentGenLocked()
            val ui = state.value
            val machine = ui.machines.firstOrNull { it.id == cleanId }
            if (!SpatialTerminalPanesModel.canBrowseMachine(machine, ui.terminalPanes) || !ui.terminalPanes.canWrite) return
            if (cleanId in ui.terminalPanes.busyMachines) return
            if (isDemoModeLocked()) {
                val current = ensureDemoPanesLocked(cleanId)
                val candidates = current.hosts.flatMap { it.panes }
                    .filter { !it.agentSession.isNullOrBlank() && it.sessionId.isNullOrBlank() }
                    .map {
                        FinishedPane(
                            pane = it.pane,
                            sessionId = it.agentSession.orEmpty(),
                            tabId = it.tabId,
                            workspaceId = it.workspaceId,
                            why = "agent_stopped",
                        )
                    }
                state.update { st ->
                    val tp = st.terminalPanes
                    if (candidates.isEmpty()) {
                        st.copy(
                            terminalPanes = tp.copy(finishedPreviewByMachine = tp.finishedPreviewByMachine - cleanId)
                                .withMachineFeedback(cleanId, SpatialTerminalPanesModel.FEEDBACK_NO_FINISHED),
                        )
                    } else {
                        st.copy(
                            terminalPanes = tp.copy(
                                finishedPreviewByMachine = tp.finishedPreviewByMachine + (cleanId to FinishedPanes(closed = candidates)),
                                errorsByMachine = tp.errorsByMachine - cleanId,
                            ),
                        )
                    }
                }
                return
            }
            val live = activePanesApiLocked(hubGen) ?: return
            if (!live.canWrite(cleanId)) return
            api = live
            activeScope = activeScopeLocked() ?: defaultScope
            state.update { current ->
                current.copy(
                    terminalPanes = current.terminalPanes.copy(
                        busyMachines = current.terminalPanes.busyMachines + cleanId,
                        errorsByMachine = current.terminalPanes.errorsByMachine - cleanId,
                    ),
                )
            }
        }
        val liveApi = api ?: return
        val job = activeScope.launch {
            val result = runCatching { liveApi.closeFinished(cleanId, preview = true) }
            val err = result.exceptionOrNull()
            if (err is CancellationException) throw err
            synchronized(hubStorageLock) {
                if (!isCurrentHubGen(hubGen)) return@launch
                mutationJobsByMachine.remove(cleanId)
                state.update { current ->
                    val tp = current.terminalPanes.copy(busyMachines = current.terminalPanes.busyMachines - cleanId)
                    if (result.isSuccess) {
                        val preview = result.getOrThrow()
                        if (preview.closed.isEmpty()) {
                            current.copy(
                                terminalPanes = tp.copy(finishedPreviewByMachine = tp.finishedPreviewByMachine - cleanId)
                                    .withMachineFeedback(cleanId, SpatialTerminalPanesModel.FEEDBACK_NO_FINISHED),
                            )
                        } else {
                            current.copy(
                                terminalPanes = tp.copy(
                                    finishedPreviewByMachine = tp.finishedPreviewByMachine + (cleanId to preview),
                                ),
                            )
                        }
                    } else {
                        current.copy(
                            terminalPanes = tp.withMachineError(
                                cleanId,
                                SpatialErrorFormatting.formatUserFacingError(err!!, current.selectedLanguageTag),
                            ),
                        )
                    }
                }
            }
        }
        registerMutationJob(hubGen, cleanId, job)
    }

    /** Step 2 of 2-step Close Finished: sends ONLY the exact pane IDs from the active machine preview. */
    fun confirmCloseFinished(machineId: String, paneIds: List<String>, expectedHubGen: Long? = null) {
        val cleanId = machineId.trim()
        val cleanPanes = paneIds.map(String::trim).filter(String::isNotEmpty).distinct()
        if (cleanId.isEmpty() || cleanPanes.isEmpty()) return
        val hubGen: Long
        val api: TerminalPanes?
        val activeScope: CoroutineScope
        val confirmedPanes: List<String>
        var demoClosedKeys: Set<SessionKey>? = null
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            hubGen = currentGenLocked()
            val ui = state.value
            val machine = ui.machines.firstOrNull { it.id == cleanId }
            if (!SpatialTerminalPanesModel.canBrowseMachine(machine, ui.terminalPanes) || !ui.terminalPanes.canWrite) return
            if (cleanId in ui.terminalPanes.busyMachines) return
            val preview = ui.terminalPanes.finishedPreviewByMachine[cleanId] ?: return
            val previewIds = preview.closed.map { it.pane.trim() }.filter(String::isNotEmpty).distinct()
            if (previewIds.isEmpty() || cleanPanes.toSet() != previewIds.toSet()) return
            confirmedPanes = previewIds
            if (isDemoModeLocked()) {
                val current = ensureDemoPanesLocked(cleanId)
                val targetSet = confirmedPanes.toSet()
                val eligibleSet = current.hosts.flatMap { it.panes }
                    .filter { it.pane in targetSet && !it.agentSession.isNullOrBlank() && it.sessionId.isNullOrBlank() }
                    .map { it.pane }
                    .toSet()
                val removedKeys = current.hosts.flatMap { it.panes }
                    .filter { it.pane in eligibleSet }
                    .map { TerminalAddress.key(cleanId, it.terminal.ifBlank { it.pane }) }
                    .toSet()
                val updated = current.copy(
                    hosts = current.hosts.map { host ->
                        val remaining = host.panes.filterNot { it.pane in eligibleSet }
                        val remainingTabs = remaining.map { it.tabId }.toSet()
                        host.copy(panes = remaining, tabs = host.tabs.filter { it.id in remainingTabs })
                    },
                )
                publishDemoPanesLocked(cleanId, updated, SpatialTerminalPanesModel.FEEDBACK_FINISHED_CLOSED, count = removedKeys.size)
                demoClosedKeys = removedKeys
                api = null
                activeScope = defaultScope
            } else {
                val live = activePanesApiLocked(hubGen) ?: return
                if (!live.canWrite(cleanId)) return
                api = live
                activeScope = activeScopeLocked() ?: defaultScope
                state.update { current ->
                    current.copy(
                        terminalPanes = current.terminalPanes.copy(
                            busyMachines = current.terminalPanes.busyMachines + cleanId,
                            errorsByMachine = current.terminalPanes.errorsByMachine - cleanId,
                        ),
                    )
                }
            }
        }
        demoClosedKeys?.let { keys ->
            if (keys.isNotEmpty()) onCloseStandaloneTerminals(hubGen, keys)
            return
        }
        val liveApi = api ?: return
        val job = activeScope.launch {
            val result = runCatching { liveApi.closeFinished(cleanId, preview = false, panes = confirmedPanes) }
            val err = result.exceptionOrNull()
            if (err is CancellationException) throw err
            var closedKeys: Set<SessionKey> = emptySet()
            var succeeded = false
            synchronized(hubStorageLock) {
                if (!isCurrentHubGen(hubGen)) return@launch
                mutationJobsByMachine.remove(cleanId)
                state.update { current ->
                    val tp = current.terminalPanes.copy(
                        busyMachines = current.terminalPanes.busyMachines - cleanId,
                        finishedPreviewByMachine = current.terminalPanes.finishedPreviewByMachine - cleanId,
                    )
                    if (result.isSuccess) {
                        succeeded = true
                        val outcome = result.getOrThrow()
                        closedKeys = outcome.closed.map { TerminalAddress.key(cleanId, it.pane) }.toSet()
                        current.copy(
                            terminalPanes = tp.withMachineFeedback(
                                cleanId,
                                SpatialTerminalPanesModel.FEEDBACK_FINISHED_CLOSED,
                                count = outcome.closed.size,
                            ),
                        )
                    } else {
                        current.copy(
                            terminalPanes = tp.withMachineError(
                                cleanId,
                                SpatialErrorFormatting.formatUserFacingError(err!!, current.selectedLanguageTag),
                            ),
                        )
                    }
                }
            }
            if (succeeded) {
                if (closedKeys.isNotEmpty()) onCloseStandaloneTerminals(hubGen, closedKeys)
                refreshMachinePanes(cleanId, expectedHubGen = hubGen)
            }
        }
        registerMutationJob(hubGen, cleanId, job)
    }

    fun dismissFinishedPreview(machineId: String, expectedHubGen: Long? = null) {
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            state.update { current ->
                current.copy(
                    terminalPanes = current.terminalPanes.copy(
                        finishedPreviewByMachine = current.terminalPanes.finishedPreviewByMachine - machineId,
                    ),
                )
            }
        }
    }

    fun dismissMachineError(machineId: String, expectedHubGen: Long? = null) {
        synchronized(hubStorageLock) {
            if (expectedHubGen != null && currentGenLocked() != expectedHubGen) return
            state.update { current ->
                current.copy(
                    terminalPanes = current.terminalPanes.copy(
                        errorsByMachine = current.terminalPanes.errorsByMachine - machineId,
                    ),
                )
            }
        }
    }

    private fun registerMutationJob(hubGen: Long, machineId: String, job: Job) {
        synchronized(hubStorageLock) {
            if (!isCurrentHubGen(hubGen)) {
                job.cancel()
            } else if (job.isActive) {
                mutationJobsByMachine[machineId] = job
            }
        }
    }
}
