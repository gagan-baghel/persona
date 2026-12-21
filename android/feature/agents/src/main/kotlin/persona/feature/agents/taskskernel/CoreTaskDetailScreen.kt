package persona.feature.agents.taskskernel

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import kotlinx.coroutines.launch
import persona.core.moduleapi.SecondaryAction.TaskDelete
import persona.core.moduleapi.SecondaryAction.TaskDoneCheck
import persona.core.moduleapi.SecondaryAction.TaskQuiet
import persona.core.moduleapi.SecondaryPlacement
import persona.core.moduleapi.SecondaryPlacementRegion
import persona.core.moduleapi.rememberSecondaryPlacement
import persona.core.contracts.DecisionReview
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.TodoAgent
import persona.core.contracts.TodoDecision
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.CoreTaskAccept
import persona.core.contracts.api.CoreTaskDetail
import persona.core.contracts.api.CoreTaskDoneCheck
import persona.core.contracts.api.CoreTaskGate
import persona.core.contracts.api.CoreTaskLink
import persona.core.contracts.api.CoreTaskPatch
import persona.core.contracts.api.CoreTaskRetry
import persona.core.contracts.api.CoreTaskTimeline
import persona.core.contracts.api.StandingAuthorizationsSource
import persona.core.contracts.api.TaskAddress
import persona.core.contracts.generated.CoreTaskPhase
import persona.core.contracts.generated.TaskWaitKind
import persona.core.contracts.generated.TodoAskAnswer
import persona.core.contracts.generated.TodoAskAnswerOutcome
import persona.core.contracts.generated.TodoAskAnswered
import persona.core.contracts.generated.TodoAskOutcome
import persona.core.designsystem.FeedbackAction
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JAction
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JEmptyState
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIcon
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JListPage
import persona.core.designsystem.JLoading
import persona.core.designsystem.JMenu
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRow
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JSheet
import persona.core.designsystem.JSwitchRow
import persona.core.designsystem.JTag
import persona.core.designsystem.JTextField
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.text
import persona.core.domain.tasks.TaskLoadState
import persona.feature.agents.R
import persona.feature.agents.TodoStageBar

