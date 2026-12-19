package persona.core.hub

import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.mockwebserver.MockResponse
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.JsonCodec
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ModelConfigurationUnsupported
import persona.core.contracts.generated.ModelDirectionPinRequest
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer

/**
 * Direction pins and conversation pins over a real HTTP client (docs/assistant/model-config.md "Direction pins",
 * "Pinning a conversation's model"): the routes, the bodies, and an older hub's 404.
 */
class ModelPinsTransportTest {
    private fun withHub(block: suspend (MockWebServer, HttpModelConfiguration) -> Unit): Unit = runBlocking {
        MockWebServer().use { server ->
            val http = OkHttpClient.Builder().retryOnConnectionFailure(false).build()
            block(server, HttpModelConfiguration { path, method, body, _ ->
                val response = http.newCall(Request.Builder().url(server.url(path)).method(method, body).build()).execute()
                if (!response.isSuccessful) throw response.use { HubFailure.from(it) }
                response
            })
        }
    }

    @Test fun directionPinsUseTheirRoutesAndEncodeTheLead() = withHub { server, api ->
        server.enqueue(MockResponse().setBody("""{"pins":[{"direction_id":"lead 1","provider":"launcher.claude","model":"m"}],
            "leads":[{"direction_id":"lead 1","title":"Release lead","pinned":true},{"direction_id":"lead-2","title":"Docs lead"}]}"""))
        val pins = api.directionPins()
        assertEquals("GET /api/v1/model-config/direction-pins", server.takeRequest().let { "${it.method} ${it.path}" })
        assertEquals(listOf("Release lead", "Docs lead"), pins.leads.orEmpty().map { it.title })
        assertEquals(true, pins.leads?.first()?.pinned)

        server.enqueue(MockResponse().setBody("""{"direction_id":"lead 1","provider":"launcher.claude","model":"m"}"""))
        val pin = api.putDirectionPin("lead 1", ModelDirectionPinRequest(provider = "launcher.claude", model = "m"))
        val put = server.takeRequest()
        assertEquals("PUT /api/v1/model-config/direction-pins/lead%201", "${put.method} ${put.path}")
        assertEquals(buildJsonObject { put("provider", "launcher.claude"); put("model", "m") }, JsonCodec.parseToJsonElement(put.body.readUtf8()))
        assertEquals("m", pin.model)

        server.enqueue(MockResponse().setBody("""{"removed":true}"""))
        api.deleteDirectionPin("lead 1")
        assertEquals("DELETE /api/v1/model-config/direction-pins/lead%201", server.takeRequest().let { "${it.method} ${it.path}" })
    }

    @Test fun conversationPicksCarryTheirPinAndAnOlderHubIsUnsupported() = withHub { server, api ->
        server.enqueue(MockResponse().setBody("""{"conversations":[{"session_id":"c1","machine_id":"pro","title":"Trip",
            "current":{"provider":"launcher.codex","provider_name":"Codex"},"role":"other","pinned":true}],"routines":[]}"""))
        val picks = api.conversationPicks()
        assertEquals("GET /api/v1/model-config/conversation-picks", server.takeRequest().let { "${it.method} ${it.path}" })
        assertEquals(true, picks.conversations.single().pinned)
        server.enqueue(MockResponse().setResponseCode(404).setBody("404 page not found"))
        assertTrue(runCatching { api.directionPins() }.exceptionOrNull() is ModelConfigurationUnsupported)
        server.enqueue(MockResponse().setResponseCode(404).setBody("404 page not found"))
        assertTrue(runCatching { api.conversationPicks() }.exceptionOrNull() is ModelConfigurationUnsupported)
    }

    @Test fun pinningAConversationSendsOnlyThePin() = runBlocking {
        MockWebServer().use { server ->
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient())
            server.enqueue(MockResponse().setBody("""{"ok":true,"model_pick":{"launcher":"codex","model":"codex-model","pinned":true}}"""))
            val kept = api.setModelPickPinned(SessionKey("mac", "c2"), true)
            assertTrue(kept.pinned)
            val put = server.takeRequest()
            assertEquals("PUT /api/v1/assistant/conversations/c2/model", "${put.method} ${put.path}")
            assertEquals(buildJsonObject { put("pinned", true); put("machine_id", "mac") }, JsonCodec.parseToJsonElement(put.body.readUtf8()))
            server.enqueue(MockResponse().setBody("""{"ok":true,"model_pick":{"launcher":"codex"}}"""))
            val unpinned = api.setModelPickPinned(SessionKey("", "c2"), false)
            assertEquals(false, unpinned.pinned)
            assertEquals(buildJsonObject { put("pinned", false) }, JsonCodec.parseToJsonElement(server.takeRequest().body.readUtf8()))
        }
    }
}
