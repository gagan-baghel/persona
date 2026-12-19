package persona.feature.settings

import android.content.res.Resources
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import java.time.Instant
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.launch
import persona.core.contracts.DirectionTaskState
import persona.core.contracts.DirectionTree
import persona.core.contracts.api.DirectionDetailRead
import persona.core.contracts.api.DirectionEndedTask
import persona.core.contracts.api.DirectionFiledSession
import persona.core.contracts.api.ExternalDirectionInfo
import persona.core.contracts.api.ExternalSourcesApi
import persona.core.contracts.api.ExternalTodoInfo
import persona.core.contracts.api.isDirectionNotFound
import persona.core.contracts.api.isDirectionSessionsUnsupported
import persona.core.contracts.generated.TodoListSection
import persona.core.contracts.generated.TodoPhase
import persona.core.contracts.api.isDirectionWriteForbidden
import persona.core.designsystem.FeedbackAction
import persona.core.designsystem.FeedbackNotice
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIcon
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JListPage
import persona.core.designsystem.JLoading
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRow
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JStatusDot
import persona.core.designsystem.JTag
import persona.core.designsystem.JToastHost
import persona.core.designsystem.JToastState
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.Tone
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.rememberToastState
import persona.core.domain.externalsources.ExternalSourcesDraft

private const val DIRECTION_LIST_FIRST_COUNT = 5

internal enum class DirectionTaskBadge {
    NeedsYou,
    Working,
    Waiting,
    Review,
    Stuck,
    Planned,
}

internal data class DirectionActiveTaskRow(
    val id: String,
    val title: String,
    val badge: DirectionTaskBadge,
)

private class DirectionDetailController {
    var attempt by mutableIntStateOf(0)
    var loading by mutableStateOf(true)
    var error by mutableStateOf<String?>(null)
    var directions by mutableStateOf<List<ExternalDirectionInfo>?>(null)
    var todos by mutableStateOf<List<ExternalTodoInfo>>(emptyList())
    var detail by mutableStateOf<DirectionDetailRead?>(null)
    var detailSupported by mutableStateOf(true)
    var detailGone by mutableStateOf(false)
    var detailError by mutableStateOf<String?>(null)
    var endedTasks by mutableStateOf<List<DirectionEndedTask>>(emptyList())
    var hasMoreEnded by mutableStateOf(false)
    var loadingMoreEnded by mutableStateOf(false)
    var movingSession by mutableStateOf(false)
    var writeForbidden by mutableStateOf(false)
    var showRenameSheet by mutableStateOf(false)
    var showNotesSheet by mutableStateOf(false)
    var actionSession by mutableStateOf<DirectionFiledSession?>(null)
    var moveSession by mutableStateOf<DirectionFiledSession?>(null)
}

/**
 * Direction detail page showing direction metadata & notes, full active and collapsible completed tasks,
 * filed sessions (`direction_sessions`) with move/remove + Undo, and external source bindings.
 *
 * Aligned with Web `DirectionDetail.tsx`, `DirectionFiledSessionsCard.tsx`, `DirectionNotes.tsx`,
 * `MoveToDirectionDialog.tsx`, and the completed-tasks direction overview in #31275.
 */
