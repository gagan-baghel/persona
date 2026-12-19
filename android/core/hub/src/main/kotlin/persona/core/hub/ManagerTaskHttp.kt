package persona.core.hub

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import kotlinx.serialization.ExperimentalSerializationApi
import kotlinx.serialization.SerializationException
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.decodeFromJsonElement
import kotlinx.serialization.json.decodeFromStream
import kotlinx.serialization.serializer
import okhttp3.HttpUrl
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.RequestManager
import persona.core.contracts.generated.TaskManagerID

/** Sends scoped requests over the pairing's existing credentials, routing and TLS policy. */
internal class ManagerTaskHttp(private val connection: OkHttpHubConnection) {
    suspend fun <T> request(
        manager: TaskManagerID,
        path: List<String>,
        method: String = "GET",
        query: Map<String, String> = emptyMap(),
        body: JsonObject? = null,
        ifNoneMatch: String? = null,
        operationId: String? = null,
        readTimeoutSeconds: Long? = null,
        consume: (Response) -> T,
    ): T {
        require(manager.raw.isNotBlank())
        require(path.none { it.isEmpty() || it == "." || it == ".." })
        val url = HttpUrl.Builder().scheme("https").host("example.com").addPathSegments("api/v1").apply {
            path.forEach(::addPathSegment)
            query.forEach { (key, value) -> addQueryParameter(key, value) }
        }.build()
        val target = url.encodedPath + (url.encodedQuery?.let { "?$it" } ?: "")
        val headers = buildMap {
            put(ManagerHeader, manager.raw)
            ifNoneMatch?.let { put("If-None-Match", it) }
            operationId?.let { put("X-Persona-Op-Id", it) }
        }
        val payload = (body?.toString() ?: if (method == "POST" || method == "PUT") "{}" else null)
            ?.toRequestBody(JsonMediaType)
        // The coroutine selector must agree with the header even when the caller is scoped to another page.
        return withContext(Dispatchers.IO + RequestManager(manager.raw)) {
            connection.request(
                target, method, payload, headers,
                readTimeoutSeconds = readTimeoutSeconds,
                allowNotModified = ifNoneMatch != null,
            ).use(consume)
        }
    }

    private companion object {
        val JsonMediaType = "application/json".toMediaType()
    }
}

@OptIn(ExperimentalSerializationApi::class)
internal inline fun <reified T> Response.decodeTaskBody(): T = try {
    val input = body?.byteStream() ?: throw HubFailure(HubError.Protocol)
    JsonCodec.decodeFromStream(serializer<T>(), input)
} catch (error: SerializationException) {
    throw HubFailure(HubError.Protocol, cause = error)
}

internal inline fun <reified T> Response.decodeTaskField(name: String): T {
    val value = decodeTaskBody<JsonObject>()[name] ?: throw HubFailure(HubError.Protocol)
    return try {
        JsonCodec.decodeFromJsonElement(value)
    } catch (error: SerializationException) {
        throw HubFailure(HubError.Protocol, cause = error)
    }
}
