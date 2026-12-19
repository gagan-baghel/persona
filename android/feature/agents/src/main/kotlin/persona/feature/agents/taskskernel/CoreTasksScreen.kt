package persona.feature.agents.taskskernel

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import java.util.Locale
import java.util.UUID
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import persona.core.contracts.generated.UIPlacementVisibility
import persona.core.designsystem.JAction
import persona.core.designsystem.JMenu
import persona.core.moduleapi.SecondaryAction.TaskFind
import persona.core.moduleapi.SecondaryAction.TaskOpen
import persona.core.moduleapi.SecondaryAction.TaskWorkspace
import persona.core.moduleapi.SecondaryPlacementRegion
import persona.core.moduleapi.rememberSecondaryPlacement
import persona.core.contracts.api.CoreTaskFilter
import persona.core.contracts.api.CoreTasksAccess
import persona.core.contracts.api.TaskAddress
import persona.core.contracts.generated.TaskSummary
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JEmptyState
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIcon
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JListPage
import persona.core.designsystem.JLoading
import persona.core.designsystem.JNotice
import persona.core.designsystem.JPage
import persona.core.designsystem.JRow
import persona.core.designsystem.JSearchField
import persona.core.designsystem.JSegment
import persona.core.designsystem.JSegmented
import persona.core.designsystem.JSheet
import persona.core.designsystem.JTag
import persona.core.designsystem.JTextField
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.LocalIsSidebarRoot
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.text
import persona.core.domain.tasks.CoreTasksWindow
import persona.core.domain.tasks.TaskLoadState
import persona.feature.agents.R

private val CoreFilterOrder = listOf(
    CoreTaskFilter.Active,
    CoreTaskFilter.NeedsYou,
    CoreTaskFilter.Closed,
    CoreTaskFilter.All,
)

/** Read-only screen shown when the target assistant or hub omits `tasks_contracts_v1`. */
@Composable
fun TasksUpgradeNoticeScreen(
    onBack: (() -> Unit)?,
    modifier: Modifier = Modifier,
) {
    JPage(
        title = stringResource(R.string.agents_tasks_kernel_title),
        modifier = modifier.testTag("tasks-kernel-upgrade-required"),
        onBack = if (LocalIsSidebarRoot.current) null else onBack,
    ) { padding ->
        Box(
            Modifier.fillMaxSize().padding(padding).padding(horizontal = Tokens.Space.l),
            contentAlignment = Alignment.Center,
        ) {
            JEmptyState(
                title = stringResource(R.string.agents_tasks_kernel_upgrade_title),
                description = stringResource(R.string.agents_tasks_kernel_upgrade_body),
                icon = PersonaIcons.info,
            )
        }
    }
}

/** Read-only screen shown while target manager capabilities are unknown; forbids blind writes. */
@Composable
fun TasksCapabilityUnknownScreen(
    onBack: (() -> Unit)?,
    modifier: Modifier = Modifier,
) {
    JPage(
        title = stringResource(R.string.agents_tasks_kernel_title),
        modifier = modifier.testTag("tasks-kernel-capability-unknown"),
        onBack = if (LocalIsSidebarRoot.current) null else onBack,
    ) { padding ->
        Box(
            Modifier.fillMaxSize().padding(padding).padding(horizontal = Tokens.Space.l),
            contentAlignment = Alignment.Center,
        ) {
            JLoading(text = stringResource(R.string.agents_tasks_kernel_checking_capabilities))
        }
    }
}