/** Cold-read Core Task detail screen addressed by [TaskAddress]. */
@Composable
fun CoreTaskDetailScreen(
    address: TaskAddress,
    controller: CoreTasksController,
    canWrite: Boolean,
    onBack: (() -> Unit)?,
    onOpenTask: (TaskAddress) -> Unit,
    onOpenSession: (SessionKey) -> Unit,
    modifier: Modifier = Modifier,
    machines: List<Machine> = emptyList(),
    sessions: List<Session> = emptyList(),
    loadLaunchers: (suspend (String) -> List<AgentLauncher>)? = null,
    standingAuthorizations: StandingAuthorizationsSource? = null,
    onOpenTerminal: ((SessionKey) -> Unit)? = null,
    onDeleted: (() -> Unit)? = null,
    shownAgentKey: SessionKey? = null,
    showLinkedAgentsInPane: Boolean = false,
    trailingHeaderActions: (@Composable RowScope.() -> Unit)? = null,
) {
    val detailRead by controller.store.detail.collectAsStateWithLifecycle()
    val timelineRead by controller.store.timeline.collectAsStateWithLifecycle()
    val busy by controller.busy.collectAsStateWithLifecycle()
    val doneCheckPair by controller.lastDoneCheck.collectAsStateWithLifecycle()
    val overlays = remember(address) { CoreTaskDetailOverlayState() }
    var dismissReceipt by remember(address) { mutableStateOf<DecisionReview?>(null) }
    var actionError by remember { mutableStateOf<String?>(null) }
    var roundsExpanded by remember(address) { mutableStateOf(false) }
    var showRevisedDecisions by remember(address) { mutableStateOf(false) }
    var commGrantsRefresh by remember(address) { mutableIntStateOf(0) }
    val commGrantsState = rememberCoreTaskCommunicationGrants(address.id.raw, standingAuthorizations, commGrantsRefresh)
    val scope = rememberCoroutineScope()
    val feedback = LocalAppFeedback.current
    val uriHandler = LocalUriHandler.current
    val fallbackError = stringResource(R.string.agents_tasks_kernel_action_failed)
    val dismissUnsupportedError = stringResource(R.string.agents_tasks_kernel_dismiss_unsupported)

    LaunchedEffect(address, controller, canWrite) {
        controller.canWrite = canWrite
        controller.openDetail(address.id)
    }

    val detail = detailRead.value.takeIf { detailRead.key == address.id }
    val detailContent = detail?.task?.content
    LaunchedEffect(dismissReceipt, detailContent?.ask?.askedAt, detailContent?.ask?.outcome, detailContent?.decisionReview) {
        val current = dismissReceipt ?: return@LaunchedEffect
        val decisionAsk = detailContent?.ask?.outcome == "decide"
        val serverReview = detailContent?.decisionReview
        val currentReviewAt = CoreTaskDetailFormat.effectiveReviewAt(serverReview, detailContent?.ask)
        if (
            !decisionAsk ||
            (serverReview != null && serverReview.dismissalId.isNullOrBlank()) ||
            (currentReviewAt != null && current.reviewAt != currentReviewAt)
        ) {
            dismissReceipt = null
        }
    }
    val title = detail?.task?.summary?.title?.raw ?: stringResource(R.string.agents_tasks_kernel_detail_title)
    val doneCheck = doneCheckPair?.takeIf { it.first == address.id }?.second
    val imagesState = rememberCoreTaskImagesState(
        address = address,
        images = detail?.task?.content?.images.orEmpty(),
        api = controller.api,
    )

    fun runAction(successToast: String? = null, block: suspend () -> Result<*>) {
        actionError = null
        scope.launch {
            val result = block()
            result.onSuccess {
                successToast?.let { feedback?.notice(it, FeedbackStyle.Success) }
            }.onFailure { error ->
                actionError = error.message?.takeIf(String::isNotBlank) ?: fallbackError
            }
        }
    }

    val seenToast = stringResource(R.string.agents_tasks_kernel_seen_toast)
    val unseenToast = stringResource(R.string.agents_tasks_kernel_unseen_toast)
    val mutedToast = stringResource(R.string.agents_tasks_kernel_muted_toast)
    val unmutedToast = stringResource(R.string.agents_tasks_kernel_unmuted_toast)
    val completedToast = stringResource(R.string.agents_tasks_kernel_completed_toast)
    val reopenedToast = stringResource(R.string.agents_tasks_kernel_reopened_toast)
    val retriedToast = stringResource(R.string.agents_tasks_kernel_retried_toast)
    val acceptedToast = stringResource(R.string.agents_tasks_kernel_accepted_toast)
    val askPendingToast = stringResource(R.string.agents_tasks_kernel_ask_pending_toast)
    val askRecordedToast = stringResource(R.string.agents_tasks_kernel_ask_recorded_toast)
    val askRefusedToast = stringResource(persona.core.designsystem.R.string.designsystem_recorded_answer_refused)
    val askDeclinedToast = stringResource(R.string.agents_tasks_kernel_ask_declined_toast)
    val askUndoneToast = stringResource(R.string.agents_tasks_kernel_ask_undone_toast)
    val askDismissedToast = stringResource(R.string.agents_tasks_kernel_ask_dismissed_toast)
    val undoActionLabel = stringResource(R.string.agents_tasks_kernel_undo_action)
    val blockerDoneToast = stringResource(R.string.agents_tasks_kernel_blocker_done_toast)
    val blockerRemovedToast = stringResource(R.string.agents_tasks_kernel_blocker_removed_toast)
    val trackedDeliveries by controller.todoAnswerDeliveries.collectAsStateWithLifecycle()
    val latestTaskDelivery = trackedDeliveries.values.lastOrNull { it.todoId == address.id.raw }
    CoreTaskAnswerSettlementEffect(controller = controller, taskId = address.id)
    val placement = rememberSecondaryPlacement(SecondaryPlacementRegion.TaskDetail)
    val onToggleQuiet: (Boolean) -> Unit = { quiet ->
        runAction(if (quiet) mutedToast else unmutedToast) { controller.setQuiet(address, quiet) }
    }
    val onDelete = { overlays.deleteOpen = true }

    fun showAnsweredFeedback(reply: TodoAskAnswered, askId: String, reviewAt: String?) {
        when (reply.outcome) {
            TodoAskOutcome.DECLINED -> {
                val receipt = reply.receipt?.trim()?.takeIf(String::isNotEmpty)
                if (receipt != null && !reviewAt.isNullOrBlank()) {
                    dismissReceipt = DecisionReview(reviewAt = reviewAt, dismissalId = receipt)
                    val undo = FeedbackAction(undoActionLabel) {
                        scope.launch {
                            actionError = null
                            controller.answerAsk(
                                address,
                                askId,
                                TodoAskAnswer(outcome = TodoAskAnswerOutcome.UNDO, receipt = receipt),
                            ).onSuccess {
                                dismissReceipt = null
                                feedback?.notice(askUndoneToast, FeedbackStyle.Success)
                            }.onFailure { err ->
                                actionError = err.message?.takeIf(String::isNotBlank) ?: fallbackError
                            }
                        }
                    }
                    feedback?.notice(askDeclinedToast, undo, FeedbackStyle.Info)
                } else {
                    feedback?.notice(askDeclinedToast, FeedbackStyle.Info)
                }
            }
            TodoAskOutcome.UNDONE -> {
                dismissReceipt = null
                feedback?.notice(askUndoneToast, FeedbackStyle.Success)
            }
            else -> {
                val effectiveRound = reviewAt?.trim()?.takeIf(String::isNotEmpty) ?: askId.substringAfter('@', "").trim()
                val effective = controller.effectiveDeliveryFor(
                    address.id,
                    effectiveRound,
                    persona.core.contracts.api.TaskAnswerDelivery.fromWire(reply.delivered),
                )
                val (message, style) = when (effective) {
                    persona.core.contracts.api.TaskAnswerDelivery.Pending -> askPendingToast to FeedbackStyle.Info
                    persona.core.contracts.api.TaskAnswerDelivery.RecordedForSupervisor -> askRecordedToast to FeedbackStyle.Info
                    persona.core.contracts.api.TaskAnswerDelivery.RecordedRefused -> askRefusedToast to FeedbackStyle.Info
                    persona.core.contracts.api.TaskAnswerDelivery.Delivered -> acceptedToast to FeedbackStyle.Success
                }
                feedback?.notice(message, style)
            }
        }
    }

    fun runUndoDismiss(review: DecisionReview) {
        val reviewAt = review.reviewAt?.trim()?.takeIf(String::isNotEmpty) ?: return
        val dismissalId = review.dismissalId?.trim()?.takeIf(String::isNotEmpty) ?: return
        actionError = null
        scope.launch {
            controller.undoDismissDecision(address, reviewAt, dismissalId).onSuccess {
                if (dismissReceipt?.dismissalId == dismissalId) dismissReceipt = null
                feedback?.notice(askUndoneToast, FeedbackStyle.Success)
            }.onFailure { err ->
                actionError = if (CoreTaskDetailFormat.isUnsupportedRouteError(err)) {
                    dismissUnsupportedError
                } else {
                    err.message?.takeIf(String::isNotBlank) ?: fallbackError
                }
            }
        }
    }

    fun runDismissDecision(reviewAt: String) {
        actionError = null
        scope.launch {
            controller.dismissDecision(address, reviewAt).onSuccess { review ->
                val resolved = DecisionReview(
                    reviewAt = review.reviewAt?.takeIf(String::isNotBlank) ?: reviewAt,
                    dismissalId = review.dismissalId,
                )
                if (!resolved.dismissalId.isNullOrBlank()) {
                    dismissReceipt = resolved
                    feedback?.notice(
                        askDismissedToast,
                        FeedbackAction(undoActionLabel) { runUndoDismiss(resolved) },
                        FeedbackStyle.Info,
                    )
                } else {
                    feedback?.notice(askDismissedToast, FeedbackStyle.Info)
                }
            }.onFailure { err ->
                actionError = if (CoreTaskDetailFormat.isUnsupportedRouteError(err)) {
                    dismissUnsupportedError
                } else {
                    err.message?.takeIf(String::isNotBlank) ?: fallbackError
                }
            }
        }
    }

    JListPage(
        title = title,
        modifier = modifier.testTag("core-task-detail-screen"),
        onBack = onBack,
        largeTitle = false,
        refreshing = detailRead.load is TaskLoadState.Loading && detail != null,
        onRefresh = { commGrantsRefresh++; scope.launch { controller.openDetail(address.id) } },
        actions = {
            if (canWrite && detail != null) {
                Box {
                    JIconButton(
                        icon = PersonaIcons.moreMenu,
                        contentDescription = stringResource(R.string.agents_tasks_kernel_task_actions),
                        onClick = { overlays.menuOpen = true },
                        enabled = !busy,
                        modifier = Modifier.testTag("core-detail-menu"),
                    )
                    CoreTaskDetailMenu(
                        expanded = overlays.menuOpen,
                        detail = detail,
                        placement = placement,
                        onDismiss = { overlays.menuOpen = false },
                        onEdit = { overlays.editOpen = true },
                        onToggleSeen = { seen ->
                            runAction(if (seen) seenToast else unseenToast) { controller.setSeen(address, seen) }
                        },
                        onToggleQuiet = onToggleQuiet,
                        onDoneCheck = { runAction { controller.doneCheck(address, apply = false) } },
                        onRetry = { runAction(retriedToast) { controller.retry(address) } },
                        onAddBlocker = { overlays.addBlockerOpen = true },
                        onRecordDecision = { overlays.decisionForm = CoreTaskDecisionForm() },
                        onAddLink = { overlays.addLinkOpen = true },
                        onHandOver = { overlays.handoverOpen = true },
                        onLinkAgent = { overlays.linkAgentOpen = true },
                        onDelete = onDelete,
                    )
                }
            }
            trailingHeaderActions?.invoke(this)
        },
    ) {
        if (detail == null) {
            coreTaskDetailEmptyOrError(detailRead.load, onBack) {
                scope.launch { controller.openDetail(address.id) }
            }
            return@JListPage
        }
        val content = detail.task.content
        val terminal = TasksKernelFormat.isTerminal(detail.task.summary.phase)
        val openLink: (String) -> Unit = { link -> try { uriHandler.openUri(link) } catch (_: Exception) {} }
        actionError?.let { error ->
            item(key = "core-detail-action-error") {
                JNotice(
                    text = error,
                    status = Status.NeedsYou,
                    icon = PersonaIcons.error,
                    modifier = Modifier.testTag("core-detail-action-error"),
                )
                Spacer(Modifier.height(Tokens.Space.s))
            }
        }
        item(key = "core-detail-header") {
            CoreTaskDetailHeaderCard(
                detail = detail,
                canWrite = canWrite,
                busy = busy,
                placement = placement,
                onToggleQuiet = onToggleQuiet,
                onDelete = onDelete,
                onToggleDone = { done ->
                    runAction(if (done) completedToast else reopenedToast) {
                        controller.patchTask(address, CoreTaskPatch(done = done))
                    }
                },
                onEdit = { overlays.editOpen = true },
                onDoneCheck = { runAction { controller.doneCheck(address, apply = false) } },
                onHandOver = { overlays.handoverOpen = true },
            )
        }
        CoreTaskDetailFormat.visibleStage(content.stage, content.stageKind)?.let { stage ->
            item(key = "core-detail-stage") {
                Spacer(Modifier.height(Tokens.Space.m))
                JCard(modifier = Modifier.fillMaxWidth().testTag("core-detail-stage-card")) {
                    TodoStageBar(stage = stage, done = terminal || content.doneAt != null)
                }
            }
        }
        if (CoreTaskDetailFormat.hasStartFailure(content, terminal)) {
            item(key = "core-detail-start-failure") {
                Spacer(Modifier.height(Tokens.Space.m))
                CoreTaskStartFailureCard(
                    startError = content.startError,
                    failure = content.startFailure,
                    retryWith = content.retryWith,
                    canWrite = canWrite,
                    busy = busy,
                    onRetry = { launcher ->
                        runAction(retriedToast) {
                            controller.retry(address, CoreTaskRetry(launcher = launcher))
                        }
                    },
                )
            }
        }
        val isDecisionAsk = content.ask?.outcome == "decide"
        val activeDismissal = activeDecisionDismissal(isDecisionAsk, content.decisionReview, content.ask?.askedAt, dismissReceipt)
        if (activeDismissal != null) {
            item(key = "core-detail-ask-dismissed") {
                Spacer(Modifier.height(Tokens.Space.m))
                CoreTaskAskDismissedCard(
                    canWrite = canWrite,
                    busy = busy,
                    onUndoDismiss = { runUndoDismiss(activeDismissal) },
                )
            }
        } else {
            val openAsk = content.ask
            if (openAsk != null) {
                val reviewAt = CoreTaskDetailFormat.effectiveReviewAt(content.decisionReview, openAsk)
                item(key = "core-detail-ask") {
                    Spacer(Modifier.height(Tokens.Space.m))
                    CoreTaskAskCardHost(
                        address = address,
                        controller = controller,
                        ask = openAsk,
                        agents = content.agents,
                        reviewAt = reviewAt,
                        isDecisionAsk = isDecisionAsk,
                        canWrite = canWrite,
                        busy = busy,
                        overlays = overlays,
                        acceptedToast = acceptedToast,
                        fallbackError = fallbackError,
                        onActionError = { actionError = it },
                        onAnsweredFeedback = ::showAnsweredFeedback,
                        onDismissDecision = { reviewAt?.let(::runDismissDecision) },
                        onOpenTerminal = onOpenTerminal,
                    )
                }
            } else if (latestTaskDelivery != null) {
                item(key = "core-detail-recorded-delivery") {
                    Spacer(Modifier.height(Tokens.Space.m))
                    CoreTaskRecordedDeliveryCard(
                        address = address,
                        controller = controller,
                        record = latestTaskDelivery,
                        agents = content.agents,
                        canWrite = canWrite,
                        busy = busy,
                        acceptedToast = acceptedToast,
                        fallbackError = fallbackError,
                        onActionError = { actionError = it },
                        onOpenTerminal = onOpenTerminal,
                    )
                }
            }
        }
        doneCheck?.let { check ->
            item(key = "core-detail-done-check") {
                Spacer(Modifier.height(Tokens.Space.m))
                CoreTaskDoneCheckCard(
                    check = check,
                    canWrite = canWrite,
                    busy = busy,
                    onApply = { runAction(completedToast) { controller.doneCheck(address, apply = true) } },
                )
            }
        }
        coreTaskRecapSection(
            recap = detail.recap,
            hasRounds = detail.rounds.isNotEmpty(),
            onJumpToRounds = { roundsExpanded = true },
        )
        coreTaskCommunicationGrantsSection(commGrantsState, machines)
        coreTaskDependencySections(
            gates = detail.gates,
            blocks = detail.blocks,
            canWrite = canWrite,
            terminal = terminal,
            busy = busy,
            onOpenTask = { targetId -> onOpenTask(TaskAddress(address.manager, targetId)) },
            onOpenLink = openLink,
            onMarkManualDone = { gate ->
                runAction(blockerDoneToast) { controller.satisfyBlocker(address, gate.id) }
            },
            onRemoveBlocker = { gate ->
                runAction(blockerRemovedToast) { controller.removeBlocker(address, gate.id) }
            },
            onAddBlocker = { overlays.addBlockerOpen = true },
        )
        coreTaskDetailBodySections(
            detail = detail,
            canWrite = canWrite,
            busy = busy,
            imagesState = imagesState,
            imagesScope = scope,
            roundsExpanded = roundsExpanded,
            onToggleRounds = { roundsExpanded = !roundsExpanded },
            showRevisedDecisions = showRevisedDecisions,
            onToggleShowRevisedDecisions = { showRevisedDecisions = !showRevisedDecisions },
            onAddDecision = { overlays.decisionForm = CoreTaskDecisionForm() },
            onReviseDecision = { decision -> overlays.decisionForm = CoreTaskDecisionForm(supersedes = decision) },
            onUnlinkDecisionRevision = { decision -> overlays.unlinkDecisionTarget = decision },
            onAddLink = { overlays.addLinkOpen = true },
            onRemoveLink = { link -> overlays.removeLinkTarget = link },
            onHandOver = { overlays.handoverOpen = true },
            onLinkAgent = { overlays.linkAgentOpen = true },
            onUnlinkAgent = { agent -> overlays.unlinkAgentTarget = agent },
            timeline = timelineRead.value.takeIf { timelineRead.key == address.id },
            timelineLoading = timelineRead.load is TaskLoadState.Loading && timelineRead.key == address.id,
            onOpenSession = onOpenSession,
            onOpenLink = openLink,
            shownAgentKey = shownAgentKey,
            showLinkedAgentsInPane = showLinkedAgentsInPane,
        )
    }

    CoreTaskDetailOverlays(
        address = address,
        detail = detail,
        controller = controller,
        busy = busy,
        machines = machines,
        sessions = sessions,
        loadLaunchers = loadLaunchers,
        overlays = overlays,
        onActionError = { actionError = it },
        onDeleted = { (onDeleted ?: onBack)?.invoke() },
    )
    CoreTaskCommunicationGrantsDialog(commGrantsState, machines)
}

