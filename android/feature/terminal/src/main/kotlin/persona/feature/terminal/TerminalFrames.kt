package persona.feature.terminal

import persona.core.contracts.TerminalEvent
import persona.core.terminal.*
import persona.core.terminalvt.GhosttyTerminalEngine
import persona.core.terminalvt.TerminalVtShadowComparator
import persona.core.terminalvt.TerminalVtShadowCounters
import persona.core.terminalvt.android.AndroidTerminalVt
import java.util.Base64

internal class TerminalFrames(
    shadowEnabled: Boolean = false,
    private val createShadow: (Int, Int) -> GhosttyTerminalEngine = { cols, rows -> AndroidTerminalVt.create(cols, rows, 0) },
    private val reportShadow: (TerminalVtShadowCounters) -> Unit = {},
    private val nativeEnabled: () -> Boolean = { false },
    private val createNative: (Int, Int) -> TerminalGridEngine = { cols, rows ->
        AndroidTerminalVt.create(cols, rows, 0).asGridEngine()
    },
) : AutoCloseable {
    private val screen = ScrollbackGrid()
    private var comparator = if (shadowEnabled) TerminalVtShadowComparator() else null
    private var shadow: GhosttyTerminalEngine? = null
    private var native: TerminalGridEngine? = null
    private var nativeRequested = false
    private var nativeFailed = false
    private var closed = false
    /** Number of native failures in this frame stream. It carries no frame, exception, or connection details. */
    @Volatile var nativeFailures = 0L
        private set
    var epoch: String? = null
        private set
    var seq = 0
        private set

    /** What the page draws: rows that scrolled off while the phone drove the terminal, then the live screen. */
    data class View(val lines: List<TermRow>, val screenStart: Int, val cols: Int, val rows: Int, val cursor: TerminalCursor?)

    @Synchronized fun view(): View {
        val kept = screen.scrollback
        return View(kept + screen.screen, kept.size, screen.cols, screen.rows,
            screen.cursor?.let { TerminalCursor(it.row + kept.size, it.col) })
    }

    enum class Result { Applied, Duplicate, Gap }
    /** [keep]: the phone drives the terminal, so rows moving up off the screen are kept ([ScrollbackGrid]). */
    @Synchronized fun apply(frame: TerminalEvent, keep: Boolean = false): Result {
        if (closed) return Result.Gap
        val frameEpoch = frame.epoch.orEmpty()
        val frameSeq = frame.seq?.takeIf { it in 0..Int.MAX_VALUE }?.toInt() ?: -1
        if (frameEpoch.isEmpty() || frameSeq < 0 || frame.cols !in 1..1000 || frame.rows !in 1..1000) return gap()
        if (!frame.full) {
            if (frameEpoch == epoch && frameSeq <= seq) return Result.Duplicate
            if (frameEpoch != epoch || frameSeq != seq + 1 || frame.cols != screen.cols || frame.rows != screen.rows) return gap()
        }
        val bytes = try { Base64.getDecoder().decode(frame.data.orEmpty()) } catch (_: IllegalArgumentException) { return gap() }

        if (frame.full) nativeRequested = nativeEnabled()
        val useNative = if (frame.full) nativeRequested else native != null
        if (!useNative && frame.full) {
            discardNative()
            nativeFailed = false
        }
        val renderedNatively = useNative && !nativeFailed && runNative {
            if (native == null) {
                discardShadow()
                val engine = createNative(frame.cols, frame.rows)
                native = engine
                screen.replaceEngine(engine)
            }
            screen.apply(frame.full, frame.cols, frame.rows, bytes, keep)
        }
        if (!renderedNatively) {
            if (useNative && !frame.full) return gap()
            screen.apply(frame.full, frame.cols, frame.rows, bytes, keep)
            compareShadow(frame.full, bytes)
        }
        epoch = frameEpoch; seq = frameSeq
        return Result.Applied
    }

    private inline fun runNative(render: () -> Unit): Boolean {
        try {
            render()
            return true
        } catch (_: LinkageError) {
            failNative()
        } catch (_: RuntimeException) {
            failNative()
        }
        return false
    }

    private fun failNative() {
        nativeFailures++
        nativeFailed = true
        discardNative()
    }

    private fun discardNative() {
        val engine = native ?: return
        native = null
        screen.replaceEngine(TerminalGrid(1, 1))
        try {
            engine.close()
        } catch (_: LinkageError) {
            nativeFailures++
        } catch (_: RuntimeException) {
            nativeFailures++
        }
    }

    private fun compareShadow(full: Boolean, bytes: ByteArray) {
        val observer = comparator ?: return
        try {
            val engine = shadow?.also { if (full) it.reset(screen.cols, screen.rows) }
                ?: if (full) createShadow(screen.cols, screen.rows).also { shadow = it } else return
            val snapshot = engine.feed(bytes)
            reportShadow(observer.compare(screen.cols, screen.screen, screen.cursor, snapshot))
        } catch (_: LinkageError) {
            disableShadow()
        } catch (_: RuntimeException) {
            disableShadow()
        }
    }

    private fun disableShadow() {
        nativeFailures++
        comparator = null
        discardShadow()
    }

    private fun discardShadow() {
        val engine = shadow ?: return
        shadow = null
        try {
            engine.close()
        } catch (_: LinkageError) {
            nativeFailures++
            comparator = null
        } catch (_: RuntimeException) {
            nativeFailures++
            comparator = null
        }
    }

    @Synchronized override fun close() {
        closed = true
        forget()
        comparator = null
    }

    /** A retained terminal needs a full frame when the device's renderer choice changed while it was closed. */
    @Synchronized fun reopen() {
        if (epoch != null && nativeRequested != nativeEnabled()) forget()
    }

    @Synchronized fun forget() {
        epoch = null; seq = 0
        discardNative()
        discardShadow()
    }
    /** Back to watching the pane at the computer's size: the rows kept while driving it go. */
    @Synchronized fun forgetScrollback() { screen.forgetScrollback() }
    private fun gap(): Result { forget(); return Result.Gap }
}

