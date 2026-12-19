package persona.core.hub

import java.net.InetAddress
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeout
import kotlinx.serialization.json.JsonObject
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Test
import persona.core.contracts.Endpoint
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.OverviewCardSpan
import persona.core.contracts.api.OverviewEntry
import persona.core.contracts.api.OverviewFetchResult
import persona.core.contracts.api.OverviewSaveResult
import persona.core.contracts.api.RequestManager

class HttpOverviewNavigationApiTest {
    private val loopback = InetAddress.getLoopbackAddress().hostAddress!!

    private fun startHub(
        requests: Channel<RecordedRequest>,
        onNavigation: (RecordedRequest) -> MockResponse,
    ): MockWebServer = MockWebServer().apply {
        dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest): MockResponse {
                val path = request.path!!.substringBefore('?')
                if (path == "/api/v1/health") return MockResponse().setBody("""{"ok":true,"hub_id":"test-hub"}""")
                if (path == "/api/v1/ws") return MockResponse().withWebSocketUpgrade(object : WebSocketListener() {
                    override fun onOpen(webSocket: WebSocket, response: Response) {
                        webSocket.send("""{"type":"hello","hub_id":"test-hub","features":["client_ops"]}""")
                    }
                })
                if (path == "/api/v1/navigation") {
                    requests.trySend(request)
                    return onNavigation(request)
                }
                return MockResponse().setBody("{}")
            }
        }
        start(InetAddress.getLoopbackAddress(), 0)
    }

    private fun connectionFor(server: MockWebServer): OkHttpHubConnection {
        val url = server.url("/").newBuilder().host(loopback).build().toString().trimEnd('/')
        return OkHttpHubConnection(
            HubConnectionConfig("test-hub", null, "nav-token", listOf(Endpoint(url, "name")), "test-device"),
            HubNetwork("online"),
        )
    }

    @Test fun getAndPutOverviewPreserveOtherFieldsAndTargetDefaultManager() = runBlocking {
        val requests = Channel<RecordedRequest>(Channel.UNLIMITED)
        var storedOverview = """[{"section":"needs_you"},{"extension":"colab-pool","id":"status"}]"""
        startHub(requests) { req ->
            if (req.method == "PUT") {
                val body = JsonCodec.parseToJsonElement(req.body.clone().readUtf8()) as JsonObject
                assertFalse("pages" in body)
                assertFalse("start" in body)
                storedOverview = body["overview"]!!.toString()
                MockResponse().setBody("""{"start":"home","pages":{"order":[],"shown":[],"hidden":[]},"overview":$storedOverview}""")
            } else {
                MockResponse().setBody("""{"start":"home","overview":$storedOverview}""")
            }
        }.use { server ->
            connectionFor(server).use { conn ->
                withTimeout(5000) { conn.currentHello.first { it != null } }
                val api = HttpNavigationApi(conn)
                val loaded = withContext(RequestManager("other-manager")) { api.readOverviewNavigation() }
                assertEquals(
                    OverviewFetchResult.Loaded(
                        listOf(
                            OverviewEntry.Section("needs_you"),
                            OverviewEntry.Card("colab-pool", "status"),
                        ),
                    ),
                    loaded,
                )
                assertNull(requests.receive().getHeader("X-Persona-Manager"))

                val updated = listOf(
                    OverviewEntry.Card("colab-pool", "status", span = OverviewCardSpan.Full),
                    OverviewEntry.Section("needs_you"),
                    OverviewEntry.Section("unread", hidden = true),
                )
                val saved = withContext(RequestManager("other-manager")) { api.putOverview(updated) }
                assertEquals(OverviewSaveResult.Saved(updated), saved)
                assertNull(requests.receive().getHeader("X-Persona-Manager"))
            }
        }
    }

    @Test fun handlesPreOverviewPreSectionsAndReadOnlyResponses() = runBlocking {
        val requests = Channel<RecordedRequest>(Channel.UNLIMITED)
        var mode = "pre-overview"
        startHub(requests) { req ->
            if (req.method == "GET") return@startHub MockResponse().setResponseCode(404).setBody("""{"error":"not found"}""")
            when (mode) {
                "pre-overview" -> MockResponse().setResponseCode(400).setBody("""{"error":"start or pages is required"}""")
                "pre-sections" -> MockResponse().setResponseCode(400).setBody("""{"error":"overview: \"\" / \"\" is not an extension's card"}""")
                else -> MockResponse().setResponseCode(403).setBody("""{"error":"forbidden","code":"forbidden"}""")
            }
        }.use { server ->
            connectionFor(server).use { conn ->
                withTimeout(5000) { conn.currentHello.first { it != null } }
                val api = HttpNavigationApi(conn)
                assertEquals(OverviewFetchResult.Unsupported, api.readOverviewNavigation())
                assertEquals(OverviewSaveResult.Unsupported, api.putOverview(listOf(OverviewEntry.Section("needs_you"))))
                mode = "pre-sections"
                assertEquals(OverviewSaveResult.SectionsUnsupported, api.putOverview(listOf(OverviewEntry.Section("needs_you"))))
                mode = "read-only"
                assertEquals(OverviewSaveResult.ReadOnly, api.putOverview(emptyList()))
                assertEquals(ConnectionState.Online, conn.state.value)
            }
        }
    }
}
