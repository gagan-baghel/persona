package persona.core.terminalvt

import java.io.File
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Assume.assumeTrue
import org.junit.Test
import persona.core.terminal.TermCell
import persona.core.terminal.TermRow
import persona.core.terminal.TerminalGrid

class TerminalVtHerdrReplayTest {
    /** Optional isolated herdr capture with final display lines acquired independently through pane read. */
    @Test fun capturedRedrawsMatchPaneRead() {
        val path = System.getenv("PERSONA_TERMINAL_VT_HERDR_CAPTURE")
        assumeTrue("Set PERSONA_TERMINAL_VT_HERDR_CAPTURE for the isolated recording", !path.isNullOrBlank())
        val capture = Json.parseToJsonElement(File(requireNotNull(path)).readText()).jsonObject
        assertEquals(1, capture.int("version"))
        val streams = capture.array("streams")
        assertTrue("Capture must contain at least one stream", streams.isNotEmpty())
        for (entry in streams) replay(entry.jsonObject)
    }

    private fun replay(stream: JsonObject) {
        val name = stream.string("name")
        val frames = stream.array("frames").map { it.jsonObject }
        val first = frames.first()
        assertTrue("$name begins with a full frame", first.bool("full"))
        val checkpointEntries = stream["checkpoints"]?.jsonArray.orEmpty().map { it.jsonObject }
        val checkpoints = checkpointEntries.associate { it.int("seq") to expectedLines(it) }.toMutableMap()
        assertEquals("$name checkpoint sequence numbers are unique", checkpointEntries.size, checkpoints.size)
        val legacy = TerminalGrid(first.int("width"), first.int("height"))
        GhosttyTerminalEngine.create(legacy.cols, legacy.rows).use { native ->
            var seq = first.int("seq")
            var state = native.snapshot()
            for (frame in frames) {
                assertEquals("$name frame sequence", seq++, frame.int("seq"))
                assertEquals("$name frame type", "terminal.frame", frame.string("type"))
                assertEquals("$name frame encoding", "ansi", frame.string("encoding"))
                val cols = frame.int("width")
                val rows = frame.int("height")
                if (frame.bool("full")) {
                    native.reset(cols, rows)
                    legacy.reset(cols, rows)
                } else {
                    assertEquals("$name diff columns", state.cols, cols)
                    assertEquals("$name diff rows", state.rows, rows)
                }
                val bytes = frame.bytes("bytes")
                state = native.feed(bytes)
                legacy.feed(bytes)
                assertEquals("$name frame columns", cols, state.cols)
                assertEquals("$name frame rows", rows, state.rows)
                checkpoints.remove(frame.int("seq"))?.let { expected ->
                    assertMatches("$name sequence ${frame.int("seq")}", expected, state.screen, legacy.lines)
                }
            }
            assertTrue("$name all checkpoints replayed", checkpoints.isEmpty())
            assertMatches(name, expectedLines(stream), state.screen, legacy.lines)
            println("$name matched pane read at ${checkpointEntries.size} checkpoints and after ${frames.size} frames")
        }
    }

    private fun expectedLines(entry: JsonObject) =
        entry.array("expectedLines").map { it.jsonPrimitive.content }.dropLastWhile(String::isEmpty)

    private fun assertMatches(label: String, expected: List<String>, native: List<TermRow>, legacy: List<TermRow>) {
        val reference = projectedRows(expected.map { TerminalGrid.rows(it).singleOrNull().orEmpty() })
        assertTrue("$label native viewport matches pane read", reference == projectedRows(native))
        assertTrue("$label Legacy viewport matches pane read", reference == projectedRows(legacy))
    }

    // pane read carries SGR styles but omits OSC 8 links and the viewport's trailing padding.
    private fun projectedRows(rows: List<TermRow>): List<TermRow> = rows.map { row ->
        row.map { cell -> if (cell.style.link == null) cell else cell.copy(style = cell.style.copy(link = null)) }
            .dropLastWhile { it == TermCell.Blank }
    }.dropLastWhile(List<TermCell>::isEmpty)
}
