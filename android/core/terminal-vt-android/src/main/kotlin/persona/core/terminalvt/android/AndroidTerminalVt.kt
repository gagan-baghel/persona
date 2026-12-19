package persona.core.terminalvt.android

import persona.core.terminal.ScrollbackGrid
import persona.core.terminalvt.GhosttyTerminalEngine

/** Entry point for Android callers that explicitly opt in to the packaged terminal engine. */
object AndroidTerminalVt {
    fun create(cols: Int, rows: Int, maxScrollback: Int = ScrollbackGrid.LIMIT): GhosttyTerminalEngine =
        GhosttyTerminalEngine.create(cols, rows, maxScrollback)
}
