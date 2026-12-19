package persona.core.designsystem

import androidx.compose.runtime.Composable
import persona.core.designsystem.icons.PhIcons

enum class TableSortDirection { Ascending, Descending }

/** The column header supplies the accessible sort state. This mark shows the sort direction visually. */
@Composable
fun JTableSortIndicator(direction: TableSortDirection?) {
    JIcon(
        when (direction) {
            null -> PhIcons.ArrowsInLineVertical
            TableSortDirection.Ascending -> PhIcons.ArrowUp
            TableSortDirection.Descending -> PhIcons.ArrowDown
        },
        size = Tokens.Size.markS,
        tint = if (direction == null) PersonaTheme.palette.ink2 else PersonaTheme.palette.accent,
    )
}
