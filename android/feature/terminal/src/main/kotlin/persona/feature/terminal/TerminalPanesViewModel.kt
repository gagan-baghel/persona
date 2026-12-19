package persona.feature.terminal

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import persona.core.contracts.Machine
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.FinishedPanes
import persona.core.contracts.api.MAX_TAB_LABEL_LENGTH
import persona.core.contracts.api.MachineManagement
import persona.core.contracts.api.NewPaneTab
import persona.core.contracts.api.PaneGitOp
import persona.core.contracts.api.PaneGitResult
import persona.core.contracts.api.PaneItem
import persona.core.contracts.api.PaneSplitDirection
import persona.core.contracts.api.PanesResponse
import persona.core.contracts.api.SessionsRepository
import persona.core.contracts.api.TerminalAddress
import persona.core.contracts.api.TerminalPanes
import persona.core.contracts.api.normalizeTabLabel
import persona.core.domain.engines.HostAbilities
import kotlinx.coroutines.*
import kotlinx.coroutines.flow.*

/** One machine's listing: what was last read (kept when a later read fails, so the list does not blink out) and why the last read failed. */
data class MachinePanes(val response: PanesResponse? = null, val error: String? = null)

/** A machine of the "Terminal" page with its tree; [listing] is null until its first read came back. */
data class TerminalMachine(
    val machine: Machine,
    val listing: MachinePanes?,
    val spaces: List<TermSpace>,
    val canWrite: Boolean = true,
    /** The computer's home space (`role == "home"`) when present in [listing]. */
    val homeSpace: HomeSpaceInfo? = null,
    /** True when the hub announces `pane_home_space` and a host on this computer announces `abilities.home_space`. */
    val canOpenHome: Boolean = false,
)

/** The exact preview the user is confirming; new panes discovered later are never added to this batch. */
data class FinishedConfirmation(val machineId: String, val preview: FinishedPanes, val rows: List<TermPane>)

/** Launchers loaded for the "Run agent here…" sheet on one computer. */
data class RunHereLaunchersState(
    val machineId: String = "",
    val loading: Boolean = false,
    val launchers: List<AgentLauncher> = emptyList(),
    val error: String? = null,
)

data class TerminalPanesUiState(
    val machines: List<TerminalMachine> = emptyList(),
    /** A read is on the way (the first one, "Refresh" or a pull). */
    val busy: Boolean = false,
    /** The workspace a "New tab" is being opened in ("machine\nworkspace"). */
    val opening: String? = null,
)

sealed interface TerminalPanesEvent {
    /** Open this pane's terminal: [terminal] is its address. */
    data class Open(val machineId: String, val terminal: String, val title: String) : TerminalPanesEvent
    data class NewTabFailed(val error: String) : TerminalPanesEvent
    data class CloseFailed(val error: String) : TerminalPanesEvent
    data class Closed(val count: Int, val kept: Int = 0) : TerminalPanesEvent
    data object NoFinished : TerminalPanesEvent
    data class SplitCreated(val machineId: String, val terminal: String, val title: String) : TerminalPanesEvent
    data class SplitFailed(val error: String) : TerminalPanesEvent
    data class AgentStarted(val machineId: String, val sessionId: String, val displayName: String) : TerminalPanesEvent
    data class AgentStartFailed(val error: String) : TerminalPanesEvent
    data class GitFinished(val op: PaneGitOp, val result: PaneGitResult) : TerminalPanesEvent
    data class GitFailed(val op: PaneGitOp, val error: String) : TerminalPanesEvent
    data object TabClosed : TerminalPanesEvent
    data class CloseTabFailed(val error: String) : TerminalPanesEvent
    data object TabRenamed : TerminalPanesEvent
    data class RenameTabFailed(val error: String) : TerminalPanesEvent
}

/**
 * "Terminal" (docs/integrations/terminal.md "Standalone terminal"): every online machine's panes, read when the page is in front and every few seconds
 * while it stays (like the web, agents' states are live from the sessions already), and "New tab" in a workspace.
 */
