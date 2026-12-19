package persona.module.taskworkspace

import android.content.Context
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import kotlinx.coroutines.launch
import persona.core.contracts.generated.TodoBoardSectionKey
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JEmptyState
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JListPage
import persona.core.designsystem.JLoading
import persona.core.designsystem.JNotice
import persona.core.designsystem.JSegment
import persona.core.designsystem.JSegmented
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons

private const val PREFS_NAME = "persona.task_workspace"
private const val PREF_GROUPING = "grouping"

private val WorkspaceTabOrder = listOf(
    WorkspaceTab.Board,
    WorkspaceTab.Decisions,
    WorkspaceTab.Governance,
)

/**
 * Main Task Workspace screen (`module.task-workspace`, Refs #19908):
 * 360dp-friendly segmented views for Board, Batch Decisions, and Governance.
 */
@Composable
fun TaskWorkspaceScreen(
    api: TaskWorkspaceApi,
    active: Boolean,
    manager: String? = null,
    initialDirectionId: String? = null,
    onBack: () -> Unit,
    onOpenTask: (String) -> Unit,
    modifier: Modifier = Modifier,
) {
    val context = LocalContext.current
    val initialGrouping = remember(context) { readGroupingPref(context) }
    val model = remember(api, manager, initialDirectionId, context) {
        TaskWorkspaceModel(
            api = api,
            manager = manager,
            initialDirectionId = initialDirectionId,
            initialGrouping = initialGrouping,
            onPersistGrouping = { writeGroupingPref(context, it) },
        )
    }
    LaunchedEffect(model, active) {
        model.loadAll(active)
    }
    val state by model.state.collectAsStateWithLifecycle()
    val scope = rememberCoroutineScope()

    TaskWorkspaceContent(
        state = state,
        active = active,
        onBack = onBack,
        onRefresh = { scope.launch { model.loadAll(active) } },
        onSelectTab = model::selectTab,
        onSelectGrouping = model::selectGrouping,
        onUpdateSearch = model::updateSearch,
        onSelectDirection = { id -> scope.launch { model.selectDirection(id) } },
        onToggleRepository = { id -> scope.launch { model.toggleRepository(id) } },
        onSetStaleOnly = { stale -> scope.launch { model.setStaleOnly(stale) } },
        onClearFilters = { scope.launch { model.clearFilters() } },
        onToggleHistory = { scope.launch { model.toggleHistoryExpanded() } },
        onSelectHistoryStatus = { status -> scope.launch { model.selectHistoryStatus(status) } },
        onLoadMoreHistory = { scope.launch { model.loadHistory(reset = false) } },
        onRetryHistory = { scope.launch { model.loadHistory(reset = true) } },
        onOpenTask = onOpenTask,
        onLoadHierarchy = { taskId -> scope.launch { model.loadHierarchy(taskId) } },
        onReorganizeTask = { taskId, directionId, includeChildren, onDone ->
            scope.launch {
                val ok = model.reorganizeTask(taskId, directionId, includeChildren)
                if (ok) onDone()
            }
        },
        onSetParent = { taskId, parentId, onDone ->
            scope.launch {
                val ok = model.setTaskParent(taskId, parentId)
                if (ok) onDone()
            }
        },
        onDetachParent = { taskId, onDone ->
            scope.launch {
                val ok = model.detachTaskParent(taskId)
                if (ok) onDone()
            }
        },
        onSplitTask = { taskId, req, onDone ->
            scope.launch {
                val ok = model.splitTask(taskId, req)
                if (ok) onDone()
            }
        },
        onMergeTask = { targetId, req, onDone ->
            scope.launch {
                val ok = model.mergeTask(targetId, req)
                if (ok) onDone()
            }
        },
        onDismissMutationFeedback = model::dismissMutationFeedback,
        onToggleDecisionItem = model::toggleDecisionItem,
        onToggleDecisionGroup = model::toggleDecisionGroup,
        onSubmitDecisionBatch = { option, reply ->
            scope.launch { model.submitDecisionBatch(option, reply) }
        },
        onQuickDecisionOption = { item, option ->
            scope.launch { model.submitSingleDecisionOption(item, option) }
        },
        onDismissDecisionReceipt = model::dismissDecisionReceipt,
        modifier = modifier,
    )
}

