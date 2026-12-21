package persona.feature.files

import android.content.res.Resources
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.SessionGitFile
import persona.core.contracts.api.SessionGitMergeStateStatus
import persona.core.contracts.api.SessionGitMergeableState
import persona.core.contracts.api.SessionGitPullRequest
import persona.core.contracts.api.SessionGitPullRequestState
import persona.core.contracts.api.SessionGitPullRequestThread
import persona.core.contracts.api.SessionGitStatus
import persona.core.contracts.api.SessionGitWriteErrorCode
import persona.core.hub.HubFailure

/** How much of a working-tree file's changes are currently staged in the Git index. */
internal enum class GitStageState { NONE, PARTIAL, ALL }

internal val SessionGitFile.stageState: GitStageState
    get() = when {
        staged && !unstaged -> GitStageState.ALL
        staged -> GitStageState.PARTIAL
        else -> GitStageState.NONE
    }

internal val SessionGitStatus.stagedCount: Int
    get() = files.count { it.stageState != GitStageState.NONE }

internal val SessionGitStatus.allStaged: Boolean
    get() = files.isNotEmpty() && files.all { it.stageState == GitStageState.ALL }

internal val SessionGitStatus.canPush: Boolean
    get() = !branch.isNullOrBlank() && (upstream.isNullOrBlank() || gone || ahead > 0)

internal val SessionGitStatus.canCreatePullRequest: Boolean
    get() = !branch.isNullOrBlank() && !upstream.isNullOrBlank() && !gone && ahead == 0

private val VALID_BRANCH_REGEX = Regex("^[A-Za-z0-9._/-]+$")

/** Matches node's branch-name validation (`server/internal/node/gitwrite.go`). */
internal fun isValidBranchName(raw: String): Boolean {
    val name = raw.trim()
    return name.isNotEmpty() &&
        !name.startsWith("-") &&
        !name.contains("..") &&
        !name.startsWith("/") &&
        !name.endsWith("/") &&
        VALID_BRANCH_REGEX.matches(name)
}

/** Whether a branch PR can be merged now, later with auto-merge, is blocked by conflicts, or cannot merge. */
internal enum class GitPrMergeReadiness { NOW, LATER, CONFLICT, NOT_READY }

internal val SessionGitPullRequest.mergeReadiness: GitPrMergeReadiness
    get() = when {
        state != SessionGitPullRequestState.OPEN || draft -> GitPrMergeReadiness.NOT_READY
        mergeable == SessionGitMergeableState.CONFLICTING || mergeState == SessionGitMergeStateStatus.DIRTY ->
            GitPrMergeReadiness.CONFLICT
        mergeState == SessionGitMergeStateStatus.CLEAN ||
            mergeState == SessionGitMergeStateStatus.UNSTABLE ||
            mergeState == SessionGitMergeStateStatus.HAS_HOOKS -> GitPrMergeReadiness.NOW
        else -> GitPrMergeReadiness.LATER
    }

/** Classified refusal returned by Git write, branch, stash, or PR operations. */
enum class GitWriteRefusalKind {
    READ_ONLY_403,
    HUB_UNSUPPORTED,
    NODE_OUTDATED,
    CODED,
    OTHER,
}

data class GitWriteRefusal(
    val kind: GitWriteRefusalKind,
    val code: SessionGitWriteErrorCode = SessionGitWriteErrorCode.UNKNOWN,
    val detail: String,
    val files: List<String> = emptyList(),
)

/** Classifies a Git write/PR failure, extracting any conflicting file paths from 409 bodies. */
internal fun parseGitWriteRefusal(resources: Resources, error: Throwable): GitWriteRefusal {
    val failure = (error as? HubFailure)
        ?: generateSequence(error) { it.cause }.take(8).filterIsInstance<HubFailure>().firstOrNull()
    if (failure == null) {
        return GitWriteRefusal(
            kind = GitWriteRefusalKind.OTHER,
            detail = error.message?.takeIf(String::isNotBlank)
                ?: resources.getString(R.string.files_error_connection),
        )
    }
    val status = failure.status ?: 0
    val files = parseRefusalFiles(failure.body)
    val parsedCode = SessionGitWriteErrorCode.fromWire(failure.code)
    val message = failure.message
    val detail = failure.userMessage?.takeIf(String::isNotBlank)
        ?: message.takeIf { it.isNotBlank() && !it.startsWith("HTTP ") && it != failure.kind.name }
        ?: filesLoadError(resources, failure)

    return when {
        status == 403 -> GitWriteRefusal(
            kind = GitWriteRefusalKind.READ_ONLY_403,
            code = parsedCode,
            detail = detail,
            files = files,
        )
        status == 404 || status == 405 || status == 501 -> GitWriteRefusal(
            kind = GitWriteRefusalKind.HUB_UNSUPPORTED,
            code = parsedCode,
            detail = detail,
            files = files,
        )
        parsedCode == SessionGitWriteErrorCode.NODE_OUTDATED ||
            message.contains("unknown method git.", ignoreCase = true) -> GitWriteRefusal(
            kind = GitWriteRefusalKind.NODE_OUTDATED,
            code = SessionGitWriteErrorCode.NODE_OUTDATED,
            detail = detail,
            files = files,
        )
        parsedCode != SessionGitWriteErrorCode.UNKNOWN -> GitWriteRefusal(
            kind = GitWriteRefusalKind.CODED,
            code = parsedCode,
            detail = detail,
            files = files,
        )
        else -> GitWriteRefusal(
            kind = GitWriteRefusalKind.OTHER,
            detail = detail,
            files = files,
        )
    }
}