private fun activeDecisionDismissal(
    isDecisionAsk: Boolean,
    serverReview: DecisionReview?,
    askedAt: String?,
    dismissReceipt: DecisionReview?,
): DecisionReview? {
    if (!isDecisionAsk) return null
    if (serverReview != null) return serverReview.takeIf { !it.dismissalId.isNullOrBlank() }
    val expectedReviewAt = askedAt?.trim()?.takeIf(String::isNotEmpty)
    return dismissReceipt?.takeIf { local ->
        !local.dismissalId.isNullOrBlank() && (expectedReviewAt == null || local.reviewAt == expectedReviewAt)
    }
}

@Composable
private fun CoreTaskDetailMenu(
    expanded: Boolean,
    detail: CoreTaskDetail,
    placement: SecondaryPlacement,
    onDismiss: () -> Unit,
    onEdit: () -> Unit,
    onToggleSeen: (Boolean) -> Unit,
    onToggleQuiet: (Boolean) -> Unit,
    onDoneCheck: () -> Unit,
    onRetry: () -> Unit,
    onAddBlocker: () -> Unit,
    onRecordDecision: () -> Unit,
    onAddLink: () -> Unit,
    onHandOver: () -> Unit,
    onLinkAgent: () -> Unit,
    onDelete: () -> Unit,
) {
    val content = detail.task.content
    val isSeen = content.seenAt != null
    val isQuiet = content.quiet
    val terminal = TasksKernelFormat.isTerminal(detail.task.summary.phase)
    val actions = placement.menu(buildList {
        add(null to JAction(stringResource(R.string.agents_tasks_kernel_edit_action), PersonaIcons.edit, onClick = onEdit))
        add(
            null to JAction(
                label = stringResource(if (isSeen) R.string.agents_tasks_kernel_mark_unseen else R.string.agents_tasks_kernel_mark_seen),
                icon = PersonaIcons.view,
                onClick = { onToggleSeen(!isSeen) },
            ),
        )
        if (placement.more(TaskQuiet)) add(
            TaskQuiet to JAction(
                label = stringResource(if (isQuiet) R.string.agents_tasks_kernel_unmute else R.string.agents_tasks_kernel_mute),
                icon = if (isQuiet) PersonaIcons.unmute else PersonaIcons.muted,
                onClick = { onToggleQuiet(!isQuiet) },
            ),
        )
        add(null to JAction(stringResource(R.string.agents_tasks_kernel_decision_add_title), PersonaIcons.add, onClick = onRecordDecision))
        add(null to JAction(stringResource(R.string.agents_tasks_kernel_link_add), PersonaIcons.link, onClick = onAddLink))
        if (!terminal) {
            add(null to JAction(stringResource(R.string.agents_tasks_kernel_hand_over_action), PersonaIcons.handToAI, onClick = onHandOver))
            add(null to JAction(stringResource(R.string.agents_tasks_kernel_agent_link_action), PersonaIcons.agents, onClick = onLinkAgent))
            add(TaskDoneCheck to JAction(stringResource(R.string.agents_tasks_kernel_done_check_action), PersonaIcons.success, onClick = onDoneCheck))
            add(null to JAction(stringResource(R.string.agents_tasks_kernel_retry_action), PersonaIcons.retry, onClick = onRetry))
            add(null to JAction(stringResource(R.string.agents_tasks_kernel_add_blocker), PersonaIcons.add, onClick = onAddBlocker))
        }
        if (placement.more(TaskDelete)) add(
            TaskDelete to JAction(
                label = stringResource(R.string.agents_tasks_kernel_delete_title),
                icon = PersonaIcons.delete,
                destructive = true,
                separatorBefore = true,
                onClick = onDelete,
            ),
        )
    })
    JMenu(expanded = expanded, onDismiss = onDismiss, actions = actions)
}

