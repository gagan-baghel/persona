package persona.core.terminalvt

import java.nio.ByteBuffer
import java.nio.ByteOrder
import org.junit.Assert.assertEquals
import org.junit.Assert.assertThrows
import org.junit.Test
import persona.core.terminal.TermCell
import persona.core.terminal.TermStyle
import persona.core.terminal.TerminalCursor

class PtvtDecoderTest {
    @Test fun decodesLittleEndianOffsetsAndUtf8WithoutNativeLibrary() {
        val snapshot = PtvtDecoder.decode(oneCell().array())
        assertEquals(PtvtDamage.FULL, snapshot.damage)
        assertEquals(TerminalCursor(0, 0), snapshot.cursor)
        assertEquals(GhosttyTerminalCursorStyle.UNDERLINE, snapshot.cursorStyle)
        assertEquals(TermCell("e\u0301", style = TermStyle(link = "tag")), snapshot.dirtyRows.single().cells.single())
    }

    @Test fun rejectsTruncatedRecordsUnsignedLengthsAndOutOfRangeOffsets() {
        val bytes = oneCell().array()
        for (length in listOf(0, 39, 40, 51, 79, 87, bytes.size - 1)) {
            assertThrows(IllegalArgumentException::class.java) { PtvtDecoder.decode(bytes.copyOf(length)) }
        }
        for ((offset, value) in listOf(
            20 to -1, // Row count as unsigned.
            24 to -1, // Cell count as unsigned.
            32 to -1, // Pool length as unsigned.
            40 to 1, // Row index.
            44 to 1, // First cell index.
            68 to 2, // Hyperlink ID.
            72 to -1, // Grapheme offset.
            76 to -1, // Grapheme length.
            80 to -1, // Hyperlink offset.
            84 to -1, // Hyperlink length.
        )) {
            assertThrows(IllegalArgumentException::class.java) {
                PtvtDecoder.decode(oneCell().putInt(offset, value).array())
            }
        }
    }

    @Test fun rejectsMalformedUtf8InGraphemesAndHyperlinks() {
        for (offset in listOf(88, 91)) {
            assertThrows(IllegalArgumentException::class.java) {
                PtvtDecoder.decode(oneCell().put(offset, 0xff.toByte()).array())
            }
        }
    }

    private fun oneCell(): ByteBuffer {
        val pool = "e\u0301tag".encodeToByteArray()
        return ByteBuffer.allocate(88 + pool.size).order(ByteOrder.LITTLE_ENDIAN)
            .put("PTVT".encodeToByteArray()).putShort(1).put(2).put(0) // Version, damage, screen.
            .putShort(1).putShort(1).putShort(0).putShort(0).put(1).put(2).putShort(0) // Size and cursor.
            .putInt(1).putInt(1).putInt(1).putInt(pool.size).putInt(0) // Section counts and reserved bytes.
            .putInt(0).putInt(0).putInt(1) // Row index, first cell, cell count.
            .putShort(0).put(1).put(0).put(0).put(0).putShort(0) // Column, width, color tags, reserved, style.
            .putInt(0).putInt(0).putInt(1).putInt(0).putInt(3) // Colors, link ID, grapheme range.
            .putInt(3).putInt(3).put(pool) // Link range and byte pool.
    }
}
