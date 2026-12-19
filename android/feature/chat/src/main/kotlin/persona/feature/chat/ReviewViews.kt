package persona.feature.chat

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.intOrNull
import persona.core.contracts.AcceptanceRecheck
import persona.core.contracts.FeedItem
import persona.core.contracts.Todo
import persona.core.contracts.parseTime
import persona.core.designsystem.JDivider
import persona.core.designsystem.JIcon
import persona.core.designsystem.JTag
import persona.core.designsystem.JTextButton
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.ReadingContent
import persona.core.designsystem.Tokens
import persona.core.designsystem.Tone
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.icons.PhIcons
import persona.core.domain.tasks.AutoReviewProjection
import persona.core.domain.tasks.AutoReviewStatusKind
import persona.core.domain.tasks.CheckMark
import persona.core.domain.tasks.ReviewStage
import persona.core.domain.tasks.autoReviewProjection
import persona.core.domain.tasks.checkCount
import persona.core.domain.tasks.checklist
import persona.core.domain.tasks.latestReview
import persona.core.domain.tasks.reviewStage
import persona.core.domain.tasks.reviewVerdictStage

// How a supervised task's review stands (#3124, docs/assistant/unified-entry.md "Supervision"): a tag with the criteria met on its card
// and the todo page's header, the checklist on the todo page, a line in the conversation for each review.

@Composable
internal fun ReviewStage.label(round: Int): String = when (this) {
    ReviewStage.Ongoing -> stringResource(R.string.chat_review_ongoing)
    ReviewStage.Pending -> stringResource(R.string.chat_review_pending)
    ReviewStage.UserCheck -> stringResource(R.string.chat_review_user_check)
    ReviewStage.Rework -> stringResource(R.string.chat_review_rework, maxOf(round, 1))
    ReviewStage.NeedsUser -> stringResource(R.string.chat_review_needs_user)
    ReviewStage.Accepted -> stringResource(R.string.chat_review_accepted)
    ReviewStage.Cancelled -> stringResource(R.string.chat_review_cancelled)
}

internal val ReviewStage.tone: Tone get() = when (this) {
    ReviewStage.Pending, ReviewStage.UserCheck, ReviewStage.Rework -> Tone.Caution
    ReviewStage.NeedsUser -> Tone.Caution
    ReviewStage.Accepted -> Tone.Positive
    ReviewStage.Ongoing, ReviewStage.Cancelled -> Tone.Neutral
}

/** The review's tag with the criteria met ("Awaiting review · 0/2"); nothing for a task that is not supervised. */
@Composable
fun ReviewTag(todo: Todo, modifier: Modifier = Modifier) {
    val stage = todo.reviewStage ?: return
    val sup = todo.supervision ?: return
    val count = sup.checkCount()?.let { (met, all) -> " · $met/$all" }.orEmpty()
    val label = if (stage == ReviewStage.UserCheck && sup.acceptanceRecheck != null) {
        stringResource(R.string.chat_review_recheck_waiting)
    } else {
        stage.label(sup.round)
    }
    JTag(label + count, stage.tone, modifier.testTag("review-tag"))
}

@Composable
internal fun acceptanceRecheckHeadline(recheck: AcceptanceRecheck): String {
    val reason = when (recheck.reason) {
        "repository" -> stringResource(R.string.chat_review_recheck_reason_repository)
        "links" -> stringResource(R.string.chat_review_recheck_reason_links)
        "completion" -> stringResource(R.string.chat_review_recheck_reason_completion)
        else -> stringResource(R.string.chat_review_recheck_reason_delivery)
    }
    return stringResource(R.string.chat_review_recheck_returned, reason)
}

