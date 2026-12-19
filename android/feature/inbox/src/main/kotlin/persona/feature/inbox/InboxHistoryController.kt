package persona.feature.inbox

import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import java.time.Clock
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.async
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.launch
import persona.core.contracts.AssistantNotificationAck
import persona.core.contracts.AssistantNotificationRecord
import persona.core.contracts.PushIntercept
import persona.core.contracts.api.InboxHistoryApi
import persona.core.contracts.api.InboxHistoryFetchResult

/**
 * Stateful controller for the Inbox History tab.
 *
 * Loads `/api/v1/assistant/notifications` and (when push grading is enabled) `/api/v1/push/intercepts`,
 * degrades gracefully on older hubs that lack either route, performs optimistic Mark handled / Reopen
 * updates with rollback on error, and excludes requests still waiting in Needs you.
 */
@Stable
internal class InboxHistoryController(
    private val api: InboxHistoryApi?,
    private val scope: CoroutineScope,
    private val manager: String? = null,
    private val defaultManager: String? = null,
    private val clock: Clock = Clock.systemDefaultZone(),
) {
    var loadState by mutableStateOf(if (api == null) InboxHistoryLoadState.Unsupported else InboxHistoryLoadState.Idle)
        private set
    var refreshing by mutableStateOf(false)
        private set
    var filter by mutableStateOf(InboxHistoryFilter.All)
        private set
    var entries by mutableStateOf<List<InboxHistoryEntry>>(emptyList())
        private set
    var busyIds by mutableStateOf<Set<String>>(emptySet())
        private set
    var loadError by mutableStateOf<String?>(null)
        private set
    var ackError by mutableStateOf(false)
        private set

    private var records: List<AssistantNotificationRecord> = emptyList()
    private var intercepts: List<PushIntercept> = emptyList()
    private var pushGradingEnabled: Boolean = true
    private var waitingIds: Set<String> = emptySet()
    private var readGeneration: Long = 0L
    private var inFlight = false
    private var pendingReload = false

    val visibleEntries: List<InboxHistoryEntry>
        get() = InboxHistoryLogic.filterEntries(entries, filter, waitingIds)

    fun selectFilter(next: InboxHistoryFilter) {
        filter = next
    }

    fun clearAckError() {
        ackError = false
    }

    fun updateWaitingIds(ids: Set<String>) {
        val merged = ids + api?.waitingRequestIds().orEmpty()
        if (merged != waitingIds) {
            waitingIds = merged
            recomputeEntries()
        }
    }

    fun loadIfNeeded() {
        if (api == null) {
            loadState = InboxHistoryLoadState.Unsupported
            return
        }
        if (loadState == InboxHistoryLoadState.Idle) {
            refresh(pull = false)
        }
    }

    fun refresh(pull: Boolean = true) {
        val currentApi = api ?: run {
            loadState = InboxHistoryLoadState.Unsupported
            return
        }
        if (inFlight) {
            pendingReload = true
            return
        }
        inFlight = true
        val ticket = ++readGeneration
        if (pull) refreshing = true
        if (entries.isEmpty() && loadState == InboxHistoryLoadState.Idle) {
            loadState = InboxHistoryLoadState.Loading
        }
        scope.launch {
            try {
                loadOnce(currentApi, ticket)
            } finally {
                if (ticket == readGeneration) {
                    inFlight = false
                    refreshing = false
                    if (pendingReload) {
                        pendingReload = false
                        refresh(pull = false)
                    }
                }
            }
        }
    }

    private suspend fun loadOnce(currentApi: InboxHistoryApi, ticket: Long) {
        val (notifResult, modeResult) = coroutineScope {
            val notifDeferred = async {
                runCatching { currentApi.notifications(limit = DEFAULT_LIMIT, manager = manager) }
            }
            val modeDeferred = async {
                runCatching { currentApi.pushGradingEnabled() }
            }
            notifDeferred.await() to modeDeferred.await()
        }
        notifResult.exceptionOrNull()?.let { if (it is CancellationException) throw it }
        modeResult.exceptionOrNull()?.let { if (it is CancellationException) throw it }
        if (ticket != readGeneration) return

        var nextGradingEnabled = pushGradingEnabled
        modeResult.onSuccess { enabled ->
            nextGradingEnabled = enabled ?: false
        }

        var nextIntercepts = if (nextGradingEnabled) intercepts else emptyList()
        if (nextGradingEnabled) {
            val interceptsResult = runCatching { currentApi.heldPushes() }
            interceptsResult.exceptionOrNull()?.let { if (it is CancellationException) throw it }
            if (ticket != readGeneration) return
            interceptsResult.onSuccess { response ->
                if (response == null) {
                    nextGradingEnabled = false
                    nextIntercepts = emptyList()
                } else {
                    nextIntercepts = response.intercepts
                }
            }
        }

        pushGradingEnabled = nextGradingEnabled
        intercepts = nextIntercepts

        notifResult.fold(
            onSuccess = { fetched ->
                when (fetched) {
                    is InboxHistoryFetchResult.Ok -> {
                        records = fetched.value.notifications
                        recomputeEntries()
                        loadError = null
                        loadState = InboxHistoryLoadState.Ready
                    }
                    InboxHistoryFetchResult.Unsupported -> {
                        records = emptyList()
                        recomputeEntries()
                        loadError = null
                        loadState = if (nextGradingEnabled && nextIntercepts.isNotEmpty()) {
                            InboxHistoryLoadState.Ready
                        } else {
                            InboxHistoryLoadState.Unsupported
                        }
                    }
                }
            },
            onFailure = { err ->
                recomputeEntries()
                loadError = err.message?.takeIf { it.isNotBlank() } ?: ""
                if (loadState != InboxHistoryLoadState.Ready) {
                    loadState = InboxHistoryLoadState.Failed
                }
            },
        )
    }

    fun toggleAck(entry: InboxHistoryEntry) {
        val currentApi = api ?: return
        if (!entry.canAck || entry.id in busyIds) return
        val targetHandled = !entry.isHandled
        val previousAck = records.firstOrNull { it.id == entry.id }?.ack
            ?: entry.record?.ack
            ?: AssistantNotificationAck(
                state = if (entry.isHandled) AssistantNotificationAck.HANDLED else AssistantNotificationAck.UNHANDLED,
            )
        busyIds = busyIds + entry.id
        ackError = false
        records = InboxHistoryLogic.applyAckUpdate(records, entry.id, targetHandled, at = clock.instant().toString())
        recomputeEntries()
        scope.launch {
            try {
                val updated = currentApi.setNotificationAck(entry.id, targetHandled, manager = manager)
                records = InboxHistoryLogic.applyAckUpdate(records, entry.id, targetHandled, serverRecord = updated)
                recomputeEntries()
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                records = InboxHistoryLogic.restoreAck(records, entry.id, previousAck)
                recomputeEntries()
                ackError = true
            } finally {
                busyIds = busyIds - entry.id
            }
        }
    }

    private fun recomputeEntries() {
        val currentWaiting = waitingIds + api?.waitingRequestIds().orEmpty()
        val merged = InboxHistoryLogic.merge(
            notifications = records,
            intercepts = intercepts,
            includeIntercepts = pushGradingEnabled,
            clock = clock,
            defaultMachineId = api?.defaultMachineId(),
            knownTodoIds = api?.knownTodoIds().orEmpty(),
            shownManager = manager,
            defaultManager = defaultManager,
        )
        entries = InboxHistoryLogic.excludeWaitingRequests(merged, currentWaiting)
    }

    companion object {
        private const val DEFAULT_LIMIT = 150
    }
}
