package persona.core.hub

import java.util.concurrent.LinkedBlockingQueue
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.RecordedRequest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import persona.core.contracts.api.ModelSwitchAllOutcome
import persona.core.contracts.generated.ModelDirectionPinRequest
import persona.core.contracts.generated.ModelOverrideUndoReceipt
import persona.core.contracts.generated.ModelSwitchAllRequest

/**
 * The hub relays Switch all models, its preview included, only to the Manager the request names
 * (server/internal/hub/assistant_models.go): over the app's real connection, a configuration scoped to an assistant names
 * it, the default assistant too, and the pin reads beside it go to the same one. Undo (restore) and a direction pin's
 * PUT and DELETE name it as well: the hub refuses a model write that names its Manager only in the query (#30530).
 */
class ModelSwitchAllManagerTest {
    @Test fun aScopedConfigurationNamesItsAssistantOnTheSwitchAndThePins() = runBlocking {
        val requests = LinkedBlockingQueue<RecordedRequest>()
        val responses = LinkedBlockingQueue<MockResponse>()
        LoopbackHub(api = { request -> requests.add(request); responses.remove() }).use { hub ->
            OkHttpHubConnection(
                HubConnectionConfig(hub.hubId, null, "fixture-device", listOf(hub.endpoint("lan")), "test"),
                HubNetwork("loopback"),
            ).use { connection ->
                withTimeout(8_000) { connection.currentHello.first { it != null } }
                val models = HttpModelConfiguration(connection)
                val preview = ModelSwitchAllRequest(provider = "launcher.claude", followDefaults = true, dryRun = true, expectedRevision = "r1")

                responses.add(MockResponse().setResponseCode(409).setBody("""{"code":"conflict","error":"changed"}"""))
                assertEquals(ModelSwitchAllOutcome.Conflict, models.forManager("assistant").switchAll(preview))
                val named = requests.remove()
                assertEquals("POST /api/v1/model-config/switch-all", "${named.method} ${named.requestUrl?.encodedPath}")
                assertEquals("assistant", named.getHeader(ManagerHeader))

                responses.add(MockResponse().setBody("""{"pins":[],"leads":[]}"""))
                models.forManager("assistant").directionPins()
                assertEquals("assistant", requests.remove().getHeader(ManagerHeader))

                val scoped = models.forManager("assistant")
                responses.add(MockResponse().setBody("""{"restored":[]}"""))
                scoped.restoreOverrides(ModelOverrideUndoReceipt("receipt-1"))
                responses.add(MockResponse().setBody("""{"direction_id":"lead-1","provider":"launcher.claude","effort":"high"}"""))
                scoped.putDirectionPin("lead-1", ModelDirectionPinRequest(provider = "launcher.claude", effort = "high"))
                responses.add(MockResponse().setBody("""{"removed":true}"""))
                scoped.deleteDirectionPin("lead-1")
                val writes = List(3) { requests.remove() }.map { "${it.method} ${it.requestUrl?.encodedPath} ${it.getHeader(ManagerHeader)}" }
                assertEquals(listOf(
                    "POST /api/v1/model-config/overrides/restore assistant",
                    "PUT /api/v1/model-config/direction-pins/lead-1 assistant",
                    "DELETE /api/v1/model-config/direction-pins/lead-1 assistant",
                ), writes)

                // Unscoped, the request names no one: the hub refuses it, which is why the page always scopes it.
                responses.add(MockResponse().setResponseCode(409).setBody("""{"code":"conflict","error":"changed"}"""))
                models.switchAll(preview)
                assertNull(requests.remove().getHeader(ManagerHeader))
            }
        }
    }
}
