package persona.feature.agents.taskskernel

import java.util.UUID
import java.util.concurrent.atomic.AtomicInteger
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asSharedFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch
import persona.core.contracts.DecisionReview
import persona.core.contracts.SessionKey
import persona.core.contracts.TodoDecision
import persona.core.contracts.TodoSendStateEvent
import persona.core.contracts.api.CoreTaskAccept
import persona.core.contracts.api.CoreTaskAcceptance
import persona.core.contracts.api.CoreTaskBlocker
import persona.core.contracts.api.CoreTaskCreate
import persona.core.contracts.api.CoreTaskDecisionInput
import persona.core.contracts.api.CoreTaskDecisionWrite
import persona.core.contracts.api.CoreTaskDoneCheck
import persona.core.contracts.api.CoreTaskFilter
import persona.core.contracts.api.CoreTaskHandoffInput
import persona.core.contracts.api.CoreTaskLink
import persona.core.contracts.api.CoreTaskLinkInput
import persona.core.contracts.api.CoreTaskPatch
import persona.core.contracts.api.CoreTaskQuery
import persona.core.contracts.api.CoreTaskRetry
import persona.core.contracts.api.CoreTasksApi
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.SocketHello
import persona.core.contracts.api.TaskAddress
import persona.core.contracts.api.TaskAnswerDelivery
import persona.core.contracts.api.TodoAnswerDeliveryRecord
import persona.core.contracts.api.TodoAnswerDeliveryStatus
import persona.core.contracts.api.TodoContextHandoff
import persona.core.contracts.api.TodoSendReceiptSource
import persona.core.contracts.api.hubCodedFailure
import persona.core.contracts.generated.TaskID
import persona.core.contracts.generated.TaskManagerID
import persona.core.contracts.generated.TaskSummary
import persona.core.contracts.generated.TodoAskAnswer
import persona.core.contracts.generated.TodoAskAnswered
import persona.core.contracts.generated.TodoAskOutcome
import persona.core.contracts.generated.TodoBlockerID
import persona.core.domain.tasks.CoreTasksStore
import persona.core.domain.tasks.TodoAnswerDeliveryTracker
import persona.core.domain.tasks.isRecordedDeliveryRefusal
import persona.core.domain.tasks.recordedDeliveryRefusalReason

/**
 * UI action controller wrapping [CoreTasksStore] and [CoreTasksApi] for a single assistant.
 * Strictly forbids mutations when [canWrite] is false.
 */
