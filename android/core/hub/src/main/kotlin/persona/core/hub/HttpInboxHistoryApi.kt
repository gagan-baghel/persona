package persona.core.hub

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.emptyFlow
import kotlinx.coroutines.withContext
import kotlinx.serialization.SerializationException
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import persona.core.contracts.AssistantNotificationAck
import persona.core.contracts.AssistantNotificationAckResponse
import persona.core.contracts.AssistantNotificationRecord
import persona.core.contracts.AssistantNotificationsResponse
import persona.core.contracts.JsonCodec
import persona.core.contracts.PushInterceptsResponse
import persona.core.contracts.api.InboxHistoryApi
import persona.core.contracts.api.InboxHistoryFetchResult
import persona.core.contracts.api.PushGradingApi

/**
 * Independent Hub HTTP client for the Inbox History tab:
 * - `GET /api/v1/assistant/notifications?limit=...`
 * - `POST /api/v1/assistant/notifications/{id}/ack`
 * - Delegates `GET /api/v1/push/ln-mode` and `GET /api/v1/push/intercepts` to [PushGradingApi].
 */
class HttpInboxHistoryApi private constructor(
    private val execute: suspend (path: String, method: String, body: RequestBody?, headers: Map<String, String>) -> Response,
    private val pushGrading: PushGradingApi,
    private val isCurrent: () -> Boolean,
    private val dispatcher: CoroutineDispatcher,
    private val knownTodoIdsProvider: () -> Set<String>,
    private val waitingRequestIdsProvider: () -> Set<String>,
    private val defaultMachineIdProvider: () -> String?,
    override val invalidations: Flow<Unit>,
) : InboxHistoryApi {

    constructor(
        connection: OkHttpHubConnection,
        isCurrent: () -> Boolean = { true },
        dispatcher: CoroutineDispatcher = Dispatchers.Default,
        knownTodoIdsProvider: () -> Set<String> = { emptySet() },
        waitingRequestIdsProvider: () -> Set<String> = { emptySet() },
        defaultMachineIdProvider: () -> String? = { null },
        invalidations: Flow<Unit> = emptyFlow(),
    ) : this(
        execute = { path, method, body, headers ->
            connection.request(path, method, body, headers)
        },
        pushGrading = HttpPushGradingRepository(
            connection = connection,
            isCurrent = isCurrent,
            dispatcher = dispatcher,
            knownTodoIdsProvider = knownTodoIdsProvider,
        ),
        isCurrent = isCurrent,
        dispatcher = dispatcher,
        knownTodoIdsProvider = knownTodoIdsProvider,
        waitingRequestIdsProvider = waitingRequestIdsProvider,
        defaultMachineIdProvider = defaultMachineIdProvider,
        invalidations = invalidations,
    )

    constructor(
        baseUrl: String,
        token: String,
        client: OkHttpClient,
        isCurrent: () -> Boolean = { true },
        dispatcher: CoroutineDispatcher = Dispatchers.Default,
        knownTodoIdsProvider: () -> Set<String> = { emptySet() },
        waitingRequestIdsProvider: () -> Set<String> = { emptySet() },
        defaultMachineIdProvider: () -> String? = { null },
        invalidations: Flow<Unit> = emptyFlow(),
    ) : this(
        execute = fixedExecutor(baseUrl, token, client),
        pushGrading = HttpPushGradingRepository(
            baseUrl = baseUrl,
            token = token,
            client = client,
            isCurrent = isCurrent,
            dispatcher = dispatcher,
            knownTodoIdsProvider = knownTodoIdsProvider,
        ),
        isCurrent = isCurrent,
        dispatcher = dispatcher,
        knownTodoIdsProvider = knownTodoIdsProvider,
        waitingRequestIdsProvider = waitingRequestIdsProvider,
        defaultMachineIdProvider = defaultMachineIdProvider,
        invalidations = invalidations,
    )

    override fun knownTodoIds(): Set<String> = knownTodoIdsProvider()

    override fun waitingRequestIds(): Set<String> = waitingRequestIdsProvider()

    override fun defaultMachineId(): String? = defaultMachineIdProvider()

    override suspend fun notifications(
        limit: Int,
        manager: String?,
    ): InboxHistoryFetchResult<AssistantNotificationsResponse> = try {
        val safeLimit = limit.coerceIn(1, 500)
        val path = pathOf("api", "v1", "assistant", "notifications", query = mapOf("limit" to safeLimit.toString()))
        val obj = readObject(call(path, "GET", headers = managerHeaders(manager)))
        val raw = obj["notifications"] as? JsonArray ?: JsonArray(emptyList())
        val records = decode {
            raw.mapNotNull { element ->
                runCatching { JsonCodec.decodeFromJsonElement(AssistantNotificationRecord.serializer(), element) }.getOrNull()
            }
        }
        InboxHistoryFetchResult.Ok(AssistantNotificationsResponse(records))
    } catch (failure: HubFailure) {
        if (failure.isMissingRoute()) InboxHistoryFetchResult.Unsupported else throw failure
    }

    override suspend fun setNotificationAck(
        id: String,
        handled: Boolean,
        manager: String?,
    ): AssistantNotificationRecord? {
        val cleanId = id.trim()
        require(cleanId.isNotEmpty()) { "Notification id must not be blank" }
        val state = if (handled) AssistantNotificationAck.HANDLED else AssistantNotificationAck.UNHANDLED
        val body = buildJsonObject { put("state", state) }.toString().toRequestBody(JsonMediaType)
        val path = pathOf("api", "v1", "assistant", "notifications", cleanId, "ack")
        val text = call(path, "POST", body = body, headers = managerHeaders(manager))
        if (text.isBlank()) return null
        return decode {
            runCatching {
                JsonCodec.decodeFromString(AssistantNotificationAckResponse.serializer(), text).notification
            }.getOrNull()
        }
    }

    override suspend fun pushGradingEnabled(): Boolean? = pushGrading.pushGradingEnabled()

    override suspend fun heldPushes(): PushInterceptsResponse? = pushGrading.heldPushes()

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
        if (!isCurrent()) throw CancellationException("InboxHistory scope retired")
    }

    private fun HubFailure.isMissingRoute(): Boolean = status == 404 || status == 405

    private fun managerHeaders(manager: String?): Map<String, String> {
        val trimmed = manager?.trim().orEmpty()
        return if (trimmed.isEmpty()) emptyMap() else mapOf(ManagerHeader to trimmed)
    }

    private fun pathOf(vararg segments: String, query: Map<String, String> = emptyMap()): String {
        val url = HttpUrl.Builder()
            .scheme("https")
            .host("example.com")
            .apply {
                segments.forEach(::addPathSegment)
                query.forEach { (k, v) -> addQueryParameter(k, v) }
            }
            .build()
        return url.encodedPath + (url.encodedQuery?.let { "?$it" } ?: "")
    }

    companion object {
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
