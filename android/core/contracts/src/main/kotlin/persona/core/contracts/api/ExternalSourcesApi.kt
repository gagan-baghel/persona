package persona.core.contracts.api

import kotlinx.coroutines.withContext
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put

/** Maximum refs per POST /api/v1/assistant/external-source-policies/batch call. */
const val EXTERNAL_POLICY_BATCH_MAX = 100

/** Known hub error codes returned by external-sources routes. */
object ExternalSourcesErrorCodes {
    const val BINDING_EXISTS = "external_binding_exists"
    const val TARGET_NOT_FOUND = "external_target_not_found"
    const val BINDING_NOT_FOUND = "external_binding_not_found"
    const val INVALID_REF = "invalid_external_ref"
    const val INVALID_POLICY = "invalid_external_policy"
    const val INVALID_TARGET = "invalid_external_target"
}

/** One path node in an external source (e.g. repository, chat, mailbox, thread, pull_request, issue). */
@Serializable
data class ExternalNode(
    val kind: String,
    val id: String,
)

/**
 * Identifies a channel, container, or item in an external source.
 * Mirrors `assistantwire.ExternalRef` and `web/src/features/external-sources/api.ts`.
 */
@Serializable
data class ExternalRef(
    val provider: String,
    val channel: String? = null,
    val container: ExternalNode? = null,
    val item: ExternalNode? = null,
) {
    /** Canonical wire JSON omitting null/blank optional fields so strict server decoders accept it. */
    fun toWireJson(): JsonObject = buildJsonObject {
        put("provider", provider)
        channel?.takeIf { it.isNotEmpty() }?.let { put("channel", it) }
        container?.let { node ->
            put("container", buildJsonObject {
                put("kind", node.kind)
                put("id", node.id)
            })
        }
        item?.let { node ->
            put("item", buildJsonObject {
                put("kind", node.kind)
                put("id", node.id)
            })
        }
    }
}

/** Sparse pre-filter override. Empty lists encode as `{}` when explicitly clearing an inherited filter. */
@Serializable
data class ExternalPreFilter(
    val keywords: List<String> = emptyList(),
    val mentions: List<String> = emptyList(),
    val senders: List<String> = emptyList(),
) {
    fun hasTerms(): Boolean = keywords.isNotEmpty() || mentions.isNotEmpty() || senders.isNotEmpty()

    fun termsFor(field: String): List<String> = when (field) {
        "keywords" -> keywords
        "mentions" -> mentions
        "senders" -> senders
        else -> emptyList()
    }

    fun toWireJson(): JsonObject = buildJsonObject {
        if (keywords.isNotEmpty()) put("keywords", buildJsonArray { keywords.forEach { add(JsonPrimitive(it)) } })
        if (mentions.isNotEmpty()) put("mentions", buildJsonArray { mentions.forEach { add(JsonPrimitive(it)) } })
        if (senders.isNotEmpty()) put("senders", buildJsonArray { senders.forEach { add(JsonPrimitive(it)) } })
    }
}

/**
 * Sparse external-source policy override. A null field inherits from the parent scope;
 * a non-null empty [preFilter] explicitly clears inherited filters (`"pre_filter": {}`).
 */
@Serializable
data class ExternalPolicy(
    val mode: String? = null,
    @SerialName("digest_interval_minutes") val digestIntervalMinutes: Int? = null,
    @SerialName("action_role") val actionRole: String? = null,
    @SerialName("new_item_policy") val newItemPolicy: String? = null,
    @SerialName("pre_filter") val preFilter: ExternalPreFilter? = null,
) {
    val isEmpty: Boolean
        get() = mode == null && digestIntervalMinutes == null && actionRole == null &&
            newItemPolicy == null && preFilter == null

    /** Encodes sparse overrides, preserving explicit empty `"pre_filter": {}` when non-null. */
    fun toWireJson(): JsonObject = buildJsonObject {
        mode?.let { put("mode", it) }
        digestIntervalMinutes?.let { put("digest_interval_minutes", it) }
        actionRole?.let { put("action_role", it) }
        newItemPolicy?.let { put("new_item_policy", it) }
        preFilter?.let { put("pre_filter", it.toWireJson()) }
    }
}