@Composable
internal fun DirectionDetailPage(
    api: ExternalSourcesApi,
    directionId: String,
    onBack: () -> Unit,
    onOpenTodo: ((String) -> Unit)? = null,
    onOpenSession: ((machineId: String, sessionId: String, assistant: Boolean) -> Unit)? = null,
    onBindingsChanged: (() -> Unit)? = null,
    onDirectionChanged: (() -> Unit)? = null,
    canWrite: Boolean = true,
    directionTree: DirectionTree? = null,
    nowMillis: () -> Long = System::currentTimeMillis,
) {
    val res = LocalResources.current
    val scope = rememberCoroutineScope()
    val toast = rememberToastState()
    val state = remember(api, directionId) { DirectionDetailController() }
    var showAllActive by rememberSaveable(directionId) { mutableStateOf(false) }
    var completedExpandedOverride by rememberSaveable(directionId) { mutableStateOf<Boolean?>(null) }
    var showAllSessions by rememberSaveable(directionId) { mutableStateOf(false) }

    LaunchedEffect(api, directionId, state.attempt) {
        loadDirectionData(api, directionId, res, state)
    }

    val direction = state.directions?.firstOrNull { it.id == directionId }
    val untitled = stringResource(R.string.settings_ext_src_untitled)
    val pageTitle = state.detail?.name?.trim()?.takeIf { it.isNotEmpty() }
        ?: direction?.displayTitle?.ifBlank { null }
        ?: directionTree?.direction(directionId)?.takeIf { !it.secretary }?.name?.trim()?.takeIf { it.isNotEmpty() }
        ?: if (direction != null || state.detail != null) untitled
        else stringResource(R.string.settings_ext_src_direction_details)

    val effectiveCanWrite = canWrite && !state.writeForbidden
    val isEnded = state.detail?.isEnded == true || direction?.ended == true
    val directionPresent = !state.detailGone && (direction != null || state.detail != null)
    val activeTasks = remember(directionTree, state.todos, directionId) {
        resolveActiveTasks(directionTree, state.todos, directionId, nowMillis())
    }
    val completedTasks = remember(state.detail, state.endedTasks, state.todos, directionId) {
        if (state.detail != null) state.endedTasks
        else ExternalSourcesDraft.completedTodosForDirection(state.todos, directionId)
    }
    val completedExpanded = completedExpandedOverride ?: activeTasks.isEmpty()
    val orderedSessions = remember(state.detail?.sessions) {
        ExternalSourcesDraft.orderFiledSessions(state.detail?.sessions.orEmpty())
    }
    val currentNotes = state.detail?.notes ?: direction?.notes.orEmpty()
    val currentNotesAt = state.detail?.notesAt ?: direction?.notesAt
    val connectionsState = if (direction != null) {
        rememberExternalSourceConnectionsState(api, "direction", directionId)
    } else null

    val performMove: (DirectionFiledSession, String, String?) -> Unit = { session, target, targetName ->
        executeSessionMove(
            api = api,
            scope = scope,
            res = res,
            toast = toast,
            state = state,
            directionId = directionId,
            session = session,
            target = target,
            targetName = targetName,
            onDirectionChanged = onDirectionChanged,
        )
    }

    BackHandler(onBack = onBack)

    Box(Modifier.fillMaxSize()) {
        JListPage(
            title = pageTitle,
            onBack = onBack,
            refreshing = state.loading && (state.directions != null || state.detail != null),
            onRefresh = { state.attempt++ },
            actions = {
                if (effectiveCanWrite && directionPresent && !isEnded) {
                    JIconButton(
                        icon = PersonaIcons.edit,
                        contentDescription = stringResource(R.string.settings_dir_rename),
                        onClick = { state.showRenameSheet = true },
                        modifier = Modifier.testTag("direction-edit-name-action"),
                    )
                }
            },
            modifier = Modifier.testTag("direction-detail-page"),
        ) {
            if (state.loading && state.directions == null && state.detail == null) {
                item("direction-loading") { JLoading() }
            }
            state.error?.let { err ->
                item("direction-error") {
                    JNotice(
                        text = err,
                        status = Status.NeedsYou,
                        actionLabel = stringResource(R.string.settings_ext_src_retry),
                        onAction = { state.attempt++ },
                    )
                }
            }
            if (state.detailGone || (state.directions != null && direction == null && state.detail == null)) {
                item("direction-unavailable") {
                    JNotice(
                        text = stringResource(R.string.settings_ext_src_direction_unavailable),
                        modifier = Modifier.padding(top = Tokens.Space.s).testTag("direction-unavailable-notice"),
                    )
                }
            }
            if (!effectiveCanWrite && directionPresent) {
                item("direction-readonly-notice") {
                    JNotice(
                        text = stringResource(R.string.settings_dir_readonly_notice),
                        modifier = Modifier.padding(top = Tokens.Space.s).testTag("direction-readonly-notice"),
                    )
                }
            }
            if (isEnded && directionPresent) {
                item("direction-ended-notice") {
                    JNotice(
                        text = stringResource(R.string.settings_dir_sessions_ended_readonly),
                        modifier = Modifier.padding(top = Tokens.Space.s).testTag("direction-ended-notice"),
                    )
                }
            }
            if (directionPresent) {
                directionNotesSection(
                    notes = currentNotes,
                    notesAt = currentNotesAt,
                    project = direction?.project,
                    canEdit = effectiveCanWrite && !isEnded,
                    nowMillis = nowMillis,
                    onEditNotes = { state.showNotesSheet = true },
                )
            }
            directionActiveTasksSection(
                tasks = activeTasks,
                untitled = untitled,
                showAll = showAllActive,
                onToggleShowAll = { showAllActive = !showAllActive },
                onOpenTodo = onOpenTodo,
            )
            directionCompletedTasksSection(
                tasks = completedTasks,
                untitled = untitled,
                expanded = completedExpanded,
                hasMore = state.detail != null && state.hasMoreEnded,
                loadingMore = state.loadingMoreEnded,
                onToggleExpanded = { completedExpandedOverride = !completedExpanded },
                onLoadMore = { loadMoreEndedTasks(api, scope, res, toast, state, directionId) },
                onOpenTodo = onOpenTodo,
            )
            if (state.detailSupported && !state.detailGone && (state.detail != null || state.detailError != null)) {
                directionFiledSessionsSection(
                    detail = state.detail,
                    detailError = state.detailError,
                    sessions = orderedSessions,
                    isEnded = isEnded,
                    canEdit = effectiveCanWrite && !isEnded,
                    showAll = showAllSessions,
                    nowMillis = nowMillis,
                    onToggleShowAll = { showAllSessions = !showAllSessions },
                    onRetry = { state.attempt++ },
                    onOpenSession = onOpenSession,
                    onOpenActions = { state.actionSession = it },
                )
            }
            if (direction != null && connectionsState != null) {
                externalSourceConnectionsItems(connectionsState)
            }
        }
        JToastHost(toast, Modifier.align(Alignment.TopCenter))
    }

    DirectionDetailOverlays(
        api = api,
        directionId = directionId,
        pageTitle = pageTitle,
        currentNotes = currentNotes,
        currentNotesAt = currentNotesAt,
        state = state,
        toast = toast,
        connectionsState = connectionsState,
        onBindingsChanged = onBindingsChanged,
        onDirectionChanged = onDirectionChanged,
        onMoveSession = performMove,
    )
}

