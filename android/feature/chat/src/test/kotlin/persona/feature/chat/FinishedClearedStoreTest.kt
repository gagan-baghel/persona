package persona.feature.chat

import android.content.Context
import androidx.test.core.app.ApplicationProvider
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import persona.core.domain.tasks.JUST_DONE_MS

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [35])
class FinishedClearedStoreTest {
    private val context = ApplicationProvider.getApplicationContext<Context>()
    private val store = FinishedClearedStore(context)
    private val now = 2 * JUST_DONE_MS

    @Test fun removalAndUndoPersistAcrossInstances() {
        val completion = mapOf("task" to now - 1)
        store.clear(completion, now)
        val reopened = FinishedClearedStore(context)
        assertEquals(completion, reopened.read())
        reopened.undo(completion)
        assertTrue(FinishedClearedStore(context).read().isEmpty())
    }

    @Test fun nextWritePrunesAtExactlyTwentyFourHoursFromCompletion() {
        val cutoff = now - JUST_DONE_MS
        store.clear(mapOf("old" to cutoff - 1, "boundary" to cutoff, "recent" to cutoff + 1), now - 100)
        store.clear(mapOf("new" to now), now)
        assertEquals(mapOf("recent" to cutoff + 1, "new" to now), store.read())
    }

    @Test fun batchUndoKeepsLaterCompletionsAndUnrelatedRemovals() {
        val batch = mapOf("again" to now - 10, "other" to now - 20)
        store.clear(batch, now)
        val later = mapOf("again" to now, "unrelated" to now - 5)
        FinishedClearedStore(context).clear(later, now)
        store.undo(batch)
        assertEquals(later, store.read())
    }
}
