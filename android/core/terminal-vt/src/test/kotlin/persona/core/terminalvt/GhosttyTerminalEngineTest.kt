package persona.core.terminalvt

import java.lang.management.ManagementFactory
import java.util.Base64
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.int
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertSame
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.terminal.TermCell
import persona.core.terminal.TermColor
import persona.core.terminal.TermStyle
import persona.core.terminal.TerminalCursor

class GhosttyTerminalEngineTest {
    @Test fun gridAdapterPublishesImmutableRowsThatSurviveFeedAndReset() {
        GhosttyTerminalEngine.create(8, 4, 0).asGridEngine().use { grid ->
            grid.feed("A".encodeToByteArray())
            val before = grid.lines
            assertThrows(UnsupportedOperationException::class.java) { (before as MutableList<*>).clear() }
            assertThrows(UnsupportedOperationException::class.java) { (before[0] as MutableList<*>).clear() }

            grid.feed("\u001b[2;1HB".encodeToByteArray())
            assertEquals(before[0], grid.lines[0])
            assertEquals(TermCell.Blank, before[1][0])
            assertEquals("B", grid.lines[1][0].text)

            grid.reset(12, 5)
            grid.feed("C".encodeToByteArray())
            assertEquals("A", before[0][0].text)
            assertEquals("C", grid.lines[0][0].text)
        }
    }

    @Test fun lifecycleOwnsHandleAndPreservesStateOnResize() {
        val engine = GhosttyTerminalEngine.create(8, 4)
        engine.use {
            val initial = it.snapshot()
            assertEquals(TermCell.Blank, initial.screen[0][0])
            assertEquals(TerminalCursor(0, 0), initial.cursor)
            val fed = it.feed("xABx".encodeToByteArray(), offset = 1, length = 2)
            assertEquals(listOf("A", "B"), fed.screen[0].take(2).map(TermCell::text))
            assertEquals(TerminalCursor(0, 2), fed.cursor)
            it.resize(12, 5)
            val resized = it.snapshot()
            assertEquals(12, resized.cols)
            assertEquals(5, resized.rows)
            assertEquals("A", resized.screen[0][0].text)
            it.feed(byteArrayOf(0xe4.toByte()))
            it.reset(10, 4)
            val reset = it.feed("N".encodeToByteArray())
            assertEquals(10, reset.cols)
            assertEquals(4, reset.rows)
            assertEquals("N", reset.screen[0][0].text)
            assertEquals(TermCell.Blank, reset.screen[0][1])
            assertEquals(TermCell.Blank, initial.screen[0][0])
        }
        engine.close()
        assertThrows(IllegalStateException::class.java) { engine.snapshot() }
        assertThrows(IllegalStateException::class.java) { engine.feed(byteArrayOf()) }
        assertThrows(IllegalStateException::class.java) { engine.resize(2, 2) }
        assertThrows(IllegalStateException::class.java) { engine.reset(2, 2) }
    }

