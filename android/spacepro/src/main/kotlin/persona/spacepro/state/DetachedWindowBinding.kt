package persona.spacepro.state

import persona.core.contracts.SessionKey

/**
 * Decides which Agent a pop-out `persona_agent_window` shows.
 *
 * The window's own bundle is the only authority. A window restored without a bundle may adopt the pop-out key that
 * existed when it first composed, once; it never follows later pop-outs, the selected Agent or the first session,
 * so two detached windows can never end up showing (and attaching to) the same or a swapped conversation.
 */
object DetachedWindowBinding {
    sealed interface Binding {
        val key: SessionKey?

        /** Both window extras were present. */
        data class Bound(override val key: SessionKey) : Binding

        /** No extras at all; pinned to the pop-out key captured when the window first composed. */
        data class LegacyFallback(override val key: SessionKey) : Binding

        /** Extras partial or missing and nothing to adopt: the window shows an explicit "open it again" state. */
        data object Unbound : Binding {
            override val key: SessionKey? = null
        }
    }

    fun resolve(bundleMachineId: String?, bundleSessionId: String?, poppedKey: SessionKey?): Binding {
        val machineId = bundleMachineId?.trim()?.takeIf(String::isNotEmpty)
        val sessionId = bundleSessionId?.trim()?.takeIf(String::isNotEmpty)
        return when {
            machineId != null && sessionId != null -> Binding.Bound(SessionKey(machineId, sessionId))
            machineId == null && sessionId == null && poppedKey != null -> Binding.LegacyFallback(poppedKey)
            else -> Binding.Unbound
        }
    }
}
