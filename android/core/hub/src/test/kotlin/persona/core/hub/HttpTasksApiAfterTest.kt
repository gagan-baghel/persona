package persona.core.hub

import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.runBlocking
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.mockwebserver.MockResponse
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer

class HttpTasksApiAfterTest {
    private fun api(server: MockWebServer): HttpTasksApi {
        val http = OkHttpClient.Builder().retryOnConnectionFailure(false).build()
        return HttpTasksApi({ path, method, body, options ->
            val rb = body?.toString()?.toRequestBody("application/json".toMediaType())
            val builder = Request.Builder().url(server.url(path)).method(method, rb)
            options.headers.forEach { (name, value) -> builder.header(name, value) }
            http.newCall(builder.build()).execute()
        }, MutableStateFlow(emptySet()))
    }

    @Test
    fun setTodoAfterSendsPatchWithAfterArrayAndDecodesUpdatedTodo() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(
                MockResponse().setBody(
                    """{"todo":{"id":"todo_b","title":"Deploy app","item_type":"task","after":["todo_a"],"prerequisite_blockers":["todo_a"]}}""",
                ),
            )
            val updated = api(server).setTodoAfter("todo_b", listOf("todo_a"))
            val req = server.takeRequest()
            assertEquals("PATCH", req.method)
            assertEquals("/api/v1/todos/todo_b", req.path)
            assertEquals("""{"after":["todo_a"]}""", req.body.readUtf8())
            assertEquals(listOf("todo_a"), updated.after)
            assertEquals(listOf("todo_a"), updated.prerequisiteBlockers)
            assertEquals("task", updated.itemType)
        }
    }

    @Test
    fun setTodoAfterClearsDependenciesWithEmptyArray() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(MockResponse().setBody("""{"todo":{"id":"todo_b","title":"Deploy app","after":[]}}"""))
            val updated = api(server).setTodoAfter("todo_b", emptyList())
            val req = server.takeRequest()
            assertEquals("PATCH", req.method)
            assertEquals("/api/v1/todos/todo_b", req.path)
            assertEquals("""{"after":[]}""", req.body.readUtf8())
            assertTrue(updated.after.isEmpty())
        }
    }

    @Test
    fun setTodoAfterPropagatesHubCycleRejection() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(
                MockResponse()
                    .setResponseCode(400)
                    .setBody("""{"error":"after: \"todo_a\" already waits for this to-do, so waiting for it would never end"}"""),
            )
            try {
                api(server).setTodoAfter("todo_b", listOf("todo_a"))
                fail("Expected HubFailure for dependency cycle")
            } catch (failure: HubFailure) {
                assertEquals(400, failure.status)
                assertTrue(failure.message.orEmpty().contains("already waits for this to-do"))
            }
        }
    }
}