/** Read-only screen shown when the selected assistant is offline. */
@Composable
fun TasksAssistantOfflineScreen(
    onBack: (() -> Unit)?,
    onRetry: (() -> Unit)? = null,
    modifier: Modifier = Modifier,
) {
    JPage(
        title = stringResource(R.string.agents_tasks_kernel_title),
        modifier = modifier.testTag("tasks-kernel-offline"),
        onBack = if (LocalIsSidebarRoot.current) null else onBack,
    ) { padding ->
        Box(
            Modifier.fillMaxSize().padding(padding).padding(horizontal = Tokens.Space.l),
            contentAlignment = Alignment.Center,
        ) {
            JEmptyState(
                title = stringResource(R.string.agents_tasks_kernel_offline_title),
                description = stringResource(R.string.agents_tasks_kernel_offline_body),
                icon = PersonaIcons.offline,
                action = onRetry?.let { retry ->
                    {
                        JButton(
                            text = stringResource(persona.core.designsystem.R.string.designsystem_retry),
                            onClick = retry,
                            kind = JButtonKind.Secondary,
                            size = JButtonSize.Medium,
                        )
                    }
                },
            )
        }
    }
}

/** Core Tasks list view backed exclusively by [CoreTasksController] and [persona.core.domain.tasks.CoreTasksStore]. */
@Composable
fun CoreTasksScreen(
    controller: CoreTasksController,
    access: CoreTasksAccess,
    canSearchRemote: Boolean,
    onOpenTask: (TaskAddress) -> Unit,
    onBack: (() -> Unit)?,
    onOpenPersonalTodos: (() -> Unit)? = null,
    onOpenTaskWorkspace: (() -> Unit)? = null,
    initialCreateOpen: Boolean = false,
    selectedTask: TaskAddress? = null,
    modifier: Modifier = Modifier,
) {
    val listRead by controller.store.list.collectAsStateWithLifecycle()
    val filter by controller.filter.collectAsStateWithLifecycle()
    var query by rememberSaveable { mutableStateOf("") }
    var revealSearch by rememberSaveable { mutableStateOf(false) }
    var searchMenu by remember { mutableStateOf(false) }
    val placement = rememberSecondaryPlacement(SecondaryPlacementRegion.TasksBoard)
    val searchVisible = placement.pinned(TaskFind) || placement.more(TaskFind) && revealSearch
    val activeQuery = if (searchVisible) query else ""
    val searchLabel = stringResource(R.string.agents_tasks_kernel_search_placeholder)
    val moreLabel = stringResource(R.string.agents_tasks_kernel_task_actions)
    var createOpen by rememberSaveable { mutableStateOf(initialCreateOpen && access.canWrite) }
    val scope = rememberCoroutineScope()
    val feedback = LocalAppFeedback.current

    LaunchedEffect(controller, access.canWrite, canSearchRemote) {
        controller.canWrite = access.canWrite
        controller.canSearch = canSearchRemote
        if (controller.store.list.value.load is TaskLoadState.Idle) {
            controller.refresh()
        }
    }
    LaunchedEffect(activeQuery, canSearchRemote, controller) {
        if (!canSearchRemote) {
            controller.updateSearch(activeQuery)
            return@LaunchedEffect
        }
        if (activeQuery.isNotBlank()) delay(300)
        controller.updateSearch(activeQuery)
    }

    val refreshing = listRead.load is TaskLoadState.Loading && listRead.value != null
    val title = stringResource(R.string.agents_tasks_kernel_title)
    JListPage(
        title = title,
        modifier = modifier.testTag("core-tasks-screen"),
        onBack = if (LocalIsSidebarRoot.current) null else onBack,
        refreshing = refreshing,
        onRefresh = { scope.launch { controller.refresh() } },
        actions = {
            if (placement.more(TaskFind)) Box {
                JIconButton(PersonaIcons.moreMenu, moreLabel, { searchMenu = true })
                JMenu(searchMenu, { searchMenu = false }, listOf(JAction(searchLabel, PersonaIcons.search, checked = revealSearch) {
                    revealSearch = !revealSearch
                }))
            }
            if (onOpenPersonalTodos != null) {
                JIconButton(
                    icon = PersonaIcons.todo,
                    contentDescription = stringResource(R.string.agents_tasks_kernel_personal_title),
                    onClick = onOpenPersonalTodos,
                    modifier = Modifier.testTag("core-tasks-open-personal"),
                )
            }
            if (access.canWrite) {
                JIconButton(
                    icon = PersonaIcons.add,
                    contentDescription = stringResource(R.string.agents_tasks_kernel_new_task),
                    onClick = { createOpen = true },
                    modifier = Modifier.testTag("core-tasks-add"),
                )
            }
        },
    ) {
        if (onOpenTaskWorkspace != null && placement.shown(TaskWorkspace)) {
            item(key = "core-tasks-workspace-entry") {
                JGroupItem(GroupPosition.Single) {
                    JRow(
                        title = stringResource(R.string.agents_tasks_kernel_workspace_title),
                        leadingIcon = PersonaIcons.workflow,
                        onClick = onOpenTaskWorkspace,
                        chevron = true,
                        modifier = Modifier.testTag("core-tasks-open-workspace"),
                    )
                }
                Spacer(Modifier.height(Tokens.Space.s))
            }
        }
        item(key = "core-tasks-filters") {
            CoreTasksFilterStrip(
                selected = filter,
                window = listRead.value,
                onSelect = { next -> scope.launch { controller.selectFilter(next) } },
            )
        }
        if (searchVisible) item(key = "core-tasks-search") {
            Spacer(Modifier.height(Tokens.Space.s))
            JSearchField(
                query = query,
                onQueryChange = { query = it },
                placeholder = stringResource(R.string.agents_tasks_kernel_search_placeholder),
                modifier = Modifier.fillMaxWidth().testTag("core-tasks-search"),
            )
        }
        if (!access.canWrite) {
            item(key = "core-tasks-readonly") {
                Spacer(Modifier.height(Tokens.Space.s))
                JNotice(
                    text = stringResource(R.string.agents_tasks_kernel_readonly_notice),
                    status = Status.Idle,
                    icon = PersonaIcons.info,
                    modifier = Modifier.testTag("core-tasks-readonly-banner"),
                )
            }
        }
        coreTasksBody(
            load = listRead.load,
            filter = filter,
            query = activeQuery,
            openPlacement = placement.choice(TaskOpen),
            canWrite = access.canWrite,
            canSearchRemote = canSearchRemote,
            selectedTask = selectedTask,
            onOpenTask = onOpenTask,
            onRefresh = { scope.launch { controller.refresh() } },
            onLoadMore = { scope.launch { controller.loadNextPage() } },
            onClearSearch = { query = "" },
            onCreate = { createOpen = true },
        )
    }

    if (createOpen && access.canWrite) {
        val createdToast = stringResource(R.string.agents_tasks_kernel_created_toast)
        CoreTaskCreateSheet(
            controller = controller,
            onDismiss = { createOpen = false },
            onCreated = { address ->
                createOpen = false
                feedback?.notice(createdToast, FeedbackStyle.Success)
                onOpenTask(address)
            },
        )
    }
}

