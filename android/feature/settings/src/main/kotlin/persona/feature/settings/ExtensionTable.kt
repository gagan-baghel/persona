package persona.feature.settings

import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.material3.Text
import androidx.compose.material3.minimumInteractiveComponentSize
import androidx.compose.runtime.Composable
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.listSaver
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.layout.Layout
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.unit.Constraints
import java.math.BigDecimal
import persona.core.contracts.api.ExtensionViewBadge
import persona.core.contracts.api.ExtensionViewItem
import persona.core.contracts.generated.ExtensionTableCellStyle
import persona.core.designsystem.JTableSortIndicator
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.TableSortDirection
import persona.core.designsystem.Tokens
import persona.core.designsystem.Tone
import persona.core.designsystem.tone

internal data class ExtensionTableSort(val column: Int = -1, val descending: Boolean = false) {
    fun next(index: Int): ExtensionTableSort = when {
        column != index -> ExtensionTableSort(index)
        !descending -> copy(descending = true)
        else -> ExtensionTableSort()
    }

    companion object {
        val Saver = listSaver<ExtensionTableSort, Any>(
            save = { listOf(it.column, it.descending) },
            restore = { ExtensionTableSort(it[0] as Int, it[1] as Boolean) },
        )
    }
}

private data class TableSortKey(val row: IndexedValue<List<String>>, val number: BigDecimal?, val text: String)

/** Sort numbers before text in ascending order. A stable sort preserves source order within ties in both directions. */
internal fun orderedExtensionTableRows(rows: List<List<String>>, sort: ExtensionTableSort): List<IndexedValue<List<String>>> {
    val indexed = rows.withIndex().toList()
    if (rows.firstOrNull()?.getOrNull(sort.column) == null) return indexed
    val order = compareBy<TableSortKey>({ it.number == null }, { it.number }, { it.text })
    return indexed.map { row ->
        val text = row.value.getOrNull(sort.column).orEmpty().trim()
        val number = text.toBigDecimalOrNull()
        TableSortKey(row, number, if (number == null) text.lowercase() else "")
    }.sortedWith(if (sort.descending) order.reversed() else order).map { it.row }
}

/** Wide tables scroll sideways. UI version 15 adds local sorting and optional styles tied to the source cells. */
@Composable
internal fun ExtensionTable(item: ExtensionViewItem, modifier: Modifier = Modifier, local: NativeExtensionLocal? = null) {
    val columns = item.columns.orEmpty().take(8)
    val rows = remember(item.columns, item.rows) { ExtensionViewText.tableRows(item) }
    val sortState = local?.slot(item.key.orEmpty(), "table-sort") { ExtensionTableSort() }
        ?: rememberSaveable(item.key, columns, stateSaver = ExtensionTableSort.Saver) { mutableStateOf(ExtensionTableSort()) }
    val sort = if (item.sortable == true) sortState.value else ExtensionTableSort()
    val orderedRows = remember(rows, sort) { orderedExtensionTableRows(rows, sort) }
    val styles = remember(item.cellStyles) { item.cellStyles.orEmpty().take(200).associateBy { it.row to it.col } }
    val ends = columns.map { it.align == "end" }
    val scroll = local?.scroll(item.key.orEmpty(), "table-horizontal") ?: rememberScrollState()
    Column(modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        TableGrid(columns.size, ends, Modifier.fillMaxWidth().horizontalScroll(scroll)) {
            columns.forEachIndexed { index, column ->
                if (item.sortable == true) {
                    val direction = when {
                        sort.column != index -> null
                        sort.descending -> TableSortDirection.Descending
                        else -> TableSortDirection.Ascending
                    }
                    SortableTableHeader(column.title, direction) {
                        sortState.value = sortState.value.next(index)
                    }
                } else {
                    TableHeading(column.title)
                }
            }
            orderedRows.forEach { (originalIndex, row) ->
                key(originalIndex) {
                    row.forEachIndexed { index, value -> TableCell(value, styles[originalIndex to index]) }
                }
            }
        }
        item.caption?.takeIf { it.isNotBlank() }?.let {
            Text(it, style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink3)
        }
    }
}

@Composable
private fun TableHeading(title: String) {
    Text(title, style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2, maxLines = 1, softWrap = false)
}

@Composable
private fun SortableTableHeader(title: String, direction: TableSortDirection?, onClick: () -> Unit) {
    val description = stringResource(when (direction) {
        null -> R.string.settings_ext_table_unsorted
        TableSortDirection.Ascending -> R.string.settings_ext_table_ascending
        TableSortDirection.Descending -> R.string.settings_ext_table_descending
    })
    Row(
        Modifier.clip(PersonaTheme.shapes.controlShape).clickable(role = Role.Button, onClick = onClick)
            .minimumInteractiveComponentSize().semantics { stateDescription = description },
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        TableHeading(title)
        JTableSortIndicator(direction)
    }
}

@Composable
private fun TableCell(value: String, style: ExtensionTableCellStyle?) {
    val palette = PersonaTheme.palette
    val tone = ExtensionViewText.tone(style?.tone)
    val ink = if (tone == Tone.Neutral) palette.ink else palette.tone(tone).text
    val badge = style?.badge?.takeIf { it.text.isNotBlank() }
    if (badge == null) {
        Text(value, style = PersonaTheme.type.callout, color = ink, maxLines = 1, softWrap = false)
    } else {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
            Text(value, style = PersonaTheme.type.callout, color = ink, maxLines = 1, softWrap = false)
            ExtensionBadge(ExtensionViewBadge(badge.text, badge.tone, badge.color))
        }
    }
}

/** Lays cells out row by row. Columns are as wide as their widest cell, and `end` columns align to the trailing edge. */
@Composable
private fun TableGrid(count: Int, ends: List<Boolean>, modifier: Modifier, content: @Composable () -> Unit) {
    val density = LocalDensity.current
    val gapX = with(density) { Tokens.Space.l.roundToPx() }
    val gapY = with(density) { Tokens.Space.s.roundToPx() }
    Layout(content, modifier) { measurables, constraints ->
        val cells = measurables.map { it.measure(Constraints()) }
        if (count == 0 || cells.isEmpty()) return@Layout layout(0, 0) {}
        val rowCount = (cells.size + count - 1) / count
        val widths = IntArray(count) { c -> (0 until rowCount).maxOf { r -> cells.getOrNull(r * count + c)?.width ?: 0 } }
        val heights = IntArray(rowCount) { r -> (0 until count).maxOf { c -> cells.getOrNull(r * count + c)?.height ?: 0 } }
        val width = maxOf(widths.sum() + gapX * (count - 1), constraints.minWidth)
        val height = heights.sum() + gapY * (rowCount - 1)
        layout(width, height) {
            var y = 0
            for (r in 0 until rowCount) {
                var x = 0
                for (c in 0 until count) {
                    cells.getOrNull(r * count + c)?.let { cell ->
                        val dx = if (ends.getOrElse(c) { false }) widths[c] - cell.width else 0
                        cell.place(x + dx, y + (heights[r] - cell.height) / 2)
                    }
                    x += widths[c] + gapX
                }
                y += heights[r] + gapY
            }
        }
    }
}
