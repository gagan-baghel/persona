package persona.core.terminalvt.android

import org.junit.Assert.assertEquals
import org.junit.Assert.assertThrows
import org.junit.Test
import persona.core.terminal.TerminalGrid

class AndroidTerminalVtTest {
    @Test fun invalidDimensionsAreRejectedBeforeLoadingThePackagedLibrary() {
        // The Android ELF is unavailable on this JVM. An eager load would throw UnsatisfiedLinkError.
        assertThrows(IllegalArgumentException::class.java) { AndroidTerminalVt.create(cols = 0, rows = 24) }
    }

    @Test fun createsAndClosesTheGridAdapterThroughTheAndroidEntryPoint() {
        val engine = AndroidTerminalVt.create(cols = 12, rows = 4, maxScrollback = 0)
        engine.asGridEngine().use { grid ->
            grid.feed("android".encodeToByteArray())
            assertEquals("android", TerminalGrid.plain(grid.lines.first()))
        }
        assertThrows(IllegalStateException::class.java) { engine.snapshot() }
    }
}
