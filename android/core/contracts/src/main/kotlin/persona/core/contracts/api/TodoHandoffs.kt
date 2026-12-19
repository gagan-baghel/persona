package persona.core.contracts.api

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import persona.core.contracts.WireTime

interface TodoHandoffMetadata {
    val sourceModel: String?
    val sourceTier: String?
    val targetModel: String?
    val targetTier: String?
    val budget: TodoHandoffBudget?
}

@Serializable
data class TodoHandoffBudget(
    @SerialName("limit_tokens") val limitTokens: Int,
    @SerialName("reserved_tokens") val reservedTokens: Int = 0,
    @SerialName("kept_tokens") val keptTokens: Int,
    @SerialName("omitted_items") val omittedItems: Int = 0,
)

@Serializable
data class HandoffSourceRange(
    @SerialName("machine_id") val machineId: String,
    @SerialName("session_id") val sessionId: String,
    @SerialName("from_seq") val fromSeq: Int,
    @SerialName("to_seq") val toSeq: Int,
    @SerialName("item_count") val itemCount: Int = 0,
    val history: String? = null,
    val truncated: Boolean = false,
    val omitted: Boolean = false,
)

enum class HandoffDeliveryStatus(val wire: String) {
    Pending("pending"), Accepted("accepted"), Rejected("rejected"), Unknown("unknown");

    companion object {
        fun decode(value: String?): HandoffDeliveryStatus? =
            value?.takeIf(String::isNotBlank)?.let { wire -> entries.firstOrNull { it.wire == wire } ?: Unknown }
    }
}

/** The Hub embeds the optional metadata in the record alongside its summary and delivery receipt. */
@Serializable
data class TodoContextHandoff(
    val id: String,
    val summary: String = "",
    @SerialName("source_model") override val sourceModel: String? = null,
    @SerialName("source_tier") override val sourceTier: String? = null,
    @SerialName("target_model") override val targetModel: String? = null,
    @SerialName("target_tier") override val targetTier: String? = null,
    override val budget: TodoHandoffBudget? = null,
    @SerialName("target_machine") val targetMachine: String? = null,
    @SerialName("source_ranges") val sourceRanges: List<HandoffSourceRange> = emptyList(),
    @SerialName("delivery_status") private val deliveryStatusWire: String? = null,
    @SerialName("delivery_error") val deliveryError: String? = null,
    @WireTime @SerialName("delivered_at") val deliveredAt: String? = null,
) : TodoHandoffMetadata {
    val deliveryStatus: HandoffDeliveryStatus? get() = HandoffDeliveryStatus.decode(deliveryStatusWire)
}

@Serializable
data class TodoHandoffList(val handoffs: List<TodoContextHandoff> = emptyList())

@Serializable
data class TodoHandoffResponse(val handoff: TodoContextHandoff)

/** Preview and confirmation share the same operation ID. */
@Serializable
data class TodoHandoffRequest(
    @SerialName("operation_id") val operationId: String,
    val machine: String? = null,
    val launcher: String? = null,
    val tier: String? = null,
    val rerun: Boolean = false,
    val preview: Boolean = false,
)
