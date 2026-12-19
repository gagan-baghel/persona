package persona.feature.files

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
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
import androidx.compose.ui.platform.LocalUriHandler
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.style.TextOverflow
import persona.core.contracts.api.SessionGitCheck
import persona.core.contracts.api.SessionGitCheckState
import persona.core.contracts.api.SessionGitFile
import persona.core.contracts.api.SessionGitMergeMethod
import persona.core.contracts.api.SessionGitPrCreateRequest
import persona.core.contracts.api.SessionGitPrMergeRequest
import persona.core.contracts.api.SessionGitPullRequest
import persona.core.contracts.api.SessionGitPullRequestState
import persona.core.contracts.api.SessionGitPullRequestThread
import persona.core.contracts.api.SessionGitReviewDecision
import persona.core.contracts.api.SessionGitStashEntry
import persona.core.contracts.api.SessionGitStashOp
import persona.core.contracts.api.SessionGitStatus
import persona.core.contracts.api.SessionGitWriteErrorCode
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JAction
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JDialog
import persona.core.designsystem.JEmptyState
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIcon
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JListPage
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRow
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JSegment
import persona.core.designsystem.JSegmented
import persona.core.designsystem.JSpinner
import persona.core.designsystem.JSwitchRow
import persona.core.designsystem.JTag
import persona.core.designsystem.JTextButton
import persona.core.designsystem.JTextField
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.Tone
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.icons.PhIcons
import persona.core.designsystem.rememberCopy
import persona.core.designsystem.stableAlpha
import java.time.Instant
import persona.core.designsystem.R as DesignR

/** Dialog explaining a Git write/PR refusal (403, old hub/node, or 409 with conflicting file list). */
@Composable
internal fun GitWriteRefusalDialog(
    refusal: GitWriteRefusal,
    onDismiss: () -> Unit,
) {
    val resources = LocalResources.current
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val title = gitWriteRefusalTitle(resources, refusal)
    val explanation = when (refusal.kind) {
        GitWriteRefusalKind.READ_ONLY_403 -> stringResource(R.string.files_git_write_read_only_detail)
        GitWriteRefusalKind.HUB_UNSUPPORTED -> stringResource(R.string.files_git_write_hub_unsupported_detail)
        GitWriteRefusalKind.NODE_OUTDATED -> stringResource(R.string.files_git_write_node_outdated_detail)
        else -> null
    }
    JDialog(
        onDismiss = onDismiss,
        title = title,
        text = explanation,
        confirm = stringResource(android.R.string.ok) to onDismiss,
        dismiss = null,
    ) {
        Column(
            modifier = Modifier.fillMaxWidth().testTag("git-write-refusal-dialog"),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            if (refusal.files.isNotEmpty()) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(max = Tokens.Size.box150)
                        .clip(PersonaTheme.shapes.controlShape)
                        .background(palette.sunken)
                        .verticalScroll(rememberScrollState())
                        .padding(Tokens.Space.m),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    refusal.files.forEach { filePath ->
                        Text(
                            text = filePath,
                            style = type.codeSmall,
                            color = palette.ink,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
            }
            if (refusal.detail.isNotBlank()) {
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(max = Tokens.Size.box150)
                        .clip(PersonaTheme.shapes.controlShape)
                        .background(palette.sunken)
                        .verticalScroll(rememberScrollState())
                        .padding(Tokens.Space.m),
                ) {
                    Text(
                        text = refusal.detail,
                        style = type.codeSmall,
                        color = palette.ink2,
                    )
                }
            }
        }
    }
}

/** Per-file stage/unstage tri-state toggle placed beside a changed file row. */
@Composable
internal fun GitStageToggle(
    file: SessionGitFile,
    busy: Boolean,
    thisBusy: Boolean,
    onToggle: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val stage = file.stageState
    val label = stringResource(
        if (stage == GitStageState.ALL) R.string.files_git_unstage_file else R.string.files_git_stage_file,
        file.path,
    )
    val filled = stage != GitStageState.NONE
    val borderColor = if (filled) palette.accent else palette.ink3
    val fillColor = if (filled) palette.accent else palette.surface
    Box(
        modifier = Modifier
            .size(Tokens.MinTouch.android)
            .clip(PersonaTheme.shapes.controlShape)
            .clickable(enabled = !busy, role = Role.Checkbox, onClick = onToggle)
            .semantics { contentDescription = label }
            .stableAlpha(if (!busy || thisBusy) 1f else 0.45f)
            .testTag("git-stage-${file.path}"),
        contentAlignment = Alignment.Center,
    ) {
        val badgeShape = RoundedCornerShape(Tokens.Radius.badge)
        Box(
            modifier = Modifier
                .size(Tokens.Size.iconXS)
                .clip(badgeShape)
                .background(fillColor)
                .border(Tokens.Size.line, borderColor, badgeShape),
            contentAlignment = Alignment.Center,
        ) {
            when {
                thisBusy -> JSpinner(
                    modifier = Modifier.size(Tokens.Size.markXS),
                    color = if (filled) palette.onAccent else palette.accent,
                )
                stage == GitStageState.ALL -> JIcon(
                    icon = PersonaIcons.done,
                    contentDescription = null,
                    size = Tokens.Size.markXS,
                    tint = palette.onAccent,
                    decorative = true,
                )
                stage == GitStageState.PARTIAL -> JIcon(
                    icon = PersonaIcons.notChecked,
                    contentDescription = null,
                    size = Tokens.Size.markXS,
                    tint = palette.onAccent,
                    decorative = true,
                )
            }
        }
    }
}

