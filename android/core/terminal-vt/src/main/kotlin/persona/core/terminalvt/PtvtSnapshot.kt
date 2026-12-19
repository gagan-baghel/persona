package persona.core.terminalvt

import java.nio.ByteBuffer
import java.nio.ByteOrder
import java.nio.charset.CharacterCodingException
import java.util.Collections
import persona.core.terminal.TermCell
import persona.core.terminal.TermColor
import persona.core.terminal.TermRow
import persona.core.terminal.TermStyle
import persona.core.terminal.TerminalCursor

enum class GhosttyTerminalCursorStyle { BAR, BLOCK, UNDERLINE, HOLLOW_BLOCK }

internal enum class PtvtDamage { NONE, PARTIAL, FULL }
internal data class PtvtRow(val index: Int, val cells: TermRow)

internal class PtvtSnapshot(
    val cols: Int,
    val rows: Int,
    val damage: PtvtDamage,
    val alternateScreen: Boolean,
    val cursor: TerminalCursor?,
    val cursorStyle: GhosttyTerminalCursorStyle,
    val dirtyRows: List<PtvtRow>,
)

/** Decodes the packed little-endian PTVT v1 format in native/terminal-vt/README.md. */
internal object PtvtDecoder {
    private const val HEADER_BYTES = 40
    private const val ROW_BYTES = 12
    private const val CELL_BYTES = 28
    private const val LINK_BYTES = 8
    private const val MAGIC = 0x54565450
    private val defaultStyle = TermCell.Blank.style

    fun decode(bytes: ByteArray): PtvtSnapshot {
        val data = ByteBuffer.wrap(bytes).order(ByteOrder.LITTLE_ENDIAN)
        require(bytes.size >= HEADER_BYTES) { "Truncated PTVT header" }
        require(data.getInt(0) == MAGIC && data.u16(4) == 1) { "Unsupported PTVT format" }
        val damage = PtvtDamage.entries.getOrNull(data.u8(6)) ?: badRecord("damage")
        val alternateScreen = data.flag(7)
        val cols = data.u16(8)
        val rows = data.u16(10)
        val cursorCol = data.u16(12)
        val cursorRow = data.u16(14)
        require(cursorCol < cols && cursorRow < rows) { "Invalid PTVT dimensions or cursor" }
        val cursor = if (data.flag(16)) TerminalCursor(cursorRow, cursorCol) else null
        val cursorStyle = GhosttyTerminalCursorStyle.entries.getOrNull(data.u8(17)) ?: badRecord("cursor style")
        require(data.u16(18) == 0 && data.getInt(36) == 0) { "Invalid PTVT reserved header fields" }

        val rowCount = data.u32(20)
        val cellCount = data.u32(24)
        val linkCount = data.u32(28)
        val poolLength = data.u32(32)
        require(rowCount <= rows && cellCount == rowCount * cols && linkCount <= cellCount) {
            "Invalid PTVT record counts"
        }
        require(damage != PtvtDamage.NONE || rowCount == 0L) { "PTVT clean snapshot contains rows" }
        require(damage != PtvtDamage.FULL || rowCount == rows.toLong()) { "PTVT full snapshot is missing rows" }

        // Calculate offsets as Long before making any allocations or accessing any section.
        val cellStart = HEADER_BYTES + rowCount * ROW_BYTES
        val linkStart = cellStart + cellCount * CELL_BYTES
        val poolStart = linkStart + linkCount * LINK_BYTES
        require(poolStart + poolLength == bytes.size.toLong()) { "Invalid PTVT section lengths" }
        val pool = Utf8Pool(bytes, poolStart.toInt(), poolLength)
        val links = List(linkCount.toInt()) { index ->
            val position = linkStart.toInt() + index * LINK_BYTES
            val length = data.u32(position + 4)
            require(length > 0) { "Empty PTVT hyperlink" }
            pool.read(data.u32(position), length)
        }
        var previousRow = -1
        val dirtyRows = List(rowCount.toInt()) { index ->
            val position = HEADER_BYTES + index * ROW_BYTES
            val row = data.u32(position)
            val firstCell = data.u32(position + 4)
            require(row > previousRow && row < rows && firstCell == index.toLong() * cols &&
                data.u32(position + 8) == cols.toLong()) { "Invalid PTVT row record" }
            previousRow = row.toInt()
            val cells = List(cols) { col ->
                readCell(data, cellStart.toInt() + (firstCell.toInt() + col) * CELL_BYTES, col, pool, links)
            }
            PtvtRow(previousRow, Collections.unmodifiableList(cells))
        }
        return PtvtSnapshot(cols, rows, damage, alternateScreen, cursor, cursorStyle, dirtyRows)
    }

