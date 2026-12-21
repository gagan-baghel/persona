package persona.core.contracts.api

import java.time.Instant
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import persona.core.contracts.FeedItem
import persona.core.contracts.SessionKey

/**
 * Authoritative delivery state of a recorded owner answer to a decision (#25289 / #25446).
 *
 * Recording is never equated with delivery: a `200`/`202` with `delivered: "pending"` stays [Pending]
 * while the hub emits `todo_send_state: unknown`, then settles once to [Delivered] or [RecordedRefused]
 * when the manager reports `todo.answer_delivery`.
 */
enum class TodoAnswerDeliveryStatus {
    /** Recorded on the hub and still on its way to the Agent (`delivered: "pending"` / `todo_send_state: unknown`). */
    Pending,

    /** Confirmed delivered to the Agent (or settled `delivered` after `pending`, including supervisor handoff). */
    Delivered,

    /** Recorded and handed directly to the supervisor because no Agent could take it (`200 delivered: "none"`). */
    RecordedForSupervisor,

    /**
     * Recorded on the hub, but refused by the Agent's computer before anything was typed
     * (`423`/`409 recorded: true, delivered: "none"`, or `todo_send_state: failed` after `pending`).
     * The answer stays recorded and answering the same round again sends it.
     */
    RecordedRefused,
}

/** Per-round delivery status snapshot for a recorded decision answer tracked under `X-Persona-Op-Id`. */
data class TodoAnswerDeliveryRecord(
    val todoId: String,
    val round: String,
    val operationId: String,
    val status: TodoAnswerDeliveryStatus,
    val chosen: String? = null,
    val deliveryRef: String? = null,
    val reason: String? = null,
    val dialog: String? = null,
    val terminal: SessionKey? = null,
    val updatedAt: Instant,
) {
    /** Stable key matching `(todoId, round)` across task cards, brief rows, and detail screens. */
    val roundKey: String get() = roundKeyOf(todoId, round)

    companion object {
        fun roundKeyOf(todoId: String, round: String): String = "${todoId.trim()}|${round.trim()}"
    }
}

private val noTodoAnswerDeliveries = MutableStateFlow<Map<String, TodoAnswerDeliveryRecord>>(emptyMap()).asStateFlow()

/** Pairing-scoped read surface exposing tracked recorded-answer delivery states keyed by `todoId|round`. */
interface TodoSendReceiptSource {
    val todoAnswerDeliveries: StateFlow<Map<String, TodoAnswerDeliveryRecord>> get() = noTodoAnswerDeliveries
}

/** Delivery outcome parsed from `POST /api/v1/todos/{id}/accept` (`200` / `202`, #25289). */
data class TaskAnswerOutcome(
    val delivery: TaskAnswerDelivery,
    val deliveryRef: String? = null,
)

/** Result of `POST /api/v1/assistant/conversations/{id}/route` (including `asked_at` decision answers, #25289). */
data class RoutedAnswerResult(
    val item: FeedItem,
    val delivery: TaskAnswerDelivery = TaskAnswerDelivery.Delivered,
    val deliveryRef: String? = null,
)
