package persona.core.hub

import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.decodeFromJsonElement
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.longOrNull
import kotlinx.serialization.json.put
import okhttp3.HttpUrl
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.RequestBody
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.ChannelCatalogView
import persona.core.contracts.api.ChannelConfig
import persona.core.contracts.api.CombinationVerdict
import persona.core.contracts.api.DiscoveredOptInUpdate
import persona.core.contracts.api.DiscoveredToolsResponse
import persona.core.contracts.api.ExecutionCatalog
import persona.core.contracts.api.ExecutionChannelDelete
import persona.core.contracts.api.ExecutionChannelMutation
import persona.core.contracts.api.ExecutionChannelRollback
import persona.core.contracts.api.ExecutionConfig
import persona.core.contracts.api.ExecutionSpec

/**
 * HTTP client for `/api/v1/execution/...` (docs/assistant/execution-spec.md):
 * catalog reads, combination validation, managed channel CRUD with revision concurrency (409),
 * and rollback ledger restoration. Read routes return null on 404 for older hubs.
 */
class HttpExecutionConfig internal constructor(
    private val request: suspend (String, String, RequestBody?, Long?) -> Response,
) : ExecutionConfig {
    constructor(connection: OkHttpHubConnection) : this({ path, method, body, timeout ->
        connection.request(path, method, body, readTimeoutSeconds = timeout)
    })

    override suspend fun catalog(machine: String?): ExecutionCatalog? = try {
        val url = urlBuilder("catalog").apply {
            machine?.trim()?.takeIf(String::isNotEmpty)?.let { addQueryParameter("machine", it) }
        }.build()
        JsonCodec.decodeFromString(call(encodedPathAndQuery(url), "GET"))
    } catch (failure: HubFailure) {
        if (failure.status == 404) null else throw failure
    }

    override suspend fun validate(spec: ExecutionSpec, machine: String?): CombinationVerdict? = try {
        val body = buildJsonObject {
            put("spec", spec.toJson())
            machine?.trim()?.takeIf(String::isNotEmpty)?.let { put("machine", it) }
        }
        JsonCodec.decodeFromString(call(encodedPathAndQuery(urlBuilder("validate").build()), "POST", body))
    } catch (failure: HubFailure) {
        if (failure.status == 404) null else throw failure
    }

    override suspend fun channels(): ChannelCatalogView? = try {
        JsonCodec.decodeFromString(call(encodedPathAndQuery(urlBuilder("channels").build()), "GET"))
    } catch (failure: HubFailure) {
        if (failure.status == 404) null else throw failure
    }

    override suspend fun saveChannel(config: ChannelConfig, revision: Long?): ExecutionChannelMutation = try {
        val trimmedName = config.name.trim()
        require(trimmedName.isNotEmpty()) { "Channel name is required" }
        val url = urlBuilder("channels", trimmedName).build()
        val raw = call(encodedPathAndQuery(url), "PUT", config.toWriteJson(revision))
        val obj = JsonCodec.parseToJsonElement(raw).jsonObject
        val rev = obj["revision"]?.jsonPrimitive?.longOrNull ?: 0L
        val channel = (obj["channel"] as? JsonObject)?.let { JsonCodec.decodeFromJsonElement<ChannelConfig>(it) }
        ExecutionChannelMutation.Saved(revision = rev, channel = channel)
    } catch (failure: HubFailure) {
        if (failure.status == 409) ExecutionChannelMutation.Conflict else throw failure
    }

    override suspend fun deleteChannel(name: String, revision: Long?): ExecutionChannelDelete = try {
        val trimmedName = name.trim()
        require(trimmedName.isNotEmpty()) { "Channel name is required" }
        val url = urlBuilder("channels", trimmedName).apply {
            revision?.let { addQueryParameter("revision", it.toString()) }
        }.build()
        val raw = call(encodedPathAndQuery(url), "DELETE")
        val rev = JsonCodec.parseToJsonElement(raw).jsonObject["revision"]?.jsonPrimitive?.longOrNull ?: 0L
        ExecutionChannelDelete.Deleted(revision = rev)
    } catch (failure: HubFailure) {
        if (failure.status == 409) ExecutionChannelDelete.Conflict else throw failure
    }

    override suspend fun rollbackChannels(revision: Long?): ExecutionChannelRollback = try {
        val body = buildJsonObject {
            revision?.let { put("revision", it) }
        }
        val raw = call(encodedPathAndQuery(urlBuilder("channels", "rollback").build()), "POST", body)
        val rev = JsonCodec.parseToJsonElement(raw).jsonObject["revision"]?.jsonPrimitive?.longOrNull ?: 0L
        ExecutionChannelRollback.RolledBack(revision = rev)
    } catch (failure: HubFailure) {
        if (failure.status == 409) ExecutionChannelRollback.Conflict else throw failure
    }

    override suspend fun discovered(machine: String?): DiscoveredToolsResponse? = try {
        val url = urlBuilder("discovered").apply {
            machine?.trim()?.takeIf(String::isNotEmpty)?.let { addQueryParameter("machine", it) }
        }.build()
        JsonCodec.decodeFromString(call(encodedPathAndQuery(url), "GET"))
    } catch (failure: HubFailure) {
        if (failure.status == 404) null else throw failure
    }

    override suspend fun saveDiscovered(update: DiscoveredOptInUpdate): DiscoveredToolsResponse =
        JsonCodec.decodeFromString(call(encodedPathAndQuery(urlBuilder("discovered").build()), "PUT", update.toJson()))

    private suspend fun call(
        path: String,
        method: String,
        body: JsonObject? = null,
        timeout: Long? = null,
    ): String = request(
        path,
        method,
        body?.toString()?.toRequestBody(jsonMediaType),
        timeout,
    ).use { response ->
        if (!response.isSuccessful) throw HubFailure.from(response)
        response.body?.string().orEmpty()
    }

    private fun urlBuilder(vararg segments: String): HttpUrl.Builder =
        HttpUrl.Builder()
            .scheme("https")
            .host("example.com")
            .addPathSegments("api/v1/execution")
            .apply { segments.forEach(::addPathSegment) }

    private fun encodedPathAndQuery(url: HttpUrl): String =
        url.encodedPath + (url.encodedQuery?.let { "?$it" } ?: "")

    private companion object {
        val jsonMediaType = "application/json; charset=utf-8".toMediaType()
    }
}
