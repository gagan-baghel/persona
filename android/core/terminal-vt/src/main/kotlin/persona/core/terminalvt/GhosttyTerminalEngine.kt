package persona.core.terminalvt

import java.util.Collections
import persona.core.terminal.ScrollbackGrid
import persona.core.terminal.TermRow
import persona.core.terminal.TerminalCursor
import persona.core.terminal.TerminalGridEngine

/** The current viewport, made from whole rows of the latest PTVT snapshots. */
class GhosttyTerminalFrame(
    val cols: Int,
    val rows: Int,
    val screen: List<TermRow>,
    val cursor: TerminalCursor?,
    val cursorStyle: GhosttyTerminalCursorStyle,
    val alternateScreen: Boolean,
)

/** Owns one native VT parser. Callers feed bytes in stream order and close the engine at the end of the stream. */
class GhosttyTerminalEngine private constructor(
    private var handle: Long,
    private var cols: Int,
    private var rows: Int,
) : AutoCloseable {
    private var frame: GhosttyTerminalFrame? = null

    /** The frame pipeline owns this adapter and closes it when it stops using this parser. */
    fun asGridEngine(): TerminalGridEngine = object : TerminalGridEngine {
        override val cols: Int get() = this@GhosttyTerminalEngine.cols
        override val rows: Int get() = this@GhosttyTerminalEngine.rows
        override val lines: List<TermRow> get() = frame?.screen ?: Collections.nCopies(rows, emptyList())
        override val cursor: TerminalCursor? get() = frame.let { if (it == null) TerminalCursor(0, 0) else it.cursor }
        override val alternateScreen: Boolean get() = frame?.alternateScreen == true

        override fun feed(bytes: ByteArray) { this@GhosttyTerminalEngine.feed(bytes) }
        override fun reset(cols: Int, rows: Int) = this@GhosttyTerminalEngine.reset(cols, rows)
        override fun close() = this@GhosttyTerminalEngine.close()
    }

    /** Feed the input slice and acknowledge its damage in a single JNI call. */
    @Synchronized
    fun feed(bytes: ByteArray, offset: Int = 0, length: Int = bytes.size - offset): GhosttyTerminalFrame =
        update(NativeTerminalVt.nativeFeedAndSnapshot(liveHandle(), bytes, offset, length, true))

    /** Read the viewport without replaying bytes. */
    @Synchronized
    fun snapshot(): GhosttyTerminalFrame = update(NativeTerminalVt.nativeSnapshot(liveHandle(), true))

    @Synchronized
    fun resize(cols: Int, rows: Int) {
        val current = liveHandle()
        if (cols == this.cols && rows == this.rows) return
        NativeTerminalVt.nativeResize(current, cols, rows)
        this.cols = cols
        this.rows = rows
        frame = null
    }

    @Synchronized
    fun reset(cols: Int, rows: Int) {
        resize(cols, rows)
        NativeTerminalVt.nativeReset(liveHandle())
        frame = null
    }

    @Synchronized
    override fun close() {
        val current = handle
        handle = 0L
        frame = null
        if (current != 0L) NativeTerminalVt.nativeDestroy(current)
    }

    private fun liveHandle(): Long = handle.also { check(it != 0L) { "The terminal VT engine is closed" } }

    private fun update(bytes: ByteArray): GhosttyTerminalFrame {
        val snapshot = PtvtDecoder.decode(bytes)
        check(snapshot.cols == cols && snapshot.rows == rows) { "Unexpected terminal VT viewport size" }
        val updatedScreen = if (snapshot.damage == PtvtDamage.FULL) {
            Collections.unmodifiableList(snapshot.dirtyRows.map(PtvtRow::cells))
        } else {
            val previous = checkNotNull(frame) { "Missing full terminal VT snapshot" }.screen
            if (snapshot.dirtyRows.isEmpty()) previous else Collections.unmodifiableList(previous.toMutableList().apply {
                snapshot.dirtyRows.forEach { row -> this[row.index] = row.cells }
            })
        }
        return GhosttyTerminalFrame(cols, rows, updatedScreen, snapshot.cursor, snapshot.cursorStyle, snapshot.alternateScreen)
            .also { frame = it }
    }

    companion object {
        /** Explicit entry point for loading the library. Referencing the engine class has no native side effects. */
        fun create(cols: Int, rows: Int, maxScrollback: Int = ScrollbackGrid.LIMIT): GhosttyTerminalEngine {
            require(cols in 1..0xffff && rows in 1..0xffff) { "Terminal dimensions are out of range" }
            require(maxScrollback >= 0) { "Terminal scrollback is negative" }
            NativeTerminalVt.load()
            return GhosttyTerminalEngine(NativeTerminalVt.nativeCreate(cols, rows, maxScrollback), cols, rows)
        }
    }
}
