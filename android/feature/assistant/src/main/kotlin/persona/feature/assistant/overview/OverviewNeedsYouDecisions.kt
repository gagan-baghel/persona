package persona.feature.assistant.overview

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyListScope
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.style.TextOverflow
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import kotlinx.coroutines.flow.MutableStateFlow
import persona.core.contracts.SessionKey
import persona.core.contracts.Todo
import persona.core.contracts.api.TodoAnswerDeliveryRecord
import persona.core.contracts.api.TodoAnswerDeliveryStatus
import persona.core.contracts.api.TodoSendReceiptSource
import persona.core.designsystem.BlockedRoundSection
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JStatusMark
import persona.core.designsystem.JTag
import persona.core.designsystem.JTextButton
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.Tone
import persona.core.domain.tasks.OverviewDecisionItem
import persona.core.domain.tasks.blockedDecisionChoice
import persona.core.domain.tasks.blockedDecisionRound
import persona.core.domain.tasks.blockedDecisionTerminal
import persona.feature.assistant.R
import persona.feature.assistant.NeedsYouGroupedRow
import persona.feature.assistant.NeedsYouLine

internal fun LazyListScope.overviewNeedsYouSection(
    decisions: List<OverviewDecisionItem>,
    lines: List<NeedsYouLine>,
    open: Boolean,
    onToggle: () -> Unit,
    actions: OverviewActions,
) {
    val total = decisions.size + lines.size
    if (total == 0) return
    item(key = "overview-header-needs-you") {
        JSectionHeader(
            title = stringResource(R.string.assistant_overview_section_needs_you),
            modifier = Modifier.testTag("overview-section-header-needs_you"),
            count = total,
            status = Status.NeedsYou,
            countTone = Status.NeedsYou,
            open = open,
            onClick = onToggle,
        ) {
            JTextButton(stringResource(R.string.assistant_overview_see_all), actions.onOpenTodos)
        }
    }
    if (!open) return
    decisions.forEach { decision ->
        item(key = "overview-decision-${decision.todo.id}") {
            OverviewDecisionCard(
                decision = decision,
                onOpenTodo = actions.onOpenTodo,
                onSubmitOption = actions.onAnswerDecision,
                onDeclineBlocked = actions.onDeclineBlockedDecision,
                onOpenTerminal = actions.onOpenTerminal,
                sendReceipts = actions.sendReceipts,
            )
        }
    }
    lines.forEachIndexed { index, line ->
        item(key = "overview-need-line-${line.key}") {
            NeedsYouGroupedRow(line, GroupPosition.of(index, lines.size), actions.onOpenNeedsYouLine)
        }
    }
}

/** Result of submitting a quick decision option from Overview. */
sealed interface OverviewDecisionAnswerResult {
    data object Taken : OverviewDecisionAnswerResult
    data object Pending : OverviewDecisionAnswerResult
    data object RecordedForSupervisor : OverviewDecisionAnswerResult
    data class RecordedRefused(
        val dialog: String? = null,
        val reason: String? = null,
        val terminal: SessionKey? = null,
    ) : OverviewDecisionAnswerResult
    data object AlreadyHandled : OverviewDecisionAnswerResult
}

/** Callback executing `POST /api/v1/todos/{id}/accept` for an Overview quick decision. */
typealias OverviewDecisionSubmitter = (
    todo: Todo,
    optionLabel: String,
    onDone: (OverviewDecisionAnswerResult) -> Unit,
    onError: (String) -> Unit,
) -> Unit

/** Callback executing `POST /api/v1/todos/{id}/asks/{ask}/answer {"outcome":"decline"}` for a blocked round. */
typealias OverviewBlockedDecliner = (
    todo: Todo,
    onDone: (OverviewDecisionAnswerResult) -> Unit,
    onError: (String) -> Unit,
) -> Unit