private suspend fun loadDirectionData(
    api: ExternalSourcesApi,
    directionId: String,
    res: Resources,
    state: DirectionDetailController,
) {
    state.loading = true
    state.error = null
    state.detailError = null
    state.detailGone = false
    coroutineScope {
        launch {
            try {
                state.directions = api.directions()
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                state.error = ExternalSourcesText.writeErrorText(res, e)
            }
        }
        launch {
            state.todos = try {
                api.todos()
            } catch (e: CancellationException) {
                throw e
            } catch (_: Exception) {
                emptyList()
            }
        }
        launch {
            try {
                val read = api.readDirectionDetail(directionId)
                state.detail = read
                state.detailSupported = true
                state.endedTasks = read.endedTasks
                state.hasMoreEnded = read.more
            } catch (e: CancellationException) {
                throw e
            } catch (e: Exception) {
                when {
                    isDirectionNotFound(e) -> {
                        state.detail = null
                        state.detailGone = true
                    }
                    isDirectionSessionsUnsupported(e) -> {
                        state.detailSupported = false
                    }
                    else -> {
                        state.detailError = ExternalSourcesText.writeErrorText(res, e)
                    }
                }
            }
        }
    }
    state.loading = false
}

private fun loadMoreEndedTasks(
    api: ExternalSourcesApi,
    scope: CoroutineScope,
    res: Resources,
    toast: JToastState,
    state: DirectionDetailController,
    directionId: String,
) {
    val cursor = state.endedTasks.lastOrNull()?.id?.takeIf { it.isNotBlank() } ?: return
    if (state.loadingMoreEnded) return
    scope.launch {
        state.loadingMoreEnded = true
        try {
            val next = api.readDirectionDetail(directionId, before = cursor)
            val seen = state.endedTasks.mapTo(HashSet()) { it.id }
            val appended = next.endedTasks.filter { seen.add(it.id) }
            state.endedTasks = state.endedTasks + appended
            state.hasMoreEnded = next.more && appended.isNotEmpty()
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            toast.show(FeedbackNotice(ExternalSourcesText.writeErrorText(res, e), style = FeedbackStyle.Error))
        } finally {
            state.loadingMoreEnded = false
        }
    }
}

