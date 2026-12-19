package persona.core.contracts.api

import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.emptyFlow
import persona.core.contracts.AssistantNotificationRecord
import persona.core.contracts.AssistantNotificationsResponse
import persona.core.contracts.PushInterceptsResponse

/** Distinguishes a missing endpoint on an older hub (404 / 405) from a transport or server failure. */
sealed interface InboxHistoryFetchResult<out T> {
    data class Ok<T>(val value: T) : InboxHistoryFetchResult<T>
    data object Unsupported : InboxHistoryFetchResult<Nothing>
}

/**
 * Independent Hub API contract for the Inbox History tab:
 * - `GET /api/v1/assistant/notifications`
 * - `POST /api/v1/assistant/notifications/{id}/ack`
 * - `GET /api/v1/push/ln-mode` and `GET /api/v1/push/intercepts`
 *
 * Kept separate from [TasksApi] so Inbox History evolves independently of to-do routes.
 */
interface InboxHistoryApi {
    /** Reads persisted assistant notifications (newest first); returns [InboxHistoryFetchResult.Unsupported] on 404/405. */
    suspend fun notifications(
        limit: Int = 150,
        manager: String? = null,
    ): InboxHistoryFetchResult<AssistantNotificationsResponse>

    /** Marks a notification record handled or reopens it (`{"state":"handled"|"unhandled"}`). */
    suspend fun setNotificationAck(
        id: String,
        handled: Boolean,
        manager: String? = null,
    ): AssistantNotificationRecord?

    /** `GET /api/v1/push/ln-mode`; null when the hub lacks the route (404 / 405). */
    suspend fun pushGradingEnabled(): Boolean?

    /** `GET /api/v1/push/intercepts`; null when the hub lacks the route (404 / 405). */
    suspend fun heldPushes(): PushInterceptsResponse?

    /** Known to-do IDs from the active hub group for resolving held-push to-do destinations. */
    fun knownTodoIds(): Set<String> = emptySet()

    /** IDs of pending cards or waiting decisions that belong in Needs you, never in History. */
    fun waitingRequestIds(): Set<String> = emptySet()

    /** Default assistant machine ID for notifications whose session omits `machine_id`. */
    fun defaultMachineId(): String? = null

    /** Live WebSocket invalidation signals (e.g. `assistant_notifications`, `push_grading`). */
    val invalidations: Flow<Unit> get() = emptyFlow()
}
