package persona.core.hub

import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.runBlocking
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.mockwebserver.MockResponse
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.TODO_VIEW_FEATURE
import persona.core.contracts.generated.TodoListSection
import persona.core.contracts.generated.TodoPhase
import persona.core.contracts.generated.TodoReason
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer

class HttpTasksApiTodoViewTest {
    private fun apiFor(server: MockWebServer, features: Set<String>): HttpTasksApi {
        val http = OkHttpClient.Builder().retryOnConnectionFailure(false).build()
        return HttpTasksApi({ path, method, body, options ->
            val rb = body?.toString()?.toRequestBody("application/json".toMediaType())
            val req = Request.Builder().url(server.url(path)).method(method, rb).apply {
                options.headers.forEach { (k, v) -> header(k, v) }
            }.build()
            http.newCall(req).execute()
        }, MutableStateFlow(features))
    }

    @Test
    fun todoWriteSeqCrossesFullReadAndRevision304() = runBlocking {
        MockWebServer().use { server ->
            val api = apiFor(server, setOf("todo_revision"))
            server.enqueue(
                MockResponse().setResponseCode(200)
                    .setHeader("ETag", "\"t1\"")
                    .setHeader("X-Persona-Todos-Revision", "r1")
                    .setHeader("X-Persona-Todo-Write-Seq", "41")
                    .setBody("""{"todos":[]}"""),
            )
            assertEquals(41L, api.todoList().todoWriteSeq)
            server.enqueue(
                MockResponse().setResponseCode(304)
                    .setHeader("X-Persona-Todo-Write-Seq", "42"),
            )
            assertEquals(42L, api.todoList().todoWriteSeq)
        }
    }

    @Test
    fun streamingTodosDecodesTodoViewAndUnknownEnumsAndLegacyNulls() = runBlocking {
        MockWebServer().use { server ->
            val api = apiFor(server, setOf(TODO_VIEW_FEATURE))
            server.enqueue(
                MockResponse().setBody(
                    """
                    {
                      "todos": [
                        {
                          "id": "known_row",
                          "title": "Check PR",
                          "restored_at": "2026-11-10T08:00:00Z",
                          "view": {
                            "phase": "waiting",
                            "section": "waiting",
                            "reason": "pr_open",
                            "line": { "key": "pr_open" },
                            "rank": 0
                          }
                        },
                        {
                          "id": "future_row",
                          "title": "Future enum",
                          "view": {
                            "phase": "future_phase",
                            "section": "future_section",
                            "reason": "future_reason",
                            "rank": 1
                          }
                        },
                        {
                          "id": "legacy_row",
                          "title": "From older manager"
                        }
                      ],
                      "counts": {
                        "open": 3,
                        "needs_you": 0,
                        "in_progress": 1,
                        "sections": {
                          "needs_you": 0,
                          "can_wait": 0,
                          "working": 0,
                          "waiting": 1,
                          "todo": 2,
                          "just_finished": 0,
                          "someday": 0,
                          "done": 0
                        }
                      },
                      "has_more": false
                    }
                    """.trimIndent()
                )
            )
            val todos = api.todos()
            assertEquals(3, todos.size)

            val known = todos[0]
            assertEquals("2026-11-10T08:00:00Z", known.restoredAt)
            assertEquals(TodoPhase.Waiting, known.view?.phase)
            assertEquals(TodoListSection.Waiting, known.view?.section)
            assertEquals(TodoReason.PrOpen, known.view?.reason)

            val future = todos[1]
            assertTrue(future.view?.phase is TodoPhase.Unknown)
            assertTrue(future.view?.section is TodoListSection.Unknown)
            assertTrue(future.view?.reason is TodoReason.Unknown)

            val legacy = todos[2]
            assertNull(legacy.view)
        }
    }
}
