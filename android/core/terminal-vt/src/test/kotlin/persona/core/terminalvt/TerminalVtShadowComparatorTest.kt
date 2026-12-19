package persona.core.terminalvt

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Test
import persona.core.terminal.TermCell
import persona.core.terminal.TermStyle
import persona.core.terminal.TerminalCursor
import persona.core.terminal.TerminalGrid

class TerminalVtShadowComparatorTest {
    @Test fun aggregatesMismatchesWithoutRetainingTextOrLinks() {
        val comparator = TerminalVtShadowComparator()
        assertEquals(TerminalVtShadowCounters(), comparator.counters)

        val same = GhosttyTerminalFrame(3, 1, listOf(listOf(TermCell("A"), TermCell.Blank, TermCell.Blank)),
            TerminalCursor(0, 1), GhosttyTerminalCursorStyle.BLOCK, false)
        assertEquals(TerminalVtShadowCounters(comparedFrames = 1),
            comparator.compare(3, listOf(listOf(TermCell("A"))), TerminalCursor(0, 1), same))

        val text = "private content"
        val url = "https://example.com/private"
        val different = GhosttyTerminalFrame(
            cols = 3,
            rows = 1,
            screen = listOf(listOf(TermCell(text, 2, TermStyle(bold = true, link = url)),
                TermCell("", 0), TermCell.Blank)),
            cursor = null,
            cursorStyle = GhosttyTerminalCursorStyle.BLOCK,
            alternateScreen = true,
        )
        val expected = TerminalVtShadowCounters(
            comparedFrames = 2, mismatchedFrames = 1, shapeMismatches = 1, cursorMismatches = 1,
            alternateScreenMismatches = 1, textMismatches = 2, widthMismatches = 2, styleMismatches = 1, linkMismatches = 1,
        )
        val output = comparator.compare(2, listOf(listOf(TermCell("A"))), TerminalCursor(0, 1), different)
        assertEquals(expected, output)
        assertEquals(expected, comparator.counters)
        assertFalse(output.toString().contains(text))
        assertFalse(output.toString().contains(url))

        val linkOnly = GhosttyTerminalFrame(3, 1, listOf(listOf(TermCell("A", style = TermStyle(link = url)),
            TermCell.Blank, TermCell.Blank)), TerminalCursor(0, 1), GhosttyTerminalCursorStyle.BLOCK, false)
        val afterLink = comparator.compare(3, listOf(listOf(TermCell("A"))), TerminalCursor(0, 1), linkOnly)
        assertEquals(expected.copy(comparedFrames = 3, mismatchedFrames = 2, linkMismatches = 2), afterLink)
    }

    @Test fun legacyAndNativeAgreeOnSimpleOutput() {
        val bytes = "\u001b[1mHello\u001b[0m\r\nWorld".encodeToByteArray()
        val legacy = TerminalGrid(12, 4).apply { feed(bytes) }
        GhosttyTerminalEngine.create(12, 4).use { engine ->
            val counters = TerminalVtShadowComparator().compare(
                legacy.cols, legacy.lines, TerminalCursor(legacy.cursorRow, legacy.cursorCol), engine.feed(bytes),
            )
            assertEquals(TerminalVtShadowCounters(comparedFrames = 1), counters)
        }
    }
}
