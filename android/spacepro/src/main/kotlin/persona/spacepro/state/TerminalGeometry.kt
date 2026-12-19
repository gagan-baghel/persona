package persona.spacepro.state

import persona.core.contracts.api.TerminalSize

/**
 * Fits the live terminal grid to the panel the spatial window actually gives it, instead of a fixed 88×26
 * that overflows a narrow subwindow. The fitted size is reported to the hub as `control:{cols,rows}`.
 */
object TerminalGeometry {
    /** Grid used before the panel has been measured (and for demo terminals). */
    const val DEFAULT_COLS = 88
    const val DEFAULT_ROWS = 26
    const val MIN_COLS = 10
    const val MIN_ROWS = 4
    const val MAX_DIM = 1000

    /** One monospace character cell, in dp. */
    data class Cell(val widthDp: Float, val heightDp: Float)

    /** Monospace glyphs advance about 0.6 em; a line is about 1.2 em plus the list's spacing between lines. */
    fun estimateCell(fontSp: Float, lineSpacingDp: Float, fontScale: Float = 1f): Cell {
        val em = fontSp * fontScale.coerceAtLeast(0.1f)
        return Cell(widthDp = em * 0.6f, heightDp = em * 1.2f + lineSpacingDp.coerceAtLeast(0f))
    }

    fun fit(widthDp: Float, heightDp: Float, cell: Cell): TerminalSize {
        val cols = if (cell.widthDp > 0f && widthDp > 0f) (widthDp / cell.widthDp).toInt() else DEFAULT_COLS
        val rows = if (cell.heightDp > 0f && heightDp > 0f) (heightDp / cell.heightDp).toInt() else DEFAULT_ROWS
        return viewportSize(cols, rows)
    }

    internal fun viewportSize(cols: Int, rows: Int): TerminalSize =
        TerminalSize(cols.coerceIn(MIN_COLS, MAX_DIM), rows.coerceIn(MIN_ROWS, MAX_DIM))

    /** Report a size only when it differs from what the last frame was drawn at (or nothing was drawn yet). */
    fun shouldResize(current: TerminalSnapshot?, fitted: TerminalSize): Boolean =
        current == null || current.cols != fitted.cols || current.rows != fitted.rows

    val defaultSize: TerminalSize get() = TerminalSize(DEFAULT_COLS, DEFAULT_ROWS)
}
