package persona.feature.assistant

import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import persona.core.contracts.AgentState
import persona.core.contracts.Item
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.designsystem.PersonaState

/**
 * What Persona's face shows for the conversation on screen (iOS `AppModel.personaState`, docs/apple/persona.md "States"):
 * "Offline" when the hub or Persona's machine is out of reach (the conversation's, or [assistantMachine] on the
 * new-conversation page, where [session] is null), "Needs you" when the conversation waits on the user, and "Thinking" or
 * "Working" while a turn runs, else "Idle". Like iOS and Web, a running turn thinks until its latest item is reply/tool work.
 */
internal fun personaState(session: Session?, hubOnline: Boolean, machines: List<Machine>, assistantMachine: String = "",
    latest: Item? = null): PersonaState = when {
    !hubOnline -> PersonaState.Offline
    machines.firstOrNull { it.id == (session?.machineId ?: assistantMachine) }?.online == false -> PersonaState.Offline
    session == null -> PersonaState.Idle
    session.agentState == AgentState.NeedsYou || session.pendingInteractions > 0 -> PersonaState.NeedsYou
    session.agentState == AgentState.Working ->
        if (latest == null || latest.role == "user" || latest.kind == "thinking") PersonaState.Thinking else PersonaState.Working
    else -> PersonaState.Idle
}

@Composable
internal fun assistantFaceState(active: SessionKey?, session: Session?, hubOnline: Boolean, machines: List<Machine>,
    assistantMachine: String): Pair<PersonaState, (Item?) -> Unit> {
    var latestItem by remember(active) { mutableStateOf<Item?>(null) }
    return personaState(session, hubOnline, machines, assistantMachine, latestItem) to { latestItem = it }
}
