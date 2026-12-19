package persona.feature.terminal

import java.util.Base64
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertSame
import org.junit.Assert.assertThrows
import org.junit.Test
import persona.core.contracts.TerminalEvent
import persona.core.terminal.ScrollbackGrid
import persona.core.terminal.TerminalGrid
import persona.core.terminal.TerminalGridEngine
import persona.core.terminalvt.GhosttyTerminalEngine
import persona.core.terminalvt.TerminalVtShadowCounters

class TerminalFramesNativeTest {
    @Test fun offIsLegacyAndBothSwitchDirectionsWaitForAFullFrame() {
        val preferences = MemoryTerminalPreferences()
        val engines = NativeEngines()
        assertFalse(preferences.nativeVtEnabled)
        TerminalFrames(nativeEnabled = { preferences.nativeVtEnabled }, createNative = engines::create).use { frames ->
            frames.applyScreen(1, true, "primary")
            preferences.nativeVtEnabled = true
            frames.applyScreen(2, false, "-diff")
            assertEquals("primary-diff", frames.view().textAt(0))
            assertEquals(0, engines.created.size)

            frames.applyScreen(3, true, "primary")
            val first = engines.created.single()
            val snapshot = frames.view().lines
            preferences.nativeVtEnabled = false
            frames.applyScreen(4, false, "\u001b[?1049h\u001b[Halt")
            assertEquals("alt", frames.view().textAt(0))
            assertEquals("primary", TerminalGrid.plain(snapshot[0]))
            assertEquals(0, first.closeCalls)

            frames.applyScreen(5, true, "legacy")
            first.assertClosed()
            frames.applyScreen(6, false, "\u001b[?1049h\u001b[HX")
            assertEquals("Xegacy", frames.view().textAt(0))
            assertEquals(1, engines.created.size)

            preferences.nativeVtEnabled = true
            frames.forget()
            assertEquals(TerminalFrames.Result.Gap, frames.apply(terminalFrame(8, false, "orphaned diff")))
            frames.applyScreen(9, true, "new native")
            assertEquals(2, engines.created.size)
            frames.forget()
            engines.created.last().assertClosed()
        }
        engines.created.forEach(TrackedNative::assertClosed)
    }

    @Test fun nativeCreateLinkageFailureReplaysTheFullFrameOnLegacy() {
        var attempts = 0
        TerminalFrames(nativeEnabled = { true }, createNative = { _, _ ->
            attempts++
            throw UnsatisfiedLinkError()
        }).use { frames ->
            frames.applyScreen(1, true, "replayed")
            frames.applyScreen(2, false, "-diff")
            assertEquals("replayed-diff", frames.view().textAt(0))
            frames.applyScreen(3, true, "still legacy")
            assertEquals("still legacy", frames.view().textAt(0))
            assertEquals(1, attempts)
            assertEquals(1L, frames.nativeFailures)
        }
    }

    @Test fun validationPrecedesEngineSelectionAndNativeFeed() {
        val engines = NativeEngines()
        TerminalFrames(nativeEnabled = { true }, createNative = engines::create).use { frames ->
            val malformed = terminalFrame(1, true, "discarded").copy(data = "*")
            assertEquals(TerminalFrames.Result.Gap, frames.apply(malformed))
            assertEquals(0, engines.created.size)
            frames.applyScreen(1, true, "initial")
            assertEquals(TerminalFrames.Result.Duplicate, frames.apply(malformed.copy(full = false)))
            assertEquals("initial", frames.view().textAt(0))
            assertEquals(0, engines.created.single().closeCalls)

            val resizedDiff = terminalFrame(2, false, "discarded", cols = 25)
            assertEquals(TerminalFrames.Result.Gap, frames.apply(resizedDiff))
            engines.created.single().assertClosed()
            assertEquals(TerminalFrames.Result.Gap, frames.apply(terminalFrame(2, false, "discarded", epoch = "other")))
            frames.applyScreen(3, true, "new subscription")
            assertEquals("new subscription", frames.view().textAt(0))
            assertEquals(2, engines.created.size)
        }
    }

    @Test fun nativeResizeFailureClosesTheHandleAndReplaysTheFullFrameOnLegacy() {
        val engines = NativeEngines()
        TerminalFrames(nativeEnabled = { true }, createNative = engines::create).use { frames ->
            frames.applyScreen(1, true, "before")
            val native = engines.created.single()
            native.beforeReset = { native.engine.resize(0, 4) }
            frames.applyScreen(2, true, "resize replayed", rows = 5)
            native.assertClosed()
            assertEquals(1L, frames.nativeFailures)
            assertEquals(5, frames.view().rows)
            assertEquals("resize replayed", frames.view().textAt(0))
            assertEquals(2, frames.seq)
        }
    }

