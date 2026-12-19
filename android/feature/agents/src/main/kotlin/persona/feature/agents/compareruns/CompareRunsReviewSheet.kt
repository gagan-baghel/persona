package persona.feature.agents.compareruns

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.style.TextOverflow
import persona.core.contracts.GitReview
import persona.core.contracts.GitReviewFile
import persona.core.contracts.GitReviewFileStatus
import persona.core.contracts.GitReviewHunk
import persona.core.contracts.Session
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JIcon
import persona.core.designsystem.JNotice
import persona.core.designsystem.JSheet
import persona.core.designsystem.JSpinner
import persona.core.designsystem.JTag
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.Tone
import persona.core.designsystem.icons.PersonaIcons
import persona.core.domain.compareruns.CompareChangesState
import persona.core.domain.compareruns.CompareRun
import persona.feature.agents.R

/**
 * Read-only branch diff review sheet (`git/review?scope=branch`) for a started Compare Run.
 * Never offers merge, commit, discard, or branch-deletion actions.
 */
@Composable
internal fun CompareRunsReviewSheet(
    run: CompareRun,
    session: Session,
    changes: CompareChangesState,
    onRefresh: () -> Unit,
    onOpenSession: (Session) -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val branch = session.branch?.takeIf(String::isNotBlank) ?: run.branch
    val title = stringResource(R.string.agents_compare_review_title)
    val expandedFiles = remember(run.n, session.sessionId) { mutableStateMapOf<String, Boolean>() }

    JSheet(onDismiss = onDismiss, title = title) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .verticalScroll(rememberScrollState())
                .padding(horizontal = Tokens.Space.page, vertical = Tokens.Space.s)
                .testTag("compareRuns.reviewSheet"),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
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
                    JIcon(
                        icon = PersonaIcons.gitBranch,
                        contentDescription = null,
                        tint = palette.ink2,
                        modifier = Modifier.size(Tokens.Size.markS),
                    )
                    Text(
                        text = branch,
                        style = type.codeSmall,
                        color = palette.ink,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                JButton(
                    text = stringResource(R.string.agents_compare_open),
                    onClick = {
                        onDismiss()
                        onOpenSession(session)
                    },
                    kind = JButtonKind.Primary,
                    size = JButtonSize.Small,
                    modifier = Modifier.testTag("compareRuns.reviewSheet.open"),
                )
            }

            when (changes) {
                CompareChangesState.Loading -> {
                    Row(
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        JSpinner(modifier = Modifier.size(Tokens.Size.markS))
                        Text(
                            text = stringResource(R.string.agents_compare_changes_reading),
                            style = type.callout,
                            color = palette.ink2,
                        )
                    }
                }
                is CompareChangesState.Error -> {
                    JNotice(
                        text = changes.error.ifBlank { stringResource(R.string.agents_compare_changes_failed) },
                        status = Status.NeedsYou,
                        icon = PersonaIcons.error,
                        actionLabel = stringResource(R.string.agents_compare_retry),
                        onAction = onRefresh,
                    )
                }
                is CompareChangesState.Ready -> {
                    val review = changes.review
                    if (review == null) {
                        JNotice(
                            text = stringResource(R.string.agents_compare_review_unsupported),
                            icon = PersonaIcons.pullRequest,
                        )
                    } else {
                        CompareReviewBody(
                            review = review,
                            expandedFiles = expandedFiles,
                        )
                    }
                }
            }
        }
    }
}

@Composable
private fun CompareReviewBody(
    review: GitReview,
    expandedFiles: MutableMap<String, Boolean>,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        val baseLabel = review.base.ref.ifBlank { review.base.short }.takeIf(String::isNotBlank)
        if (baseLabel != null) {
            Text(
                text = stringResource(R.string.agents_compare_review_base, baseLabel),
                style = type.caption,
                color = palette.ink2,
            )
        }
        val totals = review.totals()
        if (totals.files == 0 && review.files.isEmpty()) {
            Text(
                text = stringResource(R.string.agents_compare_review_empty),
                style = type.callout,
                color = palette.ink2,
            )
            return
        }
        Text(
            text = pluralStringResource(
                R.plurals.agents_compare_changes,
                totals.files,
                totals.files,
                totals.added,
                totals.deleted,
            ),
            style = type.callout,
            color = palette.ink,
        )
        if (review.truncated) {
            JNotice(
                text = stringResource(R.string.agents_compare_review_truncated),
                icon = PersonaIcons.pullRequest,
            )
        }
        review.files.forEachIndexed { index, file ->
            val key = file.path.ifEmpty { "file-$index" }
            val expanded = expandedFiles[key] ?: (index == 0 && review.files.size <= 3 && file.hunks.isNotEmpty())
            CompareReviewFileCard(
                file = file,
                expanded = expanded,
                onToggle = { expandedFiles[key] = !expanded },
                modifier = Modifier.testTag("compareRuns.reviewSheet.file.$index"),
            )
        }
    }
}

