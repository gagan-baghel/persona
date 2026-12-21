package persona.core.contracts

import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.contentOrNull

/**
 * Current outward-message settings read from `GET /api/v1/assistant/outbound-messages` (#22499).
 * [agentCommunication] defaults to `false` (off by default); only strict boolean `true` enables it.
 */
data class OutboundMessagesState(
    val identity: String = "bot",
    val privacy: String? = null,
    val agentCommunication: Boolean = false,
    val approvalId: String? = null,
)

/** Outcome of `POST /api/v1/assistant/outbound-messages` or `GET /api/v1/assistant/outbound-messages?approval=…`. */
enum class OutboundApprovalStatus {
    Pending,
    Approved,
    Declined,
    Failed,
    Unchanged,
    Unknown,
}

/** Response envelope from requesting an owner-confirmed outward-message settings change. */
data class OutboundApprovalResult(
    val status: OutboundApprovalStatus = OutboundApprovalStatus.Unknown,
    val approvalId: String? = null,
)

/** Raised when an older hub does not expose `/api/v1/assistant/outbound-messages` (404/405/501). */
class OutboundMessagesUnsupportedException(
    message: String = "Outbound message settings unavailable",
) : UnsupportedOperationException(message)

/** Decodes `GET /api/v1/assistant/outbound-messages` lossily, ignoring unknown fields. */
fun decodeOutboundMessagesState(element: JsonElement): OutboundMessagesState {
    val body = element as? JsonObject ?: return OutboundMessagesState()
    val rawIdentity = body.stringOrNull("identity")?.trim()
    val identity = if (rawIdentity == "user") "user" else "bot"
    val privacy = body.stringOrNull("privacy")?.trim()?.takeIf(String::isNotEmpty)
    // Strict boolean true only: strings like "true", numbers, or missing values stay false (off by default).
    val agentCommunication = (body["agent_communication"] as? JsonPrimitive)
        ?.takeIf { !it.isString }
        ?.booleanOrNull == true
    val approvalId = body.stringOrNull("approval_id")?.trim()?.takeIf(String::isNotEmpty)
    return OutboundMessagesState(
        identity = identity,
        privacy = privacy,
        agentCommunication = agentCommunication,
        approvalId = approvalId,
    )
}

/** Decodes `POST /api/v1/assistant/outbound-messages` and `GET …?approval=…` responses. */
fun decodeOutboundApprovalResult(element: JsonElement): OutboundApprovalResult {
    val body = element as? JsonObject ?: return OutboundApprovalResult()
    val status = when (body.stringOrNull("status")?.trim()) {
        "pending" -> OutboundApprovalStatus.Pending
        "approved" -> OutboundApprovalStatus.Approved
        "declined" -> OutboundApprovalStatus.Declined
        "failed" -> OutboundApprovalStatus.Failed
        "unchanged" -> OutboundApprovalStatus.Unchanged
        else -> OutboundApprovalStatus.Unknown
    }
    val approvalId = body.stringOrNull("approval_id")?.trim()?.takeIf(String::isNotEmpty)
    return OutboundApprovalResult(status = status, approvalId = approvalId)
}

private fun JsonObject.stringOrNull(name: String): String? =
    (this[name] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull
