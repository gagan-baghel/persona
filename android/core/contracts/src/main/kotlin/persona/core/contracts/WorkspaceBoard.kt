package persona.core.contracts

import kotlinx.serialization.KeepGeneratedSerializer
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import persona.core.contracts.api.AgentWorkspace

/**
 * Closed action values accepted by `POST /api/v1/workspace-board` (`server/internal/workspaceboard/board.go`).
 */
object WorkspaceBoardAction {
    const val ADD_CARD = "add_card"
    const val UPDATE_CARD = "update_card"
    const val MOVE_CARD = "move_card"
    const val ADD_COLUMN = "add_column"
    const val UPDATE_COLUMN = "update_column"
    const val MOVE_COLUMN = "move_column"
    const val DELETE_COLUMN = "delete_column"
    const val BATCH_CARDS = "batch_cards"
}

/** Closed desktop app targets for `add_card` project creation (`server/internal/assistant/workspace_board.go`). */
object WorkspaceBoardDesktopApp {
    const val CODEX_APP = "codex_app"
    const val CLAUDE_DESKTOP = "claude_desktop"
}

/** Closed activity change kinds emitted by `server/internal/workspaceboard/activity.go`. */
object WorkspaceBoardActivityKind {
    const val CARD_ADDED = "card_added"
    const val CARD_REMOVED = "card_removed"
    const val CARD_UPDATED = "card_updated"
    const val COLUMN_ADDED = "column_added"
    const val COLUMN_REMOVED = "column_removed"
    const val COLUMN_RENAMED = "column_renamed"
    const val CARDS_REORDERED = "cards_reordered"
    const val COLUMNS_REORDERED = "columns_reordered"
    const val UNKNOWN = "unknown"
}

/** Closed changed-field names emitted in `WorkspaceBoardActivityChange.fields`. */
object WorkspaceBoardActivityField {
    const val TITLE = "title"
    const val COLUMN = "column"
    const val PINNED = "pinned"
    const val ARCHIVED = "archived"
}

/** Response of `GET`/`PUT /api/v1/workspace-board/settings`. */
@KeepGeneratedSerializer
@Serializable(with = WorkspaceBoardSettingsSerializer::class)
data class WorkspaceBoardSettings(
    val enabled: Boolean = false,
    @SerialName("can_write") val canWrite: Boolean = false,
)

/** One workflow column in `GET`/`POST /api/v1/workspace-board`. */
@KeepGeneratedSerializer
@Serializable(with = WorkspaceBoardColumnSerializer::class)
data class WorkspaceBoardColumn(
    val id: String,
    val title: String,
)

/** One workspace card bound to a machine directory in `GET`/`POST /api/v1/workspace-board`. */
@KeepGeneratedSerializer
@Serializable(with = WorkspaceBoardCardSerializer::class)
data class WorkspaceBoardCard(
    val id: String,
    @SerialName("machine_id") val machineId: String,
    @SerialName("workspace_id") val workspaceId: String,
    val title: String,
    val cwd: String,
    val source: String,
    @SerialName("source_id") val sourceId: String? = null,
    val branch: String? = null,
    @SerialName("column_id") val columnId: String,
    val pinned: Boolean = false,
    val archived: Boolean = false,
)

/** Full board response of `GET`/`POST /api/v1/workspace-board`. */
@KeepGeneratedSerializer
@Serializable(with = WorkspaceBoardStateSerializer::class)
data class WorkspaceBoardState(
    val revision: Long = 0L,
    val columns: List<WorkspaceBoardColumn> = emptyList(),
    val cards: List<WorkspaceBoardCard> = emptyList(),
    @SerialName("can_write") val canWrite: Boolean = false,
    @SerialName("batch_cards") val batchCards: Boolean = false,
    val activity: Boolean = false,
)

/** One reversible card edit inside a `batch_cards` mutation (`server/internal/workspaceboard/board.go`). */
@KeepGeneratedSerializer
@Serializable(with = WorkspaceBoardCardChangeSerializer::class)
data class WorkspaceBoardCardChange(
    val id: String,
    @SerialName("column_id") val columnId: String? = null,
    @SerialName("before_id") val beforeId: String? = null,
    val pinned: Boolean? = null,
    val archived: Boolean? = null,
)

/** Mutation request body for `POST /api/v1/workspace-board`. */
@KeepGeneratedSerializer
@Serializable(with = WorkspaceBoardMutationSerializer::class)
data class WorkspaceBoardMutation(
    val revision: Long,
    @WireEnum(
        WorkspaceBoardAction.ADD_CARD,
        WorkspaceBoardAction.UPDATE_CARD,
        WorkspaceBoardAction.MOVE_CARD,
        WorkspaceBoardAction.ADD_COLUMN,
        WorkspaceBoardAction.UPDATE_COLUMN,
        WorkspaceBoardAction.MOVE_COLUMN,
        WorkspaceBoardAction.DELETE_COLUMN,
        WorkspaceBoardAction.BATCH_CARDS,
    )
    val action: String,
    val id: String? = null,
    @SerialName("column_id") val columnId: String? = null,
    @SerialName("before_id") val beforeId: String? = null,
    val title: String? = null,
    val pinned: Boolean? = null,
    val archived: Boolean? = null,
    @SerialName("machine_id") val machineId: String? = null,
    @SerialName("workspace_id") val workspaceId: String? = null,
    val cwd: String? = null,
    @SerialName("move_to") val moveTo: String? = null,
    val changes: List<WorkspaceBoardCardChange>? = null,
    @SerialName("create_directory") val createDirectory: Boolean? = null,
    @WireEnum(WorkspaceBoardDesktopApp.CODEX_APP, WorkspaceBoardDesktopApp.CLAUDE_DESKTOP)
    @SerialName("desktop_app") val desktopApp: String? = null,
)

