package persona.feature.agents.taskskernel

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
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
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.style.TextOverflow
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import kotlinx.coroutines.launch
import persona.core.contracts.SessionKey
import persona.core.contracts.api.PersonalTodoHandoff
import persona.core.contracts.api.PersonalTodoItem
import persona.core.contracts.api.PersonalTodoPriority
import persona.core.contracts.api.PersonalTodoStep
import persona.core.contracts.api.TaskAddress
import persona.core.contracts.generated.TaskManagerID
import persona.core.contracts.generated.TodoID
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JAction
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JCheckbox
import persona.core.designsystem.JDialog
import persona.core.designsystem.JEmptyState
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JListPage
import persona.core.designsystem.JLoading
import persona.core.designsystem.JMenu
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRow
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JTag
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.domain.tasks.TaskLoadState
import persona.feature.agents.R

/** Cold-read Personal To-do detail screen supporting checklist, Someday/Restore, delegation, and AI handoff. */
@Composable
fun PersonalTodoDetailScreen(
    todoId: TodoID,
    controller: PersonalTodosController,
    canDelegateToCore: Boolean,
    onBack: () -> Unit,
    onOpenCoreTask: (TaskAddress) -> Unit,
    onOpenSession: (SessionKey) -> Unit,
    modifier: Modifier = Modifier,
) {
    val detailRead by controller.store.detail.collectAsStateWithLifecycle()
    val busy by controller.busy.collectAsStateWithLifecycle()
    var menuOpen by remember { mutableStateOf(false) }
    var editOpen by remember { mutableStateOf(false) }
    var somedayOpen by remember { mutableStateOf(false) }
    var handoffOpen by remember { mutableStateOf(false) }
    var deleteOpen by remember { mutableStateOf(false) }
    var actionError by remember { mutableStateOf<String?>(null) }
    val scope = rememberCoroutineScope()
    val feedback = LocalAppFeedback.current
    val fallbackError = stringResource(R.string.agents_tasks_kernel_action_failed)

    LaunchedEffect(todoId, controller, canDelegateToCore) {
        controller.canDelegateToCore = canDelegateToCore
        controller.openDetail(todoId)
    }

    val item = detailRead.value.takeIf { detailRead.key == todoId }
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

    JListPage(
        title = item?.title ?: stringResource(R.string.agents_tasks_kernel_personal_detail_title),
        modifier = modifier.testTag("personal-todo-detail-screen"),
        onBack = onBack,
        largeTitle = false,
        refreshing = detailRead.load is TaskLoadState.Loading && item != null,
        onRefresh = { scope.launch { controller.openDetail(todoId) } },
        actions = {
            if (item != null) {
                Box {
                    JIconButton(
                        icon = PersonaIcons.moreMenu,
                        contentDescription = stringResource(R.string.agents_tasks_kernel_task_actions),
                        onClick = { menuOpen = true },
                        enabled = !busy,
                        modifier = Modifier.testTag("personal-detail-menu"),
                    )
                    PersonalTodoDetailMenu(
                        expanded = menuOpen,
                        item = item,
                        canDelegateToCore = canDelegateToCore,
                        onDismiss = { menuOpen = false },
                        onEdit = { editOpen = true },
                        onToggleSomeday = {
                            if (TasksKernelFormat.isPersonalSomeday(item)) {
                                runAction(savedToast) { controller.setSomeday(todoId, false) }
                            } else {
                                somedayOpen = true
                            }
                        },
                        onRestore = { runAction(savedToast) { controller.restore(todoId) } },
                        onDelegate = {
                            actionError = null
                            scope.launch {
                                controller.delegateToCore(todoId).onSuccess { address ->
                                    feedback?.notice(delegatedToast, FeedbackStyle.Success)
                                    onOpenCoreTask(address)
                                }.onFailure { error ->
                                    actionError = error.message?.takeIf(String::isNotBlank) ?: fallbackError
                                }
                            }
                        },
                        onHandoff = { handoffOpen = true },
                        onDelete = { deleteOpen = true },
                    )
                }
            }
        },
    ) {
        if (item == null) {
            when (val load = detailRead.load) {
                TaskLoadState.Idle, is TaskLoadState.Loading -> item(key = "personal-detail-loading") {
                    JLoading(text = stringResource(R.string.agents_tasks_kernel_detail_loading))
                }
                is TaskLoadState.Failed -> item(key = "personal-detail-failed") {
                    JEmptyState(
                        title = stringResource(R.string.agents_tasks_kernel_detail_load_failed),
                        description = load.error.message?.takeIf(String::isNotBlank)
                            ?: stringResource(R.string.agents_tasks_kernel_load_failed_body),
                        icon = PersonaIcons.error,
                        action = {
                            JButton(
                                text = stringResource(persona.core.designsystem.R.string.designsystem_retry),
                                onClick = { scope.launch { controller.openDetail(todoId) } },
                                kind = JButtonKind.Primary,
                                size = JButtonSize.Medium,
                            )
                        },
                    )
                }
                is TaskLoadState.Loaded -> Unit
            }
            return@JListPage
        }
        actionError?.let { error ->
            item(key = "personal-detail-error") {
                JNotice(text = error, status = Status.NeedsYou, icon = PersonaIcons.error)
                Spacer(Modifier.height(Tokens.Space.s))
            }
        }
        item(key = "personal-detail-header") {
            PersonalTodoDetailHeaderCard(
                item = item,
                canDelegateToCore = canDelegateToCore,
                busy = busy,
                onToggleDone = { runAction { controller.toggleDone(item) } },
                onDelegate = {
                    actionError = null
                    scope.launch {
                        controller.delegateToCore(todoId).onSuccess { address ->
                            feedback?.notice(delegatedToast, FeedbackStyle.Success)
                            onOpenCoreTask(address)
                        }.onFailure { error ->
                            actionError = error.message?.takeIf(String::isNotBlank) ?: fallbackError
                        }
                    }
                },
                onHandoff = { handoffOpen = true },
                onEdit = { editOpen = true },
            )
        }
        personalTodoDetailSections(
            item = item,
            manager = controller.manager,
            busy = busy,
            onToggleStep = { step -> runAction { controller.toggleStep(item, step) } },
            onOpenCoreTask = onOpenCoreTask,
            onOpenSession = onOpenSession,
        )
    }

    if (editOpen && item != null) {
        PersonalTodoEditorSheet(
            controller = controller,
            existing = item,
            onDismiss = { editOpen = false },
            onSaved = {
                editOpen = false
                feedback?.notice(savedToast, FeedbackStyle.Success)
            },
        )
    }
    if (somedayOpen && item != null) {
        PersonalTodoSomedaySheet(
            item = item,
            controller = controller,
            onDismiss = { somedayOpen = false },
            onSaved = {
                somedayOpen = false
                feedback?.notice(savedToast, FeedbackStyle.Success)
            },
        )
    }
    if (handoffOpen && item != null) {
        PersonalTodoHandoffSheet(
            item = item,
            controller = controller,
            onDismiss = { handoffOpen = false },
            onCompleted = { receipt ->
                handoffOpen = false
                feedback?.notice(handoffToast, FeedbackStyle.Success)
                onOpenSession(SessionKey(receipt.session.machineId.raw, receipt.session.sessionId.raw))
            },
        )
    }
    if (deleteOpen) {
        JDialog(
            onDismiss = { if (!busy) deleteOpen = false },
            title = stringResource(R.string.agents_tasks_kernel_personal_delete_title),
            text = stringResource(R.string.agents_tasks_kernel_personal_delete_body),
            destructive = true,
            confirmLoading = busy,
            confirm = stringResource(R.string.agents_tasks_kernel_delete_action) to {
                scope.launch {
                    controller.delete(todoId).onSuccess {
                        deleteOpen = false
                        feedback?.notice(deletedToast, FeedbackStyle.Info)
                        onBack()
                    }.onFailure { error ->
                        deleteOpen = false
                        actionError = error.message?.takeIf(String::isNotBlank) ?: fallbackError
                    }
                }
            },
        )
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun PersonalTodoDetailHeaderCard(
    item: PersonalTodoItem,
    canDelegateToCore: Boolean,
    busy: Boolean,
    onToggleDone: () -> Unit,
    onDelegate: () -> Unit,
    onHandoff: () -> Unit,
    onEdit: () -> Unit,
) {
    val isDone = item.doneAt != null
    val isSomeday = TasksKernelFormat.isPersonalSomeday(item)
    val dueBadge = TasksKernelFormat.personalDueBadge(item)
    JCard {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            Text(
                text = item.title,
                style = PersonaTheme.type.title,
                color = PersonaTheme.palette.ink,
            )
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                JTag(
                    text = stringResource(
                        when {
                            isDone -> R.string.agents_tasks_kernel_filter_done
                            isSomeday -> R.string.agents_tasks_kernel_filter_someday
                            else -> R.string.agents_tasks_kernel_filter_active
                        },
                    ),
                    status = if (isDone) Status.Idle else Status.Working,
                )
                if (item.priority != PersonalTodoPriority.Normal && item.priority != PersonalTodoPriority.Unknown) {
                    JTag(
                        text = stringResource(TasksKernelFormat.priorityLabelRes(item.priority)),
                        status = if (item.priority == PersonalTodoPriority.High) Status.NeedsYou else null,
                    )
                }
                if (!dueBadge.isNullOrBlank()) JTag(text = dueBadge)
                if (!isDone && !item.remindAt.isNullOrBlank()) {
                    if (item.remindedAt.isNullOrBlank()) {
                        JTag(
                            text = stringResource(
                                R.string.agents_tasks_kernel_reminder_tag,
                                TasksKernelFormat.formatTimestamp(item.remindAt),
                            ),
                            status = Status.Waiting,
                            modifier = Modifier.testTag("personal-detail-reminder-tag"),
                        )
                    } else {
                        JTag(
                            text = stringResource(R.string.agents_tasks_kernel_reminded_tag),
                            modifier = Modifier.testTag("personal-detail-reminded-tag"),
                        )
                    }
                }
                if (isSomeday && !PersonalTodoSchedule.isSomedayNoDate(item.somedayUntil)) {
                    JTag(
                        text = stringResource(
                            R.string.agents_tasks_kernel_someday_until_tag,
                            PersonalTodoSchedule.formatSomedayUntil(
                                item.somedayUntil,
                                stringResource(R.string.agents_tasks_kernel_someday_no_date),
                            ),
                        ),
                        modifier = Modifier.testTag("personal-detail-someday-tag"),
                    )
                }
                item.section?.takeIf(String::isNotBlank)?.let { JTag(text = it) }
                if (item.scheduleOnly) JTag(text = stringResource(R.string.agents_tasks_kernel_schedule_only_tag))
            }
            if (item.scheduleOnly) {
                JNotice(
                    text = stringResource(R.string.agents_tasks_kernel_schedule_only_notice),
                    status = Status.Idle,
                    icon = PersonaIcons.info,
                )
            }
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                if (!item.scheduleOnly) {
                    JButton(
                        text = stringResource(if (isDone) R.string.agents_tasks_kernel_reopen else R.string.agents_tasks_kernel_complete),
                        onClick = onToggleDone,
                        kind = if (isDone) JButtonKind.Secondary else JButtonKind.Primary,
                        size = JButtonSize.Medium,
                        icon = if (isDone) PersonaIcons.retry else PersonaIcons.done,
                        enabled = !busy,
                        modifier = Modifier.testTag("personal-detail-toggle-done"),
                    )
                }
                if (canDelegateToCore && !item.scheduleOnly) {
                    JButton(
                        text = stringResource(R.string.agents_tasks_kernel_delegate_action),
                        onClick = onDelegate,
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Medium,
                        icon = PersonaIcons.taskPlan,
                        enabled = !busy,
                        modifier = Modifier.testTag("personal-detail-delegate"),
                    )
                }
                JButton(
                    text = stringResource(R.string.agents_tasks_kernel_handoff_action),
                    onClick = onHandoff,
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Medium,
                    icon = PersonaIcons.handToAI,
                    enabled = !busy,
                    modifier = Modifier.testTag("personal-detail-handoff"),
                )
                JButton(
                    text = stringResource(R.string.agents_tasks_kernel_edit_action),
                    onClick = onEdit,
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Medium,
                    icon = PersonaIcons.edit,
                    enabled = !busy,
                    modifier = Modifier.testTag("personal-detail-edit"),
                )
            }
        }
    }
}

