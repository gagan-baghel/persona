package persona.module.taskworkspace

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCheckbox
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JLoading
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRadio
import persona.core.designsystem.JRow
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JSegment
import persona.core.designsystem.JSegmented
import persona.core.designsystem.JSheet
import persona.core.designsystem.JSwitchRow
import persona.core.designsystem.JTextField
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons

internal enum class OrganizeTool {
    Direction,
    Parent,
    Split,
    Merge,
}

private val OrganizeToolOrder = listOf(
    OrganizeTool.Direction,
    OrganizeTool.Parent,
    OrganizeTool.Split,
    OrganizeTool.Merge,
)

private val SplitPriorityOrder = listOf(
    WorkspaceSplitPriority.High,
    WorkspaceSplitPriority.Normal,
    WorkspaceSplitPriority.Low,
)

private data class SplitDraftRow(
    val key: Int,
    val title: String = "",
    val notes: String = "",
    val priority: WorkspaceSplitPriority = WorkspaceSplitPriority.Normal,
    val copyRepoLinks: Boolean = false,
)

@Composable
internal fun TaskWorkspaceFilterSheet(
    directions: List<WorkspaceFilterOption>,
    repositories: List<WorkspaceFilterOption>,
    selectedDirectionId: String?,
    selectedRepositoryIds: Set<String>,
    staleOnly: Boolean,
    onSelectDirection: (String?) -> Unit,
    onToggleRepository: (String) -> Unit,
    onSetStaleOnly: (Boolean) -> Unit,
    onClearAll: () -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = PersonaTheme.palette
    JSheet(
        onDismiss = onDismiss,
        title = stringResource(R.string.task_workspace_filters),
        scrollable = true,
        modifier = Modifier.testTag("task-workspace-filter-sheet"),
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
            Column {
                JSectionHeader(stringResource(R.string.task_workspace_filter_direction))
                val totalDirectionRows = directions.size + 1
                JGroupItem(GroupPosition.of(0, totalDirectionRows)) {
                    JRow(
                        title = stringResource(R.string.task_workspace_filter_all_directions),
                        trailing = { JRadio(selected = selectedDirectionId == null, onClick = null) },
                        onClick = { onSelectDirection(null) },
                        chevron = false,
                        modifier = Modifier.testTag("task-workspace-filter-dir-all"),
                    )
                }
                directions.forEachIndexed { idx, dir ->
                    JGroupItem(GroupPosition.of(idx + 1, totalDirectionRows)) {
                        JRow(
                            title = dir.label,
                            value = dir.count?.toString(),
                            trailing = { JRadio(selected = selectedDirectionId == dir.id, onClick = null) },
                            onClick = { onSelectDirection(dir.id) },
                            chevron = false,
                            modifier = Modifier.testTag("task-workspace-filter-dir-${dir.id}"),
                        )
                    }
                }
            }

            Column {
                JSectionHeader(stringResource(R.string.task_workspace_filter_repositories))
                if (repositories.isEmpty()) {
                    Text(
                        text = stringResource(R.string.task_workspace_filter_repositories_empty),
                        style = PersonaTheme.type.callout,
                        color = palette.ink3,
                        modifier = Modifier.padding(horizontal = Tokens.Space.xs, vertical = Tokens.Space.s),
                    )
                } else {
                    repositories.forEachIndexed { idx, repo ->
                        val checked = repo.id in selectedRepositoryIds
                        JGroupItem(GroupPosition.of(idx, repositories.size)) {
                            JRow(
                                title = repo.label,
                                value = repo.count?.toString(),
                                trailing = { JCheckbox(checked = checked, onCheckedChange = null) },
                                onClick = { onToggleRepository(repo.id) },
                                chevron = false,
                                modifier = Modifier.testTag("task-workspace-filter-repo-${repo.id}"),
                            )
                        }
                    }
                }
            }

            JGroupItem(GroupPosition.Single) {
                JSwitchRow(
                    title = stringResource(R.string.task_workspace_filter_stale),
                    subtitle = stringResource(R.string.task_workspace_filter_stale_hint),
                    checked = staleOnly,
                    onCheckedChange = onSetStaleOnly,
                    modifier = Modifier.testTag("task-workspace-filter-stale-switch"),
                )
            }

            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
            ) {
                JButton(
                    text = stringResource(R.string.task_workspace_clear_all),
                    onClick = onClearAll,
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Medium,
                )
                JButton(
                    text = stringResource(R.string.task_workspace_done),
                    onClick = onDismiss,
                    kind = JButtonKind.Primary,
                    size = JButtonSize.Medium,
                    modifier = Modifier.testTag("task-workspace-filter-done"),
                )
            }
        }
    }
}