private fun LazyListScope.coreTaskDetailEmptyOrError(
    load: TaskLoadState<CoreTaskDetail>,
    onBack: (() -> Unit)?,
    onRetry: () -> Unit,
) {
    when (load) {
        TaskLoadState.Idle, is TaskLoadState.Loading -> item(key = "core-detail-loading") {
            JLoading(text = stringResource(R.string.agents_tasks_kernel_detail_loading))
        }
        is TaskLoadState.Failed -> item(key = "core-detail-failed") {
            JEmptyState(
                title = stringResource(R.string.agents_tasks_kernel_detail_load_failed),
                description = load.error.message?.takeIf(String::isNotBlank)
                    ?: stringResource(R.string.agents_tasks_kernel_load_failed_body),
                icon = PersonaIcons.error,
                action = {
                    Row(horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                        JButton(
                            text = stringResource(persona.core.designsystem.R.string.designsystem_retry),
                            onClick = onRetry,
                            kind = JButtonKind.Primary,
                            size = JButtonSize.Medium,
                        )
                        if (onBack != null) {
                            JButton(
                                text = stringResource(R.string.agents_tasks_kernel_go_back),
                                onClick = onBack,
                                kind = JButtonKind.Secondary,
                                size = JButtonSize.Medium,
                            )
                        }
                    }
                },
            )
        }
        is TaskLoadState.Loaded -> Unit
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun CoreTaskDetailHeaderCard(
    detail: CoreTaskDetail,
    canWrite: Boolean,
    busy: Boolean,
    placement: SecondaryPlacement,
    onToggleQuiet: (Boolean) -> Unit,
    onDelete: () -> Unit,
    onToggleDone: (Boolean) -> Unit,
    onEdit: () -> Unit,
    onDoneCheck: () -> Unit,
    onHandOver: () -> Unit,
) {
    val summary = detail.task.summary
    val content = detail.task.content
    val isDone = content.doneAt != null
    val terminal = TasksKernelFormat.isTerminal(summary.phase)
    val leadWithHandOver = !isDone && !terminal && !CoreTaskHandoverSupport.hasActiveLinkedAgent(content.agents)
    val status = TasksKernelFormat.phaseStatus(summary.phase)
    val activeGates = detail.gates.any { it.state == CoreTaskGate.State.Active }
    val showWait = !(summary.wait?.kind == TaskWaitKind.Dependency && activeGates)
    val waitText = if (showWait) TasksKernelFormat.waitSummary(summary.wait)?.text() else null

    JCard(status = status) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            Text(
                text = summary.title.raw,
                style = PersonaTheme.type.title,
                color = PersonaTheme.palette.ink,
            )
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                JTag(text = TasksKernelFormat.statusText(summary).text(), status = status)
                if (content.quiet) JTag(text = stringResource(R.string.agents_tasks_kernel_muted_tag))
                if (content.seenAt != null) JTag(text = stringResource(R.string.agents_tasks_kernel_seen_tag))
            }
            if (!waitText.isNullOrBlank()) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                    JIcon(PersonaIcons.time, null, tint = PersonaTheme.palette.ink2)
                    Text(text = waitText, style = PersonaTheme.type.callout, color = PersonaTheme.palette.ink2)
                }
            }
            if (canWrite) {
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                ) {
                    if (leadWithHandOver) {
                        JButton(
                            text = stringResource(R.string.agents_tasks_kernel_hand_over_action),
                            onClick = onHandOver,
                            kind = JButtonKind.Primary,
                            size = JButtonSize.Medium,
                            icon = PersonaIcons.handToAI,
                            enabled = !busy,
                            modifier = Modifier.testTag("core-detail-hand-over"),
                        )
                    }
                    JButton(
                        text = stringResource(if (isDone) R.string.agents_tasks_kernel_reopen else R.string.agents_tasks_kernel_complete),
                        onClick = { onToggleDone(!isDone) },
                        kind = if (isDone || leadWithHandOver) JButtonKind.Secondary else JButtonKind.Primary,
                        size = JButtonSize.Medium,
                        icon = if (isDone) PersonaIcons.retry else PersonaIcons.done,
                        enabled = !busy,
                        modifier = Modifier.testTag("core-detail-toggle-done"),
                    )
                    if (!isDone && !terminal && !leadWithHandOver) {
                        JButton(
                            text = stringResource(R.string.agents_tasks_kernel_hand_over_action),
                            onClick = onHandOver,
                            kind = JButtonKind.Secondary,
                            size = JButtonSize.Medium,
                            icon = PersonaIcons.handToAI,
                            enabled = !busy,
                            modifier = Modifier.testTag("core-detail-hand-over"),
                        )
                    }
                    for (action in placement.order(listOf(TaskDoneCheck, TaskQuiet, TaskDelete)).filter(placement::pinned)) {
                        when (action) {
                            TaskDoneCheck -> if (!isDone) JButton(
                                text = stringResource(R.string.agents_tasks_kernel_done_check_action),
                                onClick = onDoneCheck,
                                kind = JButtonKind.Secondary,
                                size = JButtonSize.Medium,
                                enabled = !busy,
                                modifier = Modifier.testTag("core-detail-done-check"),
                            )
                            TaskQuiet -> JButton(
                                text = stringResource(if (content.quiet) R.string.agents_tasks_kernel_unmute else R.string.agents_tasks_kernel_mute),
                                onClick = { onToggleQuiet(!content.quiet) },
                                kind = JButtonKind.Secondary,
                                enabled = !busy,
                            )
                            TaskDelete -> JButton(
                                text = stringResource(R.string.agents_tasks_kernel_delete_title),
                                onClick = onDelete,
                                kind = JButtonKind.Destructive,
                                enabled = !busy,
                            )
                            else -> Unit
                        }
                    }
                    JButton(
                        text = stringResource(R.string.agents_tasks_kernel_edit_action),
                        onClick = onEdit,
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Medium,
                        icon = PersonaIcons.edit,
                        enabled = !busy,
                        modifier = Modifier.testTag("core-detail-edit"),
                    )
                }
            }
        }
    }
}