/** Inline supervisor recheck status shown on To Verify cards and Task Detail checklists. */
@Composable
internal fun AcceptanceRecheckStatus(
    recheck: AcceptanceRecheck?,
    todoId: String,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    Row(
        modifier
            .fillMaxWidth()
            .clip(PersonaTheme.shapes.controlShape)
            .background(palette.sunken)
            .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.s)
            .testTag("acceptance-recheck-$todoId"),
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        verticalAlignment = Alignment.Top,
    ) {
        JIcon(
            PersonaIcons.time,
            decorative = true,
            size = Tokens.Size.iconXS,
            tint = palette.needsYou.dot,
            modifier = Modifier.padding(top = Tokens.Space.xxs),
        )
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
            Text(
                if (recheck != null) acceptanceRecheckHeadline(recheck) else stringResource(R.string.chat_review_recheck_loading),
                style = PersonaTheme.type.caption,
                color = palette.ink,
            )
            if (recheck != null) {
                Text(
                    stringResource(if (recheck.queued) R.string.chat_review_recheck_queued else R.string.chat_review_recheck_retrying),
                    style = PersonaTheme.type.micro,
                    color = palette.ink2,
                )
            }
        }
    }
}

/** The task's criteria, each as its latest review found it, its auto-review, and any active decision second opinion. */
@Composable
fun ReviewChecklist(todo: Todo, modifier: Modifier = Modifier) {
    val sup = todo.supervision
    val activeAsk = todo.ask?.takeIf { it.outcome == "decide" && !todo.isDone && todo.cancelledAt == null }
    if (sup == null && activeAsk == null) return
    if (sup == null) {
        DecisionSecondOpinionSection(
            todoId = todo.id,
            title = todo.title,
            ask = activeAsk,
            manager = todo.manager,
            modifier = modifier,
        )
        return
    }
    val list = sup.checklist()
    Column(modifier.fillMaxWidth().clip(PersonaTheme.shapes.controlShape).background(PersonaTheme.palette.sunken)
        .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.s).testTag("review-checklist"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            Text(stringResource(R.string.chat_review_title), style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2, maxLines = 1)
            ReviewTag(todo, Modifier.weight(1f, fill = false))
            AutoReviewRunningBadge(todo)
            if (sup.expectMinutes > 0) Text(stringResource(R.string.chat_review_expect, sup.expectMinutes), style = PersonaTheme.type.micro,
                color = PersonaTheme.palette.ink3, maxLines = 1)
        }
        sup.acceptanceRecheck?.let { recheck ->
            AcceptanceRecheckStatus(recheck = recheck, todoId = todo.id)
        }
        if (list.isEmpty()) Text(stringResource(R.string.chat_review_none), style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink3)
        SelectionContainer {
            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                for (c in list) {
                    val (icon, tint, said) = when (c.mark) {
                        CheckMark.Met -> Triple(PhIcons.Check, PersonaTheme.palette.done.text, stringResource(R.string.chat_review_met))
                        CheckMark.Missing -> Triple(PhIcons.X, PersonaTheme.palette.danger.text, stringResource(R.string.chat_review_missing))
                        CheckMark.Open -> Triple(PhIcons.Clock, PersonaTheme.palette.ink3, stringResource(R.string.chat_review_open))
                        // added after a standing acceptance (#3156): a dash, nothing waits on it
                        CheckMark.Unchecked -> Triple(PhIcons.Minus, PersonaTheme.palette.ink3, stringResource(R.string.chat_review_unchecked))
                    }
                    val described = stringResource(R.string.chat_review_criterion, said, c.criterion)
                    Row(Modifier.semantics(mergeDescendants = true) { contentDescription = described },
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                        JIcon(icon, decorative = true, size = Tokens.Space.m, tint = tint, modifier = Modifier.padding(top = Tokens.Space.xxs))
                        Column {
                            Text(c.criterion, style = PersonaTheme.type.callout, color = PersonaTheme.palette.ink)
                            c.evidence?.let { Text(it, style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink3) }
                        }
                    }
                }
                sup.latestReview?.note?.takeIf { it.isNotBlank() }?.let {
                    Text(stringResource(R.string.chat_review_note, it), style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2)
                }
            }
        }
        val autoReview = sup.autoReviewProjection()
        if (autoReview != null) {
            JDivider()
            AutoReviewCard(todo = todo, projection = autoReview)
        }
        if (activeAsk != null) {
            DecisionSecondOpinionSection(
                todoId = todo.id,
                title = todo.title,
                ask = activeAsk,
                manager = todo.manager,
            )
        }
    }
}

/** Running indicator badge shown while a task's automatic independent review is executing. */
@Composable
fun AutoReviewRunningBadge(todo: Todo, modifier: Modifier = Modifier) {
    if (todo.supervision?.isAutoReviewRunning != true) return
    JTag(
        text = stringResource(R.string.chat_auto_review_running),
        tone = Tone.Caution,
        modifier = modifier.testTag("auto-review-running-badge"),
        animated = true,
    )
}