/** One per-machine discovery error entry from `GET /api/v1/workspaces`. */
@KeepGeneratedSerializer
@Serializable(with = WorkspaceCatalogErrorSerializer::class)
data class WorkspaceCatalogError(
    @SerialName("machine_id") val machineId: String = "",
    val error: String = "",
    val source: String? = null,
)

/** Full response of `GET /api/v1/workspaces` for the Workspace Board catalog. */
@KeepGeneratedSerializer
@Serializable(with = WorkspaceCatalogResponseSerializer::class)
data class WorkspaceCatalogResponse(
    val stale: Boolean = false,
    val workspaces: List<AgentWorkspace> = emptyList(),
    val errors: List<WorkspaceCatalogError> = emptyList(),
)

/** Historical presentation snapshot in `WorkspaceBoardActivityChange.before`/`after`. */
@KeepGeneratedSerializer
@Serializable(with = WorkspaceBoardActivityValueSerializer::class)
data class WorkspaceBoardActivityValue(
    val title: String = "",
    @SerialName("column_id") val columnId: String? = null,
    @SerialName("column_title") val columnTitle: String? = null,
    val pinned: Boolean? = null,
    val archived: Boolean? = null,
)

/** One diff item inside `GET /api/v1/workspace-board/activity/{revision}`. */
@KeepGeneratedSerializer
@Serializable(with = WorkspaceBoardActivityChangeSerializer::class)
data class WorkspaceBoardActivityChange(
    @WireEnum(
        WorkspaceBoardActivityKind.CARD_ADDED,
        WorkspaceBoardActivityKind.CARD_REMOVED,
        WorkspaceBoardActivityKind.CARD_UPDATED,
        WorkspaceBoardActivityKind.COLUMN_ADDED,
        WorkspaceBoardActivityKind.COLUMN_REMOVED,
        WorkspaceBoardActivityKind.COLUMN_RENAMED,
        WorkspaceBoardActivityKind.CARDS_REORDERED,
        WorkspaceBoardActivityKind.COLUMNS_REORDERED,
    )
    val kind: String = WorkspaceBoardActivityKind.UNKNOWN,
    val id: String? = null,
    val title: String? = null,
    val fields: List<String> = emptyList(),
    val before: WorkspaceBoardActivityValue? = null,
    val after: WorkspaceBoardActivityValue? = null,
    @SerialName("card_ids") val cardIds: List<String> = emptyList(),
)

/** One summary row inside `GET /api/v1/workspace-board/activity`. */
@KeepGeneratedSerializer
@Serializable(with = WorkspaceBoardActivitySummarySerializer::class)
data class WorkspaceBoardActivitySummary(
    val revision: String,
    @WireTime val at: String = "",
    @SerialName("change_count") val changeCount: Int = 0,
    @SerialName("card_count") val cardCount: Int = 0,
    val kinds: List<String> = emptyList(),
) {
    /** Epoch milliseconds parsed with [parseTime] (safe for RFC3339 offsets on Android 12/13). */
    fun atEpochMillis(): Long = parseTime(at)?.toEpochMilli() ?: 0L
}

/** Response of `GET /api/v1/workspace-board/activity`. */
@KeepGeneratedSerializer
@Serializable(with = WorkspaceBoardActivityPageSerializer::class)
data class WorkspaceBoardActivityPage(
    val entries: List<WorkspaceBoardActivitySummary> = emptyList(),
    @SerialName("next_cursor") val nextCursor: String? = null,
    @SerialName("latest_revision") val latestRevision: String = "0",
    @SerialName("oldest_revision") val oldestRevision: String? = null,
    @SerialName("retention_limit") val retentionLimit: Int = 0,
)

/** Response of `GET /api/v1/workspace-board/activity/{revision}`. */
@KeepGeneratedSerializer
@Serializable(with = WorkspaceBoardActivityDetailSerializer::class)
data class WorkspaceBoardActivityDetail(
    val revision: String,
    @WireTime val at: String = "",
    val changes: List<WorkspaceBoardActivityChange> = emptyList(),
    val total: Int = 0,
    @SerialName("next_offset") val nextOffset: Int? = null,
) {
    /** Epoch milliseconds parsed with [parseTime] (safe for RFC3339 offsets on Android 12/13). */
    fun atEpochMillis(): Long = parseTime(at)?.toEpochMilli() ?: 0L
}

