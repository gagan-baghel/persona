package persona.feature.files

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.style.TextOverflow
import persona.core.contracts.GitReviewFile
import persona.core.contracts.GitReviewFileStatus
import persona.core.contracts.GitReviewScopeKind
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JChip
import persona.core.designsystem.JDialog
import persona.core.designsystem.JEmptyState
import persona.core.designsystem.JIcon
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JListPage
import persona.core.designsystem.JNotice
import persona.core.designsystem.JSheet
import persona.core.designsystem.JSpinner
import persona.core.designsystem.JSwitchRow
import persona.core.designsystem.JTag
import persona.core.designsystem.JTextField
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.rememberCopy
import java.util.UUID
import persona.core.designsystem.R as DesignR

private data class LineCommentEditorTarget(
    val path: String,
    val side: ReviewLineSide,
    val line: Int,
    val codeLine: String,
    val existing: ReviewLineComment? = null,
)

/**
 * Session line-level code review screen (`GET …/git/review`):
 * - Switch scopes: Uncommitted, Branch, Turn, Session, Commit
 * - Per-file viewed toggle (auto-collapses viewed files) and big-file on-demand diff loading
 * - Line-level add/edit/delete comments with optional suggested code blocks
 * - One-tap insertion into the active chat composer draft (never auto-sends; copies to clipboard if no callback)
 */
