package persona.feature.agents.taskskernel

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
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
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import persona.core.contracts.api.CoreTaskBlocker
import persona.core.contracts.api.CoreTaskGate
import persona.core.contracts.api.TaskAddress
import persona.core.contracts.generated.CoreTaskPrerequisite
import persona.core.contracts.generated.TaskID
import persona.core.contracts.generated.TaskSummary
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIcon
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JLoading
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRow
import persona.core.designsystem.JSearchField
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JSegment
import persona.core.designsystem.JSegmented
import persona.core.designsystem.JSheet
import persona.core.designsystem.JTag
import persona.core.designsystem.JTextField
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.feature.agents.R

/**
 * Renders "Blocked by" and "Blocks" sections strictly by task title (never exposing raw task IDs).
 * Only rendered when there is at least one active gate or blocked dependent.
 */
internal fun LazyListScope.coreTaskDependencySections(
    gates: List<CoreTaskGate>,
    blocks: List<CoreTaskPrerequisite>,
    canWrite: Boolean,
    terminal: Boolean,
    busy: Boolean,
    onOpenTask: (TaskID) -> Unit,
    onOpenLink: (String) -> Unit,
    onMarkManualDone: (CoreTaskGate) -> Unit,
    onRemoveBlocker: (CoreTaskGate) -> Unit,
    onAddBlocker: () -> Unit,
) {
    val activeGates = gates.filter { it.state == CoreTaskGate.State.Active }
    if (activeGates.isNotEmpty()) {
        item(key = "core-detail-blocked-by-header") {
            JSectionHeader(
                title = stringResource(R.string.agents_tasks_kernel_blocked_by_title),
                count = activeGates.size,
                modifier = Modifier.testTag("core-detail-blocked-by-header"),
            )
        }
        val totalRows = activeGates.size + if (canWrite && !terminal) 1 else 0
        activeGates.forEachIndexed { index, gate ->
            item(key = "core-detail-gate-${gate.id.raw}") {
                JGroupItem(GroupPosition.of(index, totalRows)) {
                    CoreTaskBlockerRow(
                        gate = gate,
                        canWrite = canWrite,
                        busy = busy,
                        onOpenTask = onOpenTask,
                        onOpenLink = onOpenLink,
                        onMarkManualDone = { onMarkManualDone(gate) },
                        onRemove = { onRemoveBlocker(gate) },
                    )
                }
            }
        }
        if (canWrite && !terminal) {
            item(key = "core-detail-add-blocker-row") {
                JGroupItem(GroupPosition.of(activeGates.size, totalRows)) {
                    JRow(
                        title = stringResource(R.string.agents_tasks_kernel_add_blocker),
                        leadingIcon = PersonaIcons.add,
                        leadingIconTint = PersonaTheme.palette.accent,
                        onClick = onAddBlocker,
                        enabled = !busy,
                        modifier = Modifier.testTag("core-detail-add-blocker"),
                    )
                }
            }
        }
    }
    if (blocks.isNotEmpty()) {
        item(key = "core-detail-blocks-header") {
            JSectionHeader(
                title = stringResource(R.string.agents_tasks_kernel_blocks_title),
                count = blocks.size,
                modifier = Modifier.testTag("core-detail-blocks-header"),
            )
        }
        blocks.forEachIndexed { index, dependent ->
            item(key = "core-detail-blocks-${dependent.id.raw}") {
                JGroupItem(GroupPosition.of(index, blocks.size)) {
                    val label = dependent.title.trim().ifEmpty {
                        stringResource(R.string.agents_tasks_kernel_deleted_task)
                    }
                    JRow(
                        title = label,
                        leadingIcon = PersonaIcons.todo,
                        onClick = { onOpenTask(dependent.id) },
                        chevron = true,
                        modifier = Modifier.testTag("core-detail-blocks-row-${dependent.id.raw}"),
                    )
                }
            }
        }
        item(key = "core-detail-blocks-footer") {
            Spacer(Modifier.height(Tokens.Space.xs))
            Text(
                text = stringResource(R.string.agents_tasks_kernel_blocks_hint),
                style = PersonaTheme.type.caption,
                color = PersonaTheme.palette.ink3,
                modifier = Modifier.padding(horizontal = Tokens.Space.xs),
            )
        }
    }
}

