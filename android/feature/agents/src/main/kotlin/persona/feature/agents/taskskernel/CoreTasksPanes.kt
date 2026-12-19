package persona.feature.agents.taskskernel

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.consumeWindowInsets
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.statusBars
import androidx.compose.foundation.layout.statusBarsPadding
import androidx.compose.foundation.layout.width
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.compositionLocalOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import persona.core.contracts.Interaction
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.Todo
import persona.core.contracts.TodoAgent
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.CoreTaskDetail
import persona.core.contracts.api.CoreTasksAccess
import persona.core.contracts.api.StandingAuthorizationsSource
import persona.core.contracts.api.TaskAddress
import persona.core.contracts.generated.TaskID
import persona.core.contracts.generated.TaskManagerID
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
import persona.core.designsystem.JPage
import persona.core.designsystem.JRow
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JStatusDot
import persona.core.designsystem.JTag
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.LocalHomeChrome
import persona.core.designsystem.LocalIsSidebarRoot
import persona.core.designsystem.LocalManagerGroup
import persona.core.designsystem.LocalRootBack
import persona.core.designsystem.LocalRootLeading
import persona.core.designsystem.LocalSplitDetail
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.domain.tasks.TaskLoadState
import persona.core.domain.tasks.indexPendingCards
import persona.feature.agents.R

/** Arguments passed from Tasks panes to the app-level embedded session renderer (hosting `ShellChat`). */
data class CoreTaskSessionPaneSlot(
    val sessionKey: SessionKey,
    val detailFolded: Boolean,
    val taskTitle: String?,
    val onToggleDetail: () -> Unit,
    val onOpenFullSession: (SessionKey) -> Unit,
)

/**
 * Injected by the app composition root (`ShellTasksPane.kt`) so `feature:agents` can embed `ShellChat`
 * in the wide Tasks session pane without depending on `android/app`.
 */
val LocalTasksSessionPaneRenderer = compositionLocalOf<(@Composable (CoreTaskSessionPaneSlot) -> Unit)?> { null }

internal fun CoreTaskPaneDot.toStatus(): Status = when (this) {
    CoreTaskPaneDot.NeedsYou -> Status.NeedsYou
    CoreTaskPaneDot.Working -> Status.Working
    CoreTaskPaneDot.Unread -> Status.Unread
}

/**
 * Placed at the right end of the task detail header: folds or unfolds the session pane.
 * While folded, shows a status dot and announces the primary Agent's status for TalkBack.
 */
@Composable
fun TasksSessionPaneToggle(
    folded: Boolean,
    dot: CoreTaskPaneDot?,
    onToggle: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val dotStatus = if (folded) dot?.toStatus() else null
    val baseLabel = stringResource(
        if (folded) R.string.agents_tasks_panes_show_session else R.string.agents_tasks_panes_hide_session,
    )
    val spoken = if (dotStatus != null) {
        stringResource(R.string.agents_tasks_panes_toggle_with_status, baseLabel, dotStatus.localizedLabel)
    } else {
        baseLabel
    }
    Box(modifier) {
        JIconButton(
            icon = PersonaIcons.conversation,
            contentDescription = spoken,
            onClick = onToggle,
            selected = folded,
            modifier = Modifier
                .semantics { selected = folded }
                .testTag("tasks-toggle-session"),
        )
        if (dotStatus != null) {
            JStatusDot(
                status = dotStatus,
                size = Tokens.Size.dotS,
                breathes = false,
                modifier = Modifier
                    .align(Alignment.TopEnd)
                    .padding(Tokens.Space.s)
                    .testTag("tasks-toggle-session-dot"),
            )
        }
    }
}

/**
 * Placed at the left end of the session pane header: folds or unfolds the task detail pane.
 */
