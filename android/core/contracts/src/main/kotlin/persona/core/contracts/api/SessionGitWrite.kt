@file:OptIn(kotlinx.serialization.ExperimentalSerializationApi::class)

package persona.core.contracts.api

import kotlinx.serialization.KSerializer
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.descriptors.PrimitiveKind
import kotlinx.serialization.descriptors.PrimitiveSerialDescriptor
import kotlinx.serialization.descriptors.SerialDescriptor
import kotlinx.serialization.encoding.Decoder
import kotlinx.serialization.encoding.Encoder

/**
 * Headless wire contracts for Git panel write operations, branches, stashes, and branch pull requests
 * (`server/internal/hub/git_routes.go`, `server/internal/node/gitwrite.go`, `server/internal/node/gitpr.go`).
 *
 * Every closed set is represented as a strongly typed enum with an explicit [UNKNOWN] fallback so values from
 * newer hubs or nodes never throw or silently collapse into a real case.
 */

/** Hub hello capability announcing Git panel writes (`git/stage`, `git/commit`, `git/push`, `git/switch`, `git/stash`, `git/branches`, `git/pr`). */
const val GIT_WRITE_FEATURE = "git_write"

private val STASH_OID_REGEX = Regex("^(?:[0-9a-f]{40}|[0-9a-f]{64})$")

/** Closed set of stash operations accepted by `POST /api/v1/machines/{mid}/git/stash`. */
@Serializable(with = SessionGitStashOpSerializer::class)
enum class SessionGitStashOp(val wire: String) {
    PUSH("push"),
    LIST("list"),
    APPLY("apply"),
    POP("pop"),
    DROP("drop"),
    UNKNOWN("unknown");

    companion object {
        fun fromWire(raw: String?): SessionGitStashOp {
            val trimmed = raw?.trim().orEmpty()
            if (trimmed.isEmpty()) return UNKNOWN
            return entries.firstOrNull { it != UNKNOWN && it.wire == trimmed } ?: UNKNOWN
        }
    }
}

object SessionGitStashOpSerializer : KSerializer<SessionGitStashOp> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.api.SessionGitStashOp", PrimitiveKind.STRING)

    override fun serialize(encoder: Encoder, value: SessionGitStashOp) = encoder.encodeString(value.wire)
    override fun deserialize(decoder: Decoder): SessionGitStashOp = SessionGitStashOp.fromWire(decoder.decodeString())
}

/** Closed set of pull request merge strategies accepted by `POST /api/v1/machines/{mid}/git/pr/merge`. */
@Serializable(with = SessionGitMergeMethodSerializer::class)
enum class SessionGitMergeMethod(val wire: String) {
    SQUASH("squash"),
    MERGE("merge"),
    REBASE("rebase"),
    UNKNOWN("unknown");

    companion object {
        fun fromWire(raw: String?): SessionGitMergeMethod {
            val trimmed = raw?.trim().orEmpty()
            if (trimmed.isEmpty()) return UNKNOWN
            return entries.firstOrNull { it != UNKNOWN && it.wire == trimmed } ?: UNKNOWN
        }
    }
}

object SessionGitMergeMethodSerializer : KSerializer<SessionGitMergeMethod> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.api.SessionGitMergeMethod", PrimitiveKind.STRING)

    override fun serialize(encoder: Encoder, value: SessionGitMergeMethod) = encoder.encodeString(value.wire)
    override fun deserialize(decoder: Decoder): SessionGitMergeMethod = SessionGitMergeMethod.fromWire(decoder.decodeString())
}

/** Closed set of pull request lifecycle states returned by `git/pr`. */
@Serializable(with = SessionGitPullRequestStateSerializer::class)
enum class SessionGitPullRequestState(val wire: String) {
    OPEN("OPEN"),
    CLOSED("CLOSED"),
    MERGED("MERGED"),
    UNKNOWN("UNKNOWN");

    companion object {
        fun fromWire(raw: String?): SessionGitPullRequestState {
            val trimmed = raw?.trim().orEmpty()
            if (trimmed.isEmpty()) return UNKNOWN
            return entries.firstOrNull { it != UNKNOWN && it.wire.equals(trimmed, ignoreCase = true) } ?: UNKNOWN
        }
    }
}

