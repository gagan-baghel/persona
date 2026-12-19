package persona.core.hub

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.sync.withPermit
import kotlinx.coroutines.withContext
import kotlinx.serialization.ExperimentalSerializationApi
import kotlinx.serialization.SerializationException
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.decodeFromJsonElement
import kotlinx.serialization.json.decodeFromStream
import kotlinx.serialization.json.put
import okhttp3.HttpUrl
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.RequestBody
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import okio.Buffer
import okio.BufferedSink
import okio.ForwardingSource
import okio.buffer
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.CollabCreate
import persona.core.contracts.api.CollabDetail
import persona.core.contracts.api.CollabRunResult
import persona.core.contracts.api.CollabSettings
import persona.core.contracts.api.CollabTransport
import persona.core.contracts.api.RequestManager
import persona.core.contracts.generated.ExtensionMessagingConversationPage
import persona.core.contracts.generated.ExtensionMessagingOutgoing
import persona.core.contracts.generated.ExtensionMessagingReadReport
import persona.core.contracts.generated.ExtensionMessagingSendReceipt
import persona.core.contracts.generated.ExtensionMessagingSources
import persona.core.contracts.generated.GroupID
import persona.core.contracts.generated.GroupRun
import persona.core.contracts.generated.GroupRunID

/** Group ids are local to a manager. Pin every request, even if the manager is currently the default. */
class HttpCollabTransport(
    private val connection: OkHttpHubConnection,
    manager: String,
    private val isCurrent: () -> Boolean,
) : CollabTransport {
    private val owner = RequestManager(manager.also { require(it.isNotBlank() && it == it.trim()) })

    override suspend fun settings(): CollabSettings = json("/api/v1/settings/collab")

    override suspend fun setEnabled(enabled: Boolean): CollabSettings =
        json("/api/v1/settings/collab", buildJsonObject { put("enabled", enabled) }.toString(), method = "PUT")

    override suspend fun sources(): ExtensionMessagingSources = json("/api/v1/messaging", array = "sources")

    override suspend fun conversations(cursor: String?): ExtensionMessagingConversationPage =
        json<ExtensionMessagingConversationPage>(
            path("messaging", "collab", "conversations", cursor = cursor), array = "conversations",
        ).also { page -> if (page.conversations.any { it.id.isBlank() || it.id == "." || it.id == ".." }) invalid() }

    override suspend fun create(input: CollabCreate): CollabDetail =
        groupDetail("/api/v1/collab/groups", body = JsonCodec.encodeToString(input))

    override suspend fun detail(group: GroupID): CollabDetail =
        groupDetail(path("collab", "groups", group.raw), expected = group)

    override suspend fun send(group: GroupID, message: ExtensionMessagingOutgoing): ExtensionMessagingSendReceipt {
        require(message.clientId.isNotBlank() && message.text.isNotBlank())
        val receipt = json<ExtensionMessagingSendReceipt>(
            path("messaging", "collab", "conversations", group.raw, "messages"), JsonCodec.encodeToString(message),
        )
        if (receipt.messageId.isNullOrBlank()) throw HubFailure(HubError.Protocol, code = "result_unknown", retryable = false)
        return receipt
    }

    override suspend fun markRead(group: GroupID, position: Long) {
        require(position >= 0)
        json<JsonObject>(
            path("messaging", "collab", "conversations", group.raw, "read"),
            JsonCodec.encodeToString(ExtensionMessagingReadReport(position.toString())),
        )
    }

    override suspend fun roundtable(group: GroupID, topic: String): GroupRun =
        json<CollabRunResult>(
            path("collab", "groups", group.raw, "roundtable"), buildJsonObject { put("topic", topic) }.toString(),
        ).run.checked(group)

    override suspend fun stop(group: GroupID, run: GroupRunID): GroupRun =
        json<CollabRunResult>(path("collab", "groups", group.raw, "runs", run.raw, "stop"), "{}").run.checked(group, run)

    private fun GroupRun.checked(group: GroupID, expected: GroupRunID? = null): GroupRun {
        if (groupId != group || id.raw.isBlank() || id.raw == "." || id.raw == ".." || (expected != null && id != expected)) invalid()
        return this
    }

    // A detail includes up to 200 messages and the run history. Decode it directly, without a second JSON tree.
    @OptIn(ExperimentalSerializationApi::class)
    private suspend fun groupDetail(path: String, expected: GroupID? = null, body: String? = null): CollabDetail =
        HttpInboxAssistantTransport.jsonDecodeGate.withPermit {
            request(path, body) { response ->
                val source = response.body ?: invalid()
                var remaining = BoundedInboxJson.MaxListBytes
                if (source.contentLength() > remaining) tooLarge()
                val limited = object : ForwardingSource(source.source()) {
                    override fun read(sink: Buffer, byteCount: Long): Long {
                        checkScope()
                        val count = super.read(sink, minOf(byteCount, remaining + 1))
                        if (count > 0) remaining -= count
                        if (remaining < 0) tooLarge()
                        return count
                    }
                }
                val detail = limited.buffer().inputStream().use { JsonCodec.decodeFromStream<CollabDetail>(it) }
                val id = detail.group.id
                if (id.raw.isBlank() || id.raw == "." || id.raw == ".." || (expected != null && expected != id) ||
                    detail.members.any { it.groupId != id || it.participantId.raw.isBlank() } ||
                    detail.members.distinctBy { it.participantId }.size != detail.members.size ||
                    detail.messages.any { it.groupId != id || it.id.raw.isBlank() || it.position <= 0 } ||
                    detail.messages.distinctBy { it.id }.size != detail.messages.size) invalid()
                detail.activeRun?.checked(id, detail.group.activeRunId)
                detail.runs.forEach { it.checked(id) }
                detail
            }
        }

    private suspend inline fun <reified T> json(
        path: String, body: String? = null, method: String = if (body == null) "GET" else "POST", array: String? = null,
    ): T = request(path, body, method) { response ->
        val obj = BoundedInboxJson.read(response.body, ::checkScope)
        // The generated messaging types default absent arrays to empty lists.
        if (array != null && obj[array] !is JsonArray) invalid()
        JsonCodec.decodeFromJsonElement<T>(obj)
    }

    private suspend fun <T> request(
        path: String, body: String?, method: String = if (body == null) "GET" else "POST", decode: (Response) -> T,
    ): T = withContext(Dispatchers.IO + owner) {
        currentCoroutineContext().ensureActive()
        checkScope()
        try {
            connection.consumeStream(path, mapOf(ManagerHeader to owner.id), method, body?.let { writeOnce(path, it) }) {
                checkScope()
                decode(it)
            }
        } catch (_: SerializationException) {
            invalid()
        } finally {
            checkScope()
        }
    }

    /** Do not replay a write on a follow-up response, including 503 with Retry-After: 0. */
    private fun writeOnce(path: String, json: String): RequestBody {
        val body = requireNotNull(compatibleRequestBody(path, json.toRequestBody(JsonType)))
        return object : RequestBody() {
            override fun contentType() = body.contentType()
            override fun contentLength() = body.contentLength()
            override fun isOneShot() = true
            override fun writeTo(sink: BufferedSink) {
                // The connection may have waited for a route since the call began.
                if (!isCurrent()) throw HubFailure(HubError.NoNetwork, retryable = false)
                body.writeTo(sink)
            }
        }
    }

    private fun checkScope() {
        if (!isCurrent()) throw CancellationException("Collaboration scope changed")
    }

    private companion object {
        val JsonType = "application/json".toMediaType()

        fun invalid(): Nothing = throw HubFailure(HubError.Protocol, retryable = false)
        fun tooLarge(): Nothing = throw HubFailure(HubError.Protocol, code = "response_too_large", retryable = false)

        fun path(vararg segments: String, cursor: String? = null): String {
            require(segments.none { it.isBlank() || it == "." || it == ".." })
            val url = HttpUrl.Builder().scheme("https").host("example.com").addPathSegments("api/v1").apply {
                segments.forEach(::addPathSegment)
                cursor?.let { addQueryParameter("cursor", it) }
            }.build()
            return url.encodedPath + (url.encodedQuery?.let { "?$it" } ?: "")
        }
    }
}