@Composable
fun TasksDetailPaneToggle(
    folded: Boolean,
    onToggle: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val label = stringResource(
        if (folded) R.string.agents_tasks_panes_show_detail else R.string.agents_tasks_panes_hide_detail,
    )
    JIconButton(
        icon = PersonaIcons.document,
        contentDescription = label,
        onClick = onToggle,
        selected = folded,
        modifier = modifier
            .semantics { selected = folded }
            .testTag("tasks-toggle-detail"),
    )
}

/** Single-line clickable `Task name ›` eyebrow rendered above the session title while task detail is folded. */
@Composable
internal fun TasksSessionEyebrowBar(
    taskTitle: String,
    onOpenDetail: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val openDetailLabel = stringResource(R.string.agents_tasks_panes_show_detail)
    Row(
        modifier = modifier
            .fillMaxWidth()
            .background(palette.background)
            .statusBarsPadding()
            .clickable(role = Role.Button, onClickLabel = openDetailLabel, onClick = onOpenDetail)
            .heightIn(min = Tokens.Size.slimBar)
            .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.xs)
            .testTag("tasks-session-eyebrow"),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        Text(
            text = taskTitle,
            style = PersonaTheme.type.caption,
            color = palette.ink3,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier.weight(1f, fill = false),
        )
        JIcon(
            icon = PersonaIcons.disclosure,
            contentDescription = null,
            size = Tokens.Size.markXS,
            tint = palette.ink3,
            decorative = true,
        )
    }
}

/**
 * Right-hand session pane of the wide Tasks page: renders the selected task's Agent conversation in place,
 * or a matching-height header with subtasks / empty hand-off state when the task has no linked Agent.
 */
@Composable
internal fun CoreTaskSessionPane(
    taskAddress: TaskAddress,
    taskTitle: String?,
    taskLoading: Boolean,
    agent: TodoAgent?,
    detailFolded: Boolean,
    subtasks: List<CoreTaskSubtask>,
    onToggleDetail: () -> Unit,
    onOpenTask: (TaskAddress) -> Unit,
    onOpenFullSession: (SessionKey) -> Unit,
    onHandOver: (() -> Unit)?,
    modifier: Modifier = Modifier,
    sessionRenderer: (@Composable (CoreTaskSessionPaneSlot) -> Unit)? = LocalTasksSessionPaneRenderer.current,
    onSessionShown: ((SessionKey) -> Unit)? = null,
) {
    val managerGroup = LocalManagerGroup.current
    if (agent != null) {
        val scopedKey = remember(agent.machineId, agent.sessionId, managerGroup) {
            scopeSessionKeyForHubGroup(agent.key, managerGroup)
        }
        LaunchedEffect(scopedKey) {
            onSessionShown?.invoke(scopedKey)
        }
        val slot = CoreTaskSessionPaneSlot(
            sessionKey = scopedKey,
            detailFolded = detailFolded,
            taskTitle = taskTitle,
            onToggleDetail = onToggleDetail,
            onOpenFullSession = onOpenFullSession,
        )
        val showEyebrow = detailFolded && !taskTitle.isNullOrBlank()
        Column(modifier.fillMaxSize().testTag("tasks-session-chat-pane")) {
            if (showEyebrow) {
                TasksSessionEyebrowBar(taskTitle = taskTitle!!, onOpenDetail = onToggleDetail)
            }
            Box(
                Modifier
                    .weight(1f)
                    .fillMaxWidth()
                    .then(if (showEyebrow) Modifier.consumeWindowInsets(WindowInsets.statusBars) else Modifier),
            ) {
                if (sessionRenderer != null) {
                    key(scopedKey) {
                        sessionRenderer(slot)
                    }
                } else {
                    CoreTaskSessionFallbackPane(
                        agent = agent,
                        detailFolded = detailFolded,
                        onToggleDetail = onToggleDetail,
                        onOpenFullSession = { onOpenFullSession(scopedKey) },
                    )
                }
            }
        }
        return
    }

    CoreTaskNoAgentSessionPane(
        taskAddress = taskAddress,
        taskTitle = taskTitle,
        taskLoading = taskLoading,
        detailFolded = detailFolded,
        subtasks = subtasks,
        onToggleDetail = onToggleDetail,
        onOpenTask = onOpenTask,
        onHandOver = onHandOver,
        modifier = modifier,
    )
}

