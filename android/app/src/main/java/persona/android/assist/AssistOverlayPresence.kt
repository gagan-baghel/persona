package persona.android.assist

import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update

/**
 * Whether a digital assistant overlay ([PersonaVoiceInteractionSession]) is on screen over an unlocked phone.
 *
 * The overlay covers `MainActivity`, which then stops, so the process lifecycle alone says Persona is in the background
 * while the user is talking to it. Phone tools and the connection cadence read this as well. Each session registers
 * under its own token, so a closing session's late `onDestroy` cannot clear a newer session's `onShow`.
 */
internal class AssistOverlayPresenceState {
    private val sessions = MutableStateFlow<Set<Int>>(emptySet())
    private val mutableVisible = MutableStateFlow(false)
    val visible: StateFlow<Boolean> = mutableVisible.asStateFlow()

    fun shown(token: Int) = change { it + token }

    fun hidden(token: Int) = change { it - token }

    private fun change(transform: (Set<Int>) -> Set<Int>) = synchronized(this) {
        sessions.update(transform)
        mutableVisible.value = sessions.value.isNotEmpty()
    }
}

/** The process-wide overlay presence that the sessions report to and AppServices / ConnectionRuntime read. */
internal object AssistOverlayPresence {
    private val state = AssistOverlayPresenceState()
    val visible: StateFlow<Boolean> get() = state.visible

    fun shown(token: Int) = state.shown(token)

    fun hidden(token: Int) = state.hidden(token)
}