class CoreTasksController(
    val manager: TaskManagerID,
    val api: CoreTasksApi,
    val store: CoreTasksStore = CoreTasksStore(manager, api),
    var canWrite: Boolean = false,
    var canSearch: Boolean = false,
    connection: HubConnection? = null,
    scope: CoroutineScope? = null,
) : TodoSendReceiptSource {
    private sealed interface RetryPayload {
        data class Accept(val input: CoreTaskAccept, val chosenLabel: String?) : RetryPayload
        data class AnswerAsk(val askId: String, val input: TodoAskAnswer, val round: String) : RetryPayload
    }

    private val answerDeliveryTracker = TodoAnswerDeliveryTracker()
    private val retryPayloads = java.util.concurrent.ConcurrentHashMap<String, RetryPayload>()
    override val todoAnswerDeliveries: StateFlow<Map<String, TodoAnswerDeliveryRecord>> =
        answerDeliveryTracker.todoAnswerDeliveries

    private val mutableAnswerSettlements = MutableSharedFlow<TodoAnswerDeliveryRecord>(extraBufferCapacity = 32)
    /** Emits when a pending recorded answer settles via `todo_send_state` (`Delivered` or `RecordedRefused`). */
    val answerDeliverySettlements: SharedFlow<TodoAnswerDeliveryRecord> = mutableAnswerSettlements.asSharedFlow()

    init {
        if (connection != null && scope != null) {
            scope.launch(start = CoroutineStart.UNDISPATCHED) {
                connection.events.collect { event ->
                    if (event is TodoSendStateEvent) {
                        val settled = onTodoSendStateEvent(event, connection.currentHello.value)
                        if (settled != null) {
                            refreshDetailAndListBestEffort(TaskAddress(manager, TaskID(settled.todoId)))
                        }
                    }
                }
            }
        }
    }

    /** Applies a hub `todo_send_state` frame under [trustedHello], emitting to [answerDeliverySettlements] on settlement. */
    fun onTodoSendStateEvent(event: TodoSendStateEvent, trustedHello: SocketHello?): TodoAnswerDeliveryRecord? {
        val settled = answerDeliveryTracker.onEvent(event, trustedHello)
        if (settled != null) {
            mutableAnswerSettlements.tryEmit(settled)
        }
        return settled
    }

    /**
     * Tracked delivery state for [taskId].
     * When [round] is provided, performs an exact-round lookup only (never crossing into an older round);
     * when [round] is null, returns the latest tracked delivery for [taskId].
     */
    fun deliveryFor(taskId: TaskID, round: String? = null): TodoAnswerDeliveryRecord? {
        val entries = todoAnswerDeliveries.value
        if (round != null) {
            val trimmedRound = round.trim()
            return if (trimmedRound.isNotEmpty()) {
                entries[TodoAnswerDeliveryRecord.roundKeyOf(taskId.raw, trimmedRound)]
            } else {
                null
            }
        }
        return entries.values.lastOrNull { it.todoId == taskId.raw }
    }

    /** Whether this controller retains the exact original payload to resend `(taskId, round)` safely. */
    fun canResendRecordedDelivery(taskId: TaskID, round: String): Boolean =
        round.isNotBlank() && retryPayloads.containsKey(TodoAnswerDeliveryRecord.roundKeyOf(taskId.raw, round))

    /** Resends the exact previously submitted ask/accept payload for `(address, round)` with a fresh operation id. */
    suspend fun resendRecordedDelivery(address: TaskAddress, round: String): Result<TaskAnswerDelivery>? {
        val payload = retryPayloads[TodoAnswerDeliveryRecord.roundKeyOf(address.id.raw, round)] ?: return null
        return when (payload) {
            is RetryPayload.AnswerAsk ->
                answerAsk(address, payload.askId, payload.input, round = payload.round).map { reply ->
                    effectiveDeliveryFor(address.id, payload.round, TaskAnswerDelivery.fromWire(reply.delivered))
                }
            is RetryPayload.Accept ->
                accept(address, payload.input, chosenLabel = payload.chosenLabel).map { acceptance ->
                    effectiveDeliveryFor(address.id, payload.input.askedAt, acceptance.toTaskAnswerDelivery())
                }
        }
    }

    /** Resolves the live post-write delivery state for exact [round], accounting for early WS `todo_send_state` settlement. */
    fun effectiveDeliveryFor(taskId: TaskID, round: String, fallback: TaskAnswerDelivery): TaskAnswerDelivery {
        if (round.isBlank()) return fallback
        return when (deliveryFor(taskId, round)?.status) {
            TodoAnswerDeliveryStatus.Delivered -> TaskAnswerDelivery.Delivered
            TodoAnswerDeliveryStatus.RecordedForSupervisor -> TaskAnswerDelivery.RecordedForSupervisor
            TodoAnswerDeliveryStatus.RecordedRefused -> TaskAnswerDelivery.RecordedRefused
            TodoAnswerDeliveryStatus.Pending -> TaskAnswerDelivery.Pending
            null -> fallback
        }
    }
    private val mutableFilter = MutableStateFlow(CoreTaskFilter.Active)
    val filter = mutableFilter.asStateFlow()

    private val mutableSearch = MutableStateFlow("")
    val search = mutableSearch.asStateFlow()

    private val activeWrites = AtomicInteger(0)

    private val mutableBusy = MutableStateFlow(false)
    val busy = mutableBusy.asStateFlow()

    private val mutableLastDoneCheck = MutableStateFlow<Pair<TaskID, CoreTaskDoneCheck>?>(null)
    val lastDoneCheck = mutableLastDoneCheck.asStateFlow()

    fun currentQuery(): CoreTaskQuery = CoreTaskQuery(
        filter = mutableFilter.value,
        search = mutableSearch.value.trim().takeIf { canSearch && it.isNotEmpty() },
    )

    suspend fun refresh() {
        store.refresh(currentQuery())
    }

    suspend fun selectFilter(next: CoreTaskFilter) {
        mutableFilter.value = next
        store.refresh(currentQuery())
    }

    suspend fun updateSearch(text: String) {
        mutableSearch.value = text
        if (canSearch) {
            store.refresh(currentQuery())
        }
    }

    suspend fun loadNextPage() {
        store.loadNextPage()
    }

    suspend fun openDetail(taskId: TaskID) {
        store.openDetail(taskId)
        store.loadTimeline(taskId)
    }

    suspend fun loadBlockerCandidates(search: String? = null): Pair<List<TaskSummary>, Boolean> {
        val response = api.list(
            manager = manager,
            query = CoreTaskQuery(
                filter = CoreTaskFilter.Active,
                search = search?.trim()?.takeIf { canSearch && it.isNotEmpty() },
                limit = TasksKernelFormat.BLOCKER_PICKER_LIMIT,
            ),
        )
        return when (response) {
            is persona.core.contracts.api.ConditionalTaskRead.Updated ->
                response.value.tasks to (response.value.nextCursor != null)
            is persona.core.contracts.api.ConditionalTaskRead.NotModified ->
                emptyList<TaskSummary>() to false
        }
    }

    suspend fun createTask(title: String, notes: String?, operationId: String = UUID.randomUUID().toString()): Result<TaskAddress> =
        guardedWrite {
            val written = api.create(
                manager = manager,
                input = CoreTaskCreate(title = title.trim(), notes = notes?.trim()?.takeIf(String::isNotEmpty)),
                operationId = operationId,
            )
            store.refresh(currentQuery())
            written.task.address
        }

    suspend fun patchTask(address: TaskAddress, patch: CoreTaskPatch): Result<Unit> =
        guardedWrite {
            api.patch(address, patch)
            refreshDetailAndList(address)
        }

    suspend fun setSeen(address: TaskAddress, seen: Boolean): Result<Unit> =
        guardedWrite {
            api.setSeen(address, seen)
            refreshDetailAndList(address)
        }

    suspend fun setQuiet(address: TaskAddress, quiet: Boolean): Result<Unit> =
        guardedWrite {
            api.setQuiet(address, quiet)
            refreshDetailAndList(address)
        }

    suspend fun accept(
        address: TaskAddress,
        input: CoreTaskAccept,
        chosenLabel: String? = null,
    ): Result<CoreTaskAcceptance> =
        guardedWrite {
            val choice = chosenLabel?.takeIf(String::isNotBlank) ?: input.option
            if (input.askedAt.isNotBlank()) {
                retryPayloads[TodoAnswerDeliveryRecord.roundKeyOf(address.id.raw, input.askedAt)] =
                    RetryPayload.Accept(input = input, chosenLabel = choice)
            }
            val acceptance = try {
                api.accept(address, input)
            } catch (err: Exception) {
                if (isRecordedDeliveryRefusal(err)) {
                    recordRefusal(address, input.askedAt, "", choice, err)
                    refreshDetailAndListBestEffort(address)
                }
                throw err
            }
            recordDelivery(address, input.askedAt, "", choice, acceptance.toTaskAnswerDelivery(), acceptance.deliveryRef)
            refreshDetailAndList(address)
            acceptance
        }

    suspend fun doneCheck(address: TaskAddress, apply: Boolean = false): Result<CoreTaskDoneCheck> =
        guardedWrite {
            val result = api.doneCheck(address, apply = apply)
            mutableLastDoneCheck.value = address.id to result
            if (apply) refreshDetailAndList(address)
            result
        }

    suspend fun retry(address: TaskAddress, input: CoreTaskRetry = CoreTaskRetry()): Result<Unit> =
        guardedWrite {
            api.retry(address, input)
            refreshDetailAndList(address)
        }

    suspend fun addBlocker(address: TaskAddress, blocker: CoreTaskBlocker): Result<Unit> =
        guardedWrite {
            api.addBlocker(address, blocker)
            refreshDetailAndList(address)
        }

    suspend fun satisfyBlocker(address: TaskAddress, blockerId: TodoBlockerID): Result<Unit> =
        guardedWrite {
            api.satisfyBlocker(address, blockerId)
            refreshDetailAndList(address)
        }

    suspend fun removeBlocker(address: TaskAddress, blockerId: TodoBlockerID): Result<Unit> =
        guardedWrite {
            api.removeBlocker(address, blockerId)
            refreshDetailAndList(address)
        }

    suspend fun answerAsk(
        address: TaskAddress,
        askId: String,
        input: TodoAskAnswer,
        operationId: String = UUID.randomUUID().toString(),
        round: String? = null,
    ): Result<TodoAskAnswered> =
        guardedWrite {
            val effectiveRound = round?.trim()?.takeIf(String::isNotEmpty) ?: askId.substringAfter('@', "").trim()
            val choice = input.option?.takeIf(String::isNotBlank) ?: input.text?.trim()?.takeIf(String::isNotEmpty)
            if (effectiveRound.isNotEmpty() && input.outcome.isNullOrBlank()) {
                retryPayloads[TodoAnswerDeliveryRecord.roundKeyOf(address.id.raw, effectiveRound)] =
                    RetryPayload.AnswerAsk(askId = askId, input = input, round = effectiveRound)
            }
            val reply = try {
                api.answerAsk(address, askId, input, operationId)
            } catch (err: Exception) {
                if (isRecordedDeliveryRefusal(err)) {
                    recordRefusal(address, effectiveRound, operationId, choice, err)
                    refreshDetailAndListBestEffort(address)
                }
                throw err
            }
            if (reply.outcome != TodoAskOutcome.DECLINED &&
                reply.outcome != TodoAskOutcome.UNDONE &&
                reply.outcome != TodoAskOutcome.LATER
            ) {
                recordDelivery(
                    address = address,
                    round = effectiveRound,
                    operationId = operationId,
                    chosen = choice,
                    delivery = TaskAnswerDelivery.fromWire(reply.delivered),
                    deliveryRef = reply.deliveryRef,
                )
            }
            refreshDetailAndList(address)
            reply
        }

    private fun recordDelivery(
        address: TaskAddress,
        round: String,
        operationId: String,
        chosen: String?,
        delivery: TaskAnswerDelivery,
        deliveryRef: String?,
    ) {
        if (round.isBlank()) return
        when (delivery) {
            TaskAnswerDelivery.Pending -> {
                val record = answerDeliveryTracker.trackPending(
                    todoId = address.id.raw,
                    round = round,
                    operationId = operationId,
                    chosen = chosen,
                    deliveryRef = deliveryRef,
                )
                if (record.status != TodoAnswerDeliveryStatus.Pending) {
                    mutableAnswerSettlements.tryEmit(record)
                }
            }
            TaskAnswerDelivery.RecordedForSupervisor -> {
                answerDeliveryTracker.recordSettled(
                    todoId = address.id.raw,
                    round = round,
                    status = TodoAnswerDeliveryStatus.RecordedForSupervisor,
                    operationId = operationId,
                    chosen = chosen,
                )
            }
            TaskAnswerDelivery.RecordedRefused -> {
                answerDeliveryTracker.recordRefused(
                    todoId = address.id.raw,
                    round = round,
                    operationId = operationId,
                    chosen = chosen,
                )
            }
            TaskAnswerDelivery.Delivered -> {
                answerDeliveryTracker.recordSettled(
                    todoId = address.id.raw,
                    round = round,
                    status = TodoAnswerDeliveryStatus.Delivered,
                    operationId = operationId,
                    chosen = chosen,
                )
            }
        }
    }

    private fun recordRefusal(
        address: TaskAddress,
        round: String,
        operationId: String,
        chosen: String?,
        error: Throwable,
    ) {
        if (round.isBlank()) return
        val coded = hubCodedFailure(error)
        val machineId = coded?.machineId?.takeIf(String::isNotBlank)
        val sessionId = coded?.sessionId?.takeIf(String::isNotBlank)
        val terminal = if (machineId != null && sessionId != null) {
            SessionKey(machineId, sessionId)
        } else null
        answerDeliveryTracker.recordRefused(
            todoId = address.id.raw,
            round = round,
            operationId = operationId,
            chosen = chosen,
            reason = recordedDeliveryRefusalReason(error),
            dialog = coded?.dialog,
            terminal = terminal,
        )
    }

    suspend fun recordDecision(address: TaskAddress, input: CoreTaskDecisionInput): Result<CoreTaskDecisionWrite> =
        guardedWrite {
            val saved = api.recordDecision(address, input)
            refreshDetailAndList(address)
            saved
        }

    suspend fun editDecisionSupersedes(
        address: TaskAddress,
        decisionId: String,
        supersedesId: String,
    ): Result<TodoDecision> =
        guardedWrite {
            val updated = api.editDecisionSupersedes(address, decisionId, supersedesId)
            refreshDetailAndList(address)
            updated
        }

    suspend fun addLink(address: TaskAddress, input: CoreTaskLinkInput): Result<CoreTaskLink> =
        guardedWrite {
            val added = api.addLink(address, input)
            refreshDetailAndList(address)
            added
        }

    suspend fun removeLink(address: TaskAddress, linkId: String): Result<Unit> =
        guardedWrite {
            api.removeLink(address, linkId)
            refreshDetailAndList(address)
        }

    suspend fun dismissDecision(address: TaskAddress, reviewAt: String): Result<DecisionReview> =
        guardedWrite {
            val review = api.dismissDecision(address, reviewAt)
            refreshDetailAndList(address)
            review
        }

    suspend fun undoDismissDecision(
        address: TaskAddress,
        reviewAt: String,
        dismissalId: String,
    ): Result<DecisionReview> =
        guardedWrite {
            val review = api.undoDismissDecision(address, reviewAt, dismissalId)
            refreshDetailAndList(address)
            review
        }

    suspend fun handoff(address: TaskAddress, input: CoreTaskHandoffInput): Result<TodoContextHandoff> =
        guardedWrite {
            val record = api.handoff(address, input)
            if (!input.preview) refreshDetailAndList(address)
            record
        }

    suspend fun bindAgent(address: TaskAddress, machineId: String, sessionId: String): Result<Unit> =
        guardedWrite {
            api.bindAgent(address, machineId, sessionId)
            refreshDetailAndList(address)
        }

    suspend fun unbindAgent(address: TaskAddress, machineId: String, sessionId: String): Result<Unit> =
        guardedWrite {
            api.unbindAgent(address, machineId, sessionId)
            refreshDetailAndList(address)
        }

    suspend fun deleteTask(address: TaskAddress): Result<Unit> =
        guardedWrite {
            api.delete(address)
            store.closeDetail()
            store.refresh(currentQuery())
        }

    private suspend fun refreshDetailAndListBestEffort(address: TaskAddress) {
        try {
            refreshDetailAndList(address)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            Unit
        }
    }

    private suspend fun refreshDetailAndList(address: TaskAddress) {
        store.openDetail(address.id)
        store.loadTimeline(address.id)
        store.refresh(currentQuery())
    }

    private suspend fun <T> guardedWrite(block: suspend () -> T): Result<T> {
        if (!canWrite) return Result.failure(IllegalStateException("Read-only or unknown task write capability"))
        mutableBusy.value = activeWrites.incrementAndGet() > 0
        return try {
            Result.success(block())
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            Result.failure(error)
        } finally {
            mutableBusy.value = activeWrites.decrementAndGet() > 0
        }
    }
}
