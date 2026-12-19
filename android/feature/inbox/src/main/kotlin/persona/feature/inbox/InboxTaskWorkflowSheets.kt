package persona.feature.inbox

import androidx.annotation.StringRes
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.style.TextOverflow
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.launch
import persona.core.contracts.InboxExternalEntity
import persona.core.contracts.InboxLinkedTask
import persona.core.contracts.api.InboxTaskCandidate
import persona.core.designsystem.*
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.icons.PhIcon
import persona.core.domain.inbox.InboxTodoDueChoice
import persona.core.domain.inbox.computeInboxTodoDue
import persona.core.domain.inbox.defaultInboxExternalEntity
import persona.core.domain.inbox.formatInboxExternalEntity
import persona.core.domain.inbox.inboxExternalEntityKey
import persona.core.domain.inbox.isSuggestedTaskLink
import persona.core.domain.inbox.isValidPersonalTodoSection
import persona.core.domain.inbox.prefillInboxTaskNotes
import persona.core.inbox.InboxRecord

private enum class InboxLinkMode { Static, Entity }

@StringRes
internal fun inboxTaskCandidatePhaseLabelRes(phase: String): Int? = when (phase.trim().lowercase()) {
    "needs_you" -> R.string.inbox_task_phase_needs_you
    "working", "active" -> R.string.inbox_task_phase_active
    "waiting" -> R.string.inbox_task_phase_waiting
    "pending_review" -> R.string.inbox_task_phase_pending_review
    "done" -> R.string.inbox_task_phase_done
    "cancelled" -> R.string.inbox_task_phase_cancelled
    else -> null
}

private fun inboxEntityIcon(kind: String, provider: String): PhIcon {
    val p = provider.trim().lowercase()
    if (p == "mail" || p == "email") return PersonaIcons.mail
    val k = kind.trim().lowercase()
    return when (k) {
        "merge_request", "mr", "pull_request", "pr" -> PersonaIcons.pullRequest
        "issue" -> PersonaIcons.goal
        "mail", "email", "mailbox", "mail_thread" -> PersonaIcons.mail
        "chat", "group", "topic", "thread", "lark_chat", "lark_thread" -> PersonaIcons.channels
        "doc", "document", "lark_doc" -> PersonaIcons.document
        "repository", "repo" -> PersonaIcons.gitBranch
        else -> PersonaIcons.link
    }
}

private fun inboxSourceIcon(record: InboxRecord): PhIcon {
    defaultInboxExternalEntity(record.event.externalEntities)?.let { entity ->
        return inboxEntityIcon(entity.kind, entity.ref.provider)
    }
    val src = record.source.trim().lowercase()
    return when {
        record.isMail || src == "mail" -> PersonaIcons.mail
        record.doc != null || record.item.kind == "doc" -> PersonaIcons.document
        record.isLark || src == "lark" || src == "larkcli" -> PersonaIcons.channels
        record.connector != null -> if (src == "github" || src == "gitlab") PersonaIcons.pullRequest else PersonaIcons.link
        else -> PersonaIcons.inbox
    }
}

private fun inboxSourceContext(record: InboxRecord): String? {
    val title = record.item.title.trim()
    val parts = buildList<String> {
        fun addUnique(value: String?) {
            val clean = value?.trim().orEmpty()
            if (clean.isEmpty() || clean == title) return
            if (none { it.equals(clean, ignoreCase = true) }) add(clean)
        }
        addUnique(record.event.where ?: record.item.where)
        addUnique(record.item.sender)
        if (isEmpty()) addUnique(record.sourceLabel)
    }
    return parts.take(2).joinToString(" · ").takeIf { it.isNotEmpty() }
}

