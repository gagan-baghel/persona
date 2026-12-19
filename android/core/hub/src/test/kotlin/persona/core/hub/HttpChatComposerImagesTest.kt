package persona.core.hub

import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.Protocol
import okhttp3.Request
import okhttp3.Response
import okhttp3.ResponseBody.Companion.toResponseBody
import okio.Buffer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.HubScope
import persona.core.contracts.ImagePayload
import persona.core.contracts.JsonCodec
import persona.core.contracts.SessionKey
import persona.core.contracts.api.MessageRequest
import persona.core.contracts.api.MessageTransport
import persona.core.contracts.api.MessageTransportResult

class HttpChatComposerImagesTest {
    private val scope = HubScope("hub-1", "p-1")
    private val session = SessionKey("box", "s1")

    private val readyTransport = object : MessageTransport {
        override val readyToSend = MutableStateFlow(true)
        override val supportsClientOps = true
        override suspend fun send(request: MessageRequest) = MessageTransportResult.Accepted
    }

    private fun okResponse(path: String): Response = Response.Builder()
        .request(Request.Builder().url("https://example.com$path").build())
        .protocol(Protocol.HTTP_1_1)
        .code(200)
        .message("OK")
        .body("""{"ok":true}""".toResponseBody("application/json".toMediaType()))
        .build()

    @Test fun serializesInlineImagesWhenPresentAndOmitsWhenEmpty() = runBlocking {
        val bodies = mutableListOf<JsonObject>()
        val service = HttpChatComposerService(
            hubScope = scope,
            transport = readyTransport,
            request = { path, body, _ ->
                val buffer = Buffer()
                body.writeTo(buffer)
                bodies += JsonCodec.parseToJsonElement(buffer.readUtf8()).jsonObject
                okResponse(path)
            },
        )

        val withImages = MessageRequest(
            scope = scope,
            session = session,
            text = "Look at these",
            clientMessageId = "cid-1",
            images = listOf(
                ImagePayload(mime = "image/png", data = "QUJD"),
                ImagePayload(mime = "", data = "WFlZ"),
            ),
        )
        assertEquals(MessageTransportResult.Accepted, service.send(withImages))

        val withoutImages = MessageRequest(
            scope = scope,
            session = session,
            text = "Plain text",
            clientMessageId = "cid-2",
        )
        assertEquals(MessageTransportResult.Accepted, service.send(withoutImages))

        assertEquals(2, bodies.size)
        val imgs: JsonArray = bodies[0]["images"]!!.jsonArray
        assertEquals(2, imgs.size)
        assertEquals("image/png", imgs[0].jsonObject["mime"]!!.jsonPrimitive.content)
        assertEquals("QUJD", imgs[0].jsonObject["data"]!!.jsonPrimitive.content)
        assertEquals("image/png", imgs[1].jsonObject["mime"]!!.jsonPrimitive.content)
        assertEquals("WFlZ", imgs[1].jsonObject["data"]!!.jsonPrimitive.content)
        assertFalse(bodies[1].containsKey("images"))
        assertTrue(bodies[1]["text"]!!.jsonPrimitive.content == "Plain text")
    }
}
