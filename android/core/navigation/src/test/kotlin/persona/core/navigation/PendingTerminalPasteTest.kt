package persona.core.navigation

import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test

class PendingTerminalPasteTest {
    private val scheduled = mutableListOf<Pair<Long, () -> Unit>>()
    private val canceled = mutableListOf<Int>()
    private var now = 1_000L

    @Before
    fun setUp() {
        scheduled.clear()
        canceled.clear()
        now = 1_000L
        PendingTerminalPaste.setTestHooks(
            scheduler = { delayMs, action ->
                val index = scheduled.size
                scheduled += delayMs to action
                { canceled += index }
            },
            clockMs = { now },
        )
    }

    @After
    fun tearDown() {
        PendingTerminalPaste.resetTestHooks()
    }

    @Test
    fun pendingForMatchesExactMachineAndTerminalAndTakesOnce() {
        val paste = PendingPaste(
            machineId = "mac",
            terminalId = "pane:w9:p1",
            text = "git status",
            lines = 1,
            computerName = "Mac",
            fresh = true,
            expiresAtMs = now + PendingPaste.PASTE_WAIT_MS,
        )
        PendingTerminalPaste.set(paste)

        assertNull(PendingTerminalPaste.pendingFor("mac", "pane:w9:p2"))
        assertNull(PendingTerminalPaste.pendingFor("linux", "pane:w9:p1"))
        assertNull(PendingTerminalPaste.pendingFor(null, "pane:w9:p1"))
        assertEquals(paste, PendingTerminalPaste.pendingFor("mac", "pane:w9:p1"))

        assertTrue(PendingTerminalPaste.take(paste))
        assertFalse(PendingTerminalPaste.take(paste))
        assertNull(PendingTerminalPaste.pendingFor("mac", "pane:w9:p1"))
    }

    @Test
    fun newerPasteReplacesOlderAndCancelsPreviousTimeout() {
        val expired = mutableListOf<String>()
        val first = PendingPaste(
            machineId = "mac",
            terminalId = "pane:w9:p1",
            text = "first",
            lines = 1,
            computerName = "Mac",
            fresh = false,
            expiresAtMs = now + PendingPaste.PASTE_WAIT_MS,
        )
        val second = PendingPaste(
            machineId = "mac",
            terminalId = "pane:w9:p2",
            text = "second",
            lines = 1,
            computerName = "Mac",
            fresh = true,
            expiresAtMs = now + PendingPaste.PASTE_WAIT_MS,
        )

        PendingTerminalPaste.set(first) { expired += it.text }
        PendingTerminalPaste.set(second) { expired += it.text }

        assertEquals(listOf(0), canceled)
        assertFalse(PendingTerminalPaste.take(first))
        assertEquals(second, PendingTerminalPaste.pendingFor("mac", "pane:w9:p2"))

        // Firing the first timer does nothing because it no longer matches the active paste.
        scheduled[0].second.invoke()
        assertTrue(expired.isEmpty())

        // Firing the second timer expires it and invokes the fallback once.
        scheduled[1].second.invoke()
        assertEquals(listOf("second"), expired)
        assertNull(PendingTerminalPaste.current.value)
    }

    @Test
    fun takingCancelsTimeoutAndPreventsFallback() {
        var expiredCount = 0
        val paste = PendingPaste(
            machineId = "mac",
            terminalId = "pane:w9:p1",
            text = "ls",
            lines = 1,
            computerName = "Mac",
            fresh = true,
            expiresAtMs = now + PendingPaste.PASTE_WAIT_MS,
        )
        PendingTerminalPaste.set(paste) { expiredCount++ }
        assertNotNull(PendingTerminalPaste.current.value)
        assertEquals(PendingPaste.PASTE_WAIT_MS, scheduled.single().first)

        assertTrue(PendingTerminalPaste.take(paste))
        assertEquals(listOf(0), canceled)
        scheduled.single().second.invoke()
        assertEquals(0, expiredCount)
    }
}
