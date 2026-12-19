package persona.core.hub

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.put
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.RequestBody
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.MailTranslation
import persona.core.contracts.api.ReplyTranslationAnswer
import persona.core.contracts.api.TranslationTransport

/** Settings › Translation and chat reply translation calls (`inbox_translate.go` / `inbox_translate_stream.go`), relayed by the paired hub. */
class HttpTranslationTransport internal constructor(
    private val request: suspend (String, String, RequestBody?, Long?) -> Response,
) : TranslationTransport {
    constructor(connection: OkHttpHubConnection) : this({ path, method, body, readTimeoutSeconds ->
        connection.request(path, method, body, readTimeoutSeconds = readTimeoutSeconds)
    })

    override suspend fun translate(texts: List<String>, target: String): List<String> {
        val out = post("/api/v1/translate", buildJsonObject {
            put("texts", JsonArray(texts.map(::JsonPrimitive)))
            put("target", target)
        }, readTimeoutSeconds = TEXT_TIMEOUT_SECONDS)["texts"] as? JsonArray ?: throw HubFailure(HubError.Protocol)
        return out.map { (it as? JsonPrimitive)?.contentOrNull.orEmpty() }
    }

    override suspend fun translateMail(account: String, uid: Long, mailbox: String, target: String): MailTranslation {
        val o = post("/api/v1/translate/mail", buildJsonObject {
            put("account_id", account)
            put("uid", uid)
            put("mailbox", mailbox)
            put("target", target)
        }, readTimeoutSeconds = WHOLE_TIMEOUT_SECONDS)
        return MailTranslation(
            subject = (o["subject"] as? JsonPrimitive)?.contentOrNull.orEmpty(),
            text = (o["text"] as? JsonPrimitive)?.contentOrNull ?: throw HubFailure(HubError.Protocol),
            clipped = (o["clipped"] as? JsonPrimitive)?.booleanOrNull ?: false,
        )
    }

    override suspend fun startReplyTranslation(text: String, target: String): ReplyTranslationAnswer {
        val raw = postRaw("/api/v1/translate/message", buildJsonObject {
            put("text", text)
            put("target", target)
            put("stream", true)
        }, readTimeoutSeconds = WHOLE_TIMEOUT_SECONDS)
        val answer = decodeReplyAnswer(raw)
        if (answer.id.isNullOrEmpty() && answer.text == null) throw HubFailure(HubError.Protocol)
        return answer
    }

    override suspend fun pollReplyTranslation(id: String, after: Int): ReplyTranslationAnswer {
        val raw = postRaw("/api/v1/translate/message", buildJsonObject {
            put("id", id)
            put("after", after)
        }, readTimeoutSeconds = POLL_TIMEOUT_SECONDS)
        return decodeReplyAnswer(raw)
    }

    override suspend fun cancelReplyTranslation(id: String) {
        postRaw("/api/v1/translate/message", buildJsonObject {
            put("id", id)
            put("cancel", true)
        }, readTimeoutSeconds = CANCEL_TIMEOUT_SECONDS)
    }

    private fun decodeReplyAnswer(raw: String): ReplyTranslationAnswer = try {
        JsonCodec.decodeFromString(ReplyTranslationAnswer.serializer(), raw)
    } catch (_: Exception) {
        throw HubFailure(HubError.Protocol)
    }

    private suspend fun post(path: String, body: JsonObject, readTimeoutSeconds: Long? = null): JsonObject {
        val text = postRaw(path, body, readTimeoutSeconds)
        return try { JsonCodec.parseToJsonElement(text) as? JsonObject } catch (_: Exception) { null }
            ?: throw HubFailure(HubError.Protocol)
    }

    private suspend fun postRaw(path: String, body: JsonObject, readTimeoutSeconds: Long? = null): String =
        request(path, "POST", body.toString().toRequestBody(json), readTimeoutSeconds).use { response ->
            if (!response.isSuccessful) throw HubFailure.from(response)
            response.body?.string().orEmpty()
        }

    private companion object {
        val json = "application/json; charset=utf-8".toMediaType()
        const val TEXT_TIMEOUT_SECONDS = 120L
        const val WHOLE_TIMEOUT_SECONDS = 180L
        const val POLL_TIMEOUT_SECONDS = 20L
        const val CANCEL_TIMEOUT_SECONDS = 10L
    }
}
