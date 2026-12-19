package persona.feature.agents.workspaceboard

import androidx.compose.runtime.staticCompositionLocalOf
import java.util.concurrent.atomic.AtomicLong
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch
import persona.core.contracts.Hello
import persona.core.contracts.WorkspaceBoardSettingsEvent
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.ManagerRoster
import persona.core.contracts.api.WorkspaceBoardApi
import persona.core.contracts.api.WorkspaceBoardSettingResult

/**
 * Snapshot of the hub-wide `workspace_board` switch (`web/src/lib/workspace-board-setting.ts`).
 * [enabled] stays `null` until the hub answers or fails, preventing premature board/catalog polling.
 */
data class WorkspaceBoardSettingState(
    val enabled: Boolean? = null,
    val canWrite: Boolean = false,
    val unsupported: Boolean = false,
    val loading: Boolean = false,
    val saving: Boolean = false,
    val error: String? = null,
)

/**
 * Manages `GET`/`PUT /api/v1/workspace-board/settings` and live `workspace_board_settings` push events
 * with coalesced refreshes and monotonic revision fencing (`web/src/lib/workspace-board-setting.ts`).
 */
class WorkspaceBoardSettingStore(
    private val api: WorkspaceBoardApi?,
    private val connection: HubConnection?,
    private val scope: CoroutineScope,
    initial: WorkspaceBoardSettingState = WorkspaceBoardSettingState(),
) {
    private val _state = MutableStateFlow(initial)
    val state: StateFlow<WorkspaceBoardSettingState> = _state.asStateFlow()

    private val rev = AtomicLong(0L)
    private var inFlightJob: Job? = null
    private var refreshAgain = false
    private var started = false

    init {
        if (connection != null && api != null) {
            scope.launch {
                connection.events.collect { event ->
                    when (event) {
                        is Hello -> {
                            if (started) refresh()
                        }
                        is WorkspaceBoardSettingsEvent -> {
                            val enabled = event.enabled ?: return@collect
                            if (event.manager != null && event.manager != ManagerRoster.ASSISTANT_MANAGER) {
                                return@collect
                            }
                            rev.incrementAndGet()
                            val current = _state.value
                            _state.value = current.copy(
                                enabled = enabled,
                                unsupported = false,
                                error = null,
                                loading = false,
                            )
                            if (current.enabled == null) refresh()
                        }
                        else -> Unit
                    }
                }
            }
        }
    }

    /** Ensures at least one read has been attempted once the user visits the board. */
    fun ensureLoaded() {
        if (!started) {
            started = true
            refresh()
        } else if (_state.value.enabled == null && !_state.value.loading) {
            refresh()
        }
    }

    /** Refreshes the switch; coalesces concurrent callers so updates arriving during an in-flight read are not lost. */
    fun refresh(): Job {
        started = true
        val existing = inFlightJob
        if (existing != null && existing.isActive) {
            refreshAgain = true
            return existing
        }
        val job = scope.launch {
            try {
                do {
                    refreshAgain = false
                    readOnce()
                } while (refreshAgain)
            } finally {
                if (inFlightJob === coroutineContext[Job]) {
                    inFlightJob = null
                }
            }
        }
        inFlightJob = job
        return job
    }

    private suspend fun readOnce() {
        val client = api
        if (client == null) {
            _state.value = WorkspaceBoardSettingState(enabled = false, canWrite = false, unsupported = true)
            return
        }
        val mine = rev.incrementAndGet()
        if (_state.value.enabled == null) {
            _state.value = _state.value.copy(loading = true, error = null)
        }
        val result = try {
            client.readSettings()
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            WorkspaceBoardSettingResult.Failed(error.message.orEmpty())
        }
        if (mine != rev.get()) return
        when (result) {
            is WorkspaceBoardSettingResult.Loaded -> {
                _state.value = WorkspaceBoardSettingState(
                    enabled = result.settings.enabled,
                    canWrite = result.settings.canWrite,
                    unsupported = false,
                    loading = false,
                    saving = false,
                    error = null,
                )
            }
            WorkspaceBoardSettingResult.Unsupported -> {
                // Older hubs before the switch exposed the board to everyone without a settings toggle.
                _state.value = WorkspaceBoardSettingState(
                    enabled = true,
                    canWrite = false,
                    unsupported = true,
                    loading = false,
                    saving = false,
                    error = null,
                )
            }
            is WorkspaceBoardSettingResult.Failed -> {
                val current = _state.value
                _state.value = if (current.enabled == null) {
                    current.copy(loading = false, error = result.message)
                } else {
                    current.copy(loading = false)
                }
            }
        }
    }

    /** Optimistically updates the switch on the hub, restoring the prior state on rejection. */
    fun setEnabled(enabled: Boolean, onResult: (Boolean, String?) -> Unit = { _, _ -> }) {
        val client = api ?: return
        val before = _state.value
        val mine = rev.incrementAndGet()
        _state.value = before.copy(enabled = enabled, saving = true, error = null)
        scope.launch {
            val result = try {
                client.putSettings(enabled)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                WorkspaceBoardSettingResult.Failed(error.message.orEmpty())
            }
            if (mine != rev.get()) return@launch
            when (result) {
                is WorkspaceBoardSettingResult.Loaded -> {
                    _state.value = WorkspaceBoardSettingState(
                        enabled = result.settings.enabled,
                        canWrite = result.settings.canWrite,
                        unsupported = false,
                        loading = false,
                        saving = false,
                        error = null,
                    )
                    onResult(true, null)
                }
                WorkspaceBoardSettingResult.Unsupported -> {
                    _state.value = WorkspaceBoardSettingState(
                        enabled = true,
                        canWrite = false,
                        unsupported = true,
                        loading = false,
                        saving = false,
                        error = null,
                    )
                    onResult(false, null)
                }
                is WorkspaceBoardSettingResult.Failed -> {
                    _state.value = before.copy(saving = false)
                    onResult(false, result.message)
                }
            }
        }
    }
}

/** Hub-scoped bindings passed down from `ShellWorkspaceBoard.kt`. */
data class WorkspaceBoardHostBindings(
    val api: WorkspaceBoardApi?,
    val settingStore: WorkspaceBoardSettingStore,
)

val LocalWorkspaceBoardHost = staticCompositionLocalOf<WorkspaceBoardHostBindings?> { null }
