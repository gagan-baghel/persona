package persona.core.data

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class InteractionChangeLogTest {
    @Test fun journalKeepsOnlyChangesAfterTheSnapshotRevisionAndClears() {
        val log = HubInteractionCenter.InteractionChangeLog()
        log.record("a", 1, null)
        log.record("b", 2, null)
        log.record("a", 3, null)

        assertEquals(setOf("b", "a"), log.after(1).keys)
        assertEquals(setOf("a"), log.after(2).keys)
        assertEquals(2, log.size)

        log.clear()
        assertEquals(0, log.size)
        assertTrue(log.after(0).isEmpty())
    }
}
