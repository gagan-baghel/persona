package persona.core.terminalvt

import persona.core.terminal.TermCell
import persona.core.terminal.TermRow
import persona.core.terminal.TerminalCursor

/** Comparison totals for local shadow diagnostics. No per-frame positions, text, or hyperlinks leave the comparator. */
data class TerminalVtShadowCounters(
    val comparedFrames: Long = 0,
    val mismatchedFrames: Long = 0,
    val shapeMismatches: Long = 0,
    val cursorMismatches: Long = 0,
    val alternateScreenMismatches: Long = 0,
    val textMismatches: Long = 0,
    val widthMismatches: Long = 0,
    val styleMismatches: Long = 0,
    val linkMismatches: Long = 0,
)

/** Called only by an opted-in shadow observer. Counts viewport metadata per frame and content differences per cell. */
class TerminalVtShadowComparator {
    @Volatile
    var counters = TerminalVtShadowCounters()
        private set

    @Synchronized
    fun compare(
        referenceCols: Int,
        referenceScreen: List<TermRow>,
        referenceCursor: TerminalCursor?,
        shadow: GhosttyTerminalFrame,
    ): TerminalVtShadowCounters {
        val shape = referenceScreen.size != shadow.rows || referenceCols != shadow.cols
        val cursor = referenceCursor != shadow.cursor
        // The legacy VT subset has no alternate viewport.
        val alternateScreen = shadow.alternateScreen
        var text = 0L
        var width = 0L
        var style = 0L
        var link = 0L
        for (row in 0 until minOf(referenceScreen.size, shadow.rows)) {
            val expectedRow = referenceScreen[row]
            val actualRow = shadow.screen[row]
            for (col in 0 until minOf(referenceCols, shadow.cols)) {
                val expected = expectedRow.getOrElse(col) { TermCell.Blank }
                val actual = actualRow[col]
                if (expected.text != actual.text) text++
                if (expected.width != actual.width) width++
                val expectedStyle = expected.style
                val actualStyle = actual.style
                if (expectedStyle.link == actualStyle.link) {
                    if (expectedStyle != actualStyle) style++
                } else {
                    link++
                    if (expectedStyle.copy(link = actualStyle.link) != actualStyle) style++
                }
            }
        }
        val mismatched = shape || cursor || alternateScreen || text != 0L || width != 0L || style != 0L || link != 0L
        val previous = counters
        return TerminalVtShadowCounters(
            comparedFrames = previous.comparedFrames + 1,
            mismatchedFrames = previous.mismatchedFrames + mismatched.count(),
            shapeMismatches = previous.shapeMismatches + shape.count(),
            cursorMismatches = previous.cursorMismatches + cursor.count(),
            alternateScreenMismatches = previous.alternateScreenMismatches + alternateScreen.count(),
            textMismatches = previous.textMismatches + text,
            widthMismatches = previous.widthMismatches + width,
            styleMismatches = previous.styleMismatches + style,
            linkMismatches = previous.linkMismatches + link,
        ).also { counters = it }
    }

    private fun Boolean.count() = if (this) 1 else 0
}