@Composable
private fun InboxWorkflowSourceBar(record: InboxRecord, modifier: Modifier = Modifier) {
    val title = record.item.title.trim()
        .ifEmpty { record.item.summary?.trim().orEmpty() }
        .ifEmpty { record.item.preview.trim() }
        .ifEmpty { record.item.id }
    val context = remember(record) { inboxSourceContext(record) }
    JCard(modifier = modifier.fillMaxWidth(), padding = Tokens.Space.m) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            JIcon(inboxSourceIcon(record), null, size = Tokens.Size.iconXS, tint = PersonaTheme.palette.ink2, decorative = true)
            Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
                Text(
                    text = stringResource(R.string.inbox_task_source_single, title),
                    style = PersonaTheme.type.callout,
                    color = PersonaTheme.palette.ink,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
                if (context != null) {
                    Text(
                        text = context,
                        style = PersonaTheme.type.caption,
                        color = PersonaTheme.palette.ink3,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
        }
    }
}

@Composable
private fun InboxEntityBindingCard(
    entities: List<InboxExternalEntity>,
    activeEntity: InboxExternalEntity,
    enabled: Boolean,
    onSelectEntity: (String) -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val activeKey = inboxExternalEntityKey(activeEntity)
    val activeInfo = remember(activeEntity) { formatInboxExternalEntity(activeEntity) }
    val routeRes = if (activeEntity.deliveryRoute == "agent_if_live") {
        R.string.inbox_task_route_agent_if_live
    } else {
        R.string.inbox_task_route_supervisor_first
    }
    val routeIcon = if (activeEntity.deliveryRoute == "agent_if_live") PersonaIcons.speed else PersonaIcons.protection
    Column(modifier = modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        if (entities.size > 1) {
            Text(
                text = stringResource(R.string.inbox_task_entity_select_label),
                style = PersonaTheme.type.caption,
                color = palette.ink2,
            )
            Column(modifier = Modifier.fillMaxWidth()) {
                entities.forEachIndexed { index, entity ->
                    val key = inboxExternalEntityKey(entity)
                    val info = formatInboxExternalEntity(entity)
                    val selected = key == activeKey
                    JGroupItem(GroupPosition.of(index, entities.size)) {
                        JRow(
                            title = info.name,
                            subtitle = info.detail,
                            leading = { JRadio(selected = selected, onClick = null, enabled = enabled) },
                            trailing = info.label?.let { tag -> { JTag(tag) } },
                            selected = selected,
                            enabled = enabled,
                            chevron = false,
                            onClick = { onSelectEntity(key) },
                        )
                    }
                }
            }
        } else {
            JCard(modifier = Modifier.fillMaxWidth(), padding = Tokens.Space.m) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                ) {
                    JIcon(
                        icon = inboxEntityIcon(activeEntity.kind, activeEntity.ref.provider),
                        contentDescription = null,
                        size = Tokens.Size.iconXS,
                        tint = palette.accent,
                        decorative = true,
                    )
                    Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                        ) {
                            Text(
                                text = activeInfo.name,
                                modifier = Modifier.weight(1f),
                                style = PersonaTheme.type.callout,
                                color = palette.ink,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                            activeInfo.label?.let { JTag(it) }
                        }
                        activeInfo.detail?.let { detail ->
                            Text(
                                text = detail,
                                style = PersonaTheme.type.caption,
                                color = palette.ink3,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                }
            }
        }
        if (activeInfo.isMailThread) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.Top,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                JIcon(PersonaIcons.info, null, size = Tokens.Size.markS, tint = palette.ink3, decorative = true)
                Text(
                    text = stringResource(R.string.inbox_task_mail_thread_grouping_hint),
                    style = PersonaTheme.type.caption,
                    color = palette.ink3,
                )
            }
        }
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.Top,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            JIcon(routeIcon, null, size = Tokens.Size.markS, tint = palette.accent, decorative = true)
            Text(
                text = stringResource(routeRes),
                style = PersonaTheme.type.caption,
                color = palette.ink2,
            )
        }
    }
}

@Composable
private fun SheetActionFooter(
    cancelLabel: String,
    submitLabel: String,
    submitIcon: PhIcon,
    busy: Boolean,
    canSubmit: Boolean,
    submitTag: String,
    onCancel: () -> Unit,
    onSubmit: () -> Unit,
) {
    Column(modifier = Modifier.fillMaxWidth().padding(top = Tokens.Space.s)) {
        JDivider()
        Row(
            modifier = Modifier.fillMaxWidth().padding(top = Tokens.Space.m),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            JButton(
                text = cancelLabel,
                onClick = onCancel,
                kind = JButtonKind.Quiet,
                size = JButtonSize.Medium,
                enabled = !busy,
            )
            JButton(
                text = submitLabel,
                onClick = onSubmit,
                modifier = Modifier.testTag(submitTag),
                kind = JButtonKind.Primary,
                size = JButtonSize.Medium,
                icon = submitIcon,
                enabled = canSubmit,
                loading = busy,
            )
        }
    }
}

/**
 * Sheet for linking an Inbox item to an existing active task or rebinding an existing task link.
 * Mirrors Web `InboxLinkTaskDialog.tsx` and reuses `rebindTaskLink` / `linkTaskToItem`.
 */
