package persona.platform.phonetools.control

import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class SafePauseAdbTest {
    @Test
    fun invalidPortReturnsNotNeeded() = runTest {
        val restorer = TcpAdbRestorer(isListening = { error("must not probe") }, attempts = 2, pollMs = 0L)
        assertEquals(TcpAdbRestoreOutcome.NotNeeded, restorer.restore(0))
        assertEquals(TcpAdbRestoreOutcome.NotNeeded, restorer.restore(-1))
        assertEquals(TcpAdbRestoreOutcome.NotNeeded, restorer.restore(70_000))
    }

    @Test
    fun returnsRestoredWhenPortComesBackWithinAttempts() = runTest {
        var probes = 0
        val restorer = TcpAdbRestorer(
            isListening = {
                probes += 1
                probes >= 3
            },
            attempts = 5,
            pollMs = 0L,
        )
        assertEquals(TcpAdbRestoreOutcome.Restored, restorer.restore(5555))
        assertEquals(3, probes)
    }

    @Test
    fun returnsManualRequiredWhenPortNeverComesBack() = runTest {
        var probes = 0
        val restorer = TcpAdbRestorer(
            isListening = {
                probes += 1
                false
            },
            attempts = 4,
            pollMs = 0L,
        )
        assertEquals(TcpAdbRestoreOutcome.ManualRequired, restorer.restore(5555))
        assertEquals(4, probes)
    }

    @Test
    fun parseValidPortValidatesRange() {
        assertEquals(5555, TcpAdbRestorer.parseValidPort("5555"))
        assertEquals(12345, TcpAdbRestorer.parseValidPort(" 12345\n"))
        assertNull(TcpAdbRestorer.parseValidPort(""))
        assertNull(TcpAdbRestorer.parseValidPort("-1"))
        assertNull(TcpAdbRestorer.parseValidPort("0"))
        assertNull(TcpAdbRestorer.parseValidPort("65536"))
        assertNull(TcpAdbRestorer.parseValidPort("abc"))
    }
}
