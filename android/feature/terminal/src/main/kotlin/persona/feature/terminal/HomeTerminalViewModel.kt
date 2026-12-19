package persona.feature.terminal

import androidx.lifecycle.ViewModel
import androidx.lifecycle.viewModelScope
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharingStarted
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asSharedFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.stateIn
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import persona.core.contracts.api.HomeShellFailureKind
import persona.core.contracts.api.PanesResponse
import persona.core.contracts.api.SessionsRepository
import persona.core.contracts.api.TerminalAddress
import persona.core.contracts.api.TerminalPanes

/** One failed `POST /api/v1/machines/{mid}/panes {home: true}` attempt on a computer. */
data class HomeOpenFailure(
    val machineId: String,
    val atTerminal: String? = null,
    val kind: HomeShellFailureKind,
    val detail: String,
    val reuse: Boolean,
)

data class HomeTerminalUiState(
    val computers: List<HomeTerminalComputer> = emptyList(),
    val resolution: HomeTerminalResolution = HomeTerminalResolution.Reading,
    val listings: Map<String, HomeTerminalListing> = emptyMap(),
    val recency: HomeTerminalRecency = HomeTerminalRecency.EMPTY,
    val homeSpace: HomeSpaceInfo? = null,
    /** Plain shells of the current computer's My terminals strip, reflecting optimistic renames and pending closes. */
    val shells: List<HomeShell> = emptyList(),
    val closingTabIds: Set<String> = emptySet(),
    val openingMachineIds: Set<String> = emptySet(),
    val openFailure: HomeOpenFailure? = null,
    val canWrite: Boolean = false,
    val savedCommands: List<String> = SavedCommands.SHELL_DEFAULTS,
) {
    val currentMachineId: String? get() = resolution.machineId
    val currentComputer: HomeTerminalComputer?
        get() = currentMachineId?.let { mid -> computers.firstOrNull { it.id == mid } }
    val shownTerminalId: String?
        get() = (resolution as? HomeTerminalResolution.Show)?.terminalId
    val canAdd: Boolean
        get() = canWrite && currentMachineId != null && currentMachineId !in openingMachineIds &&
            (resolution is HomeTerminalResolution.Show || resolution is HomeTerminalResolution.Create || resolution is HomeTerminalResolution.Closed)
    val isOpeningCurrent: Boolean
        get() = currentMachineId != null && currentMachineId in openingMachineIds
}

sealed interface HomeTerminalEvent {
    data class TabRenamed(val name: String) : HomeTerminalEvent
    data class RenameTabFailed(val error: String) : HomeTerminalEvent
    data object TabClosed : HomeTerminalEvent
    data class CloseTabFailed(val error: String) : HomeTerminalEvent
}

/**
 * State machine for the native Terminal home space (`HomeTerminalRoute`, docs/integrations/terminal.md "Home space"):
 * remembers the last computer and shell locally, defaults to `reuse = true` and uses `reuse = false` for `+`,
 * handles `409 node_outdated` / offline / unsupported engines without switching computers, supports tab rename and
 * safe close without auto-opening a new shell, and persists device-local saved commands.
 */
