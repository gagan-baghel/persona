package persona.feature.agents.workspaceboard

import android.content.Context
import java.math.BigInteger
import java.util.concurrent.atomic.AtomicLong
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import persona.core.contracts.Hello
import persona.core.contracts.WorkspaceBoardAction
import persona.core.contracts.WorkspaceBoardActivityChange
import persona.core.contracts.WorkspaceBoardActivitySummary
import persona.core.contracts.WorkspaceBoardCardChange
import persona.core.contracts.WorkspaceBoardEvent
import persona.core.contracts.WorkspaceBoardMutation
import persona.core.contracts.WorkspaceBoardState
import persona.core.contracts.WorkspaceCatalogResponse
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.ManagerRoster
import persona.core.contracts.api.WorkspaceBoardActivityDetailResult
import persona.core.contracts.api.WorkspaceBoardActivityPageResult
import persona.core.contracts.api.WorkspaceBoardApi
import persona.core.contracts.api.WorkspaceBoardMutateResult
import persona.core.contracts.api.WorkspaceBoardReadResult
import persona.core.domain.workspaceboard.inverseWorkspaceBoardChanges
import persona.core.domain.workspaceboard.optimisticWorkspaceBoard

/** View mode persisted locally per device (`VIEW_KEY` in `WorkspaceBoard.tsx`). */
enum class WorkspaceBoardViewMode(val wire: String) {
    Auto("auto"),
    Manual("manual");

    companion object {
        fun fromWire(raw: String?): WorkspaceBoardViewMode =
            if (raw == Auto.wire) Auto else Manual
    }
}

object WorkspaceBoardPrefs {
    private const val PREFS_NAME = "persona_workspace_board_prefs"
    private const val KEY_VIEW = "view_mode"

    fun readViewMode(context: Context): WorkspaceBoardViewMode =
        WorkspaceBoardViewMode.fromWire(
            context.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE).getString(KEY_VIEW, null),
        )

    fun writeViewMode(context: Context, mode: WorkspaceBoardViewMode) {
        context.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
            .edit()
            .putString(KEY_VIEW, mode.wire)
            .apply()
    }
}

/** UI snapshot mirrored from Web `BoardSnapshot` (`web/src/lib/workspace-board.ts`). */
data class WorkspaceBoardUiState(
    val board: WorkspaceBoardState? = null,
    val discovery: WorkspaceCatalogResponse = WorkspaceCatalogResponse(),
    val loading: Boolean = true,
    val busy: Boolean = false,
    val readonly: Boolean = false,
    val unsupported: Boolean = false,
    val conflictReloaded: Boolean = false,
    val error: String = "",
    val discoveryError: String = "",
    val canUndo: Boolean = false,
)

private data class WorkspaceBoardUndoEntry(
    val revision: Long,
    val changes: List<WorkspaceBoardCardChange>,
)

/**
 * Stateful controller for an enabled Workspace Board (`web/src/lib/workspace-board.ts` `BoardModel`).
 * Instantiated and started ONLY after [WorkspaceBoardSettingStore] confirms `enabled == true`.
 */