    @Test fun nativeContractRejectsInvalidDimensionsSlicesAndHandles() {
        assertTrue(ManagementFactory.getRuntimeMXBean().inputArguments.contains("-Xcheck:jni"))
        NativeTerminalVt.load()
        assertEquals(1, NativeTerminalVt.nativeAbiVersion())
        assertThrows(IllegalArgumentException::class.java) { NativeTerminalVt.nativeCreate(0, 4, 0) }
        assertThrows(IllegalArgumentException::class.java) { NativeTerminalVt.nativeCreate(4, 65536, 0) }
        assertThrows(IllegalArgumentException::class.java) { NativeTerminalVt.nativeCreate(4, 4, -1) }
        val handle = NativeTerminalVt.nativeCreate(4, 4, 0)
        try {
            val bytes = byteArrayOf(1, 2)
            assertThrows(IllegalArgumentException::class.java) { NativeTerminalVt.nativeResize(handle, -1, 4) }
            assertThrows(IndexOutOfBoundsException::class.java) { NativeTerminalVt.nativeFeed(handle, bytes, -1, 0) }
            assertThrows(IndexOutOfBoundsException::class.java) { NativeTerminalVt.nativeFeed(handle, bytes, 0, -1) }
            assertThrows(IndexOutOfBoundsException::class.java) {
                NativeTerminalVt.nativeFeedAndSnapshot(handle, bytes, 1, Int.MAX_VALUE, true)
            }
            assertThrows(IndexOutOfBoundsException::class.java) {
                NativeTerminalVt.nativeFeedAndSnapshot(handle, bytes, 3, 0, true)
            }
            assertThrows(NullPointerException::class.java) { NativeTerminalVt.nativeFeed(handle, null, 0, 0) }
            assertThrows(NullPointerException::class.java) {
                NativeTerminalVt.nativeFeedAndSnapshot(handle, null, 0, 0, true)
            }
            NativeTerminalVt.nativeFeed(handle, bytes, bytes.size, 0)
            val snapshot = PtvtDecoder.decode(NativeTerminalVt.nativeSnapshot(handle, true))
            assertEquals(TermCell.Blank, snapshot.dirtyRows[0].cells[0])
        } finally {
            NativeTerminalVt.nativeDestroy(handle)
        }
        val next = NativeTerminalVt.nativeCreate(4, 4, 0)
        try {
            assertNotEquals(handle, next)
            assertThrows(IllegalStateException::class.java) { NativeTerminalVt.nativeDestroy(handle) }
            assertThrows(IllegalStateException::class.java) { NativeTerminalVt.nativeReset(handle) }
            assertThrows(IllegalStateException::class.java) { NativeTerminalVt.nativeSnapshot(0, true) }
        } finally {
            NativeTerminalVt.nativeDestroy(next)
        }
    }

    @Test fun dirtyRowsIncludeRowsBeyondTheFirst64AndRespectAcknowledgement() {
        NativeTerminalVt.load()
        val handle = NativeTerminalVt.nativeCreate(120, 80, 0)
        try {
            val full = PtvtDecoder.decode(NativeTerminalVt.nativeSnapshot(handle, true))
            assertEquals(PtvtDamage.FULL, full.damage)
            assertEquals((0 until 80).toList(), full.dirtyRows.map(PtvtRow::index))

            val bytes = "A\u001b[66;1HB\u001b[80;1HC".encodeToByteArray()
            val pending = NativeTerminalVt.nativeFeedAndSnapshot(handle, bytes, 0, bytes.size, false)
            val partial = PtvtDecoder.decode(pending)
            assertEquals(PtvtDamage.PARTIAL, partial.damage)
            assertEquals(listOf(0, 65, 79), partial.dirtyRows.map(PtvtRow::index))
            assertEquals(listOf(120, 120, 120), partial.dirtyRows.map { it.cells.size })
            assertEquals(listOf("A", "B", "C"), partial.dirtyRows.map { it.cells[0].text })
            assertArrayEquals(pending, NativeTerminalVt.nativeSnapshot(handle, true))
            val clean = PtvtDecoder.decode(NativeTerminalVt.nativeSnapshot(handle, true))
            assertEquals(PtvtDamage.NONE, clean.damage)
            assertTrue(clean.dirtyRows.isEmpty())
            assertEquals(TerminalCursor(79, 1), clean.cursor)
        } finally {
            NativeTerminalVt.nativeDestroy(handle)
        }

        GhosttyTerminalEngine.create(120, 80).use { engine ->
            val before = engine.feed("Q".encodeToByteArray())
            val after = engine.feed("\u001b[80;1HZ".encodeToByteArray())
            assertSame(before.screen[65], after.screen[65])
            assertEquals("Q", after.screen[0][0].text)
            assertEquals("Z", after.screen[79][0].text)
            assertEquals(TermCell.Blank, before.screen[79][0])
            assertSame(after.screen, engine.snapshot().screen)
        }
    }