/**
 * Exact wire encoding helpers for `POST /api/v1/workspace-board` and `PUT /api/v1/workspace-board/settings`.
 * The Go server runs `json.NewDecoder(...).DisallowUnknownFields()` and rejects any extra keys on `batch_cards`.
 */
object WorkspaceBoardWire {
    fun encodeSettingsUpdate(enabled: Boolean): String = buildJsonObject {
        put("enabled", enabled)
    }.toString()

    fun encodeMutation(mutation: WorkspaceBoardMutation): String = buildJsonObject {
        put("revision", mutation.revision)
        put("action", mutation.action)
        if (mutation.action == WorkspaceBoardAction.BATCH_CARDS) {
            put("changes", buildJsonArray {
                mutation.changes.orEmpty().forEach { change ->
                    add(buildJsonObject {
                        put("id", change.id)
                        change.columnId?.let { put("column_id", it) }
                        change.beforeId?.let { put("before_id", it) }
                        change.pinned?.let { put("pinned", it) }
                        change.archived?.let { put("archived", it) }
                    })
                }
            })
            return@buildJsonObject
        }
        mutation.id?.let { put("id", it) }
        mutation.columnId?.let { put("column_id", it) }
        mutation.beforeId?.let { put("before_id", it) }
        mutation.title?.let { put("title", it) }
        mutation.pinned?.let { put("pinned", it) }
        mutation.archived?.let { put("archived", it) }
        mutation.machineId?.let { put("machine_id", it) }
        mutation.workspaceId?.let { put("workspace_id", it) }
        mutation.cwd?.let { put("cwd", it) }
        mutation.moveTo?.let { put("move_to", it) }
        if (mutation.createDirectory == true) put("create_directory", true)
        mutation.desktopApp?.takeIf(String::isNotBlank)?.let { put("desktop_app", it) }
    }.toString()

    /** Tolerant catalog decoder matching `GET /api/v1/workspaces` (tolerates absent `errors` or `stale`). */
    fun decodeCatalogResponse(raw: String): WorkspaceCatalogResponse {
        val obj = JsonCodec.parseToJsonElement(raw) as? JsonObject
            ?: throw IllegalStateException("Malformed workspace catalog")
        val stale = (obj["stale"] as? JsonPrimitive)?.booleanOrNull == true
        val workspacesArray = obj["workspaces"] as? JsonArray ?: JsonArray(emptyList())
        val workspaces = JsonCodec.decodeFromJsonElement(
            kotlinx.serialization.builtins.ListSerializer(AgentWorkspace.serializer()),
            workspacesArray,
        )
        val errorsElement: JsonElement? = obj["errors"]
        val errors = when (errorsElement) {
            null, JsonNull -> emptyList()
            is JsonArray -> errorsElement.mapNotNull { element ->
                runCatching {
                    JsonCodec.decodeFromJsonElement(WorkspaceCatalogError.serializer(), element)
                }.getOrNull()?.takeIf { it.machineId.isNotBlank() || it.error.isNotBlank() }
            }
            else -> emptyList()
        }
        return WorkspaceCatalogResponse(stale = stale, workspaces = workspaces, errors = errors)
    }
}

object WorkspaceBoardSettingsSerializer : WireSerializer<WorkspaceBoardSettings>(WorkspaceBoardSettings.generatedSerializer())
object WorkspaceBoardColumnSerializer : WireSerializer<WorkspaceBoardColumn>(WorkspaceBoardColumn.generatedSerializer())
object WorkspaceBoardCardSerializer : WireSerializer<WorkspaceBoardCard>(WorkspaceBoardCard.generatedSerializer())
object WorkspaceBoardStateSerializer : WireSerializer<WorkspaceBoardState>(WorkspaceBoardState.generatedSerializer())
object WorkspaceBoardCardChangeSerializer : WireSerializer<WorkspaceBoardCardChange>(WorkspaceBoardCardChange.generatedSerializer())
object WorkspaceBoardMutationSerializer : WireSerializer<WorkspaceBoardMutation>(WorkspaceBoardMutation.generatedSerializer())
object WorkspaceCatalogErrorSerializer : WireSerializer<WorkspaceCatalogError>(WorkspaceCatalogError.generatedSerializer())
object WorkspaceCatalogResponseSerializer : WireSerializer<WorkspaceCatalogResponse>(WorkspaceCatalogResponse.generatedSerializer())
object WorkspaceBoardActivityValueSerializer : WireSerializer<WorkspaceBoardActivityValue>(WorkspaceBoardActivityValue.generatedSerializer())
object WorkspaceBoardActivityChangeSerializer : WireSerializer<WorkspaceBoardActivityChange>(WorkspaceBoardActivityChange.generatedSerializer())
object WorkspaceBoardActivitySummarySerializer : WireSerializer<WorkspaceBoardActivitySummary>(WorkspaceBoardActivitySummary.generatedSerializer())
object WorkspaceBoardActivityPageSerializer : WireSerializer<WorkspaceBoardActivityPage>(WorkspaceBoardActivityPage.generatedSerializer())
object WorkspaceBoardActivityDetailSerializer : WireSerializer<WorkspaceBoardActivityDetail>(WorkspaceBoardActivityDetail.generatedSerializer())