/** Payload for creating (`POST`) or updating (`PUT`) an explicit external source binding. */
@Serializable
data class ExternalBindingInput(
    @SerialName("external_ref") val externalRef: ExternalRef,
    @SerialName("target_kind") val targetKind: String,
    @SerialName("target_id") val targetId: String,
    val policy: ExternalPolicy = ExternalPolicy(),
) {
    fun toWireJson(): JsonObject = buildJsonObject {
        put("external_ref", externalRef.toWireJson())
        put("target_kind", targetKind)
        put("target_id", targetId)
        put("policy", policy.toWireJson())
    }
}

/** Persisted explicit external source binding. */
@Serializable
data class ExternalBinding(
    val id: String,
    @SerialName("external_ref") val externalRef: ExternalRef,
    @SerialName("target_kind") val targetKind: String,
    @SerialName("target_id") val targetId: String,
    val policy: ExternalPolicy = ExternalPolicy(),
)

/** Live to-do / direction target status in binding summaries. */
enum class ExternalTargetStatus(val wire: String) {
    Open("open"),
    Completed("completed"),
    Cancelled("cancelled"),
    Unknown("unknown");

    companion object {
        fun fromWire(value: String?, targetDone: Boolean? = null): ExternalTargetStatus? = when (value) {
            "open" -> Open
            "completed" -> Completed
            "cancelled" -> Cancelled
            null, "" -> if (targetDone == true) Completed else null
            else -> Unknown
        }
    }
}

/** Binding match returned by `/summary` or `/lookup` (explicit binding, repository link, or lark topic). */
@Serializable
data class ExternalBindingMatch(
    @SerialName("external_ref") val externalRef: ExternalRef,
    @SerialName("target_kind") val targetKind: String,
    @SerialName("target_id") val targetId: String,
    val source: String,
    @SerialName("binding_id") val bindingId: String? = null,
    @SerialName("repository_role") val repositoryRole: String? = null,
    @SerialName("target_title") val targetTitle: String? = null,
    @SerialName("target_done") val targetDone: Boolean? = null,
    @SerialName("target_status") val targetStatus: String? = null,
)

/** Response of `GET /api/v1/assistant/external-source-bindings/lookup`. */
@Serializable
data class ExternalBindingLookup(
    val path: List<ExternalRef> = emptyList(),
    val matches: List<ExternalBindingMatch> = emptyList(),
)

/** Pagination window returned by `/summary`. */
@Serializable
data class ExternalSummaryPage(
    val limit: Int,
    val offset: Int,
    val total: Int,
    @SerialName("has_more") val hasMore: Boolean,
)

/** Requested pagination window for `/summary`. */
data class ExternalSummaryWindow(
    val limit: Int,
    val offset: Int = 0,
)

/** Filter range for `/summary` (`active`, `all`, or `finished`). */
enum class ExternalSummaryRange {
    Active,
    All,
    Finished,
}

/** Response of `GET /api/v1/assistant/external-source-bindings/summary`. */
@Serializable
data class ExternalBindingSummary(
    val bindings: List<ExternalBindingMatch> = emptyList(),
    @SerialName("omitted_done_count") val omittedDoneCount: Int? = null,
    @SerialName("total_count") val totalCount: Int? = null,
    @SerialName("done_only_supported") val doneOnlySupported: Boolean = false,
    val page: ExternalSummaryPage? = null,
)

/** Provenance entry identifying which scope supplied one resolved policy field. */
@Serializable
data class ExternalPolicyOrigin(
    val source: String,
    @SerialName("external_ref") val externalRef: ExternalRef? = null,
    @SerialName("binding_id") val bindingId: String? = null,
)

/** Provenance map for all resolved policy fields. */
@Serializable
data class ExternalPolicyProvenance(
    val mode: ExternalPolicyOrigin? = null,
    @SerialName("digest_interval_minutes") val digestIntervalMinutes: ExternalPolicyOrigin? = null,
    @SerialName("action_role") val actionRole: ExternalPolicyOrigin? = null,
    @SerialName("new_item_policy") val newItemPolicy: ExternalPolicyOrigin? = null,
    @SerialName("pre_filter") val preFilter: ExternalPolicyOrigin? = null,
) {
    fun originFor(field: String): ExternalPolicyOrigin? = when (field) {
        "mode" -> mode
        "digest_interval_minutes" -> digestIntervalMinutes
        "action_role" -> actionRole
        "new_item_policy" -> newItemPolicy
        "pre_filter" -> preFilter
        else -> null
    }
}