@Composable
internal fun SessionReviewPage(
    state: FilesState,
    controller: FilesController,
    onInsertReviewText: ((String) -> Unit)?,
    back: () -> Unit,
) {
    val resources = LocalResources.current
    val copy = rememberCopy()
    val feedback = LocalAppFeedback.current
    val rs = state.reviewState
    var editorTarget by remember { mutableStateOf<LineCommentEditorTarget?>(null) }
    var confirmingClear by remember { mutableStateOf(false) }
    var commitInput by rememberSaveable(rs.commitBase) { mutableStateOf(rs.commitBase) }
    val review = rs.review
    val commits = remember(state.git, state.older) { (state.git?.commits.orEmpty() + state.older).take(12) }

    val subtitle = when {
        review?.base?.ref?.isNotBlank() == true -> stringResource(R.string.files_review_against, review.base.ref)
        review?.base?.short?.isNotBlank() == true -> stringResource(R.string.files_review_since, review.base.short)
        else -> state.git?.branch ?: stringResource(R.string.files_git_detached)
    }

    val submitDraft: () -> Unit = {
        val text = formatReviewDraft(review, rs.comments, rs.summary)
        if (text.isNotEmpty()) {
            if (onInsertReviewText != null) {
                onInsertReviewText(text)
                controller.clearReviewComments()
            } else {
                copy(text, resources.getString(R.string.files_review_copied))
            }
        }
    }

    JListPage(
        title = stringResource(R.string.files_review_title),
        subtitle = subtitle,
        onBack = back,
        actions = {
            JIconButton(
                icon = PersonaIcons.retry,
                contentDescription = stringResource(R.string.files_refresh),
                onClick = { controller.loadReview(rs.scope, rs.commitBase) },
                enabled = !rs.loading,
            )
        },
        bottomBar = {
            ReviewDraftBar(
                commentCount = rs.comments.size,
                summary = rs.summary,
                onSummaryChange = controller::updateReviewSummary,
                canSubmit = rs.canSubmit,
                canInsertToDraft = onInsertReviewText != null,
                onClear = { confirmingClear = true },
                onSubmit = submitDraft,
            )
        },
    ) {
        item("scope-bar") {
            val scopes = listOf(
                GitReviewScopeKind.UNCOMMITTED to stringResource(R.string.files_review_scope_uncommitted),
                GitReviewScopeKind.BRANCH to stringResource(R.string.files_review_scope_branch),
                GitReviewScopeKind.TURN to stringResource(R.string.files_review_scope_turn),
                GitReviewScopeKind.SESSION to stringResource(R.string.files_review_scope_session),
                GitReviewScopeKind.COMMIT to stringResource(R.string.files_review_scope_commit),
            )
            @OptIn(ExperimentalLayoutApi::class)
            FlowRow(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(vertical = Tokens.Space.xs)
                    .testTag("review-scope-bar"),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                scopes.forEach { (kind, label) ->
                    JChip(
                        text = label,
                        selected = rs.scope == kind,
                        onClick = {
                            if (kind == GitReviewScopeKind.COMMIT) {
                                val base = commitInput.trim().ifEmpty { commits.firstOrNull()?.hash.orEmpty() }
                                commitInput = base
                                controller.loadReview(GitReviewScopeKind.COMMIT, base)
                            } else {
                                controller.loadReview(kind)
                            }
                        },
                        modifier = Modifier.testTag("review-scope-${kind.wire}"),
                    )
                }
            }
        }

        if (rs.scope == GitReviewScopeKind.COMMIT) {
            item("commit-picker") {
                JCard(Modifier.testTag("review-commit-picker")) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    ) {
                        JTextField(
                            value = commitInput,
                            onValueChange = { commitInput = it },
                            modifier = Modifier.weight(1f).testTag("review-commit-input"),
                            placeholder = stringResource(R.string.files_review_commit_placeholder),
                            singleLine = true,
                            monospace = true,
                            autofill = false,
                        )
                        JButton(
                            text = stringResource(R.string.files_review_load),
                            onClick = { controller.loadReview(GitReviewScopeKind.COMMIT, commitInput) },
                            kind = JButtonKind.Secondary,
                            size = JButtonSize.Small,
                            enabled = commitInput.isNotBlank() && !rs.loading,
                        )
                    }
                    if (commits.isNotEmpty()) {
                        Spacer(Modifier.height(Tokens.Space.s))
                        Row(
                            modifier = Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()),
                            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                        ) {
                            commits.forEach { c ->
                                JChip(
                                    text = "${c.shortHash} ${c.subject.take(18)}",
                                    selected = rs.commitBase == c.hash,
                                    onClick = {
                                        commitInput = c.hash
                                        controller.loadReview(GitReviewScopeKind.COMMIT, c.hash)
                                    },
                                )
                            }
                        }
                    }
                }
            }
        }

        when {
            rs.loading -> item("loading") { Loading() }
            rs.error != null || rs.errorCode != null -> item("error") {
                val (errTitle, errDetail) = reviewErrorText(resources, rs.errorCode, rs.error)
                RetryState(errTitle, errDetail) { controller.loadReview(rs.scope, rs.commitBase) }
            }
            review == null -> item("empty-null") {
                JEmptyState(
                    stringResource(R.string.files_review_empty_title),
                    stringResource(R.string.files_review_empty_message),
                )
            }
            review.files.isEmpty() -> item("empty") {
                JEmptyState(
                    stringResource(R.string.files_review_empty_title),
                    stringResource(R.string.files_review_empty_message),
                )
            }
            else -> {
                item("summary") {
                    val totals = review.totals()
                    val viewedCount = review.files.count { it.path in rs.viewedPaths }
                    JCard(Modifier.testTag("review-summary-card")) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                        ) {
                            Text(
                                text = pluralStringResource(R.plurals.files_git_file_count, totals.files, totals.files),
                                style = PersonaTheme.type.headline,
                                color = PersonaTheme.palette.ink,
                                modifier = Modifier.weight(1f),
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                            Text(
                                text = "+${totals.added}",
                                style = PersonaTheme.type.micro,
                                color = PersonaTheme.palette.diffAdd,
                                maxLines = 1,
                            )
                            Text(
                                text = "−${totals.deleted}",
                                style = PersonaTheme.type.micro,
                                color = PersonaTheme.palette.diffDel,
                                maxLines = 1,
                            )
                        }
                        Spacer(Modifier.height(Tokens.Space.xs))
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            JTag(
                                text = stringResource(R.string.files_review_viewed_progress, viewedCount, totals.files),
                                status = if (viewedCount == totals.files) Status.Unread else Status.Unknown,
                            )
                            if (rs.comments.isNotEmpty()) {
                                JTag(
                                    text = pluralStringResource(R.plurals.files_review_comments_count, rs.comments.size, rs.comments.size),
                                    status = Status.NeedsYou,
                                )
                            }
                        }
                    }
                }
                if (review.truncated) {
                    item("truncated") {
                        JNotice(text = stringResource(R.string.files_review_truncated), icon = PersonaIcons.info)
                    }
                }
                items(review.files, key = { "rf:${it.path}" }) { rawFile ->
                    val file = rs.effectiveFile(rawFile)
                    val viewed = file.path in rs.viewedPaths
                    val collapsed = file.path in rs.collapsedPaths
                    val loadingFile = file.path in rs.loadingFilePaths
                    val fileComments = remember(rs.comments, file.path) {
                        rs.comments.filter { it.path == file.path }
                    }
                    ReviewFileCard(
                        file = file,
                        viewed = viewed,
                        collapsed = collapsed,
                        loadingDiff = loadingFile,
                        comments = fileComments,
                        onToggleViewed = { controller.toggleReviewFileViewed(file.path) },
                        onToggleCollapsed = { controller.toggleReviewFileCollapsed(file.path) },
                        onLoadBigDiff = { controller.loadReviewFile(file) },
                        onAddComment = { row ->
                            val target = row.target ?: return@ReviewFileCard
                            editorTarget = LineCommentEditorTarget(
                                path = file.path,
                                side = target.first,
                                line = target.second,
                                codeLine = row.rawLine,
                            )
                        },
                        onEditComment = { existing ->
                            editorTarget = LineCommentEditorTarget(
                                path = existing.path,
                                side = existing.side,
                                line = existing.line,
                                codeLine = existing.codeLine,
                                existing = existing,
                            )
                        },
                        onDeleteComment = { commentId ->
                            controller.deleteReviewComment(commentId)
                            feedback?.notice(resources.getString(R.string.files_review_comment_deleted), FeedbackStyle.Info)
                        },
                    )
                }
            }
        }
    }

    editorTarget?.let { target ->
        ReviewCommentSheet(
            target = target,
            onSave = { body, suggestion ->
                controller.upsertReviewComment(
                    ReviewLineComment(
                        id = target.existing?.id ?: UUID.randomUUID().toString(),
                        path = target.path,
                        side = target.side,
                        line = target.line,
                        codeLine = target.codeLine,
                        body = body,
                        suggestion = suggestion,
                    ),
                )
                editorTarget = null
            },
            onDismiss = { editorTarget = null },
        )
    }

    if (confirmingClear) {
        JDialog(
            onDismiss = { confirmingClear = false },
            title = stringResource(R.string.files_review_clear_title),
            text = stringResource(R.string.files_review_clear_confirm),
            confirm = stringResource(R.string.files_review_clear_action) to {
                confirmingClear = false
                controller.clearReviewComments()
            },
            destructive = true,
        )
    }
}