object SessionGitPullRequestStateSerializer : KSerializer<SessionGitPullRequestState> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.api.SessionGitPullRequestState", PrimitiveKind.STRING)

    override fun serialize(encoder: Encoder, value: SessionGitPullRequestState) = encoder.encodeString(value.wire)
    override fun deserialize(decoder: Decoder): SessionGitPullRequestState =
        SessionGitPullRequestState.fromWire(decoder.decodeString())
}

/** Closed set of pull request mergeability states (`gh` `mergeable`). */
@Serializable(with = SessionGitMergeableStateSerializer::class)
enum class SessionGitMergeableState(val wire: String) {
    MERGEABLE("MERGEABLE"),
    CONFLICTING("CONFLICTING"),
    UNKNOWN("UNKNOWN");

    companion object {
        fun fromWire(raw: String?): SessionGitMergeableState {
            val trimmed = raw?.trim().orEmpty()
            if (trimmed.isEmpty()) return UNKNOWN
            return entries.firstOrNull { it != UNKNOWN && it.wire.equals(trimmed, ignoreCase = true) } ?: UNKNOWN
        }
    }
}

object SessionGitMergeableStateSerializer : KSerializer<SessionGitMergeableState> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.api.SessionGitMergeableState", PrimitiveKind.STRING)

    override fun serialize(encoder: Encoder, value: SessionGitMergeableState) = encoder.encodeString(value.wire)
    override fun deserialize(decoder: Decoder): SessionGitMergeableState =
        SessionGitMergeableState.fromWire(decoder.decodeString())
}

/** Closed set of pull request merge state statuses (`gh` `mergeStateStatus`). */
@Serializable(with = SessionGitMergeStateStatusSerializer::class)
enum class SessionGitMergeStateStatus(val wire: String) {
    CLEAN("CLEAN"),
    BLOCKED("BLOCKED"),
    BEHIND("BEHIND"),
    DIRTY("DIRTY"),
    DRAFT("DRAFT"),
    HAS_HOOKS("HAS_HOOKS"),
    UNSTABLE("UNSTABLE"),
    UNKNOWN("UNKNOWN");

    companion object {
        fun fromWire(raw: String?): SessionGitMergeStateStatus {
            val trimmed = raw?.trim().orEmpty()
            if (trimmed.isEmpty()) return UNKNOWN
            return entries.firstOrNull { it != UNKNOWN && it.wire.equals(trimmed, ignoreCase = true) } ?: UNKNOWN
        }
    }
}

object SessionGitMergeStateStatusSerializer : KSerializer<SessionGitMergeStateStatus> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.api.SessionGitMergeStateStatus", PrimitiveKind.STRING)

    override fun serialize(encoder: Encoder, value: SessionGitMergeStateStatus) = encoder.encodeString(value.wire)
    override fun deserialize(decoder: Decoder): SessionGitMergeStateStatus =
        SessionGitMergeStateStatus.fromWire(decoder.decodeString())
}

/** Closed set of pull request review decisions (`gh` `reviewDecision`). */
@Serializable(with = SessionGitReviewDecisionSerializer::class)
enum class SessionGitReviewDecision(val wire: String) {
    APPROVED("APPROVED"),
    CHANGES_REQUESTED("CHANGES_REQUESTED"),
    REVIEW_REQUIRED("REVIEW_REQUIRED"),
    UNKNOWN("UNKNOWN");

    companion object {
        fun fromWire(raw: String?): SessionGitReviewDecision {
            val trimmed = raw?.trim().orEmpty()
            if (trimmed.isEmpty()) return UNKNOWN
            return entries.firstOrNull { it != UNKNOWN && it.wire.equals(trimmed, ignoreCase = true) } ?: UNKNOWN
        }
    }
}

object SessionGitReviewDecisionSerializer : KSerializer<SessionGitReviewDecision> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.api.SessionGitReviewDecision", PrimitiveKind.STRING)

    override fun serialize(encoder: Encoder, value: SessionGitReviewDecision) = encoder.encodeString(value.wire)
    override fun deserialize(decoder: Decoder): SessionGitReviewDecision =
        SessionGitReviewDecision.fromWire(decoder.decodeString())
}

/** Closed set of per-check outcomes returned by `git/pr`. */
@Serializable(with = SessionGitCheckStateSerializer::class)
enum class SessionGitCheckState(val wire: String) {
    PASS("pass"),
    FAIL("fail"),
    PENDING("pending"),
    SKIPPED("skipped"),
    UNKNOWN("unknown");