/** Policy plus provenance used to render inherited baseline hints in `PolicyFields`. */
data class ExternalPolicyBaseline(
    val policy: ExternalPolicy = ExternalPolicy(),
    val provenance: ExternalPolicyProvenance = ExternalPolicyProvenance(),
)

/** Response of `GET /api/v1/assistant/external-source-policies/effective`. */
@Serializable
data class ExternalEffectivePolicy(
    @SerialName("external_ref") val externalRef: ExternalRef,
    val policy: ExternalPolicy = ExternalPolicy(),
    val provenance: ExternalPolicyProvenance = ExternalPolicyProvenance(),
) {
    fun asBaseline(): ExternalPolicyBaseline = ExternalPolicyBaseline(policy, provenance)
}

/** Sparse policy saved at one canonical [externalRef]. */
@Serializable
data class ExternalScopedPolicy(
    @SerialName("external_ref") val externalRef: ExternalRef,
    val policy: ExternalPolicy = ExternalPolicy(),
)

/** Response of `POST /api/v1/assistant/external-source-policies/batch`. */
@Serializable
data class ExternalPolicyBatchReadResponse(
    val policies: List<ExternalScopedPolicy> = emptyList(),
)

/** Leader / direction summary from `GET /api/v1/assistant/leaders`. */
@Serializable
data class ExternalDirectionInfo(
    val id: String,
    val title: String? = null,
    val name: String? = null,
    val project: String? = null,
    val ended: Boolean = false,
    val external: Boolean = false,
    @SerialName("machine_id") val machineId: String? = null,
    @SerialName("session_id") val sessionId: String? = null,
    val notes: String = "",
    @SerialName("notes_at") val notesAt: String? = null,
) {
    val displayTitle: String
        get() = name?.trim()?.takeIf { it.isNotEmpty() }
            ?: title?.trim()?.takeIf { it.isNotEmpty() }
            ?: ""
}

/** Lightweight `view` projection on `GET /api/v1/todos` rows (e.g. `section = "someday"`, `phase = "working"`). */
@Serializable
data class ExternalTodoView(
    val section: String? = null,
    val phase: String? = null,
)

/** Lightweight to-do summary from `GET /api/v1/todos` for binding destination pickers and direction previews. */
@Serializable
data class ExternalTodoInfo(
    val id: String,
    val title: String = "",
    @SerialName("done_at") val doneAt: String? = null,
    @SerialName("cancelled_at") val cancelledAt: String? = null,
    val status: String? = null,
    val manager: String? = null,
    @SerialName("direction_id") val directionId: String? = null,
    @SerialName("effective_direction_id") val effectiveDirectionId: String? = null,
    @SerialName("someday_until") val somedayUntil: String? = null,
    val view: ExternalTodoView? = null,
) {
    val isCancelled: Boolean get() = status == "cancelled" || !cancelledAt.isNullOrBlank()
    val isDone: Boolean get() = !doneAt.isNullOrBlank() || isCancelled
    val resolvedDirectionId: String?
        get() = effectiveDirectionId?.trim()?.takeIf { it.isNotEmpty() }
            ?: directionId?.trim()?.takeIf { it.isNotEmpty() }
}

/** Latest leader progress summary carried on `GET /api/v1/assistant/directions/{id}`. */
@Serializable
data class DirectionProgressSummary(
    val reached: String = "",
    val doing: String = "",
    @SerialName("needs_you") val needsYou: String = "",
    val links: List<String> = emptyList(),
    val at: String? = null,
)

/** One owner-filed or leader-opened session on `GET /api/v1/assistant/directions/{id}`. */
@Serializable
data class DirectionFiledSession(
    @SerialName("machine_id") val machineId: String = "",
    @SerialName("session_id") val sessionId: String = "",
    val title: String = "",
    val agent: String = "",
    val assistant: Boolean = false,
    val source: String = "",
    val at: String? = null,
    val state: String = "",
) {
    val key: String get() = "$machineId/$sessionId"
}

/** One completed or cancelled task returned by `GET /api/v1/assistant/directions/{id}` (`ended_tasks`). */
@Serializable
data class DirectionEndedTask(
    val id: String = "",
    val title: String = "",
    val state: String = "done",
    @SerialName("done_at") val doneAt: String? = null,
    @SerialName("cancelled_at") val cancelledAt: String? = null,
) {
    val isCancelled: Boolean get() = state == "cancelled" || !cancelledAt.isNullOrBlank()
}