@Composable
private fun CoreTaskSessionFallbackPane(
    agent: TodoAgent,
    detailFolded: Boolean,
    onToggleDetail: () -> Unit,
    onOpenFullSession: () -> Unit,
) {
    val title = CoreTaskHandoverSupport.agentDisplayLabel(agent)
    CompositionLocalProvider(
        LocalIsSidebarRoot provides true,
        LocalRootLeading provides { TasksDetailPaneToggle(folded = detailFolded, onToggle = onToggleDetail) },
        LocalRootBack provides null,
        LocalSplitDetail provides null,
        LocalHomeChrome provides null,
    ) {
        JPage(
            title = title,
            onBack = null,
            modifier = Modifier.fillMaxSize().testTag("tasks-session-fallback-pane"),
        ) { padding ->
            Box(
                Modifier.fillMaxSize().padding(padding).padding(horizontal = Tokens.Space.l),
                contentAlignment = Alignment.Center,
            ) {
                JEmptyState(
                    title = title,
                    description = stringResource(R.string.agents_tasks_panes_session_label),
                    icon = PersonaIcons.conversation,
                    action = {
                        JButton(
                            text = stringResource(R.string.agents_tasks_kernel_open_detail),
                            onClick = onOpenFullSession,
                            kind = JButtonKind.Secondary,
                            size = JButtonSize.Medium,
                        )
                    },
                )
            }
        }
    }
}

@Composable
private fun CoreTaskNoAgentSessionPane(
    taskAddress: TaskAddress,
    taskTitle: String?,
    taskLoading: Boolean,
    detailFolded: Boolean,
    subtasks: List<CoreTaskSubtask>,
    onToggleDetail: () -> Unit,
    onOpenTask: (TaskAddress) -> Unit,
    onHandOver: (() -> Unit)?,
    modifier: Modifier = Modifier,
) {
    val sessionLabel = stringResource(R.string.agents_tasks_panes_session_label)
    val openDetailLabel = stringResource(R.string.agents_tasks_panes_show_detail)
    val palette = PersonaTheme.palette
    CompositionLocalProvider(
        LocalIsSidebarRoot provides true,
        LocalRootLeading provides { TasksDetailPaneToggle(folded = detailFolded, onToggle = onToggleDetail) },
        LocalRootBack provides null,
        LocalSplitDetail provides null,
        LocalHomeChrome provides null,
    ) {
        JListPage(
            title = sessionLabel,
            onBack = null,
            largeTitle = false,
            modifier = modifier.fillMaxSize().testTag("tasks-session-empty-pane"),
            titleContent = if (detailFolded && !taskTitle.isNullOrBlank()) ({
                Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
                    Row(
                        modifier = Modifier
                            .clickable(role = Role.Button, onClickLabel = openDetailLabel, onClick = onToggleDetail)
                            .testTag("tasks-session-eyebrow"),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
                    ) {
                        Text(
                            text = taskTitle,
                            style = PersonaTheme.type.caption,
                            color = palette.ink3,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f, fill = false),
                        )
                        JIcon(
                            icon = PersonaIcons.disclosure,
                            contentDescription = null,
                            size = Tokens.Size.markXS,
                            tint = palette.ink3,
                            decorative = true,
                        )
                    }
                    Text(
                        text = sessionLabel,
                        style = PersonaTheme.type.headline,
                        color = palette.ink,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }) else null,
        ) {
            if (taskLoading) {
                item(key = "tasks-session-loading-${taskAddress.id.raw}") {
                    JLoading(text = stringResource(R.string.agents_tasks_kernel_detail_loading))
                }
                return@JListPage
            }
            if (subtasks.isNotEmpty()) {
                item(key = "tasks-session-subtasks-header") {
                    JSectionHeader(
                        title = stringResource(R.string.agents_tasks_panes_subtasks),
                        count = subtasks.size,
                        modifier = Modifier.testTag("tasks-session-subtasks-header"),
                    )
                }
                subtasks.forEachIndexed { index, subtask ->
                    item(key = "tasks-session-subtask-${subtask.address.id.raw}") {
                        JGroupItem(GroupPosition.of(index, subtasks.size)) {
                            CoreTaskSubtaskPaneRow(
                                subtask = subtask,
                                onClick = { onOpenTask(subtask.address) },
                            )
                        }
                    }
                }
            } else {
                item(key = "tasks-session-no-agent") {
                    Box(
                        Modifier
                            .fillMaxWidth()
                            .padding(vertical = Tokens.Space.xl)
                            .testTag("tasks-session-no-agent"),
                        contentAlignment = Alignment.Center,
                    ) {
                        JEmptyState(
                            title = stringResource(R.string.agents_tasks_panes_empty),
                            description = stringResource(R.string.agents_tasks_panes_empty_body),
                            icon = PersonaIcons.agents,
                            action = onHandOver?.let { handOver ->
                                {
                                    JButton(
                                        text = stringResource(R.string.agents_tasks_kernel_hand_over_action),
                                        onClick = handOver,
                                        kind = JButtonKind.Primary,
                                        size = JButtonSize.Medium,
                                        icon = PersonaIcons.handToAI,
                                        modifier = Modifier.testTag("tasks-session-hand-over"),
                                    )
                                }
                            },
                        )
                    }
                }
            }
        }
    }
}