class TerminalPanesViewModel(
    private val panes: TerminalPanes,
    private val sessions: SessionsRepository,
    private val machines: MachineManagement? = null,
) : ViewModel() {
    private val listing = MutableStateFlow<Map<String, MachinePanes>>(emptyMap())
    private val busy = MutableStateFlow(false)
    private val opening = MutableStateFlow<String?>(null)
    private val _events = MutableSharedFlow<TerminalPanesEvent>(extraBufferCapacity = 8)
    val events = _events.asSharedFlow()
    private val _confirmation = MutableStateFlow<FinishedConfirmation?>(null)
    val confirmation = _confirmation.asStateFlow()
    private val _closing = MutableStateFlow(false)
    val closing = _closing.asStateFlow()
    private val _closingMachine = MutableStateFlow<String?>(null)
    val closingMachine = _closingMachine.asStateFlow()
    private val _acting = MutableStateFlow(false)
    val acting = _acting.asStateFlow()
    private val _runHereLaunchers = MutableStateFlow(RunHereLaunchersState())
    val runHereLaunchers = _runHereLaunchers.asStateFlow()
    private var launchersJob: Job? = null

    val state: StateFlow<TerminalPanesUiState> = combine(sessions.machines, sessions.sessions, listing, busy, opening) { machines, all, read, reading, open ->
        // A machine of a hub without terminal_panes (another hub group) is left out: it has nothing to list.
        TerminalPanesUiState(machines.filter { panes.lists(it.id) }.map { machine ->
            val panesData = read[machine.id]
            val response = if (machine.online) panesData?.response else null
            val writable = machine.online && panes.canWrite(machine.id)
            TerminalMachine(
                machine = machine,
                listing = panesData,
                spaces = if (machine.online) terminalTree(machine.id, response, all, machine.home) else emptyList(),
                canWrite = writable,
                homeSpace = homeSpace(response),
                canOpenHome = machine.online && panes.supportsHomeSpace(machine.id) && homeHost(response) != null,
            )
        }, reading, open)
    }.stateIn(viewModelScope, SharingStarted.Eagerly, TerminalPanesUiState())

    /** Runs while the page is in front: a read now, then every [REFRESH_MILLIS]. */
    suspend fun poll() {
        while (currentCoroutineContext().isActive) {
            load(showBusy = listing.value.isEmpty())
            delay(REFRESH_MILLIS)
        }
    }

    fun refresh() { viewModelScope.launch { load(showBusy = true) } }

    fun previewFinished(machineId: String) = cleanup(machineId) {
        val preview = panes.closeFinished(machineId, preview = true)
        if (preview.closed.isEmpty()) _events.emit(TerminalPanesEvent.NoFinished)
        else {
            val bySession = sessions.sessions.value.filter { it.machineId == machineId }.associateBy { it.sessionId }
            val hosts = listing.value[machineId]?.response?.hosts.orEmpty()
            val listed = hosts.flatMap { it.panes }.associateBy { it.pane }
            val abilitiesByPane = hosts.flatMap { host ->
                val hostAbilities = HostAbilities.of(host)
                host.panes.map { it.pane to hostAbilities }
            }.toMap()
            val rows = preview.closed.map { candidate ->
                val item = (listed[candidate.pane] ?: PaneItem(candidate.pane)).copy(
                    agent = null, sessionId = null, agentSession = candidate.sessionId)
                pane(machineId, item, bySession[candidate.sessionId], null, abilitiesByPane[candidate.pane] ?: HostAbilities.ALL)
            }
            _confirmation.value = FinishedConfirmation(machineId, preview, rows)
        }
    }

    fun dismissFinished() { if (!_closing.value) _confirmation.value = null }

    fun confirmFinished() {
        val confirmed = _confirmation.value ?: return
        cleanup(confirmed.machineId) {
            val result = panes.closeFinished(confirmed.machineId, panes = confirmed.preview.closed.map { it.pane })
            _confirmation.value = null
            _events.emit(TerminalPanesEvent.Closed(result.closed.size, result.kept.size))
            afterMutation(confirmed.machineId, refreshSessions = true)
        }
    }

    fun close(machineId: String, pane: String) = cleanup(machineId) {
        panes.close(machineId, pane)
        _events.emit(TerminalPanesEvent.Closed(1))
        afterMutation(machineId, refreshSessions = true)
    }

    fun splitPane(machineId: String, pane: String, direction: PaneSplitDirection, title: String) = runAction(
        onError = { TerminalPanesEvent.SplitFailed(it) },
    ) {
        val result = panes.splitPane(machineId, pane, direction)
        val terminal = TerminalAddress.key(machineId, result.terminal.ifEmpty { result.pane }).sessionId
        _events.emit(TerminalPanesEvent.SplitCreated(machineId, terminal, title))
        afterMutation(machineId, refreshSessions = false)
    }

    fun loadLaunchersForRunHere(machineId: String) {
        launchersJob?.cancel()
        val manager = machines
        if (manager == null) {
            _runHereLaunchers.value = RunHereLaunchersState(machineId = machineId, loading = false)
            return
        }
        _runHereLaunchers.value = RunHereLaunchersState(machineId = machineId, loading = true)
        launchersJob = viewModelScope.launch {
            try {
                val eligible = manager.launchers(machineId)
                    .filter(AgentLauncher::canRunHere)
                    .sortedBy { it.health?.state == "blocked" }
                _runHereLaunchers.value = RunHereLaunchersState(machineId = machineId, loading = false, launchers = eligible)
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                _runHereLaunchers.value = RunHereLaunchersState(
                    machineId = machineId,
                    loading = false,
                    error = e.message.orEmpty().ifEmpty { e.javaClass.simpleName },
                )
            }
        }
    }

    fun runAgentInPane(machineId: String, pane: String, launcher: String, displayName: String = launcher) = runAction(
        onError = { TerminalPanesEvent.AgentStartFailed(it) },
    ) {
        val trimmed = launcher.trim()
        require(trimmed.isNotEmpty()) { "launcher is required" }
        val result = panes.runAgentInPane(machineId, pane, trimmed)
        _events.emit(TerminalPanesEvent.AgentStarted(machineId, result.sessionId.trim(), displayName.trim().ifEmpty { trimmed }))
        afterMutation(machineId, refreshSessions = true)
    }

    fun runGitAction(
        machineId: String,
        op: PaneGitOp,
        pane: String? = null,
        workspaceId: String? = null,
        kind: String? = null,
    ) = runAction(
        onError = { TerminalPanesEvent.GitFailed(op, it) },
    ) {
        val result = panes.gitPaneAction(machineId, op, pane = pane, workspaceId = workspaceId, kind = kind)
        _events.emit(TerminalPanesEvent.GitFinished(op, result))
        afterMutation(machineId, refreshSessions = false)
    }

    fun closeTab(machineId: String, tabId: String, kind: String?) = runAction(
        onError = { TerminalPanesEvent.CloseTabFailed(it) },
    ) {
        panes.closeTab(machineId, tabId, kind?.ifEmpty { null })
        _events.emit(TerminalPanesEvent.TabClosed)
        afterMutation(machineId, refreshSessions = true)
    }

    fun renameTab(machineId: String, tabId: String, label: String, kind: String?) {
        val normalized = normalizeTabLabel(label)
        if (normalized.isEmpty() || normalized.codePointCount(0, normalized.length) > MAX_TAB_LABEL_LENGTH) return
        runAction(onError = { TerminalPanesEvent.RenameTabFailed(it) }) {
            panes.renameTab(machineId, tabId, normalized, kind?.ifEmpty { null })
            _events.emit(TerminalPanesEvent.TabRenamed)
            afterMutation(machineId, refreshSessions = false)
        }
    }

    private suspend fun afterMutation(machineId: String, refreshSessions: Boolean) {
        load(listOf(machineId), showBusy = false)
        if (!refreshSessions) return
        // A later list failure cannot turn a confirmed mutation into a failed one.
        try { sessions.refresh() }
        catch (e: CancellationException) { throw e }
        catch (_: Exception) { }
    }

    private fun runAction(onError: (String) -> TerminalPanesEvent, block: suspend () -> Unit) {
        if (_acting.value || _closing.value) return
        _acting.value = true
        viewModelScope.launch {
            try { block() }
            catch (e: CancellationException) { throw e }
            catch (e: Exception) { _events.emit(onError(e.message.orEmpty().ifEmpty { e.javaClass.simpleName })) }
            finally { _acting.value = false }
        }
    }

    private fun cleanup(machineId: String, block: suspend () -> Unit) {
        if (_closing.value || _acting.value) return
        _closing.value = true
        _closingMachine.value = machineId
        viewModelScope.launch {
            try { block() }
            catch (e: CancellationException) { throw e }
            catch (e: Exception) { _events.emit(TerminalPanesEvent.CloseFailed(e.message.orEmpty())) }
            finally { _closing.value = false; _closingMachine.value = null }
        }
    }

    /** "New tab": a shell tab in [space], opened as a terminal once the hub answers. */
    fun newTab(machineId: String, space: TermSpace) = open(machineId, openingKey(machineId, space), if (space.isHome) "" else space.label) {
        if (space.isHome && panes.supportsHomeSpace(machineId)) panes.openHomeShell(machineId, reuse = false)
        else panes.newTab(machineId, space.id, space.host.ifEmpty { null })
    }

    /** Opens a shell in the computer's home space (My terminals), passing `reuse = false` for `+` new terminal. */
    fun openHomeShell(machineId: String, reuse: Boolean = false) = open(machineId, homeSpaceOpeningKey(machineId), "") {
        panes.openHomeShell(machineId, reuse = reuse)
    }

    /** Whether this machine's own hub can open a home-directory terminal. */
    fun opensNewSpaces(machineId: String) = panes.opensNewSpaces(machineId)

    /** "New Terminal": the first shell on a computer whose terminal host has no workspace yet. */
    fun newTerminal(machineId: String, kind: String) = open(machineId, homeOpeningKey(machineId, kind), "") {
        panes.newTab(machineId, "", kind.ifEmpty { null }, cwd = "~")
    }

    private fun open(machineId: String, id: String, title: String, request: suspend () -> NewPaneTab) {
        if (opening.value != null) return
        opening.value = id
        viewModelScope.launch {
            try {
                val tab = request()
                _events.emit(TerminalPanesEvent.Open(machineId, TerminalAddress.key(machineId, tab.terminal).sessionId, title))
                load(listOf(machineId), showBusy = false)
            } catch (e: CancellationException) { throw e }
            catch (e: Exception) { _events.emit(TerminalPanesEvent.NewTabFailed(e.message.orEmpty())) }
            finally { opening.value = null }
        }
    }

    private suspend fun load(ids: List<String> = online(), showBusy: Boolean) {
        if (ids.isEmpty()) return
        if (showBusy) busy.value = true
        try {
            coroutineScope {
                ids.map { id ->
                    async {
                        val read = try { MachinePanes(panes.panes(id)) }
                            catch (e: CancellationException) { throw e }
                            catch (e: Exception) { MachinePanes(listing.value[id]?.response, e.message.orEmpty().ifEmpty { e.javaClass.simpleName }) }
                        listing.update { it + (id to read) }
                    }
                }.awaitAll()
            }
        } finally { if (showBusy) busy.value = false }
    }

    private fun online() = sessions.machines.value.filter { it.online && panes.lists(it.id) }.map { it.id }

    companion object {
        /** How often the layout is read again while the page is in front (the web's REFRESH_MS). */
        const val REFRESH_MILLIS = 8_000L
    }
}
