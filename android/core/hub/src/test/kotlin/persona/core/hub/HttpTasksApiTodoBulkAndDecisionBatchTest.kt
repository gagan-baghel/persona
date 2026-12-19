package persona.core.hub

import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.mockwebserver.MockResponse
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.JsonCodec
import persona.core.contracts.TodoDecisionBatchItem
import persona.core.contracts.generated.TodoDecisionCauseKind
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer

class HttpTasksApiTodoBulkAndDecisionBatchTest {
    private fun apiFor(server: MockWebServer): HttpTasksApi {
        val http = OkHttpClient.Builder().retryOnConnectionFailure(false).build()
        return HttpTasksApi({ path, method, body, options ->
            val rb = body?.toString()?.toRequestBody("application/json".toMediaType())
            val req = Request.Builder().url(server.url(path)).method(method, rb).apply {
                options.headers.forEach { (k, v) -> header(k, v) }
            }.build()
            http.newCall(req).execute()
        }, MutableStateFlow(emptySet()))
    }

    @Test
    fun clearTodoDueSendsDueAtNullAndDecodesUpdatedTodo() = runBlocking {
        MockWebServer().use { server ->
            val api = apiFor(server)
            server.enqueue(
                MockResponse().setBody("""{"todo":{"id":"t1","title":"Ship build","due_at":null,"due_date":null}}"""),
            )
            val updated = api.clearTodoDue("t1")
            assertEquals("t1", updated.id)
            assertNull(updated.dueAt)
            assertNull(updated.dueDate)

            val recorded = server.takeRequest()
            assertEquals("PATCH", recorded.method)
            assertEquals("/api/v1/todos/t1", recorded.path)
            val body = JsonCodec.parseToJsonElement(recorded.body.readUtf8()).jsonObject
            assertEquals(JsonNull, body["due_at"])
        }
    }

    @Test
    fun setTodoPrioritySendsPriorityPatch() = runBlocking {
        MockWebServer().use { server ->
            val api = apiFor(server)
            server.enqueue(
                MockResponse().setBody("""{"todo":{"id":"t2","title":"Triage CI","priority":"high"}}"""),
            )
            val updated = api.setTodoPriority("t2", "high")
            assertEquals("high", updated.priority)

            val recorded = server.takeRequest()
            assertEquals("PATCH", recorded.method)
            assertEquals("/api/v1/todos/t2", recorded.path)
            val body = JsonCodec.parseToJsonElement(recorded.body.readUtf8()).jsonObject
            assertEquals("high", body["priority"]?.jsonPrimitive?.content)
        }
    }

    @Test
    fun submitTodoDecisionsBatchPostsRoundBoundPayloadAndDecodesPartialResults() = runBlocking {
        MockWebServer().use { server ->
            val api = apiFor(server)
            server.enqueue(
                MockResponse().setBody(
                    """
                    {
                      "results": [
                        {"todo_id": "t1", "ok": true},
                        {"todo_id": "t2", "ok": false, "status": 409, "error": "decision round is stale"}
                      ],
                      "succeeded": 1,
                      "failed": 1
                    }
                    """.trimIndent(),
                ),
            )
            val response = api.submitTodoDecisionsBatch(
                listOf(
                    TodoDecisionBatchItem(
                        todoId = "t1",
                        option = "Merge now",
                        expectedAskId = "todo:decision@2026-12-03T08:00:00Z",
                        expectedAskedAt = "2026-12-03T08:00:00Z",
                    ),
                    TodoDecisionBatchItem(
                        todoId = "t2",
                        reply = "Wait for CI",
                        expectedAskId = "todo:decision@2026-12-03T08:05:00Z",
                        expectedAskedAt = "2026-12-03T08:05:00Z",
                    ),
                ),
            )
            assertEquals(1, response.succeeded)
            assertEquals(1, response.failed)
            assertEquals(2, response.results.size)
            assertTrue(response.results[0].ok)
            assertFalse(response.results[1].ok)
            assertEquals(409, response.results[1].status)
            assertEquals("decision round is stale", response.results[1].error)

            val recorded = server.takeRequest()
            assertEquals("POST", recorded.method)
            assertEquals("/api/v1/todos/decisions/batch", recorded.path)
            val payload = JsonCodec.parseToJsonElement(recorded.body.readUtf8()).jsonObject
            val items = payload["items"]!!.jsonArray
            assertEquals(2, items.size)
            val first = items[0] as JsonObject
            assertEquals("t1", first["todo_id"]?.jsonPrimitive?.content)
            assertEquals("Merge now", first["option"]?.jsonPrimitive?.content)
            assertNull(first["reply"])
            assertEquals("todo:decision@2026-12-03T08:00:00Z", first["expected_ask_id"]?.jsonPrimitive?.content)
            assertEquals("2026-12-03T08:00:00Z", first["expected_asked_at"]?.jsonPrimitive?.content)
            val second = items[1] as JsonObject
            assertEquals("Wait for CI", second["reply"]?.jsonPrimitive?.content)
            assertNull(second["option"])
        }
    }

    @Test
    fun todoDecisionGroupsDecodesClustersAndFallsBackToNullOn404Or409() = runBlocking {
        MockWebServer().use { server ->
            val api = apiFor(server)
            server.enqueue(
                MockResponse().setBody(
                    """
                    {
                      "groups": [
                        {
                          "key": "pr:https://github.com/org/repo/pull/42",
                          "cause_kind": "shared_pr",
                          "label": "PR #42",
                          "url": "https://github.com/org/repo/pull/42",
                          "todo_ids": ["t1", "t2"],
                          "count": 2
                        }
                      ],
                      "total_pending": 2
                    }
                    """.trimIndent(),
                ),
            )
            val groups = api.todoDecisionGroups()
            assertEquals(2, groups?.totalPending)
            assertEquals(1, groups?.groups?.size)
            assertEquals(TodoDecisionCauseKind.SharedPr, groups?.groups?.first()?.causeKind)
            assertEquals(listOf("t1", "t2"), groups?.groups?.first()?.todoIds?.map { it.raw })

            server.enqueue(MockResponse().setResponseCode(409).setBody("""{"code":"todos_v2_disabled","error":"disabled"}"""))
            assertNull(api.todoDecisionGroups())

            server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"not found"}"""))
            assertNull(api.todoDecisionGroups())
        }
    }
}