private fun executeSessionMove(
    api: ExternalSourcesApi,
    scope: CoroutineScope,
    res: Resources,
    toast: JToastState,
    state: DirectionDetailController,
    directionId: String,
    session: DirectionFiledSession,
    target: String,
    targetName: String?,
    onDirectionChanged: (() -> Unit)?,
) {
    if (state.movingSession) return
    scope.launch {
        state.movingSession = true
        try {
            val answer = api.fileSessionToDirection(session.machineId, session.sessionId, target)
            state.moveSession = null
            reloadDirectionDetailSilent(api, directionId, state)
            onDirectionChanged?.invoke()

            if (!answer.changed) {
                val msg = if (target.isNotEmpty() && !targetName.isNullOrBlank()) {
                    res.getString(R.string.settings_dir_sessions_already_in, targetName)
                } else {
                    res.getString(R.string.settings_dir_sessions_already_own)
                }
                toast.show(FeedbackNotice(msg, style = FeedbackStyle.Info))
            } else {
                val msg = if (target.isNotEmpty() && !targetName.isNullOrBlank()) {
                    res.getString(R.string.settings_dir_sessions_moved_to, targetName)
                } else {
                    res.getString(R.string.settings_dir_sessions_removed)
                }
                val undo = FeedbackAction(res.getString(R.string.settings_dir_sessions_undo)) {
                    scope.launch {
                        try {
                            api.fileSessionToDirection(session.machineId, session.sessionId, answer.previous)
                            reloadDirectionDetailSilent(api, directionId, state)
                            onDirectionChanged?.invoke()
                            toast.show(
                                FeedbackNotice(
                                    res.getString(R.string.settings_dir_sessions_undone),
                                    style = FeedbackStyle.Success,
                                ),
                            )
                        } catch (undoErr: CancellationException) {
                            throw undoErr
                        } catch (undoErr: Exception) {
                            val undoMsg = if (isDirectionSessionsUnsupported(undoErr)) {
                                res.getString(R.string.settings_dir_sessions_not_available)
                            } else {
                                res.getString(
                                    R.string.settings_dir_sessions_undo_failed,
                                    ExternalSourcesText.writeErrorText(res, undoErr),
                                )
                            }
                            toast.show(FeedbackNotice(undoMsg, style = FeedbackStyle.Error))
                        }
                    }
                }
                toast.show(FeedbackNotice(msg, action = undo, style = FeedbackStyle.Success))
            }
        } catch (e: CancellationException) {
            throw e
        } catch (e: Exception) {
            if (isDirectionWriteForbidden(e)) {
                state.writeForbidden = true
                state.moveSession = null
            }
            val errMsg = if (isDirectionSessionsUnsupported(e)) {
                res.getString(R.string.settings_dir_sessions_not_available)
            } else {
                ExternalSourcesText.writeErrorText(res, e)
            }
            toast.show(FeedbackNotice(errMsg, style = FeedbackStyle.Error))
        } finally {
            state.movingSession = false
        }
    }
}

private suspend fun reloadDirectionDetailSilent(
    api: ExternalSourcesApi,
    directionId: String,
    state: DirectionDetailController,
) {
    try {
        val read = api.readDirectionDetail(directionId)
        state.detail = read
        state.endedTasks = read.endedTasks
        state.hasMoreEnded = read.more
        state.detailError = null
    } catch (e: CancellationException) {
        throw e
    } catch (_: Exception) {
        // Keep existing detail visible if a background refresh fails transiently.
    }
}

private fun resolveActiveTasks(
    directionTree: DirectionTree?,
    todos: List<ExternalTodoInfo>,
    directionId: String,
    nowMillis: Long,
): List<DirectionActiveTaskRow> {
    val treeNode = directionTree?.direction(directionId)?.takeIf { !it.secretary }
    if (treeNode != null) {
        return treeNode.tasks.map { task ->
            val badge = when (task.state) {
                DirectionTaskState.NeedsYou -> DirectionTaskBadge.NeedsYou
                DirectionTaskState.Review -> DirectionTaskBadge.Review
                DirectionTaskState.Stuck -> DirectionTaskBadge.Stuck
                DirectionTaskState.Working -> DirectionTaskBadge.Working
                DirectionTaskState.Planned -> DirectionTaskBadge.Planned
            }
            DirectionActiveTaskRow(id = task.id, title = task.title, badge = badge)
        }
    }
    return ExternalSourcesDraft.activeTodosForDirection(todos, directionId, nowMillis)
        .map { todo -> DirectionActiveTaskRow(id = todo.id, title = todo.title, badge = badgeForTodo(todo)) }
        .sortedBy { badgeRank(it.badge) }
}

private fun badgeForTodo(todo: ExternalTodoInfo): DirectionTaskBadge {
    val section = todo.view?.section?.trim()?.lowercase()?.let { TodoListSection.of(it) }
    val phase = todo.view?.phase?.trim()?.lowercase()?.let { TodoPhase.of(it) }
    return when {
        section == TodoListSection.NeedsYou || phase == TodoPhase.NeedsYou -> DirectionTaskBadge.NeedsYou
        section == TodoListSection.JustFinished || phase == TodoPhase.Ready -> DirectionTaskBadge.Review
        section == TodoListSection.Waiting || section == TodoListSection.CanWait || phase == TodoPhase.Waiting -> DirectionTaskBadge.Waiting
        section == TodoListSection.Working || phase == TodoPhase.Working -> DirectionTaskBadge.Working
        section == TodoListSection.Todo || phase == TodoPhase.Todo -> DirectionTaskBadge.Planned
        else -> DirectionTaskBadge.Working
    }
}

