package persona.core.contracts.api

import persona.core.contracts.WorkspaceBoardActivityDetail
import persona.core.contracts.WorkspaceBoardActivityPage
import persona.core.contracts.WorkspaceBoardMutation
import persona.core.contracts.WorkspaceBoardSettings
import persona.core.contracts.WorkspaceBoardState
import persona.core.contracts.WorkspaceCatalogResponse

/** Result of reading or updating `GET`/`PUT /api/v1/workspace-board/settings`. */
sealed interface WorkspaceBoardSettingResult {
    data class Loaded(val settings: WorkspaceBoardSettings) : WorkspaceBoardSettingResult
    /** Hub does not expose the switch (404/409/501 on older hubs). */
    data object Unsupported : WorkspaceBoardSettingResult
    data class Failed(val message: String) : WorkspaceBoardSettingResult
}

/** Result of `GET /api/v1/workspace-board`. */
sealed interface WorkspaceBoardReadResult {
    data class Loaded(val board: WorkspaceBoardState) : WorkspaceBoardReadResult
    /** Hub does not support the workflow board (404, 501, or 503 `not_supported`). */
    data object Unsupported : WorkspaceBoardReadResult
    data class ReadOnly(val message: String) : WorkspaceBoardReadResult
    data class Failed(val message: String) : WorkspaceBoardReadResult
}

/** Result of `POST /api/v1/workspace-board`. */
sealed interface WorkspaceBoardMutateResult {
    data class Saved(val board: WorkspaceBoardState) : WorkspaceBoardMutateResult
    /** Revision mismatch (HTTP 409); caller must reload the authoritative board. */
    data class Conflict(val message: String) : WorkspaceBoardMutateResult
    data class ReadOnly(val message: String) : WorkspaceBoardMutateResult
    data object Unsupported : WorkspaceBoardMutateResult
    data class Failed(val message: String) : WorkspaceBoardMutateResult
}

/** Result of `GET /api/v1/workspace-board/activity`. */
sealed interface WorkspaceBoardActivityPageResult {
    data class Loaded(val page: WorkspaceBoardActivityPage) : WorkspaceBoardActivityPageResult
    data object Unsupported : WorkspaceBoardActivityPageResult
    data class Failed(val message: String) : WorkspaceBoardActivityPageResult
}

/** Result of `GET /api/v1/workspace-board/activity/{revision}`. */
sealed interface WorkspaceBoardActivityDetailResult {
    data class Loaded(val detail: WorkspaceBoardActivityDetail) : WorkspaceBoardActivityDetailResult
    data object NotFound : WorkspaceBoardActivityDetailResult
    data object Unsupported : WorkspaceBoardActivityDetailResult
    data class Failed(val message: String) : WorkspaceBoardActivityDetailResult
}

/**
 * Hub API contract for the Workspace Board (`server/internal/assistantwire/board.go`):
 * - `GET`/`PUT /api/v1/workspace-board/settings`
 * - `GET`/`POST /api/v1/workspace-board`
 * - `GET /api/v1/workspaces`
 * - `GET /api/v1/workspace-board/activity`
 * - `GET /api/v1/workspace-board/activity/{revision}`
 *
 * Every method is abstract so all production implementations must override explicitly without fallback traps.
 */
interface WorkspaceBoardApi {
    suspend fun readSettings(): WorkspaceBoardSettingResult
    suspend fun putSettings(enabled: Boolean): WorkspaceBoardSettingResult
    suspend fun readBoard(): WorkspaceBoardReadResult
    suspend fun mutateBoard(mutation: WorkspaceBoardMutation): WorkspaceBoardMutateResult
    suspend fun listWorkspaces(fresh: Boolean = false): WorkspaceCatalogResponse
    suspend fun readActivity(before: String? = null, limit: Int = 20, cardId: String? = null): WorkspaceBoardActivityPageResult
    suspend fun readActivityDetail(revision: String, offset: Int = 0, limit: Int = 30): WorkspaceBoardActivityDetailResult
}
