package persona.core.hub

import java.io.File
import java.io.IOException
import java.net.InetAddress
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestCoroutineScheduler
import kotlinx.coroutines.withTimeout
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.int
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Protocol
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import okhttp3.mockwebserver.Dispatcher
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.RecordedRequest
import okio.ByteString
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import persona.core.contracts.Endpoint
import persona.core.contracts.JsonCodec
import persona.core.contracts.TodoSendStateEvent
import persona.core.contracts.TodoSendStateFeature
import persona.core.contracts.api.AskAnswer
import persona.core.contracts.api.CoreTaskAccept
import persona.core.contracts.api.CoreTaskAcceptance
import persona.core.contracts.api.TaskAddress
import persona.core.contracts.api.TaskAnswerDelivery
import persona.core.contracts.generated.TaskID
import persona.core.contracts.generated.TaskManagerID
import persona.core.contracts.generated.TodoAskAnswer
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer

/**
 * MockWebServer and socket-trust verification covering `spec/fixtures/todo-writes/outcomes.json` (#25446):
 * - `POST /api/v1/todos/{id}/asks/{ask}/answer` (`200 delivered:"pending"` with `delivery_ref`, `200 delivered:"none"`, `423 recorded:true`, legacy missing fields)
 * - `POST /api/v1/tasks/{id}/asks/{ask}/answer` and `POST /api/v1/tasks/{id}/accept` (`202 delivered:"pending"`, `423 recorded:true`)
 * - `POST /api/v1/todos/{id}/accept` (`202 delivered:"pending"` with `delivery_ref`, `200 delivered:"none"`, `423 recorded:true`, legacy `{"ok":true}`)
 * - `POST /api/v1/assistant/conversations/{id}/route` with `asked_at` and `X-Persona-Op-Id` (`200 delivered:"pending"`, `409 recorded:true`, ordinary `409 recorded:false`)
 * - `todo_send_state` WS capability negotiation (`?features=` + `client_hello.features`) and current-socket trust gating.
 */
@OptIn(ExperimentalCoroutinesApi::class)
class TodoWriteOutcomesHubTest {
    private fun tasksApi(server: MockWebServer): HttpTasksApi {
        val http = OkHttpClient.Builder().retryOnConnectionFailure(false).build()
        return HttpTasksApi(
            requestWithOptions = { path, method, body, options ->
                val rb = body?.toString()?.toRequestBody("application/json".toMediaType())
                val builder = Request.Builder().url(server.url(path)).method(method, rb)
                options.headers.forEach { (name, value) -> builder.header(name, value) }
                http.newCall(builder.build()).execute()
            },
            features = MutableStateFlow(setOf("todo_asks", "todo_view")),
        )
    }

    @Test fun acceptRouteParses202PendingDeliveryRef200None423RecordedTrueAndLegacyOk() = runBlocking {
        MockWebServer().use { server ->
            val api = tasksApi(server)
            server.enqueue(MockResponse().setResponseCode(202).setBody("""{"ok":true,"delivered":"pending","delivery_ref":"todo_1@ref-a"}"""))
            server.enqueue(MockResponse().setResponseCode(200).setBody("""{"ok":true,"delivered":"none","reason":"No running Agent"}"""))
            server.enqueue(MockResponse().setResponseCode(200).setBody("""{"ok":true}"""))
            server.enqueue(
                MockResponse().setResponseCode(423).setBody(
                    """{"error":"Unsent draft in input box","code":"input_draft","delivered":"none","recorded":true}""",
                ),
            )

            val pending = api.acceptTaskWithDelivery("todo-1", "2026-12-10T09:00:00Z")
            assertEquals(TaskAnswerDelivery.Pending, pending.delivery)
            assertEquals("todo_1@ref-a", pending.deliveryRef)

            val supervisor = api.acceptTaskWithDelivery("todo-1", "2026-12-10T09:00:00Z")
            assertEquals(TaskAnswerDelivery.RecordedForSupervisor, supervisor.delivery)
            assertNull(supervisor.deliveryRef)

            val legacy = api.acceptTaskWithDelivery("todo-1", "2026-12-10T09:00:00Z")
            assertEquals(TaskAnswerDelivery.Delivered, legacy.delivery)
            assertNull(legacy.deliveryRef)

            try {
                api.acceptTaskWithDelivery("todo-1", "2026-12-10T09:00:00Z")
                fail("Expected 423 input_draft refusal")
            } catch (e: HubFailure) {
                assertEquals(423, e.status)
                assertEquals("input_draft", e.code)
                assertEquals("none", e.delivered)
                assertTrue(e.recorded)
                assertEquals("Unsent draft in input box", e.message)
            }
        }
    }