@Composable
private fun CoreTaskSubtaskPaneRow(
    subtask: CoreTaskSubtask,
    onClick: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val dotStatus = subtask.dot?.toStatus()
    JRow(
        onClick = onClick,
        chevron = true,
        modifier = Modifier.testTag("tasks-session-subtask-${subtask.address.id.raw}"),
    ) {
        if (subtask.done) {
            JIcon(
                icon = PersonaIcons.done,
                contentDescription = null,
                tint = palette.ink3,
                decorative = true,
            )
        } else {
            JStatusDot(
                status = dotStatus ?: Status.Idle,
                size = Tokens.Size.dotS,
                breathes = false,
            )
        }
        Spacer(Modifier.width(Tokens.Space.m))
        Column(
            modifier = Modifier.weight(1f),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
        ) {
            Text(
                text = subtask.title,
                style = PersonaTheme.type.body,
                color = if (subtask.done) palette.ink3 else palette.ink,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
            )
            if (dotStatus != null) {
                JTag(text = dotStatus.localizedLabel, status = dotStatus)
            }
        }
    }
}

/**
 * Adaptive Tasks workspace: keeps single-column [CoreTasksScreen] on phones and narrow windows,
 * and shows task list + task detail + selected task's Agent session side by side on wide screens.
 */
