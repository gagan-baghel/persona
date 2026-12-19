package persona.android.di

import java.net.InetAddress
import java.util.concurrent.ConcurrentLinkedQueue
import kotlinx.coroutines.flow.emptyFlow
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
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Endpoint
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubCodedFailure
import persona.core.hub.HttpHubManagers
import persona.core.hub.HubConnectionConfig
import persona.core.hub.HubNetwork
import persona.core.hub.OkHttpHubConnection

/** Regression test for [MachineManagementModule.selectedGroupManagers] wiring through real HTTP calls. */
class ManagersWiringTest {
    private class Server : AutoCloseable {
        val requests = ConcurrentLinkedQueue<RecordedRequest>()
        @Volatile var restartResponse: MockResponse = MockResponse()
            .setResponseCode(200)
            .setBody("""{"ok":true,"manager":"work","mode":"service"}""")

        val server = MockWebServer().apply {
            dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest): MockResponse {
                    val path = request.requestUrl?.encodedPath.orEmpty()
                    return when (path) {
                        "/api/v1/health" -> MockResponse().setBody("""{"ok":true,"hub_id":"synthetic-hub"}""")
                        "/api/v1/ws" -> MockResponse().withWebSocketUpgrade(object : WebSocketListener() {
                            override fun onOpen(webSocket: WebSocket, response: Response) {
                                webSocket.send("""{"type":"hello","hub_id":"synthetic-hub","features":[],"endpoints":[]}""")
                            }
                        })
                        "/api/v1/managers" -> {
                            requests += request
                            MockResponse().setBody(
                                """{"default":"work","managers":[{"id":"work","name":"Work","online":true,"default":true,"capabilities_catalog_v1":true}]}""",
                            )
                        }
                        "/api/v1/managers/work/restart" -> {
                            requests += request
                            restartResponse
                        }
                        else -> MockResponse().setResponseCode(404)
                    }
                }
            }
            start(InetAddress.getLoopbackAddress(), 0)
        }

        fun connection() = OkHttpHubConnection(
            HubConnectionConfig(
                "synthetic-hub",
                null,
                "synthetic-device",
                listOf(Endpoint(server.url("/").toString(), "lan")),
                "test",
            ),
            HubNetwork("synthetic-network"),
        )

        override fun close() = server.close()
    }

    @Test
    fun selectedGroupManagersDelegatesRestartToHttpHubManagers() = runBlocking {
        Server().use { server ->
            server.connection().use { connection ->
                withTimeout(8_000) { connection.state.first { it == ConnectionState.Online } }
                val managers = MachineManagementModule.selectedGroupManagers(
                    changes = emptyFlow(),
                    api = { HttpHubManagers(connection) },
                )

                val roster = managers.roster()
                assertEquals("work", roster.defaultId)
                assertTrue(roster.manager("work")?.capabilitiesCatalogV1 == true)

                val result = managers.restart("work")
                assertTrue(result.ok)
                assertEquals("work", result.manager)
                assertEquals("service", result.mode)

                val restartReq = server.requests.lastOrNull()
                assertNotNull(restartReq)
                assertEquals("POST", restartReq!!.method)
                assertEquals("/api/v1/managers/work/restart", restartReq.requestUrl?.encodedPath)
                assertEquals("Bearer synthetic-device", restartReq.getHeader("Authorization"))

                server.restartResponse = MockResponse()
                    .setResponseCode(409)
                    .setBody("""{"error":"not_supervised","code":"not_supervised"}""")
                val failure = runCatching { managers.restart("work") }.exceptionOrNull()
                val coded = failure as? HubCodedFailure
                assertNotNull("Expected HubCodedFailure, got $failure", coded)
                assertEquals(409, coded!!.status)
                assertEquals("not_supervised", coded.code)
            }
        }
    }
}