private fun badgeRank(badge: DirectionTaskBadge): Int = when (badge) {
    DirectionTaskBadge.NeedsYou -> 0
    DirectionTaskBadge.Review -> 1
    DirectionTaskBadge.Stuck -> 2
    DirectionTaskBadge.Working -> 3
    DirectionTaskBadge.Waiting -> 4
    DirectionTaskBadge.Planned -> 5
}

private fun LazyListScope.directionNotesSection(
    notes: String,
    notesAt: String?,
    project: String?,
    canEdit: Boolean,
    nowMillis: () -> Long,
    onEditNotes: () -> Unit,
) {
    item("direction-notes-header") {
        JSectionHeader(
            title = stringResource(R.string.settings_dir_notes_section),
            action = if (canEdit) ({
                JButton(
                    text = stringResource(R.string.settings_dir_edit_notes),
                    onClick = onEditNotes,
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Small,
                    modifier = Modifier.testTag("direction-edit-notes-action"),
                )
            }) else null,
        )
    }
    item("direction-notes-card") {
        val res = LocalResources.current
        val palette = PersonaTheme.palette
        val meta = remember(project, notesAt, notes) {
            val parts = mutableListOf<String>()
            project?.trim()?.takeIf { it.isNotEmpty() }?.let {
                parts.add(res.getString(R.string.settings_dir_notes_project, it))
            }
            if (notes.isNotBlank() && !notesAt.isNullOrBlank()) {
                runCatching { Instant.parse(notesAt) }.getOrNull()?.let { instant ->
                    val ago = agoText(res, instant, Instant.ofEpochMilli(nowMillis()))
                    parts.add(res.getString(R.string.settings_dir_notes_updated, ago))
                }
            }
            parts.joinToString(" · ")
        }
        JCard(
            modifier = Modifier.testTag("direction-notes-card"),
            onClick = if (canEdit) onEditNotes else null,
        ) {
            if (notes.isNotBlank()) {
                Text(
                    text = notes,
                    style = PersonaTheme.type.body,
                    color = palette.ink,
                    modifier = Modifier.testTag("direction-notes-body"),
                )
            } else {
                Text(
                    text = stringResource(
                        if (canEdit) R.string.settings_dir_notes_empty else R.string.settings_dir_notes_empty_readonly,
                    ),
                    style = PersonaTheme.type.body,
                    color = palette.ink3,
                    modifier = Modifier.testTag("direction-notes-empty"),
                )
            }
            if (meta.isNotEmpty()) {
                Spacer(Modifier.height(Tokens.Space.s))
                Text(
                    text = meta,
                    style = PersonaTheme.type.caption,
                    color = palette.ink3,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.testTag("direction-notes-meta"),
                )
            }
        }
    }
}

private fun LazyListScope.directionActiveTasksSection(
    tasks: List<DirectionActiveTaskRow>,
    untitled: String,
    showAll: Boolean,
    onToggleShowAll: () -> Unit,
    onOpenTodo: ((String) -> Unit)?,
) {
    if (tasks.isEmpty()) return
    val needsYouCount = tasks.count { it.badge == DirectionTaskBadge.NeedsYou }
    val visible = if (showAll || tasks.size <= DIRECTION_LIST_FIRST_COUNT) tasks else tasks.take(DIRECTION_LIST_FIRST_COUNT)

    item("direction-todos-header") {
        JSectionHeader(
            title = stringResource(R.string.settings_ext_src_direction_active_todos, tasks.size),
            action = if (needsYouCount > 0) ({
                JTag(
                    text = stringResource(R.string.settings_dir_tasks_needs_you_count, needsYouCount),
                    status = Status.NeedsYou,
                    modifier = Modifier.testTag("direction-needs-you-badge"),
                )
            }) else null,
        )
    }
    itemsIndexed(visible, key = { _, td -> "dir-todo-${td.id}" }) { index, td ->
        JGroupItem(GroupPosition.of(index, visible.size)) {
            JRow(
                title = td.title.ifBlank { untitled },
                leadingIcon = PersonaIcons.todo,
                titleLines = 2,
                trailing = { DirectionActiveBadgeTag(td.badge) },
                onClick = onOpenTodo?.let { open -> { open(td.id) } },
                modifier = Modifier.testTag("direction-active-todo-${td.id}"),
            )
        }
    }
    if (tasks.size > DIRECTION_LIST_FIRST_COUNT) {
        item("direction-todos-toggle") {
            Row(
                modifier = Modifier.fillMaxWidth().padding(top = Tokens.Space.xs),
                horizontalArrangement = Arrangement.Start,
            ) {
                JButton(
                    text = if (showAll) {
                        stringResource(R.string.settings_dir_tasks_show_first, DIRECTION_LIST_FIRST_COUNT)
                    } else {
                        stringResource(R.string.settings_dir_tasks_show_all, tasks.size)
                    },
                    onClick = onToggleShowAll,
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Small,
                    modifier = Modifier.testTag("direction-active-todos-toggle"),
                )
            }
        }
    }
}

