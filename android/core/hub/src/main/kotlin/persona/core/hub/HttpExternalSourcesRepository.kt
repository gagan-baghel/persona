package persona.core.hub

import java.util.concurrent.ConcurrentHashMap
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.withContext
import kotlinx.serialization.SerializationException
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.put
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import persona.core.contracts.GroupKeys
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.DirectionDetailRead
import persona.core.contracts.api.DirectionFilingResult
import persona.core.contracts.api.DirectionNotesConflictException
import persona.core.contracts.api.DirectionNotesResult
import persona.core.contracts.api.EXTERNAL_POLICY_BATCH_MAX
import persona.core.contracts.api.ExternalBinding
import persona.core.contracts.api.ExternalBindingInput
import persona.core.contracts.api.ExternalBindingLookup
import persona.core.contracts.api.ExternalBindingSummary
import persona.core.contracts.api.ExternalDirectionInfo
import persona.core.contracts.api.ExternalEffectivePolicy
import persona.core.contracts.api.ExternalPolicy
import persona.core.contracts.api.ExternalPolicyBatchReadResponse
import persona.core.contracts.api.ExternalRef
import persona.core.contracts.api.ExternalScopedPolicy
import persona.core.contracts.api.ExternalSourcesApi
import persona.core.contracts.api.ExternalSummaryRange
import persona.core.contracts.api.ExternalSummaryWindow
import persona.core.contracts.api.ExternalTodoInfo
import persona.core.contracts.api.ManagerRoster
import persona.core.contracts.api.RequestManager
import persona.core.contracts.api.isExternalBatchPolicyUnsupported

/**
 * Hub HTTP client for external source bindings, channel default policies, effective policy previews,
 * and direction/to-do destination lookups.
 *
 * Carries `X-Persona-Manager` / `?manager=` scoping and enforces `checkScope()` before and after
 * every HTTP round trip and JSON decode.
 */
class HttpExternalSourcesRepository private constructor(
    private val execute: suspend (path: String, method: String, body: RequestBody?, headers: Map<String, String>) -> Response,
    private val isCurrent: () -> Boolean,
    private val pinnedManager: String?,
    private val dispatcher: CoroutineDispatcher,
    private val batchUnsupportedManagers: MutableSet<String>,
) : ExternalSourcesApi {

    constructor(
        connection: OkHttpHubConnection,
        isCurrent: () -> Boolean = { true },
        dispatcher: CoroutineDispatcher = Dispatchers.Default,
    ) : this(
        execute = { path, method, body, headers ->
            connection.request(path, method, body, headers)
        },
        isCurrent = isCurrent,
        pinnedManager = null,
        dispatcher = dispatcher,
        batchUnsupportedManagers = ConcurrentHashMap.newKeySet(),
    )

    constructor(
        baseUrl: String,
        token: String,
        client: OkHttpClient,
        isCurrent: () -> Boolean = { true },
        dispatcher: CoroutineDispatcher = Dispatchers.Default,
    ) : this(
        execute = fixedExecutor(baseUrl, token, client),
        isCurrent = isCurrent,
        pinnedManager = null,
        dispatcher = dispatcher,
        batchUnsupportedManagers = ConcurrentHashMap.newKeySet(),
    )

    override fun forManager(manager: String?): ExternalSourcesApi = HttpExternalSourcesRepository(
        execute = execute,
        isCurrent = isCurrent,
        pinnedManager = manager.orEmpty(),
        dispatcher = dispatcher,
        batchUnsupportedManagers = batchUnsupportedManagers,
    )

    private fun checkScope() {
        if (!isCurrent()) throw CancellationException("Pairing changed")
    }

    private suspend fun effectiveManager(): String? =
        pinnedManager ?: currentCoroutineContext()[RequestManager]?.id

    private suspend fun callRaw(
        path: String,
        method: String = "GET",
        body: JsonElement? = null,
    ): String {
        checkScope()
        val manager = effectiveManager()
        val headers = if (!manager.isNullOrBlank()) mapOf(ManagerHeader to manager) else emptyMap()
        val requestBody = body?.toString()?.toRequestBody(JSON_MEDIA_TYPE)
        val runCall: suspend () -> Response = { execute(path, method, requestBody, headers) }
        val response = if (manager != null) {
            withContext(RequestManager(manager)) { runCall() }
        } else {
            runCall()
        }
        return response.use { res ->
            checkScope()
            if (!res.isSuccessful) throw HubFailure.from(res)
            res.body?.string().orEmpty()
        }
    }

    private suspend fun callJsonObject(
        path: String,
        method: String = "GET",
        body: JsonElement? = null,
    ): JsonObject {
        val text = callRaw(path, method, body)
        if (text.isBlank()) return JsonObject(emptyMap())
        val parsed = withContext(dispatcher) {
            try {
                JsonCodec.parseToJsonElement(text) as? JsonObject ?: throw HubFailure(HubError.Protocol)
            } catch (error: SerializationException) {
                throw HubFailure(HubError.Protocol, cause = error)
            }
        }
        checkScope()
        return parsed
    }

    private suspend inline fun <reified T> decode(text: String): T {
        val decoded = withContext(dispatcher) {
            try {
                JsonCodec.decodeFromString<T>(text)
            } catch (error: SerializationException) {
                throw HubFailure(HubError.Protocol, cause = error)
            }
        }
        checkScope()
        return decoded
    }

    override suspend fun listBindings(
        targetKind: String?,
        targetId: String?,
        provider: String?,
        externalRef: ExternalRef?,
    ): List<ExternalBinding> {
        val path = buildApiPath(
            listOf("assistant", "external-source-bindings"),
            buildMap {
                targetKind?.takeIf { it.isNotBlank() }?.let { put("target_kind", it) }
                targetId?.takeIf { it.isNotBlank() }?.let { put("target_id", it) }
                provider?.takeIf { it.isNotBlank() }?.let { put("provider", it) }
                externalRef?.let { put("external_ref", it.toWireJson().toString()) }
            },
        )
        val obj = callJsonObject(path)
        val list = obj["bindings"] as? JsonArray ?: return emptyList()
        val decoded = withContext(dispatcher) {
            try {
                JsonCodec.decodeFromJsonElement(ListSerializer(ExternalBinding.serializer()), list)
            } catch (error: SerializationException) {
                throw HubFailure(HubError.Protocol, cause = error)
            }
        }
        checkScope()
        return decoded
    }

    override suspend fun saveBinding(input: ExternalBindingInput, id: String?): ExternalBinding {
        val cleanId = id?.trim()?.takeIf { it.isNotEmpty() }
        if (cleanId != null) require(cleanId != "." && cleanId != "..") { "Invalid binding id" }
        val segments = if (cleanId != null) {
            listOf("assistant", "external-source-bindings", cleanId)
        } else {
            listOf("assistant", "external-source-bindings")
        }
        val method = if (cleanId != null) "PUT" else "POST"
        val text = callRaw(buildApiPath(segments), method = method, body = input.toWireJson())
        return decode(text)
    }

    override suspend fun deleteBinding(id: String) {
        val cleanId = id.trim()
        require(cleanId.isNotEmpty() && cleanId != "." && cleanId != "..") { "Invalid binding id" }
        callRaw(buildApiPath(listOf("assistant", "external-source-bindings", cleanId)), method = "DELETE")
    }

    override suspend fun lookupBindings(externalRef: ExternalRef): ExternalBindingLookup {
        val path = buildApiPath(
            listOf("assistant", "external-source-bindings", "lookup"),
            mapOf("external_ref" to externalRef.toWireJson().toString()),
        )
        return decode(callRaw(path))
    }

    override suspend fun bindingSummary(
        provider: String?,
        channel: String?,
        range: ExternalSummaryRange,
        window: ExternalSummaryWindow?,
    ): ExternalBindingSummary {
        val path = buildApiPath(
            listOf("assistant", "external-source-bindings", "summary"),
            buildMap {
                provider?.takeIf { it.isNotBlank() }?.let { put("provider", it) }
                channel?.takeIf { it.isNotBlank() }?.let { put("channel", it) }
                if (range == ExternalSummaryRange.All) put("include_done", "true")
                if (range == ExternalSummaryRange.Finished) put("done_only", "true")
                window?.let {
                    put("limit", it.limit.toString())
                    put("offset", it.offset.coerceAtLeast(0).toString())
                }
            },
        )
        return decode(callRaw(path))
    }

    override suspend fun readPolicy(externalRef: ExternalRef): ExternalScopedPolicy {
        val path = buildApiPath(
            listOf("assistant", "external-source-policies"),
            mapOf("external_ref" to externalRef.toWireJson().toString()),
        )
        return decode(callRaw(path))
    }

    override suspend fun readPoliciesBatch(externalRefs: List<ExternalRef>): ExternalPolicyBatchReadResponse {
        val uniqueRefs = ArrayList<ExternalRef>(externalRefs.size)
        val seen = HashSet<String>(externalRefs.size)
        for (ref in externalRefs) {
            if (seen.add(canonicalBatchKey(ref))) uniqueRefs.add(ref)
        }
        if (uniqueRefs.isEmpty()) return ExternalPolicyBatchReadResponse()

        val managerKey = effectiveManager().orEmpty()
        if (managerKey in batchUnsupportedManagers) {
            return readPoliciesFallback(uniqueRefs)
        }

        val collected = ArrayList<ExternalScopedPolicy>(uniqueRefs.size)
        var offset = 0
        while (offset < uniqueRefs.size) {
            checkScope()
            val end = minOf(offset + EXTERNAL_POLICY_BATCH_MAX, uniqueRefs.size)
            val chunk = uniqueRefs.subList(offset, end)
            val payload = buildJsonObject {
                put("external_refs", buildJsonArray { chunk.forEach { add(it.toWireJson()) } })
            }
            try {
                val obj = callJsonObject(
                    buildApiPath(listOf("assistant", "external-source-policies", "batch")),
                    method = "POST",
                    body = payload,
                )
                val arr = obj["policies"] as? JsonArray ?: return readPoliciesFallback(uniqueRefs)
                val rows = withContext(dispatcher) {
                    try {
                        JsonCodec.decodeFromJsonElement(ListSerializer(ExternalScopedPolicy.serializer()), arr)
                    } catch (error: SerializationException) {
                        throw HubFailure(HubError.Protocol, cause = error)
                    }
                }
                checkScope()
                collected.addAll(rows)
            } catch (error: Throwable) {
                if (error is CancellationException) throw error
                if (isExternalBatchPolicyUnsupported(error)) {
                    batchUnsupportedManagers.add(managerKey)
                    return readPoliciesFallback(uniqueRefs)
                }
                throw error
            }
            offset = end
        }
        return ExternalPolicyBatchReadResponse(collected)
    }

    private suspend fun readPoliciesFallback(refs: List<ExternalRef>): ExternalPolicyBatchReadResponse {
        val policies = ArrayList<ExternalScopedPolicy>(refs.size)
        var firstError: Throwable? = null
        for (ref in refs) {
            checkScope()
            try {
                val row = readPolicy(ref)
                policies.add(row)
            } catch (error: Throwable) {
                if (error is CancellationException) throw error
                if (firstError == null) firstError = error
            }
        }
        if (policies.isEmpty() && firstError != null) throw firstError
        return ExternalPolicyBatchReadResponse(policies)
    }

    override suspend fun savePolicy(externalRef: ExternalRef, policy: ExternalPolicy): ExternalScopedPolicy {
        val path = buildApiPath(
            listOf("assistant", "external-source-policies"),
            mapOf("external_ref" to externalRef.toWireJson().toString()),
        )
        val text = callRaw(path, method = "PUT", body = policy.toWireJson())
        return decode(text)
    }

    override suspend fun effectivePolicy(externalRef: ExternalRef, bindingId: String?): ExternalEffectivePolicy {
        val path = buildApiPath(
            listOf("assistant", "external-source-policies", "effective"),
            buildMap {
                put("external_ref", externalRef.toWireJson().toString())
                bindingId?.trim()?.takeIf { it.isNotEmpty() }?.let { put("binding_id", it) }
            },
        )
        return decode(callRaw(path))
    }

    override suspend fun directions(): List<ExternalDirectionInfo> {
        val obj = callJsonObject(buildApiPath(listOf("assistant", "leaders")))
        val list = obj["leaders"] as? JsonArray ?: return emptyList()
        val decoded = withContext(dispatcher) {
            try {
                JsonCodec.decodeFromJsonElement(ListSerializer(ExternalDirectionInfo.serializer()), list)
            } catch (error: SerializationException) {
                throw HubFailure(HubError.Protocol, cause = error)
            }
        }
        checkScope()
        return decoded
    }

    override suspend fun todos(): List<ExternalTodoInfo> {
        val manager = effectiveManager()
        val obj = callJsonObject(buildApiPath(listOf("todos")))
        val list = obj["todos"] as? JsonArray ?: return emptyList()
        val decoded = withContext(dispatcher) {
            try {
                JsonCodec.decodeFromJsonElement(ListSerializer(ExternalTodoInfo.serializer()), list)
            } catch (error: SerializationException) {
                throw HubFailure(HubError.Protocol, cause = error)
            }
        }
        checkScope()
        if (manager == null) return decoded
        val targetManager = manager.ifBlank { ManagerRoster.ASSISTANT_MANAGER }
        return decoded.filter { row ->
            val owner = row.manager?.trim()?.takeIf { it.isNotEmpty() } ?: ManagerRoster.ASSISTANT_MANAGER
            owner == targetManager
        }
    }

    override suspend fun readDirectionDetail(
        id: String,
        before: String?,
        limit: Int?,
    ): DirectionDetailRead {
        val cleanId = id.trim()
        require(cleanId.isNotEmpty() && cleanId != "." && cleanId != "..") { "Invalid direction id" }
        val path = buildApiPath(
            listOf("assistant", "directions", cleanId),
            buildMap {
                before?.trim()?.takeIf { it.isNotEmpty() }?.let { put("before", it) }
                limit?.takeIf { it > 0 }?.let { put("limit", it.toString()) }
            },
        )
        return decode(callRaw(path))
    }

    override suspend fun renameDirection(id: String, name: String): String {
        val cleanId = id.trim()
        require(cleanId.isNotEmpty() && cleanId != "." && cleanId != "..") { "Invalid direction id" }
        val cleanName = name.trim().replace(WHITESPACE_REGEX, " ")
        require(cleanName.isNotEmpty()) { "Direction name cannot be blank" }
        val obj = callJsonObject(
            buildApiPath(listOf("assistant", "directions", cleanId, "name")),
            method = "PUT",
            body = buildJsonObject { put("name", cleanName) },
        )
        return (obj["name"] as? JsonPrimitive)?.contentOrNull ?: cleanName
    }

    override suspend fun updateDirectionNotes(
        id: String,
        notes: String,
        notesAt: String?,
    ): DirectionNotesResult {
        val cleanId = id.trim()
        require(cleanId.isNotEmpty() && cleanId != "." && cleanId != "..") { "Invalid direction id" }
        val payload = buildJsonObject {
            put("notes", notes)
            put("notes_at", notesAt?.let(::JsonPrimitive) ?: JsonNull)
        }
        val text = try {
            callRaw(
                buildApiPath(listOf("assistant", "directions", cleanId, "notes")),
                method = "PUT",
                body = payload,
            )
        } catch (failure: HubFailure) {
            if (failure.status == 409) {
                val obj = failure.body?.let { raw ->
                    runCatching { JsonCodec.parseToJsonElement(raw).jsonObject }.getOrNull()
                }
                val code = failure.code ?: (obj?.get("code") as? JsonPrimitive)?.contentOrNull
                if (code == "notes_changed") {
                    val msg = (obj?.get("error") as? JsonPrimitive)?.contentOrNull?.takeIf(String::isNotBlank)
                        ?: failure.message.takeIf(String::isNotBlank)
                        ?: "Direction notes changed elsewhere"
                    val curNotes = (obj?.get("notes") as? JsonPrimitive)?.contentOrNull.orEmpty()
                    val curAt = (obj?.get("notes_at") as? JsonPrimitive)?.contentOrNull
                    throw DirectionNotesConflictException(msg, curNotes, curAt)
                }
            }
            throw failure
        }
        if (text.isBlank()) return DirectionNotesResult()
        return decode(text)
    }

    override suspend fun fileSessionToDirection(
        machineId: String,
        sessionId: String,
        direction: String?,
    ): DirectionFilingResult {
        val rawMachine = GroupKeys.raw(machineId.trim())
        val cleanSid = sessionId.trim()
        require(rawMachine.isNotEmpty() && rawMachine != "." && rawMachine != "..") { "Invalid machine id" }
        require(cleanSid.isNotEmpty() && cleanSid != "." && cleanSid != "..") { "Invalid session id" }
        val payload = buildJsonObject {
            put("direction", direction?.let(::JsonPrimitive) ?: JsonNull)
        }
        val text = callRaw(
            buildApiPath(listOf("assistant", "sessions", rawMachine, cleanSid, "direction")),
            method = "PUT",
            body = payload,
        )
        if (text.isBlank()) return DirectionFilingResult()
        return decode(text)
    }

    companion object {
        private val JSON_MEDIA_TYPE = "application/json; charset=utf-8".toMediaType()
        private val WHITESPACE_REGEX = Regex("\\s+")

        private fun canonicalBatchKey(ref: ExternalRef): String = buildJsonArray {
            add(kotlinx.serialization.json.JsonPrimitive(ref.provider))
            add(kotlinx.serialization.json.JsonPrimitive(ref.channel.orEmpty()))
            add(kotlinx.serialization.json.JsonPrimitive(ref.container?.kind.orEmpty()))
            add(kotlinx.serialization.json.JsonPrimitive(ref.container?.id.orEmpty()))
            add(kotlinx.serialization.json.JsonPrimitive(ref.item?.kind.orEmpty()))
            add(kotlinx.serialization.json.JsonPrimitive(ref.item?.id.orEmpty()))
        }.toString()

        private fun buildApiPath(segments: List<String>, query: Map<String, String> = emptyMap()): String {
            val url = HttpUrl.Builder()
                .scheme("https")
                .host("example.com")
                .addPathSegment("api")
                .addPathSegment("v1")
                .apply {
                    segments.forEach(::addPathSegment)
                    query.forEach { (k, v) -> addQueryParameter(k, v) }
                }
                .build()
            val encodedQuery = url.encodedQuery
            return if (encodedQuery != null) "${url.encodedPath}?$encodedQuery" else url.encodedPath
        }

        private fun fixedExecutor(
            baseUrl: String,
            token: String,
            client: OkHttpClient,
        ): suspend (String, String, RequestBody?, Map<String, String>) -> Response {
            val base = baseUrl.toHttpUrl().also {
                require(it.username.isEmpty() && it.password.isEmpty() && it.query == null && it.fragment == null)
            }
            val http = client.newBuilder()
                .followRedirects(false)
                .followSslRedirects(false)
                .retryOnConnectionFailure(false)
                .build()
            return { path, method, body, headers ->
                val url = base.hubUrl(path).withRequestManager()
                val req = Request.Builder()
                    .url(url)
                    .header("Authorization", "Bearer $token")
                    .apply { headers.forEach { (name, value) -> header(name, value) } }
                    .method(method, body)
                    .build()
                http.newCall(req).awaitResponse()
            }
        }
    }
}
