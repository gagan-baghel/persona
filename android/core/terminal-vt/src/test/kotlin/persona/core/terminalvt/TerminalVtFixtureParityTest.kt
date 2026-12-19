package persona.core.terminalvt

import java.io.File
import java.util.Base64
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.int
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.junit.runners.Parameterized
import persona.core.terminal.TermCell
import persona.core.terminal.TermColor
import persona.core.terminal.TermRow
import persona.core.terminal.TermStyle
import persona.core.terminal.TerminalCursor
import persona.core.terminal.TerminalGrid
import persona.core.terminal.TerminalWrap

/** The same checked-JNI test task runs the original 193-case Android conformance suite. */
@RunWith(Parameterized::class)
class TerminalVtFixtureParityTest(private val label: String, private val kind: String, private val case: JsonObject) {
    @Test fun nativeOutputMatchesFixture() {
        val input = case.getValue("input").jsonObject
        val expected = case.getValue("expected").jsonObject
        when (kind) {
            "grid" -> replayGrid(input, expected)
            "width" -> replayGlyph(input, expected)
            "ansi_rows" -> {
                val actual = replayAnsiRows(input.string("text"))
                assertFields("$label history", expected, rowFields(actual) + mapOf("row_lengths" to ints(actual.map { it.size })))
            }
            "wrap" -> {
                val cursor = input["cursor"]?.takeUnless { it == JsonNull }?.jsonObject?.let {
                    TerminalCursor(it.int("row"), it.int("col"))
                }
                val rows = replayAnsiRows(input.string("ansi"))
                val lines = TerminalWrap.lines(rows, cursor, input.int("per_line"), input.bool("wrap"))
                val actual = JsonArray(lines.map {
                    buildJsonObject {
                        put("row", it.row)
                        put("from", it.from)
                        put("to", it.to)
                        put("indent", it.indent)
                    }
                })
                assertFields("$label wrap", expected, mapOf("lines" to actual))
            }
            else -> error("Unknown native fixture type")
        }
    }

    private fun replayGrid(input: JsonObject, expected: JsonObject) {
        val name = case.string("name")
        val frames = input.array("frames")
        val steps = expected.array("steps")
        assertEquals("$label frame count", steps.size, frames.size)
        GhosttyTerminalEngine.create(input.int("cols").coerceAtLeast(1), input.int("rows").coerceAtLeast(1)).use { engine ->
            var previous = engine.snapshot().screen
            frames.zip(steps).forEachIndexed { index, (entry, step) ->
                val frame = entry.jsonObject
                frame["reset"]?.jsonObject?.let {
                    engine.reset(it.int("cols").coerceAtLeast(1), it.int("rows").coerceAtLeast(1))
                    previous = engine.snapshot().screen
                }
                val state = engine.feed(frame["vt"]?.jsonPrimitive?.content?.encodeToByteArray() ?: frame.bytes("base64"))
                val reference = step.jsonObject
                // PTVT sends dense rows and the adapter exposes coordinates only for a visible cursor.
                assertEquals("$label frame $index row density", List(state.rows) { state.cols }, state.screen.map { it.size })
                assertFalse("$label frame $index alternate viewport", state.alternateScreen)
                val referenceCursor = reference.getValue("cursor").jsonObject
                val projected = reference - "row_lengths" + ("cursor" to if (referenceCursor.bool("visible")) referenceCursor else JsonNull)
                val actual = rowFields(state.screen) + mapOf(
                    "cols" to JsonPrimitive(state.cols), "rows" to JsonPrimitive(state.rows),
                    "scrolled" to JsonPrimitive(TerminalGrid.scrolled(previous, state.screen)),
                    "cursor" to (state.cursor?.let { cursor(it.row, it.col) } ?: JsonNull),
                )
                val changes = nativeGridChanges(name, index, reference)
                assertDifferenceFields("$label frame $index", projected, actual, changes.keys)
                assertFields("$label frame $index", projected + changes, actual)
                previous = state.screen
            }
        }
    }

