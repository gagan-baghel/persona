package persona.core.hub

import java.net.InetAddress
import java.util.concurrent.CopyOnWriteArrayList
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestCoroutineScheduler
import kotlinx.coroutines.withTimeout
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.Protocol
import okhttp3.Request
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import okhttp3.mockwebserver.RecordedRequest
import okio.ByteString
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.CountsEvent
import persona.core.contracts.CountsViewFeature
import persona.core.contracts.Endpoint
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.generated.CountsEpoch

@OptIn(ExperimentalCoroutinesApi::class)
class CountsViewTransportTest {
    private class FakeSocket(val request: Request, private val listener: WebSocketListener) : WebSocket {
        val sent = CopyOnWriteArrayList<String>()
        fun open() = listener.onOpen(this, Response.Builder().request(request).protocol(Protocol.HTTP_1_1).code(101).message("Switching Protocols").build())
        fun receive(text: String) = listener.onMessage(this, text)
        // As OkHttp reports a hub's close frame: onClosing, then onClosed. The connection acts on onClosing; with
        // onClosed alone it only noticed the drop at its 45 s liveness limit.
        fun closeRemote(code: Int = 1001, reason: String = "restart") {
            listener.onClosing(this, code, reason)
            listener.onClosed(this, code, reason)
        }
        override fun request() = request
        override fun queueSize() = 0L
        override fun send(text: String): Boolean { sent += text; return true }
        override fun send(bytes: ByteString) = true
        override fun close(code: Int, reason: String?) = true
        override fun cancel() = Unit
    }

