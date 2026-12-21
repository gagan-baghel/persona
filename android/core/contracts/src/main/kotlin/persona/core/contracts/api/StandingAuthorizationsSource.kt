package persona.core.contracts.api

import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import persona.core.contracts.OutboundApprovalResult
import persona.core.contracts.OutboundApprovalStatus
import persona.core.contracts.OutboundMessagesState
import persona.core.contracts.OutboundMessagesUnsupportedException
import persona.core.contracts.StandingAuthorizationList

/**
 * The current assistant's standing authorizations (GET and DELETE
 * `/api/v1/assistant/standing-authorizations`). A device without the full-access role is answered 403.
 *
 * [hubIdentity] changes when the selected hub changes. [pinned] keeps list and revoke on the hub that was selected
 * when it was called, so a page that stays open does not revoke a grant on a hub the row did not come from.
 */
interface StandingAuthorizationsSource {
    /** The selected hub. Empty when this source does not follow a hub (a test, or one that is already pinned). */
    val hubIdentity: StateFlow<String>
        get() = NoHub

    /**
     * List and revoke on the hub selected now, and keep using it after the selection changes.
     * A source that is already one hub returns itself.
     */
    fun pinned(): StandingAuthorizationsSource = this

    suspend fun list(): StandingAuthorizationList
    suspend fun revoke(id: String)

    /**
     * Current outward-message settings (`GET /api/v1/assistant/outbound-messages`, #22499).
     * Defaults to [OutboundMessagesUnsupportedException] so older fakes and hubs degrade gracefully.
     */
    suspend fun outboundMessages(): OutboundMessagesState = throw OutboundMessagesUnsupportedException()

    /** Requests an owner-confirmed toggle of `assistant.agent_communication` (`POST /api/v1/assistant/outbound-messages`). */
    suspend fun setAgentCommunication(enabled: Boolean): OutboundApprovalResult = throw OutboundMessagesUnsupportedException()

    /** Polls an outward-message settings approval card (`GET /api/v1/assistant/outbound-messages?approval={id}`). */
    suspend fun outboundApprovalStatus(approvalId: String): OutboundApprovalStatus = throw OutboundMessagesUnsupportedException()

    companion object {
        val NoHub: StateFlow<String> = MutableStateFlow("")
    }
}