@Composable
private fun CoreTasksFilterStrip(
    selected: CoreTaskFilter,
    window: CoreTasksWindow?,
    onSelect: (CoreTaskFilter) -> Unit,
) {
    val counts = window?.counts
    val segments = CoreFilterOrder.map { option ->
        val count = counts?.let { c ->
            when (option) {
                CoreTaskFilter.Active -> c.open
                CoreTaskFilter.NeedsYou -> c.needsYou
                CoreTaskFilter.Closed -> c.closed
                CoreTaskFilter.All -> c.open + c.closed
            }
        }
        JSegment(
            label = stringResource(TasksKernelFormat.filterLabelRes(option)),
            count = count,
            countTone = if (option == CoreTaskFilter.NeedsYou) Status.NeedsYou else null,
        )
    }
    JSegmented(
        options = segments,
        selected = CoreFilterOrder.indexOf(selected).coerceAtLeast(0),
        onSelect = { idx -> onSelect(CoreFilterOrder[idx]) },
        compact = true,
        modifier = Modifier.fillMaxWidth().testTag("core-tasks-filter-strip"),
    )
}

private fun LazyListScope.coreTasksBody(
    load: TaskLoadState<CoreTasksWindow>,
    filter: CoreTaskFilter,
    query: String,
    openPlacement: UIPlacementVisibility,
    canWrite: Boolean,
    canSearchRemote: Boolean,
    selectedTask: TaskAddress?,
    onOpenTask: (TaskAddress) -> Unit,
    onRefresh: () -> Unit,
    onLoadMore: () -> Unit,
    onClearSearch: () -> Unit,
    onCreate: () -> Unit,
) {
    val window = load.value
    if (window == null) {
        when (load) {
            TaskLoadState.Idle, is TaskLoadState.Loading -> item(key = "core-tasks-loading") {
                JLoading(text = stringResource(R.string.agents_tasks_kernel_loading))
            }
            is TaskLoadState.Failed -> item(key = "core-tasks-error") {
                Spacer(Modifier.height(Tokens.Space.m))
                JNotice(
                    title = stringResource(R.string.agents_tasks_kernel_load_failed_title),
                    text = load.error.message?.takeIf(String::isNotBlank)
                        ?: stringResource(R.string.agents_tasks_kernel_load_failed_body),
                    status = Status.NeedsYou,
                    icon = PersonaIcons.error,
                    actionLabel = stringResource(persona.core.designsystem.R.string.designsystem_retry),
                    onAction = onRefresh,
                )
            }
            is TaskLoadState.Loaded -> Unit
        }
        return
    }
    if (load is TaskLoadState.Failed) {
        item(key = "core-tasks-inline-error") {
            Spacer(Modifier.height(Tokens.Space.s))
            JNotice(
                text = load.error.message?.takeIf(String::isNotBlank)
                    ?: stringResource(R.string.agents_tasks_kernel_load_failed_body),
                status = Status.NeedsYou,
                icon = PersonaIcons.error,
                actionLabel = stringResource(persona.core.designsystem.R.string.designsystem_retry),
                onAction = onRefresh,
                inlineAction = true,
            )
        }
    }
    val words = query.trim()
    val localSearch = !canSearchRemote && words.isNotEmpty()
    val rows = if (localSearch) {
        val needle = words.lowercase(Locale.ROOT)
        window.rows.filter { it.title.raw.lowercase(Locale.ROOT).contains(needle) }
    } else {
        window.rows
    }
    if (rows.isEmpty()) {
        item(key = "core-tasks-empty") {
            CoreTasksEmptyView(
                filter = filter,
                words = words,
                localSearchCount = if (localSearch) window.rows.size else null,
                canLoadMore = window.nextCursor != null,
                canWrite = canWrite,
                onClearSearch = onClearSearch,
                onLoadMore = onLoadMore,
                onCreate = onCreate,
            )
        }
        return
    }
    item(key = "core-tasks-list-gap") { Spacer(Modifier.height(Tokens.Space.m)) }
    rows.forEachIndexed { index, row ->
        val address = TaskAddress(row)
        item(key = "core-task-${row.manager.raw}-${row.id.raw}") {
            JGroupItem(GroupPosition.of(index, rows.size)) {
                CoreTaskListRow(
                    row = row,
                    openPlacement = openPlacement,
                    selected = selectedTask == address,
                    onClick = { onOpenTask(address) },
                )
            }
        }
    }
    if (localSearch) {
        item(key = "core-tasks-local-search-note") {
            Spacer(Modifier.height(Tokens.Space.xs))
            Text(
                text = stringResource(R.string.agents_tasks_kernel_search_loaded_only, window.rows.size),
                style = PersonaTheme.type.caption,
                color = PersonaTheme.palette.ink3,
                modifier = Modifier.padding(horizontal = Tokens.Space.xs).testTag("core-tasks-local-search-note"),
            )
        }
    }
    if (window.nextCursor != null) {
        item(key = "core-tasks-load-more") {
            Spacer(Modifier.height(Tokens.Space.m))
            Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.Center) {
                JButton(
                    text = stringResource(R.string.agents_tasks_kernel_load_more),
                    onClick = onLoadMore,
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Medium,
                    loading = load is TaskLoadState.Loading,
                    modifier = Modifier.testTag("core-tasks-load-more"),
                )
            }
        }
    }
}

