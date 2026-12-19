@file:OptIn(kotlinx.serialization.ExperimentalSerializationApi::class)

package persona.core.contracts.api

import kotlinx.serialization.KeepGeneratedSerializer
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonObject
import persona.core.contracts.PushInterceptsResponse
import persona.core.contracts.WireEnum
import persona.core.contracts.WireSerializer
import persona.core.contracts.WireTime

/** Closed-set attention modes aligned with `server/internal/assistantwire/attention.go`. */
object AttentionMode {
    const val NORMAL = "normal"
    const val FRAGMENT = "fragment"
    const val IMMERSIVE = "immersive"
    const val QUIET = "quiet"
    const val UNKNOWN = "unknown"

    val ORDERED: List<String> = listOf(NORMAL, FRAGMENT, IMMERSIVE, QUIET)
}

/** Who set the attention mode (`Attention.SetBy` on `/api/v1/assistant/attention`). */
object AttentionSetter {
    const val USER = "user"
    const val ASSISTANT = "assistant"
    const val SYSTEM = "system"
    const val UNKNOWN = "unknown"
}

/** Optional immersive focus scope (`AttentionFocus` in `assistantwire/attention.go`). */
@KeepGeneratedSerializer
@Serializable(with = AttentionFocusSerializer::class)
data class AttentionFocus(
    val track: String = "",
    @SerialName("machine_id") val machineId: String = "",
    @SerialName("session_id") val sessionId: String = "",
)

object AttentionFocusSerializer : WireSerializer<AttentionFocus>(AttentionFocus.generatedSerializer())

/** Active hub/manager attention mode (`GET /api/v1/assistant/attention`). */
@KeepGeneratedSerializer
@Serializable(with = AttentionStateSerializer::class)
data class AttentionState(
    @WireEnum("normal", "fragment", "immersive", "quiet", "unknown")
    val mode: String = AttentionMode.NORMAL,
    @WireTime val until: String? = null,
    @WireEnum("user", "assistant", "system", "", "unknown")
    @SerialName("set_by") val setBy: String = "",
    @WireTime @SerialName("set_at") val setAt: String? = null,
    val focus: AttentionFocus? = null,
) {
    val isActive: Boolean
        get() = mode == AttentionMode.FRAGMENT || mode == AttentionMode.IMMERSIVE || mode == AttentionMode.QUIET
}

object AttentionStateSerializer : WireSerializer<AttentionState>(AttentionState.generatedSerializer())

/** Full payload of `GET` / `PUT /api/v1/assistant/attention`. */
@KeepGeneratedSerializer
@Serializable(with = AttentionStatusResponseSerializer::class)
data class AttentionStatusResponse(
    val attention: AttentionState = AttentionState(),
    val modes: List<String> = AttentionMode.ORDERED,
    @SerialName("can_write") val canWrite: Boolean = false,
    @SerialName("max_minutes") val maxMinutes: Int = 1440,
)

object AttentionStatusResponseSerializer :
    WireSerializer<AttentionStatusResponse>(AttentionStatusResponse.generatedSerializer())

/** Request body for `PUT /api/v1/assistant/attention`. */
@KeepGeneratedSerializer
@Serializable(with = AttentionUpdateRequestSerializer::class)
data class AttentionUpdateRequest(
    @WireEnum("normal", "fragment", "immersive", "quiet")
    val mode: String = AttentionMode.NORMAL,
    val minutes: Int? = null,
    val focus: AttentionFocus? = null,
)

object AttentionUpdateRequestSerializer :
    WireSerializer<AttentionUpdateRequest>(AttentionUpdateRequest.generatedSerializer())

/**
 * Snapshot of `/api/v1/assistant/urgent-call` for the Settings › Notifications › Urgent calls toggle.
 * Keeps [rawSettings] intact so writing `ring_computers` preserves every other urgent-call field.
 */
data class UrgentCallRingStatus(
    val ringComputers: Boolean,
    val canWrite: Boolean = true,
    val rawSettings: JsonObject = JsonObject(emptyMap()),
)

/** Closed-set values for `todos_v2_auto_seen` aligned with `server/internal/assistant/profile_write.go`. */
object TodosV2AutoSeen {
    const val OFF = "off"
    const val SUBTASKS = "subtasks"
    const val ALL_AUTONOMOUS = "all_autonomous"
    const val UNKNOWN = "unknown"