/** Commit composer under the changes list: commits only staged files, guards empty messages and detached HEAD. */
@Composable
internal fun GitCommitCard(
    git: SessionGitStatus,
    busyKey: String?,
    onCommit: (String, onDone: () -> Unit) -> Unit,
) {
    var message by rememberSaveable(git.root) { mutableStateOf("") }
    val staged = git.stagedCount
    val detached = git.branch.isNullOrBlank()
    val committing = busyKey == "commit"
    val canCommit = !detached && staged > 0 && message.trim().isNotEmpty() && busyKey == null
    val statusText = when {
        detached -> stringResource(R.string.files_git_detached_no_commit)
        staged > 0 -> pluralStringResource(R.plurals.files_git_staged_count, staged, staged)
        else -> stringResource(R.string.files_git_nothing_staged)
    }
    JCard(Modifier.testTag("git-commit-card")) {
        JTextField(
            value = message,
            onValueChange = { message = it },
            modifier = Modifier.fillMaxWidth().testTag("git-commit-input"),
            placeholder = stringResource(R.string.files_git_commit_placeholder),
            label = stringResource(R.string.files_git_commit_label),
            minLines = 2,
            maxLines = 4,
            enabled = busyKey == null,
            autofill = false,
        )
        Spacer(Modifier.height(Tokens.Space.s))
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            Text(
                text = statusText,
                style = PersonaTheme.type.caption,
                color = PersonaTheme.palette.ink2,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            JButton(
                text = stringResource(R.string.files_git_commit_action),
                onClick = {
                    if (canCommit) {
                        onCommit(message) { message = "" }
                    }
                },
                modifier = Modifier.testTag("git-commit-submit"),
                kind = JButtonKind.Primary,
                size = JButtonSize.Small,
                icon = PersonaIcons.done,
                enabled = canCommit,
                loading = committing,
            )
        }
    }
}

/** The button and the workspace menu share the same push confirmation. */
@Composable
internal fun gitPushAction(
    git: SessionGitStatus,
    busyKey: String?,
    onConfirmPush: (setUpstream: Boolean) -> Unit,
): JAction? {
    if (!git.canPush) return null
    val branch = git.branch ?: return null
    val fresh = git.upstream.isNullOrBlank()
    var confirming by remember { mutableStateOf(false) }
    if (confirming) {
        val body = when {
            fresh -> stringResource(R.string.files_git_push_new_confirm, branch)
            git.gone -> stringResource(R.string.files_git_push_gone_confirm, branch, git.upstream.orEmpty())
            else -> pluralStringResource(R.plurals.files_git_push_confirm, git.ahead, git.ahead, git.upstream.orEmpty())
        }
        JDialog(
            onDismiss = { confirming = false },
            title = stringResource(R.string.files_git_push_title),
            text = "$body\n\n${stringResource(R.string.files_git_push_never_force)}",
            confirm = stringResource(R.string.files_git_push) to {
                confirming = false
                onConfirmPush(fresh)
            },
        )
    }
    return JAction(stringResource(R.string.files_git_push), PersonaIcons.send, enabled = busyKey == null) {
        confirming = true
    }
}

/** Card showing the current branch's pull request status, or a create-PR entry when pushed. */
@Composable
internal fun GitPullRequestCard(
    git: SessionGitStatus,
    state: FilesState,
    onOpenPr: () -> Unit,
    onCreatePr: () -> Unit,
    onReloadPr: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val quietCodes = setOf(
        SessionGitWriteErrorCode.GIT_NOT_GITHUB,
        SessionGitWriteErrorCode.GIT_DETACHED,
        SessionGitWriteErrorCode.GIT_NOT_REPO,
    )
    if (state.prError != null) {
        if (state.prErrorCode in quietCodes) return
        val hint = when (state.prErrorCode) {
            SessionGitWriteErrorCode.NO_GH -> stringResource(R.string.files_git_pr_no_gh)
            SessionGitWriteErrorCode.NOT_SIGNED_IN -> stringResource(R.string.files_git_pr_not_signed_in)
            else -> stringResource(R.string.files_git_pr_read_failed)
        }
        JGroupItem(GroupPosition.Single) {
            JRow(
                title = hint,
                subtitle = state.prError,
                leadingIcon = PersonaIcons.pullRequest,
                trailing = {
                    JIconButton(
                        icon = PersonaIcons.retry,
                        contentDescription = stringResource(R.string.files_refresh),
                        onClick = onReloadPr,
                        enabled = !state.prLoading,
                    )
                },
            )
        }
        return
    }
    val answer = state.prAnswer
    if (answer == null) {
        if (state.prLoading) {
            JGroupItem(GroupPosition.Single) {
                JRow(
                    title = stringResource(R.string.files_git_pr_loading),
                    leadingIcon = PersonaIcons.pullRequest,
                    trailing = { JSpinner(modifier = Modifier.size(Tokens.Size.markS)) },
                )
            }
        }
        return
    }
    val pr = answer.pr
    if (pr == null) {
        val canCreate = git.canCreatePullRequest && state.gitWriteBusy == null
        JGroupItem(GroupPosition.Single) {
            JRow(
                title = stringResource(
                    if (git.canCreatePullRequest) R.string.files_git_pr_none else R.string.files_git_pr_push_first,
                ),
                leadingIcon = PersonaIcons.pullRequest,
                trailing = {
                    JButton(
                        text = stringResource(R.string.files_git_pr_create),
                        onClick = onCreatePr,
                        modifier = Modifier.testTag("git-pr-create-button"),
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Small,
                        enabled = canCreate,
                    )
                },
            )
        }
        return
    }
    JGroupItem(GroupPosition.Single) {
        JRow(
            onClick = onOpenPr,
            modifier = Modifier.testTag("git-pr-card"),
            trailing = {
                if (state.prLoading) JSpinner(modifier = Modifier.size(Tokens.Size.markS))
                else JIcon(PersonaIcons.disclosure, null, size = Tokens.Size.markS, tint = palette.ink3, decorative = true)
            },
        ) {
            JIcon(PersonaIcons.pullRequest, null, tint = palette.ink2, decorative = true)
            Spacer(Modifier.width(Tokens.Space.l))
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
                Text(
                    text = "#${pr.number} ${pr.title}",
                    style = type.body,
                    color = palette.ink,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                Row(
                    modifier = Modifier.horizontalScroll(rememberScrollState()),
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    PrStateTag(pr)
                    if (pr.checks.isNotEmpty()) PrChecksSummary(pr.checks)
                    if (pr.threads.isNotEmpty()) {
                        JTag(
                            text = pluralStringResource(R.plurals.files_git_pr_threads_open, pr.threads.size, pr.threads.size),
                            status = Status.Working,
                        )
                    }
                }
            }
        }
    }
}