@Composable
internal fun TaskWorkspaceOrganizeSheet(
    task: WorkspaceTaskCard,
    state: TaskWorkspaceUiState,
    directions: List<WorkspaceFilterOption>,
    candidateTasks: List<WorkspaceTaskCard>,
    initialTool: OrganizeTool = OrganizeTool.Direction,
    onMoveDirection: (directionId: String, includeChildren: Boolean) -> Unit,
    onSetParent: (parentId: String) -> Unit,
    onDetachParent: () -> Unit,
    onSplit: (WorkspaceSplitRequest) -> Unit,
    onMerge: (WorkspaceMergeRequest) -> Unit,
    onRefreshConflict: () -> Unit,
    onDismiss: () -> Unit,
) {
    var tool by remember(task.id, initialTool) { mutableStateOf(initialTool) }
    val palette = PersonaTheme.palette

    JSheet(
        onDismiss = onDismiss,
        title = stringResource(R.string.task_workspace_organize_title),
        dismissible = !state.mutationBusy,
        scrollable = true,
        modifier = Modifier.testTag("task-workspace-organize-sheet"),
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
            Text(
                text = if (task.hasResolvedTitle) task.title else stringResource(R.string.task_workspace_untitled_task),
                style = PersonaTheme.type.callout,
                color = palette.ink2,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
            )

            val segments = listOf(
                JSegment(label = stringResource(R.string.task_workspace_organize_tab_direction)),
                JSegment(label = stringResource(R.string.task_workspace_organize_tab_parent)),
                JSegment(label = stringResource(R.string.task_workspace_organize_tab_split)),
                JSegment(label = stringResource(R.string.task_workspace_organize_tab_merge)),
            )
            JSegmented(
                options = segments,
                selected = OrganizeToolOrder.indexOf(tool).coerceAtLeast(0),
                onSelect = { idx -> tool = OrganizeToolOrder[idx] },
                compact = true,
                modifier = Modifier
                    .fillMaxWidth()
                    .testTag("task-workspace-organize-tabs"),
            )

            if (state.mutationConflict != null) {
                JNotice(
                    title = stringResource(R.string.task_workspace_conflict_title),
                    text = state.mutationConflict.takeIf { it.isNotBlank() }
                        ?: stringResource(R.string.task_workspace_conflict_body),
                    status = Status.NeedsYou,
                    icon = PersonaIcons.error,
                    actionLabel = stringResource(R.string.task_workspace_refresh),
                    onAction = onRefreshConflict,
                    modifier = Modifier.testTag("task-workspace-organize-conflict"),
                )
            }
            if (state.mutationError != null) {
                JNotice(
                    text = state.mutationError,
                    status = Status.Error,
                    icon = PersonaIcons.error,
                )
            }

            when (tool) {
                OrganizeTool.Direction -> OrganizeDirectionPane(
                    task = task,
                    directions = directions,
                    busy = state.mutationBusy,
                    onMove = onMoveDirection,
                    onCancel = onDismiss,
                )
                OrganizeTool.Parent -> OrganizeParentPane(
                    task = task,
                    state = state,
                    candidateTasks = candidateTasks,
                    onSetParent = onSetParent,
                    onDetachParent = onDetachParent,
                    onCancel = onDismiss,
                )
                OrganizeTool.Split -> OrganizeSplitPane(
                    busy = state.mutationBusy,
                    onSplit = onSplit,
                    onCancel = onDismiss,
                )
                OrganizeTool.Merge -> OrganizeMergePane(
                    task = task,
                    candidateTasks = candidateTasks,
                    busy = state.mutationBusy,
                    onMerge = onMerge,
                    onCancel = onDismiss,
                )
            }
        }
    }
}