    @Test fun conversationRouteWithAskedAtParsesPending409RecordedTrueAndPlain409RecordedFalse() = runBlocking {
        MockWebServer().use { server ->
            val api = tasksApi(server)
            val feedItemJson = """{"id":"item-1","conversation":"conv-1","at":"2026-12-10T09:01:00Z","kind":"routed","body":{"text":"Ryokan Hanami, please"}}"""
            server.enqueue(
                MockResponse().setResponseCode(200).setBody(
                    """{"item":$feedItemJson,"delivered":"pending","delivery_ref":"todo_1@route-ref"}""",
                ),
            )
            server.enqueue(
                MockResponse().setResponseCode(409).setBody(
                    """{"error":"Input box has unsent text","code":"input_draft","delivered":"none","recorded":true}""",
                ),
            )
            server.enqueue(
                MockResponse().setResponseCode(409).setBody(
                    """{"error":"No running agent","code":"conflict","delivered":"none"}""",
                ),
            )
            server.enqueue(
                MockResponse().setResponseCode(200).setBody("""{"item":$feedItemJson}"""),
            )

            val pending = api.routeWithDelivery(
                conversation = "conv-1",
                todoId = "todo-1",
                text = "Ryokan Hanami, please",
                askedAt = "2026-12-10T09:00:00Z",
                operationId = "op-route-1",
            )
            assertEquals(TaskAnswerDelivery.Pending, pending.delivery)
            assertEquals("todo_1@route-ref", pending.deliveryRef)
            assertEquals("item-1", pending.item.id)
            val firstReq = server.takeRequest()
            assertEquals("/api/v1/assistant/conversations/conv-1/route", firstReq.path)
            assertEquals("op-route-1", firstReq.getHeader("X-Persona-Op-Id"))
            val firstBody = JsonCodec.parseToJsonElement(firstReq.body.readUtf8()).jsonObject
            assertEquals("todo-1", firstBody["todo_id"]?.jsonPrimitive?.content)
            assertEquals("Ryokan Hanami, please", firstBody["text"]?.jsonPrimitive?.content)
            assertEquals("2026-12-10T09:00:00Z", firstBody["asked_at"]?.jsonPrimitive?.content)

            try {
                api.routeWithDelivery("conv-1", "todo-1", "Ryokan Hanami, please", "2026-12-10T09:00:00Z", "op-route-2")
                fail("Expected 409 recorded:true refusal")
            } catch (e: HubFailure) {
                assertEquals(409, e.status)
                assertEquals("input_draft", e.code)
                assertEquals("none", e.delivered)
                assertTrue(e.recorded)
            }
            server.takeRequest()

            try {
                api.routeWithDelivery("conv-1", "todo-1", "Ryokan Hanami, please", "2026-12-10T09:00:00Z", "op-route-3")
                fail("Expected plain 409 conflict refusal")
            } catch (e: HubFailure) {
                assertEquals(409, e.status)
                assertEquals("conflict", e.code)
                assertEquals("none", e.delivered)
                assertFalse(e.recorded)
            }
            server.takeRequest()

            val legacy = api.routeWithDelivery("conv-1", "todo-1", "Plain message")
            assertEquals(TaskAnswerDelivery.Delivered, legacy.delivery)
            assertNull(legacy.deliveryRef)
            val legacyReq = server.takeRequest()
            assertNull(legacyReq.getHeader("X-Persona-Op-Id"))
            assertNull(JsonCodec.parseToJsonElement(legacyReq.body.readUtf8()).jsonObject["asked_at"])
        }
    }