    val OPTIONS: List<String> = listOf(OFF, SUBTASKS, ALL_AUTONOMOUS)
}

/** Wire-validated subset of task attention preferences (`GET /api/v1/assistant`). */
@KeepGeneratedSerializer
@Serializable(with = TodosV2AttentionPrefsWireSerializer::class)
data class TodosV2AttentionPrefsWire(
    @WireEnum("off", "subtasks", "all_autonomous", "unknown")
    @SerialName("todos_v2_auto_seen") val todosV2AutoSeen: String = TodosV2AutoSeen.ALL_AUTONOMOUS,
    @SerialName("todos_v2_pending_review_sla_hours") val todosV2PendingReviewSlaHours: Int = 24,
    @SerialName("todos_v2_can_wait_sla_hours") val todosV2CanWaitSlaHours: Int = 48,
    @SerialName("todos_v2_fold_children") val todosV2FoldChildren: Boolean = true,
    @SerialName("todos_v2_quiet_hours") val todosV2QuietHours: String = "",
    @SerialName("todos_v2_digest_window_minutes") val todosV2DigestWindowMinutes: Int = 0,
)

object TodosV2AttentionPrefsWireSerializer :
    WireSerializer<TodosV2AttentionPrefsWire>(TodosV2AttentionPrefsWire.generatedSerializer())

/**
 * Resolved task attention & display preferences (1:1 with `web/src/lib/labs-todos-v2.ts`).
 */
data class ResolvedTodosV2AttentionPrefs(
    val autoSeen: String = TodosV2AutoSeen.ALL_AUTONOMOUS,
    val pendingReviewSlaHours: Int = 24,
    val canWaitSlaHours: Int = 48,
    val foldChildren: Boolean = true,
    val quietHours: String = "",
    val digestWindowMinutes: Int = 0,
)

/** Validation and option sets aligned 1:1 with `server/internal/assistant/profile_write.go` & `labs-todos-v2.ts`. */
object TodosV2AttentionPrefsPolicy {
    val AUTO_SEEN_OPTIONS: List<String> = TodosV2AutoSeen.OPTIONS
    val PENDING_REVIEW_SLA_OPTIONS: List<Int> = listOf(0, 12, 24, 48)
    val CAN_WAIT_SLA_OPTIONS: List<Int> = listOf(0, 24, 48, 72)
    val DIGEST_WINDOW_OPTIONS: List<Int> = listOf(0, 30, 60, 120)

    val DEFAULT = ResolvedTodosV2AttentionPrefs()

    private val QUIET_HOURS_RE = Regex("""^([01]\d|2[0-3]):([0-5]\d)-([01]\d|2[0-3]):([0-5]\d)$""")

    /** Strict 24-hour range ("HH:MM-HH:MM" with distinct start and end) or empty string (off). */
    fun isValidQuietHours(raw: String): Boolean {
        if (raw.isEmpty()) return true
        val match = QUIET_HOURS_RE.matchEntire(raw) ?: return false
        val start = "${match.groupValues[1]}:${match.groupValues[2]}"
        val end = "${match.groupValues[3]}:${match.groupValues[4]}"
        return start != end
    }

    /** Parses a valid non-empty quiet-hours range into `(start, end)` HH:MM strings; null when off or invalid. */
    fun parseQuietHours(raw: String): Pair<String, String>? {
        val trimmed = raw.trim()
        if (trimmed.isEmpty() || !isValidQuietHours(trimmed)) return null
        val match = QUIET_HOURS_RE.matchEntire(trimmed) ?: return null
        return "${match.groupValues[1]}:${match.groupValues[2]}" to "${match.groupValues[3]}:${match.groupValues[4]}"
    }