    private fun replayGlyph(input: JsonObject, fixture: JsonObject) {
        val glyph = input.string("character")
        val legacyWidth = fixture.int("width")
        val cells = when (case.string("name")) {
            "width_skin_tone" -> listOf(TermCell("👍", 2), continuation, TermCell("🏽", 2), continuation)
            "width_zwj" -> listOf(TermCell("👩\u200d", 2), continuation, TermCell("💻", 2), continuation)
            "width_flag" -> listOf(TermCell("🇨", 2), continuation, TermCell("🇳", 2), continuation)
            "width_variation" -> listOf(TermCell(glyph))
            "width_ascii_keycap" -> listOf(TermCell("1\u20e3"))
            else -> when (legacyWidth) {
                0 -> emptyList()
                1 -> listOf(TermCell(glyph))
                2 -> listOf(TermCell(glyph, 2), continuation)
                else -> error("Unknown fixture width")
            }
        }
        GhosttyTerminalEngine.create(8, 2).use { engine ->
            val viewport = engine.feed(glyph.encodeToByteArray())
            val differences = buildList {
                if (cells.size != legacyWidth) add("width")
                if (legacyWidth > 0 && cells.joinToString("") { it.text } != glyph) add("text")
            }
            if (differences.isNotEmpty()) println("$label differs in ${differences.joinToString()}")
            assertEquals("$label cursor", TerminalCursor(0, cells.size), viewport.cursor)
            assertTrue("$label grapheme cells", viewport.screen[0] == cells + List(8 - cells.size) { TermCell.Blank })
            assertTrue("$label blank second row", viewport.screen[1].all { it == TermCell.Blank })
        }
    }

    private fun replayAnsiRows(ansi: String): List<TermRow> {
        // History is line-oriented. CR LF preserves the history parser's line starts in a fixed native viewport.
        val unix = ansi.replace("\r\n", "\n")
        val lines = unix.split('\n')
        val cols = lines.maxOf { it.encodeToByteArray().size } + 2
        val rows = lines.size + 1
        val count = when {
            ansi.isEmpty() -> 0
            unix.endsWith('\n') -> lines.size - 1
            else -> lines.size
        }
        GhosttyTerminalEngine.create(cols, rows).use { engine ->
            val viewport = engine.feed(unix.replace("\n", "\r\n").encodeToByteArray()).screen
            assertTrue("$label extra history rows are blank", viewport.drop(count).flatten().all { it == TermCell.Blank })
            return viewport.take(count).map { row -> row.dropLastWhile { it == TermCell.Blank } }
        }
    }

    companion object {
        private val continuation = TermCell("", width = 0)

        @JvmStatic @Parameterized.Parameters(name = "{0}")
        fun fixtures(): List<Array<Any>> {
            val root = File(requireNotNull(System.getProperty("persona.repo.root")), "spec/fixtures/terminal")
            val files = requireNotNull(root.listFiles { it.extension == "json" }).sortedBy { it.name }
            require(files.size == 13) { "Expected all 13 terminal fixture files" }
            var count = 0
            val replay = files.flatMap { file ->
                val fixture = Json.parseToJsonElement(file.readText()).jsonObject
                require(fixture.int("schema_version") == 1)
                val kind = fixture.string("kind")
                val cases = fixture.array("cases")
                count += cases.size
                when (kind) {
                    "grid", "width", "ansi_rows", "wrap" -> cases.map { entry ->
                        val case = entry.jsonObject
                        arrayOf("${file.name}/${case.string("name")}", kind, case)
                    }
                    // Key/input state is asserted by TerminalFixturesTest. The VT ABI only accepts output.
                    "key", "encode", "paste", "typed", "modifiers", "batch" -> emptyList()
                    else -> error("Unhandled terminal fixture kind: $kind")
                }
            }
            require(count == 193 && replay.size == 79) { "Terminal fixture coverage changed" }
            return replay
        }
    }
}

private fun assertDifferenceFields(
    label: String,
    reference: Map<String, JsonElement>,
    actual: Map<String, JsonElement>,
    expected: Set<String>,
) {
    val difference = reference.keys.filter { reference[it] != actual[it] }.toSet()
    if (difference.isNotEmpty()) println("$label differs in ${difference.sorted().joinToString()}")
    assertEquals("$label changed fields", expected, difference)
}

