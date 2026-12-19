package persona.spacepro.state

import persona.core.contracts.SessionKey
import persona.core.contracts.api.TerminalSize

/** Where a terminal panel for a session is drawn. A session can show in both at once (main-window inspector + pop-out). */
enum class TerminalPanelRole {
    /** The pop-out `persona_agent_window`: the Agent's own window, so it drives the terminal size while it is open. */
    Detached,

    /** The companion subwindow next to the main cockpit. */
    Inspector,
}

/**
 * Decides which of a session's visible terminal panels sets the terminal's size. Panels of different sizes must not
 * each report theirs, or the hub resizes the terminal back and forth between them (#21529 review). One panel drives:
 * the pop-out window when it is open, otherwise the inspector; the others draw whatever grid the driver chose.
 * Not thread-safe: the controller calls it under its terminal lock.
 */
class TerminalViewportArbiter {
    private val reports = mutableMapOf<SessionKey, MutableMap<TerminalPanelRole, TerminalSize>>()

    data class Outcome(
        /** True when the reporting panel drives the size. */
        val isDriver: Boolean,
        /** The size the terminal should have after this report or release; null when no panel is left. */
        val effective: TerminalSize?,
        /** True when [effective] differs from the size before. */
        val changed: Boolean,
    )

    fun report(key: SessionKey, role: TerminalPanelRole, size: TerminalSize): Outcome {
        val before = effective(key)
        reports.getOrPut(key) { mutableMapOf() }[role] = TerminalGeometry.viewportSize(size.cols, size.rows)
        val after = effective(key)
        return Outcome(isDriver = driver(key) == role, effective = after, changed = before != after)
    }

    /** The panel went away; if it was driving, the next panel's size takes over. */
    fun release(key: SessionKey, role: TerminalPanelRole): Outcome {
        val before = effective(key)
        val panels = reports[key]
        panels?.remove(role)
        if (panels.isNullOrEmpty()) reports.remove(key)
        val after = effective(key)
        return Outcome(isDriver = false, effective = after, changed = after != null && before != after)
    }

    fun driver(key: SessionKey): TerminalPanelRole? {
        val panels = reports[key] ?: return null
        return TerminalPanelRole.entries.firstOrNull { it in panels }
    }

    fun effective(key: SessionKey): TerminalSize? = driver(key)?.let { reports[key]?.get(it) }

    fun clear() = reports.clear()
}
