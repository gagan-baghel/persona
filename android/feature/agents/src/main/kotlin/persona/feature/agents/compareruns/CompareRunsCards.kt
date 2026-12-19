package persona.feature.agents.compareruns

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.size
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import java.time.Instant
import persona.core.contracts.AgentState
import persona.core.contracts.GitReview
import persona.core.contracts.Session
import persona.core.contracts.parseTime
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JIcon
import persona.core.designsystem.JSpinner
import persona.core.designsystem.JStatusDot
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.domain.compareruns.CompareChangesState
import persona.core.domain.compareruns.CompareRun
import persona.core.domain.compareruns.CompareRunStatus
import persona.core.domain.compareruns.compareSessionAwaitsReply
import persona.core.domain.compareruns.compareSessionJustFinished
import persona.core.domain.compareruns.isRetryable
import persona.core.domain.sort.AgentPreferences
import persona.feature.agents.R
import persona.feature.agents.relativeTime

/** One card in Compare Runs (`web/src/views/CompareRuns.tsx` `RunCard`). Read-only; never merges or deletes. */
@Composable
internal fun CompareRunCard(
    run: CompareRun,
    status: CompareRunStatus,
    changes: CompareChangesState?,
    mutes: AgentPreferences,
    reviewsSupported: Boolean,
    now: Instant,
    onOpenSession: (Session) -> Unit,
    onOpenUncertain: (CompareRun) -> Unit,
    onReview: (CompareRun, Session, GitReview?) -> Unit,
    onRetry: (CompareRun) -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val resources = LocalContext.current.resources
    val session = (status as? CompareRunStatus.Started)?.session
    val branch = session?.branch?.takeIf(String::isNotBlank) ?: run.branch
    val updatedTime = session?.updatedAt?.let(::parseTime)?.let { relativeTime(resources, it, now) }.orEmpty()
    val cardStatus = cardAccentStatus(status, mutes)

    JCard(
        modifier = modifier
            .fillMaxWidth()
            .testTag("compareRuns.card.${run.n}"),
        onClick = session?.let { target -> { onOpenSession(target) } },
        status = cardStatus,
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.sm)) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.SpaceBetween,
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Row(
                    modifier = Modifier.weight(1f),
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(
                        text = stringResource(R.string.agents_compare_run, run.n),
                        style = type.labelSmall,
                        color = palette.ink2,
                        maxLines = 1,
                    )
                    if (branch.isNotBlank()) {
                        JIcon(
                            icon = PersonaIcons.gitBranch,
                            contentDescription = null,
                            tint = palette.ink3,
                            modifier = Modifier.size(Tokens.Size.markXS),
                        )
                        Text(
                            text = branch,
                            style = type.codeSmall,
                            color = palette.ink2,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
                if (updatedTime.isNotEmpty()) {
                    Text(
                        text = updatedTime,
                        style = type.micro,
                        color = palette.ink3,
                        maxLines = 1,
                    )
                }
            }

            val heading = session?.title?.takeIf(String::isNotBlank)
                ?: session?.sessionId
                ?: stringResource(R.string.agents_compare_not_started_title)
            Text(
                text = heading,
                style = type.headline,
                color = if (session != null) palette.ink else palette.ink2,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
            )

            CompareRunStatusLine(
                runNumber = run.n,
                status = status,
                mutes = mutes,
            )

            if (session != null && reviewsSupported && changes != null) {
                CompareChangesRow(
                    runNumber = run.n,
                    changes = changes,
                )
            }

            CompareRunDetail(status = status)

            CompareRunActions(
                run = run,
                status = status,
                changes = changes,
                reviewsSupported = reviewsSupported,
                onOpenSession = onOpenSession,
                onOpenUncertain = onOpenUncertain,
                onReview = onReview,
                onRetry = onRetry,
            )
        }
    }
}

private fun cardAccentStatus(status: CompareRunStatus, mutes: AgentPreferences): Status? = when (status) {
    is CompareRunStatus.Started -> sessionCompareStatus(status.session, mutes)
    is CompareRunStatus.Failed -> Status.NeedsYou
    CompareRunStatus.Worktree, CompareRunStatus.Starting -> Status.Working
    else -> null
}

