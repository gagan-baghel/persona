package persona.platform.phonetools.control

import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow

/**
 * Tells Persona's assistant overlay (the digital assistant sheet in the app module) to step aside while a remote screen
 * control task hands the phone's full screen to the person ([HandoverPhase.FULLSCREEN]), and to come back afterwards.
 *
 * Holds are keyed, so taking one twice or releasing it twice is harmless; the overlay is suspended while any hold is
 * held. An inline handover never takes a hold. The executor releases its hold on hand back, stop, the end of the task
 * and every reset; the overlay keeps its conversation and draft while suspended.
 */
object AssistOverlayHandoverBus {
    private val lock = Any()
    private val holders = LinkedHashSet<String>()
    private val suspended = MutableStateFlow(false)

    /** True while at least one fullscreen handover needs the assistant overlay out of the way. */
    val suspendedForFullscreen: StateFlow<Boolean> = suspended.asStateFlow()

    val isSuspended: Boolean get() = suspended.value

    fun suspendForFullscreen(owner: String) = synchronized(lock) {
        val _ = holders.add(owner)
        suspended.value = true
    }

    fun releaseFullscreen(owner: String) = synchronized(lock) {
        val _ = holders.remove(owner)
        suspended.value = holders.isNotEmpty()
    }

    fun clearAll() = synchronized(lock) {
        holders.clear()
        suspended.value = false
    }

    internal fun holderCount(): Int = synchronized(lock) { holders.size }
}
