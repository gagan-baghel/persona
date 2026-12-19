package persona.module.taskworkspace

import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.rememberScrollState
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JChip
import persona.core.designsystem.JCollapsibleSectionHeader
import persona.core.designsystem.JEmptyState
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIcon
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JLoading
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRow
import persona.core.designsystem.JSearchField
import persona.core.designsystem.JSegment
import persona.core.designsystem.JSegmented
import persona.core.designsystem.JStatusDot
import persona.core.designsystem.JTag
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons

private val GroupingOrder = listOf(
    WorkspaceGrouping.Direction,
    WorkspaceGrouping.Status,
    WorkspaceGrouping.Project,
)

private val HistoryStatuses = listOf(
    WorkspaceHistoryStatus.Done,
    WorkspaceHistoryStatus.Cancelled,
)

internal fun LazyListScope.taskWorkspaceBoardItems(
    state: TaskWorkspaceUiState,
    openCardsById: Map<String, WorkspaceTaskCard>,
    directionOptions: List<WorkspaceFilterOption>,
    repositoryOptions: List<WorkspaceFilterOption>,
    collapsedSections: Set<String>,
    onToggleSection: (String) -> Unit,
    onSelectGrouping: (WorkspaceGrouping) -> Unit,
    onUpdateSearch: (String) -> Unit,
    onOpenFilters: () -> Unit,
    onSelectDirection: (String?) -> Unit,
    onToggleRepository: (String) -> Unit,
    onSetStaleOnly: (Boolean) -> Unit,
    onClearFilters: () -> Unit,
    onOpenTask: (String) -> Unit,
    onOrganizeTask: (WorkspaceTaskCard) -> Unit,
    onToggleHistory: () -> Unit,
    onSelectHistoryStatus: (WorkspaceHistoryStatus) -> Unit,
    onLoadMoreHistory: () -> Unit,
    onRetryHistory: () -> Unit,
    onRetryBoard: () -> Unit,
) {
    val board = state.effectiveBoard ?: return
    val isSoftError = state.boardOutcome is TaskWorkspaceOutcome.Failed ||
        state.boardOutcome is TaskWorkspaceOutcome.Offline

    if (isSoftError) {
        item(key = "tw-board-soft-error") {
            Spacer(Modifier.height(Tokens.Space.s))
            JNotice(
                text = stringResource(R.string.task_workspace_refresh_failed),
                status = Status.NeedsYou,
                icon = PersonaIcons.error,
                actionLabel = stringResource(R.string.task_workspace_retry),
                onAction = onRetryBoard,
                inlineAction = true,
            )
        }
    }

    item(key = "tw-grouping") {
        Spacer(Modifier.height(Tokens.Space.s))
        val groupingSegments = listOf(
            JSegment(label = stringResource(R.string.task_workspace_group_direction)),
            JSegment(label = stringResource(R.string.task_workspace_group_status)),
            JSegment(label = stringResource(R.string.task_workspace_group_project)),
        )
        JSegmented(
            options = groupingSegments,
            selected = GroupingOrder.indexOf(state.grouping).coerceAtLeast(0),
            onSelect = { idx -> onSelectGrouping(GroupingOrder[idx]) },
            compact = true,
            modifier = Modifier
                .fillMaxWidth()
                .testTag("task-workspace-grouping"),
        )
    }

    item(key = "tw-search") {
        Spacer(Modifier.height(Tokens.Space.s))
        JSearchField(
            query = state.searchQuery,
            onQueryChange = onUpdateSearch,
            placeholder = stringResource(R.string.task_workspace_search_placeholder),
            modifier = Modifier
                .fillMaxWidth()
                .testTag("task-workspace-search"),
        )
    }

    item(key = "tw-filter-bar") {
        Spacer(Modifier.height(Tokens.Space.xs))
        BoardFilterChipsStrip(
            state = state,
            directionOptions = directionOptions,
            repositoryOptions = repositoryOptions,
            onOpenFilters = onOpenFilters,
            onSelectDirection = onSelectDirection,
            onToggleRepository = onToggleRepository,
            onSetStaleOnly = onSetStaleOnly,
            onClearFilters = onClearFilters,
        )
    }

    item(key = "tw-sections") {
        val uncategorizedLabel = stringResource(R.string.task_workspace_uncategorized)
        val bucketTitles = mapOf(
            persona.core.contracts.generated.TodoBoardSectionKey.NeedsYou to stringResource(R.string.task_workspace_bucket_needs_you),
            persona.core.contracts.generated.TodoBoardSectionKey.CanWait to stringResource(R.string.task_workspace_bucket_can_wait),
            persona.core.contracts.generated.TodoBoardSectionKey.InProgress to stringResource(R.string.task_workspace_bucket_in_progress),
            persona.core.contracts.generated.TodoBoardSectionKey.PendingReview to stringResource(R.string.task_workspace_bucket_pending_review),
            persona.core.contracts.generated.TodoBoardSectionKey.Waiting to stringResource(R.string.task_workspace_bucket_waiting),
            persona.core.contracts.generated.TodoBoardSectionKey.Todo to stringResource(R.string.task_workspace_bucket_todo),
            persona.core.contracts.generated.TodoBoardSectionKey.Someday to stringResource(R.string.task_workspace_bucket_someday),
            persona.core.contracts.generated.TodoBoardSectionKey.Done to stringResource(R.string.task_workspace_bucket_done),
            persona.core.contracts.generated.TodoBoardSectionKey.Cancelled to stringResource(R.string.task_workspace_bucket_cancelled),
        )
        val otherTitle = stringResource(R.string.task_workspace_bucket_other)
        val sections = when (state.grouping) {
            WorkspaceGrouping.Direction -> TaskWorkspaceProjection.buildDirectionSections(
                board = board,
                openCardsById = openCardsById,
                directions = state.directions,
                uncategorizedLabel = uncategorizedLabel,
                searchQuery = state.searchQuery,
                activeDirectionId = state.selectedDirectionId,
            )
            WorkspaceGrouping.Status -> TaskWorkspaceProjection.buildStatusSections(
                board = board,
                openCardsById = openCardsById,
                searchQuery = state.searchQuery,
                sectionTitle = { key -> bucketTitles[key] ?: otherTitle },
            )
            WorkspaceGrouping.Project -> TaskWorkspaceProjection.buildProjectSections(
                board = board,
                openCardsById = openCardsById,
                uncategorizedLabel = uncategorizedLabel,
                searchQuery = state.searchQuery,
            )
        }

        if (sections.isEmpty()) {
            val filtered = state.searchQuery.isNotBlank() || state.activeFilterCount > 0
            JEmptyState(
                title = stringResource(
                    if (filtered) R.string.task_workspace_empty_filtered_title else R.string.task_workspace_empty_title,
                ),
                description = stringResource(
                    if (filtered) R.string.task_workspace_empty_filtered_body else R.string.task_workspace_empty_body,
                ),
                icon = if (filtered) PersonaIcons.search else PersonaIcons.workflow,
                action = if (filtered) {
                    {
                        JButton(
                            text = stringResource(R.string.task_workspace_clear_all),
                            onClick = onClearFilters,
                            kind = JButtonKind.Secondary,
                            size = JButtonSize.Medium,
                            modifier = Modifier.testTag("task-workspace-empty-clear"),
                        )
                    }
                } else null,
                modifier = Modifier.testTag("task-workspace-board-empty"),
            )
        } else {
            Column(Modifier.fillMaxWidth()) {
                for (section in sections) {
                    val expanded = section.id !in collapsedSections
                    val flatNodes = TaskWorkspaceProjection.flattenTree(section.roots)
                    JCollapsibleSectionHeader(
                        title = section.title,
                        open = expanded,
                        onToggle = { onToggleSection(section.id) },
                        count = section.openCount,
                        countTone = if (section.needsYouCount > 0) Status.NeedsYou else null,
                        muted = section.uncategorized,
                        toggleTestTag = "task-workspace-section-${section.id}",
                    )
                    if (expanded) {
                        flatNodes.forEachIndexed { index, node ->
                            JGroupItem(GroupPosition.of(index, flatNodes.size)) {
                                TaskWorkspaceTaskRow(
                                    node = node,
                                    showDirectionTag = state.grouping != WorkspaceGrouping.Direction,
                                    onOpen = { onOpenTask(node.task.id) },
                                    onOrganize = { onOrganizeTask(node.task) },
                                )
                            }
                        }
                    }
                }
            }
        }
    }

    item(key = "tw-history") {
        Spacer(Modifier.height(Tokens.Space.m))
        val historyCount = board.counts.done + board.counts.cancelled
        JCollapsibleSectionHeader(
            title = stringResource(R.string.task_workspace_history_heading),
            open = state.historyExpanded,
            onToggle = onToggleHistory,
            count = historyCount.takeIf { it > 0 },
            muted = true,
            toggleTestTag = "task-workspace-history-toggle",
        )
        if (state.historyExpanded) {
            WorkspaceHistoryFoldBody(
                state = state,
                onSelectStatus = onSelectHistoryStatus,
                onOpenTask = onOpenTask,
                onLoadMore = onLoadMoreHistory,
                onRetry = onRetryHistory,
            )
        }
    }
}

