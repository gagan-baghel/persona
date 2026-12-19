@file:OptIn(kotlinx.serialization.ExperimentalSerializationApi::class)

package persona.core.contracts

import kotlinx.serialization.KSerializer
import kotlinx.serialization.KeepGeneratedSerializer
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.descriptors.PrimitiveKind
import kotlinx.serialization.descriptors.PrimitiveSerialDescriptor
import kotlinx.serialization.descriptors.SerialDescriptor
import kotlinx.serialization.encoding.Decoder
import kotlinx.serialization.encoding.Encoder
import java.nio.charset.StandardCharsets
import java.security.MessageDigest
import java.time.Instant
import java.time.OffsetDateTime
import java.time.ZoneOffset
import java.time.format.DateTimeFormatter

/** Hub hello feature gating explicit session independent review (`GET`/`POST /api/v1/sessions/{mid}/{sid}/review`). */
const val SESSION_REVIEW_FEATURE = "session_review"

/** Hub hello feature gating plan & decision second opinions (`/api/v1/modules/second-opinion/{status,review}`). */
const val SECOND_OPINION_FEATURE = "module.second-opinion"

/** `Interaction.tool_name` for independent review cards. */
const val SESSION_REVIEW_TOOL = "persona_session_review"

/** Closed set of 10 terminal outcomes for an automatic independent review run, with safe fallback for future values. */
@Serializable(with = AutoReviewOutcomeSerializer::class)
enum class AutoReviewOutcome(val wire: String) {
    Clean("clean"),
    Blocking("blocking"),
    ReworkCapReached("rework_cap_reached"),
    TimedOut("timed_out"),
    BudgetExceeded("budget_exceeded"),
    PermissionBlocked("permission_blocked"),
    Unavailable("unavailable"),
    Skipped("skipped"),
    Failed("failed"),
    Cancelled("cancelled"),
    Unknown("unknown");

    companion object {
        fun fromWire(raw: String?): AutoReviewOutcome? {
            val trimmed = raw?.trim().orEmpty()
            if (trimmed.isEmpty()) return null
            return entries.firstOrNull { it != Unknown && it.wire == trimmed } ?: Unknown
        }
    }
}

object AutoReviewOutcomeSerializer : KSerializer<AutoReviewOutcome> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.AutoReviewOutcome", PrimitiveKind.STRING)

    override fun serialize(encoder: Encoder, value: AutoReviewOutcome) = encoder.encodeString(value.wire)

    override fun deserialize(decoder: Decoder): AutoReviewOutcome {
        val raw = decoder.decodeString().trim()
        return AutoReviewOutcome.entries.firstOrNull { it != AutoReviewOutcome.Unknown && it.wire == raw }
            ?: AutoReviewOutcome.Unknown
    }
}

/** Distinguishes independent code review cards from plan and decision second-opinion cards. */
@Serializable(with = ReviewKindSerializer::class)
enum class ReviewKind(val wire: String) {
    Code("code"),
    Plan("plan"),
    Decision("decision"),
    Unknown("unknown");

    companion object {
        fun fromWire(raw: String?): ReviewKind? {
            val trimmed = raw?.trim().orEmpty()
            if (trimmed.isEmpty()) return null
            return entries.firstOrNull { it != Unknown && it.wire == trimmed } ?: Unknown
        }
    }
}

object ReviewKindSerializer : KSerializer<ReviewKind> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.ReviewKind", PrimitiveKind.STRING)

    override fun serialize(encoder: Encoder, value: ReviewKind) = encoder.encodeString(value.wire)

    override fun deserialize(decoder: Decoder): ReviewKind {
        val raw = decoder.decodeString().trim()
        return ReviewKind.entries.firstOrNull { it != ReviewKind.Unknown && it.wire == raw }
            ?: ReviewKind.Unknown
    }
}

/** Optional request body for `POST /api/v1/sessions/{mid}/{sid}/review`. */
@Serializable
data class SessionReviewRequest(
    val provider: String? = null,
    val launcher: String? = null,
    val model: String? = null,
    val effort: String? = null,
) {
    val isEmpty: Boolean
        get() = provider.isNullOrBlank() && launcher.isNullOrBlank() && model.isNullOrBlank() && effort.isNullOrBlank()
}

