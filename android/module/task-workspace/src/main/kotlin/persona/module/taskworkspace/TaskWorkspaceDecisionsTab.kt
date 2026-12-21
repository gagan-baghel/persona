package persona.module.taskworkspace

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyListScope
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
import persona.core.contracts.generated.TodoDecisionCauseKind
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JCheckbox
import persona.core.designsystem.JChip
import persona.core.designsystem.JEmptyState
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JLoading
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRow
import persona.core.designsystem.JTag
import persona.core.designsystem.JTextField
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons

@OptIn(ExperimentalLayoutApi::class)
internal fun LazyListScope.taskWorkspaceDecisionsItems(
    state: TaskWorkspaceUiState,
    onRefresh: () -> Unit,
    onOpenTask: (String) -> Unit,
    onToggleItem: (String) -> Unit,
    onToggleGroup: (List<String>) -> Unit,
    onSubmitBatch: (option: String?, reply: String?) -> Unit,
    onQuickOption: (WorkspacePendingDecision, String) -> Unit,
    onDismissReceipt: () -> Unit,
) {
    val receipt = state.decisionReceipt
    if (receipt != null) {
        item(key = "tw-decisions-receipt") {
            Spacer(Modifier.height(Tokens.Space.s))
            DecisionReceiptCard(
                receipt = receipt,
                resolveTitle = { state.resolveTaskTitle(it) },
                onOpenTask = onOpenTask,
                onRecheck = onRefresh,
                onDismiss = onDismissReceipt,
            )
        }
    }

    if (state.decisionError != null) {
        item(key = "tw-decisions-submit-error") {
            Spacer(Modifier.height(Tokens.Space.s))
            JNotice(
                text = state.decisionError,
                status = Status.Error,
                icon = PersonaIcons.error,
                actionLabel = stringResource(R.string.task_workspace_dismiss),
                onAction = onDismissReceipt,
                inlineAction = true,
            )
        }
    }

    if (state.decisionsLoading && state.scopedDecisions == null) {
        item(key = "tw-decisions-loading") {
            JLoading(text = stringResource(R.string.task_workspace_loading))
        }
        return
    }

    val decisions = state.scopedDecisions
    if (decisions == null) {
        item(key = "tw-decisions-error") {
            Spacer(Modifier.height(Tokens.Space.m))
            JNotice(
                text = stringResource(R.string.task_workspace_decisions_load_error),
                status = Status.Error,
                icon = PersonaIcons.error,
                actionLabel = stringResource(R.string.task_workspace_retry),
                onAction = onRefresh,
                modifier = Modifier.testTag("task-workspace-decisions-error"),
            )
        }
        return
    }

    if (decisions.groups.isEmpty()) {
        item(key = "tw-decisions-empty") {
            JEmptyState(
                title = stringResource(R.string.task_workspace_decisions_empty_title),
                description = stringResource(R.string.task_workspace_decisions_empty_body),
                icon = PersonaIcons.success,
                modifier = Modifier.testTag("task-workspace-decisions-empty"),
            )
        }
        return
    }

    val allItemsById = decisions.groups.flatMap { it.items }.associateBy { it.taskId }
    val selectedItems = state.selectedDecisionTaskIds.mapNotNull { allItemsById[it] }
    if (selectedItems.isNotEmpty()) {
        item(key = "tw-decisions-batch-bar") {
            Spacer(Modifier.height(Tokens.Space.s))
            BatchDecisionComposerCard(
                selectedItems = selectedItems,
                submitting = state.decisionSubmitting,
                onSubmit = onSubmitBatch,
                onClear = { onToggleGroup(selectedItems.map { it.taskId }) },
            )
        }
    }

    for (group in decisions.groups) {
        val groupIds = group.items.map { it.taskId }
        val allGroupSelected = groupIds.isNotEmpty() && groupIds.all { it in state.selectedDecisionTaskIds }
        item(key = "tw-decision-group-header-${group.key}") {
            Spacer(Modifier.height(Tokens.Space.m))
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = Tokens.Space.xs)
                    .testTag("task-workspace-decision-group-${group.key}"),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
                    ) {
                        JTag(
                            text = stringResource(causeKindLabelRes(group.causeKind)),
                            status = Status.NeedsYou,
                        )
                        JTag(text = group.count.toString())
                    }
                    if (group.label.isNotBlank()) {
                        Text(
                            text = group.label,
                            style = PersonaTheme.type.headline,
                            color = PersonaTheme.palette.ink,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
                JButton(
                    text = stringResource(
                        if (allGroupSelected) {
                            R.string.task_workspace_decisions_deselect_group
                        } else {
                            R.string.task_workspace_decisions_select_group
                        },
                    ),
                    onClick = { onToggleGroup(groupIds) },
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Small,
                    modifier = Modifier.testTag("task-workspace-decision-group-toggle-${group.key}"),
                )
            }
            Spacer(Modifier.height(Tokens.Space.xs))
        }

        group.items.forEachIndexed { idx, item ->
            val checked = item.taskId in state.selectedDecisionTaskIds
            item(key = "tw-decision-item-${group.key}-${item.taskId}") {
                JGroupItem(GroupPosition.of(idx, group.items.size)) {
                    DecisionItemRow(
                        item = item,
                        title = state.resolveTaskTitle(item.taskId),
                        checked = checked,
                        submitting = state.decisionSubmitting,
                        onToggle = { onToggleItem(item.taskId) },
                        onOpenTask = { onOpenTask(item.taskId) },
                        onQuickOption = { opt -> onQuickOption(item, opt) },
                    )
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun DecisionItemRow(
    item: WorkspacePendingDecision,
    title: String,
    checked: Boolean,
    submitting: Boolean,
    onToggle: () -> Unit,
    onOpenTask: () -> Unit,
    onQuickOption: (String) -> Unit,
) {
    val palette = PersonaTheme.palette
    val prompt = item.ask.headline?.trim()?.takeIf { it.isNotEmpty() }
        ?: item.ask.question?.trim()?.takeIf { it.isNotEmpty() }
        ?: item.ask.summary?.trim()?.takeIf { it.isNotEmpty() }
        ?: item.ask.verdict.trim()
    val options = item.ask.options.orEmpty()
        .mapNotNull { it.label.trim().takeIf(String::isNotEmpty) }
        .take(3)

    JRow(
        onClick = onOpenTask,
        chevron = true,
        modifier = Modifier.testTag("task-workspace-decision-row-${item.taskId}"),
    ) {
        JCheckbox(
            checked = checked,
            onCheckedChange = { onToggle() },
            enabled = !submitting,
            modifier = Modifier.testTag("task-workspace-decision-check-${item.taskId}"),
        )
        Spacer(Modifier.width(Tokens.Space.s))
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
            if (prompt.isNotEmpty()) {
                Text(
                    text = prompt,
                    style = PersonaTheme.type.caption,
                    color = palette.ink2,
                    maxLines = 3,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            if (options.isNotEmpty()) {
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
                ) {
                    options.forEach { label ->
                        JChip(
                            text = label,
                            onClick = if (!submitting) ({ onQuickOption(label) }) else null,
                        )
                    }
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun BatchDecisionComposerCard(
    selectedItems: List<WorkspacePendingDecision>,
    submitting: Boolean,
    onSubmit: (option: String?, reply: String?) -> Unit,
    onClear: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val sharedOptions = remember(selectedItems) {
        TaskWorkspaceProjection.sharedDecisionOptions(selectedItems)
    }
    var chosenOption by remember(sharedOptions) { mutableStateOf<String?>(null) }
    var reply by remember { mutableStateOf("") }
    var localError by remember { mutableStateOf<String?>(null) }

    val answerRequiredText = stringResource(R.string.task_workspace_decisions_answer_required)
    val limitExceededText = stringResource(R.string.task_workspace_decisions_batch_limit, WORKSPACE_DECISION_BATCH_LIMIT)

    JCard(
        modifier = Modifier
            .fillMaxWidth()
            .testTag("task-workspace-batch-composer"),
        status = Status.NeedsYou,
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            Row(
                Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(
                    text = stringResource(R.string.task_workspace_decisions_selected_count, selectedItems.size),
                    style = PersonaTheme.type.headline,
                    color = palette.ink,
                )
                JButton(
                    text = stringResource(R.string.task_workspace_clear),
                    onClick = onClear,
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Small,
                    enabled = !submitting,
                )
            }
            if (sharedOptions.isNotEmpty()) {
                Text(
                    text = stringResource(R.string.task_workspace_decisions_shared_options),
                    style = PersonaTheme.type.caption,
                    color = palette.ink2,
                )
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
                ) {
                    sharedOptions.forEach { opt ->
                        JChip(
                            text = opt,
                            selected = chosenOption == opt,
                            onClick = {
                                chosenOption = if (chosenOption == opt) null else opt
                                localError = null
                            },
                        )
                    }
                }
            }
            JTextField(
                value = reply,
                onValueChange = {
                    reply = it
                    localError = null
                },
                placeholder = stringResource(R.string.task_workspace_decisions_reply_placeholder),
                minLines = 2,
                maxLines = 4,
                enabled = !submitting,
                modifier = Modifier
                    .fillMaxWidth()
                    .testTag("task-workspace-batch-reply"),
            )
            if (localError != null) {
                Text(
                    text = localError!!,
                    style = PersonaTheme.type.caption,
                    color = palette.danger.text,
                )
            }
            JButton(
                text = stringResource(R.string.task_workspace_decisions_submit, selectedItems.size),
                onClick = {
                    when {
                        selectedItems.size > WORKSPACE_DECISION_BATCH_LIMIT -> localError = limitExceededText
                        chosenOption.isNullOrBlank() && reply.isBlank() -> localError = answerRequiredText
                        else -> {
                            localError = null
                            onSubmit(chosenOption, reply.trim().takeIf { it.isNotEmpty() })
                            chosenOption = null
                            reply = ""
                        }
                    }
                },
                kind = JButtonKind.Primary,
                size = JButtonSize.Medium,
                enabled = !submitting,
                loading = submitting,
                modifier = Modifier
                    .fillMaxWidth()
                    .testTag("task-workspace-batch-submit"),
            )
        }
    }
}

@Composable
private fun DecisionReceiptCard(
    receipt: WorkspaceDecisionReceipt,
    resolveTitle: (String) -> String,
    onOpenTask: (String) -> Unit,
    onRecheck: () -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = PersonaTheme.palette
    JCard(
        modifier = Modifier
            .fillMaxWidth()
            .testTag("task-workspace-decisions-receipt"),
        status = if (receipt.failed > 0) Status.NeedsYou else Status.Unread,
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            Text(
                text = stringResource(
                    R.string.task_workspace_decisions_receipt_summary,
                    receipt.succeeded,
                    receipt.failed,
                ),
                style = PersonaTheme.type.headline,
                color = palette.ink,
            )
            receipt.results.forEach { res ->
                val tagText = when {
                    res.ok -> stringResource(R.string.task_workspace_decisions_result_ok)
                    res.error?.code == WorkspaceDecisionErrorCode.AskStale ->
                        stringResource(R.string.task_workspace_decisions_result_stale)
                    res.error?.code == WorkspaceDecisionErrorCode.SendInDoubt ->
                        stringResource(R.string.task_workspace_decisions_result_in_doubt)
                    else -> stringResource(R.string.task_workspace_decisions_result_failed)
                }
                val tagStatus = when {
                    res.ok -> Status.Unread
                    res.error?.code == WorkspaceDecisionErrorCode.AskStale -> Status.NeedsYou
                    else -> Status.Error
                }
                JRow(
                    title = resolveTitle(res.taskId),
                    subtitle = res.error?.message?.takeIf { it.isNotBlank() },
                    trailing = { JTag(text = tagText, status = tagStatus) },
                    onClick = { onOpenTask(res.taskId) },
                    chevron = false,
                )
            }
            Row(
                Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
            ) {
                if (receipt.failed > 0) {
                    JButton(
                        text = stringResource(R.string.task_workspace_decisions_recheck),
                        onClick = onRecheck,
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Small,
                    )
                }
                JButton(
                    text = stringResource(R.string.task_workspace_dismiss),
                    onClick = onDismiss,
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Small,
                )
            }
        }
    }
}

private fun causeKindLabelRes(kind: TodoDecisionCauseKind): Int = when (kind) {
    TodoDecisionCauseKind.SharedBlocker -> R.string.task_workspace_cause_shared_blocker
    TodoDecisionCauseKind.SharedPr -> R.string.task_workspace_cause_shared_pr
    TodoDecisionCauseKind.SharedParent -> R.string.task_workspace_cause_shared_parent
    TodoDecisionCauseKind.SharedCause -> R.string.task_workspace_cause_shared_cause
    TodoDecisionCauseKind.Singleton -> R.string.task_workspace_cause_singleton
    is TodoDecisionCauseKind.Unknown -> R.string.task_workspace_cause_other
}