    private class Harness(private val onOpen: (FakeSocket) -> Unit) : AutoCloseable {
        val scheduler = TestCoroutineScheduler()
        val sockets = CopyOnWriteArrayList<FakeSocket>()
        private val server = MockWebServer().apply {
            dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest) =
                    MockResponse().setBody("""{"ok":true,"hub_id":"test-hub","features":["client_hello","counts_view"]}""")
            }
            start(InetAddress.getLoopbackAddress(), 0)
        }
        val connection = OkHttpHubConnection(
            config = HubConnectionConfig("test-hub", null, "token", listOf(Endpoint(server.url("/").toString(), "lan")), "test"),
            initialNetwork = HubNetwork("net"),
            dispatcher = StandardTestDispatcher(scheduler),
            clockMillis = { scheduler.currentTime },
            webSocketFactory = WebSocket.Factory { request, listener ->
                FakeSocket(request, listener).also { socket ->
                    sockets += socket
                    onOpen(socket)
                }
            },
        )

        suspend fun awaitSocket(count: Int): FakeSocket {
            withTimeout(5_000) {
                while (sockets.size < count) {
                    scheduler.advanceTimeBy(100)
                    scheduler.runCurrent()
                    delay(10)
                }
            }
            scheduler.runCurrent()
            return sockets[count - 1]
        }

        override fun close() {
            connection.close()
            server.shutdown()
        }
    }

    @Test fun advertisesCountsViewAndCapturesInitialAndLiveSnapshots() = runBlocking {
        Harness { socket ->
            socket.open()
            socket.receive("""{"type":"hello","hub_id":"test-hub","features":["client_hello","counts_view"]}""")
            // Hub pushes kept views on connect before late subscribers attach to connection.events.
            socket.receive("""{"type":"counts","manager":"assistant","view":{"epoch":"e1","rev":5,"as_of":1795593605000,"build":"1.0.0","counts":{"agents_needs_you":{"n":2},"todos_needs_you":{"n":3},"persona_cards":{"n":1}}}}""")
        }.use { harness ->
            val socket = harness.awaitSocket(1)
            withTimeout(5_000) {
                while (harness.connection.state.value != ConnectionState.Online) {
                    harness.scheduler.advanceTimeBy(50)
                    harness.scheduler.runCurrent()
                    delay(10)
                }
            }

            // 1. Handshake advertises counts_view on both WS query ?features= and client_hello.features.
            val queryFeatures = socket.request.url.queryParameter("features").orEmpty().split(",")
            assertTrue("WS query must include counts_view: $queryFeatures", CountsViewFeature in queryFeatures)
            val clientHello = socket.sent.map { Json.parseToJsonElement(it).jsonObject }
                .first { it["type"]?.jsonPrimitive?.content == "client_hello" }
            val helloFeatures = clientHello.getValue("features").jsonArray.map { it.jsonPrimitive.content }
            assertTrue("client_hello must include counts_view: $helloFeatures", CountsViewFeature in helloFeatures)

            // 2. Initial connect snapshot was retained in latestCountsViews even before any events collector attached.
            val initial = harness.connection.latestCountsViews["assistant"]
            assertEquals(CountsEpoch("e1"), initial?.epoch)
            assertEquals(5, initial?.rev)
            assertEquals(2, initial?.counts?.agentsNeedsYou?.n)
            assertEquals(3, initial?.counts?.todosNeedsYou?.n)
            assertEquals(1, initial?.counts?.personaCards?.n)

            // 3. Live events follow epoch/rev monotonicity and retain on view:null.
            val received = CopyOnWriteArrayList<CountsEvent>()
            val watchJob = Job()
            CoroutineScope(StandardTestDispatcher(harness.scheduler) + watchJob).launch(start = CoroutineStart.UNDISPATCHED) {
                harness.connection.events.collect { if (it is CountsEvent) received += it }
            }
            try {
                // Lower rev in same epoch must not downgrade latestCountsViews.
                socket.receive("""{"type":"counts","manager":"assistant","view":{"epoch":"e1","rev":4,"as_of":1795593604000,"build":"1.0.0","counts":{"agents_needs_you":{"n":9}}}}""")
                // Manager disconnect sends view:null, retaining the last snapshot.
                socket.receive("""{"type":"counts","manager":"assistant","view":null}""")
                // New epoch rev 1 replaces previous epoch rev 5.
                socket.receive("""{"type":"counts","manager":"assistant","view":{"epoch":"e2","rev":1,"as_of":1795593610000,"build":"1.0.0","counts":{"agents_needs_you":{"n":0}}}}""")
                // Malformed frame is ignored cleanly.
                socket.receive("""{"type":"counts","manager":"assistant","view":{"epoch":"","rev":-1}}""")
                withTimeout(5_000) {
                    while (received.size < 3) {
                        harness.scheduler.runCurrent()
                        delay(10)
                    }
                }

                assertEquals(3, received.size)
                assertNull(received[1].view)
                val latest = harness.connection.latestCountsViews["assistant"]
                assertEquals(CountsEpoch("e2"), latest?.epoch)
                assertEquals(1, latest?.rev)
                assertEquals(0, latest?.counts?.agentsNeedsYou?.n)
            } finally {
                watchJob.cancel()
            }
        }
    }

    @Test fun helloWithoutCountsViewClearsRetainedConnectionSnapshots() = runBlocking {
        var supportCounts = true
        Harness { socket ->
            socket.open()
            if (supportCounts) {
                socket.receive("""{"type":"hello","hub_id":"test-hub","features":["client_hello","counts_view"]}""")
                socket.receive("""{"type":"counts","manager":"assistant","view":{"epoch":"e1","rev":2,"as_of":1795593602000,"build":"1.0.0","counts":{"agents_needs_you":{"n":4}}}}""")
            } else {
                socket.receive("""{"type":"hello","hub_id":"test-hub","features":["client_hello"]}""")
            }
        }.use { harness ->
            val first = harness.awaitSocket(1)
            withTimeout(5_000) {
                while (harness.connection.latestCountsViews["assistant"] == null) {
                    harness.scheduler.advanceTimeBy(50)
                    harness.scheduler.runCurrent()
                    delay(10)
                }
            }
            assertEquals(4, harness.connection.latestCountsViews["assistant"]?.counts?.agentsNeedsYou?.n)

            supportCounts = false
            first.closeRemote()
            harness.awaitSocket(2)
            withTimeout(5_000) {
                while (harness.connection.latestCountsViews.isNotEmpty()) {
                    harness.scheduler.advanceTimeBy(50)
                    harness.scheduler.runCurrent()
                    delay(10)
                }
            }
            assertTrue("old hub hello must clear retained snapshots", harness.connection.latestCountsViews.isEmpty())
        }
    }
}