@Composable
private fun PrStateTag(pr: SessionGitPullRequest) {
    val (label, status) = when {
        pr.state == SessionGitPullRequestState.MERGED -> stringResource(R.string.files_git_pr_state_merged) to Status.Unread
        pr.state == SessionGitPullRequestState.CLOSED -> stringResource(R.string.files_git_pr_state_closed) to Status.NeedsYou
        pr.draft -> stringResource(R.string.files_git_pr_state_draft) to Status.Unknown
        pr.state == SessionGitPullRequestState.OPEN -> stringResource(R.string.files_git_pr_state_open) to Status.Unread
        else -> stringResource(R.string.files_git_pr_state_unknown) to Status.Unknown
    }
    JTag(label, status = status)
}

@Composable
private fun PrChecksSummary(checks: List<SessionGitCheck>) {
    val failed = checks.count { it.state == SessionGitCheckState.FAIL }
    val pending = checks.count { it.state == SessionGitCheckState.PENDING }
    val passed = checks.count { it.state == SessionGitCheckState.PASS }
    if (failed > 0) JTag(stringResource(R.string.files_git_pr_checks_failed, failed), status = Status.NeedsYou)
    if (pending > 0) JTag(stringResource(R.string.files_git_pr_checks_pending, pending), status = Status.Working)
    if (passed > 0) JTag(stringResource(R.string.files_git_pr_checks_passed, passed), status = Status.Unread)
}