/**
 * Renders one cross-direction pending to-do decision in Overview's Needs You section
 * (aligned with `web/src/views/OverviewNeedsYouDecisions.tsx`).
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun OverviewDecisionCard(
    decision: OverviewDecisionItem,
    onOpenTodo: (String) -> Unit,
    onSubmitOption: OverviewDecisionSubmitter?,
    modifier: Modifier = Modifier,
    onDeclineBlocked: OverviewBlockedDecliner? = null,
    onOpenTerminal: ((SessionKey) -> Unit)? = null,
    sendReceipts: TodoSendReceiptSource? = null,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val feedback = LocalAppFeedback.current
    val failedTemplate = stringResource(R.string.assistant_overview_decision_failed)
    val deliveries by (sendReceipts?.todoAnswerDeliveries ?: remember { MutableStateFlow(emptyMap()) })
        .collectAsStateWithLifecycle()
    val round = decision.askedAt?.takeIf(String::isNotBlank) ?: decision.todo.blockedDecisionRound().orEmpty()
    val trackedDelivery = if (round.isNotEmpty()) {
        deliveries[TodoAnswerDeliveryRecord.roundKeyOf(decision.todo.id, round)]
    } else null
    var submittingOption by remember(decision.todo.id, round) { mutableStateOf<String?>(null) }
    var decliningBlocked by remember(decision.todo.id, round) { mutableStateOf(false) }
    var lastSubmittedOption by remember(decision.todo.id, round) { mutableStateOf<String?>(null) }
    var answeredLabel by remember(decision.todo.id, round) { mutableStateOf<String?>(null) }
    var refusedChoice by remember(decision.todo.id, round) { mutableStateOf<String?>(null) }
    var refusalDetails by remember(decision.todo.id, round) {
        mutableStateOf<OverviewDecisionAnswerResult.RecordedRefused?>(null)
    }
    var settledResult by remember(decision.todo.id, round) { mutableStateOf<OverviewDecisionAnswerResult?>(null) }

    LaunchedEffect(trackedDelivery?.status, trackedDelivery?.updatedAt) {
        val settled = trackedDelivery ?: return@LaunchedEffect
        when (settled.status) {
            TodoAnswerDeliveryStatus.Delivered -> {
                if (settledResult == OverviewDecisionAnswerResult.Pending || refusalDetails != null) {
                    refusedChoice = null
                    refusalDetails = null
                    answeredLabel = settled.chosen?.takeIf(String::isNotBlank)
                        ?: lastSubmittedOption
                        ?: decision.recommend
                    settledResult = OverviewDecisionAnswerResult.Taken
                }
            }
            TodoAnswerDeliveryStatus.RecordedForSupervisor -> {
                if (settledResult == OverviewDecisionAnswerResult.Pending || refusalDetails != null) {
                    refusedChoice = null
                    refusalDetails = null
                    settledResult = OverviewDecisionAnswerResult.RecordedForSupervisor
                }
            }
            TodoAnswerDeliveryStatus.RecordedRefused -> {
                if (settledResult == OverviewDecisionAnswerResult.Pending) {
                    settledResult = null
                }
                if (settledResult == null || settledResult is OverviewDecisionAnswerResult.RecordedRefused) {
                    val details = OverviewDecisionAnswerResult.RecordedRefused(
                        dialog = settled.dialog,
                        reason = settled.reason,
                        terminal = settled.terminal,
                    )
                    answeredLabel = null
                    refusedChoice = settled.chosen?.takeIf(String::isNotBlank)
                        ?: lastSubmittedOption
                        ?: refusedChoice
                        ?: decision.recommend
                        ?: ""
                    refusalDetails = details
                    settledResult = details
                }
            }
            TodoAnswerDeliveryStatus.Pending -> {
                refusedChoice = null
                refusalDetails = null
                if (settledResult is OverviewDecisionAnswerResult.RecordedRefused) {
                    settledResult = null
                }
            }
        }
    }

    val blockedChoice = decision.todo.blockedDecisionChoice()
        ?: refusedChoice
        ?: trackedDelivery?.takeIf { it.status == TodoAnswerDeliveryStatus.RecordedRefused }?.chosen
    val blockedDialog = refusalDetails?.dialog ?: trackedDelivery?.dialog
    val blockedReason = refusalDetails?.reason ?: trackedDelivery?.reason
    val terminalTarget = refusalDetails?.terminal
        ?: trackedDelivery?.terminal
        ?: decision.todo.blockedDecisionTerminal()
        ?: decision.todo.currentAgents.firstOrNull()?.key

    val trackedResult: OverviewDecisionAnswerResult? = when (trackedDelivery?.status) {
        TodoAnswerDeliveryStatus.Pending -> OverviewDecisionAnswerResult.Pending
        TodoAnswerDeliveryStatus.Delivered -> OverviewDecisionAnswerResult.Taken
        TodoAnswerDeliveryStatus.RecordedForSupervisor -> OverviewDecisionAnswerResult.RecordedForSupervisor
        TodoAnswerDeliveryStatus.RecordedRefused, null -> null
    }
    val effectiveResult: OverviewDecisionAnswerResult? =
        settledResult?.takeIf { it !is OverviewDecisionAnswerResult.RecordedRefused } ?: trackedResult
    val answered = answeredLabel != null || effectiveResult != null
    val status = if (answered) Status.Idle else Status.NeedsYou

    JCard(
        modifier = modifier.testTag("overview-decision-${decision.todo.id}"),
        status = if (answered) null else Status.NeedsYou,
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .clickable(role = Role.Button) { onOpenTodo(decision.todo.id) },
                verticalAlignment = Alignment.Top,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                JStatusMark(status = status, animated = !answered)
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    ) {
                        Text(
                            text = decision.todo.title,
                            modifier = Modifier.weight(1f, fill = false),
                            style = type.bodyStrong,
                            color = palette.ink,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                        )
                        decision.directionName?.let { direction ->
                            JTag(direction, Tone.Neutral)
                        }
                    }
                    if (decision.detail.isNotBlank()) {
                        Text(
                            text = decision.detail,
                            style = type.caption,
                            color = palette.ink2,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
                if (!answered) {
                    Spacer(Modifier.width(Tokens.Space.xs))
                    JTag(stringResource(R.string.assistant_overview_decision_badge), status = Status.NeedsYou)
                }
            }

            if (answered) {
                val chosenConfirmationLabel = answeredLabel
                    ?: trackedDelivery?.chosen?.takeIf(String::isNotBlank)
                    ?: lastSubmittedOption
                    ?: decision.recommend
                    ?: ""
                val (confirmation, color) = when (effectiveResult) {
                    OverviewDecisionAnswerResult.AlreadyHandled ->
                        stringResource(R.string.assistant_overview_decision_handled) to palette.ink2
                    OverviewDecisionAnswerResult.Pending ->
                        stringResource(persona.core.designsystem.R.string.designsystem_recorded_answer_pending) to palette.working.text
                    OverviewDecisionAnswerResult.RecordedForSupervisor ->
                        stringResource(persona.core.designsystem.R.string.designsystem_recorded_answer_supervisor) to palette.done.text
                    else -> stringResource(R.string.assistant_overview_decision_chosen, chosenConfirmationLabel) to palette.done.text
                }
                Text(confirmation, style = type.caption, color = color)
            } else if (blockedChoice != null || refusalDetails != null || trackedDelivery?.status == TodoAnswerDeliveryStatus.RecordedRefused) {
                val chosenText = blockedChoice.orEmpty()
                val resendOption = chosenText.takeIf(String::isNotBlank) ?: decision.recommend?.takeIf(String::isNotBlank)
                BlockedRoundSection(
                    chosen = chosenText,
                    dialog = blockedDialog,
                    reason = blockedReason,
                    sendingAgain = submittingOption != null,
                    declining = decliningBlocked,
                    onSendAgain = if (onSubmitOption != null && resendOption != null) {
                        {
                            if (submittingOption == null && !decliningBlocked) {
                                submittingOption = resendOption
                                lastSubmittedOption = resendOption
                                onSubmitOption(
                                    decision.todo,
                                    resendOption,
                                    { result ->
                                        submittingOption = null
                                        if (result is OverviewDecisionAnswerResult.RecordedRefused) {
                                            refusedChoice = resendOption
                                            refusalDetails = result
                                            settledResult = result
                                        } else {
                                            refusedChoice = null
                                            refusalDetails = null
                                            settledResult = result
                                            if (result == OverviewDecisionAnswerResult.Taken) answeredLabel = resendOption
                                        }
                                    },
                                    { message ->
                                        submittingOption = null
                                        feedback?.notice(
                                            String.format(failedTemplate, message),
                                            FeedbackStyle.Error,
                                        )
                                    },
                                )
                            }
                        }
                    } else null,
                    onOpenTerminal = if (terminalTarget != null && onOpenTerminal != null) {
                        { onOpenTerminal(terminalTarget) }
                    } else null,
                    onDontHandle = onDeclineBlocked?.let { decline ->
                        {
                            if (submittingOption == null && !decliningBlocked) {
                                decliningBlocked = true
                                decline(
                                    decision.todo,
                                    { result ->
                                        decliningBlocked = false
                                        settledResult = result
                                    },
                                    { message ->
                                        decliningBlocked = false
                                        feedback?.notice(
                                            String.format(failedTemplate, message),
                                            FeedbackStyle.Error,
                                        )
                                    },
                                )
                            }
                        }
                    },
                    testTagPrefix = "overview-decision-blocked-${decision.todo.id}",
                )
            } else if (decision.canQuickPick && onSubmitOption != null) {
                val recommendedTag = stringResource(R.string.assistant_overview_decision_recommended)
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    decision.options.forEach { option ->
                        val isRecommended = decision.recommend != null && option.label == decision.recommend
                        val buttonText = if (isRecommended) "${option.label} · $recommendedTag" else option.label
                        JButton(
                            text = buttonText,
                            onClick = {
                                if (submittingOption != null) return@JButton
                                submittingOption = option.label
                                lastSubmittedOption = option.label
                                onSubmitOption(
                                    decision.todo,
                                    option.label,
                                    { result ->
                                        submittingOption = null
                                        if (result is OverviewDecisionAnswerResult.RecordedRefused) {
                                            refusedChoice = option.label
                                            refusalDetails = result
                                            settledResult = result
                                        } else {
                                            refusedChoice = null
                                            refusalDetails = null
                                            settledResult = result
                                            if (result == OverviewDecisionAnswerResult.Taken) {
                                                answeredLabel = option.label
                                            }
                                        }
                                    },
                                    { message ->
                                        submittingOption = null
                                        feedback?.notice(
                                            String.format(failedTemplate, message),
                                            FeedbackStyle.Error,
                                        )
                                    },
                                )
                            },
                            modifier = Modifier.testTag("overview-decision-opt-${decision.todo.id}-${option.label}"),
                            kind = if (isRecommended) JButtonKind.Primary else JButtonKind.Secondary,
                            size = JButtonSize.Small,
                            loading = submittingOption == option.label,
                            enabled = submittingOption == null,
                        )
                    }
                    JButton(
                        text = stringResource(R.string.assistant_overview_decision_open),
                        onClick = { onOpenTodo(decision.todo.id) },
                        kind = JButtonKind.Quiet,
                        size = JButtonSize.Small,
                        enabled = submittingOption == null,
                    )
                }
            } else {
                JButton(
                    text = stringResource(R.string.assistant_overview_decision_review),
                    onClick = { onOpenTodo(decision.todo.id) },
                    modifier = Modifier.testTag("overview-decision-review-${decision.todo.id}"),
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Small,
                )
            }
        }
    }
}