    @Test fun replaysOutcomesFixtureAnswerAndMessageCasesAgainstHttpTasksApi() = runBlocking {
        val fixtureFile = findOutcomesFixture()
        val root = JsonCodec.parseToJsonElement(fixtureFile.readText()).jsonObject
        val cases = root["cases"]!!.jsonArray
        assertTrue("Expected non-empty fixture cases", cases.size >= 20)

        MockWebServer().use { server ->
            val api = tasksApi(server)
            val feedItemJson = """{"id":"item-fx","conversation":"conv-1","at":"2026-12-10T09:01:00Z","kind":"routed","body":{"text":"Ryokan Hanami, please"}}"""
            for (element in cases) {
                val item = element.jsonObject
                val name = item["name"]!!.jsonPrimitive.content
                val input = item["input"]!!.jsonObject
                val route = input["route"]!!.jsonPrimitive.content
                val expected = item["expected"]!!.jsonObject
                val status = expected["status"]!!.jsonPrimitive.int
                val code = expected["code"]?.jsonPrimitive?.content
                val delivered = expected["delivered"]?.jsonPrimitive?.content
                val recorded = expected["recorded"]?.jsonPrimitive?.booleanOrNull == true

                val body = buildString {
                    append('{')
                    val parts = mutableListOf<String>()
                    if (status in 200..299) {
                        if (route == "answer") {
                            parts += """"ask":"todo:decision@2026-12-10T09:00:00Z""""
                            parts += """"outcome":"answered""""
                        } else {
                            parts += """"item":$feedItemJson"""
                        }
                    } else {
                        parts += """"error":"Refused: $name""""
                        if (code != null) parts += """"code":"$code""""
                    }
                    if (delivered != null) parts += """"delivered":"$delivered""""
                    if (delivered == "pending") parts += """"delivery_ref":"ref-$name""""
                    if (recorded) parts += """"recorded":true"""
                    append(parts.joinToString(","))
                    append('}')
                }
                server.enqueue(MockResponse().setResponseCode(status).setBody(body))

                if (route == "answer") {
                    val answerObj = input["answer"]!!.jsonObject
                    val askAnswer = TodoAskAnswer(
                        option = answerObj["option"]?.jsonPrimitive?.content,
                        text = answerObj["text"]?.jsonPrimitive?.content,
                    )
                    if (status in 200..299) {
                        val reply = api.answerAsk("todo-kyoto", "todo:decision@2026-12-10T09:00:00Z", askAnswer, "op-$name")
                        assertEquals("Case $name delivered", delivered, reply.delivered)
                        assertEquals("Case $name delivery_ref", if (delivered == "pending") "ref-$name" else null, reply.deliveryRef)
                    } else {
                        try {
                            api.answerAsk("todo-kyoto", "todo:decision@2026-12-10T09:00:00Z", askAnswer, "op-$name")
                            fail("Case $name expected failure $status")
                        } catch (e: HubFailure) {
                            assertEquals("Case $name status", status, e.status)
                            assertEquals("Case $name code", code, e.code)
                            assertEquals("Case $name delivered", delivered, e.delivered)
                            assertEquals("Case $name recorded", recorded, e.recorded)
                        }
                    }
                } else {
                    if (status in 200..299) {
                        val res = api.routeWithDelivery("conv-1", "todo-kyoto", "Ryokan Hanami, please", operationId = "op-$name")
                        assertEquals("Case $name delivery", TaskAnswerDelivery.fromWire(delivered), res.delivery)
                    } else {
                        try {
                            api.routeWithDelivery("conv-1", "todo-kyoto", "Ryokan Hanami, please", operationId = "op-$name")
                            fail("Case $name expected failure $status")
                        } catch (e: HubFailure) {
                            assertEquals("Case $name status", status, e.status)
                            assertEquals("Case $name code", code, e.code)
                            assertEquals("Case $name delivered", delivered, e.delivered)
                            assertEquals("Case $name recorded", recorded, e.recorded)
                        }
                    }
                }
                server.takeRequest()
            }
        }
    }

