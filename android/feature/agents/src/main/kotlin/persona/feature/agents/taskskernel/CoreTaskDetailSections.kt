package persona.feature.agents.taskskernel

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
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.style.TextOverflow
import persona.core.contracts.TodoDecision
import persona.core.contracts.api.TodoContextHandoff
import persona.core.contracts.generated.TaskExternalRun
import persona.core.contracts.generated.TaskExternalRunStatus
import persona.core.contracts.generated.TodoRecap
import persona.core.contracts.generated.TodoResult
import persona.core.contracts.generated.TodoRound
import persona.core.contracts.generated.TodoTimelineEntry
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIcon
import persona.core.designsystem.JRow
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JTag
import persona.core.designsystem.JTextButton
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.ReadingContent
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.Tone
import persona.core.designsystem.foldToggle
import persona.core.designsystem.icons.PersonaIcons
import persona.feature.agents.R

/** Recap summary card ("Since you looked") for updates since the owner last inspected the task. */
@OptIn(ExperimentalLayoutApi::class)
internal fun LazyListScope.coreTaskRecapSection(
    recap: TodoRecap?,
    hasRounds: Boolean,
    onJumpToRounds: () -> Unit,
) {
    if (!CoreTaskDetailFormat.hasRecapContent(recap)) return
    val current = recap ?: return
    val counts = CoreTaskDetailFormat.sortedRecapCounts(current)

    item(key = "core-detail-recap-header") {
        JSectionHeader(
            title = stringResource(R.string.agents_tasks_kernel_recap_title),
            modifier = Modifier.testTag("core-detail-recap-header"),
        )
    }
    item(key = "core-detail-recap-card") {
        val palette = PersonaTheme.palette
        val sinceText = TasksKernelFormat.formatTimestamp(current.since)
        JCard(modifier = Modifier.fillMaxWidth().testTag("core-detail-recap-card")) {
            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                if (sinceText.isNotEmpty()) {
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    ) {
                        JIcon(PersonaIcons.recent, null, size = Tokens.Size.iconXS, tint = palette.ink2)
                        Text(
                            text = stringResource(R.string.agents_tasks_kernel_recap_since, sinceText),
                            style = PersonaTheme.type.caption,
                            color = palette.ink2,
                        )
                    }
                }
                if (counts.isNotEmpty()) {
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    ) {
                        counts.forEach { (entryType, count) ->
                            val typeLabel = stringResource(CoreTaskDetailFormat.entryTypeLabelRes(entryType))
                            JTag(
                                text = stringResource(R.string.agents_tasks_kernel_recap_count_format, count, typeLabel),
                                status = Status.Unread,
                            )
                        }
                    }
                }
                if (hasRounds) {
                    JTextButton(
                        text = stringResource(R.string.agents_tasks_kernel_recap_jump_rounds),
                        onClick = onJumpToRounds,
                        modifier = Modifier.testTag("core-detail-recap-jump-rounds"),
                    )
                }
            }
        }
    }
}

