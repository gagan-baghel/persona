package persona.core.hub

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import kotlinx.serialization.KSerializer
import kotlinx.serialization.SerializationException
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import persona.core.contracts.JsonCodec
import persona.core.contracts.PushIntercept
import persona.core.contracts.PushInterceptsResponse
import persona.core.contracts.api.AttentionStatusResponse
import persona.core.contracts.api.AttentionUpdateRequest
import persona.core.contracts.api.PushGradingApi
import persona.core.contracts.api.UrgentCallRingStatus
import persona.core.contracts.api.WorkspaceAttentionPrefsResponse

/**
 * Hub HTTP repository for:
 * - Push grading switch (`GET` / `PUT /api/v1/push/ln-mode`)
 * - Held pushes log (`GET /api/v1/push/intercepts`)
 * - Assistant attention mode (`GET` / `PUT /api/v1/assistant/attention`)
 * - Urgent call computer ringing (`GET` / `PUT /api/v1/assistant/urgent-call`)
 * - Task workspace attention prefs (`GET` / `PUT /api/v1/modules/task-workspace/attention-prefs`)
 *
 * Enforces [isCurrent] before/after HTTP calls and decoding. Multi-manager routes attach
 * `X-Persona-Manager` only when [manager] (`choice.manager`) is non-blank.
 */