/** Single-direction read payload from `GET /api/v1/assistant/directions/{id}`. */
@Serializable
data class DirectionDetailRead(
    val id: String = "",
    val name: String = "",
    @SerialName("ended_at") val endedAt: String? = null,
    val notes: String = "",
    @SerialName("notes_at") val notesAt: String? = null,
    val progress: DirectionProgressSummary? = null,
    val sessions: List<DirectionFiledSession> = emptyList(),
    @SerialName("ended_tasks") val endedTasks: List<DirectionEndedTask> = emptyList(),
    val more: Boolean = false,
    @SerialName("sessions_unavailable") val sessionsUnavailable: Boolean = false,
) {
    val isEnded: Boolean get() = !endedAt.isNullOrBlank()
}

/** Response of `PUT /api/v1/assistant/sessions/{mid}/{sid}/direction`. */
@Serializable
data class DirectionFilingResult(
    val direction: String? = null,
    val previous: String? = null,
    val changed: Boolean = false,
)

/** True when a hub or fake transport does not expose the single-direction / direction-sessions routes yet. */
fun isDirectionSessionsUnsupported(error: Throwable): Boolean {
    if (error is UnsupportedOperationException) return true
    val coded = hubCodedFailure(error) ?: return false
    return coded.status == 405 || coded.status == 501 ||
        (coded.status == 404 && (coded.code.isNullOrBlank() || coded.code == "not_found"))
}

/** True when `GET /api/v1/assistant/directions/{id}` explicitly reported `direction_not_found`. */
fun isDirectionNotFound(error: Throwable): Boolean {
    val coded = hubCodedFailure(error) ?: return false
    return coded.status == 404 && coded.code == "direction_not_found"
}

/** True when the hub refused a direction write due to read-only credentials (HTTP 403). */
fun isDirectionWriteForbidden(error: Throwable): Boolean {
    val coded = hubCodedFailure(error) ?: return false
    return coded.status == 403
}

/** True when a hub does not implement the external-sources routes yet (bare 404 or generic not_found). */
fun isExternalSourcesUnsupported(error: Throwable): Boolean {
    val coded = hubCodedFailure(error) ?: return false
    return coded.status == 404 && (coded.code.isNullOrBlank() || coded.code == "not_found")
}

/** True when a hub does not implement `POST /api/v1/assistant/external-source-policies/batch` yet. */
fun isExternalBatchPolicyUnsupported(error: Throwable): Boolean {
    val coded = hubCodedFailure(error) ?: return false
    return coded.status == 405 || coded.status == 501 ||
        (coded.status == 404 && (coded.code.isNullOrBlank() || coded.code == "not_found"))
}

/**
 * Hub API for external source bindings, channel default policies, effective policy previews,
 * and direction/to-do destination reads.
 */
interface ExternalSourcesApi {
    /** Returns a view scoped to [manager] (blank or null pins the default assistant). */
    fun forManager(manager: String?): ExternalSourcesApi = ManagerScopedExternalSourcesApi(this, manager.orEmpty())

    suspend fun listBindings(
        targetKind: String? = null,
        targetId: String? = null,
        provider: String? = null,
        externalRef: ExternalRef? = null,
    ): List<ExternalBinding>

    suspend fun saveBinding(input: ExternalBindingInput, id: String? = null): ExternalBinding

    suspend fun deleteBinding(id: String)

    suspend fun lookupBindings(externalRef: ExternalRef): ExternalBindingLookup

    suspend fun bindingSummary(
        provider: String? = null,
        channel: String? = null,
        range: ExternalSummaryRange = ExternalSummaryRange.Active,
        window: ExternalSummaryWindow? = null,
    ): ExternalBindingSummary

    suspend fun readPolicy(externalRef: ExternalRef): ExternalScopedPolicy

    suspend fun readPoliciesBatch(externalRefs: List<ExternalRef>): ExternalPolicyBatchReadResponse

    suspend fun savePolicy(externalRef: ExternalRef, policy: ExternalPolicy): ExternalScopedPolicy