@Composable
fun CoreTasksWorkspace(
    controller: CoreTasksController,
    access: CoreTasksAccess,
    canSearchRemote: Boolean,
    onOpenTaskSinglePane: (TaskAddress) -> Unit,
    onOpenSession: (SessionKey) -> Unit,
    onBack: (() -> Unit)?,
    modifier: Modifier = Modifier,
    onOpenPersonalTodos: (() -> Unit)? = null,
    onOpenTaskWorkspace: (() -> Unit)? = null,
    initialCreateOpen: Boolean = false,
    initialSelectedTask: TaskAddress? = null,
    machines: List<Machine> = emptyList(),
    sessions: List<Session> = emptyList(),
    pendingInteractions: List<Interaction> = emptyList(),
    todos: List<Todo> = emptyList(),
    loadLaunchers: (suspend (String) -> List<AgentLauncher>)? = null,
    standingAuthorizations: StandingAuthorizationsSource? = null,
    onOpenTerminal: ((SessionKey) -> Unit)? = null,
    sessionRenderer: (@Composable (CoreTaskSessionPaneSlot) -> Unit)? = LocalTasksSessionPaneRenderer.current,
    onSessionShown: ((SessionKey) -> Unit)? = null,
) {
    var selectedManagerRaw by rememberSaveable { mutableStateOf(initialSelectedTask?.manager?.raw) }
    var selectedTaskRaw by rememberSaveable { mutableStateOf(initialSelectedTask?.id?.raw) }
    val selectedTask = remember(selectedManagerRaw, selectedTaskRaw) {
        val m = selectedManagerRaw
        val id = selectedTaskRaw
        if (m != null && id != null) TaskAddress(TaskManagerID(m), TaskID(id)) else null
    }
    var detailFoldedPref by rememberSaveable { mutableStateOf(false) }
    var sessionFoldedPref by rememberSaveable { mutableStateOf(false) }
    // The original two flags are both false for untouched windows and for a reopened session.
    var preferSession by rememberSaveable { mutableStateOf(false) }
    val prefs = CoreTasksPanePrefs(detailFoldedPref, sessionFoldedPref, preferSession)
    fun updatePrefs(next: CoreTasksPanePrefs) {
        detailFoldedPref = next.detailFolded
        sessionFoldedPref = next.sessionFolded
        preferSession = next.preferSession
    }

    var pickedAgentKey by remember(selectedTask) { mutableStateOf<SessionKey?>(null) }
    var handoverSheetOpen by remember(selectedTask) { mutableStateOf(false) }

    BoxWithConstraints(modifier.fillMaxSize()) {
        val layout = resolveCoreTasksPaneLayout(
            availableWidthDp = maxWidth.value,
            hasListPane = true,
            prefs = prefs,
        )
        if (!layout.wide) {
            CoreTasksScreen(
                controller = controller,
                access = access,
                canSearchRemote = canSearchRemote,
                onOpenTask = onOpenTaskSinglePane,
                onBack = onBack,
                onOpenPersonalTodos = onOpenPersonalTodos,
                onOpenTaskWorkspace = onOpenTaskWorkspace,
                initialCreateOpen = initialCreateOpen,
            )
            return@BoxWithConstraints
        }

        val detailRead by controller.store.detail.collectAsStateWithLifecycle()
        val selectedDetail = selectedTask?.let { addr -> detailRead.value.takeIf { detailRead.key == addr.id } }
        LaunchedEffect(selectedTask, controller, access.canWrite) {
            controller.canWrite = access.canWrite
            selectedTask?.let { controller.openDetail(it.id) }
        }
        val pendingCards = remember(pendingInteractions) { indexPendingCards(pendingInteractions) }
        val linked = remember(selectedDetail, sessions, pendingCards) {
            splitTaskLinkedAgents(
                agents = selectedDetail?.task?.content?.agents.orEmpty(),
                doneAt = selectedDetail?.task?.content?.doneAt,
                sessions = sessions,
                pendingCards = pendingCards,
            )
        }
        val paneAgent = remember(linked, pickedAgentKey) { selectPaneAgent(linked, pickedAgentKey) }
        val dot = remember(linked, paneAgent) { paneDotForAgent(linked, paneAgent) }
        val subtasks = remember(selectedTask, todos, sessions, pendingCards) {
            selectedTask?.let { resolveTaskSubtasks(it, todos, sessions, pendingCards) }.orEmpty()
        }
        val selectTask: (TaskAddress) -> Unit = { next ->
            selectedManagerRaw = next.manager.raw
            selectedTaskRaw = next.id.raw
        }
        val selectAgentInPane: (SessionKey) -> Unit = { key ->
            pickedAgentKey = key
            if (!layout.showSession) {
                updatePrefs(prefs.withSessionFolded(false))
            }
        }
        val canHandOver = access.canWrite &&
            selectedDetail != null &&
            !TasksKernelFormat.isTerminal(selectedDetail.task.summary.phase)
        val feedback = LocalAppFeedback.current

        Row(Modifier.fillMaxSize().testTag("core-tasks-wide-workspace")) {
            Box(
                Modifier
                    .width(layout.listWidthDp.dp)
                    .fillMaxHeight()
                    .testTag("core-tasks-list-pane"),
            ) {
                CoreTasksScreen(
                    controller = controller,
                    access = access,
                    canSearchRemote = canSearchRemote,
                    onOpenTask = selectTask,
                    onBack = onBack,
                    onOpenPersonalTodos = onOpenPersonalTodos,
                    onOpenTaskWorkspace = onOpenTaskWorkspace,
                    initialCreateOpen = initialCreateOpen,
                    selectedTask = selectedTask,
                )
            }
            PaneVerticalDivider()
            if (selectedTask == null) {
                Box(
                    Modifier
                        .weight(1f)
                        .fillMaxHeight()
                        .padding(horizontal = Tokens.Space.xl)
                        .testTag("core-tasks-select-placeholder"),
                    contentAlignment = Alignment.Center,
                ) {
                    JEmptyState(
                        title = stringResource(R.string.agents_tasks_panes_select_title),
                        description = stringResource(R.string.agents_tasks_panes_select_body),
                        icon = PersonaIcons.taskPlan,
                    )
                }
            } else {
                if (layout.showDetail) {
                    Box(
                        Modifier
                            .weight(1f)
                            .fillMaxHeight()
                            .testTag("core-tasks-detail-pane"),
                    ) {
                        CompositionLocalProvider(
                            LocalIsSidebarRoot provides false,
                            LocalRootLeading provides null,
                            LocalRootBack provides null,
                            LocalSplitDetail provides null,
                            LocalHomeChrome provides null,
                        ) {
                            CoreTaskDetailScreen(
                                address = selectedTask,
                                controller = controller,
                                canWrite = access.canWrite,
                                onBack = null,
                                onOpenTask = selectTask,
                                onOpenSession = selectAgentInPane,
                                machines = machines,
                                sessions = sessions,
                                loadLaunchers = loadLaunchers,
                                standingAuthorizations = standingAuthorizations,
                                onOpenTerminal = onOpenTerminal,
                                onDeleted = {
                                    selectedManagerRaw = null
                                    selectedTaskRaw = null
                                },
                                shownAgentKey = paneAgent?.key?.takeIf { layout.showSession },
                                showLinkedAgentsInPane = true,
                                trailingHeaderActions = {
                                    TasksSessionPaneToggle(
                                        folded = !layout.showSession,
                                        dot = dot,
                                        onToggle = { updatePrefs(toggleSessionPane(layout, prefs)) },
                                    )
                                },
                            )
                        }
                    }
                }
                if (layout.showDetail && layout.showSession) {
                    PaneVerticalDivider()
                }
                if (layout.showSession) {
                    val sessionModifier = if (layout.showDetail) {
                        Modifier.width(layout.sessionWidthDp.dp).fillMaxHeight()
                    } else {
                        Modifier.weight(1f).fillMaxHeight()
                    }
                    Box(sessionModifier.testTag("core-tasks-session-pane")) {
                        CoreTaskSessionPane(
                            taskAddress = selectedTask,
                            taskTitle = selectedDetail?.task?.summary?.title?.raw,
                            taskLoading = selectedDetail == null && detailRead.load is TaskLoadState.Loading,
                            agent = paneAgent,
                            detailFolded = !layout.showDetail,
                            subtasks = subtasks,
                            onToggleDetail = { updatePrefs(toggleDetailPane(layout, prefs)) },
                            onOpenTask = selectTask,
                            onOpenFullSession = onOpenSession,
                            onHandOver = if (canHandOver) ({ handoverSheetOpen = true }) else null,
                            sessionRenderer = sessionRenderer,
                            onSessionShown = onSessionShown,
                        )
                    }
                }
            }
        }

        if (handoverSheetOpen && selectedTask != null && selectedDetail != null) {
            val deliveredFallback = stringResource(R.string.agents_tasks_kernel_hand_over_recorded_toast)
            CoreTaskHandoverSheet(
                address = selectedTask,
                detail = selectedDetail,
                controller = controller,
                machines = machines,
                sessions = sessions,
                loadLaunchers = loadLaunchers,
                onDismiss = { handoverSheetOpen = false },
                onHandedOver = { handoff ->
                    handoverSheetOpen = false
                    feedback?.notice(
                        message = deliveredFallback,
                        style = if (handoff.deliveryStatus == persona.core.contracts.api.HandoffDeliveryStatus.Rejected) {
                            FeedbackStyle.Info
                        } else {
                            FeedbackStyle.Success
                        },
                    )
                },
            )
        }
    }
}