/** Collapsible card showing automatic independent code review outcome, metrics, and Markdown findings/error. */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun AutoReviewCard(
    todo: Todo,
    modifier: Modifier = Modifier,
    projection: AutoReviewProjection? = todo.supervision?.autoReviewProjection(),
) {
    val info = projection ?: return
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val reviewId = todo.supervision?.autoReview?.id.orEmpty()
    var expanded by rememberSaveable(todo.id, reviewId) { mutableStateOf(false) }

    Column(
        modifier = modifier
            .fillMaxWidth()
            .clip(PersonaTheme.shapes.controlShape)
            .background(palette.surface)
            .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.s)
            .testTag("auto-review-card"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        FlowRow(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                JIcon(PersonaIcons.pullRequest, decorative = true, size = Tokens.Space.m, tint = palette.ink2)
                Text(
                    text = stringResource(R.string.chat_auto_review_title),
                    style = type.caption,
                    color = palette.ink,
                    maxLines = 1,
                )
            }
            JTag(
                text = autoReviewStatusLabel(info),
                tone = autoReviewStatusTone(info.kind),
                modifier = Modifier.testTag("auto-review-status"),
                animated = info.isRunning,
            )
            if (info.dedupJoined) {
                JTag(
                    text = stringResource(R.string.chat_auto_review_dedup_joined),
                    tone = Tone.Neutral,
                    modifier = Modifier.testTag("auto-review-dedup"),
                )
            }
        }

        val metaParts = buildList {
            info.reviewerLabel?.let(::add)
            if (info.count > 0) {
                add(pluralStringResource(R.plurals.chat_session_review_findings, info.count, info.count))
            }
            if (info.reworkRound > 0) {
                add(stringResource(R.string.chat_auto_review_rework_round, info.reworkRound))
            }
            if (info.turns > 0 || info.toolCalls > 0) {
                add(stringResource(R.string.chat_auto_review_usage, info.turns, info.toolCalls))
            }
        }
        if (metaParts.isNotEmpty()) {
            Text(
                text = metaParts.joinToString(" · "),
                style = type.micro,
                color = palette.ink3,
                modifier = Modifier.testTag("auto-review-meta"),
            )
        }

        if (info.hasExpandableContent) {
            JTextButton(
                text = stringResource(if (expanded) R.string.chat_auto_review_hide else R.string.chat_auto_review_show),
                onClick = { expanded = !expanded },
                modifier = Modifier.testTag("auto-review-toggle"),
            )
            if (expanded) {
                info.error?.let { err ->
                    Text(
                        text = err,
                        style = type.caption,
                        color = palette.danger.text,
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(PersonaTheme.shapes.controlShape)
                            .background(palette.danger.tint)
                            .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xs)
                            .testTag("auto-review-error"),
                    )
                }
                info.findings?.let { report ->
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(PersonaTheme.shapes.controlShape)
                            .background(palette.sunken)
                            .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xs)
                            .testTag("auto-review-findings"),
                    ) {
                        ReadingContent {
                            ChatMarkdown(report, "auto-review/${todo.id}/$reviewId", type.callout)
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun autoReviewStatusLabel(projection: AutoReviewProjection): String = when (projection.kind) {
    AutoReviewStatusKind.Running -> stringResource(R.string.chat_auto_review_running)
    AutoReviewStatusKind.Clean -> stringResource(R.string.chat_auto_review_clean)
    AutoReviewStatusKind.Blocking -> if (projection.blocking > 0) {
        pluralStringResource(R.plurals.chat_auto_review_blocking, projection.blocking, projection.blocking)
    } else {
        stringResource(R.string.chat_auto_review_blocking_generic)
    }
    AutoReviewStatusKind.ReworkCapReached -> stringResource(R.string.chat_auto_review_rework_cap)
    AutoReviewStatusKind.TimedOut -> stringResource(R.string.chat_auto_review_timed_out)
    AutoReviewStatusKind.BudgetExceeded -> stringResource(R.string.chat_auto_review_budget_exceeded)
    AutoReviewStatusKind.PermissionBlocked -> stringResource(R.string.chat_auto_review_permission_blocked)
    AutoReviewStatusKind.Unavailable -> stringResource(R.string.chat_auto_review_unavailable)
    AutoReviewStatusKind.Skipped -> stringResource(R.string.chat_auto_review_skipped)
    AutoReviewStatusKind.Failed -> stringResource(R.string.chat_auto_review_failed)
    AutoReviewStatusKind.Cancelled -> stringResource(R.string.chat_auto_review_cancelled)
    AutoReviewStatusKind.Unknown -> stringResource(R.string.chat_auto_review_unknown)
}

private fun autoReviewStatusTone(kind: AutoReviewStatusKind): Tone = when (kind) {
    AutoReviewStatusKind.Blocking,
    AutoReviewStatusKind.ReworkCapReached,
    AutoReviewStatusKind.PermissionBlocked,
    AutoReviewStatusKind.Failed -> Tone.Danger
    AutoReviewStatusKind.Running,
    AutoReviewStatusKind.TimedOut,
    AutoReviewStatusKind.BudgetExceeded,
    AutoReviewStatusKind.Unavailable -> Tone.Caution
    AutoReviewStatusKind.Clean,
    AutoReviewStatusKind.Skipped,
    AutoReviewStatusKind.Cancelled,
    AutoReviewStatusKind.Unknown -> Tone.Neutral
}

/**
 * What the task's agent last reported to Persona, as it wrote it (#3181): the Progress row shows the hub's paraphrase, this
 * is the original, Markdown rendered. Nothing before its first report (or from an older hub).
 */
@Composable
internal fun LatestReport(todo: Todo, modifier: Modifier = Modifier) {
    val progress = todo.supervision?.progress ?: return
    val text = progress.reportText.trim().takeIf(String::isNotEmpty) ?: return
    val now by rememberNow(60_000)
    val resources = LocalResources.current
    val at = parseTime(progress.at)
    Column(modifier.fillMaxWidth().clip(PersonaTheme.shapes.controlShape).background(PersonaTheme.palette.sunken)
        .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.s).testTag("latest-report"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            JIcon(PhIcons.ChatCircle, decorative = true, size = Tokens.Space.m, tint = PersonaTheme.palette.ink2)
            Text(stringResource(R.string.chat_task_detail_report), Modifier.weight(1f).semantics { heading() },
                style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2, maxLines = 1, overflow = TextOverflow.Ellipsis)
            at?.let { Text(relativeTime(it, now, resources), style = PersonaTheme.type.micro, color = PersonaTheme.palette.ink3, maxLines = 1) }
        }
        ReadingContent { ChatMarkdown(text, "report/${todo.id}", PersonaTheme.type.callout) }
    }
}

/** A review in the conversation (feed kind "review"): the verdict and the supervisor's note. */
@Composable
internal fun ReviewLine(item: FeedItem, title: String, onOpenTask: (() -> Unit)?) {
    val stage = reviewVerdictStage(item.field("verdict").orEmpty())
    val round = ((item.body as? JsonObject)?.get("round") as? JsonPrimitive)?.intOrNull ?: 0
    val note = item.field("note").orEmpty()
    // The whole line opens the task (#5084), not its name alone: it is the line's only action.
    Row(Modifier.clip(CircleShape).background(PersonaTheme.palette.surfaceStrong)
        .then(if (onOpenTask != null) Modifier.clickable(onClickLabel = stringResource(R.string.chat_tasks_open_task), onClick = onOpenTask) else Modifier)
        .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.xs)
        .testTag("review-line"), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
        JIcon(PhIcons.CheckCircle, decorative = true, size = Tokens.Space.m, tint = PersonaTheme.palette.ink2)
        Text(title, Modifier.weight(1f, fill = false), style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2, maxLines = 1, overflow = TextOverflow.Ellipsis)
        Text("· " + (stage?.label(round) ?: stringResource(R.string.chat_review_line)), style = PersonaTheme.type.caption,
            color = PersonaTheme.palette.ink, maxLines = 1)
        if (note.isNotBlank()) Text(note, Modifier.weight(1f, fill = false), style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2,
            maxLines = 1, overflow = TextOverflow.Ellipsis)
    }
}