    @Test fun nativeFeedFailureRejectsTheDiffAndForcesCleanFullRecoveryOnLegacy() {
        val engines = NativeEngines()
        TerminalFrames(nativeEnabled = { true }, createNative = engines::create).use { frames ->
            frames.applyScreen(1, true, "before")
            val native = engines.created.single()
            native.beforeFeed = { native.engine.feed(byteArrayOf(1), offset = -1) }
            assertEquals(TerminalFrames.Result.Gap, frames.apply(terminalFrame(2, false, "unapplied")))
            native.assertClosed()
            assertNull(frames.epoch)
            assertEquals(0, frames.seq)
            assertEquals("before", frames.view().textAt(0))
            assertEquals(TerminalFrames.Result.Gap, frames.apply(terminalFrame(3, false, "orphaned diff")))
            frames.applyScreen(4, true, "fresh")
            frames.applyScreen(5, false, "-diff")
            assertEquals("fresh-diff", frames.view().textAt(0))
            assertEquals(1, engines.created.size)
            assertEquals(1L, frames.nativeFailures)
        }
    }

    @Test fun nativeFeedFailureAfterMutatingAFullFrameReplaysOnlyOnLegacy() {
        val engines = NativeEngines()
        TerminalFrames(nativeEnabled = { true }, createNative = engines::create).use { frames ->
            frames.applyScreen(1, true, "before")
            val native = engines.created.single()
            native.beforeFeed = {
                native.engine.feed("discarded native state".encodeToByteArray())
                throw NoSuchMethodError()
            }
            frames.applyScreen(2, true, "accepted")
            native.assertClosed()
            assertEquals("accepted", frames.view().textAt(0))
            assertEquals(1L, frames.nativeFailures)
        }
    }

    @Test fun alternateEntryRedrawsAndExitLeavePrimaryScrollbackAlone() {
        TerminalFrames(nativeEnabled = { true }).use { frames ->
            frames.applyScreen(1, true, numberedRows(1), keep = true)
            frames.applyScreen(2, false, numberedRows(2), keep = true)
            val kept = frames.view().lines.first()
            assertEquals("line 1", TerminalGrid.plain(kept))
            assertEquals(1, frames.view().screenStart)

            // Every alt update resembles a scroll of the preceding screen, including the return to primary.
            frames.applyScreen(3, false, "\u001b[?1049h" + numberedRows(3), keep = true)
            assertEquals(1, frames.view().screenStart)
            assertEquals("line 3", frames.view().textAt(0))
            frames.applyScreen(4, false, numberedRows(4), keep = true)
            assertEquals(1, frames.view().screenStart)
            frames.applyScreen(5, false, numberedRows(1), keep = true)
            frames.applyScreen(6, false, "\u001b[?1049l", keep = true)
            assertEquals(1, frames.view().screenStart)
            assertSame(kept, frames.view().lines.first())
            assertEquals("line 2", frames.view().textAt(0))

            frames.applyScreen(7, true, "\u001b[?1049h" + numberedRows(1, 5), rows = 5, keep = true)
            assertEquals("line 1", frames.view().textAt(0))
            assertEquals(1, frames.view().screenStart)
            assertSame(kept, frames.view().lines.first())
        }
    }

    @Test fun nativePrimaryScrollbackKeepsItsCapAndGrowthOverlap() {
        TerminalFrames(nativeEnabled = { true }).use { frames ->
            frames.applyScreen(1, true, numberedRows(1), keep = true)
            for (seq in 2..ScrollbackGrid.LIMIT + 3) {
                frames.applyScreen(seq, false, numberedRows(seq), keep = true)
            }
            val beforeGrowth = frames.view()
            assertEquals(ScrollbackGrid.LIMIT, beforeGrowth.screenStart)
            assertEquals("line 3", TerminalGrid.plain(beforeGrowth.lines.first()))

            val expandedStart = ScrollbackGrid.LIMIT + 1
            frames.applyScreen(ScrollbackGrid.LIMIT + 4, true, numberedRows(expandedStart, 6), rows = 6, keep = true)
            val expanded = frames.view()
            assertEquals(ScrollbackGrid.LIMIT - 2, expanded.screenStart)
            assertEquals("line $expandedStart", expanded.textAt(0))
            assertEquals("line ${expandedStart - 1}", TerminalGrid.plain(expanded.lines[expanded.screenStart - 1]))
        }
    }

    @Test fun aTallerFullFrameRemovesVisibleHistoryWhenSwitchingInEitherDirection() {
        var enabled = false
        TerminalFrames(nativeEnabled = { enabled }).use { frames ->
            frames.applyScreen(1, true, numberedRows(1), keep = true)
            frames.applyScreen(2, false, numberedRows(2), keep = true)
            assertEquals(1, frames.view().screenStart)

            enabled = true
            frames.applyScreen(3, true, numberedRows(1, 6), rows = 6, keep = true)
            assertEquals(0, frames.view().screenStart)
            frames.applyScreen(4, false, numberedRows(2, 6), rows = 6, keep = true)
            assertEquals(1, frames.view().screenStart)

            enabled = false
            frames.applyScreen(5, true, numberedRows(1, 7), rows = 7, keep = true)
            assertEquals(0, frames.view().screenStart)
        }
    }