/** One read-only-capable reviewer launcher offered in the session review picker. */
@KeepGeneratedSerializer
@Serializable(with = SessionReviewOptionSerializer::class)
data class SessionReviewOption(
    val launcher: String = "",
    val label: String = "",
    val agent: String? = null,
)

object SessionReviewOptionSerializer : WireSerializer<SessionReviewOption>(SessionReviewOption.generatedSerializer())

/** Response body for `POST /api/v1/sessions/{mid}/{sid}/review`. */
@KeepGeneratedSerializer
@Serializable(with = SessionReviewStartResponseSerializer::class)
data class SessionReviewStartResponse(
    val running: Boolean = false,
    @SerialName("reviewer_session_id") val reviewerSessionId: String = "",
    @WireTime @SerialName("started_at") val startedAt: String? = null,
)

object SessionReviewStartResponseSerializer :
    WireSerializer<SessionReviewStartResponse>(SessionReviewStartResponse.generatedSerializer())

/** Response body for `GET /api/v1/sessions/{mid}/{sid}/review`. */
@KeepGeneratedSerializer
@Serializable(with = SessionReviewStateResponseSerializer::class)
data class SessionReviewStateResponse(
    val running: Boolean = false,
    @SerialName("has_changes") val hasChanges: Boolean = false,
    @SerialName("not_git_repo") val notGitRepo: Boolean = false,
    @WireTime @SerialName("started_at") val startedAt: String? = null,
    @SerialName("default_launcher") val defaultLauncher: String? = null,
    @SerialName("default_model") val defaultModel: String? = null,
    @SerialName("default_effort") val defaultEffort: String? = null,
    val reviewers: List<SessionReviewOption> = emptyList(),
)

object SessionReviewStateResponseSerializer :
    WireSerializer<SessionReviewStateResponse>(SessionReviewStateResponse.generatedSerializer())

/** One automatic independent review run recorded on a supervised to-do (`Supervision.auto_review`). */
@KeepGeneratedSerializer
@Serializable(with = AutoReviewSerializer::class)
data class AutoReview(
    val id: String = "",
    val state: String = "",
    val work: String = "",
    val round: Int = 0,
    val judged: String? = null,
    @SerialName("machine_id") val machineId: String = "",
    val cwd: String = "",
    @SerialName("repo_root") val repoRoot: String? = null,
    @SerialName("other_repos") val otherRepos: List<String> = emptyList(),
    @SerialName("session_id") val sessionId: String? = null,
    val worktree: String? = null,
    val launcher: String? = null,
    val model: String? = null,
    val effort: String? = null,
    @WireTime @SerialName("started_at") val startedAt: String? = null,
    @WireTime @SerialName("deadline_at") val deadlineAt: String? = null,
    @WireTime @SerialName("ended_at") val endedAt: String? = null,
    val outcome: AutoReviewOutcome? = null,
    val findings: String? = null,
    val count: Int = 0,
    val blocking: Int = 0,
    @SerialName("rework_round") val reworkRound: Int = 0,
    val turns: Int = 0,
    @SerialName("tool_calls") val toolCalls: Int = 0,
    @SerialName("dedup_joined") val dedupJoined: Boolean = false,
    val error: String? = null,
) {
    val isRunning: Boolean get() = state == "running"
}

object AutoReviewSerializer : WireSerializer<AutoReview>(AutoReview.generatedSerializer())

/** Strictly closed target kind for `POST /api/v1/modules/second-opinion/review`. */
@Serializable
enum class SecondOpinionKind(val wire: String) {
    @SerialName("plan") Plan("plan"),
    @SerialName("decision") Decision("decision"),
}

/** Severity level of one structured finding returned by a second-opinion review. */
@Serializable(with = SecondOpinionFindingSeveritySerializer::class)
enum class SecondOpinionFindingSeverity(val wire: String) {
    Blocking("blocking"),
    Concern("concern"),
    Note("note"),
}

object SecondOpinionFindingSeveritySerializer : KSerializer<SecondOpinionFindingSeverity> {
    override val descriptor: SerialDescriptor =
        PrimitiveSerialDescriptor("persona.core.contracts.SecondOpinionFindingSeverity", PrimitiveKind.STRING)

    override fun serialize(encoder: Encoder, value: SecondOpinionFindingSeverity) = encoder.encodeString(value.wire)

    override fun deserialize(decoder: Decoder): SecondOpinionFindingSeverity = when (decoder.decodeString().trim()) {
        "blocking" -> SecondOpinionFindingSeverity.Blocking
        "concern" -> SecondOpinionFindingSeverity.Concern
        else -> SecondOpinionFindingSeverity.Note
    }
}