/**
 * Wide-screen wrapper for direct [CoreTaskDetailRoute] / [TodoDetailRoute] deep links: keeps single-pane
 * [CoreTaskDetailScreen] on narrow screens and adds the side-by-side session pane when room permits.
 */
@Composable
internal fun CoreTaskDetailWithSessionPane(
    address: TaskAddress,
    controller: CoreTasksController,
    canWrite: Boolean,
    onBack: () -> Unit,
    onOpenTask: (TaskAddress) -> Unit,
    onOpenSession: (SessionKey) -> Unit,
    modifier: Modifier = Modifier,
    machines: List<Machine> = emptyList(),
    sessions: List<Session> = emptyList(),
    pendingInteractions: List<Interaction> = emptyList(),
    todos: List<Todo> = emptyList(),
    loadLaunchers: (suspend (String) -> List<AgentLauncher>)? = null,
    standingAuthorizations: StandingAuthorizationsSource? = null,
    onOpenTerminal: ((SessionKey) -> Unit)? = null,
    sessionRenderer: (@Composable (CoreTaskSessionPaneSlot) -> Unit)? = LocalTasksSessionPaneRenderer.current,
    onSessionShown: ((SessionKey) -> Unit)? = null,
) {
    var detailFoldedPref by rememberSaveable { mutableStateOf(false) }
    var sessionFoldedPref by rememberSaveable { mutableStateOf(false) }
    val prefs = CoreTasksPanePrefs(detailFolded = detailFoldedPref, sessionFolded = sessionFoldedPref)
    fun updatePrefs(next: CoreTasksPanePrefs) {
        detailFoldedPref = next.detailFolded
        sessionFoldedPref = next.sessionFolded
    }
    var pickedAgentKey by remember(address) { mutableStateOf<SessionKey?>(null) }
    var handoverSheetOpen by remember(address) { mutableStateOf(false) }

    BoxWithConstraints(modifier.fillMaxSize()) {
        val layout = resolveCoreTasksPaneLayout(
            availableWidthDp = maxWidth.value,
            hasListPane = false,
            prefs = prefs,
        )
        if (!layout.wide) {
            CoreTaskDetailScreen(
                address = address,
                controller = controller,
                canWrite = canWrite,
                onBack = onBack,
                onOpenTask = onOpenTask,
                onOpenSession = onOpenSession,
                machines = machines,
                sessions = sessions,
                loadLaunchers = loadLaunchers,
                standingAuthorizations = standingAuthorizations,
                onOpenTerminal = onOpenTerminal,
            )
            return@BoxWithConstraints
        }

        val detailRead by controller.store.detail.collectAsStateWithLifecycle()
        val detail = detailRead.value.takeIf { detailRead.key == address.id }
        LaunchedEffect(address, controller, canWrite) {
            controller.canWrite = canWrite
            controller.openDetail(address.id)
        }
        val pendingCards = remember(pendingInteractions) { indexPendingCards(pendingInteractions) }
        val linked = remember(detail, sessions, pendingCards) {
            splitTaskLinkedAgents(
                agents = detail?.task?.content?.agents.orEmpty(),
                doneAt = detail?.task?.content?.doneAt,
                sessions = sessions,
                pendingCards = pendingCards,
            )
        }
        val paneAgent = remember(linked, pickedAgentKey) { selectPaneAgent(linked, pickedAgentKey) }
        val dot = remember(linked, paneAgent) { paneDotForAgent(linked, paneAgent) }
        val subtasks = remember(address, todos, sessions, pendingCards) {
            resolveTaskSubtasks(address, todos, sessions, pendingCards)
        }
        val selectAgentInPane: (SessionKey) -> Unit = { key ->
            pickedAgentKey = key
            if (!layout.showSession) updatePrefs(prefs.withSessionFolded(false))
        }
        val canHandOver = canWrite && detail != null && !TasksKernelFormat.isTerminal(detail.task.summary.phase)
        val feedback = LocalAppFeedback.current

        Row(Modifier.fillMaxSize().testTag("core-task-detail-wide-panes")) {
            if (layout.showDetail) {
                Box(Modifier.weight(1f).fillMaxHeight().testTag("core-tasks-detail-pane")) {
                    CoreTaskDetailScreen(
                        address = address,
                        controller = controller,
                        canWrite = canWrite,
                        onBack = onBack,
                        onOpenTask = onOpenTask,
                        onOpenSession = selectAgentInPane,
                        machines = machines,
                        sessions = sessions,
                        loadLaunchers = loadLaunchers,
                        standingAuthorizations = standingAuthorizations,
                        onOpenTerminal = onOpenTerminal,
                        shownAgentKey = paneAgent?.key?.takeIf { layout.showSession },
                        showLinkedAgentsInPane = true,
                        trailingHeaderActions = {
                            TasksSessionPaneToggle(
                                folded = !layout.showSession,
                                dot = dot,
                                onToggle = { updatePrefs(toggleSessionPane(layout, prefs)) },
                            )
                        },
                    )
                }
            }
            if (layout.showDetail && layout.showSession) {
                PaneVerticalDivider()
            }
            if (layout.showSession) {
                val sessionModifier = if (layout.showDetail) {
                    Modifier.width(layout.sessionWidthDp.dp).fillMaxHeight()
                } else {
                    Modifier.weight(1f).fillMaxHeight()
                }
                Box(sessionModifier.testTag("core-tasks-session-pane")) {
                    CoreTaskSessionPane(
                        taskAddress = address,
                        taskTitle = detail?.task?.summary?.title?.raw,
                        taskLoading = detail == null && detailRead.load is TaskLoadState.Loading,
                        agent = paneAgent,
                        detailFolded = !layout.showDetail,
                        subtasks = subtasks,
                        onToggleDetail = { updatePrefs(toggleDetailPane(layout, prefs)) },
                        onOpenTask = onOpenTask,
                        onOpenFullSession = onOpenSession,
                        onHandOver = if (canHandOver) ({ handoverSheetOpen = true }) else null,
                        sessionRenderer = sessionRenderer,
                        onSessionShown = onSessionShown,
                    )
                }
            }
        }

        if (handoverSheetOpen && detail != null) {
            val deliveredFallback = stringResource(R.string.agents_tasks_kernel_hand_over_recorded_toast)
            CoreTaskHandoverSheet(
                address = address,
                detail = detail,
                controller = controller,
                machines = machines,
                sessions = sessions,
                loadLaunchers = loadLaunchers,
                onDismiss = { handoverSheetOpen = false },
                onHandedOver = { handoff ->
                    handoverSheetOpen = false
                    feedback?.notice(
                        message = deliveredFallback,
                        style = if (handoff.deliveryStatus == persona.core.contracts.api.HandoffDeliveryStatus.Rejected) {
                            FeedbackStyle.Info
                        } else {
                            FeedbackStyle.Success
                        },
                    )
                },
            )
        }
    }
}

@Composable
private fun PaneVerticalDivider() {
    Box(
        Modifier
            .fillMaxHeight()
            .width(Tokens.Size.line)
            .background(PersonaTheme.palette.line),
    )
}
