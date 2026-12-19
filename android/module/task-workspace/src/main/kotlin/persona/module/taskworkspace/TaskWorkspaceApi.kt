package persona.module.taskworkspace

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import kotlinx.serialization.SerializationException
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import persona.core.contracts.generated.TaskList
import persona.core.contracts.generated.TodoBoardProjection
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import persona.core.hub.ManagerHeader
import persona.core.hub.awaitResponse

/**
 * Classified outcome for Task Workspace requests, explicitly separating:
 * - [Loaded]: authoritative server payload
 * - [Unavailable]: module disabled or older hub (HTTP 404/501, or 503 module unavailable)
 * - [Offline]: target assistant offline or unreachable (HTTP 503 assistant_offline, or network error)
 * - [Conflict]: HTTP 409 state/concurrency conflict requiring refresh
 * - [Failed]: other transport/server/validation failures
 */
sealed interface TaskWorkspaceOutcome<out T> {
    data class Loaded<T>(val value: T) : TaskWorkspaceOutcome<T>
    data class Unavailable(val message: String? = null) : TaskWorkspaceOutcome<Nothing>
    data class Offline(val message: String? = null) : TaskWorkspaceOutcome<Nothing>
    data class Conflict(val message: String? = null, val code: String? = null) : TaskWorkspaceOutcome<Nothing>
    data class Failed(val error: Throwable, val message: String? = null) : TaskWorkspaceOutcome<Nothing>
}

internal fun classifyWorkspaceFailure(error: Throwable): TaskWorkspaceOutcome<Nothing> {
    if (error is CancellationException) throw error
    val hub = when (error) {
        is HubFailure -> error
        else -> HubFailure.from(error)
    }
    val detail = hub.userMessage?.takeIf { it.isNotBlank() }
        ?: hub.detail?.takeIf { it.isNotBlank() }
        ?: hub.message.takeIf { it.isNotBlank() }
    val status = hub.status
    val code = hub.code?.lowercase()
    return when {
        status == 409 -> TaskWorkspaceOutcome.Conflict(message = detail, code = hub.code)
        status == 404 || status == 501 -> TaskWorkspaceOutcome.Unavailable(message = detail)
        status == 503 && isOfflineCodeOrDetail(code, detail, hub.body) -> TaskWorkspaceOutcome.Offline(message = detail)
        status == 503 -> TaskWorkspaceOutcome.Unavailable(message = detail)
        hub.kind in OfflineHubErrors -> TaskWorkspaceOutcome.Offline(message = detail)
        else -> TaskWorkspaceOutcome.Failed(error = error, message = detail)
    }
}

private val OfflineHubErrors = setOf(
    HubError.NoNetwork,
    HubError.Unreachable,
    HubError.ConnectionRefused,
    HubError.AddressNotFound,
    HubError.Timeout,
)

private val OfflineCodes = setOf(
    "assistant_offline",
    "manager_offline",
    "offline",
)

private fun isOfflineCodeOrDetail(code: String?, detail: String?, body: String?): Boolean {
    if (code != null && code in OfflineCodes) return true
    val combined = listOfNotNull(detail, body).joinToString(" ").lowercase()
    return "assistant_offline" in combined || "manager_offline" in combined || "offline" in combined
}

internal suspend inline fun <T> runWorkspaceCall(block: () -> T): TaskWorkspaceOutcome<T> = try {
    TaskWorkspaceOutcome.Loaded(block())
} catch (cancel: CancellationException) {
    throw cancel
} catch (error: Throwable) {
    classifyWorkspaceFailure(error)
}

/**
 * Hub HTTP contract for the Task Workspace module (`/api/v1/modules/task-workspace/`, Refs #19908).
 * When [manager] is non-blank, requests forward `X-Persona-Manager`.
 */