@Composable
private fun OrganizeDirectionPane(
    task: WorkspaceTaskCard,
    directions: List<WorkspaceFilterOption>,
    busy: Boolean,
    onMove: (directionId: String, includeChildren: Boolean) -> Unit,
    onCancel: () -> Unit,
) {
    var selectedDir by remember(task.id) { mutableStateOf(task.directionId) }
    var includeChildren by remember(task.id) { mutableStateOf(false) }

    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
        Column {
            val total = directions.size + 1
            directions.forEachIndexed { idx, dir ->
                JGroupItem(GroupPosition.of(idx, total)) {
                    JRow(
                        title = dir.label,
                        trailing = { JRadio(selected = selectedDir == dir.id, onClick = null) },
                        onClick = { if (!busy) selectedDir = dir.id },
                        chevron = false,
                        enabled = !busy,
                        modifier = Modifier.testTag("task-workspace-move-dir-${dir.id}"),
                    )
                }
            }
            JGroupItem(GroupPosition.of(directions.size, total)) {
                JRow(
                    title = stringResource(R.string.task_workspace_uncategorized),
                    trailing = { JRadio(selected = selectedDir.isEmpty(), onClick = null) },
                    onClick = { if (!busy) selectedDir = "" },
                    chevron = false,
                    enabled = !busy,
                    modifier = Modifier.testTag("task-workspace-move-dir-uncategorized"),
                )
            }
        }
        if (task.hasChildren) {
            JGroupItem(GroupPosition.Single) {
                JSwitchRow(
                    title = stringResource(R.string.task_workspace_move_include_children),
                    checked = includeChildren,
                    onCheckedChange = { includeChildren = it },
                    enabled = !busy,
                )
            }
        }
        Row(
            Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
        ) {
            JButton(
                text = stringResource(R.string.task_workspace_cancel),
                onClick = onCancel,
                kind = JButtonKind.Quiet,
                size = JButtonSize.Medium,
                enabled = !busy,
            )
            JButton(
                text = stringResource(R.string.task_workspace_move_apply),
                onClick = { onMove(selectedDir, includeChildren) },
                kind = JButtonKind.Primary,
                size = JButtonSize.Medium,
                enabled = !busy,
                loading = busy,
                modifier = Modifier.testTag("task-workspace-move-submit"),
            )
        }
    }
}