@Composable
private fun ReviewFileCard(
    file: GitReviewFile,
    viewed: Boolean,
    collapsed: Boolean,
    loadingDiff: Boolean,
    comments: List<ReviewLineComment>,
    onToggleViewed: () -> Unit,
    onToggleCollapsed: () -> Unit,
    onLoadBigDiff: () -> Unit,
    onAddComment: (ReviewLineRow) -> Unit,
    onEditComment: (ReviewLineComment) -> Unit,
    onDeleteComment: (String) -> Unit,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val fileName = file.path.substringAfterLast('/')
    val folder = if ('/' in file.path) file.path.substringBeforeLast('/') else ""
    val rows = remember(file.hunks) { flattenReviewHunks(file.hunks) }
    val commentsBySpot = remember(comments) {
        comments.groupBy { it.side to it.line }
    }
    val (statusLabel, statusTone) = when (file.status) {
        GitReviewFileStatus.ADDED -> stringResource(R.string.files_review_status_added) to Status.Unread
        GitReviewFileStatus.DELETED -> stringResource(R.string.files_review_status_deleted) to Status.NeedsYou
        GitReviewFileStatus.RENAMED -> stringResource(R.string.files_review_status_renamed) to Status.Waiting
        GitReviewFileStatus.COPIED -> stringResource(R.string.files_review_status_copied) to Status.Waiting
        GitReviewFileStatus.MODIFIED -> stringResource(R.string.files_review_status_modified) to Status.Working
        else -> stringResource(R.string.files_review_status_changed) to Status.Unknown
    }

    JCard(Modifier.testTag("review-file-${file.path}")) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .clickable(role = Role.Button, onClick = onToggleCollapsed),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            JIcon(
                icon = if (collapsed) PersonaIcons.disclosure else PersonaIcons.expand,
                contentDescription = null,
                size = Tokens.Size.markS,
                tint = palette.ink2,
                decorative = true,
            )
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
                Text(
                    text = fileName,
                    style = type.body,
                    color = palette.ink,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                if (folder.isNotEmpty()) {
                    Text(
                        text = folder,
                        style = type.caption,
                        color = palette.ink2,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
            JChip(
                text = stringResource(R.string.files_review_viewed),
                selected = viewed,
                onClick = onToggleViewed,
                icon = if (viewed) PersonaIcons.done else null,
                modifier = Modifier.testTag("review-viewed-${file.path}"),
            )
        }
        Spacer(Modifier.height(Tokens.Space.xs))
        Row(
            modifier = Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            JTag(statusLabel, status = statusTone)
            if (file.added + file.deleted > 0) {
                Text("+${file.added}", style = type.micro, color = palette.diffAdd, maxLines = 1)
                Text("−${file.deleted}", style = type.micro, color = palette.diffDel, maxLines = 1)
            }
            if (comments.isNotEmpty()) {
                JTag(
                    text = pluralStringResource(R.plurals.files_review_comments_count, comments.size, comments.size),
                    status = Status.NeedsYou,
                )
            }
        }

        if (!collapsed) {
            Spacer(Modifier.height(Tokens.Space.s))
            when {
                file.refused -> Notice(stringResource(R.string.files_review_file_refused), padded = false)
                file.binary -> Notice(stringResource(R.string.files_review_file_binary), padded = false)
                file.big && file.hunks.isEmpty() -> {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.SpaceBetween,
                    ) {
                        Text(
                            text = stringResource(R.string.files_review_file_big),
                            style = type.caption,
                            color = palette.ink2,
                            modifier = Modifier.weight(1f),
                        )
                        Spacer(Modifier.width(Tokens.Space.s))
                        JButton(
                            text = stringResource(R.string.files_review_load_diff),
                            onClick = onLoadBigDiff,
                            kind = JButtonKind.Secondary,
                            size = JButtonSize.Small,
                            loading = loadingDiff,
                        )
                    }
                }
                rows.isEmpty() -> Notice(stringResource(R.string.files_diff_no_text_message), padded = false)
                else -> {
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .clip(PersonaTheme.shapes.controlShape)
                            .background(palette.sunken)
                            .border(Tokens.Size.hairline, palette.line, PersonaTheme.shapes.controlShape),
                    ) {
                        rows.forEach { row ->
                            ReviewDiffLineRow(
                                path = file.path,
                                row = row,
                                onAddComment = { onAddComment(row) },
                            )
                            val spot = row.target
                            val attached = if (spot != null) commentsBySpot[spot].orEmpty() else emptyList()
                            attached.forEach { comment ->
                                InlineReviewCommentCard(
                                    comment = comment,
                                    onEdit = { onEditComment(comment) },
                                    onDelete = { onDeleteComment(comment.id) },
                                )
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun ReviewDiffLineRow(
    path: String,
    row: ReviewLineRow,
    onAddComment: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val canComment = row.target != null
    val lineColor = when (row.kind) {
        FileLineKind.Add -> palette.diffAdd
        FileLineKind.Delete -> palette.diffDel
        FileLineKind.Info -> palette.ink3
        else -> palette.ink
    }
    val prefix = when (row.kind) {
        FileLineKind.Add -> "+"
        FileLineKind.Delete -> "−"
        FileLineKind.Info -> ""
        else -> " "
    }
    val numberLabel = when {
        row.kind == FileLineKind.Info -> ""
        row.kind == FileLineKind.Delete -> "${row.oldLine ?: ""}"
        else -> "${row.newLine ?: row.oldLine ?: ""}"
    }
    val rowTag = row.target?.let { (side, line) -> "review-line-$path-${side.name.lowercase()}-$line" }

    Row(
        modifier = Modifier
            .fillMaxWidth()
            .then(if (rowTag != null) Modifier.testTag(rowTag) else Modifier)
            .then(
                if (canComment) Modifier.clickable(
                    role = Role.Button,
                    onClickLabel = stringResource(R.string.files_review_add_comment),
                    onClick = onAddComment,
                ) else Modifier,
            )
            .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xxs),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        if (numberLabel.isNotEmpty()) {
            Text(
                text = numberLabel.padStart(4),
                style = type.codeSmall,
                color = palette.ink3,
                maxLines = 1,
                softWrap = false,
            )
        }
        if (prefix.isNotEmpty()) {
            Text(
                text = prefix,
                style = type.codeSmall,
                color = lineColor,
                maxLines = 1,
                softWrap = false,
            )
        }
        Box(modifier = Modifier.weight(1f).horizontalScroll(rememberScrollState())) {
            Text(
                text = row.text.ifEmpty { " " },
                style = type.codeSmall,
                color = if (row.kind == FileLineKind.Info) palette.ink3 else palette.ink,
                maxLines = 1,
                softWrap = false,
            )
        }
        if (canComment) {
            JIcon(
                icon = PersonaIcons.add,
                contentDescription = stringResource(R.string.files_review_add_comment),
                size = Tokens.Size.markXS,
                tint = palette.accent,
            )
        }
    }
}

@Composable
private fun InlineReviewCommentCard(
    comment: ReviewLineComment,
    onEdit: () -> Unit,
    onDelete: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xs)
            .clip(PersonaTheme.shapes.controlShape)
            .background(palette.surface)
            .border(Tokens.Size.line, palette.accent, PersonaTheme.shapes.controlShape)
            .padding(Tokens.Space.m)
            .testTag("review-comment-card-${comment.id}"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            Text(
                text = stringResource(R.string.files_review_line_label, comment.line),
                style = type.micro,
                color = palette.accent,
                modifier = Modifier.weight(1f),
                maxLines = 1,
            )
            JButton(
                text = stringResource(R.string.files_editor_edit),
                onClick = onEdit,
                kind = JButtonKind.Quiet,
                size = JButtonSize.Small,
            )
            JButton(
                text = stringResource(R.string.files_review_delete_comment),
                onClick = onDelete,
                kind = JButtonKind.Destructive,
                size = JButtonSize.Small,
            )
        }
        if (comment.body.isNotBlank()) {
            Text(
                text = comment.body,
                style = type.callout,
                color = palette.ink,
            )
        }
        comment.suggestion?.takeIf(String::isNotBlank)?.let { suggestion ->
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(RoundedCornerShape(Tokens.Radius.badge))
                    .background(palette.sunken)
                    .padding(Tokens.Space.s),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
            ) {
                Text(
                    text = stringResource(R.string.files_review_suggestion_label),
                    style = type.micro,
                    color = palette.diffAdd,
                )
                Text(
                    text = suggestion,
                    style = type.codeSmall,
                    color = palette.ink,
                )
            }
        }
    }
}

@Composable
private fun ReviewCommentSheet(
    target: LineCommentEditorTarget,
    onSave: (body: String, suggestion: String?) -> Unit,
    onDismiss: () -> Unit,
) {
    var body by rememberSaveable(target.path, target.line, target.existing?.id) {
        mutableStateOf(target.existing?.body.orEmpty())
    }
    var includeSuggestion by rememberSaveable(target.path, target.line, target.existing?.id) {
        mutableStateOf(!target.existing?.suggestion.isNullOrBlank())
    }
    var suggestion by rememberSaveable(target.path, target.line, target.existing?.id) {
        mutableStateOf(
            target.existing?.suggestion
                ?: target.codeLine.removePrefix("+").removePrefix("-").removePrefix(" "),
        )
    }
    val canSave = body.trim().isNotEmpty() || (includeSuggestion && suggestion.trim().isNotEmpty())
    val sheetTitle = stringResource(
        if (target.existing != null) R.string.files_review_edit_comment_title else R.string.files_review_add_comment_title,
    )
    JSheet(
        onDismiss = onDismiss,
        modifier = Modifier.imePadding().testTag("review-comment-sheet"),
        title = sheetTitle,
    ) {
        Text(
            text = "${target.path}:${target.line}",
            style = PersonaTheme.type.codeSmall,
            color = PersonaTheme.palette.ink2,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
        if (target.codeLine.isNotBlank()) {
            Spacer(Modifier.height(Tokens.Space.xs))
            Box(
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(RoundedCornerShape(Tokens.Radius.badge))
                    .background(PersonaTheme.palette.sunken)
                    .padding(Tokens.Space.s),
            ) {
                Text(
                    text = target.codeLine,
                    style = PersonaTheme.type.codeSmall,
                    color = PersonaTheme.palette.ink,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
        Spacer(Modifier.height(Tokens.Space.m))
        JTextField(
            value = body,
            onValueChange = { body = it },
            modifier = Modifier.fillMaxWidth().testTag("review-comment-body-input"),
            label = stringResource(R.string.files_review_comment_label),
            placeholder = stringResource(R.string.files_review_comment_placeholder),
            minLines = 2,
            maxLines = 5,
            autofill = false,
        )
        Spacer(Modifier.height(Tokens.Space.xs))
        JSwitchRow(
            title = stringResource(R.string.files_review_suggest_change),
            checked = includeSuggestion,
            onCheckedChange = { includeSuggestion = it },
        )
        if (includeSuggestion) {
            Spacer(Modifier.height(Tokens.Space.xs))
            JTextField(
                value = suggestion,
                onValueChange = { suggestion = it },
                modifier = Modifier.fillMaxWidth().testTag("review-comment-suggestion-input"),
                label = stringResource(R.string.files_review_suggestion_label),
                minLines = 2,
                maxLines = 5,
                monospace = true,
                autofill = false,
            )
        }
        Spacer(Modifier.height(Tokens.Space.l))
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            JButton(
                text = stringResource(DesignR.string.designsystem_cancel),
                onClick = onDismiss,
                modifier = Modifier.weight(1f),
                kind = JButtonKind.Secondary,
            )
            JButton(
                text = stringResource(R.string.files_editor_save),
                onClick = { onSave(body, if (includeSuggestion) suggestion else null) },
                modifier = Modifier.weight(1f).testTag("review-comment-save"),
                kind = JButtonKind.Primary,
                enabled = canSave,
            )
        }
    }
}

@Composable
private fun ReviewDraftBar(
    commentCount: Int,
    summary: String,
    onSummaryChange: (String) -> Unit,
    canSubmit: Boolean,
    canInsertToDraft: Boolean,
    onClear: () -> Unit,
    onSubmit: () -> Unit,
) {
    val palette = PersonaTheme.palette
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .background(palette.surfaceOpaque)
            .padding(horizontal = Tokens.Space.page, vertical = Tokens.Space.s)
            .testTag("review-draft-bar"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        JTextField(
            value = summary,
            onValueChange = onSummaryChange,
            modifier = Modifier.fillMaxWidth().testTag("review-summary-input"),
            placeholder = stringResource(R.string.files_review_summary_placeholder),
            singleLine = true,
            autofill = false,
        )
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            if (commentCount > 0 || summary.isNotBlank()) {
                JButton(
                    text = stringResource(R.string.files_review_clear_action),
                    onClick = onClear,
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Small,
                )
            }
            Spacer(Modifier.weight(1f))
            val submitLabel = if (canInsertToDraft) {
                if (commentCount > 0) stringResource(R.string.files_review_insert_count, commentCount)
                else stringResource(R.string.files_review_insert_to_draft)
            } else {
                stringResource(R.string.files_review_copy)
            }
            JButton(
                text = submitLabel,
                onClick = onSubmit,
                modifier = Modifier.testTag("review-insert-draft"),
                kind = JButtonKind.Primary,
                size = JButtonSize.Small,
                icon = if (canInsertToDraft) PersonaIcons.insert else PersonaIcons.copy,
                enabled = canSubmit,
            )
        }
    }
}

private fun reviewErrorText(
    resources: android.content.res.Resources,
    code: String?,
    fallback: String?,
): Pair<String, String> = when (code) {
    "read_only" -> resources.getString(R.string.files_git_write_read_only_title) to
        resources.getString(R.string.files_git_write_read_only_detail)
    "hub_unsupported", "node_outdated" -> resources.getString(R.string.files_review_unsupported_title) to
        resources.getString(R.string.files_review_unsupported_detail)
    "no_checkpoint" -> resources.getString(R.string.files_review_no_checkpoint_title) to
        resources.getString(R.string.files_review_no_checkpoint_detail)
    "no_default_branch", "no_merge_base" -> resources.getString(R.string.files_review_no_branch_base_title) to
        resources.getString(R.string.files_review_no_branch_base_detail)
    "bad_base" -> resources.getString(R.string.files_review_bad_base_title) to
        resources.getString(R.string.files_review_bad_base_detail)
    "not_git" -> resources.getString(R.string.files_git_not_repo) to
        resources.getString(R.string.files_git_not_repo_message)
    else -> resources.getString(R.string.files_review_failed_title) to
        (fallback?.takeIf(String::isNotBlank) ?: resources.getString(R.string.files_error_connection))
}