/** Branches subpage: search/filter, switch to local or remote branch, or create a new branch. */
@Composable
internal fun GitBranchesPage(
    state: FilesState,
    controller: FilesController,
    back: () -> Unit,
) {
    val feedback = LocalAppFeedback.current
    val resources = LocalResources.current
    var query by rememberSaveable { mutableStateOf("") }
    var pendingSwitch by remember { mutableStateOf<Triple<String, Boolean, String>?>(null) }
    val git = state.git
    val branches = state.branches?.branches
    val trimmed = query.trim()
    val shown = remember(branches, trimmed) {
        branches.orEmpty().filter { trimmed.isEmpty() || it.name.contains(trimmed, ignoreCase = true) }
    }
    val localExists = branches.orEmpty().any { !it.remote && it.name == trimmed }
    val canCreate = isValidBranchName(trimmed) && !localExists
    val dirtyCount = git?.files?.size ?: 0
    val now = remember { Instant.now() }

    val executeSwitch: (String, Boolean) -> Unit = { branchName, create ->
        controller.switchToBranch(branchName, create = create) {
            val msg = resources.getString(
                if (create) R.string.files_git_branch_created else R.string.files_git_branch_switched,
                branchName,
            )
            feedback?.notice(msg, FeedbackStyle.Success)
            back()
        }
    }
    val requestSwitch: (String, Boolean) -> Unit = { branchName, create ->
        if (dirtyCount > 0) {
            pendingSwitch = Triple(branchName, create, if (create) "create" else "switch")
        } else {
            executeSwitch(branchName, create)
        }
    }

    JListPage(
        title = stringResource(R.string.files_git_branches),
        subtitle = git?.branch ?: stringResource(R.string.files_git_detached),
        onBack = back,
        actions = {
            JIconButton(
                icon = PersonaIcons.retry,
                contentDescription = stringResource(R.string.files_refresh),
                onClick = controller::loadBranches,
                enabled = !state.branchesLoading && state.gitWriteBusy == null,
            )
        },
    ) {
        item("search") {
            JTextField(
                value = query,
                onValueChange = { query = it },
                modifier = Modifier.fillMaxWidth().testTag("git-branch-search"),
                placeholder = stringResource(R.string.files_git_branch_search),
                leading = PersonaIcons.search,
                singleLine = true,
                autofill = false,
                keyboardOptions = KeyboardOptions(
                    capitalization = KeyboardCapitalization.None,
                    autoCorrectEnabled = false,
                    imeAction = ImeAction.Done,
                ),
                keyboardActions = KeyboardActions(onDone = { if (canCreate) requestSwitch(trimmed, true) }),
            )
        }
        if (canCreate) {
            item("create") {
                Spacer(Modifier.height(Tokens.Space.s))
                JGroupItem(GroupPosition.Single) {
                    JRow(
                        title = stringResource(R.string.files_git_branch_create, trimmed),
                        leadingIcon = PersonaIcons.add,
                        onClick = if (state.gitWriteBusy == null) ({ requestSwitch(trimmed, true) }) else null,
                        modifier = Modifier.testTag("git-branch-create-row"),
                        trailing = {
                            if (state.gitWriteBusy == "switch:create:$trimmed") {
                                JSpinner(modifier = Modifier.size(Tokens.Size.markS))
                            }
                        },
                    )
                }
            }
        }
        when {
            branches == null && state.branchesError != null -> item("error") {
                RetryState(
                    stringResource(R.string.files_git_branches_failed),
                    state.branchesError,
                    controller::loadBranches,
                )
            }
            branches == null -> item("loading") { Loading() }
            shown.isEmpty() -> item("empty") {
                JEmptyState(
                    stringResource(R.string.files_git_no_branches),
                    stringResource(R.string.files_git_branch_search),
                )
            }
            else -> {
                item("header") {
                    JSectionHeader(stringResource(R.string.files_git_branches), count = shown.size)
                }
                itemsIndexed(shown, key = { _, b -> "${if (b.remote) "r:" else "l:"}${b.name}" }) { index, b ->
                    val targetName = if (b.remote) b.name.substringAfter('/', b.name) else b.name
                    val rowBusy = state.gitWriteBusy == "switch:$targetName"
                    val subtitle = listOfNotNull(
                        b.subject.takeIf(String::isNotBlank),
                        fileDate(resources, b.date, now),
                    ).joinToString(" · ")
                    JGroupItem(GroupPosition.of(index, shown.size)) {
                        JRow(
                            title = b.name,
                            subtitle = subtitle.ifBlank { null },
                            leadingIcon = PersonaIcons.gitBranch,
                            onClick = if (!b.current && state.gitWriteBusy == null) ({ requestSwitch(targetName, false) }) else null,
                            modifier = Modifier.testTag("git-branch-row-${b.name}"),
                            trailing = {
                                when {
                                    b.current -> JTag(stringResource(R.string.files_git_branch_current), status = Status.Unread)
                                    rowBusy -> JSpinner(modifier = Modifier.size(Tokens.Size.markS))
                                    b.remote -> JTag(stringResource(R.string.files_git_branch_remote))
                                }
                            },
                        )
                    }
                }
            }
        }
    }

    pendingSwitch?.let { (branchName, create, _) ->
        JDialog(
            onDismiss = { pendingSwitch = null },
            title = stringResource(
                if (create) R.string.files_git_branch_create_title else R.string.files_git_branch_switch_title,
                branchName,
            ),
            text = pluralStringResource(R.plurals.files_git_switch_dirty_confirm, dirtyCount, dirtyCount),
            confirm = stringResource(if (create) R.string.files_new_create else R.string.files_git_branch_switch_action) to {
                pendingSwitch = null
                executeSwitch(branchName, create)
            },
        )
    }

    state.gitWriteRefusal?.let { refusal ->
        GitWriteRefusalDialog(refusal, controller::dismissGitWriteRefusal)
    }
}