internal fun parseRefusalFiles(body: String?): List<String> {
    if (body.isNullOrBlank()) return emptyList()
    val root = runCatching { JsonCodec.parseToJsonElement(body).jsonObject }.getOrNull() ?: return emptyList()
    val direct = (root["files"] as? JsonArray)?.mapNotNull { it.jsonPrimitive.contentOrNull?.takeIf(String::isNotBlank) }
    if (!direct.isNullOrEmpty()) return direct
    val nested = ((root["data"] as? JsonObject)?.get("files") as? JsonArray)
        ?.mapNotNull { it.jsonPrimitive.contentOrNull?.takeIf(String::isNotBlank) }
    return nested.orEmpty()
}

internal fun gitWriteRefusalTitle(resources: Resources, refusal: GitWriteRefusal): String = when (refusal.kind) {
    GitWriteRefusalKind.READ_ONLY_403 -> resources.getString(R.string.files_git_write_read_only_title)
    GitWriteRefusalKind.HUB_UNSUPPORTED -> resources.getString(R.string.files_git_write_hub_unsupported_title)
    GitWriteRefusalKind.NODE_OUTDATED -> resources.getString(R.string.files_git_write_node_outdated_title)
    GitWriteRefusalKind.OTHER -> resources.getString(R.string.files_git_write_refused_title)
    GitWriteRefusalKind.CODED -> when (refusal.code) {
        SessionGitWriteErrorCode.GIT_NOT_REPO -> resources.getString(R.string.files_git_not_repo)
        SessionGitWriteErrorCode.GIT_DETACHED -> resources.getString(R.string.files_git_write_refused_detached)
        SessionGitWriteErrorCode.GIT_NOTHING_STAGED -> resources.getString(R.string.files_git_write_refused_nothing_staged)
        SessionGitWriteErrorCode.GIT_HOOK_FAILED -> resources.getString(R.string.files_git_write_refused_hook_failed)
        SessionGitWriteErrorCode.GIT_IDENTITY -> resources.getString(R.string.files_git_write_refused_identity)
        SessionGitWriteErrorCode.GIT_NO_UPSTREAM -> resources.getString(R.string.files_git_write_refused_no_upstream)
        SessionGitWriteErrorCode.GIT_NO_REMOTE -> resources.getString(R.string.files_git_write_refused_no_remote)
        SessionGitWriteErrorCode.GIT_PUSH_REJECTED -> resources.getString(R.string.files_git_write_refused_push_rejected)
        SessionGitWriteErrorCode.GIT_AUTH -> resources.getString(R.string.files_git_write_refused_auth)
        SessionGitWriteErrorCode.GIT_CONFLICT -> resources.getString(R.string.files_git_write_refused_conflict)
        SessionGitWriteErrorCode.GIT_BUSY -> resources.getString(R.string.files_git_write_refused_busy)
        SessionGitWriteErrorCode.GIT_NO_BRANCH -> resources.getString(R.string.files_git_write_refused_no_branch)
        SessionGitWriteErrorCode.GIT_NO_STASH -> resources.getString(R.string.files_git_write_refused_no_stash)
        SessionGitWriteErrorCode.GIT_STASH_STALE -> resources.getString(R.string.files_git_write_refused_stash_stale)
        SessionGitWriteErrorCode.GIT_STASH_UNSUPPORTED -> resources.getString(R.string.files_git_write_refused_stash_unsupported)
        SessionGitWriteErrorCode.GIT_STASH_CONFLICTED -> resources.getString(R.string.files_git_write_refused_stash_conflicted)
        SessionGitWriteErrorCode.GIT_NOT_PUSHED -> resources.getString(R.string.files_git_pr_push_first)
        SessionGitWriteErrorCode.GIT_NO_PR -> resources.getString(R.string.files_git_pr_none)
        SessionGitWriteErrorCode.GIT_NOT_GITHUB -> resources.getString(R.string.files_git_pr_not_github)
        SessionGitWriteErrorCode.NO_GH -> resources.getString(R.string.files_git_pr_no_gh)
        SessionGitWriteErrorCode.NOT_SIGNED_IN -> resources.getString(R.string.files_git_pr_not_signed_in)
        SessionGitWriteErrorCode.NODE_OUTDATED -> resources.getString(R.string.files_git_write_node_outdated_title)
        SessionGitWriteErrorCode.GIT_FAILED, SessionGitWriteErrorCode.UNKNOWN ->
            resources.getString(R.string.files_git_write_refused_title)
    }
}

/** Formats an unresolved pull request review thread for insertion into the chat composer draft. */
internal fun formatPrThreadDraft(pr: SessionGitPullRequest, thread: SessionGitPullRequestThread): String {
    val lineNumber = thread.line
    val where = if (lineNumber != null && lineNumber > 0) "${thread.path}:$lineNumber" else thread.path
    val header = buildString {
        append("PR #${pr.number} review thread at `$where`")
        if (thread.outdated) append(" (outdated)")
    }
    val commentsText = thread.comments.joinToString("\n\n") { c ->
        val author = c.author.ifBlank { "reviewer" }
        "@$author: ${c.body.trim()}"
    }
    return buildString {
        append(header)
        if (commentsText.isNotBlank()) {
            append("\n")
            commentsText.lines().forEach { line ->
                append("> ")
                append(line)
                append('\n')
            }
        }
    }.trimEnd()
}