    @Test fun coreTasksApiAcceptAndAnswerAskParse202PendingAnd423RecordedTrue() = runBlocking {
        val address = TaskAddress(TaskManagerID("assistant"), TaskID("todo-kyoto"))
        val askedAt = "2026-12-10T09:00:00Z"
        val askId = "todo:decision@$askedAt"
        val wire = okhttp3.mockwebserver.MockWebServer()
        wire.dispatcher = object : Dispatcher() {
            private var acceptCalls = 0
            private var askCalls = 0
            override fun dispatch(request: RecordedRequest): MockResponse = when (request.requestUrl?.encodedPath) {
                "/api/v1/tasks/todo-kyoto/accept" -> when (++acceptCalls) {
                    1 -> MockResponse().setResponseCode(202).setBody("""{"ok":true,"delivered":"pending","delivery_ref":"ref-core-1"}""")
                    else -> MockResponse().setResponseCode(423).setBody("""{"error":"Input draft present","code":"input_draft","delivered":"none","recorded":true}""")
                }
                "/api/v1/tasks/todo-kyoto/asks/todo:decision@$askedAt/answer" -> when (++askCalls) {
                    1 -> MockResponse().setResponseCode(200).setBody("""{"ask":"$askId","outcome":"answered","delivered":"pending","delivery_ref":"ref-core-ask"}""")
                    else -> MockResponse().setResponseCode(423).setBody("""{"error":"Dialog open","code":"dialog_open","delivered":"none","recorded":true,"dialog":"Trust folder?"}""")
                }
                else -> MockResponse().setBody("""{"ok":true,"hub_id":"hub-core"}""")
            }
        }
        wire.start(InetAddress.getLoopbackAddress(), 0)
        val scheduler = TestCoroutineScheduler()
        val conn = OkHttpHubConnection(
            HubConnectionConfig("hub-core", null, "token", listOf(Endpoint(wire.url("/").toString(), "lan")), "test"),
            HubNetwork("net", transport = HubNetworkTransport.Wifi),
            dispatcher = StandardTestDispatcher(scheduler),
            clockMillis = { scheduler.currentTime },
            webSocketFactory = object : WebSocket.Factory {
                override fun newWebSocket(request: Request, listener: WebSocketListener): WebSocket {
                    val socket = FakeSocket(request, listener)
                    listener.onOpen(socket, Response.Builder().request(request).protocol(Protocol.HTTP_1_1).code(101).message("OK").build())
                    socket.receive("""{"type":"hello","hub_id":"hub-core","todo_send_state":1,"features":["todo_send_state"]}""")
                    return socket
                }
            },
        )
        try {
            val api = HttpCoreTasksApi(conn)
            // Drive connection online so route is established.
            withTimeout(5_000) {
                while (conn.route.value == null) {
                    scheduler.runCurrent()
                    delay(10)
                }
            }

            val acceptance = api.accept(address, CoreTaskAccept(askedAt = askedAt, option = "Ryokan Hanami"))
            assertEquals(CoreTaskAcceptance.Delivery.Pending, acceptance.delivered)
            assertEquals(TaskAnswerDelivery.Pending, acceptance.toTaskAnswerDelivery())
            assertEquals("ref-core-1", acceptance.deliveryRef)

            try {
                api.accept(address, CoreTaskAccept(askedAt = askedAt, option = "Ryokan Hanami"))
                fail("Expected 423 on core accept")
            } catch (e: HubFailure) {
                assertEquals(423, e.status)
                assertEquals("input_draft", e.code)
                assertEquals("none", e.delivered)
                assertTrue(e.recorded)
            }

            val askReply = api.answerAsk(address, askId, TodoAskAnswer(option = "Ryokan Hanami"), "op-core-1")
            assertEquals("pending", askReply.delivered)
            assertEquals("ref-core-ask", askReply.deliveryRef)

            try {
                api.answerAsk(address, askId, TodoAskAnswer(option = "Ryokan Hanami"), "op-core-2")
                fail("Expected 423 on core answerAsk")
            } catch (e: HubFailure) {
                assertEquals(423, e.status)
                assertEquals("dialog_open", e.code)
                assertEquals("none", e.delivered)
                assertTrue(e.recorded)
                assertEquals("Trust folder?", e.dialog)
            }
        } finally {
            conn.close()
            wire.shutdown()
        }
    }