private fun LazyListScope.personalTodoDetailSections(
    item: PersonalTodoItem,
    manager: TaskManagerID,
    busy: Boolean,
    onToggleStep: (PersonalTodoStep) -> Unit,
    onOpenCoreTask: (TaskAddress) -> Unit,
    onOpenSession: (SessionKey) -> Unit,
) {
    if (item.checklist.isNotEmpty()) {
        item(key = "personal-detail-checklist-header") {
            JSectionHeader(
                title = stringResource(R.string.agents_tasks_kernel_checklist_title),
                count = item.checklist.size,
            )
        }
        item.checklist.forEachIndexed { idx, step ->
            item(key = "personal-detail-step-${step.id.raw}") {
                JGroupItem(GroupPosition.of(idx, item.checklist.size)) {
                    JRow(
                        onClick = if (item.scheduleOnly || busy) null else ({ onToggleStep(step) }),
                        chevron = false,
                        modifier = Modifier.testTag("personal-detail-step-${step.id.raw}"),
                    ) {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            JCheckbox(
                                checked = step.done,
                                onCheckedChange = if (item.scheduleOnly) null else { _ -> onToggleStep(step) },
                                enabled = !busy && !item.scheduleOnly,
                            )
                            Spacer(Modifier.width(Tokens.Space.s))
                            Text(
                                text = step.title,
                                style = PersonaTheme.type.body.copy(
                                    textDecoration = if (step.done) TextDecoration.LineThrough else TextDecoration.None,
                                ),
                                color = if (step.done) PersonaTheme.palette.ink3 else PersonaTheme.palette.ink,
                                maxLines = 3,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                }
            }
        }
    }
    if (item.notes.isNotBlank()) {
        item(key = "personal-detail-notes-header") {
            JSectionHeader(stringResource(R.string.agents_tasks_kernel_notes_title))
        }
        item(key = "personal-detail-notes") {
            JGroupItem(GroupPosition.Single) {
                Box(Modifier.padding(Tokens.Space.l)) {
                    Text(text = item.notes, style = PersonaTheme.type.body, color = PersonaTheme.palette.ink)
                }
            }
        }
    }
    if (item.linkedTasks.isNotEmpty()) {
        item(key = "personal-detail-linked-header") {
            JSectionHeader(
                title = stringResource(R.string.agents_tasks_kernel_linked_tasks_title),
                count = item.linkedTasks.size,
            )
        }
        item.linkedTasks.forEachIndexed { idx, linked ->
            item(key = "personal-detail-linked-${linked.id.raw}") {
                JGroupItem(GroupPosition.of(idx, item.linkedTasks.size)) {
                    JRow(
                        title = linked.title.raw,
                        leadingIcon = TasksKernelFormat.phaseIcon(linked.phase),
                        trailing = {
                            JTag(
                                text = stringResource(TasksKernelFormat.phaseLabelRes(linked.phase)),
                                status = TasksKernelFormat.phaseStatus(linked.phase),
                            )
                        },
                        onClick = { onOpenCoreTask(linked.address(manager)) },
                        chevron = true,
                        modifier = Modifier.testTag("personal-linked-task-${linked.id.raw}"),
                    )
                }
            }
        }
    }
    if (item.handoffs.isNotEmpty()) {
        item(key = "personal-detail-handoffs-header") {
            JSectionHeader(
                title = stringResource(R.string.agents_tasks_kernel_handoffs_history_title),
                count = item.handoffs.size,
            )
        }
        item.handoffs.forEachIndexed { idx, handoff ->
            item(key = "personal-detail-handoff-$idx") {
                JGroupItem(GroupPosition.of(idx, item.handoffs.size)) {
                    val icon = when (handoff.kind) {
                        PersonalTodoHandoff.Kind.Agent -> PersonaIcons.agents
                        PersonalTodoHandoff.Kind.Main -> PersonaIcons.persona
                        PersonalTodoHandoff.Kind.Conversation, PersonalTodoHandoff.Kind.Unknown -> PersonaIcons.conversation
                    }
                    val fallbackTitle = stringResource(
                        when (handoff.kind) {
                            PersonalTodoHandoff.Kind.Main -> R.string.agents_tasks_kernel_handoff_main_title
                            PersonalTodoHandoff.Kind.Agent -> R.string.agents_tasks_kernel_handoff_agents
                            PersonalTodoHandoff.Kind.Conversation, PersonalTodoHandoff.Kind.Unknown -> R.string.agents_tasks_kernel_handoff_conversations
                        },
                    )
                    JRow(
                        title = handoff.title?.takeIf(String::isNotBlank) ?: fallbackTitle,
                        value = TasksKernelFormat.formatTimestamp(handoff.at),
                        leadingIcon = icon,
                        onClick = { onOpenSession(SessionKey(handoff.machineId.raw, handoff.sessionId.raw)) },
                        chevron = true,
                    )
                }
            }
        }
    }
    val facts = buildList {
        TasksKernelFormat.personalDueBadge(item)?.let { add(R.string.agents_tasks_kernel_meta_due to it) }
        item.remindAt?.takeIf(String::isNotBlank)?.let {
            add(R.string.agents_tasks_kernel_meta_reminder to TasksKernelFormat.formatTimestamp(it))
        }
        item.somedayUntil?.takeIf(String::isNotBlank)?.let {
            add(R.string.agents_tasks_kernel_meta_someday to it)
        }
        add(R.string.agents_tasks_kernel_meta_created to TasksKernelFormat.formatTimestamp(item.createdAt))
        add(R.string.agents_tasks_kernel_meta_updated to TasksKernelFormat.formatTimestamp(item.updatedAt))
    }
    item(key = "personal-detail-meta-header") {
        JSectionHeader(stringResource(R.string.agents_tasks_kernel_meta_title))
    }
    facts.forEachIndexed { idx, (labelRes, rawValue) ->
        item(key = "personal-detail-meta-$idx") {
            JGroupItem(GroupPosition.of(idx, facts.size)) {
                val displayValue = if (labelRes == R.string.agents_tasks_kernel_meta_someday) {
                    PersonalTodoSchedule.formatSomedayUntil(
                        rawValue,
                        stringResource(R.string.agents_tasks_kernel_someday_no_date),
                    )
                } else {
                    rawValue
                }
                JRow(title = stringResource(labelRes), value = displayValue)
            }
        }
    }
}

@Composable
private fun PersonalTodoDetailMenu(
    expanded: Boolean,
    item: PersonalTodoItem,
    canDelegateToCore: Boolean,
    onDismiss: () -> Unit,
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
            add(JAction(stringResource(R.string.agents_tasks_kernel_restore_action), PersonaIcons.unarchive, onClick = onRestore))
        }
        if (canDelegateToCore && !item.scheduleOnly) {
            add(JAction(stringResource(R.string.agents_tasks_kernel_delegate_action), PersonaIcons.taskPlan, onClick = onDelegate))
        }
        add(JAction(stringResource(R.string.agents_tasks_kernel_handoff_action), PersonaIcons.handToAI, onClick = onHandoff))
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
    JMenu(expanded = expanded, onDismiss = onDismiss, actions = actions)
}