@Composable
private fun CompareReviewFileCard(
    file: GitReviewFile,
    expanded: Boolean,
    onToggle: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val displayPath = if (!file.oldPath.isNullOrBlank() && file.oldPath != file.path) {
        "${file.oldPath} → ${file.path}"
    } else {
        file.path
    }
    val expandable = file.hunks.isNotEmpty()
    Column(
        modifier = modifier
            .fillMaxWidth()
            .clip(PersonaTheme.shapes.controlShape)
            .background(palette.surface)
            .border(Tokens.Size.hairline, palette.line, PersonaTheme.shapes.controlShape),
    ) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .heightIn(min = Tokens.MinTouch.android)
                .then(
                    if (expandable) {
                        Modifier.clickable(
                            role = Role.Button,
                            onClickLabel = stringResource(
                                if (expanded) R.string.agents_compare_review_collapse
                                else R.string.agents_compare_review_expand,
                            ),
                            onClick = onToggle,
                        )
                    } else {
                        Modifier
                    },
                )
                .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xs),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            if (expandable) {
                JIcon(
                    icon = if (expanded) PersonaIcons.expand else PersonaIcons.disclosure,
                    contentDescription = null,
                    tint = palette.ink3,
                    modifier = Modifier.size(Tokens.Size.markXS),
                )
            }
            Column(
                modifier = Modifier.weight(1f),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                Text(
                    text = displayPath,
                    style = type.codeSmall,
                    color = palette.ink,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
                Row(
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    JTag(text = fileStatusLabel(file), tone = fileStatusTone(file))
                    if (file.binary) JTag(text = stringResource(R.string.agents_compare_review_binary), tone = Tone.Neutral)
                    if (file.generated) JTag(text = stringResource(R.string.agents_compare_review_generated), tone = Tone.Neutral)
                    if (file.big) JTag(text = stringResource(R.string.agents_compare_review_too_big), tone = Tone.Caution)
                    if (file.refused) {
                        JTag(text = stringResource(R.string.agents_compare_review_refused), tone = Tone.Caution)
                    }
                }
            }
            if (!file.binary && (file.added > 0 || file.deleted > 0)) {
                Row(horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                    if (file.added > 0) {
                        Text(text = "+${file.added}", style = type.codeSmall, color = palette.diffAdd)
                    }
                    if (file.deleted > 0) {
                        Text(text = "−${file.deleted}", style = type.codeSmall, color = palette.diffDel)
                    }
                }
            }
        }
        if (expanded && file.hunks.isNotEmpty()) {
            CompareReviewHunks(hunks = file.hunks)
        } else if (!expandable && (file.binary || file.big || file.refused)) {
            Text(
                text = stringResource(R.string.agents_compare_review_hunk_omitted),
                style = type.caption,
                color = palette.ink3,
                modifier = Modifier.padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xs),
            )
        }
    }
}

@Composable
private fun CompareReviewHunks(hunks: List<GitReviewHunk>) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .background(palette.sunken)
            .horizontalScroll(rememberScrollState())
            .padding(vertical = Tokens.Space.xs),
    ) {
        hunks.forEach { hunk ->
            if (hunk.header.isNotBlank()) {
                Text(
                    text = hunk.header,
                    style = type.codeSmall,
                    color = palette.accent,
                    modifier = Modifier.padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xs),
                )
            }
            hunk.lines.forEach { line ->
                val isAdd = line.startsWith("+")
                val isDel = line.startsWith("-")
                val bg = when {
                    isAdd -> palette.diffAddFill
                    isDel -> palette.diffDelFill
                    else -> Tokens.Android.RichText.transparent
                }
                val fg = when {
                    isAdd -> palette.diffAdd
                    isDel -> palette.diffDel
                    else -> palette.ink
                }
                Text(
                    text = line,
                    style = type.codeSmall,
                    color = fg,
                    modifier = Modifier
                        .fillMaxWidth()
                        .background(bg)
                        .padding(horizontal = Tokens.Space.s),
                )
            }
        }
    }
}

@Composable
private fun fileStatusLabel(file: GitReviewFile): String = stringResource(
    when {
        file.untracked -> R.string.agents_compare_review_status_untracked
        file.status == GitReviewFileStatus.ADDED -> R.string.agents_compare_review_status_added
        file.status == GitReviewFileStatus.DELETED -> R.string.agents_compare_review_status_deleted
        file.status == GitReviewFileStatus.RENAMED -> R.string.agents_compare_review_status_renamed
        else -> R.string.agents_compare_review_status_modified
    },
)

private fun fileStatusTone(file: GitReviewFile): Tone = when {
    file.untracked || file.status == GitReviewFileStatus.ADDED -> Tone.Positive
    file.status == GitReviewFileStatus.DELETED -> Tone.Danger
    else -> Tone.Neutral
}
