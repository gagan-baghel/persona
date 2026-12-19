package persona.core.contracts.api

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import java.io.IOException

/** Maximum number of sessions accepted by `POST /api/v1/machines/{mid}/spaces/close`. */
const val SPACE_CLOSE_MAX_AGENTS = 200

/** Default server undo window (10 minutes) when `undo_expires_at` is absent or unparseable. */
const val SPACE_CLOSE_UNDO_WINDOW_MS = 10L * 60L * 1000L

/**
 * Preview body for `POST /api/v1/machines/{mid}/spaces/close` (docs/protocol/protocol.md "Close a space").
 * [sessions] must include every live Agent of [workspaceId] on that computer so the hub does not refuse with
 * `409 space_changed`.
 */
data class SpaceClosePreviewRequest(
    val sessions: List<String>,
    val workspaceId: String? = null,
    val kind: String? = null,
)

/**
 * One Agent's previewed or confirmed outcome in a Close Space response.
 * Preview outcomes: `close`, `archive`, `blocked`, `gone`.
 * Confirm outcomes: `closed`, `not_running`, `refused`, `offline`, `failed`, `blocked`, `gone`.
 */
@Serializable
data class SpaceCloseAgent(
    @SerialName("session_id") val sessionId: String,
    val title: String = "",
    val outcome: String = "",
    val archived: Boolean = false,
    val reason: String? = null,
    val detail: String? = null,
)

/**
 * The terminal workspace's previewed or confirmed disposition in a Close Space response.
 * Preview actions: `close`, `keep`. Confirm actions: `closed`, `keep`.
 */
@Serializable
data class SpaceCloseWorkspace(
    @SerialName("workspace_id") val workspaceId: String = "",
    val kind: String? = null,
    val action: String = "",
    val path: String? = null,
    val worktree: Boolean = false,
    val branch: String? = null,
    val dirty: Int = 0,
    val reason: String? = null,
    val detail: String? = null,
)

/** Preview answer for `POST /api/v1/machines/{mid}/spaces/close` (`{preview: true, ...}`). */
@Serializable
data class SpaceClosePreview(
    val ready: Boolean = false,
    val token: String? = null,
    @SerialName("expires_at") val expiresAt: String? = null,
    val agents: List<SpaceCloseAgent> = emptyList(),
    val workspace: SpaceCloseWorkspace? = null,
)

/** Confirmation answer for `POST /api/v1/machines/{mid}/spaces/close` (`{token}`). */
@Serializable
data class SpaceCloseResult(
    val agents: List<SpaceCloseAgent> = emptyList(),
    val workspace: SpaceCloseWorkspace? = null,
    @SerialName("undo_token") val undoToken: String? = null,
    @SerialName("undo_expires_at") val undoExpiresAt: String? = null,
) {
    /** True when any Agent remained open or a workspace slated to close stayed open. */
    fun isIncomplete(preview: SpaceClosePreview): Boolean =
        agents.any { it.outcome !in COMPLETED_AGENT_OUTCOMES } ||
            (preview.workspace?.action == "close" && workspace?.action != "closed")

    companion object {
        private val COMPLETED_AGENT_OUTCOMES = setOf("closed", "not_running", "gone")
    }
}

/** Undo answer for `POST /api/v1/machines/{mid}/spaces/close` (`{undo_token}`). */
@Serializable
data class SpaceCloseUndoResult(
    val restored: List<String> = emptyList(),
    val failed: List<SpaceCloseAgent> = emptyList(),
)

/** Classified error kinds returned by `POST /api/v1/machines/{mid}/spaces/close`. */
enum class SpaceCloseErrorKind {
    AgentBusy,
    SpaceChanged,
    PreviewExpired,
    UndoExpired,
    Forbidden,
    Unsupported,
    Other,
    ;

    /** True when the failure is recoverable by requesting and reviewing a fresh preview. */
    val needsFreshPreview: Boolean
        get() = this == AgentBusy || this == SpaceChanged || this == PreviewExpired
}

/** Classifies HTTP status and server error code for Close Space responses. */
fun classifySpaceCloseError(status: Int?, code: String?): SpaceCloseErrorKind = when {
    status == 409 && code == "agent_busy" -> SpaceCloseErrorKind.AgentBusy
    status == 409 && code == "space_changed" -> SpaceCloseErrorKind.SpaceChanged
    status == 410 && code == "preview_expired" -> SpaceCloseErrorKind.PreviewExpired
    status == 410 && code == "undo_expired" -> SpaceCloseErrorKind.UndoExpired
    status == 403 -> SpaceCloseErrorKind.Forbidden
    status in setOf(404, 405, 501) -> SpaceCloseErrorKind.Unsupported
    else -> SpaceCloseErrorKind.Other
}

/** Typed failure for Close Space preview, confirm, and undo requests. */
class SpaceCloseException(
    val kind: SpaceCloseErrorKind,
    val status: Int? = null,
    val code: String? = null,
    val serverMessage: String? = null,
    cause: Throwable? = null,
) : IOException(serverMessage ?: kind.name, cause) {
    val needsFreshPreview: Boolean get() = kind.needsFreshPreview
}
