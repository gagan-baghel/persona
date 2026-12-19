package persona.feature.agents.workspaceboard

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import kotlinx.coroutines.launch
import persona.core.moduleapi.SecondaryAction.BoardMove
import persona.core.moduleapi.SecondaryAction.BoardPin
import persona.core.moduleapi.SecondaryPlacementRegion
import persona.core.moduleapi.rememberSecondaryPlacement
import persona.core.contracts.SessionKey
import persona.core.contracts.WorkspaceBoardCard
import persona.core.contracts.WorkspaceBoardColumn
import persona.core.contracts.WorkspaceBoardState
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JChip
import persona.core.designsystem.JDivider
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JStatusDot
import persona.core.designsystem.JTextButton
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.domain.workspaceboard.WorkspaceAutoItem
import persona.core.domain.workspaceboard.WorkspaceAutoLaneGroup
import persona.core.domain.workspaceboard.WorkspaceBoardIndex
import persona.feature.agents.R

@Composable
internal fun WorkspaceBoardAutoView(
    lanes: List<WorkspaceAutoLaneGroup>,
    index: WorkspaceBoardIndex,
    disabled: Boolean,
    onOpenCard: (WorkspaceBoardCard) -> Unit,
    onCardMenu: (WorkspaceBoardCard) -> Unit,
    onOpenAgent: (SessionKey) -> Unit,
    onOpenTodo: (String) -> Unit,
    onOpenNewAgent: (WorkspaceBoardCard) -> Unit,
    onToggleArchive: (WorkspaceBoardCard) -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val listState = rememberLazyListState()
    val scope = rememberCoroutineScope()

    Column(modifier = modifier.fillMaxSize()) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .horizontalScroll(rememberScrollState())
                .padding(horizontal = Tokens.Space.page, vertical = Tokens.Space.xs),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            lanes.forEachIndexed { laneIndex, group ->
                JChip(
                    text = group.lane.displayLabel(),
                    count = group.items.size,
                    status = group.lane.status(),
                    onClick = { scope.launch { listState.animateScrollToItem(laneIndex) } },
                    modifier = Modifier.testTag("workspaceBoard.laneChip.${group.lane.wire}"),
                )
            }
        }

        LazyRow(
            state = listState,
            modifier = Modifier.fillMaxSize().testTag("workspaceBoard.autoLanes"),
            contentPadding = PaddingValues(horizontal = Tokens.Space.page, vertical = Tokens.Space.s),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            items(lanes, key = { it.lane.wire }) { group ->
                Column(
                    modifier = Modifier
                        .width(Tokens.Size.box280)
                        .fillMaxHeight()
                        .clip(PersonaTheme.shapes.panelShape)
                        .background(palette.sunken)
                        .padding(Tokens.Space.m)
                        .testTag("workspaceBoard.lane.${group.lane.wire}"),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                ) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        JStatusDot(status = group.lane.status())
                        Text(
                            text = group.lane.displayLabel(),
                            style = type.headline,
                            color = palette.ink,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f),
                        )
                        Text(
                            text = group.items.size.toString(),
                            style = type.caption,
                            color = palette.ink3,
                        )
                    }
                    if (group.items.isEmpty()) {
                        Box(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(PersonaTheme.shapes.cardShape)
                                .border(Tokens.Size.hairline, palette.line, PersonaTheme.shapes.cardShape)
                                .padding(Tokens.Space.l),
                            contentAlignment = Alignment.Center,
                        ) {
                            Text(
                                text = group.lane.emptyLabel(),
                                style = type.caption,
                                color = palette.ink3,
                            )
                        }
                    } else {
                        LazyColumn(
                            modifier = Modifier.fillMaxSize(),
                            verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                        ) {
                            items(group.items, key = { it.id }) { item ->
                                when (item) {
                                    is WorkspaceAutoItem.BoundWorkspace -> {
                                        val card = item.card
                                        WorkspaceBoardAutoCard(
                                            card = card,
                                            machine = index.machineOf(card.machineId),
                                            workspace = index.workspaceOf(card),
                                            sessions = index.sessionsOf(card),
                                            disabled = disabled,
                                            onOpenCard = { onOpenCard(card) },
                                            onMenu = { onCardMenu(card) },
                                            onOpenAgent = onOpenAgent,
                                            onOpenNewAgent = onOpenNewAgent,
                                            onToggleArchive = { onToggleArchive(card) },
                                        )
                                    }
                                    is WorkspaceAutoItem.UnboundSession -> {
                                        WorkspaceBoardWorkItemCard(
                                            item = item,
                                            machine = index.machineOf(item.session.machineId),
                                            onOpenAgent = onOpenAgent,
                                            onOpenTodo = onOpenTodo,
                                        )
                                    }
                                    is WorkspaceAutoItem.LinkedTodo -> {
                                        WorkspaceBoardWorkItemCard(
                                            item = item,
                                            machine = null,
                                            onOpenAgent = onOpenAgent,
                                            onOpenTodo = onOpenTodo,
                                        )
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
internal fun WorkspaceBoardManualView(
    board: WorkspaceBoardState,
    shownByColumn: Map<String, List<WorkspaceBoardCard>>,
    index: WorkspaceBoardIndex,
    archived: Boolean,
    hasFilter: Boolean,
    disabled: Boolean,
    selecting: Boolean,
    selectedIds: Set<String>,
    onToggleSelect: (WorkspaceBoardCard) -> Unit,
    onOpenCard: (WorkspaceBoardCard) -> Unit,
    onCardMenu: (WorkspaceBoardCard) -> Unit,
    onColumnMenu: (WorkspaceBoardColumn) -> Unit,
    onBindWorkspace: (WorkspaceBoardColumn) -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val listState = rememberLazyListState()
    val scope = rememberCoroutineScope()

    Column(modifier = modifier.fillMaxSize()) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .horizontalScroll(rememberScrollState())
                .padding(horizontal = Tokens.Space.page, vertical = Tokens.Space.xs),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            board.columns.forEachIndexed { colIndex, column ->
                JChip(
                    text = column.title,
                    count = shownByColumn[column.id]?.size ?: 0,
                    onClick = { scope.launch { listState.animateScrollToItem(colIndex) } },
                    modifier = Modifier.testTag("workspaceBoard.columnChip.${column.id}"),
                )
            }
        }

        LazyRow(
            state = listState,
            modifier = Modifier.fillMaxSize().testTag("workspaceBoard.manualColumns"),
            contentPadding = PaddingValues(horizontal = Tokens.Space.page, vertical = Tokens.Space.s),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            items(board.columns, key = { it.id }) { column ->
                val cards = shownByColumn[column.id].orEmpty()
                Column(
                    modifier = Modifier
                        .width(Tokens.Size.box280)
                        .fillMaxHeight()
                        .clip(PersonaTheme.shapes.panelShape)
                        .background(palette.sunken)
                        .padding(Tokens.Space.m)
                        .testTag("workspaceBoard.column.${column.id}"),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                ) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text(
                            text = column.title,
                            style = type.headline,
                            color = palette.ink,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f),
                        )
                        Text(
                            text = cards.size.toString(),
                            style = type.caption,
                            color = palette.ink3,
                        )
                        JIconButton(
                            icon = PersonaIcons.moreMenu,
                            contentDescription = stringResource(R.string.agents_workspace_board_column_menu, column.title),
                            onClick = { onColumnMenu(column) },
                            enabled = !disabled && !selecting,
                            raised = false,
                            modifier = Modifier.testTag("workspaceBoard.columnMenu.${column.id}"),
                        )
                    }

                    if (cards.isEmpty()) {
                        Box(
                            modifier = Modifier
                                .fillMaxWidth()
                                .weight(1f, fill = false)
                                .clip(PersonaTheme.shapes.cardShape)
                                .border(Tokens.Size.hairline, palette.line, PersonaTheme.shapes.cardShape)
                                .padding(Tokens.Space.l),
                            contentAlignment = Alignment.Center,
                        ) {
                            Text(
                                text = stringResource(
                                    if (hasFilter) R.string.agents_workspace_board_no_match
                                    else R.string.agents_workspace_board_empty_column,
                                ),
                                style = type.caption,
                                color = palette.ink3,
                            )
                        }
                    } else {
                        LazyColumn(
                            modifier = Modifier.weight(1f),
                            verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                        ) {
                            items(cards, key = { it.id }) { card ->
                                WorkspaceBoardCardTile(
                                    card = card,
                                    machine = index.machineOf(card.machineId),
                                    workspace = index.workspaceOf(card),
                                    sessions = index.sessionsOf(card),
                                    disabled = disabled,
                                    selecting = selecting,
                                    checked = card.id in selectedIds,
                                    onToggleSelect = { onToggleSelect(card) },
                                    onOpen = { onOpenCard(card) },
                                    onMenu = { onCardMenu(card) },
                                )
                            }
                        }
                    }

                    if (!archived) {
                        JDivider()
                        JButton(
                            text = stringResource(R.string.agents_workspace_board_bind_workspace),
                            onClick = { onBindWorkspace(column) },
                            kind = JButtonKind.Quiet,
                            size = JButtonSize.Small,
                            icon = PersonaIcons.add,
                            enabled = !disabled && !selecting,
                            modifier = Modifier.fillMaxWidth().testTag("workspaceBoard.bind.${column.id}"),
                        )
                    }
                }
            }
        }
    }
}