    suspend fun effectivePolicy(externalRef: ExternalRef, bindingId: String? = null): ExternalEffectivePolicy

    suspend fun directions(): List<ExternalDirectionInfo>

    suspend fun todos(): List<ExternalTodoInfo> = emptyList()

    /** Reads one direction's detail (`GET /api/v1/assistant/directions/{id}`), including notes, filed sessions and ended tasks. */
    suspend fun readDirectionDetail(
        id: String,
        before: String? = null,
        limit: Int? = null,
    ): DirectionDetailRead = throw UnsupportedOperationException("Direction detail unavailable")

    /** Renames direction [id] (`PUT /api/v1/assistant/directions/{id}/name`), returning the kept name. */
    suspend fun renameDirection(id: String, name: String): String =
        throw UnsupportedOperationException("Direction rename unavailable")

    /**
     * Writes standing notes for direction [id] (`PUT /api/v1/assistant/directions/{id}/notes`).
     * Always carries `notes_at` (including JSON `null` when empty) and throws [DirectionNotesConflictException]
     * on HTTP 409 `notes_changed`.
     */
    suspend fun updateDirectionNotes(
        id: String,
        notes: String,
        notesAt: String?,
    ): DirectionNotesResult = throw UnsupportedOperationException("Direction notes unavailable")

    /**
     * Files session ([machineId], [sessionId]) under [direction] (`PUT /api/v1/assistant/sessions/{mid}/{sid}/direction`):
     * a direction id, `""` for on its own (remove from direction), or `null` to remove its book entry (Undo of first filing).
     */
    suspend fun fileSessionToDirection(
        machineId: String,
        sessionId: String,
        direction: String?,
    ): DirectionFilingResult = throw UnsupportedOperationException("Direction sessions unavailable")
}

private class ManagerScopedExternalSourcesApi(
    private val source: ExternalSourcesApi,
    private val manager: String,
) : ExternalSourcesApi {
    private val owner = RequestManager(manager)

    override fun forManager(manager: String?): ExternalSourcesApi =
        ManagerScopedExternalSourcesApi(source, manager.orEmpty())

    override suspend fun listBindings(
        targetKind: String?,
        targetId: String?,
        provider: String?,
        externalRef: ExternalRef?,
    ) = withContext(owner) { source.listBindings(targetKind, targetId, provider, externalRef) }

    override suspend fun saveBinding(input: ExternalBindingInput, id: String?) =
        withContext(owner) { source.saveBinding(input, id) }

    override suspend fun deleteBinding(id: String) =
        withContext(owner) { source.deleteBinding(id) }

    override suspend fun lookupBindings(externalRef: ExternalRef) =
        withContext(owner) { source.lookupBindings(externalRef) }

    override suspend fun bindingSummary(
        provider: String?,
        channel: String?,
        range: ExternalSummaryRange,
        window: ExternalSummaryWindow?,
    ) = withContext(owner) { source.bindingSummary(provider, channel, range, window) }

    override suspend fun readPolicy(externalRef: ExternalRef) =
        withContext(owner) { source.readPolicy(externalRef) }

    override suspend fun readPoliciesBatch(externalRefs: List<ExternalRef>) =
        withContext(owner) { source.readPoliciesBatch(externalRefs) }

    override suspend fun savePolicy(externalRef: ExternalRef, policy: ExternalPolicy) =
        withContext(owner) { source.savePolicy(externalRef, policy) }

    override suspend fun effectivePolicy(externalRef: ExternalRef, bindingId: String?) =
        withContext(owner) { source.effectivePolicy(externalRef, bindingId) }

    override suspend fun directions() =
        withContext(owner) { source.directions() }

    override suspend fun todos() =
        withContext(owner) { source.todos() }

    override suspend fun readDirectionDetail(id: String, before: String?, limit: Int?) =
        withContext(owner) { source.readDirectionDetail(id, before, limit) }

    override suspend fun renameDirection(id: String, name: String) =
        withContext(owner) { source.renameDirection(id, name) }

    override suspend fun updateDirectionNotes(id: String, notes: String, notesAt: String?) =
        withContext(owner) { source.updateDirectionNotes(id, notes, notesAt) }

    override suspend fun fileSessionToDirection(machineId: String, sessionId: String, direction: String?) =
        withContext(owner) { source.fileSessionToDirection(machineId, sessionId, direction) }
}