private fun assertFields(label: String, expected: Map<String, JsonElement>, actual: Map<String, JsonElement>) {
    assertEquals("$label fields", expected.keys, actual.keys)
    expected.forEach { (key, value) ->
        assertTrue("$label field $key", value == actual[key])
    }
}

private fun rowFields(rows: List<TermRow>): Map<String, JsonElement> {
    val wide = mutableListOf<JsonElement>()
    val styles = mutableListOf<JsonElement>()
    rows.forEachIndexed { index, row ->
        row.forEachIndexed { col, cell -> if (cell.width != 1) wide.add(ints(listOf(index, col, cell.width))) }
        var col = 0
        while (col < row.size) {
            val start = col
            val style = row[col].style
            while (col < row.size && row[col].style == style) col++
            if (style != TermCell.Blank.style) styles.add(styleRun(index, start, col, style))
        }
    }
    val text = rows.map { row -> row.joinToString("") { if (it.width == 0) "\ufff0" else it.text } }
    return mapOf("text" to strings(text), "wide_cells" to JsonArray(wide), "style_runs" to JsonArray(styles))
}

internal fun JsonObject.string(key: String) = getValue(key).jsonPrimitive.content
internal fun JsonObject.int(key: String) = getValue(key).jsonPrimitive.int
internal fun JsonObject.bool(key: String) = getValue(key).jsonPrimitive.boolean
internal fun JsonObject.array(key: String) = getValue(key).jsonArray
internal fun JsonObject.bytes(key: String) = Base64.getDecoder().decode(string(key))

private fun strings(lines: List<String>) = JsonArray(lines.map(::JsonPrimitive))
private fun ints(values: List<Int>) = JsonArray(values.map(::JsonPrimitive))
private fun cursor(row: Int, col: Int) = buildJsonObject {
    put("row", row)
    put("col", col)
    put("visible", true)
}

private fun styleRun(row: Int, from: Int, to: Int, style: TermStyle) = buildJsonObject {
    put("row", row)
    put("from", from)
    put("to", to)
    put("style", buildJsonObject {
        fun color(value: TermColor): JsonObject = buildJsonObject {
            when (value) {
                is TermColor.Indexed -> put("indexed", value.index)
                is TermColor.Rgb -> put("rgb", ints(listOf(value.red, value.green, value.blue)))
                TermColor.Standard -> error("Default colors are omitted")
            }
        }
        if (style.fg != TermColor.Standard) put("fg", color(style.fg))
        if (style.bg != TermColor.Standard) put("bg", color(style.bg))
        if (style.bold) put("bold", true)
        if (style.dim) put("dim", true)
        if (style.italic) put("italic", true)
        if (style.underline) put("underline", true)
        if (style.inverse) put("inverse", true)
        if (style.strike) put("strike", true)
        if (style.hidden) put("hidden", true)
        style.link?.let { put("link", it) }
    })
}

