package persona.core.hub

import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.mockwebserver.MockResponse
import okio.Buffer
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import persona.core.contracts.JsonCodec
import persona.core.contracts.TodoImageUpload
import persona.core.contracts.TodoImagesNotSavedException
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer

class HttpTasksApiTodoDetailExtrasTest {
    private fun apiFor(server: MockWebServer): HttpTasksApi {
        val http = OkHttpClient.Builder().retryOnConnectionFailure(false).build()
        return HttpTasksApi({ path, method, body, options ->
            val rb = body?.toString()?.toRequestBody("application/json".toMediaType())
            val req = Request.Builder().url(server.url(path)).method(method, rb).apply {
                options.headers.forEach { (k, v) -> header(k, v) }
            }.build()
            http.newCall(req).execute()
        }, MutableStateFlow(setOf("todo_images")))
    }

    @Test
    fun createTodoWithImagesSendsOpIdAndVerifiesPersistedMetadata() = runBlocking {
        MockWebServer().use { server ->
            val api = apiFor(server)
            server.enqueue(
                MockResponse().setBody(
                    """
                    {
                      "todo": {
                        "id": "t-img-1",
                        "title": "Check UI",
                        "images": [
                          {"id":"img-1","mime":"image/png","width":2,"height":2,"url":"/api/v1/todos/t-img-1/images/img-1","name":"shot.png","size":8}
                        ]
                      }
                    }
                    """.trimIndent(),
                ),
            )
            val created = api.createTodoWithImages(
                title = "Check UI",
                notes = "See shot",
                images = listOf(TodoImageUpload(id = "img-1", mime = "image/png", data = "iVBORw==", name = "shot.png")),
                operationId = "op-123",
            )
            assertEquals("t-img-1", created.id)
            assertEquals(1, created.images.size)

            val req = server.takeRequest()
            assertEquals("POST", req.method)
            assertEquals("/api/v1/todos", req.path)
            assertEquals("op-123", req.getHeader("X-Persona-Op-Id"))
            val body = JsonCodec.parseToJsonElement(req.body.readUtf8()).jsonObject
            assertEquals(1, body["images"]?.jsonArray?.size)
            assertEquals("img-1", body["images"]?.jsonArray?.get(0)?.jsonObject?.get("id")?.jsonPrimitive?.content)
        }
    }

    @Test
    fun createTodoWithImagesRollsBackWhenOlderHubDropsImages() = runBlocking {
        MockWebServer().use { server ->
            val api = apiFor(server)
            // Older hub accepts POST /todos but ignores images field.
            server.enqueue(MockResponse().setBody("""{"todo":{"id":"t-drop","title":"Dropped"}}"""))
            server.enqueue(MockResponse().setBody("""{"ok":true}"""))
            try {
                api.createTodoWithImages(
                    title = "Dropped",
                    images = listOf(TodoImageUpload(id = "img-1", mime = "image/png", data = "iVBORw==", name = "shot.png")),
                    operationId = "op-drop",
                )
                fail("Expected TodoImagesNotSavedException")
            } catch (e: TodoImagesNotSavedException) {
                assertFalse(e.cleanupFailed)
            }
            val postReq = server.takeRequest()
            assertEquals("POST", postReq.method)
            val delReq = server.takeRequest()
            assertEquals("DELETE", delReq.method)
            assertEquals("/api/v1/tasks/t-drop", delReq.path)
        }
    }

    @Test
    fun createTodoWithImagesRollbackTwinFallsBackToTodosWithExplicitOwner() = runBlocking {
        MockWebServer().use { server ->
            val api = apiFor(server)
            // POST accepts the images payload but the persisted record omits them.
            server.enqueue(
                MockResponse().setBody(
                    """{"todo":{"id":"t-drop-owner","manager":"mgr-rollback","title":"Dropped"}}""",
                ),
            )
            // N-1 hub has no /tasks delete twin: provable router 404 -> one /todos retry.
            server.enqueue(MockResponse().setResponseCode(404).setBody("Not Found"))
            server.enqueue(MockResponse().setBody("""{"ok":true}"""))
            try {
                api.createTodoWithImages(
                    title = "Dropped",
                    images = listOf(TodoImageUpload(id = "img-1", mime = "image/png", data = "iVBORw==", name = "shot.png")),
                )
                fail("Expected TodoImagesNotSavedException")
            } catch (e: TodoImagesNotSavedException) {
                assertFalse(e.cleanupFailed)
            }
            server.takeRequest() // POST /todos
            val primary = server.takeRequest()
            assertEquals("DELETE", primary.method)
            assertEquals("/api/v1/tasks/t-drop-owner", primary.path)
            assertEquals("mgr-rollback", primary.getHeader(ManagerHeader))
            val legacy = server.takeRequest()
            assertEquals("DELETE", legacy.method)
            assertEquals("/api/v1/todos/t-drop-owner", legacy.path)
            assertEquals("mgr-rollback", legacy.getHeader(ManagerHeader))
            assertEquals(3, server.requestCount)
        }
    }

