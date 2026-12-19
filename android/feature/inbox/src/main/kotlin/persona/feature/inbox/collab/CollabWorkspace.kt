package persona.feature.inbox.collab

import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.StateFlow
import persona.core.contracts.Hello
import persona.core.contracts.HubScope
import persona.core.contracts.MessagingEvent
import persona.core.contracts.ServerEvent
import persona.core.contracts.api.CollabCandidates
import persona.core.contracts.api.CollabDetail
import persona.core.contracts.api.CollabSettings
import persona.core.contracts.api.CollabTransport
import persona.core.contracts.api.DraftRepository
import persona.core.contracts.api.HubCompat
import persona.core.contracts.generated.*
import persona.core.contracts.pushManager
import persona.core.hub.HubFailure

/** One selected pairing and manager. Neither events nor wire IDs come from the merged Agents list. */
class CollabWorkspace(
    val pairing: HubScope,
    val manager: String,
    val generation: Long,
    val api: CollabTransport,
    val candidates: CollabCandidates,
    val events: Flow<ServerEvent>,
    val compatibility: StateFlow<HubCompat>,
    val drafts: DraftRepository? = null,
    val storage: HubScope = pairing,
    val computerName: (String) -> String? = { null },
    val isCurrent: () -> Boolean,
) {
    val owner = "${storage.path}/${pairing.path}/$manager"

    internal fun invalidation(event: ServerEvent, group: GroupID?): Invalidation? = when (event) {
        is Hello -> Invalidation.Access.takeUnless { event.resumed == true }
        is MessagingEvent -> with(event.change) {
            when {
                pushManager(event.manager) != manager || source != Source -> null
                settingsChanged == true -> Invalidation.Access
                group == null || conversations.isNullOrEmpty() || group.raw in conversations.orEmpty() -> Invalidation.Content
                else -> null
            }
        }
        else -> null
    }
}

internal const val Source = "collab"
internal enum class Invalidation { Access, Content }
internal enum class CollabAction { Setting, Create, Send, Roundtable, Stop }

internal enum class CollabProblem {
    Unsupported, AppTooOld, HubTooOld, Disabled, NoAccess, DeviceRequired, Invalid, Conflict, Limit, Unavailable, Network,
    Gone, WrongSource, CreateUnknown, SendUnknown, ReadFailed, MembershipChanged, InvalidResponse, DraftStorage, DraftChanged, TooLong,
}

internal val CollabProblem.requiresUpdate: Boolean
    get() = this == CollabProblem.AppTooOld || this == CollabProblem.HubTooOld

internal fun HubCompat.collabRestriction(): CollabProblem? = when (this) {
    HubCompat.AppTooOld -> CollabProblem.AppTooOld
    HubCompat.HubTooOld -> CollabProblem.HubTooOld
    HubCompat.Ok -> null
}

internal fun Exception.collabProblem(settings: Boolean = false): CollabProblem {
    val failure = this as? HubFailure ?: return CollabProblem.Network
    // Admission uses 409 too. Its remedy is an update, never a blind retry of the discussion.
    HubCompat.fromErrorCode(failure.code)?.collabRestriction()?.let { return it }
    return when (failure.code) {
        "collab_off" -> CollabProblem.Disabled
        "messaging_write_needs_device" -> CollabProblem.DeviceRequired
        "guardrail" -> CollabProblem.Limit
        "collab_unavailable", "assistant_offline" -> CollabProblem.Unavailable
        "no_manager" -> CollabProblem.Gone
        else -> when (failure.status) {
            400 -> CollabProblem.Invalid
            401, 403 -> CollabProblem.NoAccess
            404, 405, 501 -> if (settings) CollabProblem.Unsupported else CollabProblem.Gone
            409 -> CollabProblem.Conflict
            503 -> CollabProblem.Unavailable
            else -> if (failure.kind == persona.core.hub.HubError.Protocol) CollabProblem.InvalidResponse else CollabProblem.Network
        }
    }
}

internal data class CollabState(
    val settings: CollabSettings? = null,
    val source: ExtensionMessagingSource? = null,
    val groups: List<ExtensionMessagingConversation> = emptyList(),
    val nextCursor: String? = null,
    val detail: CollabDetail? = null,
    val loading: Boolean = true,
    val verifyingSource: Boolean = false,
    val problem: CollabProblem? = null,
    val action: CollabAction? = null,
    val actionProblem: CollabProblem? = null,
    val created: GroupID? = null,
    val draft: String = "",
    val selected: List<ParticipantID> = emptyList(),
    val topic: String? = null,
    val awaitingReceipt: Boolean = false,
    val readFailed: Boolean = false,
    val draftError: CollabProblem? = null,
    val extraMentions: List<GroupMember> = emptyList(),
    val stored: Boolean = false,
) {
    val inRoundtable get() = detail?.activeRun?.let {
        it.policy.mode == RunPolicyMode.Roundtable || it.roundtablePhase == RoundtablePhase.FeedbackWindow
    } == true
    val ready get() = settings?.enabled == true && source != null
    val writable get() = ready && !verifyingSource && settings?.writable == true && action == null
    val canSend get() = writable && draftError != CollabProblem.DraftChanged && source?.allowsSend == true

    val mentionable get() = detail?.members.orEmpty().filter {
        it.kind != ParticipantKind.Human && it.role != GroupMemberRole.Observer && it.kind !is ParticipantKind.Unknown
    }
}

// The manager also parses whitespace-delimited mentions in the body (collab.resolveMentions).
// Disclose possible additional recipients before submitting text; never schedule a turn on the client.
private val mentionSeparator = Regex("[\\p{Z}\\s\\u0085]+")
internal fun String.mentionTokens(): Set<String> = split(mentionSeparator).asSequence()
    .filter { it.startsWith('@') }.map { it.drop(1).trimEnd { c -> c in ",.:;!?)]}" } }
    .filter { it.isNotBlank() }.toSet()

internal fun CollabState.additionalRecipients(tokens: Set<String>): List<GroupMember> {
    // The engine also compares display names when an id was already mentioned, including by the structured list.
    // Check both interpretations before confirmation. Adding an explicit id can itself enable a display-name match.
    val possible = mentionable.filter { it.participantId !in selected }
    return tokens.flatMap { token ->
        possible.filter { it.participantId.raw == token || it.displayName.equals(token, ignoreCase = true) }
    }.distinctBy { it.participantId }
}

internal val ExtensionMessagingSource.allowsSend: Boolean
    get() = "send" in capabilities.orEmpty() && "read_only" !in capabilities.orEmpty()

internal fun CollabDetail.canStartRoundtable(): Boolean {
    if (activeRun != null || group.activeRunId != null) return false
    val chair = group.defaultPolicy.chairId?.takeIf { it.raw.isNotEmpty() } ?: members.firstOrNull { it.role == GroupMemberRole.Chair }?.participantId
    if (chair == null || members.none { it.participantId == chair }) return false
    return members.any { member ->
        val capabilities = member.binding.capabilities.orEmpty()
        member.participantId != chair && member.role != GroupMemberRole.Observer &&
            member.kind != ParticipantKind.Human && member.kind !is ParticipantKind.Unknown &&
            BindingCapability.DraftRelayOnly !in capabilities &&
            (member.kind != ParticipantKind.PersonalAgent && member.binding.endpointKind != BindingEndpointKind.EnsembleRelay ||
                BindingCapability.StructuredReply in capabilities && BindingCapability.NonImpersonatingSend in capabilities)
    }
}
