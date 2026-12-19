package persona.core.contracts

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

/** Closed set of wire reasons for a logical conversation's undelivered input (#17436). */
object UndeliveredReason {
    const val AWAITING_RECEIPT = "awaiting_receipt"
    const val BEHIND_UNCONFIRMED = "behind_unconfirmed"
    const val SWITCH_PENDING = "switch_pending"
    const val QUEUED = "queued"
    const val RECEIPT_EXPIRED = "receipt_expired"

    val all: Set<String> = setOf(
        AWAITING_RECEIPT,
        BEHIND_UNCONFIRMED,
        SWITCH_PENDING,
        QUEUED,
        RECEIPT_EXPIRED,
    )
}

/** Closed set of non-turn blockers holding a kept assistant message back (#25145). */
object UndeliveredBlocker {
    const val BACKGROUND_TASKS = "background_tasks"

    val all: Set<String> = setOf(BACKGROUND_TASKS)
}

/** One running background task or monitor holding a kept assistant message back (`proto.BlockingBackgroundTask`). */
@Serializable
data class BlockingBackgroundTask(
    val description: String = "",
    @WireTime @SerialName("started_at") val startedAt: String? = null,
)

/** An owner's message the manager kept. A computer identifies an Agent queue; error is its localized delivery status. */
@Serializable
data class HeldAgentMessage(
    val id: String,
    val text: String = "",
    val images: Int = 0,
    @WireTime val at: String = "",
    val state: String = "waiting",
    /** Assistant-kept delivery metadata; absent for an offline Agent queue. */
    val attempts: Int? = null,
    @WireTime @SerialName("next_at") val nextAt: String? = null,
    val error: String? = null,
    @SerialName("delete_only") val deleteOnly: Boolean = false,
    /** Waiting behind active conversation work (busy, compacting, or earlier queued messages) rather than offline/failure. */
    val queued: Boolean = false,
    val computer: String? = null,
    /** Logical conversation delivery queue reason (#17436); null on kept/held messages. */
    val reason: String? = null,
    @WireTime val since: String? = null,
    @WireTime val deadline: String? = null,
    val ahead: Int = 0,
    val behind: Int = 0,
    @SerialName("blocked_by") val blockedBy: String? = null,
    /** Specific non-turn condition holding a queued kept message back (such as `"background_tasks"`). */
    val blocker: String? = null,
    /** Running background tasks or monitors blocking this message when [blocker] is [UndeliveredBlocker.BACKGROUND_TASKS]. */
    @SerialName("background_tasks") val backgroundTasks: List<BlockingBackgroundTask> = emptyList(),
    /** Total count of running background tasks blocking this message (may exceed [backgroundTasks].size). */
    @SerialName("background_tasks_count") val backgroundTasksCount: Int = 0,
) {
    val gaveUp: Boolean get() = state == "failed"
    val hasDeliveryReason: Boolean get() = !reason.isNullOrBlank()
    val isQueued: Boolean get() = queued && !gaveUp && !hasDeliveryReason
    /** Waiting kept assistant message blocked only by running background tasks or monitors after its turn ended. */
    val isBackgroundBlocked: Boolean
        get() = state == "waiting" && !gaveUp && !hasDeliveryReason && computer.isNullOrBlank() &&
            blocker == UndeliveredBlocker.BACKGROUND_TASKS
    val isAwaitingReceipt: Boolean get() = reason == UndeliveredReason.AWAITING_RECEIPT
    val isReceiptExpired: Boolean get() = reason == UndeliveredReason.RECEIPT_EXPIRED
    /** A logical input still on its way goes by itself: nothing to delete until it expires. */
    val canDelete: Boolean get() = !(hasDeliveryReason && !gaveUp)
    val canRetry: Boolean get() = gaveUp && !deleteOnly
}

/** The same row as seen by an assistant conversation (#10214). */
typealias UndeliveredMessage = HeldAgentMessage

/**
 * Appends optimistic undelivered messages not already present in [authoritative] (case-insensitive by id),
 * skipping entries with blank ids. Returns null when the combined list is empty.
 */
fun mergeUndeliveredMessages(
    authoritative: List<HeldAgentMessage>?,
    optimistic: List<HeldAgentMessage>?,
): List<HeldAgentMessage>? {
    val base = authoritative.orEmpty()
    val extra = optimistic.orEmpty().filter { it.id.isNotBlank() }
    if (extra.isEmpty()) return base.ifEmpty { null }
    val seen = base.mapTo(HashSet()) { it.id.lowercase() }
    val added = mutableListOf<HeldAgentMessage>()
    for (message in extra) {
        if (seen.add(message.id.lowercase())) added += message
    }
    return (base + added).ifEmpty { null }
}