@Composable
private fun BoardFilterChipsStrip(
    state: TaskWorkspaceUiState,
    directionOptions: List<WorkspaceFilterOption>,
    repositoryOptions: List<WorkspaceFilterOption>,
    onOpenFilters: () -> Unit,
    onSelectDirection: (String?) -> Unit,
    onToggleRepository: (String) -> Unit,
    onSetStaleOnly: (Boolean) -> Unit,
    onClearFilters: () -> Unit,
) {
    val selectedDirLabel = state.selectedDirectionId?.let { id ->
        directionOptions.firstOrNull { it.id == id }?.label ?: id
    }
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .horizontalScroll(rememberScrollState())
            .testTag("task-workspace-filter-chips"),
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        JChip(
            text = selectedDirLabel ?: stringResource(R.string.task_workspace_filter_direction),
            selected = selectedDirLabel != null,
            onClick = onOpenFilters,
            onRemove = if (selectedDirLabel != null) ({ onSelectDirection(null) }) else null,
            removeLabel = stringResource(R.string.task_workspace_clear),
            modifier = Modifier.testTag("task-workspace-chip-direction"),
        )
        if (state.selectedRepositoryIds.isEmpty()) {
            JChip(
                text = stringResource(R.string.task_workspace_filter_repositories),
                selected = false,
                onClick = onOpenFilters,
                modifier = Modifier.testTag("task-workspace-chip-repo"),
            )
        } else {
            for (repoId in state.selectedRepositoryIds) {
                val repoLabel = repositoryOptions.firstOrNull { it.id == repoId }?.label ?: repoId
                JChip(
                    text = repoLabel,
                    selected = true,
                    onClick = onOpenFilters,
                    onRemove = { onToggleRepository(repoId) },
                    removeLabel = stringResource(R.string.task_workspace_clear),
                )
            }
        }
        JChip(
            text = stringResource(R.string.task_workspace_filter_stale_chip),
            selected = state.staleOnly,
            onClick = { onSetStaleOnly(!state.staleOnly) },
            modifier = Modifier.testTag("task-workspace-chip-stale"),
        )
        if (state.activeFilterCount > 0 || state.searchQuery.isNotBlank()) {
            JChip(
                text = stringResource(R.string.task_workspace_clear_all),
                selected = false,
                onClick = onClearFilters,
                modifier = Modifier.testTag("task-workspace-chip-clear-all"),
            )
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun TaskWorkspaceTaskRow(
    node: WorkspaceTreeNode,
    showDirectionTag: Boolean,
    onOpen: () -> Unit,
    onOrganize: () -> Unit,
) {
    val task = node.task
    val palette = PersonaTheme.palette
    val status = bucketStatus(task.bucket)
    val displayTitle = if (task.hasResolvedTitle) {
        task.title
    } else {
        stringResource(R.string.task_workspace_untitled_task)
    }

    JRow(
        onClick = onOpen,
        chevron = false,
        trailing = {
            JIconButton(
                icon = PersonaIcons.moreMenu,
                contentDescription = stringResource(R.string.task_workspace_organize_action),
                onClick = onOrganize,
                modifier = Modifier.testTag("task-workspace-organize-${task.id}"),
            )
        },
        modifier = Modifier.testTag("task-workspace-task-${task.id}"),
    ) {
        if (node.nested) {
            Spacer(Modifier.width(Tokens.Space.m))
            JIcon(
                icon = PersonaIcons.followOn,
                contentDescription = null,
                size = Tokens.Size.iconXS,
                tint = palette.ink3,
                decorative = true,
            )
            Spacer(Modifier.width(Tokens.Space.xs))
        }
        JStatusDot(
            status = status,
            size = Tokens.Size.dotS,
            breathes = false,
        )
        Spacer(Modifier.width(Tokens.Space.s))
        Column(
            modifier = Modifier.weight(1f),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            Text(
                text = displayTitle,
                style = if (task.isNeedsYou) PersonaTheme.type.bodyStrong else PersonaTheme.type.body,
                color = palette.ink,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
            )
            if (!node.nested && !task.parentTitle.isNullOrBlank()) {
                Text(
                    text = stringResource(R.string.task_workspace_parent_hint, task.parentTitle),
                    style = PersonaTheme.type.caption,
                    color = palette.ink3,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
            ) {
                JTag(
                    text = stringResource(bucketLabelRes(task.bucket)),
                    status = status,
                )
                if (task.childTotal > 0) {
                    JTag(
                        text = stringResource(R.string.task_workspace_child_progress, task.childDone, task.childTotal),
                        status = if (task.childNeedsYou > 0) Status.NeedsYou else Status.Idle,
                    )
                }
                if (task.hasPendingDecision) {
                    JTag(
                        text = stringResource(R.string.task_workspace_pending_decision),
                        status = Status.NeedsYou,
                    )
                }
                if (showDirectionTag) {
                    JTag(
                        text = task.directionLabel?.takeIf { it.isNotBlank() }
                            ?: stringResource(R.string.task_workspace_uncategorized),
                    )
                }
            }
        }
    }
}

@Composable
private fun WorkspaceHistoryFoldBody(
    state: TaskWorkspaceUiState,
    onSelectStatus: (WorkspaceHistoryStatus) -> Unit,
    onOpenTask: (String) -> Unit,
    onLoadMore: () -> Unit,
    onRetry: () -> Unit,
) {
    val palette = PersonaTheme.palette
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .testTag("task-workspace-history-body"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        val segments = listOf(
            JSegment(label = stringResource(R.string.task_workspace_history_done)),
            JSegment(label = stringResource(R.string.task_workspace_history_cancelled)),
        )
        JSegmented(
            options = segments,
            selected = HistoryStatuses.indexOf(state.historyStatus).coerceAtLeast(0),
            onSelect = { idx -> onSelectStatus(HistoryStatuses[idx]) },
            compact = true,
            modifier = Modifier
                .fillMaxWidth()
                .testTag("task-workspace-history-status"),
        )
        if (state.historyError != null) {
            JNotice(
                text = stringResource(R.string.task_workspace_history_load_error),
                status = Status.Error,
                icon = PersonaIcons.error,
                actionLabel = stringResource(R.string.task_workspace_retry),
                onAction = onRetry,
                inlineAction = true,
            )
        }
        if (state.historyLoading && state.historyItems.isEmpty()) {
            JLoading()
        } else if (state.historyItems.isEmpty()) {
            Text(
                text = stringResource(
                    if (state.historyStatus == WorkspaceHistoryStatus.Cancelled) {
                        R.string.task_workspace_history_empty_cancelled
                    } else {
                        R.string.task_workspace_history_empty_done
                    },
                ),
                style = PersonaTheme.type.callout,
                color = palette.ink3,
                modifier = Modifier.padding(vertical = Tokens.Space.s, horizontal = Tokens.Space.xs),
            )
        } else {
            Column(Modifier.fillMaxWidth()) {
                state.historyItems.forEachIndexed { index, item ->
                    val subtitle = buildString {
                        if (item.directionLabel.isNotBlank()) append(item.directionLabel)
                        if (item.parentTitle.isNotBlank()) {
                            if (isNotEmpty()) append(" · ")
                            append(item.parentTitle)
                        }
                    }.takeIf { it.isNotEmpty() }
                    JGroupItem(GroupPosition.of(index, state.historyItems.size)) {
                        JRow(
                            title = item.title.ifBlank { stringResource(R.string.task_workspace_untitled_task) },
                            subtitle = subtitle,
                            onClick = { onOpenTask(item.id) },
                            chevron = true,
                            modifier = Modifier.testTag("task-workspace-history-item-${item.id}"),
                        )
                    }
                }
            }
            if (!state.historyNextCursor.isNullOrBlank()) {
                val remaining = (state.historyTotalCount - state.historyItems.size).coerceAtLeast(0)
                Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
                    JButton(
                        text = if (remaining > 0) {
                            stringResource(R.string.task_workspace_history_load_more_remaining, remaining)
                        } else {
                            stringResource(R.string.task_workspace_history_load_more)
                        },
                        onClick = onLoadMore,
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Medium,
                        loading = state.historyLoading,
                        modifier = Modifier.testTag("task-workspace-history-load-more"),
                    )
                }
            }
        }
    }
}
