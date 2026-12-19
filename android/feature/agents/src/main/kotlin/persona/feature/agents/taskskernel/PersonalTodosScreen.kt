package persona.feature.agents.taskskernel

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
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
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.style.TextOverflow
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import java.time.LocalDate
import kotlinx.coroutines.launch
import persona.core.contracts.SessionKey
import persona.core.contracts.api.PersonalTodoItem
import persona.core.contracts.api.PersonalTodoPage
import persona.core.contracts.api.PersonalTodoPriority
import persona.core.contracts.api.TaskAddress
import persona.core.contracts.generated.TodoBoardDueKey
import persona.core.contracts.generated.TodoID
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JAction
import persona.core.designsystem.JActionSheet
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCheckbox
import persona.core.designsystem.JDialog
import persona.core.designsystem.JEmptyState
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JListPage
import persona.core.designsystem.JLoading
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRow
import persona.core.designsystem.JSearchField
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JSegment
import persona.core.designsystem.JSegmented
import persona.core.designsystem.JTag
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.LocalIsSidebarRoot
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.domain.tasks.CalendarMode
import persona.core.domain.tasks.TaskLoadState
import persona.feature.agents.R

private val PersonalFilterOrder = listOf(
    PersonalTodoFilter.Active,
    PersonalTodoFilter.Someday,
    PersonalTodoFilter.Done,
)