    private fun readCell(data: ByteBuffer, position: Int, col: Int, pool: Utf8Pool, links: List<String>): TermCell {
        val width = data.u8(position + 2)
        require(data.u16(position) == col && width <= 2 && data.u8(position + 5) == 0) { "Invalid PTVT cell record" }
        val fg = color(data.u8(position + 3), data.getInt(position + 8))
        val bg = color(data.u8(position + 4), data.getInt(position + 12))
        val flags = data.u16(position + 6)
        require(flags < 0x600) { "Invalid PTVT style flags" }
        val linkId = data.u32(position + 16)
        require(linkId <= links.size) { "Invalid PTVT hyperlink ID" }
        val link = if (linkId == 0L) null else links[linkId.toInt() - 1]
        val textLength = data.u32(position + 24)
        require(width != 0 || textLength == 0L) { "Invalid PTVT continuation cell" }
        val grapheme = pool.read(data.u32(position + 20), textLength)
        val text = if (grapheme.isEmpty() && width != 0) " " else grapheme
        val style = if (fg == TermColor.Standard && bg == TermColor.Standard && flags == 0 && link == null) {
            defaultStyle
        } else {
            // TermStyle represents underline as a boolean and has no blink or overline fields.
            TermStyle(
                fg = fg,
                bg = bg,
                bold = flags and 0x01 != 0,
                italic = flags and 0x02 != 0,
                dim = flags and 0x04 != 0,
                inverse = flags and 0x10 != 0,
                hidden = flags and 0x20 != 0,
                strike = flags and 0x40 != 0,
                underline = flags and 0x700 != 0,
                link = link,
            )
        }
        return if (text == " " && width == 1 && style === defaultStyle) TermCell.Blank else TermCell(text, width, style)
    }

    private fun color(tag: Int, value: Int): TermColor = when {
        tag == 0 && value == 0 -> TermColor.Standard
        tag == 1 && value in 0..0xff -> TermColor.Indexed(value)
        tag == 2 && value in 0..0xffffff -> TermColor.Rgb(value shr 16, (value shr 8) and 255, value and 255)
        else -> badRecord("color")
    }

    private fun ByteBuffer.u8(offset: Int) = get(offset).toInt() and 0xff
    private fun ByteBuffer.u16(offset: Int) = getShort(offset).toInt() and 0xffff
    private fun ByteBuffer.u32(offset: Int) = getInt(offset).toLong() and 0xffffffffL
    private fun ByteBuffer.flag(offset: Int) = when (u8(offset)) {
        0 -> false
        1 -> true
        else -> badRecord("flag")
    }
    private fun badRecord(field: String): Nothing = throw IllegalArgumentException("Invalid PTVT $field")

    private class Utf8Pool(bytes: ByteArray, private val start: Int, private val size: Long) {
        private val buffer = ByteBuffer.wrap(bytes)
        private val decoder = Charsets.UTF_8.newDecoder()

        fun read(offset: Long, length: Long): String {
            require(offset <= size && length <= size - offset) { "PTVT UTF-8 range is out of bounds" }
            if (length == 0L) return ""
            val begin = start + offset.toInt()
            if (length == 1L) {
                val ascii = buffer.get(begin).toInt()
                require(ascii >= 0) { "Invalid PTVT UTF-8" }
                return ascii.toChar().toString()
            }
            buffer.clear()
            buffer.limit(begin + length.toInt())
            buffer.position(begin)
            return try {
                decoder.decode(buffer).toString()
            } catch (_: CharacterCodingException) {
                throw IllegalArgumentException("Invalid PTVT UTF-8")
            } finally {
                buffer.clear()
            }
        }
    }
}