@Composable
private fun CoreTaskDoneCheckCard(
    check: CoreTaskDoneCheck,
    canWrite: Boolean,
    busy: Boolean,
    onApply: () -> Unit,
) {
    val tone = TasksKernelFormat.doneCheckVerdictStatus(check.verdict)
    JCard(status = tone, modifier = Modifier.testTag("core-detail-done-check-card")) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                Text(
                    text = stringResource(R.string.agents_tasks_kernel_done_check_title),
                    style = PersonaTheme.type.headline,
                    color = PersonaTheme.palette.ink,
                    modifier = Modifier.weight(1f),
                )
                JTag(text = stringResource(TasksKernelFormat.doneCheckVerdictLabelRes(check.verdict)), status = tone)
            }
            if (check.reason.isNotBlank()) {
                Text(text = check.reason, style = PersonaTheme.type.callout, color = PersonaTheme.palette.ink2)
            }
            if (canWrite && check.wouldClose && check.applied != true) {
                JButton(
                    text = stringResource(R.string.agents_tasks_kernel_done_check_apply),
                    onClick = onApply,
                    kind = JButtonKind.Primary,
                    size = JButtonSize.Small,
                    enabled = !busy,
                )
            }
        }
    }
}

private fun LazyListScope.coreTaskDetailBodySections(
    detail: CoreTaskDetail,
    canWrite: Boolean,
    busy: Boolean,
    imagesState: CoreTaskImagesState,
    imagesScope: kotlinx.coroutines.CoroutineScope,
    roundsExpanded: Boolean,
    onToggleRounds: () -> Unit,
    showRevisedDecisions: Boolean,
    onToggleShowRevisedDecisions: () -> Unit,
    onAddDecision: () -> Unit,
    onReviseDecision: (TodoDecision) -> Unit,
    onUnlinkDecisionRevision: (TodoDecision) -> Unit,
    onAddLink: () -> Unit,
    onRemoveLink: (CoreTaskLink) -> Unit,
    onHandOver: () -> Unit,
    onLinkAgent: () -> Unit,
    onUnlinkAgent: (TodoAgent) -> Unit,
    timeline: CoreTaskTimeline?,
    timelineLoading: Boolean,
    onOpenSession: (SessionKey) -> Unit,
    onOpenLink: (String) -> Unit,
    shownAgentKey: SessionKey? = null,
    showLinkedAgentsInPane: Boolean = false,
) {
    val content = detail.task.content
    val terminal = TasksKernelFormat.isTerminal(detail.task.summary.phase)
    coreTaskResultsSection(results = detail.results, onOpenLink = onOpenLink)
    coreTaskBriefSection(
        brief = CoreTaskDetailFormat.briefView(
            brief = content.brief,
            taskTitle = detail.task.summary.title.raw,
            hasDetailCriteria = detail.criteria.isNotEmpty(),
        ),
    )
    if (content.notes.isNotBlank()) {
        item(key = "core-detail-notes-header") {
            JSectionHeader(stringResource(R.string.agents_tasks_kernel_notes_title))
        }
        item(key = "core-detail-notes") {
            JGroupItem(GroupPosition.Single) {
                Box(Modifier.padding(Tokens.Space.l)) {
                    Text(text = content.notes, style = PersonaTheme.type.body, color = PersonaTheme.palette.ink)
                }
            }
        }
    }
    coreTaskImagesSection(state = imagesState, scope = imagesScope)
    if (detail.criteria.isNotEmpty()) {
        item(key = "core-detail-criteria-header") {
            JSectionHeader(stringResource(R.string.agents_tasks_kernel_criteria_title), count = detail.criteria.size)
        }
        detail.criteria.forEachIndexed { index, criterion ->
            item(key = "core-detail-criterion-$index") {
                JGroupItem(GroupPosition.of(index, detail.criteria.size)) {
                    val icon = when (criterion.state) {
                        CoreTaskDetail.Criterion.State.Met -> PersonaIcons.successFilled
                        CoreTaskDetail.Criterion.State.NotMet -> PersonaIcons.error
                        CoreTaskDetail.Criterion.State.Dropped -> PersonaIcons.end
                        CoreTaskDetail.Criterion.State.Unchecked, CoreTaskDetail.Criterion.State.Unknown -> PersonaIcons.notChecked
                    }
                    JRow(
                        title = criterion.criterion,
                        subtitle = criterion.evidence?.takeIf(String::isNotBlank),
                        leadingIcon = icon,
                        titleLines = 3,
                    )
                }
            }
        }
    }
    coreTaskAgentsSection(
        agents = content.agents,
        canWrite = canWrite,
        terminal = terminal,
        busy = busy,
        onOpenSession = onOpenSession,
        onLinkAgent = onLinkAgent,
        onUnlinkAgent = onUnlinkAgent,
        shownAgentKey = shownAgentKey,
        showInPane = showLinkedAgentsInPane,
    )
    coreTaskExternalRunSection(externalRun = content.externalRun, onOpenLink = onOpenLink)
    coreTaskDecisionsSection(
        decisions = detail.decisions,
        showRevised = showRevisedDecisions,
        onToggleShowRevised = onToggleShowRevisedDecisions,
        canWrite = canWrite,
        busy = busy,
        onAddDecision = onAddDecision,
        onReviseDecision = onReviseDecision,
        onUnlinkDecisionRevision = onUnlinkDecisionRevision,
    )
    coreTaskLinksSection(
        links = detail.links,
        canWrite = canWrite,
        busy = busy,
        onOpenLink = onOpenLink,
        onAddLink = onAddLink,
        onRemoveLink = onRemoveLink,
    )
    coreTaskHandoffsSection(
        handoffs = detail.handoffs,
        canWrite = canWrite,
        terminal = terminal,
        busy = busy,
        onHandOver = onHandOver,
    )
    coreTaskRoundsSection(
        rounds = detail.rounds,
        expanded = roundsExpanded,
        onToggle = onToggleRounds,
    )
    if (timelineLoading && timeline == null) {
        item(key = "core-detail-timeline-loading") {
            JSectionHeader(stringResource(R.string.agents_tasks_kernel_timeline_title))
            JLoading(text = stringResource(R.string.agents_tasks_kernel_timeline_loading))
        }
    } else if (timeline != null && timeline.events.isNotEmpty()) {
        item(key = "core-detail-timeline-header") {
            JSectionHeader(
                title = stringResource(R.string.agents_tasks_kernel_timeline_title),
                count = timeline.events.size,
                modifier = Modifier.testTag("core-detail-timeline-header"),
            )
        }
        timeline.events.forEachIndexed { index, event ->
            item(key = "core-detail-timeline-$index") {
                JGroupItem(GroupPosition.of(index, timeline.events.size)) {
                    JRow(
                        title = stringResource(TasksKernelFormat.timelineLabelRes(event.kind)),
                        value = TasksKernelFormat.formatTimestamp(event.at),
                        leadingIcon = TasksKernelFormat.timelineIcon(event.kind),
                    )
                }
            }
        }
    }
    val facts = buildList {
        add(R.string.agents_tasks_kernel_meta_created to TasksKernelFormat.formatTimestamp(content.createdAt))
        content.doneAt?.let { add(R.string.agents_tasks_kernel_meta_completed to TasksKernelFormat.formatTimestamp(it)) }
        content.seenAt?.let { add(R.string.agents_tasks_kernel_meta_seen to TasksKernelFormat.formatTimestamp(it)) }
    }
    item(key = "core-detail-meta-header") {
        JSectionHeader(stringResource(R.string.agents_tasks_kernel_meta_title))
    }
    facts.forEachIndexed { index, (labelRes, value) ->
        item(key = "core-detail-meta-$index") {
            JGroupItem(GroupPosition.of(index, facts.size)) {
                JRow(title = stringResource(labelRes), value = value)
            }
        }
    }
}

