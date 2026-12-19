package persona.core.domain

import persona.core.contracts.Fold
import persona.core.contracts.Item
import persona.core.domain.ContinuityReducer.Gap
import persona.core.domain.ContinuitySync.Action
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assume.assumeTrue
import org.junit.Test
import java.lang.management.ManagementFactory

/**
 * #21189: a phone ran out of its 256 MiB heap inside the reducer's merge, which copied the whole chat once per fold and
 * once per work item of every batch (7,000 to 12,000 items in the crashes). A long chat's batch costs about one pass now,
 * and a chat nobody looks at can drop its older items without breaking continuity or paging back.
 */
class ContinuityMergeBudgetTest {
    @Test fun aWorkBatchIntoALongChatAllocatesAboutOnePassNotOnePerItem() {
        val threads = ManagementFactory.getThreadMXBean() as? com.sun.management.ThreadMXBean
        assumeTrue(threads != null && threads.isThreadAllocatedMemorySupported)
        threads!!.isThreadAllocatedMemoryEnabled = true
        val chat = longChat(12_000)
        val covered = chat.last().seq
        // A push of a running turn: 200 new work items, and three folds over work the chat already holds.
        val batch = List(200) { work(covered + 1 + it) } +
            listOf(fold(100, 160), fold(4_000, 4_100), fold(9_000, 9_050))

        val current = ContinuityReducer().apply { restore(chat, "h", covered, hasMore = true, loadedOnce = true) }
        val legacy = LegacyContinuityReducer().apply { restore(chat, "h", covered, hasMore = true, loadedOnce = true) }
        fun allocated(block: () -> Unit): Long {
            val before = threads.getThreadAllocatedBytes(Thread.currentThread().id)
            block()
            return threads.getThreadAllocatedBytes(Thread.currentThread().id) - before
        }
        val now = allocated { current.apply(batch, "h", fromSeq = covered, toSeq = covered + 200) }
        val before = allocated { legacy.apply(batch, "h", fromSeq = covered, toSeq = covered + 200) }

        assertEquals(legacy.items, current.items)
        assertTrue("merge allocated $now bytes", now < 2_000_000)
        assertTrue("legacy $before bytes vs now $now", before > 10 * now)
    }

    @Test fun aSupervisedChatIsNotCopiedOnEveryMerge() {
        // Every item already promoted: retaining them must not allocate a copy of each per merge.
        val chat = longChat(2_000).map { it.copy(supervisionUser = true) }
        val reducer = ContinuityReducer().apply { restore(chat, "h", chat.last().seq, hasMore = true, loadedOnce = true) }
        reducer.apply(listOf(work(chat.last().seq + 1)), "h", fromSeq = chat.last().seq, toSeq = chat.last().seq + 1)
        val kept = reducer.items.associateBy { it.id }
        reducer.apply(listOf(work(chat.last().seq + 2)), "h", fromSeq = chat.last().seq + 1, toSeq = chat.last().seq + 2)
        assertTrue(reducer.items.filter { it.id in kept }.all { it === kept[it.id] })
    }

    @Test fun trimmingKeepsTheNewestItemsAndContinuity() {
        val chat = longChat(1_000)
        val reducer = ContinuityReducer().apply { restore(chat, "h", chat.last().seq, hasMore = false, loadedOnce = true) }
        assertFalse(reducer.trimOlder(1_000))

        assertTrue(reducer.trimOlder(300))
        assertEquals(chat.takeLast(300), reducer.items)
        assertEquals("h", reducer.history)
        assertEquals(chat.last().seq, reducer.covered)
        assertTrue(reducer.loadedOnce)
        // Older items can be read again.
        assertEquals(true, reducer.hasMore)

        // A push continuing from coverage still lands with no gap.
        val next = work(chat.last().seq + 1)
        assertEquals(Gap.None, reducer.apply(listOf(next), "h", fromSeq = chat.last().seq, toSeq = next.seq))
        assertEquals(next, reducer.items.last())

        // Paging back asks from the first kept item and joins without a hole.
        val sync = ContinuitySync(reducer)
        val older = sync.loadOlder().single() as Action.FetchOlder
        assertEquals(chat[700].seq, older.beforeSeq)
        sync.older(chat.subList(400, 700), hasMore = true)
        assertEquals(chat.subList(400, 1_000) + next, reducer.items)
    }

    @Test fun trimmingNeverSplitsALine() {
        // Three items share each seq (one transcript line).
        val chat = (1..100).flatMap { seq -> listOf(0, 1, 2).map { Item(if (it == 0) "i$seq" else "i$seq#$it", seq, kind = "thinking", role = "assistant") } }
        val reducer = ContinuityReducer().apply { restore(chat, "h", 100, loadedOnce = true) }
        assertTrue(reducer.trimOlder(31))
        assertEquals(33, reducer.items.size)
        assertEquals(90, reducer.firstSeq)
        // One line larger than the limit is kept whole.
        assertFalse(ContinuityReducer().apply { restore(chat.take(3), "h", 1) }.trimOlder(2))
    }

    @Test fun trimmingNeverCutsIntoAFold() {
        // A collapsed fold at seq 10 covers through seq 60, with the user's messages from 41 inside its range (a fold
        // replaces only work): the cut at 51 moves back to the fold.
        val chat = (1..9).map { text(it) } + fold(10, 60) + (41..100).map { text(it) }
        val reducer = ContinuityReducer().apply { restore(chat, "h", 100, loadedOnce = true) }
        assertTrue(reducer.trimOlder(50))
        assertEquals(10, reducer.firstSeq)
        assertEquals(61, reducer.items.size)
    }

    @Test fun anOpenedFoldStaysWholeOrIsForgotten() {
        val work = (11..60).map { work(it) }
        val chat = (1..9).map { text(it) } + fold(10, 60) + (61..100).map { text(it) }
        val reducer = ContinuityReducer().apply { restore(chat, "h", 100, hasMore = false, loadedOnce = true) }
        reducer.unfold(chat[9], work)
        // The cut would fall inside the opened fold's work: it moves back to the fold's first item.
        assertTrue(reducer.trimOlder(60))
        assertEquals(11, reducer.firstSeq)
        // Still opened: the hub resending the same fold leaves its work open.
        reducer.apply(listOf(chat[9]), "h")
        assertEquals(11, reducer.firstSeq)
        assertTrue(reducer.items.none { it.kind == "fold" })

        // Cut past the whole fold: its work goes, and a page that brings the fold back shows it folded, no hole.
        assertTrue(reducer.trimOlder(20))
        assertEquals(81, reducer.firstSeq)
        reducer.older(chat.subList(0, 10) + (61..80).map { text(it) }, hasMore = false)
        assertEquals(chat, reducer.items)
        assertNull(reducer.items.firstOrNull { it.kind == "thinking" })
    }

    private fun longChat(size: Int): List<Item> = List(size) { index ->
        val seq = index + 1
        if (seq % 20 == 1) text(seq) else work(seq)
    }

    private fun text(seq: Int) = Item("i$seq", seq, role = "user", kind = "text", text = "q$seq")

    private fun work(seq: Int) = if (seq % 2 == 0) Item("i$seq", seq, role = "assistant", kind = "tool_use", toolUseId = "u$seq")
        else Item("i$seq", seq, role = "assistant", kind = "thinking", text = "t$seq")

    private fun fold(seq: Int, through: Int) =
        Item("f$seq", seq, role = "assistant", kind = "fold", fold = Fold(items = through - seq, throughSeq = through, throughId = "i$through"))
}