    companion object {
        fun fromWire(raw: String?): SessionGitCheckState {
            val trimmed = raw?.trim().orEmpty()
            if (trimmed.isEmpty()) return UNKNOWN
            return entries.firstOrNull { it != UNKNOWN && it.wire.equals(trimmed, ignoreCase = true) } ?: UNKNOWN
        }
    }
}

object SessionGitCheckStateSerializer : KSerializer<SessionGitCheckState> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.api.SessionGitCheckState", PrimitiveKind.STRING)

    override fun serialize(encoder: Encoder, value: SessionGitCheckState) = encoder.encodeString(value.wire)
    override fun deserialize(decoder: Decoder): SessionGitCheckState = SessionGitCheckState.fromWire(decoder.decodeString())
}

/** Closed set of aggregate check rollup states returned by `git/pr`. */
@Serializable(with = SessionGitChecksRollupStateSerializer::class)
enum class SessionGitChecksRollupState(val wire: String) {
    PASSING("passing"),
    FAILING("failing"),
    PENDING("pending"),
    UNKNOWN("unknown");

    companion object {
        fun fromWire(raw: String?): SessionGitChecksRollupState {
            val trimmed = raw?.trim().orEmpty()
            if (trimmed.isEmpty()) return UNKNOWN
            return entries.firstOrNull { it != UNKNOWN && it.wire.equals(trimmed, ignoreCase = true) } ?: UNKNOWN
        }
    }
}

object SessionGitChecksRollupStateSerializer : KSerializer<SessionGitChecksRollupState> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.api.SessionGitChecksRollupState", PrimitiveKind.STRING)

    override fun serialize(encoder: Encoder, value: SessionGitChecksRollupState) = encoder.encodeString(value.wire)
    override fun deserialize(decoder: Decoder): SessionGitChecksRollupState =
        SessionGitChecksRollupState.fromWire(decoder.decodeString())
}

/** Closed set of refusal codes emitted by node Git write and PR handlers (`server/internal/node/gitwrite.go`, `gitpr.go`). */
@Serializable(with = SessionGitWriteErrorCodeSerializer::class)
enum class SessionGitWriteErrorCode(val wire: String) {
    GIT_NOT_REPO("git_not_repo"),
    GIT_DETACHED("git_detached"),
    GIT_NOTHING_STAGED("git_nothing_staged"),
    GIT_HOOK_FAILED("git_hook_failed"),
    GIT_IDENTITY("git_identity"),
    GIT_NO_UPSTREAM("git_no_upstream"),
    GIT_NO_REMOTE("git_no_remote"),
    GIT_PUSH_REJECTED("git_push_rejected"),
    GIT_AUTH("git_auth"),
    GIT_CONFLICT("git_conflict"),
    GIT_BUSY("git_busy"),
    GIT_NO_BRANCH("git_no_branch"),
    GIT_NO_STASH("git_no_stash"),
    GIT_STASH_STALE("git_stash_stale"),
    GIT_STASH_UNSUPPORTED("git_stash_unsupported"),
    GIT_STASH_CONFLICTED("git_stash_conflicted"),
    GIT_NOT_PUSHED("git_not_pushed"),
    GIT_NO_PR("git_no_pr"),
    GIT_NOT_GITHUB("git_not_github"),
    NO_GH("no_gh"),
    NOT_SIGNED_IN("not_signed_in"),
    NODE_OUTDATED("node_outdated"),
    GIT_FAILED("git_failed"),
    UNKNOWN("unknown");

    companion object {
        fun fromWire(raw: String?): SessionGitWriteErrorCode {
            val trimmed = raw?.trim().orEmpty()
            if (trimmed.isEmpty()) return UNKNOWN
            return entries.firstOrNull { it != UNKNOWN && it.wire == trimmed } ?: UNKNOWN
        }
    }
}

object SessionGitWriteErrorCodeSerializer : KSerializer<SessionGitWriteErrorCode> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.api.SessionGitWriteErrorCode", PrimitiveKind.STRING)

    override fun serialize(encoder: Encoder, value: SessionGitWriteErrorCode) = encoder.encodeString(value.wire)
    override fun deserialize(decoder: Decoder): SessionGitWriteErrorCode =
        SessionGitWriteErrorCode.fromWire(decoder.decodeString())
}