    @Test fun okHttpHubConnectionNegotiatesAndTrustGatesTodoSendStateEvents() = runBlocking {
        val scheduler = TestCoroutineScheduler()
        val sockets = mutableListOf<FakeSocket>()
        val helloJson = java.util.concurrent.atomic.AtomicReference(
            """{"type":"hello","hub_id":"hub-ws","todo_send_state":1,"features":["client_hello","todo_send_state"]}""",
        )
        val server = okhttp3.mockwebserver.MockWebServer().apply {
            dispatcher = object : Dispatcher() {
                override fun dispatch(request: RecordedRequest) = MockResponse().setBody("""{"ok":true,"hub_id":"hub-ws"}""")
            }
            start(InetAddress.getLoopbackAddress(), 0)
        }
        val conn = OkHttpHubConnection(
            HubConnectionConfig("hub-ws", null, "token", listOf(Endpoint(server.url("/").toString(), "lan")), "test"),
            HubNetwork("net", transport = HubNetworkTransport.Wifi),
            dispatcher = StandardTestDispatcher(scheduler),
            clockMillis = { scheduler.currentTime },
            webSocketFactory = object : WebSocket.Factory {
                override fun newWebSocket(request: Request, listener: WebSocketListener): WebSocket {
                    val socket = FakeSocket(request, listener)
                    synchronized(sockets) { sockets += socket }
                    listener.onOpen(socket, Response.Builder().request(request).protocol(Protocol.HTTP_1_1).code(101).message("OK").build())
                    socket.receive(helloJson.get())
                    return socket
                }
            },
        )
        val received = mutableListOf<TodoSendStateEvent>()
        val watcher = Job()
        CoroutineScope(StandardTestDispatcher(scheduler) + watcher).launch {
            conn.events.collect { if (it is TodoSendStateEvent) received += it }
        }
        try {
            withTimeout(5_000) {
                while (sockets.isEmpty()) {
                    scheduler.runCurrent()
                    delay(10)
                }
            }
            repeat(5) { scheduler.runCurrent(); delay(5) }
            val first = sockets.first()
            // Advertised in both WS query ?features= and client_hello.features.
            val urlFeatures = first.request.url.queryParameter("features").orEmpty().split(",")
            assertTrue("WS URL must declare todo_send_state", TodoSendStateFeature in urlFeatures)
            val clientHello = first.sent.firstOrNull { it["type"]?.jsonPrimitive?.content == "client_hello" }
            assertNotNull("Expected client_hello frame", clientHello)
            val helloFeatures = (clientHello!!["features"] as JsonArray).map { it.jsonPrimitive.content }
            assertTrue("client_hello must declare todo_send_state", TodoSendStateFeature in helloFeatures)

            // Trusted socket delivers and stamps socketGeneration.
            val firstGen = requireNotNull(conn.currentHello.value).generation
            first.receive("""{"type":"todo_send_state","todo_id":"todo-1","client_op_id":"op-1","state":"unknown","at":"2026-12-10T09:00:01Z","socketGeneration":999}""")
            first.receive("""{"type":"todo_send_state","todo_id":"todo-1","client_op_id":"op-1","state":"delivered","at":"2026-12-10T09:00:05Z"}""")
            scheduler.runCurrent()
            assertEquals(2, received.size)
            assertEquals(firstGen, received[0].socketGeneration)
            assertEquals("unknown", received[0].state)
            assertEquals("delivered", received[1].state)

            // Older hub without top-level todo_send_state: 1 drops todo_send_state frames even if feature string is listed.
            helloJson.set("""{"type":"hello","hub_id":"hub-ws","features":["client_hello","todo_send_state"]}""")
            first.close(1001, "restart")
            scheduler.advanceTimeBy(1_000)
            withTimeout(5_000) {
                while (sockets.size < 2) {
                    scheduler.runCurrent()
                    delay(10)
                }
            }
            repeat(5) { scheduler.runCurrent(); delay(5) }
            val second = sockets.last()
            assertNull(conn.currentHello.value?.hello?.todoSendState)
            second.receive("""{"type":"todo_send_state","todo_id":"todo-1","client_op_id":"op-2","state":"delivered","at":"2026-12-10T09:00:10Z"}""")
            scheduler.runCurrent()
            assertEquals(2, received.size)
        } finally {
            watcher.cancel()
            conn.close()
            server.shutdown()
        }
    }

    private fun findOutcomesFixture(): File {
        var dir: File? = File(System.getProperty("user.dir") ?: ".").absoluteFile
        repeat(6) {
            val candidate = File(dir, "spec/fixtures/todo-writes/outcomes.json")
            if (candidate.isFile) return candidate
            dir = dir?.parentFile
        }
        error("Could not locate spec/fixtures/todo-writes/outcomes.json from ${System.getProperty("user.dir")}")
    }

    private class FakeSocket(val request: Request, private val listener: WebSocketListener) : WebSocket {
        val sent = mutableListOf<JsonObject>()
        fun receive(text: String) = listener.onMessage(this, text)
        override fun request() = request
        override fun queueSize() = 0L
        override fun send(text: String): Boolean {
            sent += JsonCodec.parseToJsonElement(text).jsonObject
            return true
        }
        override fun send(bytes: ByteString) = true
        override fun close(code: Int, reason: String?): Boolean {
            if (reason != null) listener.onClosing(this, code, reason)
            return true
        }
        override fun cancel() = Unit
    }
}