interface TaskWorkspaceApi {
    suspend fun getBoard(query: WorkspaceBoardQuery = WorkspaceBoardQuery(), manager: String? = null): TodoBoardProjection
    suspend fun getHistory(query: WorkspaceHistoryQuery = WorkspaceHistoryQuery(), manager: String? = null): WorkspaceHistoryPage
    suspend fun getDirections(manager: String? = null): WorkspaceDirectionsResponse
    suspend fun getWorkspaceProfile(manager: String? = null): WorkspaceProfileResponse
    suspend fun getRepositories(manager: String? = null): WorkspaceRepositoriesResponse
    suspend fun getOpenTasks(limit: Int = 200, manager: String? = null): TaskList
    suspend fun reorganize(request: WorkspaceReorganizeRequest, manager: String? = null): WorkspaceReorganizeResult
    suspend fun getHierarchy(taskId: String, manager: String? = null): WorkspaceHierarchy
    suspend fun setParent(taskId: String, partOf: String, manager: String? = null): WorkspaceHierarchyLink
    suspend fun detachParent(taskId: String, manager: String? = null): WorkspaceHierarchyLink
    suspend fun splitTask(taskId: String, request: WorkspaceSplitRequest, manager: String? = null): WorkspaceSplitResult
    suspend fun mergeTasks(targetId: String, request: WorkspaceMergeRequest, manager: String? = null): WorkspaceMergeResult
    suspend fun getDecisionGroups(manager: String? = null): WorkspaceDecisionGroups
    suspend fun submitDecisionBatch(batch: WorkspaceDecisionBatch, manager: String? = null): WorkspaceDecisionReceipt
    suspend fun getWriteConflicts(taskId: String? = null, manager: String? = null): WorkspaceWriteConflicts
    suspend fun getMergeTrain(manager: String? = null): WorkspaceMergeTrainSnapshot
}

