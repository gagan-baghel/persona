package persona.core.contracts

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

/**
 * One item in `POST /api/v1/todos/decisions/batch` (#15698, #18345):
 * explicitly specifies either [option] or a custom [reply], bound to the displayed ask round
 * ([expectedAskId] + [expectedAskedAt]) so stale rounds fail closed with 409 instead of answering a newer ask.
 */
@Serializable
data class TodoDecisionBatchItem(
    @SerialName("todo_id") val todoId: String,
    val option: String? = null,
    val reply: String? = null,
    @SerialName("expected_ask_id") val expectedAskId: String? = null,
    @SerialName("expected_asked_at") val expectedAskedAt: String? = null,
)

/** Request body of `POST /api/v1/todos/decisions/batch`. */
@Serializable
data class TodoDecisionBatchRequest(
    val items: List<TodoDecisionBatchItem>,
)

/** Per-item outcome returned by `POST /api/v1/todos/decisions/batch`. */
@Serializable
data class TodoDecisionBatchResult(
    @SerialName("todo_id") val todoId: String = "",
    val ok: Boolean = false,
    val status: Int? = null,
    val error: String? = null,
)

/** Response body of `POST /api/v1/todos/decisions/batch`. */
@Serializable
data class TodoDecisionBatchResponse(
    val results: List<TodoDecisionBatchResult> = emptyList(),
    val succeeded: Int = 0,
    val failed: Int = 0,
)