/**
 * Strictly closed review outcome: only `blocking_found` or `no_blocking_found`.
 * There is deliberately no approve or pass value to prevent rubber-stamp approvals.
 */
@Serializable
enum class SecondOpinionOutcome(val wire: String) {
    @SerialName("blocking_found") BlockingFound("blocking_found"),
    @SerialName("no_blocking_found") NoBlockingFound("no_blocking_found"),
}

/** Editable task fields from an uncommitted plan draft merged server-side before hashing and reviewing. */
@Serializable
data class SecondOpinionDraftTask(
    val title: String = "",
    val prompt: String = "",
    val machine: String = "",
    val cwd: String = "",
    val launcher: String = "",
    val model: String = "",
    val effort: String = "",
    val permission: String = "",
    val readonly: Boolean = false,
)

/** Request body for `POST /api/v1/modules/second-opinion/review`. */
@Serializable
data class SecondOpinionRequest(
    val kind: SecondOpinionKind,
    @SerialName("plan_id") val planId: String? = null,
    @SerialName("todo_id") val todoId: String? = null,
    @SerialName("draft_tasks") val draftTasks: List<SecondOpinionDraftTask>? = null,
    val focus: String? = null,
    @SerialName("context_files") val contextFiles: List<String>? = null,
    @SerialName("force_refresh") val forceRefresh: Boolean = false,
    val lang: String? = null,
)

/** One actionable finding returned by a second-opinion reviewer. */
@Serializable
data class SecondOpinionFinding(
    val severity: SecondOpinionFindingSeverity = SecondOpinionFindingSeverity.Note,
    val title: String = "",
    val detail: String = "",
    @SerialName("evidence_ref") val evidenceRef: String = "",
    @SerialName("what_would_change_decision") val whatWouldChangeDecision: String = "",
)

/** Receipt for one git-tracked worktree file sent to the reviewer. */
@Serializable
data class SecondOpinionFileReceipt(
    val path: String = "",
    val sha256: String = "",
    @SerialName("bytes_read") val bytesRead: Int = 0,
    val truncated: Boolean = false,
)

/** Daily quota usage for one direction bucket. */
@Serializable
data class SecondOpinionQuota(
    @SerialName("direction_id") val directionId: String = "",
    val used: Int = 0,
    val limit: Int = 0,
    @SerialName("resets_at") val resetsAt: String = "",
)

/** Structured advisory response for `POST /api/v1/modules/second-opinion/review`. */
@Serializable
data class SecondOpinionResponse(
    @SerialName("opinion_id") val opinionId: String = "",
    val kind: SecondOpinionKind,
    @SerialName("plan_id") val planId: String? = null,
    @SerialName("todo_id") val todoId: String? = null,
    val outcome: SecondOpinionOutcome,
    val summary: String = "",
    val findings: List<SecondOpinionFinding> = emptyList(),
    @SerialName("uncovered_scope") val uncoveredScope: List<String> = emptyList(),
    @SerialName("content_hash") val contentHash: String = "",
    @SerialName("report_markdown") val reportMarkdown: String = "",
    val provider: String = "",
    val model: String = "",
    val cached: Boolean = false,
    @SerialName("advisory_only") val advisoryOnly: Boolean = true,
    @SerialName("context_files") val contextFiles: List<SecondOpinionFileReceipt> = emptyList(),
    val quota: SecondOpinionQuota = SecondOpinionQuota(),
)

/** Response body for `GET /api/v1/modules/second-opinion/status`. */
@Serializable
data class SecondOpinionStatus(
    val configured: Boolean = false,
    val provider: String? = null,
    val model: String? = null,
    @SerialName("daily_limit") val dailyLimit: Int = 0,
    @SerialName("provider_repo_allowlist_count") val providerRepoAllowlistCount: Int = 0,
)

/** Structured error payload returned by `/api/v1/modules/second-opinion/{status,review}`. */
@Serializable
data class SecondOpinionErrorBody(
    val code: String? = null,
    val error: String? = null,
    val quota: SecondOpinionQuota? = null,
)

/**
 * Deterministic SHA-256 content hashing matching Go `secondopinionadapt/hash.go` and Web `second-opinion.ts`
 * byte-for-byte: explicit fixed field order, empty strings preserved, never escaping `<`, `>`, `&`, `/`.
 */
