package persona.core.hub

import java.net.URLEncoder
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.withContext
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.RequestBody.Companion.toRequestBody
import persona.core.contracts.JsonCodec
import persona.core.contracts.WorkspaceBoardActivityDetail
import persona.core.contracts.WorkspaceBoardActivityPage
import persona.core.contracts.WorkspaceBoardMutation
import persona.core.contracts.WorkspaceBoardSettings
import persona.core.contracts.WorkspaceBoardState
import persona.core.contracts.WorkspaceBoardWire
import persona.core.contracts.WorkspaceCatalogResponse
import persona.core.contracts.api.RequestManager
import persona.core.contracts.api.WorkspaceBoardActivityDetailResult
import persona.core.contracts.api.WorkspaceBoardActivityPageResult
import persona.core.contracts.api.WorkspaceBoardApi
import persona.core.contracts.api.WorkspaceBoardMutateResult
import persona.core.contracts.api.WorkspaceBoardReadResult
import persona.core.contracts.api.WorkspaceBoardSettingResult

/**
 * Sole production HTTP transport for the Workspace Board (`server/internal/assistantwire/board.go`),
 * scoped to the default manager (`RequestManager("")`, matching Web `defaultManager()`).
 */
class HttpWorkspaceBoardApi(
    private val connection: OkHttpHubConnection,
    private val isCurrent: () -> Boolean = { true },
) : WorkspaceBoardApi {

    override suspend fun readSettings(): WorkspaceBoardSettingResult = withContext(RequestManager("")) {
        if (!isCurrent()) throw CancellationException("Pairing changed")
        try {
            val raw = connection.request(SETTINGS_PATH, "GET").use { response ->
                if (!isCurrent()) throw CancellationException("Pairing changed")
                response.body?.string().orEmpty()
            }
            WorkspaceBoardSettingResult.Loaded(JsonCodec.decodeFromString<WorkspaceBoardSettings>(raw))
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (failure: HubFailure) {
            if (isSettingsUnsupported(failure)) WorkspaceBoardSettingResult.Unsupported
            else WorkspaceBoardSettingResult.Failed(failureMessage(failure))
        } catch (error: Exception) {
            WorkspaceBoardSettingResult.Failed(error.message.orEmpty().ifBlank { "Unable to read settings" })
        }
    }

    override suspend fun putSettings(enabled: Boolean): WorkspaceBoardSettingResult = withContext(RequestManager("")) {
        if (!isCurrent()) throw CancellationException("Pairing changed")
        val payload = WorkspaceBoardWire.encodeSettingsUpdate(enabled)
        try {
            val raw = connection.request(SETTINGS_PATH, "PUT", payload.toRequestBody(JsonMediaType)).use { response ->
                if (!isCurrent()) throw CancellationException("Pairing changed")
                response.body?.string().orEmpty()
            }
            WorkspaceBoardSettingResult.Loaded(JsonCodec.decodeFromString<WorkspaceBoardSettings>(raw))
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (failure: HubFailure) {
            if (isSettingsUnsupported(failure)) WorkspaceBoardSettingResult.Unsupported
            else WorkspaceBoardSettingResult.Failed(failureMessage(failure))
        } catch (error: Exception) {
            WorkspaceBoardSettingResult.Failed(error.message.orEmpty().ifBlank { "Unable to update settings" })
        }
    }

    override suspend fun readBoard(): WorkspaceBoardReadResult = withContext(RequestManager("")) {
        if (!isCurrent()) throw CancellationException("Pairing changed")
        try {
            val raw = connection.request(BOARD_PATH, "GET").use { response ->
                if (!isCurrent()) throw CancellationException("Pairing changed")
                response.body?.string().orEmpty()
            }
            WorkspaceBoardReadResult.Loaded(JsonCodec.decodeFromString<WorkspaceBoardState>(raw))
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (failure: HubFailure) {
            when {
                isBoardUnsupported(failure) -> WorkspaceBoardReadResult.Unsupported
                failure.status == 403 -> WorkspaceBoardReadResult.ReadOnly(failureMessage(failure))
                else -> WorkspaceBoardReadResult.Failed(failureMessage(failure))
            }
        } catch (error: Exception) {
            WorkspaceBoardReadResult.Failed(error.message.orEmpty().ifBlank { "Unable to read workspace board" })
        }
    }

    override suspend fun mutateBoard(mutation: WorkspaceBoardMutation): WorkspaceBoardMutateResult = withContext(RequestManager("")) {
        if (!isCurrent()) throw CancellationException("Pairing changed")
        val payload = WorkspaceBoardWire.encodeMutation(mutation)
        try {
            val raw = connection.request(BOARD_PATH, "POST", payload.toRequestBody(JsonMediaType)).use { response ->
                if (!isCurrent()) throw CancellationException("Pairing changed")
                response.body?.string().orEmpty()
            }
            WorkspaceBoardMutateResult.Saved(JsonCodec.decodeFromString<WorkspaceBoardState>(raw))
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (failure: HubFailure) {
            when {
                failure.status == 409 -> WorkspaceBoardMutateResult.Conflict(failureMessage(failure))
                failure.status == 403 -> WorkspaceBoardMutateResult.ReadOnly(failureMessage(failure))
                isBoardUnsupported(failure) -> WorkspaceBoardMutateResult.Unsupported
                else -> WorkspaceBoardMutateResult.Failed(failureMessage(failure))
            }
        } catch (error: Exception) {
            WorkspaceBoardMutateResult.Failed(error.message.orEmpty().ifBlank { "Unable to update workspace board" })
        }
    }

    override suspend fun listWorkspaces(fresh: Boolean): WorkspaceCatalogResponse = withContext(RequestManager("")) {
        if (!isCurrent()) throw CancellationException("Pairing changed")
        val path = if (fresh) "$WORKSPACES_PATH?fresh=1" else WORKSPACES_PATH
        try {
            val raw = connection.request(path, "GET").use { response ->
                if (!isCurrent()) throw CancellationException("Pairing changed")
                response.body?.string().orEmpty()
            }
            WorkspaceBoardWire.decodeCatalogResponse(raw)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (failure: HubFailure) {
            if (failure.status == 404 || failure.status == 501) WorkspaceCatalogResponse()
            else throw failure
        }
    }

    override suspend fun readActivity(
        before: String?,
        limit: Int,
        cardId: String?,
    ): WorkspaceBoardActivityPageResult = withContext(RequestManager("")) {
        if (!isCurrent()) throw CancellationException("Pairing changed")
        val params = buildList {
            add("limit=${limit.coerceIn(1, 50)}")
            before?.takeIf(String::isNotBlank)?.let { add("before=${encodeQuery(it)}") }
            cardId?.takeIf(String::isNotBlank)?.let { add("card_id=${encodeQuery(it)}") }
        }.joinToString("&")
        try {
            val raw = connection.request("$ACTIVITY_PATH?$params", "GET").use { response ->
                if (!isCurrent()) throw CancellationException("Pairing changed")
                response.body?.string().orEmpty()
            }
            WorkspaceBoardActivityPageResult.Loaded(JsonCodec.decodeFromString<WorkspaceBoardActivityPage>(raw))
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (failure: HubFailure) {
            if (isBoardUnsupported(failure)) WorkspaceBoardActivityPageResult.Unsupported
            else WorkspaceBoardActivityPageResult.Failed(failureMessage(failure))
        } catch (error: Exception) {
            WorkspaceBoardActivityPageResult.Failed(error.message.orEmpty().ifBlank { "Unable to read activity" })
        }
    }

    override suspend fun readActivityDetail(
        revision: String,
        offset: Int,
        limit: Int,
    ): WorkspaceBoardActivityDetailResult = withContext(RequestManager("")) {
        if (!isCurrent()) throw CancellationException("Pairing changed")
        val encodedRevision = encodePathSegment(revision)
        val path = "$ACTIVITY_PATH/$encodedRevision?offset=${offset.coerceAtLeast(0)}&limit=${limit.coerceIn(1, 100)}"
        try {
            val raw = connection.request(path, "GET").use { response ->
                if (!isCurrent()) throw CancellationException("Pairing changed")
                response.body?.string().orEmpty()
            }
            WorkspaceBoardActivityDetailResult.Loaded(JsonCodec.decodeFromString<WorkspaceBoardActivityDetail>(raw))
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (failure: HubFailure) {
            when {
                failure.status == 404 && failure.code == "activity_not_found" -> WorkspaceBoardActivityDetailResult.NotFound
                isBoardUnsupported(failure) -> WorkspaceBoardActivityDetailResult.Unsupported
                else -> WorkspaceBoardActivityDetailResult.Failed(failureMessage(failure))
            }
        } catch (error: Exception) {
            WorkspaceBoardActivityDetailResult.Failed(error.message.orEmpty().ifBlank { "Unable to read activity details" })
        }
    }

    private fun isSettingsUnsupported(failure: HubFailure): Boolean =
        failure.status == 404 || failure.status == 405 || failure.status == 409 || failure.status == 501

    private fun isBoardUnsupported(failure: HubFailure): Boolean =
        failure.status == 404 || failure.status == 405 || failure.status == 501 ||
            (failure.status == 503 && failure.code == "not_supported")

    private fun failureMessage(failure: HubFailure): String =
        failure.detail?.takeIf(String::isNotBlank)
            ?: failure.message.takeIf(String::isNotBlank)
            ?: failure.original?.takeIf(String::isNotBlank)
            ?: "HTTP ${failure.status ?: 0}"

    private fun encodeQuery(value: String): String = URLEncoder.encode(value, "UTF-8")

    private fun encodePathSegment(value: String): String =
        URLEncoder.encode(value, "UTF-8").replace("+", "%20")

    private companion object {
        const val BOARD_PATH = "/api/v1/workspace-board"
        const val SETTINGS_PATH = "/api/v1/workspace-board/settings"
        const val ACTIVITY_PATH = "/api/v1/workspace-board/activity"
        const val WORKSPACES_PATH = "/api/v1/workspaces"
        val JsonMediaType = "application/json; charset=utf-8".toMediaType()
    }
}
