package persona.core.contracts.api

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

/**
 * Wire response for `POST /api/v1/assistant/conversations/{id}/relays/deliver`
 * (`server/internal/assistantwire/relays_deliver.go`).
 *
 * Unknown future fields are ignored via [persona.core.contracts.JsonCodec].
 */
@Serializable
data class QuietRelayDeliveryResponse(
    @SerialName("queued_count") val queuedCount: Int? = null,
)

/**
 * Typed outcome of an owner request to promote kept quiet or deferred relayed messages onto
 * a conversation's durable delivery queue (`docs/assistant/quiet-relay-delivery.md`).
 *
 * [Admitted] reports queue admission, not model turn completion; queued rows stay visible until
 * the hub projects the updated queue state.
 */
sealed interface QuietRelayDeliveryResult {
    /** The hub admitted [queuedCount] (`> 0`) kept relayed messages onto its delivery queue. */
    data class Admitted(val queuedCount: Int) : QuietRelayDeliveryResult {
        init {
            require(queuedCount > 0) { "Admitted queuedCount must be positive" }
        }
    }

    /** The hub answered `queued_count == 0`: no kept relayed messages were waiting to be admitted. */
    data object NoneWaiting : QuietRelayDeliveryResult

    /** The hub refused with HTTP 409 conflict: delivery is already in flight, reserved, or the queue changed. */
    data class AlreadyDelivering(val code: String? = null, val detail: String? = null) : QuietRelayDeliveryResult

    /** The hub refused with HTTP 403: full owner access is required. */
    data class Forbidden(val code: String? = null, val detail: String? = null) : QuietRelayDeliveryResult

    /** Older hub without the `/relays/deliver` route (HTTP 404 route missing, 405, or 501). */
    data object Unsupported : QuietRelayDeliveryResult
}
