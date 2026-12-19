package persona.core.domain

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Item
import persona.core.domain.ContinuityReducer.Gap
import persona.core.domain.ContinuitySync.Action

class ContinuityCommittedCursorTest {
    private fun item(id: String, seq: Int, role: String = "assistant", kind: String = "text", text: String = "") =
        Item(id = id, seq = seq, role = role, kind = kind, text = text)

    @Test
    fun committedToSeqAnchorsFetchAfterAndSubscribeAndRecoversInPlaceBackfill() {
        val reducer = ContinuityReducer()
        val sync = ContinuitySync(reducer)

        reducer.latest(
            items = listOf(
                item("8#0", 8, role = "user", text = "question"),
                item("9#0", 9, kind = "thinking", text = "step 1"),
                item("12#0", 12, kind = "thinking", text = "step 4"),
            ),
            history = "h1",
            toSeq = 12,
            hasMore = true,
            committedToSeq = 8,
        )
        assertEquals(12, reducer.covered)
        assertEquals(8, reducer.committedToSeq)
        assertEquals(8, reducer.stableCovered)

        // Reconnect anchors on committedToSeq (8), not inflated covered (12).
        assertEquals(listOf(Action.Subscribe(8, foldWork = true)), sync.reconnect())

        // WS push omitting committedToSeq preserves the active watermark.
        assertEquals(
            Gap.None,
            reducer.apply(
                items = emptyList(),
                history = "h1",
                fromSeq = 12,
                toSeq = 12,
                committedToSeq = null,
            ),
        )
        assertEquals(8, reducer.committedToSeq)

        // Gapped live push triggers FetchAfter anchored on committedToSeq (8), NOT covered (12).
        val pushGap = reducer.apply(
            items = listOf(item("14#0", 14, role = "user", text = "next")),
            history = "h1",
            fromSeq = 13,
            toSeq = 14,
        )
        assertEquals(Gap.Fill, pushGap)
        assertEquals(listOf(Action.FetchAfter(8)), sync.settle(pushGap))

        // Multi-page catch-up from 8 advances cleanly to 12 without looping back to 8,
        // recovering an in-place reply at seq 12 before finishing through seq 14.
        val page1 = sync.after(
            items = listOf(
                item("12#0", 12, kind = "thinking", text = "step 4"),
                item("12#1", 12, kind = "text", text = "full persisted reply"),
            ),
            history = "h1",
            fromSeq = 8,
            toSeq = 12,
            moreAfter = true,
        )
        assertEquals(Gap.Fill, page1.gap)
        assertEquals(listOf(Action.FetchAfter(12)), page1.actions)

        val page2 = sync.after(
            items = listOf(
                item("13#0", 13, text = "done"),
                item("14#0", 14, role = "user", text = "next"),
            ),
            history = "h1",
            fromSeq = 12,
            toSeq = 14,
            moreAfter = false,
        )
        assertEquals(Gap.None, page2.gap)
        assertTrue(page2.actions.isEmpty())
        assertTrue(reducer.items.any { it.id == "12#1" && it.text == "full persisted reply" })
    }

    @Test
    fun syntheticTailShrinkTriggersReloadAndDropsGhostSyntheticSteps() {
        val reducer = ContinuityReducer()
        val sync = ContinuitySync(reducer)

        reducer.latest(
            items = listOf(
                item("1#0", 1, role = "user", text = "first"),
                item("5#0", 5, kind = "thinking", text = "synthetic live step"),
            ),
            history = "h1",
            toSeq = 5,
            hasMore = false,
            committedToSeq = 0,
        )
        assertEquals(0, reducer.committedToSeq)
        assertEquals(listOf(Action.Subscribe(null, foldWork = true)), sync.reconnect())

        // Persisted transcript shrank from 5 -> 2: incremental replay anchored at 0 triggers Gap.Reload.
        val shrinkGap = reducer.apply(
            items = listOf(
                item("1#0", 1, role = "user", text = "first"),
                item("2#0", 2, text = "final reply"),
            ),
            history = "h1",
            fromSeq = 0,
            toSeq = 2,
            moreAfter = false,
        )
        assertEquals(Gap.Reload, shrinkGap)
        assertEquals(listOf(Action.FetchLatest(foldWork = true)), sync.settle(shrinkGap))

        // Reload drops vanished synthetic step 5#0 and clears committedToSeq.
        sync.reload(
            items = listOf(
                item("1#0", 1, role = "user", text = "first"),
                item("2#0", 2, text = "final reply"),
            ),
            history = "h1",
            toSeq = 2,
            hasMore = false,
            committedToSeq = null,
        )
        assertEquals(2, reducer.covered)
        assertNull(reducer.committedToSeq)
        assertEquals(listOf("1#0", "2#0"), reducer.items.map { it.id })
    }

