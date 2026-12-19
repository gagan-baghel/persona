package persona.android.ui

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import org.junit.Assert.assertEquals
import org.junit.Test
import persona.android.data.ApiClient
import persona.android.data.Hub
import persona.core.contracts.Endpoint
import persona.core.contracts.api.ConnectionState
import persona.core.hub.HubConnectionConfig
import persona.core.hub.HubMember
import persona.core.hub.HubNetwork
import persona.core.hub.OkHttpHubConnection

/**
 * Carried modules (such as voice) receive a [persona.core.moduleapi.ModuleHub] from [AppServices] via [moduleHubFor].
 * When a mesh group routes through a paired member hub with its own credential, [ModuleHub.token] must follow the
 * active route's token rather than staying pinned to the primary pairing's token (Refs #21994).
 */
class ModuleHubTokenTest {
    private fun fakeHubServer(hubId: String, healthy: Boolean): MockWebServer = MockWebServer().apply {
        dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                if (!healthy) return MockResponse().setResponseCode(503)
                return when (request.requestUrl?.encodedPath) {
                    "/api/v1/health" -> MockResponse().setBody("""{"ok":true,"hub_id":"$hubId"}""")
                    "/api/v1/ws" -> MockResponse().withWebSocketUpgrade(object : WebSocketListener() {
                        override fun onOpen(webSocket: WebSocket, response: Response) {
                            webSocket.send("""{"type":"hello","hub_id":"$hubId","features":["extensions"]}""")
                        }
                    })
                    else -> MockResponse().setResponseCode(404)
                }
            }
        }
        start()
    }

    @Test fun moduleHubTokenFollowsActiveMemberRouteCredential() = runBlocking<Unit> {
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Unconfined)
        try {
            fakeHubServer("hub-home", healthy = false).use { home ->
                fakeHubServer("hub-member", healthy = true).use { member ->
                    val homeUrl = home.url("/").toString().trimEnd('/')
                    val memberUrl = member.url("/").toString().trimEnd('/')
                    val memberEntry = HubMember("hub-member", null, "member-credential", listOf(Endpoint(memberUrl, "lan")))
                    val connection = OkHttpHubConnection(
                        HubConnectionConfig(
                            hubId = "hub-home",
                            fingerprint = null,
                            token = "home-credential",
                            endpoints = listOf(Endpoint(homeUrl, "lan")),
                            version = "test",
                            members = listOf(memberEntry),
                        ),
                        HubNetwork("offline", available = false),
                    )
                    connection.use { socket ->
                        val hub = Hub(ApiClient(homeUrl, "home-credential", socket.http.client), scope, socket)
                        val moduleHub = moduleHubFor("scope-home", hub) { true }

                        assertEquals("home-credential", moduleHub.token)

                        socket.updateNetwork(HubNetwork("network", available = true))
                        withTimeout(8000) { socket.state.first { it == ConnectionState.Online } }

                        assertEquals(memberUrl, moduleHub.address()?.trimEnd('/'))
                        assertEquals("member-credential", moduleHub.token)
                    }
                }
            }
        } finally {
            scope.cancel()
        }
    }
}