@Composable
private fun CoreTaskBlockerRow(
    gate: CoreTaskGate,
    canWrite: Boolean,
    busy: Boolean,
    onOpenTask: (TaskID) -> Unit,
    onOpenLink: (String) -> Unit,
    onMarkManualDone: () -> Unit,
    onRemove: () -> Unit,
) {
    val palette = PersonaTheme.palette
    when (gate.kind) {
        CoreTaskGate.Kind.TaskDone -> {
            val title = TasksKernelFormat.blockerTaskTitle(gate)
            val statusLabel = stringResource(TasksKernelFormat.blockerTargetStatusLabelRes(gate.targetStatus))
            val statusTone = if (gate.targetStatus == CoreTaskGate.TargetStatus.Done) Status.Unread else Status.Idle
            JRow(
                onClick = if (title != null) ({ onOpenTask(TaskID(gate.target)) }) else null,
                chevron = title != null,
                modifier = Modifier.testTag("core-detail-blocker-task-${gate.id.raw}"),
                trailing = {
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    ) {
                        if (title != null) JTag(text = statusLabel, status = statusTone)
                        if (canWrite) {
                            JIconButton(
                                icon = PersonaIcons.close,
                                contentDescription = stringResource(R.string.agents_tasks_kernel_remove_blocker),
                                onClick = onRemove,
                                enabled = !busy,
                                raised = false,
                            )
                        }
                    }
                },
            ) {
                JIcon(PersonaIcons.todo, null, tint = palette.ink2)
                Spacer(Modifier.width(Tokens.Space.m))
                Text(
                    text = title ?: stringResource(R.string.agents_tasks_kernel_deleted_task),
                    style = PersonaTheme.type.body,
                    color = if (title != null) palette.ink else palette.ink3,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
            }
        }
        CoreTaskGate.Kind.PullRequestMerged -> {
            val url = TasksKernelFormat.validPullRequestUrl(gate.target)
            JRow(
                onClick = url?.let { link -> { onOpenLink(link) } },
                chevron = url != null,
                modifier = Modifier.testTag("core-detail-blocker-pr-${gate.id.raw}"),
                trailing = if (canWrite) ({
                    JIconButton(
                        icon = PersonaIcons.close,
                        contentDescription = stringResource(R.string.agents_tasks_kernel_remove_blocker),
                        onClick = onRemove,
                        enabled = !busy,
                        raised = false,
                    )
                }) else null,
            ) {
                JIcon(PersonaIcons.pullRequest, null, tint = palette.ink2)
                Spacer(Modifier.width(Tokens.Space.m))
                Column(Modifier.weight(1f)) {
                    Text(
                        text = TasksKernelFormat.pullRequestLabel(gate.target),
                        style = PersonaTheme.type.body,
                        color = if (url != null) palette.link else palette.ink,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                    )
                    Text(
                        text = stringResource(R.string.agents_tasks_kernel_pr_blocker_hint),
                        style = PersonaTheme.type.caption,
                        color = palette.ink3,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
        }
        CoreTaskGate.Kind.Manual, CoreTaskGate.Kind.Unknown -> {
            JRow(
                modifier = Modifier.testTag("core-detail-blocker-manual-${gate.id.raw}"),
                trailing = if (canWrite) ({
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    ) {
                        if (gate.kind == CoreTaskGate.Kind.Manual) {
                            JButton(
                                text = stringResource(R.string.agents_tasks_kernel_mark_blocker_done),
                                onClick = onMarkManualDone,
                                kind = JButtonKind.Secondary,
                                size = JButtonSize.Small,
                                enabled = !busy,
                                modifier = Modifier.testTag("core-detail-blocker-satisfy-${gate.id.raw}"),
                            )
                        }
                        JIconButton(
                            icon = PersonaIcons.close,
                            contentDescription = stringResource(R.string.agents_tasks_kernel_remove_blocker),
                            onClick = onRemove,
                            enabled = !busy,
                            raised = false,
                        )
                    }
                }) else null,
            ) {
                JIcon(PersonaIcons.waitsForYou, null, tint = palette.ink2)
                Spacer(Modifier.width(Tokens.Space.m))
                Column(Modifier.weight(1f)) {
                    Text(
                        text = gate.target,
                        style = PersonaTheme.type.body,
                        color = palette.ink,
                        maxLines = 3,
                        overflow = TextOverflow.Ellipsis,
                    )
                    if (gate.kind == CoreTaskGate.Kind.Manual) {
                        Text(
                            text = stringResource(R.string.agents_tasks_kernel_manual_blocker_hint),
                            style = PersonaTheme.type.caption,
                            color = palette.ink3,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
            }
        }
    }
}

/** Add Blocker sheet: pick an open task by title, paste a pull request link, or type a manual wait. */
@Composable
internal fun CoreTaskAddBlockerSheet(
    address: TaskAddress,
    controller: CoreTasksController,
    excluding: Set<TaskID>,
    onDismiss: () -> Unit,
    onAdded: () -> Unit,
) {
    var kind by remember { mutableStateOf(CoreTaskBlockerKind.Task) }
    var search by remember { mutableStateOf("") }
    var inputText by remember { mutableStateOf("") }
    var loaded by remember { mutableStateOf<List<TaskSummary>?>(null) }
    var hasMore by remember { mutableStateOf(false) }
    var found by remember { mutableStateOf<List<TaskSummary>>(emptyList()) }
    var adding by remember { mutableStateOf(false) }
    var errorText by remember { mutableStateOf<String?>(null) }
    val scope = rememberCoroutineScope()
    val fallbackError = stringResource(R.string.agents_tasks_kernel_action_failed)

    LaunchedEffect(controller, address) {
        runCatching { controller.loadBlockerCandidates() }
            .onSuccess { (tasks, more) ->
                loaded = tasks
                hasMore = more
            }
            .onFailure {
                loaded = emptyList()
                hasMore = true
            }
    }
    LaunchedEffect(search, hasMore) {
        val trimmed = search.trim()
        if (trimmed.isEmpty() || !hasMore) {
            found = emptyList()
            return@LaunchedEffect
        }
        delay(250)
        runCatching { controller.loadBlockerCandidates(trimmed) }
            .onSuccess { (tasks, _) -> found = tasks }
    }

    val candidates = remember(loaded, found, search, excluding) {
        TasksKernelFormat.blockerCandidates(
            loaded = loaded.orEmpty(),
            found = found,
            query = search,
            excluding = excluding,
        )
    }
    val submitBlocker: (CoreTaskBlocker) -> Unit = { blocker ->
        if (!adding) {
            adding = true
            errorText = null
            scope.launch {
                val result = controller.addBlocker(address, blocker)
                adding = false
                result.onSuccess { onAdded() }.onFailure { error ->
                    errorText = error.message?.takeIf(String::isNotBlank) ?: fallbackError
                }
            }
        }
    }

    JSheet(
        onDismiss = onDismiss,
        title = stringResource(R.string.agents_tasks_kernel_add_blocker),
        dismissible = !adding,
        scrollable = true,
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
            JSegmented(
                options = listOf(
                    JSegment(stringResource(R.string.agents_tasks_kernel_blocker_kind_task)),
                    JSegment(stringResource(R.string.agents_tasks_kernel_blocker_kind_pr)),
                    JSegment(stringResource(R.string.agents_tasks_kernel_blocker_kind_manual)),
                ),
                selected = kind.ordinal,
                onSelect = {
                    kind = CoreTaskBlockerKind.entries[it]
                    inputText = ""
                    errorText = null
                },
                compact = true,
                modifier = Modifier.fillMaxWidth().testTag("core-blocker-kind-strip"),
            )
            errorText?.let { JNotice(text = it, status = Status.NeedsYou, icon = PersonaIcons.error) }
            when (kind) {
                CoreTaskBlockerKind.Task -> {
                    JSearchField(
                        query = search,
                        onQueryChange = { search = it },
                        placeholder = stringResource(R.string.agents_tasks_kernel_blocker_search_placeholder),
                        modifier = Modifier.fillMaxWidth().testTag("core-blocker-task-search"),
                    )
                    if (loaded == null) {
                        JLoading(text = stringResource(R.string.agents_tasks_kernel_loading))
                    } else if (candidates.isEmpty()) {
                        Text(
                            text = stringResource(R.string.agents_tasks_kernel_blocker_no_tasks),
                            style = PersonaTheme.type.callout,
                            color = PersonaTheme.palette.ink2,
                        )
                    } else {
                        Column {
                            candidates.forEachIndexed { index, task ->
                                JGroupItem(GroupPosition.of(index, candidates.size)) {
                                    JRow(
                                        title = task.title.raw,
                                        leadingIcon = PersonaIcons.todo,
                                        onClick = { submitBlocker(CoreTaskBlocker.Task(task.id)) },
                                        enabled = !adding,
                                        modifier = Modifier.testTag("core-blocker-candidate-${task.id.raw}"),
                                    )
                                }
                            }
                        }
                    }
                }
                CoreTaskBlockerKind.PullRequest -> {
                    val validUrl = TasksKernelFormat.validPullRequestUrl(inputText)
                    JTextField(
                        value = inputText,
                        onValueChange = { inputText = it },
                        label = stringResource(R.string.agents_tasks_kernel_blocker_pr_label),
                        placeholder = stringResource(R.string.agents_tasks_kernel_blocker_pr_placeholder),
                        supportingText = stringResource(R.string.agents_tasks_kernel_pr_blocker_hint),
                        singleLine = true,
                        enabled = !adding,
                        modifier = Modifier.fillMaxWidth().testTag("core-blocker-pr-input"),
                    )
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
                        JButton(
                            text = stringResource(R.string.agents_tasks_kernel_add_action),
                            onClick = { validUrl?.let { submitBlocker(CoreTaskBlocker.PullRequest(it)) } },
                            kind = JButtonKind.Primary,
                            size = JButtonSize.Medium,
                            enabled = validUrl != null && !adding,
                            loading = adding,
                            modifier = Modifier.testTag("core-blocker-submit"),
                        )
                    }
                }
                CoreTaskBlockerKind.Manual -> {
                    val trimmed = inputText.trim()
                    JTextField(
                        value = inputText,
                        onValueChange = { inputText = it },
                        label = stringResource(R.string.agents_tasks_kernel_blocker_manual_label),
                        placeholder = stringResource(R.string.agents_tasks_kernel_blocker_manual_placeholder),
                        supportingText = stringResource(R.string.agents_tasks_kernel_manual_blocker_hint),
                        minLines = 2,
                        maxLines = 4,
                        enabled = !adding,
                        modifier = Modifier.fillMaxWidth().testTag("core-blocker-manual-input"),
                    )
                    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
                        JButton(
                            text = stringResource(R.string.agents_tasks_kernel_add_action),
                            onClick = { if (trimmed.isNotEmpty()) submitBlocker(CoreTaskBlocker.Manual(trimmed)) },
                            kind = JButtonKind.Primary,
                            size = JButtonSize.Medium,
                            enabled = trimmed.isNotEmpty() && !adding,
                            loading = adding,
                            modifier = Modifier.testTag("core-blocker-submit"),
                        )
                    }
                }
            }
        }
    }
}