class HttpTaskWorkspaceApi(
    baseUrl: String,
    private val token: String,
    client: OkHttpClient,
    private val isCurrent: () -> Boolean = { true },
    private val dispatcher: CoroutineDispatcher = Dispatchers.Default,
) : TaskWorkspaceApi {
    private val base = baseUrl.toHttpUrl()
    private val http = client.newBuilder()
        .followRedirects(false)
        .followSslRedirects(false)
        .retryOnConnectionFailure(false)
        .build()

    private fun checkScope() {
        if (!isCurrent()) throw CancellationException("Pairing changed")
    }

    private fun cleanSegment(id: String, label: String): String {
        val clean = id.trim()
        require(clean.isNotEmpty() && clean != "." && clean != ".." && '/' !in clean && '\\' !in clean) {
            "Invalid $label"
        }
        return clean
    }

    private fun workspaceUrl(vararg segments: String): HttpUrl.Builder =
        base.newBuilder()
            .addPathSegments(MODULE_PREFIX)
            .apply { segments.forEach(::addPathSegment) }

    private fun requestBuilder(url: HttpUrl, manager: String?): Request.Builder = Request.Builder()
        .url(url)
        .header("Authorization", "Bearer $token")
        .apply {
            manager?.trim()?.takeIf { it.isNotEmpty() }?.let { header(ManagerHeader, it) }
        }

    private suspend fun execute(request: Request): String = withContext(dispatcher) {
        checkScope()
        val body = http.newCall(request).awaitResponse().use { response ->
            checkScope()
            if (!response.isSuccessful) throw HubFailure.from(response)
            response.body?.string() ?: throw HubFailure(HubError.Protocol)
        }
        checkScope()
        body
    }

    private inline fun <T> decode(block: () -> T): T = try {
        block()
    } catch (error: SerializationException) {
        throw HubFailure(HubError.Protocol, cause = error)
    } catch (error: IllegalArgumentException) {
        throw HubFailure(HubError.Protocol, cause = error)
    }

    override suspend fun getBoard(query: WorkspaceBoardQuery, manager: String?): TodoBoardProjection {
        val url = workspaceUrl("board").apply {
            query.direction?.trim()?.takeIf { it.isNotEmpty() }?.let { addQueryParameter("direction", it) }
            query.repositories.asSequence()
                .map(String::trim)
                .filter(String::isNotEmpty)
                .distinct()
                .forEach { addQueryParameter("repository", it) }
            if (query.includeOpenChildren) addQueryParameter("include_open_children", "true")
            if (query.stale) {
                addQueryParameter("stale", "true")
                query.staleHours?.takeIf { it.isFinite() && it > 0.0 }?.let { hours ->
                    val formatted = if (hours % 1.0 == 0.0) hours.toLong().toString() else hours.toString()
                    addQueryParameter("stale_hours", formatted)
                }
            }
        }.build()
        val body = execute(requestBuilder(url, manager).get().build())
        return decode { TaskWorkspaceJson.decodeFromString(TodoBoardProjection.serializer(), body) }
    }

    override suspend fun getHistory(query: WorkspaceHistoryQuery, manager: String?): WorkspaceHistoryPage {
        val status = if (query.status == WorkspaceHistoryStatus.Cancelled) {
            WorkspaceHistoryStatus.Cancelled
        } else {
            WorkspaceHistoryStatus.Done
        }
        val url = workspaceUrl("history").apply {
            addQueryParameter("status", status.wire)
            query.direction?.trim()?.takeIf { it.isNotEmpty() }?.let { addQueryParameter("direction", it) }
            query.repositories.asSequence()
                .map(String::trim)
                .filter(String::isNotEmpty)
                .distinct()
                .forEach { addQueryParameter("repository", it) }
            query.search?.trim()?.takeIf { it.isNotEmpty() }?.let { addQueryParameter("q", it) }
            if (query.limit in 1..100) addQueryParameter("limit", query.limit.toString())
            query.cursor?.trim()?.takeIf { it.isNotEmpty() }?.let { addQueryParameter("cursor", it) }
        }.build()
        val body = execute(requestBuilder(url, manager).get().build())
        return decode { TaskWorkspaceJson.decodeFromString(WorkspaceHistoryPage.serializer(), body) }
    }

    override suspend fun getDirections(manager: String?): WorkspaceDirectionsResponse {
        val url = workspaceUrl("directions").build()
        val body = execute(requestBuilder(url, manager).get().build())
        return decode { TaskWorkspaceJson.decodeFromString(WorkspaceDirectionsResponse.serializer(), body) }
    }

    override suspend fun getWorkspaceProfile(manager: String?): WorkspaceProfileResponse {
        val url = workspaceUrl("workspace-profiles").build()
        val body = execute(requestBuilder(url, manager).get().build())
        return decode { TaskWorkspaceJson.decodeFromString(WorkspaceProfileResponse.serializer(), body) }
    }

    override suspend fun getRepositories(manager: String?): WorkspaceRepositoriesResponse {
        val url = base.newBuilder()
            .addPathSegments(REPOSITORIES_PATH)
            .addQueryParameter("include_references", "true")
            .build()
        val body = execute(requestBuilder(url, manager).get().build())
        return decode { TaskWorkspaceJson.decodeFromString(WorkspaceRepositoriesResponse.serializer(), body) }
    }

    override suspend fun getOpenTasks(limit: Int, manager: String?): TaskList {
        val url = base.newBuilder()
            .addPathSegments(CORE_TASKS_PATH)
            .addQueryParameter("filter", "active")
            .addQueryParameter("limit", limit.coerceIn(1, 200).toString())
            .build()
        val body = execute(requestBuilder(url, manager).get().build())
        return decode { TaskWorkspaceJson.decodeFromString(TaskList.serializer(), body) }
    }

    override suspend fun reorganize(request: WorkspaceReorganizeRequest, manager: String?): WorkspaceReorganizeResult {
        val url = workspaceUrl("reorganize").build()
        val payload = TaskWorkspaceJson.encodeToString(WorkspaceReorganizeRequest.serializer(), request)
        val body = execute(requestBuilder(url, manager).post(payload.toRequestBody(JsonMediaType)).build())
        return decode { TaskWorkspaceJson.decodeFromString(WorkspaceReorganizeResult.serializer(), body) }
    }

    override suspend fun getHierarchy(taskId: String, manager: String?): WorkspaceHierarchy {
        val url = workspaceUrl("hierarchy", cleanSegment(taskId, "task id")).build()
        val body = execute(requestBuilder(url, manager).get().build())
        return decode { TaskWorkspaceJson.decodeFromString(WorkspaceHierarchy.serializer(), body) }
    }

    override suspend fun setParent(taskId: String, partOf: String, manager: String?): WorkspaceHierarchyLink {
        val cleanParent = cleanSegment(partOf, "parent task id")
        val url = workspaceUrl("hierarchy", cleanSegment(taskId, "task id")).build()
        val payload = TaskWorkspaceJson.encodeToString(
            WorkspaceHierarchySetBody.serializer(),
            WorkspaceHierarchySetBody(partOf = cleanParent),
        )
        val body = execute(requestBuilder(url, manager).put(payload.toRequestBody(JsonMediaType)).build())
        return decode { TaskWorkspaceJson.decodeFromString(WorkspaceHierarchyLink.serializer(), body) }
    }

    override suspend fun detachParent(taskId: String, manager: String?): WorkspaceHierarchyLink {
        val url = workspaceUrl("hierarchy", cleanSegment(taskId, "task id")).build()
        val body = execute(requestBuilder(url, manager).delete().build())
        return decode { TaskWorkspaceJson.decodeFromString(WorkspaceHierarchyLink.serializer(), body) }
    }

    override suspend fun splitTask(
        taskId: String,
        request: WorkspaceSplitRequest,
        manager: String?,
    ): WorkspaceSplitResult {
        val url = workspaceUrl("tasks", cleanSegment(taskId, "task id"), "split").build()
        val payload = TaskWorkspaceJson.encodeToString(WorkspaceSplitRequest.serializer(), request)
        val body = execute(requestBuilder(url, manager).post(payload.toRequestBody(JsonMediaType)).build())
        return decode { TaskWorkspaceJson.decodeFromString(WorkspaceSplitResult.serializer(), body) }
    }

    override suspend fun mergeTasks(
        targetId: String,
        request: WorkspaceMergeRequest,
        manager: String?,
    ): WorkspaceMergeResult {
        val url = workspaceUrl("tasks", cleanSegment(targetId, "task id"), "merge").build()
        val payload = TaskWorkspaceJson.encodeToString(WorkspaceMergeRequest.serializer(), request)
        val body = execute(requestBuilder(url, manager).post(payload.toRequestBody(JsonMediaType)).build())
        return decode { TaskWorkspaceJson.decodeFromString(WorkspaceMergeResult.serializer(), body) }
    }

    override suspend fun getDecisionGroups(manager: String?): WorkspaceDecisionGroups {
        val url = workspaceUrl("decisions", "groups").build()
        val body = execute(requestBuilder(url, manager).get().build())
        return decode { TaskWorkspaceJson.decodeFromString(WorkspaceDecisionGroups.serializer(), body) }
    }

    override suspend fun submitDecisionBatch(
        batch: WorkspaceDecisionBatch,
        manager: String?,
    ): WorkspaceDecisionReceipt {
        val url = workspaceUrl("decisions", "batch").build()
        val payload = TaskWorkspaceJson.encodeToString(WorkspaceDecisionBatch.serializer(), batch)
        val body = execute(requestBuilder(url, manager).post(payload.toRequestBody(JsonMediaType)).build())
        return decode { TaskWorkspaceJson.decodeFromString(WorkspaceDecisionReceipt.serializer(), body) }
    }

    override suspend fun getWriteConflicts(taskId: String?, manager: String?): WorkspaceWriteConflicts {
        val url = workspaceUrl("write-conflicts").apply {
            taskId?.trim()?.takeIf { it.isNotEmpty() }?.let { addQueryParameter("task_id", it) }
        }.build()
        val body = execute(requestBuilder(url, manager).get().build())
        return decode { TaskWorkspaceJson.decodeFromString(WorkspaceWriteConflicts.serializer(), body) }
    }

    override suspend fun getMergeTrain(manager: String?): WorkspaceMergeTrainSnapshot {
        val url = workspaceUrl("mergetrain").build()
        val body = execute(requestBuilder(url, manager).get().build())
        return decode { TaskWorkspaceJson.decodeFromString(WorkspaceMergeTrainSnapshot.serializer(), body) }
    }

    private companion object {
        const val MODULE_PREFIX = "api/v1/modules/task-workspace"
        const val REPOSITORIES_PATH = "api/v1/assistant/repositories"
        const val CORE_TASKS_PATH = "api/v1/tasks"
        val JsonMediaType = "application/json; charset=utf-8".toMediaType()
    }
}