@Composable
private fun OrganizeParentPane(
    task: WorkspaceTaskCard,
    state: TaskWorkspaceUiState,
    candidateTasks: List<WorkspaceTaskCard>,
    onSetParent: (String) -> Unit,
    onDetachParent: () -> Unit,
    onCancel: () -> Unit,
) {
    val hierarchy = state.activeHierarchy?.takeIf { it.taskId == task.id }
    val currentParentId = hierarchy?.partOf?.trim()?.takeIf { it.isNotEmpty() } ?: task.partOf
    val currentParentLabel = hierarchy?.parent?.title?.raw?.trim()?.takeIf { it.isNotEmpty() }
        ?: task.parentTitle
        ?: currentParentId?.let { state.resolveTaskTitle(it) }

    var pickedParentId by remember(task.id, currentParentId) { mutableStateOf(currentParentId.orEmpty()) }
    var customParentId by remember(task.id) { mutableStateOf("") }
    var validationError by remember(task.id) { mutableStateOf<String?>(null) }

    val selfErrorText = stringResource(R.string.task_workspace_hierarchy_self_error)
    val requiredErrorText = stringResource(R.string.task_workspace_hierarchy_required)

    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
        if (state.hierarchyLoading && hierarchy == null) {
            JLoading(text = stringResource(R.string.task_workspace_hierarchy_loading))
        } else {
            JGroupItem(GroupPosition.Single) {
                JRow(
                    title = if (!currentParentLabel.isNullOrBlank()) {
                        stringResource(R.string.task_workspace_hierarchy_current_parent, currentParentLabel)
                    } else {
                        stringResource(R.string.task_workspace_hierarchy_no_parent)
                    },
                    subtitle = hierarchy?.children?.size?.takeIf { it > 0 }?.let { count ->
                        stringResource(R.string.task_workspace_hierarchy_children_count, count)
                    },
                    chevron = false,
                )
            }
            if (!currentParentId.isNullOrBlank()) {
                JButton(
                    text = stringResource(R.string.task_workspace_hierarchy_detach),
                    onClick = onDetachParent,
                    kind = JButtonKind.Destructive,
                    size = JButtonSize.Medium,
                    enabled = !state.mutationBusy,
                    loading = state.mutationBusy,
                    modifier = Modifier
                        .fillMaxWidth()
                        .testTag("task-workspace-hierarchy-detach"),
                )
            }
        }

        if (state.hierarchyError != null) {
            JNotice(text = state.hierarchyError, status = Status.Error, icon = PersonaIcons.error)
        }
        if (validationError != null) {
            JNotice(text = validationError!!, status = Status.NeedsYou, icon = PersonaIcons.error)
        }

        if (candidateTasks.isNotEmpty()) {
            Column {
                JSectionHeader(stringResource(R.string.task_workspace_hierarchy_pick_parent))
                val visible = candidateTasks.take(8)
                visible.forEachIndexed { idx, candidate ->
                    JGroupItem(GroupPosition.of(idx, visible.size)) {
                        JRow(
                            title = if (candidate.hasResolvedTitle) candidate.title else candidate.id,
                            trailing = {
                                JRadio(
                                    selected = customParentId.isBlank() && pickedParentId == candidate.id,
                                    onClick = null,
                                )
                            },
                            onClick = {
                                pickedParentId = candidate.id
                                customParentId = ""
                                validationError = null
                            },
                            chevron = false,
                            enabled = !state.mutationBusy,
                            modifier = Modifier.testTag("task-workspace-parent-opt-${candidate.id}"),
                        )
                    }
                }
            }
        }

        JTextField(
            value = customParentId,
            onValueChange = {
                customParentId = it
                validationError = null
            },
            placeholder = stringResource(R.string.task_workspace_hierarchy_custom_id),
            singleLine = true,
            enabled = !state.mutationBusy,
            modifier = Modifier
                .fillMaxWidth()
                .testTag("task-workspace-parent-custom"),
        )

        Row(
            Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
        ) {
            JButton(
                text = stringResource(R.string.task_workspace_cancel),
                onClick = onCancel,
                kind = JButtonKind.Quiet,
                size = JButtonSize.Medium,
                enabled = !state.mutationBusy,
            )
            JButton(
                text = stringResource(R.string.task_workspace_hierarchy_save),
                onClick = {
                    val targetParent = customParentId.trim().ifEmpty { pickedParentId.trim() }
                    when {
                        targetParent.isEmpty() -> validationError = requiredErrorText
                        targetParent == task.id -> validationError = selfErrorText
                        else -> {
                            validationError = null
                            onSetParent(targetParent)
                        }
                    }
                },
                kind = JButtonKind.Primary,
                size = JButtonSize.Medium,
                enabled = !state.mutationBusy,
                loading = state.mutationBusy,
                modifier = Modifier.testTag("task-workspace-hierarchy-save"),
            )
        }
    }
}