/** Composition stays local until committed; finish without a following commit still sends exactly once. */
internal class TerminalComposition(private val send: (String) -> Unit, private val changed: (String) -> Unit, private val key: (String) -> Unit) {
    var marked = ""
        private set
    fun compose(text: String) { marked = text; changed(text) }
    fun commit(text: String) { marked = ""; changed(""); emit(text) }
    fun finish() { val text = marked; commit(text) }
    fun delete(count: Int): Boolean {
        if (marked.isEmpty()) return false
        marked = marked.dropLast(count.coerceAtMost(marked.length)); changed(marked); return true
    }
    fun clear() { marked = ""; changed("") }
    /** Enter and tab from the soft keyboard go out as keys (as on iOS); text would arrive as a bracketed paste. */
    private fun emit(text: String) {
        var start = 0; var i = 0
        while (i < text.length) {
            val name = when (text[i]) { '\n', '\r' -> "enter"; '\t' -> "tab"; else -> null }
            if (name == null) { i++; continue }
            if (i > start) send(text.substring(start, i))
            key(name)
            i += if (text.startsWith("\r\n", i)) 2 else 1
            start = i
        }
        if (start < text.length) send(text.substring(start))
    }
}

/** One wheel message per cell crossed, always anchored at the initial touch cell. */
internal class TerminalWheel(private val lineHeight: Float, val at: persona.core.contracts.api.TerminalCellPosition) {
    private var remainder = 0f
    fun move(delta: Float, send: (Int, persona.core.contracts.api.TerminalCellPosition) -> Unit) {
        remainder += delta
        val lines = (remainder / lineHeight).toInt()
        remainder -= lines * lineHeight
        // One message for the lines of a move: the node turns them into wheel events next to herdr. A message a line
        // crossed a slow link (a computer behind a proxy) once per line.
        if (lines != 0) send(lines, at)
    }
}
