package persona.core.data

import java.time.Clock
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.SharedFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asSharedFlow
import kotlinx.coroutines.launch
import persona.core.contracts.SessionKey
import persona.core.contracts.TodoSendStateEvent
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.TodoAnswerDeliveryRecord
import persona.core.contracts.api.TodoAnswerDeliveryStatus
import persona.core.contracts.api.TodoSendReceiptSource
import persona.core.domain.tasks.TodoAnswerDeliveryTracker

/**
 * Pairing-scoped repository tracking recorded-answer delivery settlement (`todo_send_state`, #25289 / #25446)
 * by `X-Persona-Op-Id` on the active authenticated socket.
 */
class TodoSendStateRepository(
    connection: HubConnection,
    scope: CoroutineScope,
    clock: Clock = Clock.systemUTC(),
) : TodoSendReceiptSource {
    /** Shared pure state machine so pairing-scoped stores (e.g. `TasksStore`) reuse this single WS subscription. */
    val tracker = TodoAnswerDeliveryTracker(clock = clock)
    private val mutableSettlements = MutableSharedFlow<TodoAnswerDeliveryRecord>(extraBufferCapacity = 32)

    override val todoAnswerDeliveries: StateFlow<Map<String, TodoAnswerDeliveryRecord>> = tracker.todoAnswerDeliveries

    /** Emits each time a tracked `Pending` recorded answer settles via `todo_send_state` (`Delivered` or `RecordedRefused`). */
    val settlements: SharedFlow<TodoAnswerDeliveryRecord> = mutableSettlements.asSharedFlow()

    init {
        scope.launch(start = CoroutineStart.UNDISPATCHED) {
            connection.events.collect { event ->
                if (event is TodoSendStateEvent) {
                    val settled = tracker.onEvent(event, connection.currentHello.value)
                    if (settled != null) {
                        mutableSettlements.tryEmit(settled)
                    }
                }
            }
        }
    }

    fun deliveryFor(todoId: String, round: String): TodoAnswerDeliveryRecord? =
        tracker.deliveryFor(todoId, round)

    fun trackPending(
        todoId: String,
        round: String,
        operationId: String,
        chosen: String? = null,
        deliveryRef: String? = null,
    ): TodoAnswerDeliveryRecord {
        val record = tracker.trackPending(todoId, round, operationId, chosen, deliveryRef)
        if (record.status != TodoAnswerDeliveryStatus.Pending) {
            mutableSettlements.tryEmit(record)
        }
        return record
    }

    fun recordRefused(
        todoId: String,
        round: String,
        operationId: String = "",
        chosen: String? = null,
        reason: String? = null,
        dialog: String? = null,
        terminal: SessionKey? = null,
    ): TodoAnswerDeliveryRecord = tracker.recordRefused(
        todoId = todoId,
        round = round,
        operationId = operationId,
        chosen = chosen,
        reason = reason,
        dialog = dialog,
        terminal = terminal,
    )

    fun recordSettled(
        todoId: String,
        round: String,
        status: TodoAnswerDeliveryStatus,
        operationId: String = "",
        chosen: String? = null,
    ): TodoAnswerDeliveryRecord = tracker.recordSettled(
        todoId = todoId,
        round = round,
        status = status,
        operationId = operationId,
        chosen = chosen,
    )

    fun clearRound(todoId: String, round: String) = tracker.clearRound(todoId, round)
}