@Composable
private fun OrganizeSplitPane(
    busy: Boolean,
    onSplit: (WorkspaceSplitRequest) -> Unit,
    onCancel: () -> Unit,
) {
    val palette = PersonaTheme.palette
    var drafts by remember { mutableStateOf(listOf(SplitDraftRow(1), SplitDraftRow(2))) }
    var nextKey by remember { mutableStateOf(3) }
    var validationError by remember { mutableStateOf<String?>(null) }
    val titlesRequired = stringResource(R.string.task_workspace_split_titles_required)

    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
        Text(
            text = stringResource(R.string.task_workspace_split_hint),
            style = PersonaTheme.type.callout,
            color = palette.ink2,
        )
        if (validationError != null) {
            JNotice(text = validationError!!, status = Status.NeedsYou, icon = PersonaIcons.error)
        }

        drafts.forEachIndexed { idx, draft ->
            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                Row(
                    Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.SpaceBetween,
                ) {
                    Text(
                        text = stringResource(R.string.task_workspace_split_child_label, idx + 1),
                        style = PersonaTheme.type.label,
                        color = palette.ink2,
                    )
                    if (drafts.size > 1) {
                        JIconButton(
                            icon = PersonaIcons.close,
                            contentDescription = stringResource(R.string.task_workspace_split_remove_child),
                            onClick = { drafts = drafts.filterIndexed { i, _ -> i != idx } },
                            enabled = !busy,
                        )
                    }
                }
                JTextField(
                    value = draft.title,
                    onValueChange = { next ->
                        drafts = drafts.mapIndexed { i, item -> if (i == idx) item.copy(title = next) else item }
                        validationError = null
                    },
                    placeholder = stringResource(R.string.task_workspace_split_title_placeholder),
                    singleLine = true,
                    enabled = !busy,
                    modifier = Modifier
                        .fillMaxWidth()
                        .testTag("task-workspace-split-title-$idx"),
                )
                JTextField(
                    value = draft.notes,
                    onValueChange = { next ->
                        drafts = drafts.mapIndexed { i, item -> if (i == idx) item.copy(notes = next) else item }
                    },
                    placeholder = stringResource(R.string.task_workspace_split_notes_placeholder),
                    singleLine = true,
                    enabled = !busy,
                    modifier = Modifier.fillMaxWidth(),
                )
                val prioritySegments = listOf(
                    JSegment(label = stringResource(R.string.task_workspace_split_priority_high)),
                    JSegment(label = stringResource(R.string.task_workspace_split_priority_normal)),
                    JSegment(label = stringResource(R.string.task_workspace_split_priority_low)),
                )
                JSegmented(
                    options = prioritySegments,
                    selected = SplitPriorityOrder.indexOf(draft.priority).coerceAtLeast(1),
                    onSelect = { pIdx ->
                        val nextPriority = SplitPriorityOrder[pIdx]
                        drafts = drafts.mapIndexed { i, item -> if (i == idx) item.copy(priority = nextPriority) else item }
                    },
                    compact = true,
                    modifier = Modifier.fillMaxWidth(),
                )
                JGroupItem(GroupPosition.Single) {
                    JSwitchRow(
                        title = stringResource(R.string.task_workspace_split_copy_repos),
                        checked = draft.copyRepoLinks,
                        onCheckedChange = { checked ->
                            drafts = drafts.mapIndexed { i, item -> if (i == idx) item.copy(copyRepoLinks = checked) else item }
                        },
                        enabled = !busy,
                    )
                }
            }
        }

        JButton(
            text = stringResource(R.string.task_workspace_split_add_child),
            onClick = {
                drafts = drafts + SplitDraftRow(nextKey)
                nextKey += 1
            },
            icon = PersonaIcons.add,
            kind = JButtonKind.Secondary,
            size = JButtonSize.Medium,
            enabled = !busy,
            modifier = Modifier
                .fillMaxWidth()
                .testTag("task-workspace-split-add"),
        )

        Row(
            Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
        ) {
            JButton(
                text = stringResource(R.string.task_workspace_cancel),
                onClick = onCancel,
                kind = JButtonKind.Quiet,
                size = JButtonSize.Medium,
                enabled = !busy,
            )
            JButton(
                text = stringResource(R.string.task_workspace_split_submit, drafts.size),
                onClick = {
                    val trimmed = drafts.map { it.copy(title = it.title.trim(), notes = it.notes.trim()) }
                    if (trimmed.isEmpty() || trimmed.any { it.title.isEmpty() }) {
                        validationError = titlesRequired
                        return@JButton
                    }
                    onSplit(
                        WorkspaceSplitRequest(
                            children = trimmed.map { row ->
                                WorkspaceSplitChild(
                                    title = row.title,
                                    notes = row.notes.takeIf { it.isNotEmpty() },
                                    priority = row.priority.wire.takeIf { row.priority != WorkspaceSplitPriority.Normal },
                                    copyRepoLinks = if (row.copyRepoLinks) true else null,
                                )
                            },
                        ),
                    )
                },
                kind = JButtonKind.Primary,
                size = JButtonSize.Medium,
                enabled = !busy,
                loading = busy,
                modifier = Modifier.testTag("task-workspace-split-submit"),
            )
        }
    }
}