@Composable
internal fun CoreTaskEditSheet(
    address: TaskAddress,
    detail: CoreTaskDetail,
    controller: CoreTasksController,
    onDismiss: () -> Unit,
    onSaved: () -> Unit,
) {
    var title by remember { mutableStateOf(detail.task.summary.title.raw) }
    var notes by remember { mutableStateOf(detail.task.content.notes) }
    var done by remember { mutableStateOf(detail.task.content.doneAt != null) }
    var saving by remember { mutableStateOf(false) }
    var errorText by remember { mutableStateOf<String?>(null) }
    val scope = rememberCoroutineScope()
    val fallbackError = stringResource(R.string.agents_tasks_kernel_action_failed)

    JSheet(
        onDismiss = onDismiss,
        title = stringResource(R.string.agents_tasks_kernel_edit_task),
        dismissible = !saving,
        scrollable = true,
    ) {
        Column(
            modifier = Modifier.fillMaxWidth().imePadding(),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            errorText?.let { JNotice(text = it, status = Status.NeedsYou, icon = PersonaIcons.error) }
            JTextField(
                value = title,
                onValueChange = { title = it },
                label = stringResource(R.string.agents_tasks_kernel_field_title),
                singleLine = true,
                enabled = !saving,
                modifier = Modifier.fillMaxWidth().testTag("core-task-edit-title"),
            )
            JTextField(
                value = notes,
                onValueChange = { notes = it },
                label = stringResource(R.string.agents_tasks_kernel_field_notes),
                minLines = 3,
                maxLines = 8,
                enabled = !saving,
                readingContent = true,
                modifier = Modifier.fillMaxWidth().testTag("core-task-edit-notes"),
            )
            JSwitchRow(
                title = stringResource(R.string.agents_tasks_kernel_meta_completed),
                checked = done,
                onCheckedChange = { done = it },
                enabled = !saving,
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
                    enabled = !saving,
                )
                JButton(
                    text = stringResource(R.string.agents_tasks_kernel_save_action),
                    onClick = {
                        if (title.isBlank() || saving) return@JButton
                        saving = true
                        errorText = null
                        scope.launch {
                            val result = controller.patchTask(
                                address,
                                CoreTaskPatch(title = title.trim(), notes = notes, done = done),
                            )
                            saving = false
                            result.onSuccess { onSaved() }.onFailure { error ->
                                errorText = error.message?.takeIf(String::isNotBlank) ?: fallbackError
                            }
                        }
                    },
                    kind = JButtonKind.Primary,
                    size = JButtonSize.Medium,
                    enabled = title.isNotBlank() && !saving,
                    loading = saving,
                    modifier = Modifier.testTag("core-task-edit-save"),
                )
            }
        }
    }
}
