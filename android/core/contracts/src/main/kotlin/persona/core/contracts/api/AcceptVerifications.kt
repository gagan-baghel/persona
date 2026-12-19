package persona.core.contracts.api

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

/**
 * One verification-only to-do in `POST /api/v1/todos/accept-verifications` (#21863): the to-do and the acceptance
 * round the tray showed for it (`null` when no round was raised yet).
 */
@Serializable
data class AcceptVerificationItem(
    @SerialName("todo_id") val todoId: String,
    @SerialName("asked_at") val askedAt: String? = null,
)

/** Request body for `POST /api/v1/todos/accept-verifications`. */
@Serializable
data class AcceptVerificationsRequest(
    val conversation: String,
    val items: List<AcceptVerificationItem>,
)

/** Per-item outcome returned by `POST /api/v1/todos/accept-verifications`. */
@Serializable
data class AcceptVerificationResult(
    @SerialName("todo_id") val todoId: String = "",
    val result: String = "",
    val code: String? = null,
    val error: String? = null,
) {
    companion object {
        const val RESULT_ACCEPTED = "accepted"
        const val RESULT_HANDLED = "handled"
        const val RESULT_SKIPPED = "skipped"
        const val RESULT_FAILED = "failed"

        const val SKIP_NOT_VERIFICATION = "not_verification"
        const val SKIP_ROUND_CHANGED = "round_changed"
        const val SKIP_ACTIVE_WORK = "active_work"
        const val SKIP_OWNER_APPROVAL = "owner_approval"
        const val SKIP_DISMISSED = "dismissed"
    }
}

/** Response body for `POST /api/v1/todos/accept-verifications`. */
@Serializable
data class AcceptVerificationsResponse(
    val results: List<AcceptVerificationResult> = emptyList(),
    val accepted: Int = 0,
    val handled: Int = 0,
    val skipped: Int = 0,
    val failed: Int = 0,
) {
    val verifiedCount: Int get() = (accepted + handled).coerceAtLeast(0)
    val remainingCount: Int get() = (skipped + failed).coerceAtLeast(0)
    val activeWorkSkippedCount: Int
        get() = results.count {
            it.result == AcceptVerificationResult.RESULT_SKIPPED &&
                it.code == AcceptVerificationResult.SKIP_ACTIVE_WORK
        }
}

/** The connected hub does not expose `POST /api/v1/todos/accept-verifications` (HTTP 404 / 405 / 501). */
class AcceptVerificationsUnsupportedException :
    UnsupportedOperationException("Batch verification acceptance unavailable")
