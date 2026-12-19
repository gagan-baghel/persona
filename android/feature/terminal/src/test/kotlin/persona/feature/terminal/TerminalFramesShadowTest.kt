package persona.feature.terminal

import java.util.Base64
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.TerminalEvent
import persona.core.terminal.TerminalGrid
import persona.core.terminalvt.TerminalVtShadowCounters

class TerminalFramesShadowTest {
    @Test fun defaultFramesNeverCreateTheNativeEngine() {
        var nativeCalls = 0
        val frames = TerminalFrames(createShadow = { _, _ ->
            nativeCalls++
            error("The default path must never request a native engine")
        })
        frames.use {
            assertEquals(TerminalFrames.Result.Applied, it.apply(frame(1, true, "first")))
            assertEquals(TerminalFrames.Result.Applied, it.apply(frame(2, false, " result")))
            assertEquals("first result", TerminalGrid.plain(it.view().lines.first()))
            it.forget()
        }
        assertEquals(0, nativeCalls)
    }

    @Test fun optedInNativeShadowKeepsLegacyScreenCursorAndScrollbackAcrossResync() {
        val reports = mutableListOf<TerminalVtShadowCounters>()
        val legacy = TerminalFrames()
        TerminalFrames(shadowEnabled = true, reportShadow = { reports.add(it) }).use { shadowed ->
            fun applyAndCompare(frame: TerminalEvent, result: TerminalFrames.Result = TerminalFrames.Result.Applied) {
                assertEquals(result, legacy.apply(frame, keep = true))
                assertEquals(result, shadowed.apply(frame, keep = true))
                assertEquals(legacy.view(), shadowed.view())
            }

            applyAndCompare(frame(1, true, screen(1)))
            applyAndCompare(frame(2, false, screen(2)))
            assertEquals(1, shadowed.view().screenStart)
            assertEquals("line 1", TerminalGrid.plain(shadowed.view().lines.first()))
            // Ghostty enters the alternate screen. The legacy subset continues drawing its primary screen.
            applyAndCompare(frame(3, false, "\u001b[?1049h\u001b[?25lother screen"))
            assertEquals(null, shadowed.view().cursor)
            assertEquals(3L, reports.last().comparedFrames)
            assertEquals(1L, reports.last().alternateScreenMismatches)

            applyAndCompare(frame(3, false, "duplicate"), TerminalFrames.Result.Duplicate)
            applyAndCompare(frame(5, false, "gap"), TerminalFrames.Result.Gap)
            assertEquals(3, reports.size)
            applyAndCompare(frame(6, true, screen(10), cols = 24))
            assertEquals(4L, reports.last().comparedFrames)
            assertEquals(24, shadowed.view().cols)
        }
    }

    @Test fun nativeLoadFailureDisablesShadowWithoutChangingTheLegacyResult() {
        var attempts = 0
        val reports = mutableListOf<TerminalVtShadowCounters>()
        TerminalFrames(shadowEnabled = true, createShadow = { _, _ ->
            attempts++
            throw UnsatisfiedLinkError()
        }, reportShadow = { reports.add(it) }).use { shadowed ->
            assertEquals(TerminalFrames.Result.Applied, shadowed.apply(frame(1, true, "first")))
            assertEquals(TerminalFrames.Result.Applied, shadowed.apply(frame(2, true, "second")))
            assertEquals("second", TerminalGrid.plain(shadowed.view().lines.first()))
        }
        assertEquals(1, attempts)
        assertTrue(reports.isEmpty())
    }

    private fun frame(seq: Int, full: Boolean, text: String, cols: Int = 20) = TerminalEvent(
        "machine", "session", "epoch", seq.toLong(), full, cols, 4,
        Base64.getEncoder().encodeToString(text.toByteArray()),
    )

    private fun screen(from: Int) = buildString {
        append("\u001b[2J")
        repeat(4) { row -> append("\u001b[${row + 1};1Hline ${from + row}") }
    }
}
