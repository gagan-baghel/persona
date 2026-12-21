package persona.module.taskworkspace

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JEmptyState
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JLoading
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRow
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JTag
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons

internal fun LazyListScope.taskWorkspaceGovernanceItems(
    state: TaskWorkspaceUiState,
    onRefresh: () -> Unit,
    onOpenTask: (String) -> Unit,
) {
    // 1. Write Conflicts section
    val conflicts = state.scopedConflicts
    item(key = "tw-conflicts-header") {
        JSectionHeader(
            title = stringResource(R.string.task_workspace_conflicts_heading),
            count = conflicts.size.takeIf { it > 0 },
            modifier = Modifier.testTag("task-workspace-conflicts-header"),
        )
    }

    when {
        state.conflictsLoading && state.conflictsOutcome == null -> {
            item(key = "tw-conflicts-loading") { JLoading() }
        }
        state.conflictsOutcome !is TaskWorkspaceOutcome.Loaded -> {
            item(key = "tw-conflicts-error") {
                JNotice(
                    text = stringResource(R.string.task_workspace_conflicts_load_error),
                    status = Status.Error,
                    icon = PersonaIcons.error,
                    actionLabel = stringResource(R.string.task_workspace_retry),
                    onAction = onRefresh,
                    inlineAction = true,
                )
            }
        }
        conflicts.isEmpty() -> {
            item(key = "tw-conflicts-empty") {
                JEmptyState(
                    title = stringResource(R.string.task_workspace_conflicts_empty_title),
                    description = stringResource(R.string.task_workspace_conflicts_empty_body),
                    icon = PersonaIcons.privacy,
                    modifier = Modifier.testTag("task-workspace-conflicts-empty"),
                )
            }
        }
        else -> {
            conflicts.forEachIndexed { idx, conflict ->
                item(key = "tw-conflict-$idx-${conflict.taskA}-${conflict.taskB}") {
                    JGroupItem(GroupPosition.of(idx, conflicts.size)) {
                        WriteConflictCardRow(
                            conflict = conflict,
                            titleA = state.resolveTaskTitle(conflict.taskA),
                            titleB = state.resolveTaskTitle(conflict.taskB),
                            onOpenTask = onOpenTask,
                        )
                    }
                }
            }
        }
    }

    // 2. Merge Train section
    val train = state.scopedMergeTrain
    val trainItemCount = train?.let { TaskWorkspaceProjection.mergeTrainItemCount(it) } ?: 0
    item(key = "tw-mergetrain-header") {
        Spacer(Modifier.height(Tokens.Space.m))
        JSectionHeader(
            title = stringResource(R.string.task_workspace_mergetrain_heading),
            count = trainItemCount.takeIf { it > 0 },
            modifier = Modifier.testTag("task-workspace-mergetrain-header"),
        )
    }

    when {
        state.mergeTrainLoading && state.mergeTrainOutcome == null -> {
            item(key = "tw-mergetrain-loading") { JLoading() }
        }
        train == null -> {
            item(key = "tw-mergetrain-error") {
                JNotice(
                    text = stringResource(R.string.task_workspace_mergetrain_load_error),
                    status = Status.Error,
                    icon = PersonaIcons.error,
                    actionLabel = stringResource(R.string.task_workspace_retry),
                    onAction = onRefresh,
                    inlineAction = true,
                )
            }
        }
        train.repos.isEmpty() || trainItemCount == 0 -> {
            item(key = "tw-mergetrain-empty") {
                JEmptyState(
                    title = stringResource(R.string.task_workspace_mergetrain_empty_title),
                    description = stringResource(R.string.task_workspace_mergetrain_empty_body),
                    icon = PersonaIcons.pullRequest,
                    modifier = Modifier.testTag("task-workspace-mergetrain-empty"),
                )
            }
        }
        else -> {
            for (repoQueue in train.repos) {
                val orderedItems = buildList {
                    repoQueue.head?.let { add(it to true) }
                    repoQueue.queue.forEach { add(it to false) }
                }
                if (orderedItems.isEmpty()) continue
                item(key = "tw-mergetrain-repo-${repoQueue.repoKey}") {
                    Text(
                        text = repoQueue.repoKey,
                        style = PersonaTheme.type.label,
                        color = PersonaTheme.palette.ink2,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier.padding(
                            top = Tokens.Space.s,
                            bottom = Tokens.Space.xs,
                            start = Tokens.Space.xs,
                            end = Tokens.Space.xs,
                        ),
                    )
                }
                orderedItems.forEachIndexed { idx, (entry, isHead) ->
                    item(key = "tw-mergetrain-item-${repoQueue.repoKey}-${entry.todoId}-$idx") {
                        JGroupItem(GroupPosition.of(idx, orderedItems.size)) {
                            MergeTrainItemRow(
                                item = entry,
                                isHead = isHead,
                                title = state.resolveTaskTitle(entry.todoId),
                                onOpenTask = { onOpenTask(entry.todoId) },
                            )
                        }
                    }
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun WriteConflictCardRow(
    conflict: WorkspaceWriteConflict,
    titleA: String,
    titleB: String,
    onOpenTask: (String) -> Unit,
) {
    val palette = PersonaTheme.palette
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .padding(vertical = Tokens.Space.s)
            .testTag("task-workspace-conflict-row-${conflict.taskA}-${conflict.taskB}"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = Tokens.Space.m),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            Text(
                text = conflict.repoKey,
                style = PersonaTheme.type.label,
                color = palette.ink,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
            ) {
                JTag(
                    text = stringResource(conflictLayerLabelRes(conflict.layer)),
                    status = Status.NeedsYou,
                )
                JTag(
                    text = stringResource(conflictActionLabelRes(conflict.action)),
                    status = if (conflict.action == WorkspaceConflictAction.WarnOverridden) Status.Error else Status.Waiting,
                )
            }
        }
        JRow(
            title = titleA,
            leadingIcon = PersonaIcons.taskPlan,
            onClick = { onOpenTask(conflict.taskA) },
            chevron = true,
        )
        JRow(
            title = titleB,
            leadingIcon = PersonaIcons.taskPlan,
            onClick = { onOpenTask(conflict.taskB) },
            chevron = true,
        )
        if (conflict.staticOverlaps.isNotEmpty() || conflict.runtimeFiles.isNotEmpty()) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = Tokens.Space.m),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
            ) {
                if (conflict.staticOverlaps.isNotEmpty()) {
                    Text(
                        text = stringResource(
                            R.string.task_workspace_conflict_paths,
                            conflict.staticOverlaps.joinToString(", "),
                        ),
                        style = PersonaTheme.type.caption,
                        color = palette.ink3,
                        maxLines = 3,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                if (conflict.runtimeFiles.isNotEmpty()) {
                    Text(
                        text = stringResource(
                            R.string.task_workspace_conflict_files,
                            conflict.runtimeFiles.joinToString(", "),
                        ),
                        style = PersonaTheme.type.caption,
                        color = palette.ink3,
                        maxLines = 3,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun MergeTrainItemRow(
    item: WorkspaceMergeTrainItem,
    isHead: Boolean,
    title: String,
    onOpenTask: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val stateStatus = when (item.state) {
        WorkspaceMergeTrainState.Active -> Status.Working
        WorkspaceMergeTrainState.AwaitingApproval -> Status.NeedsYou
        WorkspaceMergeTrainState.Queued -> Status.Waiting
        WorkspaceMergeTrainState.Unknown -> Status.Idle
    }
    JRow(
        onClick = onOpenTask,
        chevron = true,
        modifier = Modifier.testTag("task-workspace-mergetrain-row-${item.todoId}"),
    ) {
        Column(
            modifier = Modifier.weight(1f),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            Text(
                text = title,
                style = PersonaTheme.type.bodyStrong,
                color = palette.ink,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
            )
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
            ) {
                JTag(
                    text = if (isHead) {
                        stringResource(R.string.task_workspace_mergetrain_head)
                    } else {
                        stringResource(R.string.task_workspace_mergetrain_position, item.position)
                    },
                )
                item.prNumber?.takeIf { it > 0 }?.let { prNum ->
                    JTag(text = stringResource(R.string.task_workspace_mergetrain_pr, prNum))
                }
                JTag(
                    text = stringResource(mergeTrainStateLabelRes(item.state)),
                    status = stateStatus,
                )
                if (item.approved) {
                    JTag(
                        text = stringResource(R.string.task_workspace_mergetrain_approved),
                        status = Status.Unread,
                    )
                }
                if (item.conflicts) {
                    JTag(
                        text = stringResource(R.string.task_workspace_mergetrain_conflicts),
                        status = Status.Error,
                    )
                }
            }
            val policyRes = mergeTrainPolicyLabelRes(item.policy)
            if (policyRes != null) {
                Text(
                    text = stringResource(policyRes),
                    style = PersonaTheme.type.micro,
                    color = palette.ink3,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
    }
}

private fun conflictLayerLabelRes(layer: WorkspaceConflictLayer): Int = when (layer) {
    WorkspaceConflictLayer.Static -> R.string.task_workspace_conflict_layer_static
    WorkspaceConflictLayer.Runtime -> R.string.task_workspace_conflict_layer_runtime
    WorkspaceConflictLayer.Both -> R.string.task_workspace_conflict_layer_both
    WorkspaceConflictLayer.Unknown -> R.string.task_workspace_conflict_layer_other
}

private fun conflictActionLabelRes(action: WorkspaceConflictAction): Int = when (action) {
    WorkspaceConflictAction.Serialize -> R.string.task_workspace_conflict_action_serialize
    WorkspaceConflictAction.WarnOverridden -> R.string.task_workspace_conflict_action_warn_overridden
    WorkspaceConflictAction.Unknown -> R.string.task_workspace_conflict_action_other
}

private fun mergeTrainStateLabelRes(state: WorkspaceMergeTrainState): Int = when (state) {
    WorkspaceMergeTrainState.Active -> R.string.task_workspace_mergetrain_state_active
    WorkspaceMergeTrainState.Queued -> R.string.task_workspace_mergetrain_state_queued
    WorkspaceMergeTrainState.AwaitingApproval -> R.string.task_workspace_mergetrain_state_awaiting_approval
    WorkspaceMergeTrainState.Unknown -> R.string.task_workspace_mergetrain_state_other
}

private fun mergeTrainPolicyLabelRes(policy: WorkspaceMergeTrainReviewPolicy): Int? = when (policy) {
    WorkspaceMergeTrainReviewPolicy.HumanReviewRequired -> R.string.task_workspace_mergetrain_policy_human_review
    WorkspaceMergeTrainReviewPolicy.AutoMerge -> R.string.task_workspace_mergetrain_policy_auto_merge
    WorkspaceMergeTrainReviewPolicy.Unknown -> null
}