@Composable
internal fun InboxLinkTaskSheet(
    record: InboxRecord,
    repository: InboxRepository,
    rebindFrom: InboxLinkedTask?,
    actionScope: CoroutineScope,
    isRouteActive: () -> Boolean,
    onMutated: () -> Unit,
    onDismiss: () -> Unit,
) {
    val isRebind = rebindFrom != null
    val effectiveDone = inboxRecordIsDone(record)
    val entities = record.event.externalEntities
    val defaultEntity = remember(entities) { defaultInboxExternalEntity(entities) }
    val hasEntities = !isRebind && entities.isNotEmpty()

    val res = LocalResources.current
    val feedback = LocalAppFeedback.current

    var query by rememberSaveable(record.item.id, rebindFrom?.id) { mutableStateOf("") }
    var tasks by remember(record.item.id, rebindFrom?.id) { mutableStateOf<List<InboxTaskCandidate>>(emptyList()) }
    var loading by remember(record.item.id, rebindFrom?.id) { mutableStateOf(true) }
    var loadError by remember(record.item.id, rebindFrom?.id) { mutableStateOf<String?>(null) }
    var loadAttempt by remember(record.item.id, rebindFrom?.id) { mutableIntStateOf(0) }
    var selectedTaskId by rememberSaveable(record.item.id, rebindFrom?.id) { mutableStateOf("") }
    var mode by rememberSaveable(record.item.id, rebindFrom?.id) {
        mutableStateOf(if (hasEntities && defaultEntity?.defaultBind == true) InboxLinkMode.Entity else InboxLinkMode.Static)
    }
    var selectedEntityKey by rememberSaveable(record.item.id, rebindFrom?.id) {
        mutableStateOf(defaultEntity?.let(::inboxExternalEntityKey).orEmpty())
    }
    var markDone by rememberSaveable(record.item.id, rebindFrom?.id) { mutableStateOf(!effectiveDone) }
    var forwardOnce by rememberSaveable(record.item.id, rebindFrom?.id) { mutableStateOf(false) }
    var busy by remember(record.item.id, rebindFrom?.id) { mutableStateOf(false) }
    var submitError by remember(record.item.id, rebindFrom?.id) { mutableStateOf<String?>(null) }

    LaunchedEffect(record.item.id, rebindFrom?.id, loadAttempt) {
        loading = true
        loadError = null
        try {
            tasks = repository.listActiveTasks(record.item.id)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            loadError = operationFeedback(error).text.resolve(res)
        } finally {
            loading = false
        }
    }

    val filteredTasks = remember(tasks, query) {
        val q = query.trim()
        if (q.isEmpty()) tasks
        else tasks.filter { it.title.contains(q, ignoreCase = true) || it.id.contains(q, ignoreCase = true) }
    }
    val linkedByTaskId = remember(record.event.linkedTasks) {
        record.event.linkedTasks.associateBy { it.id }
    }
    val activeEntity = remember(entities, selectedEntityKey, defaultEntity) {
        entities.firstOrNull { inboxExternalEntityKey(it) == selectedEntityKey } ?: defaultEntity
    }
    val effectiveMode = if (hasEntities) mode else InboxLinkMode.Static
    val hasOtherSelectable = !isRebind || filteredTasks.any { it.id != rebindFrom.id }
    val selectedVisible = filteredTasks.any { it.id == selectedTaskId }
    val canSubmit = !busy &&
        !loading &&
        selectedTaskId.isNotBlank() &&
        (!isRebind || (selectedTaskId != rebindFrom.id && selectedVisible)) &&
        (isRebind || effectiveMode == InboxLinkMode.Static || activeEntity != null)

    fun submit() {
        if (!canSubmit) return
        val chosen = tasks.firstOrNull { it.id == selectedTaskId }
        val taskTitle = chosen?.title?.ifBlank { selectedTaskId } ?: selectedTaskId
        busy = true
        submitError = null
        actionScope.launch {
            try {
                if (isRebind) {
                    repository.rebindTaskLink(record.item.id, rebindFrom, selectedTaskId)
                    if (isRouteActive()) {
                        feedback?.notice(res.getString(R.string.inbox_task_rebound_notice, taskTitle), FeedbackStyle.Success)
                    }
                } else {
                    val entityToBind = if (effectiveMode == InboxLinkMode.Entity) activeEntity else null
                    repository.linkTaskToItem(
                        itemId = record.item.id,
                        taskId = selectedTaskId,
                        markDone = !effectiveDone && markDone,
                        forwardOnce = if (entityToBind == null) forwardOnce else false,
                        entity = entityToBind,
                    )
                    if (isRouteActive()) {
                        val noticeRes = if (entityToBind != null) R.string.inbox_task_followed_notice else R.string.inbox_task_linked_notice
                        feedback?.notice(res.getString(noticeRes, taskTitle), FeedbackStyle.Success)
                    }
                }
                if (isRouteActive()) {
                    onMutated()
                    onDismiss()
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (isRouteActive()) {
                    submitError = operationFeedback(error).text.resolve(res)
                }
            } finally {
                busy = false
            }
        }
    }

    val sheetTitle = stringResource(if (isRebind) R.string.inbox_task_rebind_title else R.string.inbox_task_link_title)
    val submitText = stringResource(
        when {
            isRebind -> R.string.inbox_task_submit_rebind
            effectiveMode == InboxLinkMode.Entity -> R.string.inbox_task_submit_follow
            else -> R.string.inbox_task_submit_link
        },
    )

    JSheet(onDismiss = onDismiss, title = sheetTitle, dismissible = !busy, scrollable = false) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .imePadding()
                .testTag(if (isRebind) "inbox-rebind-task-sheet" else "inbox-link-task-sheet"),
        ) {
            Column(
                modifier = Modifier
                    .weight(1f, fill = false)
                    .fillMaxWidth()
                    .verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
            ) {
                InboxWorkflowSourceBar(record)
                if (isRebind) {
                    JNotice(
                        text = stringResource(R.string.inbox_task_rebind_from_notice, rebindFrom.title.ifBlank { rebindFrom.id }),
                        icon = PersonaIcons.inProgress,
                    )
                }
                JSearchField(
                    query = query,
                    onQueryChange = { query = it },
                    placeholder = stringResource(R.string.inbox_task_link_search_placeholder),
                    modifier = Modifier.fillMaxWidth().testTag("inbox-link-task-search"),
                )
                InboxTaskCandidateList(
                    loading = loading,
                    loadError = loadError,
                    query = query,
                    tasks = filteredTasks,
                    rebindFrom = rebindFrom,
                    linkedByTaskId = linkedByTaskId,
                    selectedTaskId = selectedTaskId,
                    hasOtherSelectable = hasOtherSelectable,
                    enabled = !busy,
                    onRetry = { loadAttempt++ },
                    onSelect = { selectedTaskId = it },
                )
                if (hasEntities && activeEntity != null) {
                    InboxLinkModePicker(
                        mode = effectiveMode,
                        entities = entities,
                        activeEntity = activeEntity,
                        enabled = !busy,
                        onModeChange = { next ->
                            mode = next
                            if (next == InboxLinkMode.Entity) forwardOnce = false
                        },
                        onSelectEntity = { selectedEntityKey = it },
                    )
                }
                if (!isRebind) {
                    InboxLinkToggles(
                        showMarkDone = !effectiveDone,
                        markDone = markDone,
                        onMarkDoneChange = { markDone = it },
                        showForwardOnce = effectiveMode == InboxLinkMode.Static,
                        forwardOnce = forwardOnce,
                        onForwardOnceChange = { forwardOnce = it },
                        enabled = !busy,
                    )
                }
                submitError?.let { message ->
                    JNotice(
                        text = message,
                        modifier = Modifier.testTag("inbox-link-task-error"),
                        status = Status.Error,
                        icon = PersonaIcons.error,
                    )
                }
            }
            SheetActionFooter(
                cancelLabel = stringResource(persona.core.designsystem.R.string.designsystem_cancel),
                submitLabel = submitText,
                submitIcon = if (isRebind) PersonaIcons.inProgress else PersonaIcons.link,
                busy = busy,
                canSubmit = canSubmit,
                submitTag = "inbox-link-task-submit",
                onCancel = onDismiss,
                onSubmit = ::submit,
            )
        }
    }
}

