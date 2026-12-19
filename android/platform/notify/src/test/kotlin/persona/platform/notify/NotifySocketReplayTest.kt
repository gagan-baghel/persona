package persona.platform.notify

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.onEach
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Endpoint
import persona.core.contracts.JsonCodec
import persona.core.contracts.Machine
import persona.core.contracts.NotifyEvent
import persona.core.contracts.Session
import persona.core.contracts.api.DeviceNotificationPreferences
import persona.core.contracts.api.SessionsRepository
import persona.core.hub.HubConnectionConfig
import persona.core.hub.HubNetwork
import persona.core.hub.OkHttpHubConnection

class NotifySocketReplayTest {
    @Test fun stalledHandlerPresentsOrdinaryAlertOnceAcrossSocketReplacement() = runBlocking {
        val sockets = Channel<WebSocket>(4)
        val acks = Channel<String>(4)
        val frames = Channel<Unit>(2)
        val entered = CompletableDeferred<Unit>()
        val release = CompletableDeferred<Unit>()
        val posts = mutableListOf<String?>()
        var failNextLookup = false
        val sessions = object : SessionsRepository {
            override val machines = MutableStateFlow<List<Machine>>(emptyList())
            override val sessions = MutableStateFlow<List<Session>>(emptyList())
            override suspend fun refresh() = Unit
        }
        val hello = """{"type":"hello","hub_id":"hub","event_stream":"stream","event_seq":1,"notify_replay":true,"features":["client_hello","ws_notify","ws_notify_replay_v1"]}"""
        val alert = """{"type":"notify","kind":"alert","machine_id":"","session_id":"","id":"target","delivery_id":"delivery"}"""
        MockWebServer().use { server ->
            server.dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest): MockResponse {
                    if (request.requestUrl?.encodedPath == "/api/v1/health") {
                        return MockResponse().setBody("""{"ok":true,"hub_id":"hub"}""")
                    }
                    return MockResponse().withWebSocketUpgrade(object : WebSocketListener() {
                        override fun onOpen(webSocket: WebSocket, response: Response) { webSocket.send(hello) }
                        override fun onMessage(webSocket: WebSocket, text: String) {
                            val message = JsonCodec.parseToJsonElement(text).jsonObject
                            when (message["type"]?.jsonPrimitive?.content) {
                                "client_hello" -> sockets.trySend(webSocket)
                                "notify_ack" -> acks.trySend(message.getValue("delivery_id").jsonPrimitive.content)
                            }
                        }
                    })
                }
            }
            server.start()
            val config = HubConnectionConfig("hub", null, "token", listOf(Endpoint(server.url("/").toString(), "lan")), "test")
            OkHttpHubConnection(config, HubNetwork("test")).use { connection ->
                val delivery = NotificationDelivery(RecordingCenter(), sessions, { false }, { _, _, _ -> }, { posts += it.id }, {},
                    preferences = { entered.complete(Unit); release.await(); DeviceNotificationPreferences() },
                    groupPreferences = {
                        if (failNextLookup) { failNextLookup = false; null }
                        else { release.await(); DeviceNotificationPreferences() }
                    },
                    acknowledge = connection::acknowledgeNotify)
                val consumer = launch(start = CoroutineStart.UNDISPATCHED) {
                    connection.events.onEach { if (it is NotifyEvent && it.id == "target") frames.send(Unit) }
                        .notificationEvents().collect(delivery::accept)
                }
                try {
                    withTimeout(15_000) {
                        val first = sockets.receive()
                        assertTrue(first.send("""{"type":"notify","kind":"alert","machine_id":"","session_id":"","id":"stall"}"""))
                        entered.await()
                        repeat(64) { assertTrue(first.send("""{"type":"interaction_resolved","id":"buffer-$it"}""")) }
                        assertTrue(first.send(alert))
                        frames.receive()
                        assertTrue(posts.isEmpty())
                        assertTrue(acks.tryReceive().isFailure)
                        for (seq in 2..1537) {
                            if (!first.send("""{"type":"todos","event_seq":$seq}""")) break
                        }
                        val next = sockets.receive()
                        assertTrue(next !== first)
                        assertTrue(next.send(alert))
                        release.complete(Unit)
                        frames.receive()
                        assertEquals(listOf("delivery", "delivery"), List(2) { acks.receive() })
                        assertEquals(listOf("stall", "target"), posts)
                        failNextLookup = true
                        assertTrue(next.send("""{"type":"notify","kind":"alert","machine_id":"","session_id":"","id":"live","delivery_id":"live-delivery"}"""))
                        assertEquals("live-delivery", acks.receive())
                        assertEquals(listOf("stall", "target", "live"), posts)
                        assertTrue(sockets.tryReceive().isFailure)
                    }
                } finally {
                    consumer.cancelAndJoin()
                }
            }
        }
    }
}
