package persona.core.hub

import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.boolean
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
import persona.core.contracts.JsonCodec
import persona.core.contracts.SessionKey
import persona.core.contracts.api.MessageRequest
import persona.core.contracts.api.MessageTransport
import persona.core.contracts.api.MessageTransportResult

class MessageSteerWireTest {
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

    @Test fun composerServiceSerializesExplicitSteerTrueFalseAndOmitsWhenNull() = runBlocking {
        val bodies = mutableListOf<JsonObject>()
        val paths = mutableListOf<String>()
        val service = HttpChatComposerService(
            hubScope = scope,
            transport = readyTransport,
            request = { path, body, _ ->
                paths += path
                val buffer = Buffer()
                body.writeTo(buffer)
                bodies += JsonCodec.parseToJsonElement(buffer.readUtf8()).jsonObject
                okResponse(path)
            },
        )

        assertEquals(
            MessageTransportResult.Accepted,
            service.send(MessageRequest(scope, session, "Steer now", "cid-1", steer = true)),
        )
        assertEquals(
            MessageTransportResult.Accepted,
            service.send(MessageRequest(scope, session, "Queue explicitly", "cid-2", steer = false)),
        )
        assertEquals(
            MessageTransportResult.Accepted,
            service.send(MessageRequest(scope, session, "Default omitted", "cid-3", steer = null)),
        )

        assertEquals(3, bodies.size)
        assertTrue(paths.all { it == "/api/v1/sessions/box/s1/messages" })
        assertEquals(true, bodies[0]["steer"]!!.jsonPrimitive.boolean)
        assertEquals(false, bodies[1]["steer"]!!.jsonPrimitive.boolean)
        assertFalse(bodies[2].containsKey("steer"))
    }
}