private fun LazyListScope.directionCompletedTasksSection(
    tasks: List<DirectionEndedTask>,
    untitled: String,
    expanded: Boolean,
    hasMore: Boolean,
    loadingMore: Boolean,
    onToggleExpanded: () -> Unit,
    onLoadMore: () -> Unit,
    onOpenTodo: ((String) -> Unit)?,
) {
    if (tasks.isEmpty()) return
    item("direction-completed-header") {
        JSectionHeader(
            title = stringResource(R.string.settings_dir_completed_title),
            count = tasks.size,
            open = expanded,
            onClick = onToggleExpanded,
            modifier = Modifier.testTag("direction-completed-toggle"),
            action = {
                JIcon(
                    icon = if (expanded) PersonaIcons.collapse else PersonaIcons.expand,
                    contentDescription = null,
                    size = Tokens.Size.markS,
                    tint = PersonaTheme.palette.ink3,
                    decorative = true,
                )
            },
        )
    }
    if (!expanded) return
    itemsIndexed(tasks, key = { _, td -> "dir-done-${td.id}" }) { index, td ->
        JGroupItem(GroupPosition.of(index, tasks.size)) {
            JRow(
                title = td.title.ifBlank { untitled },
                leadingIcon = if (td.isCancelled) PersonaIcons.close else PersonaIcons.done,
                titleLines = 2,
                trailing = {
                    JTag(
                        text = stringResource(
                            if (td.isCancelled) R.string.settings_dir_state_cancelled else R.string.settings_dir_state_done,
                        ),
                        tone = if (td.isCancelled) Tone.Neutral else Tone.Positive,
                    )
                },
                onClick = onOpenTodo?.let { open -> { open(td.id) } },
                modifier = Modifier.testTag("direction-completed-todo-${td.id}"),
            )
        }
    }
    if (hasMore) {
        item("direction-completed-more") {
            Row(
                modifier = Modifier.fillMaxWidth().padding(top = Tokens.Space.xs),
                horizontalArrangement = Arrangement.Start,
            ) {
                JButton(
                    text = stringResource(R.string.settings_dir_completed_load_more),
                    onClick = onLoadMore,
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Small,
                    enabled = !loadingMore,
                    loading = loadingMore,
                    modifier = Modifier.testTag("direction-completed-load-more"),
                )
            }
        }
    }
}