/** Stashes subpage: push uncommitted changes, list stashes, apply/pop/drop (drop requires confirmation). */
@Composable
internal fun GitStashesPage(
    state: FilesState,
    controller: FilesController,
    back: () -> Unit,
) {
    val feedback = LocalAppFeedback.current
    val resources = LocalResources.current
    val git = state.git
    var message by rememberSaveable { mutableStateOf("") }
    var includeUntracked by rememberSaveable { mutableStateOf(true) }
    var dropping by remember { mutableStateOf<SessionGitStashEntry?>(null) }
    val now = remember { Instant.now() }
    val stashes = state.stashes
    val hasChanges = git?.files?.isNotEmpty() == true

    JListPage(
        title = stringResource(R.string.files_git_stashes_title),
        subtitle = git?.branch ?: stringResource(R.string.files_git_detached),
        onBack = back,
        actions = {
            JIconButton(
                icon = PersonaIcons.retry,
                contentDescription = stringResource(R.string.files_refresh),
                onClick = controller::loadStashes,
                enabled = state.gitWriteBusy == null,
            )
        },
    ) {
        item("push-card") {
            JCard(Modifier.testTag("git-stash-push-card")) {
                JTextField(
                    value = message,
                    onValueChange = { message = it },
                    modifier = Modifier.fillMaxWidth().testTag("git-stash-message"),
                    placeholder = stringResource(R.string.files_git_stash_message_placeholder),
                    singleLine = true,
                    enabled = state.gitWriteBusy == null,
                    autofill = false,
                )
                Spacer(Modifier.height(Tokens.Space.xs))
                JSwitchRow(
                    title = stringResource(R.string.files_git_stash_untracked),
                    checked = includeUntracked,
                    onCheckedChange = { includeUntracked = it },
                    enabled = state.gitWriteBusy == null,
                )
                Spacer(Modifier.height(Tokens.Space.s))
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.End,
                ) {
                    JButton(
                        text = stringResource(R.string.files_git_stash_push),
                        onClick = {
                            controller.pushStash(message, includeUntracked) {
                                message = ""
                                feedback?.notice(resources.getString(R.string.files_git_stashed), FeedbackStyle.Success)
                            }
                        },
                        modifier = Modifier.testTag("git-stash-push-submit"),
                        kind = JButtonKind.Primary,
                        size = JButtonSize.Small,
                        icon = PersonaIcons.archive,
                        enabled = state.gitWriteBusy == null && hasChanges,
                        loading = state.gitWriteBusy == "stash:push",
                    )
                }
            }
        }
        item("list-header") {
            JSectionHeader(stringResource(R.string.files_git_stash_list), count = stashes?.size)
        }
        if (stashes != null && stashes.any { !it.hasIdentity }) {
            item("legacy-warning") {
                JNotice(text = stringResource(R.string.files_git_stash_old_node), icon = PersonaIcons.info)
            }
        }
        when {
            stashes == null && state.stashesLoading -> item("loading") { Loading() }
            stashes == null && state.stashesError != null -> item("error") {
                RetryState(stringResource(R.string.files_git_stashes_failed), state.stashesError, controller::loadStashes)
            }
            stashes.isNullOrEmpty() -> item("empty") {
                JEmptyState(
                    stringResource(R.string.files_git_no_stashes),
                    stringResource(R.string.files_git_no_stashes_message),
                )
            }
            else -> {
                itemsIndexed(stashes, key = { _, e -> "${e.oid ?: "legacy"}:${e.index}" }) { index, entry ->
                    val canMutate = state.gitWriteBusy == null && entry.hasIdentity
                    val subtitle = listOfNotNull(
                        "stash@{${entry.index}}",
                        fileDate(resources, entry.date, now),
                    ).joinToString(" · ")
                    JGroupItem(GroupPosition.of(index, stashes.size)) {
                        Column(
                            modifier = Modifier
                                .fillMaxWidth()
                                .padding(horizontal = Tokens.Space.l, vertical = Tokens.Space.m)
                                .testTag("git-stash-row-${entry.index}"),
                            verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                        ) {
                            Text(
                                text = entry.message.ifBlank { "stash@{${entry.index}}" },
                                style = PersonaTheme.type.body,
                                color = PersonaTheme.palette.ink,
                                maxLines = 2,
                                overflow = TextOverflow.Ellipsis,
                            )
                            Text(
                                text = subtitle,
                                style = PersonaTheme.type.caption,
                                color = PersonaTheme.palette.ink2,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                            Row(
                                modifier = Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()),
                                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                            ) {
                                JButton(
                                    text = stringResource(R.string.files_git_stash_apply),
                                    onClick = {
                                        controller.mutateStash(SessionGitStashOp.APPLY, entry) {
                                            feedback?.notice(resources.getString(R.string.files_git_stash_applied), FeedbackStyle.Success)
                                        }
                                    },
                                    kind = JButtonKind.Secondary,
                                    size = JButtonSize.Small,
                                    enabled = canMutate,
                                    loading = state.gitWriteBusy == "stash:apply:${entry.index}",
                                )
                                JButton(
                                    text = stringResource(R.string.files_git_stash_pop),
                                    onClick = {
                                        controller.mutateStash(SessionGitStashOp.POP, entry) {
                                            feedback?.notice(resources.getString(R.string.files_git_stash_popped), FeedbackStyle.Success)
                                        }
                                    },
                                    kind = JButtonKind.Secondary,
                                    size = JButtonSize.Small,
                                    enabled = canMutate,
                                    loading = state.gitWriteBusy == "stash:pop:${entry.index}",
                                )
                                JButton(
                                    text = stringResource(R.string.files_git_stash_drop),
                                    onClick = { dropping = entry },
                                    modifier = Modifier.testTag("git-stash-drop-${entry.index}"),
                                    kind = JButtonKind.Destructive,
                                    size = JButtonSize.Small,
                                    icon = PersonaIcons.delete,
                                    enabled = canMutate,
                                    loading = state.gitWriteBusy == "stash:drop:${entry.index}",
                                )
                            }
                        }
                    }
                }
            }
        }
    }

    dropping?.let { entry ->
        JDialog(
            onDismiss = { dropping = null },
            title = stringResource(R.string.files_git_stash_drop_title),
            text = stringResource(
                R.string.files_git_stash_drop_confirm,
                entry.message.ifBlank { "stash@{${entry.index}}" },
            ),
            confirm = stringResource(R.string.files_git_stash_drop) to {
                dropping = null
                controller.mutateStash(SessionGitStashOp.DROP, entry) {
                    feedback?.notice(resources.getString(R.string.files_git_stash_dropped), FeedbackStyle.Success)
                }
            },
            destructive = true,
        )
    }

    state.gitWriteRefusal?.let { refusal ->
        GitWriteRefusalDialog(refusal, controller::dismissGitWriteRefusal)
    }
}