@Composable
internal fun WorkspaceBoardBulkBar(
    board: WorkspaceBoardState,
    selectedCards: List<WorkspaceBoardCard>,
    visibleCount: Int,
    archived: Boolean,
    busy: Boolean,
    onSelectAll: () -> Unit,
    onClear: () -> Unit,
    onDone: () -> Unit,
    onBulkMove: (String) -> Unit,
    onBulkPin: (Boolean) -> Unit,
    onBulkArchive: (Boolean) -> Unit,
    modifier: Modifier = Modifier,
) {
    val placement = rememberSecondaryPlacement(SecondaryPlacementRegion.AgentsBoard)
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val count = selectedCards.size
    val allPinned = count > 0 && selectedCards.all { it.pinned }
    var targetColumnId by remember(board.columns) {
        mutableStateOf(board.columns.firstOrNull()?.id.orEmpty())
    }
    val validTarget = board.columns.firstOrNull { it.id == targetColumnId }?.id
        ?: board.columns.firstOrNull()?.id.orEmpty()

    Column(
        modifier = modifier
            .fillMaxWidth()
            .background(palette.surfaceOpaque)
            .padding(horizontal = Tokens.Space.page, vertical = Tokens.Space.s)
            .testTag("workspaceBoard.bulkBar"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(
                text = if (busy) stringResource(R.string.agents_workspace_board_bulk_saving)
                else stringResource(R.string.agents_workspace_board_selected_count, count),
                style = type.bodyStrong,
                color = palette.ink,
                modifier = Modifier.weight(1f),
            )
            JTextButton(
                text = stringResource(R.string.agents_workspace_board_select_all),
                onClick = onSelectAll,
                enabled = !busy && visibleCount > 0 && count < visibleCount,
            )
            JTextButton(
                text = stringResource(R.string.agents_workspace_board_clear_selection),
                onClick = onClear,
                enabled = !busy && count > 0,
            )
            JButton(
                text = stringResource(R.string.agents_workspace_board_selection_done),
                onClick = onDone,
                kind = JButtonKind.Secondary,
                size = JButtonSize.Small,
                enabled = !busy,
            )
        }

        if (placement.shown(BoardMove)) Row(
            modifier = Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            board.columns.forEach { column ->
                JChip(
                    text = column.title,
                    selected = column.id == validTarget,
                    onClick = { targetColumnId = column.id },
                )
            }
        }

        Row(
            modifier = Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            for (action in placement.order(listOf(BoardMove, BoardPin)).filter(placement::shown)) {
                when (action) {
                    BoardMove -> JButton(
                        text = stringResource(R.string.agents_workspace_board_bulk_move),
                        onClick = { if (validTarget.isNotEmpty()) onBulkMove(validTarget) },
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Small,
                        icon = PersonaIcons.space,
                        enabled = !busy && count > 0 && validTarget.isNotEmpty(),
                        modifier = Modifier.testTag("workspaceBoard.bulkMove"),
                    )
                    BoardPin -> JButton(
                        text = stringResource(
                            if (allPinned) R.string.agents_workspace_board_unpin else R.string.agents_workspace_board_pin,
                        ),
                        onClick = { onBulkPin(!allPinned) },
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Small,
                        icon = PersonaIcons.pin,
                        enabled = !busy && count > 0,
                        modifier = Modifier.testTag("workspaceBoard.bulkPin"),
                    )
                    else -> Unit
                }
            }
            JButton(
                text = stringResource(
                    if (archived) R.string.agents_workspace_board_restore_card
                    else R.string.agents_workspace_board_bulk_archive,
                ),
                onClick = { onBulkArchive(!archived) },
                kind = JButtonKind.Secondary,
                size = JButtonSize.Small,
                icon = if (archived) PersonaIcons.undo else PersonaIcons.archive,
                enabled = !busy && count > 0,
                modifier = Modifier.testTag("workspaceBoard.bulkArchive"),
            )
        }

        Text(
            text = stringResource(R.string.agents_workspace_board_bulk_hint),
            style = type.caption,
            color = palette.ink3,
        )
    }
}