/** Deliverables produced by the task (`results`), with kind/state badges and safe clickable links. */
@OptIn(ExperimentalLayoutApi::class)
internal fun LazyListScope.coreTaskResultsSection(
    results: List<TodoResult>,
    onOpenLink: (String) -> Unit,
) {
    if (results.isEmpty()) return
    item(key = "core-detail-results-header") {
        JSectionHeader(
            title = stringResource(R.string.agents_tasks_kernel_results_title),
            count = results.size,
            modifier = Modifier.testTag("core-detail-results-header"),
        )
    }
    results.forEachIndexed { index, result ->
        val key = result.id.takeIf(String::isNotBlank) ?: index.toString()
        item(key = "core-detail-result-$key") {
            JGroupItem(GroupPosition.of(index, results.size)) {
                CoreTaskResultRow(result = result, index = index, onOpenLink = onOpenLink)
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun CoreTaskResultRow(
    result: TodoResult,
    index: Int,
    onOpenLink: (String) -> Unit,
) {
    val palette = PersonaTheme.palette
    val safeUrl = CoreTaskDetailFormat.safeExternalUrl(result.url)
    val kindLabel = stringResource(CoreTaskDetailFormat.resultKindLabelRes(result.kind))
    val primaryText = CoreTaskDetailFormat.resultPrimaryText(result) ?: kindLabel
    val stateLabelRes = CoreTaskDetailFormat.changeStateLabelRes(result.state)
    val timestamp = TasksKernelFormat.formatTimestamp(result.at)
    val runLabel = result.run?.title?.trim()?.takeIf(String::isNotEmpty)

    JRow(
        onClick = safeUrl?.let { url -> { onOpenLink(url) } },
        chevron = safeUrl != null,
        modifier = Modifier.testTag("core-detail-result-row-$index"),
    ) {
        JIcon(
            icon = CoreTaskDetailFormat.resultIcon(result.kind),
            contentDescription = null,
            tint = if (safeUrl != null) palette.link else palette.ink2,
        )
        Spacer(Modifier.width(Tokens.Space.m))
        Column(
            modifier = Modifier.weight(1f),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            Text(
                text = primaryText,
                style = PersonaTheme.type.body,
                color = if (safeUrl != null) palette.link else palette.ink,
                maxLines = 3,
                overflow = TextOverflow.Ellipsis,
            )
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                if (primaryText != kindLabel) {
                    JTag(text = kindLabel)
                }
                if (stateLabelRes != null) {
                    JTag(
                        text = stringResource(stateLabelRes),
                        tone = CoreTaskDetailFormat.changeStateTone(result.state),
                    )
                }
                if (runLabel != null) {
                    JTag(text = runLabel)
                }
            }
            if (timestamp.isNotEmpty()) {
                Text(
                    text = timestamp,
                    style = PersonaTheme.type.micro,
                    color = palette.ink3,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
    }
}

/** Task brief section (`brief`): goal, expected duration, context, constraints, handover, and fallback scope. */
@OptIn(ExperimentalLayoutApi::class)
internal fun LazyListScope.coreTaskBriefSection(
    brief: CoreTaskDetailFormat.BriefView?,
) {
    if (brief == null) return
    item(key = "core-detail-brief-header") {
        JSectionHeader(
            title = stringResource(R.string.agents_tasks_kernel_brief_title),
            modifier = Modifier.testTag("core-detail-brief-header"),
        )
    }
    item(key = "core-detail-brief-card") {
        val palette = PersonaTheme.palette
        JCard(modifier = Modifier.fillMaxWidth().testTag("core-detail-brief-card")) {
            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
                if (brief.expectMinutes != null || brief.reconstructed) {
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    ) {
                        brief.expectMinutes?.let { minutes ->
                            JTag(text = stringResource(R.string.agents_tasks_kernel_brief_expect, minutes))
                        }
                        if (brief.reconstructed) {
                            JTag(text = stringResource(R.string.agents_tasks_kernel_brief_reconstructed))
                        }
                    }
                }
                brief.goal?.let { goal ->
                    BriefTextBlock(
                        label = stringResource(R.string.agents_tasks_kernel_brief_goal),
                        body = goal,
                        testTag = "core-detail-brief-goal",
                    )
                }
                brief.reason?.let { reason ->
                    BriefTextBlock(
                        label = stringResource(R.string.agents_tasks_kernel_brief_reason),
                        body = reason,
                        testTag = "core-detail-brief-reason",
                    )
                }
                brief.requestText?.let { request ->
                    Column(
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
                        modifier = Modifier.testTag("core-detail-brief-context"),
                    ) {
                        Text(
                            text = stringResource(R.string.agents_tasks_kernel_brief_context),
                            style = PersonaTheme.type.caption,
                            color = palette.ink3,
                        )
                        ReadingContent {
                            Text(
                                text = request,
                                style = PersonaTheme.type.body,
                                color = palette.ink,
                            )
                        }
                        val atText = TasksKernelFormat.formatTimestamp(brief.requestAt)
                        if (atText.isNotEmpty()) {
                            Text(
                                text = atText,
                                style = PersonaTheme.type.micro,
                                color = palette.ink3,
                            )
                        }
                    }
                }
                if (brief.constraints.isNotEmpty()) {
                    BriefListBlock(
                        label = stringResource(R.string.agents_tasks_kernel_brief_constraints),
                        items = brief.constraints,
                        icon = PersonaIcons.muted,
                        testTag = "core-detail-brief-constraints",
                    )
                }
                if (brief.fallbackCriteria.isNotEmpty()) {
                    BriefListBlock(
                        label = stringResource(R.string.agents_tasks_kernel_brief_scope_criteria),
                        items = brief.fallbackCriteria,
                        icon = PersonaIcons.taskPlan,
                        testTag = "core-detail-brief-criteria",
                    )
                }
                brief.handover?.let { handover ->
                    BriefTextBlock(
                        label = stringResource(R.string.agents_tasks_kernel_brief_handover),
                        body = handover,
                        testTag = "core-detail-brief-handover",
                    )
                }
            }
        }
    }
}

@Composable
private fun BriefTextBlock(label: String, body: String, testTag: String) {
    val palette = PersonaTheme.palette
    Column(
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
        modifier = Modifier.testTag(testTag),
    ) {
        Text(text = label, style = PersonaTheme.type.caption, color = palette.ink3)
        ReadingContent {
            Text(text = body, style = PersonaTheme.type.body, color = palette.ink)
        }
    }
}

@Composable
private fun BriefListBlock(
    label: String,
    items: List<String>,
    icon: persona.core.designsystem.icons.PhIcon,
    testTag: String,
) {
    val palette = PersonaTheme.palette
    Column(
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        modifier = Modifier.testTag(testTag),
    ) {
        Text(text = label, style = PersonaTheme.type.caption, color = palette.ink3)
        items.forEach { line ->
            Row(
                verticalAlignment = Alignment.Top,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                JIcon(
                    icon = icon,
                    contentDescription = null,
                    size = Tokens.Size.iconXS,
                    tint = palette.ink3,
                    modifier = Modifier.padding(top = Tokens.Space.xxs),
                )
                Text(
                    text = line,
                    style = PersonaTheme.type.callout,
                    color = palette.ink2,
                    modifier = Modifier.weight(1f),
                )
            }
        }
    }
}

/** External run status and clickable link (`externalRun`). */
@OptIn(ExperimentalLayoutApi::class)
internal fun LazyListScope.coreTaskExternalRunSection(
    externalRun: TaskExternalRun?,
    onOpenLink: (String) -> Unit,
) {
    if (externalRun == null) return
    item(key = "core-detail-external-run-header") {
        JSectionHeader(
            title = stringResource(R.string.agents_tasks_kernel_external_run_title),
            modifier = Modifier.testTag("core-detail-external-run-header"),
        )
    }
    item(key = "core-detail-external-run-card") {
        val palette = PersonaTheme.palette
        val statusLabel = stringResource(CoreTaskDetailFormat.externalRunStatusLabelRes(externalRun.status))
        val status = CoreTaskDetailFormat.externalRunStatusTone(externalRun.status)
        val safeUrl = CoreTaskDetailFormat.safeExternalUrl(externalRun.url?.raw)
        val updated = TasksKernelFormat.formatTimestamp(externalRun.updatedAt)
        val summary = externalRun.summary?.raw?.trim()?.takeIf(String::isNotEmpty)

        JCard(modifier = Modifier.fillMaxWidth().testTag("core-detail-external-run-card")) {
            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    itemVerticalAlignment = Alignment.CenterVertically,
                ) {
                    if (externalRun.status == TaskExternalRunStatus.Done) {
                        JTag(text = statusLabel, tone = Tone.Positive)
                    } else {
                        JTag(text = statusLabel, status = status)
                    }
                    Text(
                        text = "${externalRun.source.raw} / ${externalRun.runId.raw}",
                        style = PersonaTheme.type.bodyStrong,
                        color = palette.ink,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                if (summary != null) {
                    Text(
                        text = summary,
                        style = PersonaTheme.type.callout,
                        color = palette.ink2,
                    )
                }
                if (updated.isNotEmpty()) {
                    Text(
                        text = stringResource(R.string.agents_tasks_kernel_external_run_updated, updated),
                        style = PersonaTheme.type.caption,
                        color = palette.ink3,
                    )
                }
                if (safeUrl != null) {
                    JButton(
                        text = stringResource(R.string.agents_tasks_kernel_open_link),
                        onClick = { onOpenLink(safeUrl) },
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Small,
                        icon = PersonaIcons.openExternal,
                        modifier = Modifier.testTag("core-detail-external-run-open"),
                    )
                }
            }
        }
    }
}

/** Recorded decisions section (`decisions`), with optional write controls and toggle for superseded history. */
internal fun LazyListScope.coreTaskDecisionsSection(
    decisions: List<TodoDecision>,
    showRevised: Boolean,
    onToggleShowRevised: () -> Unit,
    canWrite: Boolean = false,
    busy: Boolean = false,
    onAddDecision: (() -> Unit)? = null,
    onReviseDecision: ((TodoDecision) -> Unit)? = null,
    onUnlinkDecisionRevision: ((TodoDecision) -> Unit)? = null,
) {
    if (decisions.isEmpty()) return
    val current = decisions.filter { it.isCurrent }
    val revisedCount = decisions.size - current.size
    val visible = if (showRevised || current.isEmpty()) decisions else current
    val byId = decisions.associateBy { it.id }

    item(key = "core-detail-decisions-header") {
        JSectionHeader(
            title = stringResource(R.string.agents_tasks_kernel_decisions_title),
            count = current.size.takeIf { it > 0 } ?: decisions.size,
            action = if (canWrite && onAddDecision != null) ({
                JTextButton(
                    text = stringResource(R.string.agents_tasks_kernel_decision_add),
                    onClick = onAddDecision,
                    enabled = !busy,
                    icon = PersonaIcons.add,
                    modifier = Modifier.testTag("core-detail-decision-add"),
                )
            }) else null,
            modifier = Modifier.testTag("core-detail-decisions-header"),
        )
    }
    visible.forEachIndexed { index, decision ->
        val key = decision.id.takeIf(String::isNotBlank) ?: index.toString()
        item(key = "core-detail-decision-$key") {
            JGroupItem(GroupPosition.of(index, visible.size)) {
                CoreTaskDecisionRow(
                    decision = decision,
                    supersededTarget = decision.supersedesId.takeIf(String::isNotEmpty)?.let(byId::get),
                    index = index,
                    canWrite = canWrite,
                    busy = busy,
                    onRevise = onReviseDecision?.let { fn -> { fn(decision) } },
                    onUnlinkRevision = onUnlinkDecisionRevision?.let { fn -> { fn(decision) } },
                )
            }
        }
    }
    if (revisedCount > 0 && current.isNotEmpty()) {
        item(key = "core-detail-decisions-history-toggle") {
            Spacer(Modifier.height(Tokens.Space.xs))
            JTextButton(
                text = if (showRevised) {
                    stringResource(R.string.agents_tasks_kernel_decision_hide_revised)
                } else {
                    stringResource(R.string.agents_tasks_kernel_decision_show_revised, revisedCount)
                },
                onClick = onToggleShowRevised,
                modifier = Modifier.testTag("core-detail-decisions-history-toggle"),
            )
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun CoreTaskDecisionRow(
    decision: TodoDecision,
    supersededTarget: TodoDecision?,
    index: Int,
    canWrite: Boolean,
    busy: Boolean,
    onRevise: (() -> Unit)?,
    onUnlinkRevision: (() -> Unit)?,
) {
    val palette = PersonaTheme.palette
    val off = !decision.isCurrent
    val decoration = if (off) TextDecoration.LineThrough else null
    val timestamp = TasksKernelFormat.formatTimestamp(decision.createdAt)
    val sourceLabel = stringResource(CoreTaskDetailFormat.decisionSourceLabelRes(decision.source))
    val metaParts = listOfNotNull(
        timestamp.takeIf(String::isNotEmpty),
        sourceLabel,
        if (off) stringResource(R.string.agents_tasks_kernel_decision_revised_tag) else null,
        if (!off && supersededTarget != null && supersededTarget.choice.isNotBlank()) {
            stringResource(R.string.agents_tasks_kernel_decision_revises, supersededTarget.choice)
        } else {
            null
        },
    )

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .padding(Tokens.Space.l)
            .testTag("core-detail-decision-row-$index"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        if (decision.question.isNotBlank()) {
            Text(
                text = decision.question,
                style = PersonaTheme.type.bodyStrong.copy(textDecoration = decoration),
                color = if (off) palette.ink3 else palette.ink,
            )
        }
        if (decision.choice.isNotBlank()) {
            Text(
                text = stringResource(R.string.agents_tasks_kernel_decision_chose, decision.choice),
                style = PersonaTheme.type.body.copy(textDecoration = decoration),
                color = if (off) palette.ink3 else palette.ink,
            )
        }
        if (decision.reason.isNotBlank()) {
            Text(
                text = stringResource(R.string.agents_tasks_kernel_decision_reason, decision.reason),
                style = PersonaTheme.type.callout.copy(textDecoration = decoration),
                color = if (off) palette.ink3 else palette.ink2,
            )
        }
        if (metaParts.isNotEmpty()) {
            Text(
                text = metaParts.joinToString(" · "),
                style = PersonaTheme.type.caption,
                color = palette.ink3,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
            )
        }
        if (canWrite && !off && (onRevise != null || (decision.supersedesId.isNotEmpty() && onUnlinkRevision != null))) {
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                if (onRevise != null) {
                    JTextButton(
                        text = stringResource(R.string.agents_tasks_kernel_decision_revise_action),
                        onClick = onRevise,
                        enabled = !busy,
                        icon = PersonaIcons.edit,
                        modifier = Modifier.testTag("core-detail-decision-revise-${decision.id}"),
                    )
                }
                if (decision.supersedesId.isNotEmpty() && onUnlinkRevision != null) {
                    JTextButton(
                        text = stringResource(R.string.agents_tasks_kernel_decision_unlink_revision),
                        onClick = onUnlinkRevision,
                        enabled = !busy,
                        icon = PersonaIcons.undo,
                        modifier = Modifier.testTag("core-detail-decision-unlink-${decision.id}"),
                    )
                }
            }
        }
    }
}

/** Context handoff records (`handoffs`) with route, budget, delivery receipt, and error details. */
@OptIn(ExperimentalLayoutApi::class)
internal fun LazyListScope.coreTaskHandoffsSection(
    handoffs: List<TodoContextHandoff>,
    canWrite: Boolean = false,
    terminal: Boolean = false,
    busy: Boolean = false,
    onHandOver: (() -> Unit)? = null,
) {
    if (handoffs.isEmpty()) return
    item(key = "core-detail-handoffs-header") {
        JSectionHeader(
            title = stringResource(R.string.agents_tasks_kernel_context_handoffs_title),
            count = handoffs.size,
            action = if (canWrite && !terminal && onHandOver != null) ({
                JTextButton(
                    text = stringResource(R.string.agents_tasks_kernel_hand_over_action),
                    onClick = onHandOver,
                    enabled = !busy,
                    icon = PersonaIcons.handToAI,
                    modifier = Modifier.testTag("core-detail-handoff-action"),
                )
            }) else null,
            modifier = Modifier.testTag("core-detail-handoffs-header"),
        )
    }
    handoffs.forEachIndexed { index, handoff ->
        val key = handoff.id.takeIf(String::isNotBlank) ?: index.toString()
        item(key = "core-detail-handoff-$key") {
            JGroupItem(GroupPosition.of(index, handoffs.size)) {
                CoreTaskHandoffRow(handoff = handoff, index = index)
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun CoreTaskHandoffRow(
    handoff: TodoContextHandoff,
    index: Int,
) {
    val palette = PersonaTheme.palette
    val route = CoreTaskDetailFormat.handoffRouteLabel(handoff)
    val deliveryStatus = handoff.deliveryStatus
    val deliveredAt = TasksKernelFormat.formatTimestamp(handoff.deliveredAt)
    val budget = handoff.budget?.takeIf { it.limitTokens > 0 }
    val targetMachine = handoff.targetMachine?.trim()?.takeIf(String::isNotEmpty)
    val deliveryError = handoff.deliveryError?.trim()?.takeIf(String::isNotEmpty)

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .padding(Tokens.Space.l)
            .testTag("core-detail-handoff-row-$index"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        if (deliveryStatus != null || route != null) {
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                itemVerticalAlignment = Alignment.CenterVertically,
            ) {
                if (deliveryStatus != null) {
                    val label = stringResource(CoreTaskDetailFormat.handoffStatusLabelRes(deliveryStatus))
                    when (deliveryStatus) {
                        persona.core.contracts.api.HandoffDeliveryStatus.Accepted -> JTag(text = label, tone = Tone.Positive)
                        persona.core.contracts.api.HandoffDeliveryStatus.Pending -> JTag(text = label, status = Status.Waiting)
                        persona.core.contracts.api.HandoffDeliveryStatus.Rejected -> JTag(text = label, status = Status.Error)
                        persona.core.contracts.api.HandoffDeliveryStatus.Unknown -> JTag(text = label)
                    }
                }
                if (route != null) {
                    Text(
                        text = route,
                        style = PersonaTheme.type.bodyStrong,
                        color = palette.ink,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
        }
        if (handoff.summary.isNotBlank()) {
            ReadingContent {
                Text(
                    text = handoff.summary,
                    style = PersonaTheme.type.body,
                    color = palette.ink,
                )
            }
        }
        val metaLines = buildList {
            if (budget != null) {
                add(
                    if (budget.omittedItems > 0) {
                        stringResource(
                            R.string.agents_tasks_kernel_handoff_budget_omitted,
                            budget.keptTokens,
                            budget.limitTokens,
                            budget.omittedItems,
                        )
                    } else {
                        stringResource(
                            R.string.agents_tasks_kernel_handoff_budget,
                            budget.keptTokens,
                            budget.limitTokens,
                        )
                    },
                )
            }
            if (targetMachine != null) {
                add(stringResource(R.string.agents_tasks_kernel_handoff_target_machine, targetMachine))
            }
            if (handoff.sourceRanges.isNotEmpty()) {
                add(
                    pluralStringResource(
                        R.plurals.agents_tasks_kernel_handoff_ranges,
                        handoff.sourceRanges.size,
                        handoff.sourceRanges.size,
                    ),
                )
            }
            if (deliveredAt.isNotEmpty()) {
                add(stringResource(R.string.agents_tasks_kernel_handoff_delivered_at, deliveredAt))
            }
        }
        if (metaLines.isNotEmpty()) {
            Text(
                text = metaLines.joinToString(" · "),
                style = PersonaTheme.type.caption,
                color = palette.ink3,
            )
        }
        if (deliveryError != null) {
            Text(
                text = deliveryError,
                style = PersonaTheme.type.caption,
                color = palette.danger.text,
            )
        }
    }
}

/**
 * Collapsible supervision review rounds timeline (`rounds`).
 * Collapsed by default to keep detail screens compact on 360dp phones.
 */
@OptIn(ExperimentalLayoutApi::class)
internal fun LazyListScope.coreTaskRoundsSection(
    rounds: List<TodoRound>,
    expanded: Boolean,
    onToggle: () -> Unit,
) {
    if (rounds.isEmpty()) return
    item(key = "core-detail-rounds-header") {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .foldToggle(open = expanded, onToggle = onToggle)
                .padding(vertical = Tokens.Space.xs)
                .testTag("core-detail-rounds-toggle"),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            JSectionHeader(
                title = stringResource(R.string.agents_tasks_kernel_rounds_title),
                count = rounds.size,
                modifier = Modifier.weight(1f),
            )
            JIcon(
                icon = if (expanded) PersonaIcons.expand else PersonaIcons.disclosure,
                contentDescription = null,
                size = Tokens.Size.iconXS,
                tint = PersonaTheme.palette.ink3,
            )
        }
    }
    if (!expanded) return
    rounds.forEachIndexed { index, round ->
        val key = round.id.takeIf(String::isNotBlank) ?: index.toString()
        item(key = "core-detail-round-$key") {
            JGroupItem(GroupPosition.of(index, rounds.size)) {
                CoreTaskRoundRow(round = round, index = index)
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun CoreTaskRoundRow(
    round: TodoRound,
    index: Int,
) {
    val palette = PersonaTheme.palette
    val kindLabelRes = CoreTaskDetailFormat.roundKindLabelRes(round.kind)
    val timestamp = TasksKernelFormat.formatTimestamp(round.at)
    val itemCount = CoreTaskDetailFormat.roundItemCount(round)

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .padding(Tokens.Space.l)
            .testTag("core-detail-round-row-$index"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        FlowRow(
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            itemVerticalAlignment = Alignment.CenterVertically,
        ) {
            Text(
                text = stringResource(R.string.agents_tasks_kernel_round_number, index + 1),
                style = PersonaTheme.type.bodyStrong,
                color = palette.ink,
            )
            if (kindLabelRes != null) {
                JTag(text = stringResource(kindLabelRes))
            }
            if (itemCount > 0) {
                Text(
                    text = pluralStringResource(R.plurals.agents_tasks_kernel_round_entries_count, itemCount, itemCount),
                    style = PersonaTheme.type.caption,
                    color = palette.ink3,
                )
            }
        }
        if (timestamp.isNotEmpty()) {
            Text(
                text = timestamp,
                style = PersonaTheme.type.micro,
                color = palette.ink3,
            )
        }
        round.header?.let { header ->
            CoreTaskRoundEntryBlock(entry = header)
        }
        round.entries.forEach { entry ->
            CoreTaskRoundEntryBlock(entry = entry)
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun CoreTaskRoundEntryBlock(entry: TodoTimelineEntry) {
    val palette = PersonaTheme.palette
    val superseded = !entry.supersededBy.isNullOrBlank()
    val decoration = if (superseded) TextDecoration.LineThrough else null
    val typeLabel = stringResource(CoreTaskDetailFormat.entryTypeLabelRes(entry.type))
    val actorLabel = CoreTaskDetailFormat.actorKindLabelRes(entry.actor.kind)?.let { stringResource(it) }
    val body = CoreTaskDetailFormat.entryBodyText(entry)
    val entryTime = TasksKernelFormat.formatTimestamp(entry.at)

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .padding(start = Tokens.Space.s),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
    ) {
        FlowRow(
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            itemVerticalAlignment = Alignment.CenterVertically,
        ) {
            JTag(text = typeLabel)
            if (actorLabel != null) {
                Text(
                    text = actorLabel,
                    style = PersonaTheme.type.caption,
                    color = palette.ink2,
                )
            }
            if (entry.live == true) {
                JTag(text = stringResource(R.string.agents_tasks_kernel_round_live), status = Status.Working)
            }
            entry.turns?.takeIf { it > 0 }?.let { turns ->
                Text(
                    text = pluralStringResource(R.plurals.agents_tasks_kernel_round_turns, turns, turns),
                    style = PersonaTheme.type.micro,
                    color = palette.ink3,
                )
            }
        }
        if (body != null) {
            Text(
                text = body,
                style = PersonaTheme.type.callout.copy(textDecoration = decoration),
                color = if (superseded) palette.ink3 else palette.ink,
            )
        }
        if (entryTime.isNotEmpty()) {
            Text(
                text = entryTime,
                style = PersonaTheme.type.micro,
                color = palette.ink3,
            )
        }
    }
}