internal fun sessionCompareStatus(session: Session, mutes: AgentPreferences): Status = when {
    compareSessionAwaitsReply(session, mutes) -> Status.NeedsYou
    session.agentState == AgentState.Working -> Status.Working
    compareSessionJustFinished(session, mutes) -> Status.Unread
    session.agentState == AgentState.Offline -> Status.Offline
    else -> Status.Idle
}

@Composable
private fun CompareRunStatusLine(
    runNumber: Int,
    status: CompareRunStatus,
    mutes: AgentPreferences,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    Row(
        modifier = Modifier.testTag("compareRuns.status.$runNumber"),
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        when (status) {
            CompareRunStatus.Waiting -> {
                JStatusDot(status = Status.Waiting)
                Text(
                    text = stringResource(R.string.agents_compare_waiting),
                    style = type.callout,
                    color = palette.ink2,
                )
            }
            CompareRunStatus.Worktree -> {
                JStatusDot(status = Status.Working, spinning = true)
                Text(
                    text = stringResource(R.string.agents_compare_making_worktree),
                    style = type.callout,
                    color = palette.ink2,
                )
            }
            CompareRunStatus.Starting -> {
                JStatusDot(status = Status.Working, spinning = true)
                Text(
                    text = stringResource(R.string.agents_compare_starting),
                    style = type.callout,
                    color = palette.ink2,
                )
            }
            CompareRunStatus.Elsewhere -> {
                JStatusDot(status = Status.Waiting)
                Text(
                    text = stringResource(R.string.agents_compare_elsewhere),
                    style = type.callout,
                    color = palette.ink2,
                )
            }
            is CompareRunStatus.Stopped -> {
                JStatusDot(status = Status.Idle)
                Text(
                    text = stringResource(R.string.agents_compare_stopped),
                    style = type.callout,
                    color = palette.ink2,
                )
            }
            is CompareRunStatus.Failed -> {
                JIcon(
                    icon = PersonaIcons.error,
                    contentDescription = null,
                    tint = palette.danger.text,
                    modifier = Modifier.size(Tokens.Size.markS),
                )
                val label = status.error.takeIf(String::isNotBlank)
                    ?: if (status.uncertain) stringResource(R.string.agents_compare_uncertain)
                    else stringResource(R.string.agents_compare_stopped)
                Text(
                    text = label,
                    style = type.callout,
                    color = palette.danger.text,
                    maxLines = 3,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            is CompareRunStatus.Started -> {
                val designStatus = sessionCompareStatus(status.session, mutes)
                val label = when (designStatus) {
                    Status.NeedsYou -> stringResource(R.string.agents_compare_status_needs_you)
                    Status.Working -> stringResource(R.string.agents_compare_status_working)
                    Status.Unread -> stringResource(R.string.agents_compare_status_done)
                    Status.Offline -> stringResource(R.string.agents_compare_status_offline)
                    else -> stringResource(R.string.agents_compare_status_idle)
                }
                JStatusDot(status = designStatus)
                Text(
                    text = label,
                    style = type.callout,
                    color = palette.status(designStatus).text,
                )
            }
        }
    }
}

@Composable
private fun CompareChangesRow(
    runNumber: Int,
    changes: CompareChangesState,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    Row(
        modifier = Modifier.testTag("compareRuns.changes.$runNumber"),
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        when (changes) {
            CompareChangesState.Loading -> {
                JSpinner(modifier = Modifier.size(Tokens.Size.markS), color = palette.ink3, stroke = Tokens.Android.Size.spinnerStroke)
                Text(
                    text = stringResource(R.string.agents_compare_changes_reading),
                    style = type.caption,
                    color = palette.ink2,
                )
            }
            is CompareChangesState.Error -> {
                JIcon(
                    icon = PersonaIcons.error,
                    contentDescription = null,
                    tint = palette.ink3,
                    modifier = Modifier.size(Tokens.Size.markS),
                )
                Text(
                    text = stringResource(R.string.agents_compare_changes_failed),
                    style = type.caption,
                    color = palette.ink2,
                )
            }
            is CompareChangesState.Ready -> {
                JIcon(
                    icon = PersonaIcons.pullRequest,
                    contentDescription = null,
                    tint = if (changes.files > 0) palette.accent else palette.ink3,
                    modifier = Modifier.size(Tokens.Size.markS),
                )
                val summary = if (changes.files == 0) {
                    stringResource(R.string.agents_compare_no_changes)
                } else {
                    pluralStringResource(
                        R.plurals.agents_compare_changes,
                        changes.files,
                        changes.files,
                        changes.added,
                        changes.deleted,
                    )
                }
                Text(
                    text = summary,
                    style = type.caption,
                    color = if (changes.files > 0) palette.ink else palette.ink2,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
    }
}

@Composable
private fun CompareRunDetail(status: CompareRunStatus) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val detail: String? = when (status) {
        is CompareRunStatus.Started -> {
            val s = status.session
            s.asks?.takeIf(String::isNotBlank)
                ?: s.activity?.takeIf(String::isNotBlank)
                ?: s.turnError?.takeIf(String::isNotBlank)
                ?: s.lastText?.takeIf(String::isNotBlank)
        }
        CompareRunStatus.Elsewhere -> stringResource(R.string.agents_compare_elsewhere_hint)
        is CompareRunStatus.Stopped -> stringResource(
            if (status.retry) R.string.agents_compare_stopped_retry else R.string.agents_compare_stopped_gone,
        )
        is CompareRunStatus.Failed -> if (status.uncertain && status.error.isNotBlank()) {
            stringResource(R.string.agents_compare_uncertain)
        } else {
            null
        }
        else -> null
    }
    if (!detail.isNullOrBlank()) {
        Text(
            text = detail,
            style = type.caption,
            color = palette.ink2,
            maxLines = 3,
            overflow = TextOverflow.Ellipsis,
        )
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun CompareRunActions(
    run: CompareRun,
    status: CompareRunStatus,
    changes: CompareChangesState?,
    reviewsSupported: Boolean,
    onOpenSession: (Session) -> Unit,
    onOpenUncertain: (CompareRun) -> Unit,
    onReview: (CompareRun, Session, GitReview?) -> Unit,
    onRetry: (CompareRun) -> Unit,
) {
    val hasStarted = status is CompareRunStatus.Started
    val isUncertain = status is CompareRunStatus.Failed && status.uncertain
    val canRetry = status.isRetryable
    val readyChanges = changes as? CompareChangesState.Ready
    val canReview = hasStarted && reviewsSupported && readyChanges != null && readyChanges.files > 0
    if (!hasStarted && !isUncertain && !canRetry) return

    FlowRow(
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        if (status is CompareRunStatus.Started) {
            JButton(
                text = stringResource(R.string.agents_compare_open),
                onClick = { onOpenSession(status.session) },
                kind = JButtonKind.Primary,
                size = JButtonSize.Small,
                modifier = Modifier.testTag("compareRuns.open.${run.n}"),
            )
            if (canReview) {
                JButton(
                    text = stringResource(R.string.agents_compare_review),
                    onClick = { onReview(run, status.session, readyChanges.review) },
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Small,
                    icon = PersonaIcons.pullRequest,
                    modifier = Modifier.testTag("compareRuns.review.${run.n}"),
                )
            }
        }
        if (isUncertain) {
            JButton(
                text = stringResource(R.string.agents_compare_open),
                onClick = { onOpenUncertain(run) },
                kind = JButtonKind.Secondary,
                size = JButtonSize.Small,
                modifier = Modifier.testTag("compareRuns.open.${run.n}"),
            )
        }
        if (canRetry) {
            JButton(
                text = stringResource(R.string.agents_compare_retry),
                onClick = { onRetry(run) },
                kind = JButtonKind.Secondary,
                size = JButtonSize.Small,
                icon = PersonaIcons.retry,
                modifier = Modifier.testTag("compareRuns.retry.${run.n}"),
            )
        }
    }
}