@Composable
internal fun TaskWorkspaceContent(
    state: TaskWorkspaceUiState,
    active: Boolean,
    onBack: () -> Unit,
    onRefresh: () -> Unit,
    onSelectTab: (WorkspaceTab) -> Unit,
    onSelectGrouping: (WorkspaceGrouping) -> Unit,
    onUpdateSearch: (String) -> Unit,
    onSelectDirection: (String?) -> Unit,
    onToggleRepository: (String) -> Unit,
    onSetStaleOnly: (Boolean) -> Unit,
    onClearFilters: () -> Unit,
    onToggleHistory: () -> Unit,
    onSelectHistoryStatus: (WorkspaceHistoryStatus) -> Unit,
    onLoadMoreHistory: () -> Unit,
    onRetryHistory: () -> Unit,
    onOpenTask: (String) -> Unit,
    onLoadHierarchy: (String) -> Unit,
    onReorganizeTask: (taskId: String, directionId: String, includeChildren: Boolean, onDone: () -> Unit) -> Unit,
    onSetParent: (taskId: String, parentId: String, onDone: () -> Unit) -> Unit,
    onDetachParent: (taskId: String, onDone: () -> Unit) -> Unit,
    onSplitTask: (taskId: String, request: WorkspaceSplitRequest, onDone: () -> Unit) -> Unit,
    onMergeTask: (targetId: String, request: WorkspaceMergeRequest, onDone: () -> Unit) -> Unit,
    onDismissMutationFeedback: () -> Unit,
    onToggleDecisionItem: (String) -> Unit,
    onToggleDecisionGroup: (List<String>) -> Unit,
    onSubmitDecisionBatch: (option: String?, reply: String?) -> Unit,
    onQuickDecisionOption: (WorkspacePendingDecision, String) -> Unit,
    onDismissDecisionReceipt: () -> Unit,
    modifier: Modifier = Modifier,
    initialFilterSheetOpen: Boolean = false,
    initialOrganizingTask: WorkspaceTaskCard? = null,
    initialOrganizeTool: OrganizeTool = OrganizeTool.Direction,
) {
    var filterSheetOpen by remember(initialFilterSheetOpen) { mutableStateOf(initialFilterSheetOpen) }
    var organizingTask by remember(initialOrganizingTask) { mutableStateOf(initialOrganizingTask) }
    var collapsedSections by remember { mutableStateOf<Set<String>>(emptySet()) }

    val openCardsById = remember(state.effectiveBoard, state.taskSummaries, state.directions) {
        state.effectiveBoard?.let { board ->
            TaskWorkspaceProjection.buildOpenTaskCards(board, state.taskSummaries, state.directions)
        } ?: LinkedHashMap()
    }
    val directionOptions = remember(state.effectiveBoard, state.directions) {
        TaskWorkspaceProjection.buildDirectionOptions(state.effectiveBoard, state.directions)
    }
    val repositoryOptions = remember(state.effectiveBoard, state.repositories) {
        TaskWorkspaceProjection.buildRepositoryOptions(state.effectiveBoard, state.repositories)
    }

    val isHardUnavailable = !active || (state.boardOutcome is TaskWorkspaceOutcome.Unavailable && state.effectiveBoard == null)
    val isHardOffline = active && state.boardOutcome is TaskWorkspaceOutcome.Offline && state.effectiveBoard == null

    JListPage(
        title = stringResource(R.string.task_workspace_title),
        onBack = onBack,
        largeTitle = false,
        refreshing = state.boardRefreshing,
        onRefresh = if (active) onRefresh else null,
        modifier = modifier.testTag("task-workspace-screen"),
        actions = {
            if (!isHardUnavailable && !isHardOffline) {
                if (state.tab == WorkspaceTab.Board) {
                    JIconButton(
                        icon = if (state.activeFilterCount > 0) PersonaIcons.filterActive else PersonaIcons.filter,
                        contentDescription = stringResource(R.string.task_workspace_filters),
                        onClick = { filterSheetOpen = true },
                        selected = state.activeFilterCount > 0,
                        modifier = Modifier.testTag("task-workspace-filters-btn"),
                    )
                }
                JIconButton(
                    icon = PersonaIcons.retry,
                    contentDescription = stringResource(R.string.task_workspace_refresh),
                    onClick = onRefresh,
                    modifier = Modifier.testTag("task-workspace-refresh-btn"),
                )
            }
        },
    ) {
        if (isHardUnavailable) {
            item(key = "tw-unavailable") {
                JEmptyState(
                    title = stringResource(R.string.task_workspace_unavailable_title),
                    description = stringResource(R.string.task_workspace_unavailable_body),
                    icon = PersonaIcons.workflow,
                    action = if (active) {
                        {
                            JButton(
                                text = stringResource(R.string.task_workspace_retry),
                                onClick = onRefresh,
                                kind = JButtonKind.Secondary,
                                size = JButtonSize.Medium,
                            )
                        }
                    } else null,
                    modifier = Modifier.testTag("task-workspace-unavailable"),
                )
            }
            return@JListPage
        }
        if (isHardOffline) {
            item(key = "tw-offline") {
                JEmptyState(
                    title = stringResource(R.string.task_workspace_offline_title),
                    description = stringResource(R.string.task_workspace_offline_body),
                    icon = PersonaIcons.offline,
                    action = {
                        JButton(
                            text = stringResource(R.string.task_workspace_retry),
                            onClick = onRefresh,
                            kind = JButtonKind.Secondary,
                            size = JButtonSize.Medium,
                        )
                    },
                    modifier = Modifier.testTag("task-workspace-offline"),
                )
            }
            return@JListPage
        }

        item(key = "tw-tabs") {
            WorkspaceTabStrip(
                selected = state.tab,
                decisionsCount = state.pendingDecisionsBadge,
                governanceAlerts = state.governanceAlertBadge,
                onSelect = onSelectTab,
            )
        }

        if (state.mutationConflict != null) {
            item(key = "tw-conflict") {
                Spacer(Modifier.height(Tokens.Space.s))
                JNotice(
                    title = stringResource(R.string.task_workspace_conflict_title),
                    text = state.mutationConflict.takeIf { it.isNotBlank() }
                        ?: stringResource(R.string.task_workspace_conflict_body),
                    status = Status.NeedsYou,
                    icon = PersonaIcons.error,
                    actionLabel = stringResource(R.string.task_workspace_refresh),
                    onAction = {
                        onDismissMutationFeedback()
                        onRefresh()
                    },
                    modifier = Modifier.testTag("task-workspace-conflict-banner"),
                )
            }
        }

        if (state.mutationError != null) {
            item(key = "tw-mutation-error") {
                Spacer(Modifier.height(Tokens.Space.s))
                JNotice(
                    text = state.mutationError.takeIf { it.isNotBlank() }
                        ?: stringResource(R.string.task_workspace_load_error_body),
                    status = Status.Error,
                    icon = PersonaIcons.error,
                    actionLabel = stringResource(R.string.task_workspace_dismiss),
                    onAction = onDismissMutationFeedback,
                    inlineAction = true,
                    modifier = Modifier.testTag("task-workspace-mutation-error"),
                )
            }
        }

        when (state.tab) {
            WorkspaceTab.Board -> {
                if (state.boardLoading && state.effectiveBoard == null) {
                    item(key = "tw-board-loading") {
                        JLoading(text = stringResource(R.string.task_workspace_loading))
                    }
                } else if (state.effectiveBoard == null && state.boardOutcome is TaskWorkspaceOutcome.Failed) {
                    item(key = "tw-board-failed") {
                        Spacer(Modifier.height(Tokens.Space.m))
                        JNotice(
                            title = stringResource(R.string.task_workspace_load_error_title),
                            text = state.boardOutcome.message?.takeIf { it.isNotBlank() }
                                ?: stringResource(R.string.task_workspace_load_error_body),
                            status = Status.Error,
                            icon = PersonaIcons.error,
                            actionLabel = stringResource(R.string.task_workspace_retry),
                            onAction = onRefresh,
                            modifier = Modifier.testTag("task-workspace-board-error"),
                        )
                    }
                } else {
                    taskWorkspaceBoardItems(
                        state = state,
                        openCardsById = openCardsById,
                        directionOptions = directionOptions,
                        repositoryOptions = repositoryOptions,
                        collapsedSections = collapsedSections,
                        onToggleSection = { sectionId ->
                            collapsedSections = if (sectionId in collapsedSections) {
                                collapsedSections - sectionId
                            } else {
                                collapsedSections + sectionId
                            }
                        },
                        onSelectGrouping = onSelectGrouping,
                        onUpdateSearch = onUpdateSearch,
                        onOpenFilters = { filterSheetOpen = true },
                        onSelectDirection = onSelectDirection,
                        onToggleRepository = onToggleRepository,
                        onSetStaleOnly = onSetStaleOnly,
                        onClearFilters = onClearFilters,
                        onOpenTask = onOpenTask,
                        onOrganizeTask = { card ->
                            onDismissMutationFeedback()
                            organizingTask = card
                            onLoadHierarchy(card.id)
                        },
                        onToggleHistory = onToggleHistory,
                        onSelectHistoryStatus = onSelectHistoryStatus,
                        onLoadMoreHistory = onLoadMoreHistory,
                        onRetryHistory = onRetryHistory,
                        onRetryBoard = onRefresh,
                    )
                }
            }
            WorkspaceTab.Decisions -> {
                taskWorkspaceDecisionsItems(
                    state = state,
                    onRefresh = onRefresh,
                    onOpenTask = onOpenTask,
                    onToggleItem = onToggleDecisionItem,
                    onToggleGroup = onToggleDecisionGroup,
                    onSubmitBatch = onSubmitDecisionBatch,
                    onQuickOption = onQuickDecisionOption,
                    onDismissReceipt = onDismissDecisionReceipt,
                )
            }
            WorkspaceTab.Governance -> {
                taskWorkspaceGovernanceItems(
                    state = state,
                    onRefresh = onRefresh,
                    onOpenTask = onOpenTask,
                )
            }
        }
    }

    if (filterSheetOpen) {
        TaskWorkspaceFilterSheet(
            directions = directionOptions,
            repositories = repositoryOptions,
            selectedDirectionId = state.selectedDirectionId,
            selectedRepositoryIds = state.selectedRepositoryIds,
            staleOnly = state.staleOnly,
            onSelectDirection = onSelectDirection,
            onToggleRepository = onToggleRepository,
            onSetStaleOnly = onSetStaleOnly,
            onClearAll = {
                onClearFilters()
                filterSheetOpen = false
            },
            onDismiss = { filterSheetOpen = false },
        )
    }

    val target = organizingTask
    if (target != null) {
        TaskWorkspaceOrganizeSheet(
            task = target,
            state = state,
            directions = directionOptions,
            candidateTasks = openCardsById.values.filter { it.id != target.id },
            initialTool = initialOrganizeTool,
            onMoveDirection = { directionId, includeChildren ->
                onReorganizeTask(target.id, directionId, includeChildren) {
                    organizingTask = null
                }
            },
            onSetParent = { parentId ->
                onSetParent(target.id, parentId) {
                    organizingTask = null
                }
            },
            onDetachParent = {
                onDetachParent(target.id) {
                    organizingTask = null
                }
            },
            onSplit = { request ->
                onSplitTask(target.id, request) {
                    organizingTask = null
                }
            },
            onMerge = { request ->
                onMergeTask(target.id, request) {
                    organizingTask = null
                }
            },
            onRefreshConflict = {
                onDismissMutationFeedback()
                onRefresh()
                onLoadHierarchy(target.id)
            },
            onDismiss = {
                onDismissMutationFeedback()
                organizingTask = null
            },
        )
    }
}

