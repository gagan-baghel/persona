package persona.core.hub

import java.util.concurrent.LinkedBlockingQueue
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.RecordedRequest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertThrows
import org.junit.Test
import persona.core.contracts.api.ModelConfigurationUnsupported
import persona.core.contracts.api.ModelFollowAcrossAgents

/**
 * assistant.follow_defaults_across_agents on the Switch all models page (docs/assistant/model-config.md "Handing off to
 * another kind of agent"): read and saved on the assistant the page is scoped to, with conversation segments beside it.
 */
class ModelFollowAcrossAgentsTest {
    @Test fun readsAndSavesTheSettingWithSegmentsOnTheScopedAssistant() = runBlocking {
        val requests = LinkedBlockingQueue<RecordedRequest>()
        val responses = LinkedBlockingQueue<MockResponse>()
        LoopbackHub(api = { request -> requests.add(request); responses.remove() }).use { hub ->
            OkHttpHubConnection(
                HubConnectionConfig(hub.hubId, null, "fixture-device", listOf(hub.endpoint("lan")), "test"),
                HubNetwork("loopback"),
            ).use { connection ->
                withTimeout(8_000) { connection.currentHello.first { it != null } }
                val models = HttpModelConfiguration(connection).forManager("assistant")

                responses.add(MockResponse().setBody("""{"manager":"assistant","follow_defaults_across_agents":false}"""))
                responses.add(MockResponse().setBody("""{"enabled":false}"""))
                assertEquals(ModelFollowAcrossAgents(on = false, segments = false), models.followAcrossAgents())
                val read = requests.remove()
                assertEquals("GET /api/v1/assistant", "${read.method} ${read.requestUrl?.encodedPath}")
                assertEquals("assistant", read.getHeader(ManagerHeader))
                val segments = requests.remove()
                assertEquals("GET /api/v1/assistant/segments", "${segments.method} ${segments.requestUrl?.encodedPath}")
                assertEquals("assistant", segments.getHeader(ManagerHeader))

                responses.add(MockResponse().setBody("""{"manager":"assistant","follow_defaults_across_agents":true}"""))
                responses.add(MockResponse().setBody("""{"enabled":true}"""))
                assertEquals(ModelFollowAcrossAgents(on = true, segments = true), models.setFollowAcrossAgents(true))
                val put = requests.remove()
                assertEquals("PUT /api/v1/assistant", "${put.method} ${put.requestUrl?.encodedPath}")
                assertEquals("""{"follow_defaults_across_agents":true}""", put.body.readUtf8())
                // The write names its manager in the header, not only in the query; a query, if sent, names the same one
                // (docs/protocol/protocol.md).
                assertEquals("assistant", put.getHeader(ManagerHeader))
                put.requestUrl?.queryParameter("manager")?.let { assertEquals("assistant", it) }
                requests.remove()

                // An older hub leaves the field out: no switch, and a save it ignored is not taken for done.
                responses.add(MockResponse().setBody("""{"manager":"assistant"}"""))
                assertNull(models.followAcrossAgents())
                requests.remove()
                responses.add(MockResponse().setBody("""{"manager":"assistant"}"""))
                assertThrows(ModelConfigurationUnsupported::class.java) { runBlocking { models.setFollowAcrossAgents(true) } }
                requests.remove()

                // Unreadable segments say nothing: no warning rather than a wrong one.
                responses.add(MockResponse().setBody("""{"follow_defaults_across_agents":true}"""))
                responses.add(MockResponse().setResponseCode(500).setBody("""{"error":"no"}"""))
                assertEquals(ModelFollowAcrossAgents(on = true, segments = true), models.followAcrossAgents())
            }
        }
    }
}
