package persona.core.hub

import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.int
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.long
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.mockwebserver.MockResponse
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import persona.core.contracts.JsonCodec
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer

class HttpTranslationTransportTest {
    private fun <T> withHub(block: suspend (MockWebServer, HttpTranslationTransport) -> T): T = runBlocking {
        MockWebServer().use { server ->
            val http = OkHttpClient.Builder().retryOnConnectionFailure(false).build()
            block(server, HttpTranslationTransport { path, method, body, _ ->
                http.newCall(Request.Builder().url(server.url(path)).method(method, body).build()).execute()
            })
        }
    }

    @Test fun textsInOrderAndBlankWhereTheModelGaveNothing() = withHub { server, api ->
        server.enqueue(MockResponse().setBody("""{"texts":["你好","",null]}"""))
        assertEquals(listOf("你好", "", ""), (api.translate(listOf("Hello", "?", "x"), "zh-Hans")).zhAny())
        val req = server.takeRequest()
        assertEquals("POST", (req.method).zhAny())
        assertEquals("/api/v1/translate", (req.path).zhAny())
        val body = JsonCodec.parseToJsonElement(req.body.readUtf8()).jsonObject
        assertEquals(listOf("Hello", "?", "x"), (body.getValue("texts").jsonArray.map { it.jsonPrimitive.content }).zhAny())
        assertEquals("zh-Hans", (body.getValue("target").jsonPrimitive.content).zhAny())
    }

    @Test fun aMailByReference() = withHub { server, api ->
        server.enqueue(MockResponse().setBody("""{"subject":"季度回顾","text":"正文","clipped":true}"""))
        val t = api.translateMail("acc1", 504, "INBOX", "zh-Hans")
        assertEquals("季度回顾", (t.subject).zhAny())
        assertTrue(t.clipped)
        val body = JsonCodec.parseToJsonElement(server.takeRequest().body.readUtf8()).jsonObject
        assertEquals("acc1", (body.getValue("account_id").jsonPrimitive.content).zhAny())
        assertEquals(504L, body.getValue("uid").jsonPrimitive.long)
        assertEquals("INBOX", (body.getValue("mailbox").jsonPrimitive.content).zhAny())
    }

    @Test fun replyTranslationStreamStartPollAndCancel() = withHub { server, api ->
        server.enqueue(MockResponse().setBody(
            """
            {
              "id": "tr-42",
              "next": 2,
              "events": [
                {"type":"start","target":"zh-Hans","blocks":[{"id":"b1","kind":"paragraph","prefix":"","source":"Hello world"}],"suffix":""},
                {"type":"delta","id":"b1","text":"你好"}
              ]
            }
            """.trimIndent(),
        ))
        server.enqueue(MockResponse().setBody(
            """
            {
              "id": "tr-42",
              "next": 4,
              "events": [
                {"type":"end","id":"b1","text":"你好，世界","kept":false},
                {"type":"done"}
              ]
            }
            """.trimIndent(),
        ))
        server.enqueue(MockResponse().setBody("""{"id":"tr-42","events":[],"next":4}"""))

        val started = api.startReplyTranslation("Hello world", "zh-Hans")
        assertEquals("tr-42", started.id)
        assertEquals(2, started.next)
        assertEquals(2, started.events.size)
        assertEquals("b1", started.events[0].blocks?.single()?.id)
        assertEquals("你好", started.events[1].text)
        val startReq = server.takeRequest()
        assertEquals("POST", startReq.method)
        assertEquals("/api/v1/translate/message", startReq.path)
        val startBody = JsonCodec.parseToJsonElement(startReq.body.readUtf8()).jsonObject
        assertEquals("Hello world", startBody.getValue("text").jsonPrimitive.content)
        assertEquals("zh-Hans", startBody.getValue("target").jsonPrimitive.content)
        assertTrue(startBody.getValue("stream").jsonPrimitive.boolean)

        val polled = api.pollReplyTranslation("tr-42", 2)
        assertEquals(4, polled.next)
        assertEquals("你好，世界", polled.events[0].text)
        assertEquals("done", polled.events[1].type)
        val pollBody = JsonCodec.parseToJsonElement(server.takeRequest().body.readUtf8()).jsonObject
        assertEquals("tr-42", pollBody.getValue("id").jsonPrimitive.content)
        assertEquals(2, pollBody.getValue("after").jsonPrimitive.int)

        api.cancelReplyTranslation("tr-42")
        val cancelBody = JsonCodec.parseToJsonElement(server.takeRequest().body.readUtf8()).jsonObject
        assertEquals("tr-42", cancelBody.getValue("id").jsonPrimitive.content)
        assertTrue(cancelBody.getValue("cancel").jsonPrimitive.boolean)
    }

    @Test fun replyTranslationLegacyNonStreamingFallback() = withHub { server, api ->
        server.enqueue(MockResponse().setBody("""{"text":"旧版 Hub 返回的完整译文"}"""))
        val answer = api.startReplyTranslation("Legacy reply", "zh-Hans")
        assertNull(answer.id)
        assertEquals("旧版 Hub 返回的完整译文", answer.text)
    }

    @Test fun replyTranslationPropagatesCodedErrorsAndRetryAfter() = withHub { server, api ->
        server.enqueue(
            MockResponse()
                .setResponseCode(429)
                .addHeader("Retry-After", "7")
                .setBody("""{"code":"model_busy","error":"Translation model is busy"}"""),
        )
        try {
            api.startReplyTranslation("Hi", "zh-Hans")
            fail("Expected HubFailure")
        } catch (e: HubFailure) {
            assertEquals(429, e.status)
            assertEquals("model_busy", e.code)
            assertEquals(7L, e.retryAfterSeconds)
        }

        server.enqueue(
            MockResponse()
                .setResponseCode(404)
                .setBody("""{"code":"translation_gone","error":"Translation expired"}"""),
        )
        try {
            api.pollReplyTranslation("tr-old", 1)
            fail("Expected HubFailure")
        } catch (e: HubFailure) {
            assertEquals(404, e.status)
            assertEquals("translation_gone", e.code)
        }

        server.enqueue(
            MockResponse()
                .setResponseCode(422)
                .setBody("""{"code":"model_refused","error":"Refused"}"""),
        )
        try {
            api.startReplyTranslation("Hi", "zh-Hans")
            fail("Expected HubFailure")
        } catch (e: HubFailure) {
            assertEquals(422, e.status)
            assertEquals("model_refused", e.code)
        }

        server.enqueue(MockResponse().setBody("{}"))
        try {
            api.startReplyTranslation("Hi", "zh-Hans")
            fail("Expected Protocol HubFailure for empty answer")
        } catch (e: HubFailure) {
            assertEquals(HubError.Protocol, e.kind)
        }
    }

    @Test fun failuresAndUnreadableAnswers() = withHub { server, api ->
        server.enqueue(MockResponse().setResponseCode(503).setBody("""{"error":"no model"}"""))
        try { api.translate(listOf("Hi"), "zh-Hans"); fail() } catch (e: HubFailure) { assertEquals(503, e.status) }
        server.enqueue(MockResponse().setBody("not json"))
        try { api.translateMail("a", 1, "INBOX", "en"); fail() } catch (e: HubFailure) { assertEquals(HubError.Protocol, e.kind) }
    }
}
