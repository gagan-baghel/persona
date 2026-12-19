@file:OptIn(kotlinx.serialization.ExperimentalSerializationApi::class)

package persona.core.contracts

import kotlinx.serialization.KeepGeneratedSerializer
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

/** Acknowledgment state returned with each assistant notification record (`GET /api/v1/assistant/notifications`). */
@KeepGeneratedSerializer
@Serializable(with = AssistantNotificationAckSerializer::class)
data class AssistantNotificationAck(
    val state: String = UNHANDLED,
    val at: String? = null,
) {
    val isHandled: Boolean get() = state.equals(HANDLED, ignoreCase = true)

    companion object {
        const val UNHANDLED = "unhandled"
        const val HANDLED = "handled"
    }
}

object AssistantNotificationAckSerializer :
    WireSerializer<AssistantNotificationAck>(AssistantNotificationAck.generatedSerializer())

/** One persisted `notify_user` or `routine_push` record returned by `GET /api/v1/assistant/notifications`. */
@KeepGeneratedSerializer
@Serializable(with = AssistantNotificationRecordSerializer::class)
data class AssistantNotificationRecord(
    val id: String,
    val kind: String = "notify_user",
    val source: String? = null,
    val title: String = "",
    val body: String? = null,
    val at: String = "",
    @SerialName("machine_id") val machineId: String? = null,
    @SerialName("session_id") val sessionId: String? = null,
    @SerialName("conversation_title") val conversationTitle: String? = null,
    @SerialName("todo_id") val todoId: String? = null,
    @SerialName("task_id") val taskId: String? = null,
    @SerialName("task_title") val taskTitle: String? = null,
    @SerialName("run_id") val runId: String? = null,
    @SerialName("run_status") val runStatus: String? = null,
    @SerialName("run_phase") val runPhase: String? = null,
    @SerialName("origin_machine_id") val originMachineId: String? = null,
    @SerialName("origin_session_id") val originSessionId: String? = null,
    val space: String? = null,
    val held: Boolean = false,
    @SerialName("held_reason") val heldReason: String? = null,
    @SerialName("delivery_failed") val deliveryFailed: Boolean = false,
    @SerialName("delivery_outcome") val deliveryOutcome: String? = null,
    val ack: AssistantNotificationAck = AssistantNotificationAck(),
) {
    val isHandled: Boolean get() = ack.isHandled
}

object AssistantNotificationRecordSerializer :
    WireSerializer<AssistantNotificationRecord>(AssistantNotificationRecord.generatedSerializer())

/** Response of `GET /api/v1/assistant/notifications`, newest first. */
@KeepGeneratedSerializer
@Serializable(with = AssistantNotificationsResponseSerializer::class)
data class AssistantNotificationsResponse(
    val notifications: List<AssistantNotificationRecord> = emptyList(),
)

object AssistantNotificationsResponseSerializer :
    WireSerializer<AssistantNotificationsResponse>(AssistantNotificationsResponse.generatedSerializer())

/** Request body of `POST /api/v1/assistant/notifications/{id}/ack`. */
@KeepGeneratedSerializer
@Serializable(with = AssistantNotificationAckRequestSerializer::class)
data class AssistantNotificationAckRequest(
    val state: String,
)

object AssistantNotificationAckRequestSerializer :
    WireSerializer<AssistantNotificationAckRequest>(AssistantNotificationAckRequest.generatedSerializer())

/** Response body of `POST /api/v1/assistant/notifications/{id}/ack`. */
@KeepGeneratedSerializer
@Serializable(with = AssistantNotificationAckResponseSerializer::class)
data class AssistantNotificationAckResponse(
    val notification: AssistantNotificationRecord? = null,
)

object AssistantNotificationAckResponseSerializer :
    WireSerializer<AssistantNotificationAckResponse>(AssistantNotificationAckResponse.generatedSerializer())