/** Personal To-dos list & calendar view backed exclusively by [PersonalTodosController] and [persona.core.domain.tasks.PersonalTodosStore]. */
@Composable
fun PersonalTodosScreen(
    controller: PersonalTodosController,
    canDelegateToCore: Boolean,
    onOpenTodo: (TodoID) -> Unit,
    onOpenCoreTasks: () -> Unit,
    onOpenCoreTask: (TaskAddress) -> Unit,
    onOpenSession: (SessionKey) -> Unit,
    onBack: (() -> Unit)?,
    modifier: Modifier = Modifier,
) {
    val listRead by controller.store.list.collectAsStateWithLifecycle()
    val calendarRead by controller.store.calendar.collectAsStateWithLifecycle()
    val busy by controller.busy.collectAsStateWithLifecycle()
    var viewMode by rememberSaveable { mutableStateOf(PersonalTodosViewMode.List) }
    var filter by rememberSaveable { mutableStateOf(PersonalTodoFilter.Active) }
    var query by rememberSaveable { mutableStateOf("") }
    var calendarMode by rememberSaveable { mutableStateOf(CalendarMode.Week) }
    var calendarAnchorText by rememberSaveable { mutableStateOf(LocalDate.now().toString()) }
    var calendarShowDone by rememberSaveable { mutableStateOf(false) }
    var editorOpen by remember { mutableStateOf(false) }
    var editorItem by remember { mutableStateOf<PersonalTodoItem?>(null) }
    var editorInitialDue by remember { mutableStateOf<LocalDate?>(null) }
    var sheetItem by remember { mutableStateOf<PersonalTodoItem?>(null) }
    var somedayItem by remember { mutableStateOf<PersonalTodoItem?>(null) }
    var handoffItem by remember { mutableStateOf<PersonalTodoItem?>(null) }
    var deleteItem by remember { mutableStateOf<PersonalTodoItem?>(null) }
    var actionError by remember { mutableStateOf<String?>(null) }
    val scope = rememberCoroutineScope()
    val feedback = LocalAppFeedback.current
    val fallbackError = stringResource(R.string.agents_tasks_kernel_action_failed)
    val calendarAnchor = remember(calendarAnchorText) {
        runCatching { LocalDate.parse(calendarAnchorText) }.getOrElse { LocalDate.now() }
    }

    LaunchedEffect(controller, canDelegateToCore) {
        controller.canDelegateToCore = canDelegateToCore
        if (controller.store.list.value.load is TaskLoadState.Idle) {
            controller.refreshList()
        }
    }
    LaunchedEffect(controller, viewMode, calendarMode, calendarAnchor, calendarShowDone) {
        if (viewMode == PersonalTodosViewMode.Calendar) {
            controller.loadCalendar(calendarMode, calendarAnchor, calendarShowDone)
        }
    }

    val savedToast = stringResource(R.string.agents_tasks_kernel_saved_toast)
    val delegatedToast = stringResource(R.string.agents_tasks_kernel_delegated_toast)
    val handoffToast = stringResource(R.string.agents_tasks_kernel_handoff_sent_toast)
    val deletedToast = stringResource(R.string.agents_tasks_kernel_deleted_toast)

    fun runAction(toast: String? = null, block: suspend () -> Result<*>) {
        actionError = null
        scope.launch {
            block().onSuccess {
                toast?.let { feedback?.notice(it, FeedbackStyle.Success) }
            }.onFailure { error ->
                actionError = error.message?.takeIf(String::isNotBlank) ?: fallbackError
            }
        }
    }

    val refreshing = if (viewMode == PersonalTodosViewMode.List) {
        listRead.load is TaskLoadState.Loading && listRead.value != null
    } else {
        calendarRead.load is TaskLoadState.Loading && calendarRead.value != null
    }

    JListPage(
        title = stringResource(R.string.agents_tasks_kernel_personal_title),
        modifier = modifier.testTag("personal-todos-screen"),
        onBack = if (LocalIsSidebarRoot.current) null else onBack,
        refreshing = refreshing,
        onRefresh = {
            scope.launch {
                if (viewMode == PersonalTodosViewMode.List) controller.refreshList()
                else controller.loadCalendar(calendarMode, calendarAnchor, calendarShowDone)
            }
        },
        actions = {
            JIconButton(
                icon = PersonaIcons.taskPlan,
                contentDescription = stringResource(R.string.agents_tasks_kernel_title),
                onClick = onOpenCoreTasks,
                modifier = Modifier.testTag("personal-open-core-tasks"),
            )
            JIconButton(
                icon = PersonaIcons.add,
                contentDescription = stringResource(R.string.agents_tasks_kernel_personal_new),
                onClick = {
                    editorItem = null
                    editorInitialDue = null
                    editorOpen = true
                },
                modifier = Modifier.testTag("personal-todos-add"),
            )
        },
    ) {
        item(key = "personal-view-mode") {
            JSegmented(
                options = listOf(
                    JSegment(stringResource(R.string.agents_tasks_kernel_view_list)),
                    JSegment(stringResource(R.string.agents_tasks_kernel_view_calendar)),
                ),
                selected = if (viewMode == PersonalTodosViewMode.List) 0 else 1,
                onSelect = { idx ->
                    viewMode = if (idx == 0) PersonalTodosViewMode.List else PersonalTodosViewMode.Calendar
                },
                compact = true,
                modifier = Modifier.fillMaxWidth().testTag("personal-view-switcher"),
            )
        }
        actionError?.let { error ->
            item(key = "personal-action-error") {
                Spacer(Modifier.height(Tokens.Space.s))
                JNotice(text = error, status = Status.NeedsYou, icon = PersonaIcons.error)
            }
        }
        if (viewMode == PersonalTodosViewMode.Calendar) {
            item(key = "personal-calendar-controls") {
                Spacer(Modifier.height(Tokens.Space.s))
                PersonalTodosCalendarControls(
                    mode = calendarMode,
                    anchor = calendarAnchor,
                    showDone = calendarShowDone,
                    onModeChange = { calendarMode = it },
                    onAnchorChange = { calendarAnchorText = it.toString() },
                    onToggleShowDone = { calendarShowDone = !calendarShowDone },
                )
            }
            personalTodosCalendarBody(
                load = calendarRead.load,
                anchor = calendarAnchor,
                onOpenTodo = onOpenTodo,
                onRetry = { scope.launch { controller.loadCalendar(calendarMode, calendarAnchor, calendarShowDone) } },
                onCreateForDate = { date ->
                    editorItem = null
                    editorInitialDue = date
                    editorOpen = true
                },
            )
        } else {
            item(key = "personal-list-filters") {
                Spacer(Modifier.height(Tokens.Space.s))
                val counts = remember(listRead.value) {
                    listRead.value?.items?.let(TasksKernelFormat::personalCounts)
                }
                JSegmented(
                    options = PersonalFilterOrder.map { option ->
                        val count = counts?.let { c ->
                            when (option) {
                                PersonalTodoFilter.Active -> c.active
                                PersonalTodoFilter.Someday -> c.someday
                                PersonalTodoFilter.Done -> c.done
                            }
                        }
                        JSegment(
                            label = stringResource(TasksKernelFormat.personalFilterLabelRes(option)),
                            count = count,
                        )
                    },
                    selected = PersonalFilterOrder.indexOf(filter).coerceAtLeast(0),
                    onSelect = { idx -> filter = PersonalFilterOrder[idx] },
                    compact = true,
                    modifier = Modifier.fillMaxWidth().testTag("personal-filter-strip"),
                )
            }
            item(key = "personal-list-search") {
                Spacer(Modifier.height(Tokens.Space.s))
                JSearchField(
                    query = query,
                    onQueryChange = { query = it },
                    placeholder = stringResource(R.string.agents_tasks_kernel_personal_search_placeholder),
                    modifier = Modifier.fillMaxWidth().testTag("personal-search"),
                )
            }
            personalTodosListBody(
                load = listRead.load,
                filter = filter,
                query = query,
                busy = busy,
                onToggleDone = { item -> runAction { controller.toggleDone(item) } },
                onOpenTodo = onOpenTodo,
                onLongPress = { item -> sheetItem = item },
                onRefresh = { scope.launch { controller.refreshList() } },
                onClearSearch = { query = "" },
                onCreate = {
                    editorItem = null
                    editorInitialDue = null
                    editorOpen = true
                },
            )
        }
    }

    sheetItem?.let { item ->
        PersonalTodoQuickActionSheet(
            item = item,
            canDelegateToCore = canDelegateToCore,
            onDismiss = { sheetItem = null },
            onToggleDone = { runAction { controller.toggleDone(item) } },
            onEdit = {
                editorItem = item
                editorInitialDue = null
                editorOpen = true
            },
            onToggleSomeday = {
                if (TasksKernelFormat.isPersonalSomeday(item)) {
                    runAction(savedToast) { controller.setSomeday(item.id, false) }
                } else {
                    somedayItem = item
                }
            },
            onRestore = { runAction(savedToast) { controller.restore(item.id) } },
            onDelegate = {
                actionError = null
                scope.launch {
                    controller.delegateToCore(item.id).onSuccess { address ->
                        feedback?.notice(delegatedToast, FeedbackStyle.Success)
                        onOpenCoreTask(address)
                    }.onFailure { error ->
                        actionError = error.message?.takeIf(String::isNotBlank) ?: fallbackError
                    }
                }
            },
            onHandoff = { handoffItem = item },
            onDelete = { deleteItem = item },
        )
    }
    if (editorOpen) {
        PersonalTodoEditorSheet(
            controller = controller,
            existing = editorItem,
            initialDueDate = editorInitialDue,
            onDismiss = { editorOpen = false },
            onSaved = {
                editorOpen = false
                feedback?.notice(savedToast, FeedbackStyle.Success)
                if (viewMode == PersonalTodosViewMode.Calendar) {
                    scope.launch { controller.loadCalendar(calendarMode, calendarAnchor, calendarShowDone) }
                }
            },
        )
    }
    somedayItem?.let { item ->
        PersonalTodoSomedaySheet(
            item = item,
            controller = controller,
            onDismiss = { somedayItem = null },
            onSaved = {
                somedayItem = null
                feedback?.notice(savedToast, FeedbackStyle.Success)
                if (viewMode == PersonalTodosViewMode.Calendar) {
                    scope.launch { controller.loadCalendar(calendarMode, calendarAnchor, calendarShowDone) }
                }
            },
        )
    }
    handoffItem?.let { item ->
        PersonalTodoHandoffSheet(
            item = item,
            controller = controller,
            onDismiss = { handoffItem = null },
            onCompleted = { receipt ->
                handoffItem = null
                feedback?.notice(handoffToast, FeedbackStyle.Success)
                onOpenSession(SessionKey(receipt.session.machineId.raw, receipt.session.sessionId.raw))
            },
        )
    }
    deleteItem?.let { target ->
        JDialog(
            onDismiss = { if (!busy) deleteItem = null },
            title = stringResource(R.string.agents_tasks_kernel_personal_delete_title),
            text = stringResource(R.string.agents_tasks_kernel_personal_delete_body),
            destructive = true,
            confirmLoading = busy,
            confirm = stringResource(R.string.agents_tasks_kernel_delete_action) to {
                scope.launch {
                    controller.delete(target.id).onSuccess {
                        deleteItem = null
                        feedback?.notice(deletedToast, FeedbackStyle.Info)
                    }.onFailure { error ->
                        deleteItem = null
                        actionError = error.message?.takeIf(String::isNotBlank) ?: fallbackError
                    }
                }
            },
        )
    }
}