object SecondOpinionHash {
    private val HexChars = "0123456789abcdef".toCharArray()

    /** Normalizes [PlanTask] entries into canonical [SecondOpinionDraftTask] fields matching Go `PlanContentHash`. */
    fun draftTasksFromPlan(tasks: List<PlanTask>): List<SecondOpinionDraftTask> = tasks.map { task ->
        val rawPerm = trimGoSpace(task.permission.orEmpty())
        SecondOpinionDraftTask(
            title = trimGoSpace(task.title),
            prompt = trimGoSpace(task.prompt),
            machine = trimGoSpace(task.machine),
            cwd = trimGoSpace(task.cwd),
            launcher = trimGoSpace(task.launcher.orEmpty()),
            model = trimGoSpace(task.model.orEmpty()),
            effort = trimGoSpace(task.effort.orEmpty()),
            permission = if (rawPerm == "default") "" else rawPerm,
            readonly = task.readonly == true,
        )
    }

    /** Normalizes editable draft tasks into canonical fields matching Go `PlanContentHash`. */
    fun normalizeDraftTasks(tasks: List<SecondOpinionDraftTask>): List<SecondOpinionDraftTask> = tasks.map { task ->
        val rawPerm = trimGoSpace(task.permission)
        SecondOpinionDraftTask(
            title = trimGoSpace(task.title),
            prompt = trimGoSpace(task.prompt),
            machine = trimGoSpace(task.machine),
            cwd = trimGoSpace(task.cwd),
            launcher = trimGoSpace(task.launcher),
            model = trimGoSpace(task.model),
            effort = trimGoSpace(task.effort),
            permission = if (rawPerm == "default") "" else rawPerm,
            readonly = task.readonly,
        )
    }

    /** Computes `sha256:<64hex>` for a task plan from [PlanTask] entries. */
    fun planContentHash(planId: String, tasks: List<PlanTask>): String =
        planDraftContentHash(planId, draftTasksFromPlan(tasks))

    /** Computes `sha256:<64hex>` for a task plan from [SecondOpinionDraftTask] entries. */
    fun planDraftContentHash(planId: String, tasks: List<SecondOpinionDraftTask>): String {
        val normalized = normalizeDraftTasks(tasks)
        val json = buildString(128 + normalized.size * 160) {
            append("{\"kind\":\"plan\",\"plan_id\":")
            appendJsonString(planId)
            append(",\"tasks\":[")
            normalized.forEachIndexed { index, task ->
                if (index > 0) append(',')
                append("{\"title\":")
                appendJsonString(task.title)
                append(",\"prompt\":")
                appendJsonString(task.prompt)
                append(",\"machine\":")
                appendJsonString(task.machine)
                append(",\"cwd\":")
                appendJsonString(task.cwd)
                append(",\"launcher\":")
                appendJsonString(task.launcher)
                append(",\"model\":")
                appendJsonString(task.model)
                append(",\"effort\":")
                appendJsonString(task.effort)
                append(",\"permission\":")
                appendJsonString(task.permission)
                append(",\"readonly\":")
                append(if (task.readonly) "true" else "false")
                append('}')
            }
            append("]}")
        }
        return sha256Prefixed(json)
    }

    /** Computes `sha256:<64hex>` for an owner decision matching Go `DecisionContentHash`. */
    fun decisionContentHash(todoId: String, title: String, ask: TodoAsk?): String {
        val options = ask?.options.orEmpty()
        val json = buildString(256 + options.size * 64) {
            append("{\"kind\":\"decision\",\"todo_id\":")
            appendJsonString(todoId)
            append(",\"asked_at\":")
            appendJsonString(canonicalAskedAt(ask?.askedAt))
            append(",\"title\":")
            appendJsonString(trimGoSpace(title))
            append(",\"question\":")
            appendJsonString(trimGoSpace(ask?.question.orEmpty()))
            append(",\"headline\":")
            appendJsonString(trimGoSpace(ask?.headline.orEmpty()))
            append(",\"detail\":")
            appendJsonString(trimGoSpace(ask?.detail.orEmpty()))
            append(",\"recommend\":")
            appendJsonString(trimGoSpace(ask?.recommend.orEmpty()))
            append(",\"why_owner\":")
            appendJsonString(trimGoSpace(ask?.whyOwner.orEmpty()))
            append(",\"cost_of_waiting\":")
            appendJsonString(trimGoSpace(ask?.costOfWaiting.orEmpty()))
            append(",\"options\":[")
            options.forEachIndexed { index, option ->
                if (index > 0) append(',')
                append("{\"label\":")
                appendJsonString(trimGoSpace(option.label))
                append(",\"leads_to\":")
                appendJsonString(trimGoSpace(option.leadsTo.orEmpty()))
                append('}')
            }
            append("]}")
        }
        return sha256Prefixed(json)
    }