    @Test
    fun authoritativeLatestDropsObsoleteSyntheticStepsWhilePreservingOlderHistory() {
        val reducer = ContinuityReducer()
        reducer.latest(
            items = listOf(
                item("6#0", 6, role = "user", text = "prompt"),
                item("7#synth", 7, kind = "thinking", text = "live"),
                item("8#synth", 8, kind = "thinking", text = "vanishing"),
            ),
            history = "h1",
            toSeq = 8,
            hasMore = true,
            committedToSeq = 6,
        )
        reducer.older(
            items = listOf(
                item("1#0", 1, role = "user", text = "old Q"),
                item("2#0", 2, text = "old A"),
            ),
            hasMore = false,
        )
        assertEquals(false, reducer.hasMore)

        reducer.latest(
            items = listOf(
                item("6#0", 6, role = "user", text = "prompt"),
                item("7#real", 7, text = "persisted reply"),
            ),
            history = "h1",
            toSeq = 7,
            hasMore = true,
            committedToSeq = null,
        )
        assertEquals(7, reducer.covered)
        assertNull(reducer.committedToSeq)
        assertEquals(false, reducer.hasMore)
        assertEquals(listOf("1#0", "2#0", "6#0", "7#real"), reducer.items.map { it.id })
    }

    private fun userLine(id: String, seq: Int) =
        Item(id = id, seq = seq, role = "user", kind = "text", text = "question", clientMsgId = "m-1")

    private fun syntheticTurn(): ContinuityReducer = ContinuityReducer().apply {
        latest(
            items = listOf(
                item("40#0", 40, text = "previous answer"),
                userLine("41@live#0", 41),
                item("42@live#0", 42, kind = "thinking", text = "live step"),
            ),
            history = "h1",
            toSeq = 42,
            hasMore = false,
            committedToSeq = 40,
        )
        assertEquals(40, stableCovered)
    }

    @Test
    fun incrementalRereadReplacesSameSeqProjectionThatChangedIdOnPersistence() {
        val reducer = syntheticTurn()
        val gap = reducer.apply(
            items = listOf(
                userLine("41@disk#0", 41),
                item("42@disk#0", 42, kind = "thinking", text = "step"),
                item("43#0", 43, text = "answer"),
            ),
            history = "h1",
            fromSeq = 40,
            toSeq = 43,
        )
        assertEquals(Gap.None, gap)
        assertEquals(listOf("40#0", "41@disk#0", "42@disk#0", "43#0"), reducer.items.map { it.id })
        assertEquals(43, reducer.covered)
        assertNull(reducer.committedToSeq)
        assertEquals(43, reducer.stableCovered)
    }

    @Test
    fun cappedIncrementalRereadPrunesEachPageAndSettlesTheWatermarkAtTheEnd() {
        val reducer = syntheticTurn()
        val sync = ContinuitySync(reducer)
        val first = sync.after(listOf(userLine("41@disk#0", 41)), "h1", fromSeq = 40, toSeq = 41, moreAfter = true)
        assertEquals(Gap.Fill, first.gap)
        assertEquals(listOf("40#0", "41@disk#0", "42@live#0"), reducer.items.map { it.id })
        assertEquals(40, reducer.committedToSeq)

        val second = sync.after(
            listOf(
                item("42@disk#0", 42, kind = "thinking", text = "step"),
                item("42@disk#1", 42, text = "answer"),
            ),
            "h1", fromSeq = 41, toSeq = 42,
        )
        assertEquals(Gap.None, second.gap)
        assertEquals(listOf("40#0", "41@disk#0", "42@disk#0", "42@disk#1"), reducer.items.map { it.id })
        assertNull(reducer.committedToSeq)
        assertEquals(42, reducer.stableCovered)
    }

    @Test
    fun pushesAboveTheWatermarkAndStillSyntheticRereadsKeepWhatTheyDoNotReplace() {
        val reducer = syntheticTurn()
        // A live push past the watermark is not a re-read: nothing below it is dropped and the watermark stays.
        reducer.apply(listOf(item("43@live#0", 43, kind = "thinking", text = "next live step")), "h1", fromSeq = 42, toSeq = 43)
        assertEquals(listOf("40#0", "41@live#0", "42@live#0", "43@live#0"), reducer.items.map { it.id })
        assertEquals(40, reducer.committedToSeq)

        // An empty answer proves nothing about the range: keep the projection.
        assertEquals(Gap.None, reducer.apply(emptyList(), "h1", fromSeq = 40, toSeq = 43))
        assertEquals(4, reducer.items.size)
        assertEquals(40, reducer.committedToSeq)

        // A re-read that is itself still partly synthetic replaces the range and moves the watermark to its own.
        reducer.apply(
            listOf(
                userLine("41@disk#0", 41),
                item("42@disk#0", 42, kind = "thinking", text = "step"),
                item("43@live#0", 43, kind = "thinking", text = "next live step"),
            ),
            "h1", fromSeq = 40, toSeq = 43, committedToSeq = 42,
        )
        assertEquals(listOf("40#0", "41@disk#0", "42@disk#0", "43@live#0"), reducer.items.map { it.id })
        assertEquals(42, reducer.committedToSeq)
        assertEquals(42, reducer.stableCovered)
    }
}
