package persona.core.hub

import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.runBlocking
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.mockwebserver.MockResponse
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import persona.core.contracts.JsonCodec
import persona.core.contracts.Todo
import persona.core.contracts.api.AskAnswer
import persona.core.contracts.api.TaskAnswerDelivery
import persona.core.contracts.generated.TodoAskAnswer
import persona.core.contracts.generated.TodoAskAnswerOutcome
import persona.core.contracts.generated.TodoAskOutcome
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer

/**
 * Contract and transport tests for blocked decision rounds (#25490 / #25534 / #25571):
 * decoding `delivery: "blocked"` + verbatim `chosen`, Send again (`chosen`), Don't handle (`decline` -> 200 answered,
 * `delivered: "none"`), and preserving 409 `answer_recorded` error messages across asks, accept, and conversation routes.
 */
class HttpTasksApiBlockedRoundTest {
    private fun api(server: MockWebServer): HttpTasksApi {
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

    @Test fun decodesBlockedDeliveryAndVerbatimChosenOnTodoAskAndOwnerAsk() {
        val chosen = "**Ryokan** `Hanami` (¥58k)"
        val raw = """
            {
              "id": "todo-kyoto",
              "title": "Book Kyoto ryokan",
              "ask": {
                "outcome": "decide",
                "verdict": "Which ryokan?",
                "question": "Which ryokan should we book?",
                "asked_at": "2026-12-10T09:00:00Z",
                "delivery": "blocked",
                "chosen": "**Ryokan** `Hanami` (¥58k)",
                "default": "never",
                "resume_terminal": { "machine_id": "m-mac", "session_id": "s-kyoto" },
                "options": [
                  { "label": "**Ryokan** `Hanami` (¥58k)", "leads_to": "Books Hanami" },
                  { "label": "Kaede", "leads_to": "Books Kaede" }
                ]
              },
              "view": {
                "phase": "needs_you",
                "section": "needs_you",
                "reason": "owner_decides",
                "asks": [
                  {
                    "id": "todo:decision@2026-12-10T09:00:00Z",
                    "kind": "decision",
                    "home": "todo",
                    "round": "2026-12-10T09:00:00Z",
                    "text": "Which ryokan?",
                    "delivery": "blocked",
                    "chosen": "**Ryokan** `Hanami` (¥58k)"
                  }
                ]
              }
            }
        """.trimIndent()

        val todo = JsonCodec.decodeFromString<Todo>(raw)
        assertEquals("blocked", todo.ask?.delivery)
        assertEquals(chosen, todo.ask?.chosen)
        assertEquals("m-mac", todo.ask?.resumeTerminal?.machineId?.raw)
        assertEquals("s-kyoto", todo.ask?.resumeTerminal?.sessionId?.raw)
        val viewAsk = todo.view?.asks?.single()
        assertEquals("blocked", viewAsk?.delivery)
        assertEquals(chosen, viewAsk?.chosen)
    }

    @Test fun sendAgainAndPendingOrNoneDeliveriesSucceedWithoutError() = runBlocking {
        MockWebServer().use { server ->
            val api = api(server)
            server.enqueue(MockResponse().setResponseCode(202).setBody("""{"ok":true,"delivered":"pending","delivery_ref":"ref-1"}"""))
            server.enqueue(MockResponse().setResponseCode(200).setBody("""{"ok":true,"delivered":"none"}"""))
            server.enqueue(MockResponse().setResponseCode(200).setBody("""{"ok":true}"""))

            val pending = api.answerTaskWithDelivery("todo-1", "2026-12-10T09:00:00Z", AskAnswer.Option("Ryokan Hanami"))
            assertEquals(TaskAnswerDelivery.Pending, pending)
            val firstReq = server.takeRequest()
            assertEquals("/api/v1/tasks/todo-1/accept", firstReq.path)
            assertEquals("""{"asked_at":"2026-12-10T09:00:00Z","option":"Ryokan Hanami"}""", firstReq.body.readUtf8())

            val supervisor = api.answerTaskWithDelivery("todo-1", "2026-12-10T09:00:00Z", AskAnswer.Option("Ryokan Hanami"))
            assertEquals(TaskAnswerDelivery.RecordedForSupervisor, supervisor)
            server.takeRequest()

            val delivered = api.answerTaskWithDelivery("todo-1", "2026-12-10T09:00:00Z", AskAnswer.Option("Ryokan Hanami"))
            assertEquals(TaskAnswerDelivery.Delivered, delivered)
        }
    }

    @Test fun dontHandlePostsDeclineToAsksRouteAndParses200AnsweredDeliveredNone() = runBlocking {
        MockWebServer().use { server ->
            val api = api(server)
            server.enqueue(
                MockResponse().setResponseCode(200).setBody(
                    """{"ask":"step:s1/todo:decision@2026-12-10T09:00:00Z","outcome":"answered","delivered":"none"}""",
                ),
            )
            val reply = api.answerAsk(
                todoId = "todo-1",
                askId = "step:s1/todo:decision@2026-12-10T09:00:00Z",
                answer = TodoAskAnswer(outcome = TodoAskAnswerOutcome.DECLINE),
                operationId = "op-decline-1",
            )
            assertEquals(TodoAskOutcome.ANSWERED, reply.outcome)
            assertEquals("none", reply.delivered)

            val req = server.takeRequest()
            assertEquals("POST", req.method)
            assertEquals("/api/v1/tasks/todo-1/asks/step:s1%2Ftodo:decision@2026-12-10T09:00:00Z/answer", req.path)
            assertEquals("op-decline-1", req.getHeader("X-Persona-Op-Id"))
            assertEquals("""{"outcome":"decline"}""", req.body.readUtf8())
        }
    }

    @Test fun conflict409AnswerRecordedPreservesHubMessageAcrossAllThreeWriteRoutes() = runBlocking {
        val hubMessage = "Already recorded \"Ryokan Hanami\"; send it again instead of choosing another answer."
        val errorBody = """{"error":"Already recorded \"Ryokan Hanami\"; send it again instead of choosing another answer.","code":"answer_recorded","delivered":"none"}"""
        MockWebServer().use { server ->
            val api = api(server)
            server.enqueue(MockResponse().setResponseCode(409).setBody(errorBody))
            server.enqueue(MockResponse().setResponseCode(409).setBody(errorBody))
            server.enqueue(MockResponse().setResponseCode(409).setBody(errorBody))

            // 1. asks route
            try {
                api.answerAsk("todo-1", "todo:decision@2026-12-10T09:00:00Z", TodoAskAnswer(option = "Kaede"), "op-1")
                fail("Expected 409 answer_recorded on asks route")
            } catch (e: HubFailure) {
                assertEquals(409, e.status)
                assertEquals("answer_recorded", e.code)
                assertEquals("none", e.delivered)
                assertEquals(hubMessage, e.message)
                assertFalse(e.recorded)
            }

            // 2. accept route
            try {
                api.answerTaskWithDelivery("todo-1", "2026-12-10T09:00:00Z", AskAnswer.Option("Kaede"))
                fail("Expected 409 answer_recorded on accept route")
            } catch (e: HubFailure) {
                assertEquals(409, e.status)
                assertEquals("answer_recorded", e.code)
                assertEquals("none", e.delivered)
                assertEquals(hubMessage, e.message)
            }

            // 3. conversation route
            try {
                api.route("conv-1", "todo-1", "Kaede")
                fail("Expected 409 answer_recorded on conversation route")
            } catch (e: HubFailure) {
                assertEquals(409, e.status)
                assertEquals("answer_recorded", e.code)
                assertEquals("none", e.delivered)
                assertEquals(hubMessage, e.message)
            }
        }
    }

    @Test fun refusalWithRecordedTrueParsesRecordedFlagDialogAndTerminal() = runBlocking {
        MockWebServer().use { server ->
            val api = api(server)
            server.enqueue(
                MockResponse().setResponseCode(423).setBody(
                    """{"error":"Terminal dialog open","code":"dialog_open","delivered":"none","recorded":true,"dialog":"Trust folder?","machine_id":"m-1","session_id":"s-1"}""",
                ),
            )
            try {
                api.answerTaskWithDelivery("todo-1", "2026-12-10T09:00:00Z", AskAnswer.Option("Ryokan Hanami"))
                fail("Expected 423 dialog_open refusal")
            } catch (e: HubFailure) {
                assertEquals(423, e.status)
                assertEquals("dialog_open", e.code)
                assertEquals("none", e.delivered)
                assertTrue(e.recorded)
                assertEquals("Trust folder?", e.dialog)
                assertEquals("m-1", e.machineId)
                assertEquals("s-1", e.sessionId)
            }
        }
    }
}