@Composable
private fun CoreTaskListRow(
    row: TaskSummary,
    openPlacement: UIPlacementVisibility,
    selected: Boolean = false,
    onClick: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val status = TasksKernelFormat.phaseStatus(row.phase)
    val terminal = TasksKernelFormat.isTerminal(row.phase)
    val waitText = TasksKernelFormat.waitSummary(row.wait)?.text()
    val updated = TasksKernelFormat.formatTimestamp(row.updatedAt)
    val statusLabel = TasksKernelFormat.statusText(row).text()
    val direct = openPlacement == UIPlacementVisibility.Pinned
    JRow(
        onClick = onClick.takeIf { direct },
        chevron = direct,
        selected = selected,
        trailing = if (openPlacement == UIPlacementVisibility.More) ({
            var open by remember { mutableStateOf(false) }
            Box {
                JIconButton(PersonaIcons.moreMenu, stringResource(R.string.agents_tasks_kernel_task_actions), { open = true })
                JMenu(open, { open = false }, listOf(JAction(stringResource(R.string.agents_tasks_kernel_open_detail), onClick = onClick)))
            }
        }) else null,
        modifier = Modifier.testTag("core-task-row-${row.id.raw}"),
    ) {
        Row(Modifier.weight(1f), verticalAlignment = Alignment.Top) {
            JIcon(
                icon = TasksKernelFormat.phaseIcon(row.phase),
                contentDescription = null,
                tint = palette.status(status).dot,
                modifier = Modifier.padding(top = Tokens.Space.xxs),
            )
            Spacer(Modifier.width(Tokens.Space.m))
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                Text(
                    text = row.title.raw,
                    style = if (row.phase == persona.core.contracts.generated.CoreTaskPhase.NeedsYou) {
                        PersonaTheme.type.bodyStrong
                    } else {
                        PersonaTheme.type.body
                    },
                    color = if (terminal) palette.ink3 else palette.ink,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
                if (!waitText.isNullOrBlank()) {
                    Text(
                        text = waitText,
                        style = PersonaTheme.type.caption,
                        color = palette.ink2,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                ) {
                    JTag(text = statusLabel, status = status)
                    if (updated.isNotEmpty()) {
                        Text(
                            text = updated,
                            style = PersonaTheme.type.micro,
                            color = palette.ink3,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
            }
        }
    }
}

@Composable
private fun CoreTasksEmptyView(
    filter: CoreTaskFilter,
    words: String,
    localSearchCount: Int?,
    canLoadMore: Boolean,
    canWrite: Boolean,
    onClearSearch: () -> Unit,
    onLoadMore: () -> Unit,
    onCreate: () -> Unit,
) {
    if (words.isNotEmpty()) {
        val filterName = stringResource(TasksKernelFormat.filterLabelRes(filter))
        val description = if (localSearchCount != null) {
            stringResource(R.string.agents_tasks_kernel_search_empty_local, filterName, localSearchCount)
        } else {
            stringResource(R.string.agents_tasks_kernel_search_empty_remote, filterName)
        }
        JEmptyState(
            title = stringResource(R.string.agents_tasks_kernel_search_empty_title, words),
            description = description,
            icon = PersonaIcons.search,
            action = {
                Row(horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                    if (localSearchCount != null && canLoadMore) {
                        JButton(
                            text = stringResource(R.string.agents_tasks_kernel_load_more),
                            onClick = onLoadMore,
                            kind = JButtonKind.Primary,
                            size = JButtonSize.Medium,
                        )
                    }
                    JButton(
                        text = stringResource(R.string.agents_tasks_kernel_clear_search),
                        onClick = onClearSearch,
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Medium,
                    )
                }
            },
        )
        return
    }
    val (titleRes, bodyRes, icon) = when (filter) {
        CoreTaskFilter.NeedsYou -> Triple(
            R.string.agents_tasks_kernel_empty_needs_you_title,
            R.string.agents_tasks_kernel_empty_needs_you_body,
            PersonaIcons.success,
        )
        CoreTaskFilter.Closed -> Triple(
            R.string.agents_tasks_kernel_empty_closed_title,
            R.string.agents_tasks_kernel_empty_closed_body,
            PersonaIcons.todo,
        )
        CoreTaskFilter.Active -> Triple(
            R.string.agents_tasks_kernel_empty_active_title,
            R.string.agents_tasks_kernel_empty_active_body,
            PersonaIcons.taskPlan,
        )
        CoreTaskFilter.All -> Triple(
            R.string.agents_tasks_kernel_empty_all_title,
            R.string.agents_tasks_kernel_empty_active_body,
            PersonaIcons.taskPlan,
        )
    }
    JEmptyState(
        title = stringResource(titleRes),
        description = stringResource(bodyRes),
        icon = icon,
        action = if (canWrite && filter != CoreTaskFilter.Closed) {
            {
                JButton(
                    text = stringResource(R.string.agents_tasks_kernel_new_task),
                    onClick = onCreate,
                    kind = JButtonKind.Primary,
                    size = JButtonSize.Medium,
                )
            }
        } else null,
    )
}

@Composable
internal fun CoreTaskCreateSheet(
    controller: CoreTasksController,
    onDismiss: () -> Unit,
    onCreated: (TaskAddress) -> Unit,
) {
    var title by rememberSaveable { mutableStateOf("") }
    var notes by rememberSaveable { mutableStateOf("") }
    var operationId by rememberSaveable { mutableStateOf(UUID.randomUUID().toString()) }
    var submitting by remember { mutableStateOf(false) }
    var errorText by remember { mutableStateOf<String?>(null) }
    val scope = rememberCoroutineScope()
    val fallbackError = stringResource(R.string.agents_tasks_kernel_action_failed)

    JSheet(
        onDismiss = onDismiss,
        title = stringResource(R.string.agents_tasks_kernel_new_task),
        dismissible = !submitting,
        scrollable = true,
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
            errorText?.let { message ->
                JNotice(text = message, status = Status.NeedsYou, icon = PersonaIcons.error)
            }
            JTextField(
                value = title,
                onValueChange = { title = it },
                label = stringResource(R.string.agents_tasks_kernel_field_title),
                placeholder = stringResource(R.string.agents_tasks_kernel_field_title_placeholder),
                singleLine = true,
                enabled = !submitting,
                modifier = Modifier.fillMaxWidth().testTag("core-task-create-title"),
            )
            JTextField(
                value = notes,
                onValueChange = { notes = it },
                label = stringResource(R.string.agents_tasks_kernel_field_notes),
                placeholder = stringResource(R.string.agents_tasks_kernel_field_notes_placeholder),
                minLines = 3,
                maxLines = 8,
                enabled = !submitting,
                readingContent = true,
                modifier = Modifier.fillMaxWidth().testTag("core-task-create-notes"),
            )
            Row(
                Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
            ) {
                JButton(
                    text = stringResource(persona.core.designsystem.R.string.designsystem_cancel),
                    onClick = onDismiss,
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Medium,
                    enabled = !submitting,
                )
                JButton(
                    text = stringResource(R.string.agents_tasks_kernel_create),
                    onClick = {
                        if (title.isBlank() || submitting) return@JButton
                        submitting = true
                        errorText = null
                        scope.launch {
                            val result = controller.createTask(title, notes, operationId)
                            submitting = false
                            result.onSuccess(onCreated).onFailure { error ->
                                errorText = error.message?.takeIf(String::isNotBlank) ?: fallbackError
                            }
                        }
                    },
                    kind = JButtonKind.Primary,
                    size = JButtonSize.Medium,
                    enabled = title.isNotBlank() && !submitting,
                    loading = submitting,
                    modifier = Modifier.testTag("core-task-create-submit"),
                )
            }
        }
    }
}