private fun LazyListScope.directionFiledSessionsSection(
    detail: DirectionDetailRead?,
    detailError: String?,
    sessions: List<DirectionFiledSession>,
    isEnded: Boolean,
    canEdit: Boolean,
    showAll: Boolean,
    nowMillis: () -> Long,
    onToggleShowAll: () -> Unit,
    onRetry: () -> Unit,
    onOpenSession: ((machineId: String, sessionId: String, assistant: Boolean) -> Unit)?,
    onOpenActions: (DirectionFiledSession) -> Unit,
) {
    item("direction-sessions-header") {
        JSectionHeader(
            title = stringResource(R.string.settings_dir_sessions_title),
            count = if (detail != null && !detail.sessionsUnavailable) sessions.size else null,
        )
    }
    if (detailError != null && detail == null) {
        item("direction-sessions-error") {
            JNotice(
                text = detailError,
                status = Status.NeedsYou,
                actionLabel = stringResource(R.string.settings_ext_src_retry),
                onAction = onRetry,
            )
        }
        return
    }
    if (detail?.sessionsUnavailable == true) {
        item("direction-sessions-unavailable") {
            JNotice(
                text = stringResource(R.string.settings_dir_sessions_unavailable),
                status = Status.NeedsYou,
                actionLabel = stringResource(R.string.settings_ext_src_retry),
                onAction = onRetry,
                modifier = Modifier.testTag("direction-sessions-unavailable"),
            )
        }
        return
    }
    if (detail != null && sessions.isEmpty()) {
        item("direction-sessions-empty") {
            JCard(modifier = Modifier.testTag("direction-sessions-empty")) {
                Text(
                    text = stringResource(R.string.settings_dir_sessions_empty_title),
                    style = PersonaTheme.type.body,
                    color = PersonaTheme.palette.ink2,
                )
                if (!isEnded) {
                    Spacer(Modifier.height(Tokens.Space.xs))
                    Text(
                        text = stringResource(R.string.settings_dir_sessions_empty_hint),
                        style = PersonaTheme.type.caption,
                        color = PersonaTheme.palette.ink3,
                    )
                }
            }
        }
        return
    }
    val visible = if (showAll || sessions.size <= DIRECTION_LIST_FIRST_COUNT) sessions else sessions.take(DIRECTION_LIST_FIRST_COUNT)
    itemsIndexed(visible, key = { _, s -> "dir-session-${s.key}" }) { index, session ->
        val res = LocalResources.current
        val fallback = stringResource(R.string.settings_dir_sessions_agent_fallback)
        val title = session.title.ifBlank { session.agent.ifBlank { fallback } }
        val status = sessionStatusFor(session.state)
        val subtitle = remember(session.state, session.at, session.source) {
            val standing = sessionStandingLabel(res, session, nowMillis())
            val source = if (session.source == "leader") res.getString(R.string.settings_dir_sessions_source_leader) else ""
            listOf(standing, source).filter { it.isNotBlank() }.joinToString(" · ").ifEmpty { null }
        }
        JGroupItem(GroupPosition.of(index, visible.size)) {
            JRow(
                title = title,
                subtitle = subtitle,
                leading = {
                    JStatusDot(
                        status = status,
                        size = Tokens.Size.dotS,
                        spinning = status == Status.Working,
                        breathes = false,
                    )
                },
                trailing = if (canEdit) ({
                    JIconButton(
                        icon = PersonaIcons.more,
                        contentDescription = stringResource(R.string.settings_dir_sessions_row_actions, title),
                        onClick = { onOpenActions(session) },
                        modifier = Modifier.testTag("direction-session-actions-${session.sessionId}"),
                    )
                }) else null,
                onClick = onOpenSession?.let { open -> { open(session.machineId, session.sessionId, session.assistant) } },
                modifier = Modifier.testTag("direction-filed-session-${session.sessionId}"),
            )
        }
    }
    if (sessions.size > DIRECTION_LIST_FIRST_COUNT) {
        item("direction-sessions-toggle") {
            Row(
                modifier = Modifier.fillMaxWidth().padding(top = Tokens.Space.xs),
                horizontalArrangement = Arrangement.Start,
            ) {
                JButton(
                    text = if (showAll) {
                        stringResource(R.string.settings_dir_tasks_show_first, DIRECTION_LIST_FIRST_COUNT)
                    } else {
                        stringResource(R.string.settings_dir_tasks_show_all, sessions.size)
                    },
                    onClick = onToggleShowAll,
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Small,
                    modifier = Modifier.testTag("direction-sessions-toggle"),
                )
            }
        }
    }
}

@Composable
private fun DirectionActiveBadgeTag(badge: DirectionTaskBadge) {
    when (badge) {
        DirectionTaskBadge.NeedsYou -> JTag(stringResource(R.string.settings_dir_state_needs_you), status = Status.NeedsYou)
        DirectionTaskBadge.Working -> JTag(stringResource(R.string.settings_dir_state_working), status = Status.Working)
        DirectionTaskBadge.Waiting -> JTag(stringResource(R.string.settings_dir_state_waiting), tone = Tone.Caution)
        DirectionTaskBadge.Review -> JTag(stringResource(R.string.settings_dir_state_review), tone = Tone.Caution)
        DirectionTaskBadge.Stuck -> JTag(stringResource(R.string.settings_dir_state_stuck), tone = Tone.Danger)
        DirectionTaskBadge.Planned -> JTag(stringResource(R.string.settings_dir_state_planned), tone = Tone.Neutral)
    }
}

private fun sessionStatusFor(state: String): Status = when (state) {
    "needs_you" -> Status.NeedsYou
    "working" -> Status.Working
    "unread" -> Status.Unread
    "idle" -> Status.Idle
    "offline", "computer_offline", "computer_removed" -> Status.Offline
    else -> Status.Unknown
}