@Composable
private fun InboxTaskCandidateList(
    loading: Boolean,
    loadError: String?,
    query: String,
    tasks: List<InboxTaskCandidate>,
    rebindFrom: InboxLinkedTask?,
    linkedByTaskId: Map<String, InboxLinkedTask>,
    selectedTaskId: String,
    hasOtherSelectable: Boolean,
    enabled: Boolean,
    onRetry: () -> Unit,
    onSelect: (String) -> Unit,
) {
    val isRebind = rebindFrom != null
    when {
        loading -> Box(
            modifier = Modifier.fillMaxWidth().padding(vertical = Tokens.Space.l),
            contentAlignment = Alignment.Center,
        ) { JLoading() }
        loadError != null -> JNotice(
            text = loadError,
            status = Status.Error,
            icon = PersonaIcons.error,
            actionLabel = stringResource(R.string.inbox_retry),
            onAction = onRetry,
        )
        tasks.isEmpty() -> Box(
            modifier = Modifier.fillMaxWidth().padding(vertical = Tokens.Space.l),
            contentAlignment = Alignment.Center,
        ) {
            Text(
                text = stringResource(
                    if (query.trim().isNotEmpty()) R.string.inbox_task_no_matching_tasks else R.string.inbox_task_no_active_tasks,
                ),
                style = PersonaTheme.type.callout,
                color = PersonaTheme.palette.ink3,
            )
        }
        else -> Column(modifier = Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
            Column(modifier = Modifier.fillMaxWidth()) {
                tasks.forEachIndexed { index, task ->
                    val isCurrentSource = isRebind && task.id == rebindFrom.id
                    val picked = !isCurrentSource && selectedTaskId == task.id
                    val existing = linkedByTaskId[task.id]
                    val phaseLabel = inboxTaskCandidatePhaseLabelRes(task.phase)?.let { stringResource(it) }
                    val tagText = when {
                        isCurrentSource -> if (isSuggestedTaskLink(rebindFrom)) {
                            stringResource(R.string.inbox_suggested_tasks_section)
                        } else {
                            stringResource(R.string.inbox_task_rebind_current)
                        }
                        existing != null -> when {
                            existing.following -> stringResource(R.string.inbox_task_following)
                            isSuggestedTaskLink(existing) -> stringResource(R.string.inbox_suggested_tasks_section)
                            else -> stringResource(R.string.inbox_task_already_linked)
                        }
                        else -> null
                    }
                    JGroupItem(GroupPosition.of(index, tasks.size)) {
                        JRow(
                            trailing = tagText?.let { label -> { JTag(label) } },
                            selected = picked,
                            enabled = enabled && !isCurrentSource,
                            chevron = false,
                            onClick = if (isCurrentSource) null else ({ onSelect(task.id) }),
                        ) {
                            JRadio(selected = picked, onClick = null, enabled = enabled && !isCurrentSource)
                            Column(
                                modifier = Modifier.weight(1f).padding(start = Tokens.Space.xs),
                                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
                            ) {
                                Text(
                                    text = task.title,
                                    style = PersonaTheme.type.body,
                                    color = PersonaTheme.palette.ink,
                                    maxLines = 2,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                if (phaseLabel != null) {
                                    Text(
                                        text = phaseLabel,
                                        style = PersonaTheme.type.caption,
                                        color = PersonaTheme.palette.ink3,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                            }
                        }
                    }
                }
            }
            if (isRebind && !hasOtherSelectable) {
                Text(
                    text = stringResource(
                        if (query.trim().isNotEmpty()) R.string.inbox_task_no_matching_tasks else R.string.inbox_task_no_other_active_tasks,
                    ),
                    style = PersonaTheme.type.caption,
                    color = PersonaTheme.palette.ink3,
                )
            }
        }
    }
}

@Composable
private fun InboxLinkModePicker(
    mode: InboxLinkMode,
    entities: List<InboxExternalEntity>,
    activeEntity: InboxExternalEntity,
    enabled: Boolean,
    onModeChange: (InboxLinkMode) -> Unit,
    onSelectEntity: (String) -> Unit,
) {
    Column(modifier = Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        Text(
            text = stringResource(R.string.inbox_task_mode_heading),
            style = PersonaTheme.type.caption,
            color = PersonaTheme.palette.ink2,
        )
        JSegmented(
            options = listOf(
                JSegment(stringResource(R.string.inbox_task_mode_static_title)),
                JSegment(stringResource(R.string.inbox_task_mode_entity_title)),
            ),
            selected = if (mode == InboxLinkMode.Static) 0 else 1,
            onSelect = { index -> if (enabled) onModeChange(if (index == 0) InboxLinkMode.Static else InboxLinkMode.Entity) },
            compact = true,
        )
        Text(
            text = stringResource(
                if (mode == InboxLinkMode.Static) R.string.inbox_task_mode_static_desc else R.string.inbox_task_mode_entity_desc,
            ),
            style = PersonaTheme.type.caption,
            color = PersonaTheme.palette.ink3,
        )
        if (mode == InboxLinkMode.Entity) {
            InboxEntityBindingCard(
                entities = entities,
                activeEntity = activeEntity,
                enabled = enabled,
                onSelectEntity = onSelectEntity,
            )
        }
    }
}

@Composable
private fun InboxLinkToggles(
    showMarkDone: Boolean,
    markDone: Boolean,
    onMarkDoneChange: (Boolean) -> Unit,
    showForwardOnce: Boolean,
    forwardOnce: Boolean,
    onForwardOnceChange: (Boolean) -> Unit,
    enabled: Boolean,
) {
    if (!showMarkDone && !showForwardOnce) return
    val rows = buildList {
        if (showMarkDone) add("mark_done")
        if (showForwardOnce) add("forward_once")
    }
    Column(modifier = Modifier.fillMaxWidth()) {
        rows.forEachIndexed { index, kind ->
            JGroupItem(GroupPosition.of(index, rows.size)) {
                if (kind == "mark_done") {
                    JRow(
                        title = stringResource(R.string.inbox_task_mark_done_label),
                        trailing = { JSwitch(checked = markDone, onCheckedChange = onMarkDoneChange, enabled = enabled) },
                        enabled = enabled,
                        chevron = false,
                        onClick = { onMarkDoneChange(!markDone) },
                    )
                } else {
                    JRow(
                        title = stringResource(R.string.inbox_task_forward_once_label),
                        trailing = { JSwitch(checked = forwardOnce, onCheckedChange = onForwardOnceChange, enabled = enabled) },
                        enabled = enabled,
                        chevron = false,
                        onClick = { onForwardOnceChange(!forwardOnce) },
                    )
                }
            }
        }
    }
}

/**
 * Sheet for creating a new task directly from an Inbox item (`POST /api/v1/tasks/from-inbox`).
 * Mirrors Web `InboxCreateTaskDialog.tsx`.
 */
@Composable
internal fun InboxCreateTaskSheet(
    record: InboxRecord,
    repository: InboxRepository,
    actionScope: CoroutineScope,
    isRouteActive: () -> Boolean,
    onMutated: () -> Unit,
    onDismiss: () -> Unit,
) {
    val effectiveDone = inboxRecordIsDone(record)
    val entities = record.event.externalEntities
    val defaultEntity = remember(entities) { defaultInboxExternalEntity(entities) }
    val hasEntities = entities.isNotEmpty()
    val res = LocalResources.current
    val feedback = LocalAppFeedback.current

    var title by rememberSaveable(record.item.id) { mutableStateOf(record.item.title.trim()) }
    var notes by rememberSaveable(record.item.id) {
        mutableStateOf(prefillInboxTaskNotes(record.item.summary, record.item.preview))
    }
    var followEntity by rememberSaveable(record.item.id) { mutableStateOf(defaultEntity?.defaultBind == true) }
    var selectedEntityKey by rememberSaveable(record.item.id) {
        mutableStateOf(defaultEntity?.let(::inboxExternalEntityKey).orEmpty())
    }
    var markDone by rememberSaveable(record.item.id) { mutableStateOf(!effectiveDone) }
    var busy by remember(record.item.id) { mutableStateOf(false) }
    var submitError by remember(record.item.id) { mutableStateOf<String?>(null) }

    val activeEntity = remember(entities, selectedEntityKey, defaultEntity) {
        entities.firstOrNull { inboxExternalEntityKey(it) == selectedEntityKey } ?: defaultEntity
    }
    val trimmedTitle = title.trim()
    val canSubmit = !busy && trimmedTitle.isNotEmpty()

    fun submit() {
        if (!canSubmit) return
        busy = true
        submitError = null
        actionScope.launch {
            try {
                val created = repository.createTaskFromItem(
                    itemId = record.item.id,
                    title = trimmedTitle,
                    notes = notes.trim().takeIf { it.isNotEmpty() },
                    markDone = !effectiveDone && markDone,
                    bindEntity = if (hasEntities && followEntity) activeEntity?.ref else null,
                )
                if (isRouteActive()) {
                    feedback?.notice(
                        res.getString(R.string.inbox_task_created_notice, created.title.ifBlank { trimmedTitle }),
                        FeedbackStyle.Success,
                    )
                    onMutated()
                    onDismiss()
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (isRouteActive()) {
                    submitError = operationFeedback(error).text.resolve(res)
                }
            } finally {
                busy = false
            }
        }
    }

    JSheet(
        onDismiss = onDismiss,
        title = stringResource(R.string.inbox_task_create_title),
        dismissible = !busy,
        scrollable = false,
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .imePadding()
                .testTag("inbox-create-task-sheet"),
        ) {
            Column(
                modifier = Modifier
                    .weight(1f, fill = false)
                    .fillMaxWidth()
                    .verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
            ) {
                InboxWorkflowSourceBar(record)
                JTextField(
                    value = title,
                    onValueChange = { title = it },
                    modifier = Modifier.fillMaxWidth().testTag("inbox-create-task-title"),
                    label = stringResource(R.string.inbox_task_field_title),
                    placeholder = stringResource(R.string.inbox_task_field_title_placeholder),
                    singleLine = true,
                    enabled = !busy,
                )
                JTextField(
                    value = notes,
                    onValueChange = { notes = it },
                    modifier = Modifier.fillMaxWidth().testTag("inbox-create-task-notes"),
                    label = stringResource(R.string.inbox_task_field_notes),
                    placeholder = stringResource(R.string.inbox_task_field_notes_placeholder),
                    minLines = 3,
                    maxLines = 6,
                    enabled = !busy,
                )
                if (hasEntities && activeEntity != null) {
                    JGroupItem(GroupPosition.Single) {
                        JRow(
                            title = stringResource(R.string.inbox_task_create_bind_entity),
                            trailing = { JSwitch(checked = followEntity, onCheckedChange = { followEntity = it }, enabled = !busy) },
                            enabled = !busy,
                            chevron = false,
                            onClick = { followEntity = !followEntity },
                        )
                    }
                    if (followEntity) {
                        InboxEntityBindingCard(
                            entities = entities,
                            activeEntity = activeEntity,
                            enabled = !busy,
                            onSelectEntity = { selectedEntityKey = it },
                        )
                    }
                }
                if (!effectiveDone) {
                    JGroupItem(GroupPosition.Single) {
                        JRow(
                            title = stringResource(R.string.inbox_task_mark_done_label),
                            trailing = { JSwitch(checked = markDone, onCheckedChange = { markDone = it }, enabled = !busy) },
                            enabled = !busy,
                            chevron = false,
                            onClick = { markDone = !markDone },
                        )
                    }
                }
                submitError?.let { message ->
                    JNotice(
                        text = message,
                        modifier = Modifier.testTag("inbox-create-task-error"),
                        status = Status.Error,
                        icon = PersonaIcons.error,
                    )
                }
            }
            SheetActionFooter(
                cancelLabel = stringResource(persona.core.designsystem.R.string.designsystem_cancel),
                submitLabel = stringResource(R.string.inbox_task_submit_create),
                submitIcon = PersonaIcons.add,
                busy = busy,
                canSubmit = canSubmit,
                submitTag = "inbox-create-task-submit",
                onCancel = onDismiss,
                onSubmit = ::submit,
            )
        }
    }
}

/**
 * Sheet for adding an open Inbox item to Personal To-dos (`POST /api/v1/inbox/todo`), gated by `module.personal-todos`.
 * Mirrors Web `InboxTodoDialog.tsx`.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun InboxAddTodoSheet(
    record: InboxRecord,
    repository: InboxRepository,
    actionScope: CoroutineScope,
    isRouteActive: () -> Boolean,
    onMutated: () -> Unit,
    onDismiss: () -> Unit,
) {
    val res = LocalResources.current
    val feedback = LocalAppFeedback.current
    val clock = LocalInboxClock.current
    val zone = LocalInboxZone.current

    var title by rememberSaveable(record.item.id) { mutableStateOf(record.item.title.trim()) }
    var dueChoice by rememberSaveable(record.item.id) { mutableStateOf(InboxTodoDueChoice.Today) }
    var section by rememberSaveable(record.item.id) { mutableStateOf("") }
    var sections by remember(record.item.id) { mutableStateOf<List<String>>(emptyList()) }
    var busy by remember(record.item.id) { mutableStateOf(false) }
    var submitError by remember(record.item.id) { mutableStateOf<String?>(null) }

    LaunchedEffect(record.item.id) {
        sections = try {
            repository.listPersonalTodoSections(record.item.id)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            emptyList()
        }
    }

    val trimmedSection = section.trim()
    val sectionTooLong = !isValidPersonalTodoSection(section)
    val canSubmit = !busy && !sectionTooLong

    fun submit() {
        if (!canSubmit) return
        busy = true
        submitError = null
        val (dueAt, dueDate) = computeInboxTodoDue(dueChoice, clock(), zone)
        actionScope.launch {
            try {
                val created = repository.createPersonalTodoFromItem(
                    itemId = record.item.id,
                    title = title.trim().takeIf { it.isNotEmpty() },
                    dueAt = dueAt,
                    dueDate = dueDate,
                    section = trimmedSection.takeIf { it.isNotEmpty() },
                )
                if (isRouteActive()) {
                    if (created != null) {
                        feedback?.notice(res.getString(R.string.inbox_todo_added_notice), FeedbackStyle.Success)
                    } else {
                        feedback?.notice(res.getString(R.string.inbox_todo_skipped_notice), FeedbackStyle.Info)
                    }
                    onMutated()
                    onDismiss()
                }
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                if (isRouteActive()) {
                    submitError = operationFeedback(error).text.resolve(res)
                }
            } finally {
                busy = false
            }
        }
    }

    val dueOptions = listOf(
        InboxTodoDueChoice.InOneHour to R.string.inbox_todo_due_hour,
        InboxTodoDueChoice.Today to R.string.inbox_todo_due_today,
        InboxTodoDueChoice.Tomorrow to R.string.inbox_todo_due_tomorrow,
        InboxTodoDueChoice.None to R.string.inbox_todo_due_none,
    )

    JSheet(
        onDismiss = onDismiss,
        title = stringResource(R.string.inbox_todo_add_title),
        dismissible = !busy,
        scrollable = false,
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .imePadding()
                .testTag("inbox-add-todo-sheet"),
        ) {
            Column(
                modifier = Modifier
                    .weight(1f, fill = false)
                    .fillMaxWidth()
                    .verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
            ) {
                JTextField(
                    value = title,
                    onValueChange = { title = it },
                    modifier = Modifier.fillMaxWidth().testTag("inbox-add-todo-title"),
                    label = stringResource(R.string.inbox_todo_field_title),
                    singleLine = true,
                    enabled = !busy,
                )
                Column(modifier = Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                    Text(
                        text = stringResource(R.string.inbox_todo_due_label),
                        style = PersonaTheme.type.caption,
                        color = PersonaTheme.palette.ink2,
                    )
                    dueOptions.forEachIndexed { index, (choice, labelRes) ->
                        val selected = dueChoice == choice
                        JGroupItem(GroupPosition.of(index, dueOptions.size)) {
                            JRow(
                                title = stringResource(labelRes),
                                leading = { JRadio(selected = selected, onClick = null, enabled = !busy) },
                                selected = selected,
                                enabled = !busy,
                                chevron = false,
                                onClick = { dueChoice = choice },
                            )
                        }
                    }
                }
                Column(modifier = Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                    Text(
                        text = stringResource(R.string.inbox_todo_section_label),
                        style = PersonaTheme.type.caption,
                        color = PersonaTheme.palette.ink2,
                    )
                    FlowRow(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    ) {
                        JChip(
                            text = stringResource(R.string.inbox_todo_section_default),
                            selected = trimmedSection.isEmpty(),
                            role = Role.RadioButton,
                            onClick = if (busy) null else ({ section = "" }),
                        )
                        sections.forEach { name ->
                            JChip(
                                text = name,
                                selected = trimmedSection == name,
                                role = Role.RadioButton,
                                onClick = if (busy) null else ({ section = name }),
                            )
                        }
                    }
                    JTextField(
                        value = section,
                        onValueChange = { section = it },
                        modifier = Modifier.fillMaxWidth().testTag("inbox-add-todo-section"),
                        placeholder = stringResource(R.string.inbox_todo_section_placeholder),
                        supportingText = if (sectionTooLong) stringResource(R.string.inbox_todo_section_too_long) else null,
                        isError = sectionTooLong,
                        singleLine = true,
                        enabled = !busy,
                    )
                }
                submitError?.let { message ->
                    JNotice(
                        text = message,
                        modifier = Modifier.testTag("inbox-add-todo-error"),
                        status = Status.Error,
                        icon = PersonaIcons.error,
                    )
                }
            }
            SheetActionFooter(
                cancelLabel = stringResource(persona.core.designsystem.R.string.designsystem_cancel),
                submitLabel = stringResource(R.string.inbox_todo_submit_add),
                submitIcon = PersonaIcons.done,
                busy = busy,
                canSubmit = canSubmit,
                submitTag = "inbox-add-todo-submit",
                onCancel = onDismiss,
                onSubmit = ::submit,
            )
        }
    }
}