class HttpPushGradingRepository private constructor(
    private val execute: suspend (path: String, method: String, body: RequestBody?, headers: Map<String, String>) -> Response,
    private val isCurrent: () -> Boolean,
    private val dispatcher: CoroutineDispatcher,
    private val knownTodoIdsProvider: () -> Set<String>,
) : PushGradingApi {

    constructor(
        connection: OkHttpHubConnection,
        isCurrent: () -> Boolean = { true },
        dispatcher: CoroutineDispatcher = Dispatchers.Default,
        knownTodoIdsProvider: () -> Set<String> = { emptySet() },
    ) : this(
        execute = { path, method, body, headers ->
            connection.request(path, method, body, headers)
        },
        isCurrent = isCurrent,
        dispatcher = dispatcher,
        knownTodoIdsProvider = knownTodoIdsProvider,
    )

    constructor(
        baseUrl: String,
        token: String,
        client: OkHttpClient,
        isCurrent: () -> Boolean = { true },
        dispatcher: CoroutineDispatcher = Dispatchers.Default,
        knownTodoIdsProvider: () -> Set<String> = { emptySet() },
    ) : this(
        execute = fixedExecutor(baseUrl, token, client),
        isCurrent = isCurrent,
        dispatcher = dispatcher,
        knownTodoIdsProvider = knownTodoIdsProvider,
    )

    override fun knownTodoIds(): Set<String> = knownTodoIdsProvider()

    override suspend fun pushGradingEnabled(): Boolean? = try {
        val obj = readObject(call(LnModePath, "GET"))
        (obj["enabled"] as? JsonPrimitive)?.takeIf { !it.isString }?.booleanOrNull == true
    } catch (failure: HubFailure) {
        if (failure.isMissingRoute()) null else throw failure
    }

    override suspend fun setPushGradingEnabled(enabled: Boolean): Boolean {
        val body = buildJsonObject { put("enabled", enabled) }
        val obj = readObject(call(LnModePath, "PUT", body = body.toJsonBody()))
        return (obj["enabled"] as? JsonPrimitive)?.takeIf { !it.isString }?.booleanOrNull == true
    }

    override suspend fun heldPushes(): PushInterceptsResponse? = try {
        val obj = readObject(call(InterceptsPath, "GET"))
        val raw = obj["intercepts"] as? JsonArray ?: throw HubFailure(HubError.Protocol)
        val rows = decode {
            raw.mapNotNull { element ->
                runCatching { JsonCodec.decodeFromJsonElement(PushIntercept.serializer(), element) }.getOrNull()
            }
        }
        PushInterceptsResponse(rows)
    } catch (failure: HubFailure) {
        if (failure.isMissingRoute()) null else throw failure
    }

    override suspend fun attentionMode(manager: String?): AttentionStatusResponse? = try {
        read(call(AttentionPath, "GET", headers = managerHeaders(manager)), AttentionStatusResponse.serializer())
    } catch (failure: HubFailure) {
        if (failure.isMissingRoute()) null else throw failure
    }

    override suspend fun setAttentionMode(
        request: AttentionUpdateRequest,
        manager: String?,
    ): AttentionStatusResponse {
        val payload = JsonCodec.encodeToString(AttentionUpdateRequest.serializer(), request).toRequestBody(JsonMediaType)
        return read(
            call(AttentionPath, "PUT", body = payload, headers = managerHeaders(manager)),
            AttentionStatusResponse.serializer(),
        )
    }

    override suspend fun urgentCallRing(manager: String?): UrgentCallRingStatus? = try {
        val obj = readObject(call(UrgentCallPath, "GET", headers = managerHeaders(manager)))
        decodeUrgentCallRingStatus(obj)
    } catch (failure: HubFailure) {
        if (failure.isMissingRoute()) null else throw failure
    }

    override suspend fun setUrgentCallRingComputers(
        current: UrgentCallRingStatus,
        ringComputers: Boolean,
        manager: String?,
    ): UrgentCallRingStatus {
        val merged = buildJsonObject {
            current.rawSettings.forEach { (key, value) -> put(key, value) }
            put("ring_computers", ringComputers)
        }
        val obj = readObject(
            call(UrgentCallPath, "PUT", body = merged.toJsonBody(), headers = managerHeaders(manager)),
        )
        return decodeUrgentCallRingStatus(obj) ?: UrgentCallRingStatus(
            ringComputers = ringComputers,
            canWrite = current.canWrite,
            rawSettings = merged,
        )
    }

    override suspend fun workspaceAttentionPrefs(manager: String?): WorkspaceAttentionPrefsResponse? = try {
        read(
            call(WorkspaceAttentionPrefsPath, "GET", headers = managerHeaders(manager)),
            WorkspaceAttentionPrefsResponse.serializer(),
        )
    } catch (failure: HubFailure) {
        if (failure.isWorkspaceUnavailable()) null else throw failure
    }

    override suspend fun saveWorkspaceDigestWindow(
        minutes: Int,
        manager: String?,
    ): WorkspaceAttentionPrefsResponse? = try {
        val body = buildJsonObject { put("digest_window_minutes", minutes) }
        read(
            call(
                WorkspaceAttentionPrefsPath,
                "PUT",
                body = body.toJsonBody(),
                headers = managerHeaders(manager),
            ),
            WorkspaceAttentionPrefsResponse.serializer(),
        )
    } catch (failure: HubFailure) {
        if (failure.isWorkspaceUnavailable()) null else throw failure
    }

    private fun decodeUrgentCallRingStatus(obj: JsonObject): UrgentCallRingStatus? {
        val canWrite = (obj["can_write"] as? JsonPrimitive)?.takeIf { !it.isString }?.booleanOrNull ?: true
        if (!canWrite) return null
        val settings = obj["settings"] as? JsonObject ?: return null
        val ringComputers = (settings["ring_computers"] as? JsonPrimitive)?.takeIf { !it.isString }?.booleanOrNull
            ?: return null
        return UrgentCallRingStatus(
            ringComputers = ringComputers,
            canWrite = true,
            rawSettings = settings,
        )
    }

    private suspend fun call(
        path: String,
        method: String,
        body: RequestBody? = null,
        headers: Map<String, String> = emptyMap(),
    ): String {
        checkScope()
        val response = execute(path, method, body, headers)
        return response.use { res ->
            checkScope()
            if (!res.isSuccessful) throw HubFailure.from(res)
            val text = res.body?.string().orEmpty()
            checkScope()
            text
        }
    }

    private suspend fun <T> read(text: String, serializer: KSerializer<T>): T = decode {
        if (text.isBlank()) throw HubFailure(HubError.Protocol)
        try {
            JsonCodec.decodeFromString(serializer, text)
        } catch (e: SerializationException) {
            throw HubFailure(HubError.Protocol, cause = e)
        }
    }

    private suspend fun readObject(text: String): JsonObject = decode {
        if (text.isBlank()) return@decode JsonObject(emptyMap())
        try {
            JsonCodec.parseToJsonElement(text) as? JsonObject ?: throw HubFailure(HubError.Protocol)
        } catch (e: SerializationException) {
            throw HubFailure(HubError.Protocol, cause = e)
        }
    }

    private suspend fun <T> decode(block: () -> T): T = withContext(dispatcher) {
        checkScope()
        val value = block()
        checkScope()
        value
    }

    private fun checkScope() {
        if (!isCurrent()) throw CancellationException("PushGrading scope retired")
    }

    private fun HubFailure.isMissingRoute(): Boolean = status == 404 || status == 405

    private fun HubFailure.isWorkspaceUnavailable(): Boolean =
        status == 404 || status == 405 || status == 501 || status == 503

    private fun managerHeaders(manager: String?): Map<String, String> {
        val trimmed = manager?.trim().orEmpty()
        return if (trimmed.isEmpty()) emptyMap() else mapOf(ManagerHeader to trimmed)
    }

    private fun JsonObject.toJsonBody(): RequestBody = toString().toRequestBody(JsonMediaType)

    companion object {
        private const val LnModePath = "/api/v1/push/ln-mode"
        private const val InterceptsPath = "/api/v1/push/intercepts"
        private const val AttentionPath = "/api/v1/assistant/attention"
        private const val UrgentCallPath = "/api/v1/assistant/urgent-call"
        private const val WorkspaceAttentionPrefsPath = "/api/v1/modules/task-workspace/attention-prefs"
        private val JsonMediaType = "application/json; charset=utf-8".toMediaType()

        private fun fixedExecutor(
            baseUrl: String,
            token: String,
            client: OkHttpClient,
        ): suspend (String, String, RequestBody?, Map<String, String>) -> Response {
            val base = baseUrl.toHttpUrl()
            val http = client.newBuilder()
                .followRedirects(false)
                .followSslRedirects(false)
                .retryOnConnectionFailure(false)
                .build()
            return { path, method, body, headers ->
                val url = base.hubUrl(path)
                val builder = Request.Builder()
                    .url(url)
                    .header("Authorization", "Bearer $token")
                    .method(method, body)
                headers.forEach { (k, v) -> builder.header(k, v) }
                http.newCall(builder.build()).awaitResponse()
            }
        }
    }
}