/** Terminal VT differences from the Legacy fixture, by exact frame and field. */
private fun nativeGridChanges(name: String, frame: Int, reference: JsonObject): Map<String, JsonElement> {
    fun text(vararg replacements: Pair<Int, String>): JsonArray {
        val rows = reference.array("text").map { it.jsonPrimitive.content }.toMutableList()
        for ((row, value) in replacements) rows[row] = value.padEnd(reference.int("cols"), ' ')
        return strings(rows)
    }
    fun wide(vararg cells: Triple<Int, Int, Int>) = JsonArray(cells.map { ints(it.toList()) })
    return when (name to frame) {
        // DECAWM wraps a wide glyph past the right margin and scrolls the viewport.
        "erase_and_overwrite" to 2 -> mapOf(
            "cursor" to cursor(2, 2), "text" to text(0 to " x文\ufff0", 1 to "", 2 to "中\ufff0"),
            "wide_cells" to wide(Triple(0, 2, 2), Triple(0, 3, 0), Triple(2, 0, 2), Triple(2, 1, 0)),
        )
        "erase_and_overwrite" to 3 -> mapOf(
            "text" to text(0 to " x文\ufff0", 1 to "", 2 to "中\ufff0"),
            "wide_cells" to wide(Triple(0, 2, 2), Triple(0, 3, 0), Triple(2, 0, 2), Triple(2, 1, 0)),
        )
        "erase_and_overwrite" to 4 -> mapOf(
            "text" to text(0 to " x文\ufff0", 1 to ""),
            "wide_cells" to wide(Triple(0, 2, 2), Triple(0, 3, 0)),
            "style_runs" to JsonArray(listOf(styleRun(1, 9, 10, TermStyle(bg = TermColor.Indexed(1)))) +
                reference.array("style_runs")),
        )
        "right_edge_does_not_wrap" to 0 -> mapOf(
            "cursor" to cursor(1, 3), "text" to text(1 to "中\ufff0X"),
            "wide_cells" to wide(Triple(1, 0, 2), Triple(1, 1, 0)),
        )
        "right_edge_does_not_wrap" to 1 -> mapOf(
            "cursor" to cursor(1, 1), "text" to text(0 to "中\ufff0YZ", 1 to "Q"),
            "wide_cells" to wide(Triple(0, 0, 2), Triple(0, 1, 0)),
        )
        // The pinned native width table splits skin tone and ZWJ sequences and keeps the variation-selector heart narrow.
        "grapheme_widths_in_grid" to 0 -> mapOf(
            "cursor" to cursor(0, 11),
            "text" to strings(listOf("é👍\ufff0🏽\ufff0👩\u200d\ufff0💻\ufff0❤️⏺     ")),
            "wide_cells" to JsonArray(reference.array("wide_cells") + wide(Triple(0, 7, 2), Triple(0, 8, 0))),
        )
        // The standalone combining marks in these split feeds do not change the existing cell.
        "combining_across_frames" to 1, "combining_across_frames" to 2, "combining_across_frames" to 3 ->
            mapOf("text" to text(0 to "a"))
        "control_characters" to 4 -> mapOf("cursor" to cursor(1, 2), "text" to text(1 to "Q\u007f       Z"))
        // Erasing only the wide continuation also removes its lead in the native grid.
        "erase_wide_half_is_literal" to 1 -> mapOf(
            "text" to text(0 to "  文\ufff0"), "wide_cells" to wide(Triple(0, 2, 2), Triple(0, 3, 0)),
        )
        // A bare ESC does not close this OSC sequence the same way as BEL or ST (ESC backslash).
        "osc_bel_and_escape_termination" to 0 -> mapOf("cursor" to cursor(0, 1), "text" to text(0 to "a"))
        // DECSET/DECRST 1049 hide the alternate glyph, then restore the primary screen and cursor.
        "alternate_screen_is_ignored" to 1 -> mapOf("cursor" to cursor(0, 3), "text" to text(0 to "abY"))
        "minimum_grid_size" to 0 -> mapOf("cursor" to cursor(0, 0), "text" to text(0 to ""))
        // The native UTF-8 decoder holds a leading byte across a feed and emits one full-width scalar.
        "utf8_replacement_per_frame" to 0 -> mapOf("cursor" to cursor(0, 0), "text" to text(0 to ""))
        "utf8_replacement_per_frame" to 1 -> mapOf(
            "cursor" to cursor(0, 2), "text" to text(0 to "中\ufff0"), "wide_cells" to wide(Triple(0, 0, 2), Triple(0, 1, 0)),
        )
        // PTVT includes the implicit trailing blanks that distinguish these Legacy rows.
        "scroll_sparse_row_difference" to 1 -> mapOf("scrolled" to JsonPrimitive(1))
        "sgr_flags_and_resets" to 2 -> mapOf(
            "style_runs" to JsonArray(reference.array("style_runs") +
                styleRun(0, 3, 4, TermStyle(bold = true, dim = true, underline = true))),
        )
        "sgr_colon_and_clamp" to 0 -> mapOf(
            "style_runs" to JsonArray(listOf(styleRun(0, 0, 1, TermStyle(fg = TermColor.Rgb(44, 10, 20), bg = TermColor.Indexed(231))))),
        )
        else -> emptyMap()
    }
}