private fun LazyListScope.personalTodosListBody(
    load: TaskLoadState<PersonalTodoPage>,
    filter: PersonalTodoFilter,
    query: String,
    busy: Boolean,
    onToggleDone: (PersonalTodoItem) -> Unit,
    onOpenTodo: (TodoID) -> Unit,
    onLongPress: (PersonalTodoItem) -> Unit,
    onRefresh: () -> Unit,
    onClearSearch: () -> Unit,
    onCreate: () -> Unit,
) {
    val page = load.value
    if (page == null) {
        when (load) {
            TaskLoadState.Idle, is TaskLoadState.Loading -> item(key = "personal-loading") {
                JLoading(text = stringResource(R.string.agents_tasks_kernel_loading))
            }
            is TaskLoadState.Failed -> item(key = "personal-error") {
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
    val words = query.trim()
    val inFilter = TasksKernelFormat.filteredPersonalItems(page.items, filter)
    val visible = if (words.isEmpty()) inFilter else inFilter.filter { TasksKernelFormat.personalItemMatches(it, words) }
    if (visible.isEmpty()) {
        item(key = "personal-empty") {
            if (words.isNotEmpty()) {
                JEmptyState(
                    title = stringResource(R.string.agents_tasks_kernel_search_empty_title, words),
                    description = stringResource(R.string.agents_tasks_kernel_personal_search_empty_body),
                    icon = PersonaIcons.search,
                    action = {
                        JButton(
                            text = stringResource(R.string.agents_tasks_kernel_clear_search),
                            onClick = onClearSearch,
                            kind = JButtonKind.Secondary,
                            size = JButtonSize.Medium,
                        )
                    },
                )
            } else {
                val (titleRes, bodyRes) = when (filter) {
                    PersonalTodoFilter.Active -> R.string.agents_tasks_kernel_personal_empty_active_title to R.string.agents_tasks_kernel_personal_empty_active_body
                    PersonalTodoFilter.Someday -> R.string.agents_tasks_kernel_personal_empty_someday_title to R.string.agents_tasks_kernel_personal_empty_someday_body
                    PersonalTodoFilter.Done -> R.string.agents_tasks_kernel_personal_empty_done_title to R.string.agents_tasks_kernel_personal_empty_done_body
                }
                JEmptyState(
                    title = stringResource(titleRes),
                    description = stringResource(bodyRes),
                    icon = PersonaIcons.todo,
                    action = if (filter == PersonalTodoFilter.Active) {
                        {
                            JButton(
                                text = stringResource(R.string.agents_tasks_kernel_personal_new),
                                onClick = onCreate,
                                kind = JButtonKind.Primary,
                                size = JButtonSize.Medium,
                            )
                        }
                    } else null,
                )
            }
        }
        return
    }
    if (filter == PersonalTodoFilter.Active) {
        val sections = TasksKernelFormat.personalDueSections(page, visible, narrowed = words.isNotEmpty())
        if (sections.isNotEmpty()) {
            val bucketedIds = sections.flatMap { it.items }.map { it.id }.toSet()
            sections.forEach { section ->
                item(key = "personal-due-header-${section.key.raw}") {
                    JSectionHeader(
                        title = stringResource(TasksKernelFormat.dueSectionLabelRes(section.key)),
                        count = section.count,
                        countTone = if (section.key == TodoBoardDueKey.Overdue) Status.NeedsYou else null,
                    )
                }
                section.items.forEachIndexed { idx, item ->
                    item(key = "personal-due-${section.key.raw}-${item.id.raw}") {
                        JGroupItem(GroupPosition.of(idx, section.items.size)) {
                            PersonalTodoRow(
                                item = item,
                                overdue = section.key == TodoBoardDueKey.Overdue,
                                enabled = !busy,
                                onToggleDone = { onToggleDone(item) },
                                onClick = { onOpenTodo(item.id) },
                                onLongClick = { onLongPress(item) },
                            )
                        }
                    }
                }
            }
            val rest = visible.filterNot { it.id in bucketedIds }
            if (rest.isNotEmpty()) {
                item(key = "personal-unscheduled-header") {
                    JSectionHeader(
                        title = stringResource(R.string.agents_tasks_kernel_due_unscheduled),
                        count = rest.size,
                    )
                }
                rest.forEachIndexed { idx, item ->
                    item(key = "personal-rest-${item.id.raw}") {
                        JGroupItem(GroupPosition.of(idx, rest.size)) {
                            PersonalTodoRow(
                                item = item,
                                overdue = false,
                                enabled = !busy,
                                onToggleDone = { onToggleDone(item) },
                                onClick = { onOpenTodo(item.id) },
                                onLongClick = { onLongPress(item) },
                            )
                        }
                    }
                }
            }
            return
        }
    }
    item(key = "personal-list-gap") { Spacer(Modifier.height(Tokens.Space.m)) }
    visible.forEachIndexed { idx, item ->
        item(key = "personal-item-${item.id.raw}") {
            JGroupItem(GroupPosition.of(idx, visible.size)) {
                PersonalTodoRow(
                    item = item,
                    overdue = false,
                    enabled = !busy,
                    onToggleDone = { onToggleDone(item) },
                    onClick = { onOpenTodo(item.id) },
                    onLongClick = { onLongPress(item) },
                )
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun PersonalTodoRow(
    item: PersonalTodoItem,
    overdue: Boolean,
    enabled: Boolean,
    onToggleDone: () -> Unit,
    onClick: () -> Unit,
    onLongClick: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val done = item.doneAt != null
    val dueBadge = TasksKernelFormat.personalDueBadge(item)
    val doneSteps = item.checklist.count { it.done }
    val hasTags = !dueBadge.isNullOrBlank() ||
        item.priority == PersonalTodoPriority.High ||
        !item.section.isNullOrBlank() ||
        item.checklist.isNotEmpty() ||
        item.linkedTasks.isNotEmpty() ||
        item.scheduleOnly
    JRow(
        onClick = onClick,
        onLongClick = onLongClick,
        chevron = true,
        modifier = Modifier.testTag("personal-todo-row-${item.id.raw}"),
    ) {
        Row(
            Modifier.weight(1f),
            verticalAlignment = if (hasTags) Alignment.Top else Alignment.CenterVertically,
        ) {
            JCheckbox(
                checked = done,
                onCheckedChange = if (item.scheduleOnly) null else { _ -> onToggleDone() },
                enabled = enabled && !item.scheduleOnly,
                modifier = Modifier.testTag("personal-todo-check-${item.id.raw}"),
            )
            Spacer(Modifier.width(Tokens.Space.s))
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                Text(
                    text = item.title,
                    style = PersonaTheme.type.body.copy(
                        textDecoration = if (done) TextDecoration.LineThrough else TextDecoration.None,
                    ),
                    color = if (done) palette.ink3 else palette.ink,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
                if (hasTags) {
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    ) {
                        if (!dueBadge.isNullOrBlank()) {
                            JTag(text = dueBadge, status = if (overdue && !done) Status.Error else null)
                        }
                        if (item.priority == PersonalTodoPriority.High) {
                            JTag(text = stringResource(R.string.agents_tasks_kernel_priority_high), status = Status.NeedsYou)
                        }
                        item.section?.takeIf(String::isNotBlank)?.let { section ->
                            JTag(text = section)
                        }
                        if (item.checklist.isNotEmpty()) {
                            JTag(text = stringResource(R.string.agents_tasks_kernel_checklist_progress, doneSteps, item.checklist.size))
                        }
                        if (item.linkedTasks.isNotEmpty()) {
                            JTag(
                                text = stringResource(R.string.agents_tasks_kernel_linked_tasks_count, item.linkedTasks.size),
                                status = Status.Working,
                            )
                        }
                        if (item.scheduleOnly) {
                            JTag(text = stringResource(R.string.agents_tasks_kernel_schedule_only_tag))
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun PersonalTodoQuickActionSheet(
    item: PersonalTodoItem,
    canDelegateToCore: Boolean,
    onDismiss: () -> Unit,
    onToggleDone: () -> Unit,
    onEdit: () -> Unit,
    onToggleSomeday: () -> Unit,
    onRestore: () -> Unit,
    onDelegate: () -> Unit,
    onHandoff: () -> Unit,
    onDelete: () -> Unit,
) {
    val isDone = item.doneAt != null
    val isSomeday = TasksKernelFormat.isPersonalSomeday(item)
    val actions = buildList {
        if (!item.scheduleOnly) {
            add(
                JAction(
                    label = stringResource(if (isDone) R.string.agents_tasks_kernel_reopen else R.string.agents_tasks_kernel_complete),
                    icon = if (isDone) PersonaIcons.retry else PersonaIcons.done,
                    onClick = onToggleDone,
                ),
            )
        }
        add(JAction(stringResource(R.string.agents_tasks_kernel_edit_action), PersonaIcons.edit, onClick = onEdit))
        if (!isDone) {
            add(
                JAction(
                    label = stringResource(
                        if (isSomeday) R.string.agents_tasks_kernel_clear_someday
                        else R.string.agents_tasks_kernel_mark_someday,
                    ),
                    icon = PersonaIcons.someday,
                    onClick = onToggleSomeday,
                ),
            )
        }
        if (isDone || isSomeday) {
            add(
                JAction(
                    label = stringResource(R.string.agents_tasks_kernel_restore_action),
                    icon = PersonaIcons.unarchive,
                    onClick = onRestore,
                ),
            )
        }
        if (canDelegateToCore && !item.scheduleOnly) {
            add(
                JAction(
                    label = stringResource(R.string.agents_tasks_kernel_delegate_action),
                    icon = PersonaIcons.taskPlan,
                    onClick = onDelegate,
                ),
            )
        }
        add(
            JAction(
                label = stringResource(R.string.agents_tasks_kernel_handoff_action),
                icon = PersonaIcons.handToAI,
                onClick = onHandoff,
            ),
        )
        add(
            JAction(
                label = stringResource(R.string.agents_tasks_kernel_personal_delete_title),
                icon = PersonaIcons.delete,
                destructive = true,
                separatorBefore = true,
                onClick = onDelete,
            ),
        )
    }
    JActionSheet(actions = actions, onDismiss = onDismiss, title = item.title)
}
