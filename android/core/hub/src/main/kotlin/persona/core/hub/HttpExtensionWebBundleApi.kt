package persona.core.hub

import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.filterIsInstance
import kotlinx.coroutines.withContext
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.encodeToJsonElement
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.put
import okhttp3.HttpUrl
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.RequestBody
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import persona.core.contracts.JsonCodec
import persona.core.contracts.WebBundleGrantRevoked
import persona.core.contracts.api.*
import persona.core.contracts.generated.ExtensionCopyAction
import persona.core.contracts.generated.ExtensionUIQueryResult
import persona.core.contracts.generated.ExtensionWebBundleTier
import persona.core.contracts.generated.WebBundleLimits

internal class HttpExtensionWebBundleApi(
    override val revocations: Flow<WebBundleGrantRevoked>,
    private val consume: suspend (String, Map<String, String>, String, RequestBody?, (Response) -> String) -> String,
) : ExtensionWebBundleApi {
    constructor(connection: OkHttpHubConnection) : this(connection.events.filterIsInstance(), connection::consumeStream)

    override suspend fun getWebBundleStatus(extensionId: String, pageId: String, manager: String?) =
        status(extensionId, pageId, manager)

    override suspend fun authorizeWebBundle(extensionId: String, pageId: String, intent: WebBundleIntent, manager: String?) =
        status(extensionId, pageId, manager, "authorize", intent)

    override suspend fun revokeWebBundle(extensionId: String, pageId: String, intent: WebBundleIntent, manager: String?) =
        status(extensionId, pageId, manager, "revoke", intent)

    private suspend fun status(extensionId: String, pageId: String, manager: String?, decision: String? = null, intent: WebBundleIntent? = null): WebBundleStatus {
        val path = root(extensionId, pageId, owner = true).apply { decision?.let(::addPathSegment) }
        val status = request<WebBundleStatus>(path, manager, WebBundleLimits.QUERY_RESPONSE_BYTES_MOST, intent?.let { JsonCodec.encodeToJsonElement(it) })
        if (status.identity.extensionId != extensionId || status.identity.pageId != pageId ||
            !manager.isNullOrBlank() && status.identity.manager != manager || status.digest.isBlank() || status.revision.isBlank() ||
            status.activationId.isBlank() || status.entry.isBlank() || status.tier is ExtensionWebBundleTier.Unknown ||
            status.state == WebBundleState.Unknown || status.state == WebBundleState.Enabled && !status.revoked && !status.enabled
        ) throw HubFailure(HubError.Protocol)
        return status
    }

    override suspend fun loadWebBundlePayload(extensionId: String, pageId: String, digest: String, manager: String?): WebBundlePayload {
        val path = root(extensionId, pageId).addPathSegment("payload").addQueryParameter("digest", digest)
        return request<WebBundlePayload>(path, manager, WebBundleLimits.PAYLOAD_BYTES_MOST).also {
            if (it.digest != digest) throw HubFailure(HubError.Protocol)
        }
    }

    override suspend fun queryWebBundleData(extensionId: String, pageId: String, query: String, req: WebBundleQuery, manager: String?): ExtensionUIQueryResult {
        val path = root(extensionId, pageId).addPathSegment("queries").addPathSegment(segment(query))
        return request(path, manager, WebBundleLimits.QUERY_RESPONSE_BYTES_MOST, body(req.binding, req.params), WebBundleLimits.QUERY_REQUEST_BYTES_MOST)
    }

    override suspend fun invokeWebBundleAction(extensionId: String, pageId: String, action: String, req: WebBundleAction, manager: String?): WebBundleResult {
        require(req.userGesture && (req.verificationMethod == null || req.confirmed))
        val path = root(extensionId, pageId).addPathSegment("actions").addPathSegment(segment(action))
        val json = buildJsonObject {
            body(req.binding, req.params).forEach { (key, value) -> put(key, value) }
            put("user_gesture", req.userGesture)
            put("confirmed", req.confirmed)
            req.verificationMethod?.let { put("verification_method", JsonCodec.encodeToJsonElement(it)) }
            req.payload?.let { put("payload", JsonCodec.encodeToJsonElement(it)) }
        }
        return request(path, manager, WebBundleLimits.ACTION_BYTES_MOST, json)
    }

    override suspend fun consumeWebBundleCopyRef(extensionId: String, pageId: String, ref: String, binding: WebBundleBinding, manager: String?): ExtensionCopyAction {
        val path = root(extensionId, pageId).addPathSegment("copy-refs").addPathSegment(segment(ref)).addPathSegment("consume")
        return request(path, manager, WebBundleLimits.ACTION_BYTES_MOST + 6 * 4096, JsonCodec.encodeToJsonElement(binding), 4096)
    }

    private fun body(binding: WebBundleBinding, params: JsonElement?): JsonObject = buildJsonObject {
        JsonCodec.encodeToJsonElement(binding).jsonObject.forEach { (key, value) -> put(key, value) }
        params?.let { put("params", it) }
    }

    private fun root(extension: String, page: String, owner: Boolean = false) = HttpUrl.Builder().scheme("https").host("example.com")
        .addPathSegments("api/v1/extensions").addPathSegment(segment(extension)).apply { if (owner) addPathSegment("-") }
        .addPathSegment("web-bundles").addPathSegment(segment(page))

    private fun segment(value: String) = value.also { require(it.matches(Regex("[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}"))) }

    private suspend inline fun <reified Result> request(
        path: HttpUrl.Builder, manager: String?, responseLimit: Int, json: JsonElement? = null, requestLimit: Int = responseLimit,
    ): Result = withContext(Dispatchers.Default) {
        val url = path.build()
        val headers = buildMap {
            put("Cache-Control", "no-store")
            if (!manager.isNullOrBlank()) put(ManagerHeader, manager)
        }
        val body = json?.toString()?.encodeToByteArray()?.also { require(it.size <= requestLimit) }
            ?.toRequestBody("application/json; charset=utf-8".toMediaType())
        val raw = consume(url.encodedPath + (url.encodedQuery?.let { "?$it" } ?: ""), headers, if (body == null) "GET" else "POST", body) { response ->
            val content = response.body ?: throw HubFailure(HubError.Protocol)
            if (content.contentType()?.let { it.type == "application" && it.subtype == "json" } != true ||
                content.contentLength() > responseLimit || content.source().request(responseLimit + 1L)) throw HubFailure(HubError.Protocol)
            content.source().readUtf8()
        }
        JsonCodec.decodeFromString<Result>(raw)
    }
}