class WorkspaceBoardController(
    private val api: WorkspaceBoardApi,
    private val connection: HubConnection?,
    private val scope: CoroutineScope,
    private val pollIntervalMs: Long = WORKSPACE_BOARD_POLL_MS,
) {
    private val _state = MutableStateFlow(WorkspaceBoardUiState())
    val state: StateFlow<WorkspaceBoardUiState> = _state.asStateFlow()

    private val reads = AtomicLong(0L)
    private var refreshAfterWrite = false
    private var needsFresh = false
    private var undoEntry: WorkspaceBoardUndoEntry? = null
    private var pollJob: Job? = null
    private var eventJob: Job? = null

    fun start() {
        if (pollJob != null) return
        pollJob = scope.launch {
            refresh(fresh = false)
            while (isActive) {
                delay(pollIntervalMs)
                refresh(fresh = false)
            }
        }
        if (connection != null) {
            eventJob = scope.launch {
                connection.events.collect { event ->
                    when (event) {
                        is WorkspaceBoardEvent -> {
                            if (event.manager != null && event.manager != ManagerRoster.ASSISTANT_MANAGER) return@collect
                            val currentRev = _state.value.board?.revision ?: -1L
                            val eventRev = event.revision
                            if (eventRev == null || eventRev > currentRev) {
                                refresh(fresh = false)
                            }
                        }
                        is Hello -> {
                            if (event.resumed != true) refresh(fresh = false)
                        }
                        else -> Unit
                    }
                }
            }
        }
    }

    fun stop() {
        pollJob?.cancel()
        pollJob = null
        eventJob?.cancel()
        eventJob = null
    }

    suspend fun refresh(fresh: Boolean = false) {
        if (fresh) needsFresh = true
        if (_state.value.busy) {
            refreshAfterWrite = true
            return
        }
        load(force = false)
    }

    private suspend fun load(force: Boolean) {
        if (_state.value.busy && !force) {
            refreshAfterWrite = true
            return
        }
        val readId = reads.incrementAndGet()
        val requireFresh = needsFresh
        if (_state.value.board == null) {
            _state.value = _state.value.copy(loading = true)
        }
        coroutineScope {
            val boardDeferred = async {
                try {
                    api.readBoard()
                } catch (cancelled: CancellationException) {
                    throw cancelled
                } catch (error: Exception) {
                    WorkspaceBoardReadResult.Failed(error.message.orEmpty())
                }
            }
            val catalogDeferred = async {
                try {
                    Result.success(api.listWorkspaces(fresh = requireFresh))
                } catch (cancelled: CancellationException) {
                    throw cancelled
                } catch (error: Exception) {
                    Result.failure(error)
                }
            }

            val boardResult = boardDeferred.await()
            val catalogResult = catalogDeferred.await()
            if (readId != reads.get()) return@coroutineScope

            var next = _state.value
            when (boardResult) {
                is WorkspaceBoardReadResult.Loaded -> {
                    val board = boardResult.board
                    val readonly = !board.canWrite
                    if (!board.batchCards || readonly || undoEntry?.revision != board.revision) {
                        undoEntry = null
                    }
                    next = next.copy(
                        board = board,
                        readonly = readonly,
                        error = "",
                        unsupported = false,
                        conflictReloaded = false,
                        canUndo = undoEntry != null,
                    )
                }
                WorkspaceBoardReadResult.Unsupported -> {
                    undoEntry = null
                    next = next.copy(
                        unsupported = true,
                        error = "",
                        canUndo = false,
                    )
                }
                is WorkspaceBoardReadResult.ReadOnly -> {
                    undoEntry = null
                    next = next.copy(
                        readonly = true,
                        error = boardResult.message,
                        canUndo = false,
                    )
                }
                is WorkspaceBoardReadResult.Failed -> {
                    next = next.copy(
                        error = boardResult.message,
                        unsupported = false,
                    )
                }
            }

            catalogResult.fold(
                onSuccess = { catalog ->
                    if (requireFresh && !catalog.stale) needsFresh = false
                    next = next.copy(discovery = catalog, discoveryError = "")
                },
                onFailure = { error ->
                    next = next.copy(discoveryError = error.message.orEmpty())
                },
            )

            _state.value = next.copy(loading = false)
        }
    }

    suspend fun mutate(mutation: WorkspaceBoardMutation): Boolean = write(mutation, isUndo = false)

    suspend fun undo(): Boolean {
        val entry = undoEntry ?: return false
        val current = _state.value
        if (current.busy || current.readonly || current.board?.revision != entry.revision) return false
        return write(
            WorkspaceBoardMutation(
                revision = entry.revision,
                action = WorkspaceBoardAction.BATCH_CARDS,
                changes = entry.changes,
            ),
            isUndo = true,
        )
    }

    private suspend fun write(mutation: WorkspaceBoardMutation, isUndo: Boolean): Boolean {
        val current = _state.value
        val previous = current.board ?: return false
        if (current.busy || current.readonly) return false
        val isBatch = mutation.action == WorkspaceBoardAction.BATCH_CARDS
        val changes = mutation.changes.orEmpty()
        if (isBatch && (!previous.batchCards || changes.isEmpty())) return false

        val submitted = mutation.copy(
            revision = previous.revision,
            changes = if (isBatch) changes.map { it.copy() } else null,
        )
        val inverse = if (isBatch && !isUndo) inverseWorkspaceBoardChanges(previous, changes) else null
        reads.incrementAndGet()
        _state.value = current.copy(
            busy = true,
            error = "",
            conflictReloaded = false,
            canUndo = false,
            board = optimisticWorkspaceBoard(previous, submitted),
        )
        var conflict = false
        var failureMessage = ""
        try {
            return when (val result = api.mutateBoard(submitted)) {
                is WorkspaceBoardMutateResult.Saved -> {
                    val saved = result.board
                    undoEntry = if (inverse != null && saved.batchCards && saved.canWrite) {
                        WorkspaceBoardUndoEntry(revision = saved.revision, changes = inverse)
                    } else {
                        null
                    }
                    _state.value = _state.value.copy(
                        board = saved,
                        readonly = !saved.canWrite,
                        error = "",
                        unsupported = false,
                    )
                    if (submitted.action == WorkspaceBoardAction.ADD_CARD) {
                        needsFresh = true
                        refreshAfterWrite = true
                    }
                    true
                }
                is WorkspaceBoardMutateResult.Conflict -> {
                    conflict = true
                    undoEntry = null
                    failureMessage = result.message
                    _state.value = _state.value.copy(board = previous, error = failureMessage)
                    false
                }
                is WorkspaceBoardMutateResult.ReadOnly -> {
                    undoEntry = null
                    failureMessage = result.message
                    _state.value = _state.value.copy(board = previous, readonly = true, error = failureMessage)
                    false
                }
                WorkspaceBoardMutateResult.Unsupported -> {
                    undoEntry = null
                    _state.value = _state.value.copy(board = previous, unsupported = true)
                    false
                }
                is WorkspaceBoardMutateResult.Failed -> {
                    failureMessage = result.message
                    _state.value = _state.value.copy(board = previous, error = failureMessage)
                    false
                }
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            failureMessage = error.message.orEmpty()
            _state.value = _state.value.copy(board = previous, error = failureMessage)
            return false
        } finally {
            if (conflict) {
                refreshAfterWrite = false
                load(force = true)
            }
            while (refreshAfterWrite) {
                refreshAfterWrite = false
                load(force = true)
            }
            val latest = _state.value
            val undoAllowed = undoEntry != null &&
                !latest.readonly &&
                latest.board?.batchCards == true &&
                latest.board.revision == undoEntry?.revision
            _state.value = latest.copy(
                busy = false,
                canUndo = undoAllowed,
                conflictReloaded = conflict,
                error = if (conflict) "" else latest.error.ifEmpty { failureMessage },
            )
        }
    }

    companion object {
        const val WORKSPACE_BOARD_POLL_MS: Long = 60_000L
    }
}

data class WorkspaceBoardActivityDetailState(
    val changes: List<WorkspaceBoardActivityChange> = emptyList(),
    val total: Int = 0,
    val nextOffset: Int? = null,
    val loading: Boolean = false,
    val loaded: Boolean = false,
    val error: String = "",
)

data class WorkspaceBoardActivityUiState(
    val entries: List<WorkspaceBoardActivitySummary> = emptyList(),
    val nextCursor: String? = null,
    val latestRevision: String = "0",
    val oldestRevision: String? = null,
    val retentionLimit: Int = 0,
    val newer: Boolean = false,
    val loading: Boolean = false,
    val loadingMore: Boolean = false,
    val unsupported: Boolean = false,
    val error: String = "",
    val moreError: String = "",
    val details: Map<String, WorkspaceBoardActivityDetailState> = emptyMap(),
)

/**
 * Activity timeline controller matching `web/src/lib/workspace-board-activity.ts`.
 * Uses [BigInteger] for revision comparisons so arbitrarily large revision strings stay exact.
 */
class WorkspaceBoardActivityController(
    private val api: WorkspaceBoardApi,
    private val scope: CoroutineScope,
    private val cardId: String? = null,
) {
    private val _state = MutableStateFlow(WorkspaceBoardActivityUiState())
    val state: StateFlow<WorkspaceBoardActivityUiState> = _state.asStateFlow()

    private var latestRev: BigInteger = BigInteger.ZERO
    private var announcedRev: BigInteger = BigInteger.ZERO
    private val epoch = AtomicLong(0L)

    fun noteRevision(revision: Long) {
        if (revision < 0L) return
        val value = BigInteger.valueOf(revision)
        if (value > announcedRev) announcedRev = value
        if (value > latestRev && !_state.value.newer) {
            _state.value = _state.value.copy(newer = true)
        }
    }

    fun refresh() {
        val currentEpoch = epoch.incrementAndGet()
        val resetDetails = _state.value.details.mapValues { (_, item) -> item.copy(loading = false) }
        _state.value = _state.value.copy(
            loading = true,
            loadingMore = false,
            error = "",
            moreError = "",
            unsupported = false,
            details = resetDetails,
        )
        scope.launch {
            val result = try {
                api.readActivity(before = null, limit = 20, cardId = cardId)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                WorkspaceBoardActivityPageResult.Failed(error.message.orEmpty())
            }
            if (currentEpoch != epoch.get()) return@launch
            when (result) {
                is WorkspaceBoardActivityPageResult.Loaded -> {
                    val page = result.page
                    latestRev = page.latestRevision.toBigIntegerOrNull() ?: BigInteger.ZERO
                    val kept = page.entries.mapTo(HashSet()) { it.revision }
                    _state.value = _state.value.copy(
                        entries = page.entries,
                        nextCursor = page.nextCursor,
                        latestRevision = page.latestRevision,
                        oldestRevision = page.oldestRevision,
                        retentionLimit = page.retentionLimit,
                        newer = announcedRev > latestRev,
                        loading = false,
                        error = "",
                        details = _state.value.details.filterKeys { it in kept },
                    )
                }
                WorkspaceBoardActivityPageResult.Unsupported -> {
                    _state.value = _state.value.copy(loading = false, unsupported = true)
                }
                is WorkspaceBoardActivityPageResult.Failed -> {
                    _state.value = _state.value.copy(loading = false, error = result.message)
                }
            }
        }
    }

    fun loadMore() {
        val current = _state.value
        val before = current.nextCursor ?: return
        if (current.loading || current.loadingMore) return
        val currentEpoch = epoch.get()
        _state.value = current.copy(loadingMore = true, moreError = "")
        scope.launch {
            val result = try {
                api.readActivity(before = before, limit = 20, cardId = cardId)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                WorkspaceBoardActivityPageResult.Failed(error.message.orEmpty())
            }
            if (currentEpoch != epoch.get()) return@launch
            when (result) {
                is WorkspaceBoardActivityPageResult.Loaded -> {
                    val page = result.page
                    val existingIds = _state.value.entries.mapTo(HashSet()) { it.revision }
                    val additions = page.entries.filter { it.revision !in existingIds }
                    val pageLatest = page.latestRevision.toBigIntegerOrNull() ?: BigInteger.ZERO
                    _state.value = _state.value.copy(
                        entries = _state.value.entries + additions,
                        nextCursor = page.nextCursor,
                        oldestRevision = page.oldestRevision,
                        newer = _state.value.newer || pageLatest > latestRev,
                        loadingMore = false,
                    )
                }
                WorkspaceBoardActivityPageResult.Unsupported -> {
                    _state.value = _state.value.copy(loadingMore = false, unsupported = true)
                }
                is WorkspaceBoardActivityPageResult.Failed -> {
                    _state.value = _state.value.copy(loadingMore = false, moreError = result.message)
                }
            }
        }
    }

    fun expand(revision: String) {
        val current = _state.value
        if (current.loading || current.entries.none { it.revision == revision }) return
        val existing = current.details[revision]
        if (existing != null && (existing.loading || existing.loaded)) return
        loadDetail(revision, offset = 0)
    }

    fun loadMoreDetails(revision: String) {
        val current = _state.value
        val existing = current.details[revision] ?: return
        val nextOffset = existing.nextOffset ?: return
        if (current.loading || existing.loading) return
        loadDetail(revision, offset = nextOffset)
    }

    private fun loadDetail(revision: String, offset: Int) {
        val currentEpoch = epoch.get()
        val previous = _state.value.details[revision] ?: WorkspaceBoardActivityDetailState()
        _state.value = _state.value.copy(
            details = _state.value.details + (revision to previous.copy(loading = true, error = "")),
        )
        scope.launch {
            val result = try {
                api.readActivityDetail(revision = revision, offset = offset, limit = 30)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                WorkspaceBoardActivityDetailResult.Failed(error.message.orEmpty())
            }
            if (currentEpoch != epoch.get()) return@launch
            val updated = when (result) {
                is WorkspaceBoardActivityDetailResult.Loaded -> {
                    val detail = result.detail
                    val merged = if (offset > 0) previous.changes + detail.changes else detail.changes
                    WorkspaceBoardActivityDetailState(
                        changes = merged,
                        total = detail.total,
                        nextOffset = detail.nextOffset,
                        loading = false,
                        loaded = true,
                        error = "",
                    )
                }
                WorkspaceBoardActivityDetailResult.NotFound -> previous.copy(loading = false, loaded = true)
                WorkspaceBoardActivityDetailResult.Unsupported -> previous.copy(loading = false)
                is WorkspaceBoardActivityDetailResult.Failed -> previous.copy(loading = false, error = result.message)
            }
            _state.value = _state.value.copy(details = _state.value.details + (revision to updated))
        }
    }
}
