package persona.core.domain

import persona.core.contracts.Fold
import persona.core.contracts.Item
import org.junit.Assert.assertEquals
import org.junit.Test
import kotlin.random.Random

/**
 * #21189 rewrote [ContinuityReducer]'s merge to stop copying the whole chat per batch item. These random histories hold
 * it to the reducer it replaced ([LegacyContinuityReducer]): every operation, on both, leaves the same items (with their
 * promotion), history, coverage, pagination, loadedOnce and gap. The shared fixtures (ContinuityFixtureTest) pin the
 * iOS rules; this covers the mixes they do not spell out: repeated ids, folds over work in both directions, opened folds
 * and supervision promotion through every path.
 */
class ContinuityMergeEquivalenceTest {
    @Test fun randomHistoriesMatchTheReducerItReplaced() {
        repeat(1_500) { seed -> replay(seed, steps = 40) }
    }

    private fun replay(seed: Int, steps: Int) {
        val random = Random(seed)
        val current = ContinuityReducer()
        val legacy = LegacyContinuityReducer()
        fun check(step: Int, what: String, gap: Any? = null, legacyGap: Any? = null) {
            val at = "seed $seed step $step ($what)"
            assertEquals("$at: gap", legacyGap?.toString(), gap?.toString())
            assertEquals("$at: items", legacy.items, current.items)
            assertEquals("$at: history", legacy.history, current.history)
            assertEquals("$at: covered", legacy.covered, current.covered)
            assertEquals("$at: hasMore", legacy.hasMore, current.hasMore)
            assertEquals("$at: loadedOnce", legacy.loadedOnce, current.loadedOnce)
            assertEquals("$at: firstSeq", legacy.firstSeq, current.firstSeq)
        }
        for (step in 0 until steps) {
            val history = when (random.nextInt(12)) { 0 -> "h2"; 1 -> null; else -> "h1" }
            val batch = batch(random)
            val toSeq = batch.maxOfOrNull { it.seq }?.takeIf { random.nextInt(4) != 0 } ?: random.nextInt(80).takeIf { random.nextBoolean() }
            val hasMore = when (random.nextInt(3)) { 0 -> null; 1 -> true; else -> false }
            when (random.nextInt(9)) {
                0, 1, 2 -> {
                    val fromSeq = if (random.nextBoolean()) null else maxOf(0, current.covered + random.nextInt(-3, 4))
                    val backlog = random.nextInt(4) == 0
                    val moreAfter = random.nextInt(5) == 0
                    check(step, "apply",
                        current.apply(batch, history, fromSeq, toSeq, backlog, hasMore, moreAfter),
                        legacy.apply(batch, history, fromSeq, toSeq, backlog, hasMore, moreAfter))
                }
                3 -> {
                    current.latest(batch, history, toSeq, hasMore); legacy.latest(batch, history, toSeq, hasMore)
                    check(step, "latest")
                }
                4 -> {
                    val more = random.nextBoolean()
                    current.replace(batch, history, toSeq, more); legacy.replace(batch, history, toSeq, more)
                    check(step, "replace")
                }
                5 -> {
                    current.older(batch, hasMore); legacy.older(batch, hasMore)
                    check(step, "older")
                }
                6 -> {
                    val fold = current.items.filter { it.kind == "fold" }.randomOrNull(random) ?: continue
                    current.unfold(fold, batch); legacy.unfold(fold, batch)
                    check(step, "unfold")
                }
                7 -> {
                    // A cache may repeat ids; the last copy wins and promotion marks are kept for the next merge.
                    val cached = batch + batch.take(random.nextInt(batch.size + 1)).map { it.copy(text = "again") }
                    val covered = random.nextInt(-1, 60)
                    val loaded = random.nextBoolean()
                    current.restore(cached, history, covered, hasMore, loaded); legacy.restore(cached, history, covered, hasMore, loaded)
                    check(step, "restore")
                }
                else -> {
                    val fromSeq = maxOf(0, current.covered)
                    val moreAfter = random.nextBoolean()
                    check(step, "push", current.push(batch, history, fromSeq, toSeq, moreAfter),
                        legacy.push(batch, history, fromSeq, toSeq, moreAfter))
                }
            }
        }
    }

    /** Items over a small seq range, so ids repeat across batches and folds overlap the work they cover. */
    private fun batch(random: Random): List<Item> = List(random.nextInt(0, 14)) {
        val seq = random.nextInt(1, 60)
        val part = random.nextInt(0, 3)
        val id = if (part == 0) "i$seq" else "i$seq#$part"
        val promoted = if (random.nextInt(8) == 0) true else null
        when (random.nextInt(9)) {
            0 -> Item(id, seq, role = "user", kind = "text", text = "q$seq", supervisionUser = promoted)
            1 -> Item(id, seq, role = "assistant", kind = "text", text = "a${random.nextInt(3)}", supervisionUser = promoted)
            2 -> Item(id, seq, role = "assistant", kind = "thinking", text = "t", supervisionUser = promoted)
            3 -> Item(id, seq, role = "assistant", kind = "tool_use", toolUseId = "u$seq", supervisionUser = promoted)
            4 -> Item(id, seq, role = "user", kind = "tool_result", toolUseId = "u$seq", text = "r${random.nextInt(3)}")
            5 -> Item(id, seq, role = "user", kind = "image", toolUseId = if (random.nextBoolean()) "u$seq" else null)
            6 -> Item(id, seq, kind = "notice", text = "n")
            else -> {
                val through = seq + random.nextInt(0, 10)
                Item(id, seq, role = "assistant", kind = "fold", supervisionUser = promoted,
                    fold = Fold(items = random.nextInt(1, 5), throughSeq = through,
                        throughId = if (random.nextBoolean()) "i$through" else "i$through#${random.nextInt(1, 3)}",
                        supervisionUser = if (random.nextInt(6) == 0) true else null))
            }
        }
    }
}