/** Pull Request detail page: status, checks, unresolved threads (injectable into chat draft), and confirmed merge. */
@Composable
internal fun GitPullRequestDetailPage(
    state: FilesState,
    controller: FilesController,
    onInsertReviewText: ((String) -> Unit)?,
    back: () -> Unit,
) {
    val uriHandler = LocalUriHandler.current
    val copy = rememberCopy()
    val feedback = LocalAppFeedback.current
    val resources = LocalResources.current
    val pr = state.prAnswer?.pr
    var method by rememberSaveable { mutableStateOf(SessionGitMergeMethod.SQUASH) }
    var confirmingMerge by remember { mutableStateOf<String?>(null) }
    val now = remember { Instant.now() }

    JListPage(
        title = if (pr != null) "#${pr.number}" else stringResource(R.string.files_git_pr_title),
        subtitle = if (pr != null) "${pr.head} → ${pr.base}" else state.git?.branch,
        onBack = back,
        actions = {
            if (pr != null && pr.url.isNotBlank()) {
                JIconButton(
                    icon = PersonaIcons.link,
                    contentDescription = stringResource(R.string.files_git_pr_open_remote),
                    onClick = { val _ = runCatching { uriHandler.openUri(pr.url) } },
                )
            }
            JIconButton(
                icon = PersonaIcons.retry,
                contentDescription = stringResource(R.string.files_refresh),
                onClick = { controller.loadPullRequest(force = true) },
                enabled = !state.prLoading && state.gitWriteBusy == null,
            )
        },
    ) {
        when {
            pr == null && state.prLoading -> item("loading") { Loading() }
            pr == null -> item("empty") {
                JEmptyState(
                    stringResource(R.string.files_git_pr_none),
                    state.prError ?: stringResource(R.string.files_git_pr_push_first),
                )
            }
            else -> {
                item("summary") {
                    JCard(Modifier.testTag("git-pr-detail-card")) {
                        Text(
                            text = pr.title,
                            style = PersonaTheme.type.headline,
                            color = PersonaTheme.palette.ink,
                        )
                        Spacer(Modifier.height(Tokens.Space.s))
                        Row(
                            modifier = Modifier.horizontalScroll(rememberScrollState()),
                            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            PrStateTag(pr)
                            pr.review?.let { decision ->
                                val reviewLabel = when (decision) {
                                    SessionGitReviewDecision.APPROVED -> stringResource(R.string.files_git_pr_review_approved)
                                    SessionGitReviewDecision.CHANGES_REQUESTED -> stringResource(R.string.files_git_pr_review_changes_requested)
                                    SessionGitReviewDecision.REVIEW_REQUIRED -> stringResource(R.string.files_git_pr_review_required)
                                    SessionGitReviewDecision.UNKNOWN -> decision.wire
                                }
                                JTag(reviewLabel, status = if (decision == SessionGitReviewDecision.APPROVED) Status.Unread else Status.Working)
                            }
                            if (pr.autoMerge && pr.state == SessionGitPullRequestState.OPEN) {
                                JTag(stringResource(R.string.files_git_pr_auto_on), status = Status.Waiting)
                            }
                        }
                    }
                }
                if (pr.checks.isNotEmpty()) {
                    item("checks-header") {
                        JSectionHeader(stringResource(R.string.files_git_pr_checks), count = pr.checks.size)
                    }
                    itemsIndexed(pr.checks, key = { idx, c -> "chk:$idx:${c.name}" }) { index, check ->
                        val (checkLabel, checkStatus) = when (check.state) {
                            SessionGitCheckState.PASS -> stringResource(R.string.files_git_pr_check_pass) to Status.Unread
                            SessionGitCheckState.FAIL -> stringResource(R.string.files_git_pr_check_fail) to Status.NeedsYou
                            SessionGitCheckState.PENDING -> stringResource(R.string.files_git_pr_check_pending) to Status.Working
                            SessionGitCheckState.SKIPPED -> stringResource(R.string.files_git_pr_check_skipped) to Status.Unknown
                            SessionGitCheckState.UNKNOWN -> stringResource(R.string.files_git_pr_state_unknown) to Status.Unknown
                        }
                        JGroupItem(GroupPosition.of(index, pr.checks.size)) {
                            JRow(
                                title = check.name,
                                onClick = check.url?.takeIf(String::isNotBlank)?.let { url ->
                                    { val _ = runCatching { uriHandler.openUri(url) } }
                                },
                                trailing = { JTag(checkLabel, status = checkStatus) },
                            )
                        }
                    }
                }
                item("threads-header") {
                    JSectionHeader(stringResource(R.string.files_git_pr_threads), count = pr.threads.size)
                }
                if (pr.threads.isEmpty()) {
                    item("no-threads") {
                        Notice(stringResource(R.string.files_git_pr_no_threads), padded = false)
                    }
                } else {
                    itemsIndexed(pr.threads, key = { idx, th -> "th:$idx:${th.path}:${th.line ?: 0}" }) { index, thread ->
                        PrThreadItem(
                            position = GroupPosition.of(index, pr.threads.size),
                            thread = thread,
                            now = now,
                            canInsert = onInsertReviewText != null,
                            onSendToDraft = {
                                val text = formatPrThreadDraft(pr, thread)
                                if (onInsertReviewText != null) {
                                    onInsertReviewText(text)
                                } else {
                                    copy(text, resources.getString(R.string.files_review_copied))
                                }
                            },
                        )
                    }
                }
                if (pr.state == SessionGitPullRequestState.OPEN) {
                    item("merge-header") {
                        JSectionHeader(stringResource(R.string.files_git_pr_merge_section))
                    }
                    item("merge-box") {
                        val ready = pr.mergeReadiness
                        val methods = listOf(
                            SessionGitMergeMethod.SQUASH to stringResource(R.string.files_git_pr_method_squash),
                            SessionGitMergeMethod.MERGE to stringResource(R.string.files_git_pr_method_merge),
                            SessionGitMergeMethod.REBASE to stringResource(R.string.files_git_pr_method_rebase),
                        )
                        JCard(Modifier.testTag("git-pr-merge-card")) {
                            if (ready == GitPrMergeReadiness.NOT_READY) {
                                Text(
                                    text = stringResource(R.string.files_git_pr_draft_no_merge),
                                    style = PersonaTheme.type.callout,
                                    color = PersonaTheme.palette.ink2,
                                )
                            } else {
                                JSegmented(
                                    options = methods.map { JSegment(it.second) },
                                    selected = methods.indexOfFirst { it.first == method }.coerceAtLeast(0),
                                    onSelect = { idx -> method = methods[idx].first },
                                    compact = true,
                                )
                                Spacer(Modifier.height(Tokens.Space.s))
                                val readinessText = when (ready) {
                                    GitPrMergeReadiness.CONFLICT -> stringResource(R.string.files_git_pr_conflict, pr.base)
                                    GitPrMergeReadiness.LATER -> stringResource(
                                        if (pr.autoMerge) R.string.files_git_pr_auto_waiting else R.string.files_git_pr_not_ready,
                                    )
                                    GitPrMergeReadiness.NOW -> stringResource(R.string.files_git_pr_ready, pr.base)
                                    GitPrMergeReadiness.NOT_READY -> ""
                                }
                                Text(readinessText, style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2)
                                Spacer(Modifier.height(Tokens.Space.m))
                                Row(
                                    modifier = Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()),
                                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                                ) {
                                    if (pr.autoMerge) {
                                        JButton(
                                            text = stringResource(R.string.files_git_pr_auto_off),
                                            onClick = { confirmingMerge = "auto_off" },
                                            kind = JButtonKind.Secondary,
                                            size = JButtonSize.Small,
                                            enabled = state.gitWriteBusy == null,
                                            loading = state.gitWriteBusy == "pr:auto_off",
                                        )
                                    } else if (ready != GitPrMergeReadiness.NOW) {
                                        JButton(
                                            text = stringResource(R.string.files_git_pr_auto),
                                            onClick = { confirmingMerge = "auto" },
                                            kind = JButtonKind.Secondary,
                                            size = JButtonSize.Small,
                                            enabled = state.gitWriteBusy == null,
                                            loading = state.gitWriteBusy == "pr:auto",
                                        )
                                    }
                                    if (ready == GitPrMergeReadiness.NOW) {
                                        JButton(
                                            text = stringResource(R.string.files_git_pr_merge),
                                            onClick = { confirmingMerge = "merge" },
                                            modifier = Modifier.testTag("git-pr-merge-button"),
                                            kind = JButtonKind.Primary,
                                            size = JButtonSize.Small,
                                            icon = PersonaIcons.done,
                                            enabled = state.gitWriteBusy == null,
                                            loading = state.gitWriteBusy == "pr:merge",
                                        )
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }

    if (pr != null && confirmingMerge != null) {
        val action = confirmingMerge!!
        val methodLabel = when (method) {
            SessionGitMergeMethod.SQUASH -> stringResource(R.string.files_git_pr_method_squash)
            SessionGitMergeMethod.MERGE -> stringResource(R.string.files_git_pr_method_merge)
            SessionGitMergeMethod.REBASE -> stringResource(R.string.files_git_pr_method_rebase)
            SessionGitMergeMethod.UNKNOWN -> method.wire
        }
        val dialogTitle = when (action) {
            "auto_off" -> stringResource(R.string.files_git_pr_auto_off_title)
            "auto" -> stringResource(R.string.files_git_pr_auto_title)
            else -> stringResource(R.string.files_git_pr_merge_title, pr.number)
        }
        val dialogText = when (action) {
            "auto_off" -> stringResource(R.string.files_git_pr_auto_off_confirm)
            "auto" -> stringResource(R.string.files_git_pr_auto_confirm, pr.base, methodLabel)
            else -> stringResource(R.string.files_git_pr_merge_confirm, pr.number, pr.base, methodLabel)
        }
        val confirmLabel = when (action) {
            "auto_off" -> stringResource(R.string.files_git_pr_auto_off)
            "auto" -> stringResource(R.string.files_git_pr_auto)
            else -> stringResource(R.string.files_git_pr_merge)
        }
        JDialog(
            onDismiss = { confirmingMerge = null },
            title = dialogTitle,
            text = dialogText,
            confirm = confirmLabel to {
                confirmingMerge = null
                val request = when (action) {
                    "auto_off" -> SessionGitPrMergeRequest(number = pr.number, autoOff = true)
                    "auto" -> SessionGitPrMergeRequest(number = pr.number, method = method, auto = true)
                    else -> SessionGitPrMergeRequest(number = pr.number, method = method)
                }
                val doneMsg = when (action) {
                    "auto_off" -> resources.getString(R.string.files_git_pr_auto_cleared)
                    "auto" -> resources.getString(R.string.files_git_pr_auto_set)
                    else -> resources.getString(R.string.files_git_pr_merged, pr.number)
                }
                controller.mergePullRequest(request) {
                    feedback?.notice(doneMsg, FeedbackStyle.Success)
                }
            },
        )
    }

    state.gitWriteRefusal?.let { refusal ->
        GitWriteRefusalDialog(refusal, controller::dismissGitWriteRefusal)
    }
}

@Composable
private fun PrThreadItem(
    position: GroupPosition,
    thread: SessionGitPullRequestThread,
    now: Instant,
    canInsert: Boolean,
    onSendToDraft: () -> Unit,
) {
    val resources = LocalResources.current
    val lineNumber = thread.line
    val where = if (lineNumber != null && lineNumber > 0) "${thread.path}:$lineNumber" else thread.path
    JGroupItem(position) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = Tokens.Space.l, vertical = Tokens.Space.m),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                Text(
                    text = where,
                    style = PersonaTheme.type.codeSmall,
                    color = PersonaTheme.palette.ink2,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
                if (thread.outdated) {
                    JTag(stringResource(R.string.files_git_pr_outdated))
                }
            }
            thread.comments.forEach { comment ->
                Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs)) {
                    val meta = listOfNotNull(
                        comment.author.takeIf(String::isNotBlank)?.let { "@$it" },
                        fileDate(resources, comment.at, now),
                    ).joinToString(" · ")
                    if (meta.isNotEmpty()) {
                        Text(meta, style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2)
                    }
                    Text(comment.body.trim(), style = PersonaTheme.type.callout, color = PersonaTheme.palette.ink)
                }
            }
            Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
                JButton(
                    text = stringResource(
                        if (canInsert) R.string.files_review_insert_to_draft else R.string.files_review_copy,
                    ),
                    onClick = onSendToDraft,
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Small,
                    icon = if (canInsert) PersonaIcons.insert else PersonaIcons.copy,
                )
            }
        }
    }
}

/** Create pull request subpage for the current pushed branch. */
@Composable
internal fun GitPullRequestCreatePage(
    state: FilesState,
    controller: FilesController,
    back: () -> Unit,
    onCreated: () -> Unit,
) {
    val feedback = LocalAppFeedback.current
    val resources = LocalResources.current
    val git = state.git
    var title by rememberSaveable(git?.head?.hash) { mutableStateOf(git?.head?.subject.orEmpty()) }
    var body by rememberSaveable { mutableStateOf("") }
    var baseBranch by rememberSaveable { mutableStateOf(state.branches?.defaultBranch.orEmpty()) }
    var draft by rememberSaveable { mutableStateOf(false) }
    var confirming by remember { mutableStateOf(false) }
    val pushedAll = git?.canCreatePullRequest == true
    val canCreate = title.trim().isNotEmpty() && pushedAll && state.gitWriteBusy == null

    JListPage(
        title = stringResource(R.string.files_git_pr_create_title),
        subtitle = git?.branch,
        onBack = back,
    ) {
        item("form") {
            JCard(Modifier.testTag("git-pr-create-card")) {
                JTextField(
                    value = title,
                    onValueChange = { title = it },
                    modifier = Modifier.fillMaxWidth().testTag("git-pr-title-input"),
                    label = stringResource(R.string.files_git_pr_field_title),
                    singleLine = true,
                    enabled = state.gitWriteBusy == null,
                    autofill = false,
                )
                Spacer(Modifier.height(Tokens.Space.s))
                JTextField(
                    value = body,
                    onValueChange = { body = it },
                    modifier = Modifier.fillMaxWidth().testTag("git-pr-body-input"),
                    label = stringResource(R.string.files_git_pr_field_body),
                    minLines = 3,
                    maxLines = 6,
                    enabled = state.gitWriteBusy == null,
                    autofill = false,
                )
                Spacer(Modifier.height(Tokens.Space.s))
                JTextField(
                    value = baseBranch,
                    onValueChange = { baseBranch = it },
                    modifier = Modifier.fillMaxWidth().testTag("git-pr-base-input"),
                    label = stringResource(R.string.files_git_pr_field_base),
                    placeholder = stringResource(R.string.files_git_pr_base_default),
                    singleLine = true,
                    monospace = true,
                    enabled = state.gitWriteBusy == null,
                    autofill = false,
                )
                Spacer(Modifier.height(Tokens.Space.xs))
                JSwitchRow(
                    title = stringResource(R.string.files_git_pr_draft),
                    checked = draft,
                    onCheckedChange = { draft = it },
                    enabled = state.gitWriteBusy == null,
                )
                Spacer(Modifier.height(Tokens.Space.m))
                Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
                    JButton(
                        text = stringResource(R.string.files_git_pr_create),
                        onClick = { confirming = true },
                        modifier = Modifier.testTag("git-pr-create-submit"),
                        kind = JButtonKind.Primary,
                        size = JButtonSize.Medium,
                        icon = PersonaIcons.pullRequest,
                        enabled = canCreate,
                        loading = state.gitWriteBusy == "pr:create",
                    )
                }
            }
        }
        if (!pushedAll) {
            item("hint") {
                Notice(stringResource(R.string.files_git_pr_push_first), padded = false)
            }
        }
    }

    if (confirming) {
        val targetBase = baseBranch.trim().ifEmpty { stringResource(R.string.files_git_pr_base_default) }
        JDialog(
            onDismiss = { confirming = false },
            title = stringResource(R.string.files_git_pr_create_confirm_title),
            text = stringResource(
                if (draft) R.string.files_git_pr_create_confirm_draft else R.string.files_git_pr_create_confirm,
                git?.branch.orEmpty(),
                targetBase,
            ),
            confirm = stringResource(R.string.files_git_pr_create) to {
                confirming = false
                controller.createPullRequest(
                    SessionGitPrCreateRequest(
                        title = title.trim(),
                        body = body,
                        base = baseBranch.trim().takeIf(String::isNotEmpty),
                        draft = draft,
                    ),
                ) {
                    feedback?.notice(resources.getString(R.string.files_git_pr_created), FeedbackStyle.Success)
                    onCreated()
                }
            },
        )
    }

    state.gitWriteRefusal?.let { refusal ->
        GitWriteRefusalDialog(refusal, controller::dismissGitWriteRefusal)
    }
}