    @Test fun splitUtf8WideCellsCombiningMarksAndOsc8MapToTerminalCells() {
        GhosttyTerminalEngine.create(20, 4).use { engine ->
            val cjk = "\u4e2d".encodeToByteArray()
            assertEquals(TermCell.Blank, engine.feed(cjk, 0, 1).screen[0][0])
            val combining = "e\u0301".encodeToByteArray()
            engine.feed(cjk, 1, 2)
            engine.feed(combining, 0, 2)
            engine.feed(combining, 2, 1)
            val link = "https://example.com/vt"
            val osc8 = "\u001b]8;;$link\u001b\\"
            val closeLink = "\u001b]8;;\u001b\\"
            val styled = "\u001b[1;3;4;38;5;208;48;2;32;64;96m" + osc8 + "XY" + closeLink +
                osc8 + "Z" + closeLink + "\u001b[0m!"
            val row = engine.feed(styled.encodeToByteArray()).screen[0]
            assertEquals(TermCell("\u4e2d", width = 2), row[0])
            assertEquals(TermCell("", width = 0), row[1])
            assertEquals(TermCell("e\u0301"), row[2])
            val expectedStyle = TermStyle(
                fg = TermColor.Indexed(208), bg = TermColor.Rgb(32, 64, 96),
                bold = true, italic = true, underline = true, link = link,
            )
            assertEquals(listOf("X", "Y", "Z"), row.subList(3, 6).map(TermCell::text))
            assertEquals(List(3) { expectedStyle }, row.subList(3, 6).map(TermCell::style))
            assertSame(row[3].style.link, row[5].style.link)
            assertEquals(TermCell("!"), row[6])
        }
    }

    @Test fun altScreenRestoresPrimaryCellsAndExposesCursorMetadata() {
        GhosttyTerminalEngine.create(20, 4).use { engine ->
            engine.feed("primary".encodeToByteArray())
            val alt = engine.feed("\u001b[?1049h\u001b[HV\u001b[5 q\u001b[?25l".encodeToByteArray())
            assertTrue(alt.alternateScreen)
            assertNull(alt.cursor)
            assertEquals(GhosttyTerminalCursorStyle.BAR, alt.cursorStyle)
            assertEquals("V", alt.screen[0][0].text)
            val primary = engine.feed("\u001b[?1049l\u001b[?25h".encodeToByteArray())
            assertFalse(primary.alternateScreen)
            assertEquals(TerminalCursor(0, 7), primary.cursor)
            assertEquals("primary", primary.screen[0].take(7).joinToString("") { it.text })
        }
    }

    @Test fun recordedThreeFrameReplayMatchesEveryRowAndCursor() {
        val fixture = checkNotNull(javaClass.getResourceAsStream("/terminal/recorded.json")).bufferedReader().use {
            Json.parseToJsonElement(it.readText()).jsonObject
        }
        assertEquals(1, fixture.int("schema_version"))
        assertEquals("grid", fixture.getValue("kind").jsonPrimitive.content)
        val case = fixture.getValue("cases").jsonArray.single().jsonObject
        val input = case.getValue("input").jsonObject
        val frames = input.getValue("frames").jsonArray
        val steps = case.getValue("expected").jsonObject.getValue("steps").jsonArray
        assertEquals(3, frames.size)
        assertEquals(frames.size, steps.size)
        GhosttyTerminalEngine.create(input.int("cols"), input.int("rows")).use { engine ->
            frames.zip(steps).forEachIndexed { index, (frameJson, stepJson) ->
                val frame = frameJson.jsonObject
                frame["reset"]?.jsonObject?.let { engine.reset(it.int("cols"), it.int("rows")) }
                val actual = engine.feed(Base64.getDecoder().decode(frame.getValue("base64").jsonPrimitive.content))
                val expected = stepJson.jsonObject
                assertEquals(expected.int("cols"), actual.cols)
                assertEquals(expected.int("rows"), actual.rows)
                val cursor = expected.getValue("cursor").jsonObject
                val expectedCursor = if (cursor.getValue("visible").jsonPrimitive.boolean) {
                    TerminalCursor(cursor.int("row"), cursor.int("col"))
                } else null
                assertEquals(expectedCursor, actual.cursor)
                val expectedRows = expected.getValue("text").jsonArray
                assertEquals(actual.rows, expectedRows.size)
                actual.screen.forEachIndexed { rowIndex, row ->
                    val text = row.joinToString("") { if (it.width == 0) "\ufff0" else it.text }
                    assertEquals("Frame $index, row $rowIndex", expectedRows[rowIndex].jsonPrimitive.content, text)
                }
            }
        }
    }

    private fun JsonObject.int(key: String) = getValue(key).jsonPrimitive.int
}
