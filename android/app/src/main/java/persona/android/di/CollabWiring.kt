package persona.android.di

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.combine
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.AssistantRepository
import persona.core.data.RealCollabCandidates
import persona.core.hub.HttpCollabTransport
import persona.core.hub.HubChatTransport
import persona.feature.inbox.collab.CollabWorkspace

/** Bind the plain (single-group) repositories before the app applies its merged machine-id namespace. */
internal fun collabWorkspaces(
    stack: GroupStack,
    assistant: AssistantRepository,
    managers: ManagerRosterSource,
    runtime: ConnectionRuntime,
): Flow<CollabWorkspace?> = combine(runtime.scopedData, AssistantManagerChoice.current) { data, choice ->
    val socket = stack.connection
    if (data !== stack.data || choice.hubId != socket.http.hubId) return@combine null
    // Changing the default while the same manager remains selected does not retire its page.
    fun current() = stack.current && runtime.scopedData.value === data &&
        AssistantManagerChoice.current.value.generation == choice.generation
    val owner = choice.shown
    CollabWorkspace(
        pairing = stack.group.group.home.pairing.scope,
        storage = stack.data.scope,
        manager = owner,
        generation = choice.generation,
        api = HttpCollabTransport(socket, owner, ::current),
        candidates = RealCollabCandidates(
            managerId = owner,
            transport = HubChatTransport(socket),
            conversations = {
                assistant.refresh()
                val snapshot = assistant.assistant.value
                if (!current() || snapshot.managerId != owner) throw CancellationException("Assistant changed")
                snapshot.conversations
            },
            features = { socket.serverFeatures.value },
            roster = { managers.roster.value },
            isCurrent = ::current,
        ),
        events = socket.events,
        compatibility = socket.compatibility,
        drafts = stack.data.drafts,
        computerName = { id ->
            stack.repositories.shownRepository.machines.value.firstOrNull { it.id == id }?.name?.takeIf(String::isNotBlank)
        },
        isCurrent = ::current,
    )
}