    fun resolve(
        config: AssistantConfig?,
        workspaceDigestWindowMinutes: Int? = null,
    ): ResolvedTodosV2AttentionPrefs {
        val autoSeen = config?.todosV2AutoSeen?.takeIf { it in AUTO_SEEN_OPTIONS } ?: DEFAULT.autoSeen
        val pendingReview = config?.todosV2PendingReviewSlaHours
            ?.takeIf { it in PENDING_REVIEW_SLA_OPTIONS } ?: DEFAULT.pendingReviewSlaHours
        val canWait = config?.todosV2CanWaitSlaHours
            ?.takeIf { it in CAN_WAIT_SLA_OPTIONS } ?: DEFAULT.canWaitSlaHours
        val foldChildren = config?.todosV2FoldChildren ?: DEFAULT.foldChildren
        val quietHours = config?.todosV2QuietHours?.trim()
            ?.takeIf(::isValidQuietHours) ?: DEFAULT.quietHours
        val rawDigest = workspaceDigestWindowMinutes ?: config?.todosV2DigestWindowMinutes
        val digestWindow = rawDigest?.takeIf { it in DIGEST_WINDOW_OPTIONS } ?: DEFAULT.digestWindowMinutes
        return ResolvedTodosV2AttentionPrefs(
            autoSeen = autoSeen,
            pendingReviewSlaHours = pendingReview,
            canWaitSlaHours = canWait,
            foldChildren = foldChildren,
            quietHours = quietHours,
            digestWindowMinutes = digestWindow,
        )
    }
}

/** Response of `GET` / `PUT /api/v1/modules/task-workspace/attention-prefs`. */
@KeepGeneratedSerializer
@Serializable(with = WorkspaceAttentionPrefsResponseSerializer::class)
data class WorkspaceAttentionPrefsResponse(
    val manager: String = "",
    @SerialName("digest_window_minutes") val digestWindowMinutes: Int? = null,
)

object WorkspaceAttentionPrefsResponseSerializer :
    WireSerializer<WorkspaceAttentionPrefsResponse>(WorkspaceAttentionPrefsResponse.generatedSerializer())

/**
 * Hub & Assistant push grading, held pushes, attention mode, urgent call ring, and task-workspace
 * attention policy routes.
 *
 * Multi-manager routes take explicit [manager] (`choice.manager`): null/blank omits `X-Persona-Manager`
 * (default manager); non-blank sends `X-Persona-Manager: <manager>`.
 */
interface PushGradingApi {
    /** `GET /api/v1/push/ln-mode`; null when hub lacks the route (404 / 405). */
    suspend fun pushGradingEnabled(): Boolean?

    /** `PUT /api/v1/push/ln-mode {"enabled": enabled}`; returns confirmed hub state. */
    suspend fun setPushGradingEnabled(enabled: Boolean): Boolean

    /** `GET /api/v1/push/intercepts`; null when hub lacks the route (404 / 405). */
    suspend fun heldPushes(): PushInterceptsResponse?

    /** Known todo IDs from the active group's TasksStore for resolving held-push todo destinations. */
    fun knownTodoIds(): Set<String> = emptySet()

    /** `GET /api/v1/assistant/attention`; null when hub lacks the route (404 / 405). */
    suspend fun attentionMode(manager: String? = null): AttentionStatusResponse? = null

    /** `PUT /api/v1/assistant/attention`; returns confirmed attention state. */
    suspend fun setAttentionMode(
        request: AttentionUpdateRequest,
        manager: String? = null,
    ): AttentionStatusResponse = throw UnsupportedOperationException("assistant/attention")

    /** `GET /api/v1/assistant/urgent-call`; null when unsupported, read-only, or 404 / 405. */
    suspend fun urgentCallRing(manager: String? = null): UrgentCallRingStatus? = null

    /** `PUT /api/v1/assistant/urgent-call` preserving all existing fields while toggling `ring_computers`. */
    suspend fun setUrgentCallRingComputers(
        current: UrgentCallRingStatus,
        ringComputers: Boolean,
        manager: String? = null,
    ): UrgentCallRingStatus = throw UnsupportedOperationException("assistant/urgent-call")

    /** `GET /api/v1/modules/task-workspace/attention-prefs`; null when route or module unavailable. */
    suspend fun workspaceAttentionPrefs(manager: String? = null): WorkspaceAttentionPrefsResponse? = null

    /** `PUT /api/v1/modules/task-workspace/attention-prefs`; null when route unavailable (caller falls back to `/assistant`). */
    suspend fun saveWorkspaceDigestWindow(
        minutes: Int,
        manager: String? = null,
    ): WorkspaceAttentionPrefsResponse? = null
}