    /**
     * Truncates an RFC3339 timestamp to whole-second UTC RFC3339, mapping blank and Go zero-time (`year <= 1`)
     * values to `""` to match Go `dec.AskedAt.UTC().Truncate(time.Second).Format(time.RFC3339)`.
     */
    internal fun canonicalAskedAt(raw: String?): String {
        val trimmed = trimGoSpace(raw.orEmpty())
        if (trimmed.isEmpty()) return ""
        val instant = runCatching { OffsetDateTime.parse(trimmed).toInstant() }
            .recoverCatching { Instant.parse(trimmed) }
            .getOrNull()
            ?: return trimmed
        if (instant.atOffset(ZoneOffset.UTC).year <= 1) return ""
        val wholeSecond = Instant.ofEpochSecond(instant.epochSecond)
        return DateTimeFormatter.ISO_INSTANT.format(wholeSecond)
    }

    /**
     * Trims leading and trailing characters matching Go `strings.TrimSpace` (`unicode.IsSpace`):
     * `\t`, `\n`, `\v`, `\f`, `\r`, `' '`, U+0085, U+00A0, U+1680, U+2000..U+200A, U+2028, U+2029,
     * U+202F, U+205F, and U+3000 (while preserving non-space control chars such as 0x00..0x08 and 0x0E..0x1F).
     */
    internal fun trimGoSpace(value: String): String {
        var start = 0
        var end = value.length
        while (start < end && isGoUnicodeSpace(value[start])) start++
        while (end > start && isGoUnicodeSpace(value[end - 1])) end--
        return if (start == 0 && end == value.length) value else value.substring(start, end)
    }

    private fun isGoUnicodeSpace(ch: Char): Boolean = when (ch) {
        '\t', '\n', '\u000B', '\u000C', '\r', ' ',
        '\u0085', '\u00A0', '\u1680',
        '\u2028', '\u2029', '\u202F', '\u205F', '\u3000' -> true
        in '\u2000'..'\u200A' -> true
        else -> false
    }

    private fun sha256Prefixed(canonicalJson: String): String {
        val digest = MessageDigest.getInstance("SHA-256").digest(canonicalJson.toByteArray(StandardCharsets.UTF_8))
        val out = CharArray(7 + digest.size * 2)
        "sha256:".toCharArray(out, 0, 0, 7)
        for (i in digest.indices) {
            val v = digest[i].toInt() and 0xFF
            out[7 + i * 2] = HexChars[v ushr 4]
            out[7 + i * 2 + 1] = HexChars[v and 0x0F]
        }
        return String(out)
    }

    /**
     * Encodes a JSON string matching Go stdlib `encoding/json` with `SetEscapeHTML(false)`:
     * - `<`, `>`, `&`, `/` are emitted literally.
     * - Control chars `< 0x20` follow `encoding/json/encode.go:1011-1025` (`\b`, `\f`, `\n`, `\r`, `\t`, else `\u00xx`).
     * - U+2028 and U+2029 are escaped unconditionally per `encoding/json/encode.go:1047-1059` even when `SetEscapeHTML(false)`.
     */
    private fun StringBuilder.appendJsonString(value: String) {
        append('"')
        for (ch in value) {
            when (ch) {
                '"' -> append("\\\"")
                '\\' -> append("\\\\")
                '\b' -> append("\\b")
                '\u000C' -> append("\\f")
                '\n' -> append("\\n")
                '\r' -> append("\\r")
                '\t' -> append("\\t")
                '\u2028' -> append("\\u2028")
                '\u2029' -> append("\\u2029")
                else -> if (ch.code < 0x20) {
                    append("\\u00")
                    append(HexChars[(ch.code ushr 4) and 0x0F])
                    append(HexChars[ch.code and 0x0F])
                } else {
                    append(ch)
                }
            }
        }
        append('"')
    }
}