@Composable
private fun OrganizeMergePane(
    task: WorkspaceTaskCard,
    candidateTasks: List<WorkspaceTaskCard>,
    busy: Boolean,
    onMerge: (WorkspaceMergeRequest) -> Unit,
    onCancel: () -> Unit,
) {
    val palette = PersonaTheme.palette
    var pickedSourceId by remember(task.id) { mutableStateOf("") }
    var customSourceId by remember(task.id) { mutableStateOf("") }
    var forceActiveAgent by remember(task.id) { mutableStateOf(false) }
    var confirming by remember(task.id) { mutableStateOf(false) }
    var validationError by remember(task.id) { mutableStateOf<String?>(null) }

    val sourceRequired = stringResource(R.string.task_workspace_merge_source_required)
    val selfError = stringResource(R.string.task_workspace_merge_self_error)
    val effectiveSourceId = customSourceId.trim().ifEmpty { pickedSourceId.trim() }
    val sourceTitle = candidateTasks.firstOrNull { it.id == effectiveSourceId }?.title ?: effectiveSourceId
    val targetTitle = if (task.hasResolvedTitle) task.title else task.id

    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
        Text(
            text = stringResource(R.string.task_workspace_merge_hint),
            style = PersonaTheme.type.callout,
            color = palette.ink2,
        )
        if (validationError != null) {
            JNotice(text = validationError!!, status = Status.NeedsYou, icon = PersonaIcons.error)
        }

        if (candidateTasks.isNotEmpty()) {
            Column {
                JSectionHeader(stringResource(R.string.task_workspace_merge_pick_source))
                val visible = candidateTasks.take(8)
                visible.forEachIndexed { idx, candidate ->
                    JGroupItem(GroupPosition.of(idx, visible.size)) {
                        JRow(
                            title = if (candidate.hasResolvedTitle) candidate.title else candidate.id,
                            trailing = {
                                JRadio(
                                    selected = customSourceId.isBlank() && pickedSourceId == candidate.id,
                                    onClick = null,
                                )
                            },
                            onClick = {
                                pickedSourceId = candidate.id
                                customSourceId = ""
                                confirming = false
                                validationError = null
                            },
                            chevron = false,
                            enabled = !busy,
                            modifier = Modifier.testTag("task-workspace-merge-src-${candidate.id}"),
                        )
                    }
                }
            }
        }

        JTextField(
            value = customSourceId,
            onValueChange = {
                customSourceId = it
                confirming = false
                validationError = null
            },
            placeholder = stringResource(R.string.task_workspace_merge_custom_id),
            singleLine = true,
            enabled = !busy,
            modifier = Modifier
                .fillMaxWidth()
                .testTag("task-workspace-merge-custom"),
        )

        JGroupItem(GroupPosition.Single) {
            JSwitchRow(
                title = stringResource(R.string.task_workspace_merge_force_active),
                checked = forceActiveAgent,
                onCheckedChange = { forceActiveAgent = it },
                enabled = !busy,
            )
        }

        if (confirming && effectiveSourceId.isNotEmpty()) {
            JNotice(
                text = stringResource(R.string.task_workspace_merge_confirm_body, sourceTitle, targetTitle),
                status = Status.NeedsYou,
                icon = PersonaIcons.error,
                modifier = Modifier.testTag("task-workspace-merge-confirm-notice"),
            )
        }

        Row(
            Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
        ) {
            JButton(
                text = stringResource(R.string.task_workspace_cancel),
                onClick = onCancel,
                kind = JButtonKind.Quiet,
                size = JButtonSize.Medium,
                enabled = !busy,
            )
            if (!confirming) {
                JButton(
                    text = stringResource(R.string.task_workspace_merge_review),
                    onClick = {
                        when {
                            effectiveSourceId.isEmpty() -> validationError = sourceRequired
                            effectiveSourceId == task.id -> validationError = selfError
                            else -> {
                                validationError = null
                                confirming = true
                            }
                        }
                    },
                    kind = JButtonKind.Primary,
                    size = JButtonSize.Medium,
                    enabled = !busy,
                    modifier = Modifier.testTag("task-workspace-merge-review"),
                )
            } else {
                JButton(
                    text = stringResource(R.string.task_workspace_merge_confirm),
                    onClick = {
                        onMerge(
                            WorkspaceMergeRequest(
                                sourceId = effectiveSourceId,
                                forceWithActiveAgent = if (forceActiveAgent) true else null,
                            ),
                        )
                    },
                    kind = JButtonKind.Destructive,
                    size = JButtonSize.Medium,
                    enabled = !busy,
                    loading = busy,
                    modifier = Modifier.testTag("task-workspace-merge-confirm"),
                )
            }
        }
    }
}