class HomeTerminalViewModel(
    private val panes: TerminalPanes,
    private val sessions: SessionsRepository,
    private val preferences: TerminalPreferences = MemoryTerminalPreferences(),
    initialMachineId: String? = null,
    initialTerminalId: String? = null,
) : ViewModel() {
    private val selectedMachine = MutableStateFlow(initialMachineId?.takeIf(String::isNotBlank))
    private val selectedTerminal = MutableStateFlow(initialTerminalId?.takeIf(String::isNotBlank))
    private val listings = MutableStateFlow<Map<String, HomeTerminalListing>>(emptyMap())
    private val recency = MutableStateFlow(preferences.homeRecency)
    private val gone = MutableStateFlow<Set<String>>(emptySet())
    private val optimisticNames = MutableStateFlow<Map<String, String>>(emptyMap())
    private val closingTabs = MutableStateFlow<Set<String>>(emptySet())
    private val openingMachines = MutableStateFlow<Set<String>>(emptySet())
    private val openFailure = MutableStateFlow<HomeOpenFailure?>(null)
    private val savedCommands = MutableStateFlow(SavedCommands.resolve(preferences.savedCommands))
    private val autoAttempted = mutableSetOf<String>()
    private var computerSwitchGeneration: Long = 0L

    private val _events = MutableSharedFlow<HomeTerminalEvent>(extraBufferCapacity = 8)
    val events = _events.asSharedFlow()

    private val _busy = MutableStateFlow(false)
    val busy = _busy.asStateFlow()

    private data class LocalState(
        val selectedMachine: String?,
        val selectedTerminal: String?,
        val recency: HomeTerminalRecency,
        val gone: Set<String>,
        val optimisticNames: Map<String, String>,
        val closingTabs: Set<String>,
        val openingMachines: Set<String>,
        val openFailure: HomeOpenFailure?,
        val savedCommands: List<String>,
    )

    private val localState = combine(
        combine(selectedMachine, selectedTerminal, recency, gone) { mid, term, rec, goneSet ->
            Quad(mid, term, rec, goneSet)
        },
        combine(optimisticNames, closingTabs, openingMachines, openFailure, savedCommands) { names, closing, opening, failure, cmds ->
            Quint(names, closing, opening, failure, cmds)
        },
    ) { first, second ->
        LocalState(
            selectedMachine = first.a,
            selectedTerminal = first.b,
            recency = first.c,
            gone = first.d,
            optimisticNames = second.a,
            closingTabs = second.b,
            openingMachines = second.c,
            openFailure = second.d,
            savedCommands = second.e,
        )
    }

    val state: StateFlow<HomeTerminalUiState> = combine(
        sessions.machines,
        panes.homeSpaceAvailable,
        listings,
        localState,
    ) { machines, hubSupported, listingMap, local ->
        val computers = orderByRecency(
            machines.map { m ->
                HomeTerminalComputer(
                    id = m.id,
                    name = m.displayName,
                    online = m.online,
                    supportsHomeSpace = panes.supportsHomeSpace(m.id),
                )
            },
            local.recency,
        ) { it.id }

        val resolution = resolveHomeTerminal(
            hubSupported = hubSupported || computers.any { it.supportsHomeSpace },
            computers = computers,
            requestedMachineId = local.selectedMachine,
            requestedTerminalId = local.selectedTerminal,
            recency = local.recency,
            listings = listingMap,
            gone = local.gone,
        )

        val currentMid = resolution.machineId
        val currentResponse = currentMid?.let { listingMap[it]?.response }
        val space = homeSpace(currentResponse)
        val rawShells = space?.shells.orEmpty()
        val shells = if (currentMid == null) emptyList() else rawShells.mapNotNull { shell ->
            if (homeTerminalKey(currentMid, shell.id) in local.gone) return@mapNotNull null
            val key = tabKey(currentMid, shell.tabId)
            val overrideName = local.optimisticNames[key]
            if (overrideName != null) shell.copy(label = overrideName) else shell
        }
        val activeClosingTabs = if (currentMid == null) emptySet() else local.closingTabs
            .filter { it.startsWith("$currentMid\n") }
            .map { it.substringAfter('\n') }
            .toSet()
        val canWrite = currentMid != null &&
            computers.firstOrNull { it.id == currentMid }?.online == true &&
            panes.canWrite(currentMid)

        HomeTerminalUiState(
            computers = computers,
            resolution = resolution,
            listings = listingMap,
            recency = local.recency,
            homeSpace = space,
            shells = shells,
            closingTabIds = activeClosingTabs,
            openingMachineIds = local.openingMachines,
            openFailure = local.openFailure,
            canWrite = canWrite,
            savedCommands = local.savedCommands,
        )
    }.stateIn(viewModelScope, SharingStarted.Eagerly, HomeTerminalUiState())

    /** Polls online computers while the page is resumed. */
    suspend fun poll() {
        while (currentCoroutineContext().isActive) {
            loadAll()
            delay(REFRESH_MILLIS)
        }
    }

    fun refresh() {
        viewModelScope.launch { loadAll() }
    }

    fun reloadMachine(machineId: String) {
        viewModelScope.launch { loadMachines(listOf(machineId)) }
    }

    fun selectComputer(machineId: String) {
        computerSwitchGeneration += 1
        selectedMachine.value = machineId
        selectedTerminal.value = null
        openFailure.value = null
        autoAttempted.remove(machineId)
        viewModelScope.launch { loadMachines(listOf(machineId)) }
    }

    fun selectShell(machineId: String, terminalId: String) {
        if (selectedMachine.value != machineId && state.value.currentMachineId != machineId) {
            computerSwitchGeneration += 1
        }
        selectedMachine.value = machineId
        selectedTerminal.value = terminalId
        if (openFailure.value?.machineId == machineId && openFailure.value?.atTerminal != terminalId) {
            openFailure.value = null
        }
        noteShown(machineId, terminalId)
    }

    /** Records that [terminalId] on [machineId] is shown, updating device-local recency. */
    fun noteShown(machineId: String, terminalId: String) {
        val updated = recency.value.noteShown(machineId, terminalId)
        if (updated != recency.value) {
            recency.value = updated
            preferences.homeRecency = updated
        }
    }

    /** Triggers the initial `reuse = true` open once per machine when resolution is [HomeTerminalResolution.Create]. */
    fun autoOpenIfNeeded(machineId: String) {
        if (machineId in autoAttempted || machineId in openingMachines.value) return
        autoAttempted.add(machineId)
        openShell(machineId, reuse = true, atTerminal = null)
    }

    /** Opens a home-space shell: `reuse = true` reopens the last plain shell; `+` passes `reuse = false`. */
    fun openShell(machineId: String, reuse: Boolean, atTerminal: String? = state.value.shownTerminalId) {
        if (machineId in openingMachines.value) return
        val startGen = computerSwitchGeneration
        openingMachines.update { it + machineId }
        if (openFailure.value?.machineId == machineId) {
            openFailure.value = null
        }
        viewModelScope.launch {
            try {
                val created = panes.openHomeShell(machineId, reuse = reuse)
                val terminalId = TerminalAddress.key(machineId, created.terminal.ifEmpty { created.pane }).sessionId
                val key = homeTerminalKey(machineId, terminalId)
                gone.update { it - key }
                loadMachines(listOf(machineId))
                if (isStillFocusedOn(machineId, startGen)) {
                    noteShown(machineId, terminalId)
                    selectedMachine.value = machineId
                    selectedTerminal.value = terminalId
                    if (openFailure.value?.machineId == machineId) {
                        openFailure.value = null
                    }
                }
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                if (isStillFocusedOn(machineId, startGen)) {
                    val kind = HomeShellFailureKind.from(e)
                    openFailure.value = HomeOpenFailure(
                        machineId = machineId,
                        atTerminal = atTerminal,
                        kind = kind,
                        detail = e.message.orEmpty().ifEmpty { e.javaClass.simpleName },
                        reuse = reuse,
                    )
                }
            } finally {
                openingMachines.update { it - machineId }
            }
        }
    }

    /** Renames a tab in the home space optimistically, reverting if the hub refuses. */
    fun renameTab(machineId: String, tabId: String, rawLabel: String, hostKind: String?) {
        val currentLabel = state.value.shells.firstOrNull { it.tabId == tabId }?.label.orEmpty()
        val nextName = nextTabName(rawLabel, currentLabel) ?: return
        val key = tabKey(machineId, tabId)
        optimisticNames.update { it + (key to nextName) }
        viewModelScope.launch {
            try {
                panes.renameTab(machineId, tabId, nextName, hostKind?.ifEmpty { null })
                _events.emit(HomeTerminalEvent.TabRenamed(nextName))
                loadMachines(listOf(machineId))
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                _events.emit(HomeTerminalEvent.RenameTabFailed(e.message.orEmpty().ifEmpty { e.javaClass.simpleName }))
            } finally {
                optimisticNames.update { current ->
                    if (current[key] == nextName) current - key else current
                }
            }
        }
    }

    /**
     * Closes a tab in the home space (`tabs/close`). Moves to the adjacent remaining shell or enters
     * [HomeTerminalResolution.Closed] when none remain; never automatically opens a new shell after closing.
     */
    fun closeTab(machineId: String, shell: HomeShell, hostKind: String?) {
        val key = tabKey(machineId, shell.tabId)
        if (key in closingTabs.value) return
        val startGen = computerSwitchGeneration
        closingTabs.update { it + key }
        val response = listings.value[machineId]?.response
        val terminals = homeTabTerminals(response, shell.tabId).ifEmpty { listOf(shell.id) }
        viewModelScope.launch {
            try {
                panes.closeTab(machineId, shell.tabId, hostKind?.ifEmpty { null })
                // Check focus before updating recency/gone, since updating recency can immediately recompute `state`.
                val stillFocused = isStillFocusedOn(machineId, startGen)
                val liveShown = if (stillFocused) state.value.shownTerminalId else null
                val liveShells = if (stillFocused) state.value.shells else emptyList()
                val affectedShown = stillFocused && liveShown != null && liveShown in terminals
                val affectedSelected = stillFocused && selectedMachine.value == machineId && selectedTerminal.value in terminals

                val closedKeys = terminals.map { homeTerminalKey(machineId, it) }.toSet()
                gone.update { it + closedKeys }
                var nextRec = recency.value
                for (id in terminals) {
                    nextRec = nextRec.forgetShell(machineId, id)
                }
                if (nextRec != recency.value) {
                    recency.value = nextRec
                    preferences.homeRecency = nextRec
                }
                if (affectedShown || affectedSelected) {
                    selectedMachine.value = machineId
                    val next = nextShellAfterTabClose(
                        liveShells.filter { it.tabId == shell.tabId || tabKey(machineId, it.tabId) !in closingTabs.value },
                        shell.tabId,
                    )
                    // Keep the closed terminal selected while marked gone so resolution stays in Closed (never auto-create).
                    selectedTerminal.value = next ?: (liveShown ?: shell.id)
                }
                _events.emit(HomeTerminalEvent.TabClosed)
                loadMachines(listOf(machineId))
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                _events.emit(HomeTerminalEvent.CloseTabFailed(e.message.orEmpty().ifEmpty { e.javaClass.simpleName }))
            } finally {
                closingTabs.update { it - key }
            }
        }
    }

    /** True only when the user has not switched away from [machineId] since [expectedGeneration]. */
    private fun isStillFocusedOn(machineId: String, expectedGeneration: Long): Boolean =
        computerSwitchGeneration == expectedGeneration &&
            (selectedMachine.value == null || selectedMachine.value == machineId) &&
            state.value.currentMachineId == machineId

    // ── Device-local saved commands ──────────────────────────────────────────────

    fun addSavedCommand(raw: String) {
        val next = SavedCommands.add(savedCommands.value, raw) ?: return
        persistSavedCommands(next)
    }

    fun updateSavedCommand(index: Int, raw: String) {
        val next = SavedCommands.update(savedCommands.value, index, raw) ?: return
        persistSavedCommands(next)
    }

    fun removeSavedCommand(index: Int) {
        val next = SavedCommands.remove(savedCommands.value, index)
        persistSavedCommands(next)
    }

    fun moveSavedCommand(index: Int, delta: Int) {
        val next = SavedCommands.move(savedCommands.value, index, delta)
        if (next == savedCommands.value) return
        persistSavedCommands(next)
    }

    fun resetSavedCommands() {
        preferences.savedCommands = null
        savedCommands.value = SavedCommands.SHELL_DEFAULTS
    }

    private fun persistSavedCommands(next: List<String>) {
        preferences.savedCommands = next
        savedCommands.value = next
    }

    private suspend fun loadAll() {
        val ids = sessions.machines.value.filter { it.online && panes.lists(it.id) }.map { it.id }
        loadMachines(ids)
    }

    private suspend fun loadMachines(ids: List<String>) {
        if (ids.isEmpty()) return
        _busy.value = true
        try {
            coroutineScope {
                ids.map { id ->
                    async {
                        val read = try {
                            HomeTerminalListing(response = panes.panes(id))
                        } catch (e: CancellationException) {
                            throw e
                        } catch (e: Exception) {
                            HomeTerminalListing(
                                response = listings.value[id]?.response,
                                error = e.message.orEmpty().ifEmpty { e.javaClass.simpleName },
                            )
                        }
                        listings.update { it + (id to read) }
                        read.response?.let { reconcileGone(id, it) }
                    }
                }.awaitAll()
            }
        } finally {
            _busy.value = false
        }
    }

    private fun reconcileGone(machineId: String, response: PanesResponse) {
        val currentMid = selectedMachine.value
        val currentTerm = selectedTerminal.value
        if (currentMid == machineId && currentTerm != null && !listsTerminal(response, currentTerm)) {
            gone.update { it + homeTerminalKey(machineId, currentTerm) }
            val nextRec = recency.value.forgetShell(machineId, currentTerm)
            if (nextRec != recency.value) {
                recency.value = nextRec
                preferences.homeRecency = nextRec
            }
        }
    }

    private fun tabKey(machineId: String, tabId: String) = "$machineId\n$tabId"

    private data class Quad<A, B, C, D>(val a: A, val b: B, val c: C, val d: D)
    private data class Quint<A, B, C, D, E>(val a: A, val b: B, val c: C, val d: D, val e: E)

    companion object {
        const val REFRESH_MILLIS = 8_000L
    }
}
