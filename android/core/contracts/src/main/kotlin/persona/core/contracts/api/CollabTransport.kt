package persona.core.contracts.api

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import persona.core.contracts.generated.CollabGroup
import persona.core.contracts.generated.ExtensionMessagingConversationPage
import persona.core.contracts.generated.ExtensionMessagingOutgoing
import persona.core.contracts.generated.ExtensionMessagingSendReceipt
import persona.core.contracts.generated.ExtensionMessagingSources
import persona.core.contracts.generated.GroupID
import persona.core.contracts.generated.GroupMember
import persona.core.contracts.generated.GroupMemberRole
import persona.core.contracts.generated.GroupMessage
import persona.core.contracts.generated.GroupRun
import persona.core.contracts.generated.GroupRunID
import persona.core.contracts.generated.ParticipantBinding
import persona.core.contracts.generated.ParticipantID
import persona.core.contracts.generated.ParticipantKind

/** Shared by the manager's clients. Reading this setting never turns collaboration on. */
@Serializable
data class CollabSettings(val enabled: Boolean, val writable: Boolean)

/** The manager assigns the group id and join time, and adds the owner itself. */
@Serializable
data class CollabMemberInput(
    @SerialName("participant_id") val participantId: ParticipantID,
    @SerialName("display_name") val displayName: String,
    val kind: ParticipantKind,
    val role: GroupMemberRole,
    val binding: ParticipantBinding,
)

@Serializable
data class CollabCreate(
    val name: String,
    val topic: String? = null,
    val members: List<CollabMemberInput>,
)

/** The group's latest messages retain turn, run and client ids for reconciliation. */
@Serializable
data class CollabDetail(
    val group: CollabGroup,
    val members: List<GroupMember>,
    val messages: List<GroupMessage>,
    @SerialName("active_run") val activeRun: GroupRun? = null,
    val runs: List<GroupRun> = emptyList(),
)

@Serializable
data class CollabRunResult(val run: GroupRun)

/** The first-party messaging source and its group controls, bound to one pairing and manager. */
interface CollabTransport {
    suspend fun settings(): CollabSettings
    suspend fun setEnabled(enabled: Boolean): CollabSettings
    suspend fun sources(): ExtensionMessagingSources
    suspend fun conversations(cursor: String? = null): ExtensionMessagingConversationPage

    /** No creation idempotency key exists. Refresh the list after an ambiguous response. */
    suspend fun create(input: CollabCreate): CollabDetail
    suspend fun detail(group: GroupID): CollabDetail

    /** Reuse the same client id for a retry of the same message. A receipt only confirms storage. */
    suspend fun send(group: GroupID, message: ExtensionMessagingOutgoing): ExtensionMessagingSendReceipt
    suspend fun markRead(group: GroupID, position: Long)
    suspend fun roundtable(group: GroupID, topic: String): GroupRun
    suspend fun stop(group: GroupID, run: GroupRunID): GroupRun
}