    @Test fun aFullFrameAfterANativeGapCanStillKeepRowsFromThePriorViewport() {
        val engines = NativeEngines()
        TerminalFrames(nativeEnabled = { true }, createNative = engines::create).use { frames ->
            frames.applyScreen(1, true, numberedRows(1), keep = true)
            assertEquals(TerminalFrames.Result.Gap, frames.apply(terminalFrame(3, false, ""), keep = true))
            engines.created.single().assertClosed()
            frames.applyScreen(4, true, numberedRows(2), keep = true)
            assertEquals(2, engines.created.size)
            assertEquals(1, frames.view().screenStart)
            assertEquals("line 1", TerminalGrid.plain(frames.view().lines.first()))
        }
        engines.created.forEach(TrackedNative::assertClosed)
    }

    @Test fun osc8LinksAreLimitedToLinkedCellsAndSurviveInOldSnapshots() {
        val link = "https://example.com/terminal"
        TerminalFrames(nativeEnabled = { true }).use { frames ->
            frames.applyScreen(1, true, "\u001b]8;;$link\u001b\\\u4e2d\u001b]8;;\u001b\\x")
            val row = frames.view().lines.first()
            assertEquals(link, row[0].style.link)
            assertEquals(2, row[0].width)
            assertEquals(0, row[1].width)
            assertNull(row[2].style.link)

            frames.applyScreen(2, false, "\u001b[2J\u001b[HX")
            assertNull(frames.view().lines.first()[0].style.link)
            assertEquals(link, row[0].style.link)
        }
    }

    @Test fun shadowRunsOnlyWhileLegacyRendersAndRestartsAfterSwitchingBack() {
        val engines = NativeEngines()
        val shadows = mutableListOf<GhosttyTerminalEngine>()
        val reports = mutableListOf<TerminalVtShadowCounters>()
        var enabled = false
        TerminalFrames(
            shadowEnabled = true,
            createShadow = { cols, rows -> GhosttyTerminalEngine.create(cols, rows, 0).also { shadows += it } },
            reportShadow = { reports += it },
            nativeEnabled = { enabled },
            createNative = engines::create,
        ).use { frames ->
            frames.applyScreen(1, true, "legacy")
            assertEquals(1L, reports.single().comparedFrames)
            enabled = true
            frames.applyScreen(2, true, "native")
            frames.applyScreen(3, false, "-diff")
            assertEquals(1, reports.size)
            assertThrows(IllegalStateException::class.java) { shadows.single().snapshot() }
            enabled = false
            frames.applyScreen(4, true, "legacy again")
            assertEquals(2, reports.size)
            assertEquals(2, shadows.size)
            assertEquals(0L, reports.last().mismatchedFrames)
        }
        engines.created.single().assertClosed()
        assertThrows(IllegalStateException::class.java) { shadows.last().snapshot() }
    }

    private fun TerminalFrames.applyScreen(seq: Int, full: Boolean, text: String, rows: Int = 4, keep: Boolean = false) {
        assertEquals(TerminalFrames.Result.Applied, apply(terminalFrame(seq, full, text, rows = rows), keep))
    }

    private fun TerminalFrames.View.textAt(row: Int) = TerminalGrid.plain(lines[screenStart + row])

    private fun numberedRows(from: Int, rows: Int = 4) = buildString {
        append("\u001b[2J")
        repeat(rows) { row -> append("\u001b[${row + 1};1Hline ${from + row}") }
    }
}

internal fun terminalFrame(seq: Int, full: Boolean, text: String, epoch: String = "epoch", cols: Int = 24, rows: Int = 4) =
    TerminalEvent("machine", "session", epoch, seq.toLong(), full, cols, rows,
        Base64.getEncoder().encodeToString(text.encodeToByteArray()))

internal class NativeEngines {
    val created = mutableListOf<TrackedNative>()

    fun create(cols: Int, rows: Int): TerminalGridEngine =
        TrackedNative(GhosttyTerminalEngine.create(cols, rows, 0)).also { created += it }
}

internal class TrackedNative(
    val engine: GhosttyTerminalEngine,
    private val grid: TerminalGridEngine = engine.asGridEngine(),
) : TerminalGridEngine by grid {
    var closeCalls = 0
        private set
    var beforeFeed: (() -> Unit)? = null
    var beforeReset: (() -> Unit)? = null

    override fun feed(bytes: ByteArray) {
        beforeFeed?.invoke()
        grid.feed(bytes)
    }

    override fun reset(cols: Int, rows: Int) {
        beforeReset?.invoke()
        grid.reset(cols, rows)
    }

    override fun close() {
        closeCalls++
        grid.close()
    }

    fun assertClosed() {
        assertEquals(1, closeCalls)
        assertThrows(IllegalStateException::class.java) { engine.snapshot() }
    }
}