/** One branch returned by `GET /api/v1/machines/{mid}/git/branches`. */
@Serializable
data class SessionGitBranch(
    val name: String,
    val remote: Boolean = false,
    val current: Boolean = false,
    val upstream: String? = null,
    val hash: String = "",
    val subject: String = "",
    val date: String? = null,
)

/** Answer of `GET /api/v1/machines/{mid}/git/branches`. */
@Serializable
data class SessionGitBranches(
    val branches: List<SessionGitBranch> = emptyList(),
    @SerialName("default") val defaultBranch: String? = null,
)

/** One stash entry returned by `POST /api/v1/machines/{mid}/git/stash`. */
@Serializable
data class SessionGitStashEntry(
    val index: Int,
    val oid: String? = null,
    val message: String = "",
    val date: String? = null,
) {
    /** Safe stash mutations (`apply`, `pop`, `drop`) require a full SHA-1/SHA-256 object ID. */
    val hasIdentity: Boolean
        get() = oid != null && STASH_OID_REGEX.matches(oid)
}

/** Answer of Git write endpoints (`git/stage`, `git/commit`, `git/push`, `git/switch`, `git/stash`). */
@Serializable
data class SessionGitWriteResult(
    val status: SessionGitStatus? = null,
    val commit: SessionGitCommit? = null,
    val output: String? = null,
    val stashes: List<SessionGitStashEntry> = emptyList(),
)

/** Request body for `POST /api/v1/machines/{mid}/git/stash`. */
data class SessionGitStashRequest(
    val op: SessionGitStashOp,
    val index: Int? = null,
    val oid: String? = null,
    val message: String? = null,
    val untracked: Boolean = false,
)

/** One CI check attached to a branch pull request. */
@Serializable
data class SessionGitCheck(
    val name: String,
    val state: SessionGitCheckState = SessionGitCheckState.UNKNOWN,
    val url: String? = null,
)

/** One comment inside an unresolved pull request review thread. */
@Serializable
data class SessionGitPullRequestComment(
    val author: String = "",
    val body: String = "",
    val url: String? = null,
    val at: String? = null,
)

/** One unresolved review thread on a branch pull request. */
@Serializable
data class SessionGitPullRequestThread(
    val path: String = "",
    val line: Int? = null,
    val outdated: Boolean = false,
    val comments: List<SessionGitPullRequestComment> = emptyList(),
)

/** Pull request details returned by `GET/POST /api/v1/machines/{mid}/git/pr` and `POST …/git/pr/merge`. */
@Serializable
data class SessionGitPullRequest(
    val number: Int,
    val url: String = "",
    val title: String = "",
    val state: SessionGitPullRequestState = SessionGitPullRequestState.UNKNOWN,
    val draft: Boolean = false,
    val base: String = "",
    val head: String = "",
    @SerialName("head_oid") val headOid: String? = null,
    val mergeable: SessionGitMergeableState? = null,
    @SerialName("merge_state") val mergeState: SessionGitMergeStateStatus? = null,
    val review: SessionGitReviewDecision? = null,
    @SerialName("reviews_complete") val reviewsComplete: Boolean = false,
    @SerialName("last_review_at") val lastReviewAt: String? = null,
    @SerialName("auto_merge") val autoMerge: Boolean = false,
    val checks: List<SessionGitCheck> = emptyList(),
    @SerialName("checks_state") val checksState: SessionGitChecksRollupState? = null,
    @SerialName("checks_complete") val checksComplete: Boolean = false,
    val threads: List<SessionGitPullRequestThread> = emptyList(),
    @SerialName("threads_complete") val threadsComplete: Boolean = false,
)

/** Answer of `GET/POST /api/v1/machines/{mid}/git/pr` and `POST /api/v1/machines/{mid}/git/pr/merge`. */
@Serializable
data class SessionGitPullRequestAnswer(
    val branch: String = "",
    val pr: SessionGitPullRequest? = null,
)

/** Request body for `POST /api/v1/machines/{mid}/git/pr`. */
data class SessionGitPrCreateRequest(
    val title: String,
    val body: String = "",
    val base: String? = null,
    val draft: Boolean = false,
)

/** Request body for `POST /api/v1/machines/{mid}/git/pr/merge`. */
data class SessionGitPrMergeRequest(
    val number: Int,
    val method: SessionGitMergeMethod? = null,
    val auto: Boolean = false,
    val autoOff: Boolean = false,
)