@Composable
private fun WorkspaceTabStrip(
    selected: WorkspaceTab,
    decisionsCount: Int,
    governanceAlerts: Int,
    onSelect: (WorkspaceTab) -> Unit,
) {
    val segments = listOf(
        JSegment(label = stringResource(R.string.task_workspace_tab_board)),
        JSegment(
            label = stringResource(R.string.task_workspace_tab_decisions),
            count = decisionsCount.takeIf { it > 0 },
            countTone = if (decisionsCount > 0) Status.NeedsYou else null,
        ),
        JSegment(
            label = stringResource(R.string.task_workspace_tab_governance),
            count = governanceAlerts.takeIf { it > 0 },
            countTone = if (governanceAlerts > 0) Status.Error else null,
        ),
    )
    JSegmented(
        options = segments,
        selected = WorkspaceTabOrder.indexOf(selected).coerceAtLeast(0),
        onSelect = { idx -> onSelect(WorkspaceTabOrder[idx]) },
        compact = true,
        modifier = Modifier
            .fillMaxWidth()
            .testTag("task-workspace-tab-strip"),
    )
}

internal fun bucketLabelRes(key: TodoBoardSectionKey): Int = when (key) {
    TodoBoardSectionKey.NeedsYou -> R.string.task_workspace_bucket_needs_you
    TodoBoardSectionKey.CanWait -> R.string.task_workspace_bucket_can_wait
    TodoBoardSectionKey.InProgress -> R.string.task_workspace_bucket_in_progress
    TodoBoardSectionKey.PendingReview -> R.string.task_workspace_bucket_pending_review
    TodoBoardSectionKey.Waiting -> R.string.task_workspace_bucket_waiting
    TodoBoardSectionKey.Todo -> R.string.task_workspace_bucket_todo
    TodoBoardSectionKey.Someday -> R.string.task_workspace_bucket_someday
    TodoBoardSectionKey.Done -> R.string.task_workspace_bucket_done
    TodoBoardSectionKey.Cancelled -> R.string.task_workspace_bucket_cancelled
    is TodoBoardSectionKey.Unknown -> R.string.task_workspace_bucket_other
}

internal fun bucketStatus(key: TodoBoardSectionKey): Status = when (key) {
    TodoBoardSectionKey.NeedsYou -> Status.NeedsYou
    TodoBoardSectionKey.InProgress -> Status.Working
    TodoBoardSectionKey.PendingReview -> Status.Unread
    TodoBoardSectionKey.Waiting, TodoBoardSectionKey.CanWait -> Status.Waiting
    TodoBoardSectionKey.Todo, TodoBoardSectionKey.Someday -> Status.Idle
    TodoBoardSectionKey.Done, TodoBoardSectionKey.Cancelled -> Status.Muted
    is TodoBoardSectionKey.Unknown -> Status.Unknown
}

private fun readGroupingPref(context: Context): WorkspaceGrouping {
    return try {
        val prefs = context.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
        WorkspaceGrouping.parse(prefs.getString(PREF_GROUPING, null))
    } catch (_: RuntimeException) {
        WorkspaceGrouping.Direction
    }
}

private fun writeGroupingPref(context: Context, grouping: WorkspaceGrouping) {
    try {
        context.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
            .edit()
            .putString(PREF_GROUPING, grouping.storageKey)
            .apply()
    } catch (_: RuntimeException) {
        // Ignore storage write failure in restricted test environments.
    }
}
