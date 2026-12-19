package persona.core.hub

import java.net.InetAddress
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
import org.junit.Assert.*
import org.junit.Test
import persona.core.contracts.Endpoint
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ReadSettings

/** Manual mark as read over HTTP (#7356): the switch, an old hub's 404, and whether the hub recorded an automatic seen. */
class HttpReadSettingsTest {
    private val loopback = InetAddress.getLoopbackAddress().hostAddress!!

    @Test fun readsTheSwitchAndWhetherALookWasRecorded() = runBlocking {
        var seenAnswer = """{"ok":true,"recorded":false}"""
        var readStatus = 200
        val bodies = mutableListOf<String>()
        MockWebServer().use { server ->
            server.dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest): MockResponse {
                    val path = request.path.orEmpty()
                    if (path == "/api/v1/health") return MockResponse().setBody("""{"ok":true,"hub_id":"test-hub"}""")
                    if (path.startsWith("/api/v1/ws")) return MockResponse().withWebSocketUpgrade(object : WebSocketListener() {
                        override fun onOpen(webSocket: WebSocket, response: Response) {
                            webSocket.send("""{"type":"hello","hub_id":"test-hub","features":[]}""")
                        }
                    })
                    if (path == "/api/v1/read-settings") {
                        if (request.method == "PUT") { bodies += request.body.readUtf8(); return MockResponse().setBody("""{"manual":true,"can_write":true}""") }
                        return if (readStatus == 200) MockResponse().setBody("""{"manual":true,"can_write":false}""") else MockResponse().setResponseCode(readStatus)
                    }
                    if (path == "/api/v1/sessions/m/s1/seen") { bodies += request.body.readUtf8(); return MockResponse().setBody(seenAnswer) }
                    return MockResponse().setResponseCode(404)
                }
            }
            server.start(InetAddress.getLoopbackAddress(), 0)
            val endpoint = Endpoint(server.url("/").newBuilder().host(loopback).build().toString().removeSuffix("/"), "local")
            OkHttpHubConnection(HubConnectionConfig("test-hub", null, "token", listOf(endpoint), "test"), HubNetwork("online")).use { connection ->
                withTimeout(5_000) { connection.currentHello.first { it != null } }
                val api = HttpHubPreferencesTransport(connection)
                assertEquals(ReadSettings(manual = true, canWrite = false), api.readSettings())
                assertEquals(ReadSettings(manual = true, canWrite = true), api.putReadSettings(true))
                assertFalse(api.look(SessionKey("m", "s1")))
                seenAnswer = """{"ok":true,"recorded":true}"""
                assertTrue(api.look(SessionKey("m", "s1")))
                seenAnswer = """{"ok":true}""" // a hub from before the switch: recorded
                assertTrue(api.look(SessionKey("m", "s1")))
                api.markRead(SessionKey("m", "s1"))
                assertEquals(listOf("""{"manual":true}""", "{}", "{}", "{}", """{"manual":true}"""), bodies)
                readStatus = 404
                assertNull(api.readSettings())
            }
        }
    }
}
