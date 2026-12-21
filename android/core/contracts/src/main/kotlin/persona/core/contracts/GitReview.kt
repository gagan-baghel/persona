@file:OptIn(kotlinx.serialization.ExperimentalSerializationApi::class)

package persona.core.contracts

import kotlinx.serialization.KeepGeneratedSerializer
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

/** Hub hello feature advertising `GET /api/v1/machines/{mid}/git/review` (`server/internal/proto/proto.go`). */
const val GIT_REVIEW_FEATURE = "git_review"

/** Closed review scopes accepted by `GET /api/v1/machines/{mid}/git/review` (`server/internal/proto/review.go`). */
object GitReviewScope {
    const val UNCOMMITTED = "uncommitted"
    const val BRANCH = "branch"
    const val COMMIT = "commit"
    const val TURN = "turn"
    const val SESSION = "session"
    const val UNKNOWN = "unknown"
}

/** Strongly typed closed set of review scopes with explicit [UNKNOWN] fallback. */
enum class GitReviewScopeKind(val wire: String) {
    UNCOMMITTED(GitReviewScope.UNCOMMITTED),
    BRANCH(GitReviewScope.BRANCH),
    COMMIT(GitReviewScope.COMMIT),
    TURN(GitReviewScope.TURN),
    SESSION(GitReviewScope.SESSION),
    UNKNOWN(GitReviewScope.UNKNOWN);

    companion object {
        fun fromWire(raw: String?): GitReviewScopeKind {
            val normalized = raw?.trim().orEmpty()
            if (normalized.isEmpty()) return UNKNOWN
            return entries.firstOrNull { it != UNKNOWN && it.wire == normalized } ?: UNKNOWN
        }
    }
}

/** Closed file statuses emitted in `GitReviewFile.status` (`server/internal/proto/review.go`). */
object GitReviewFileStatus {
    const val ADDED = "added"
    const val MODIFIED = "modified"
    const val DELETED = "deleted"
    const val RENAMED = "renamed"
    const val COPIED = "copied"
    const val TYPE_CHANGED = "type_changed"
    const val UNKNOWN = "unknown"
}

/** Query target for `GET /api/v1/machines/{mid}/git/review`. */
data class GitReviewTargetSpec(
    val scope: String = GitReviewScope.BRANCH,
    val base: String? = null,
    val session: String? = null,
    val target: String? = null,
    val live: Boolean = false,
    val paths: List<String> = emptyList(),
)

/** Aggregate line and file counts for a [GitReview]. */
data class GitReviewTotals(
    val files: Int,
    val added: Int,
    val deleted: Int,
)

/** Base reference/commit in [GitReview]. */
@KeepGeneratedSerializer
@Serializable(with = GitReviewBaseSerializer::class)
data class GitReviewBase(
    val hash: String = "",
    val short: String = "",
    val subject: String = "",
    val ref: String = "",
    val empty: Boolean = false,
)

/** Target checkpoint/working-tree descriptor in [GitReview]. */
@KeepGeneratedSerializer
@Serializable(with = GitReviewTargetSerializer::class)
data class GitReviewTarget(
    val hash: String = "",
    val short: String = "",
    val subject: String = "",
    val ref: String = "",
    val working: Boolean = false,
)

/** Current repository HEAD descriptor in [GitReview]. */
@KeepGeneratedSerializer
@Serializable(with = GitReviewHeadSerializer::class)
data class GitReviewHead(
    val hash: String = "",
    val short: String = "",
    val branch: String = "",
)

/** One unified diff hunk in [GitReviewFile]. */
@KeepGeneratedSerializer
@Serializable(with = GitReviewHunkSerializer::class)
data class GitReviewHunk(
    val header: String = "",
    @SerialName("old_start") val oldStart: Int = 0,
    @SerialName("new_start") val newStart: Int = 0,
    val lines: List<String> = emptyList(),
)

/** One changed file in `GET /api/v1/machines/{mid}/git/review`. */
@KeepGeneratedSerializer
@Serializable(with = GitReviewFileSerializer::class)
data class GitReviewFile(
    val path: String,
    @SerialName("old_path") val oldPath: String? = null,
    @WireEnum(
        GitReviewFileStatus.ADDED,
        GitReviewFileStatus.MODIFIED,
        GitReviewFileStatus.DELETED,
        GitReviewFileStatus.RENAMED,
        GitReviewFileStatus.COPIED,
        GitReviewFileStatus.TYPE_CHANGED,
    )
    val status: String = GitReviewFileStatus.UNKNOWN,
    val untracked: Boolean = false,
    val added: Int = 0,
    val deleted: Int = 0,
    val binary: Boolean = false,
    val generated: Boolean = false,
    val refused: Boolean = false,
    val big: Boolean = false,
    val revision: String = "",
    val hunks: List<GitReviewHunk> = emptyList(),
)

/** Response of `GET /api/v1/machines/{mid}/git/review` (`server/internal/proto/review.go`). */
@KeepGeneratedSerializer
@Serializable(with = GitReviewSerializer::class)
data class GitReview(
    val root: String = "",
    @WireEnum(
        GitReviewScope.UNCOMMITTED,
        GitReviewScope.BRANCH,
        GitReviewScope.COMMIT,
        GitReviewScope.TURN,
        GitReviewScope.SESSION,
    )
    val scope: String = GitReviewScope.UNKNOWN,
    val session: String? = null,
    val base: GitReviewBase = GitReviewBase(),
    val target: GitReviewTarget? = null,
    val turn: Long? = null,
    val head: GitReviewHead? = null,
    val files: List<GitReviewFile> = emptyList(),
    val truncated: Boolean = false,
) {
    val scopeKind: GitReviewScopeKind get() = GitReviewScopeKind.fromWire(scope)

    fun totals(): GitReviewTotals = GitReviewTotals(
        files = files.size,
        added = files.sumOf { it.added },
        deleted = files.sumOf { it.deleted },
    )
}

object GitReviewBaseSerializer : WireSerializer<GitReviewBase>(GitReviewBase.generatedSerializer())
object GitReviewTargetSerializer : WireSerializer<GitReviewTarget>(GitReviewTarget.generatedSerializer())
object GitReviewHeadSerializer : WireSerializer<GitReviewHead>(GitReviewHead.generatedSerializer())
object GitReviewHunkSerializer : WireSerializer<GitReviewHunk>(GitReviewHunk.generatedSerializer())
object GitReviewFileSerializer : WireSerializer<GitReviewFile>(GitReviewFile.generatedSerializer())
object GitReviewSerializer : WireSerializer<GitReview>(GitReview.generatedSerializer())