private fun sessionStandingLabel(res: Resources, session: DirectionFiledSession, nowMillis: Long): String = when (session.state) {
    "needs_you" -> res.getString(R.string.settings_dir_state_needs_you)
    "working" -> res.getString(R.string.settings_dir_state_working)
    "idle" -> res.getString(R.string.settings_dir_sessions_state_idle)
    "unread" -> res.getString(R.string.settings_dir_sessions_state_unread)
    "offline" -> res.getString(R.string.settings_dir_sessions_state_offline)
    "computer_offline" -> res.getString(R.string.settings_dir_sessions_standing_offline)
    "list_unknown" -> res.getString(R.string.settings_dir_sessions_standing_list_unknown)
    "computer_removed" -> res.getString(R.string.settings_dir_sessions_standing_removed)
    "not_listed" -> {
        val instant = session.at?.let { runCatching { Instant.parse(it) }.getOrNull() }
        if (instant != null) {
            res.getString(R.string.settings_dir_sessions_standing_added, agoText(res, instant, Instant.ofEpochMilli(nowMillis)))
        } else {
            res.getString(R.string.settings_dir_sessions_standing_not_listed)
        }
    }
    else -> ""
}

@Composable
private fun DirectionDetailOverlays(
    api: ExternalSourcesApi,
    directionId: String,
    pageTitle: String,
    currentNotes: String,
    currentNotesAt: String?,
    state: DirectionDetailController,
    toast: JToastState,
    connectionsState: ExternalSourceConnectionsState?,
    onBindingsChanged: (() -> Unit)?,
    onDirectionChanged: (() -> Unit)?,
    onMoveSession: (DirectionFiledSession, String, String?) -> Unit,
) {
    val res = LocalResources.current
    val fallback = stringResource(R.string.settings_dir_sessions_agent_fallback)

    if (state.showRenameSheet) {
        DirectionRenameSheet(
            api = api,
            directionId = directionId,
            initialName = pageTitle,
            onDismiss = { state.showRenameSheet = false },
            onRenamed = { kept ->
                state.showRenameSheet = false
                state.detail = state.detail?.copy(name = kept)
                state.directions = state.directions?.map { dir ->
                    if (dir.id == directionId) dir.copy(name = kept) else dir
                }
                onDirectionChanged?.invoke()
                toast.show(FeedbackNotice(res.getString(R.string.settings_dir_rename_saved), style = FeedbackStyle.Success))
            },
            onWriteForbidden = {
                state.writeForbidden = true
                toast.show(FeedbackNotice(res.getString(R.string.settings_dir_readonly_notice), style = FeedbackStyle.Error))
            },
        )
    }

    if (state.showNotesSheet) {
        DirectionNotesSheet(
            api = api,
            directionId = directionId,
            initialNotes = currentNotes,
            initialNotesAt = currentNotesAt,
            onDismiss = { state.showNotesSheet = false },
            onSaved = { saved ->
                state.showNotesSheet = false
                state.detail = state.detail?.copy(notes = saved.notes, notesAt = saved.notesAt)
                state.directions = state.directions?.map { dir ->
                    if (dir.id == directionId) dir.copy(notes = saved.notes, notesAt = saved.notesAt) else dir
                }
                onDirectionChanged?.invoke()
                val msg = if (saved.notes.isBlank()) {
                    res.getString(R.string.settings_dir_notes_cleared)
                } else {
                    res.getString(R.string.settings_dir_notes_saved)
                }
                toast.show(FeedbackNotice(msg, style = FeedbackStyle.Success))
            },
            onWriteForbidden = {
                state.writeForbidden = true
                toast.show(FeedbackNotice(res.getString(R.string.settings_dir_readonly_notice), style = FeedbackStyle.Error))
            },
        )
    }

    state.actionSession?.let { target ->
        val label = target.title.ifBlank { target.agent.ifBlank { fallback } }
        DirectionSessionActionsSheet(
            sessionTitle = label,
            onDismiss = { state.actionSession = null },
            onMoveToOther = { state.moveSession = target },
            onRemove = { onMoveSession(target, "", null) },
        )
    }

    state.moveSession?.let { target ->
        val label = target.title.ifBlank { target.agent.ifBlank { fallback } }
        MoveToDirectionSheet(
            session = target,
            sessionTitle = label,
            currentDirectionId = directionId,
            directions = state.directions.orEmpty(),
            busy = state.movingSession,
            onDismiss = { state.moveSession = null },
            onPick = { targetDirId, targetName -> onMoveSession(target, targetDirId, targetName) },
        )
    }

    if (connectionsState != null) {
        ExternalSourceConnectionsOverlays(
            api = api,
            targetKind = "direction",
            targetId = directionId,
            targetTitle = pageTitle,
            state = connectionsState,
            onChanged = onBindingsChanged,
        )
    }
}