    @Test
    fun createTodoWithImagesReportsCleanupFailureWhenDeleteFails() = runBlocking {
        MockWebServer().use { server ->
            val api = apiFor(server)
            server.enqueue(MockResponse().setBody("""{"todo":{"id":"t-drop-2","title":"Dropped"}}"""))
            server.enqueue(MockResponse().setResponseCode(500).setBody("""{"error":"boom"}"""))
            try {
                api.createTodoWithImages(
                    title = "Dropped",
                    images = listOf(TodoImageUpload(id = "img-1", mime = "image/png", data = "iVBORw==")),
                    operationId = "op-drop-2",
                )
                fail("Expected TodoImagesNotSavedException")
            } catch (e: TodoImagesNotSavedException) {
                assertTrue(e.cleanupFailed)
            }
        }
    }

    @Test
    fun todoImageBytesReadsBinaryPayloadWithManagerHeader() = runBlocking {
        MockWebServer().use { server ->
            val api = apiFor(server)
            val png = byteArrayOf(0x89.toByte(), 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A)
            server.enqueue(
                MockResponse()
                    .addHeader("Content-Type", "image/png")
                    .setBody(Buffer().write(png)),
            )
            val bytes = api.todoImageBytes("t1", "img-1", manager = "mgr-team")
            assertArrayEquals(png, bytes)
            val req = server.takeRequest()
            assertEquals("GET", req.method)
            assertEquals("/api/v1/tasks/t1/images/img-1", req.path)
            assertEquals("mgr-team", req.getHeader(ManagerHeader))
        }
    }

    @Test
    fun todoImageBytesFallsBackToTodosOnceOnRouterMissAndKeepsManagerHeader() = runBlocking {
        MockWebServer().use { server ->
            val api = apiFor(server)
            val png = byteArrayOf(0x89.toByte(), 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A)
            // N-1 hub has no /tasks image route: a codeless plain router 404 before any handler.
            server.enqueue(MockResponse().setResponseCode(404).setBody("Not Found"))
            server.enqueue(
                MockResponse()
                    .addHeader("Content-Type", "image/png")
                    .setBody(Buffer().write(png)),
            )
            val bytes = api.todoImageBytes("t1", "img-1", manager = "mgr-team")
            assertArrayEquals(png, bytes)

            val primary = server.takeRequest()
            assertEquals("/api/v1/tasks/t1/images/img-1", primary.path)
            assertEquals("mgr-team", primary.getHeader(ManagerHeader))
            val legacy = server.takeRequest()
            assertEquals("/api/v1/todos/t1/images/img-1", legacy.path)
            assertEquals("mgr-team", legacy.getHeader(ManagerHeader))
            assertEquals(2, server.requestCount)
        }
    }

    @Test
    fun todoImageBytesHandlerMissingImageIsNeverReplayed() = runBlocking {
        MockWebServer().use { server ->
            val api = apiFor(server)
            server.enqueue(
                MockResponse().setResponseCode(404)
                    .setBody("""{"code":"todo_image_not_found","error":"image not found"}"""),
            )
            try {
                api.todoImageBytes("t1", "missing")
                fail("Expected HubFailure for a handler-level missing image")
            } catch (e: HubFailure) {
                assertEquals(404, e.status)
                assertEquals("todo_image_not_found", e.code)
            }
            val req = server.takeRequest()
            assertEquals("/api/v1/tasks/t1/images/missing", req.path)
            assertEquals(1, server.requestCount)
        }
    }

    @Test
    fun todoCausalTraceDecodesEventsAndDegradesGracefullyOn404Or409() = runBlocking {
        MockWebServer().use { server ->
            val api = apiFor(server)
            server.enqueue(
                MockResponse().setBody(
                    """
                    {
                      "todo_id": "t1",
                      "title": "Ship",
                      "count": 1,
                      "events": [
                        {"id":"lifecycle:created","at":"2026-12-03T10:00:00Z","category":"lifecycle","kind":"created","summary":"To-do created"}
                      ]
                    }
                    """.trimIndent(),
                ),
            )
            val trace = api.todoCausalTrace("t1", manager = "mgr-work")!!
            assertEquals("t1", trace.todoId)
            assertEquals(1, trace.events.size)
            val okReq = server.takeRequest()
            assertEquals("/api/v1/todos/t1/trace", okReq.path)
            assertEquals("mgr-work", okReq.getHeader(ManagerHeader))

            // Older hub without /trace returns plain 404 -> null
            server.enqueue(MockResponse().setResponseCode(404).setBody("404 page not found"))
            assertNull(api.todoCausalTrace("t1"))

            // Hub with todos_v2 disabled returns 409 -> null
            server.enqueue(MockResponse().setResponseCode(409).setBody("""{"error":"todo causal trace requires todos_v2 to be enabled"}"""))
            assertNull(api.todoCausalTrace("t1"))

            // Missing todo on a supporting hub returns coded todo_not_found -> throws HubFailure
            server.enqueue(MockResponse().setResponseCode(404).setBody("""{"code":"todo_not_found","error":"not found"}"""))
            try {
                api.todoCausalTrace("missing")
                fail("Expected HubFailure for coded todo_not_found")
            } catch (e: HubFailure) {
                assertEquals(404, e.status)
                assertEquals("todo_not_found", e.code)
            }
        }
    }
}
