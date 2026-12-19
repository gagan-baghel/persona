package persona.core.hub

import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.jsonObject
import okhttp3.OkHttpClient
import okhttp3.mockwebserver.MockResponse
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.ScheduledTask
import persona.core.contracts.api.ScheduledTaskPatch
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer

class ScheduledTaskTagsHttpTest {
    @Test fun tasksDecodesTagsAndSendsOptionalTagQueryParameter() = runBlocking {
        MockWebServer().use { server ->
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient())
            server.enqueue(
                MockResponse().setBody(
                    """
                    {
                      "tasks": [
                        {"id":"t1","title":"Morning","prompt":"Check","repeat":"daily","time":"09:00","enabled":true,"tags":["work","巡检"]},
                        {"id":"t2","title":"Legacy","prompt":"Check","repeat":"daily","time":"09:00","enabled":true},
                        {"id":"t3","title":"NullTags","prompt":"Check","repeat":"daily","time":"09:00","enabled":true,"tags":null}
                      ]
                    }
                    """.trimIndent(),
                ),
            )
            val all = api.tasks()
            val allReq = server.takeRequest()
            assertEquals("GET", allReq.method)
            assertEquals("/api/v1/assistant/tasks", allReq.requestUrl?.encodedPath)
            assertEquals(null, allReq.requestUrl?.queryParameter("tag"))
            assertEquals(listOf("work", "巡检"), all[0].tags)
            assertEquals(emptyList<String>(), all[1].tags)
            assertEquals(emptyList<String>(), all[2].tags)

            server.enqueue(
                MockResponse().setBody(
                    """{"tasks":[{"id":"t1","title":"Morning","prompt":"Check","repeat":"daily","time":"09:00","enabled":true,"tags":["work"]}]}""",
                ),
            )
            val filtered = api.tasks("  work  ")
            val filterReq = server.takeRequest()
            assertEquals("GET", filterReq.method)
            assertEquals("/api/v1/assistant/tasks", filterReq.requestUrl?.encodedPath)
            assertEquals("work", filterReq.requestUrl?.queryParameter("tag"))
            assertEquals(listOf("t1"), filtered.map { it.id })
        }
    }

    @Test fun createUpdateAndPatchPreserveUntouchedTagsAndEmitExplicitEmptyClear() = runBlocking {
        MockWebServer().use { server ->
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient())

            // POST create with tags
            server.enqueue(
                MockResponse().setBody(
                    """{"task":{"id":"t1","title":"Morning","prompt":"Summarize","repeat":"daily","time":"09:00","enabled":true,"tags":["work","daily"]}}""",
                ),
            )
            val created = api.saveTask(
                ScheduledTask(
                    title = "Morning",
                    prompt = "Summarize",
                    repeats = ScheduledTask.DAILY,
                    time = "09:00",
                    enabled = true,
                    tags = listOf("work", "daily"),
                    tagsPatch = listOf("work", "daily"),
                ),
            )
            val postReq = server.takeRequest()
            assertEquals("POST", postReq.method)
            assertEquals("/api/v1/assistant/tasks", postReq.requestUrl?.encodedPath)
            val postBody = JsonCodec.parseToJsonElement(postReq.body.readUtf8()).jsonObject
            assertEquals(JsonArray(listOf(JsonPrimitive("work"), JsonPrimitive("daily"))), postBody["tags"])
            assertEquals(listOf("work", "daily"), created.tags)

            // PUT update without changing tags: must omit "tags" so hub preserves existing tags
            server.enqueue(
                MockResponse().setBody(
                    """{"task":{"id":"t1","title":"Renamed","prompt":"Summarize","repeat":"daily","time":"09:00","enabled":true,"tags":["work","daily"]}}""",
                ),
            )
            val renamed = api.saveTask(created.copy(title = "Renamed", tagsPatch = null))
            val putPreserve = server.takeRequest()
            assertEquals("PUT", putPreserve.method)
            assertEquals("/api/v1/assistant/tasks/t1", putPreserve.requestUrl?.encodedPath)
            val putPreserveBody = JsonCodec.parseToJsonElement(putPreserve.body.readUtf8()).jsonObject
            assertFalse(putPreserveBody.containsKey("tags"))
            assertEquals(listOf("work", "daily"), renamed.tags)

            // PUT update clearing all tags: must explicitly emit "tags":[]
            server.enqueue(
                MockResponse().setBody(
                    """{"task":{"id":"t1","title":"Renamed","prompt":"Summarize","repeat":"daily","time":"09:00","enabled":true,"tags":[]}}""",
                ),
            )
            val putCleared = api.saveTask(renamed.copy(tags = emptyList(), tagsPatch = emptyList()))
            val putClearReq = server.takeRequest()
            assertEquals("PUT", putClearReq.method)
            val putClearRaw = putClearReq.body.readUtf8()
            assertTrue("Expected explicit empty tags array in $putClearRaw", putClearRaw.contains(""""tags":[]"""))
            assertEquals(emptyList<String>(), putCleared.tags)

            // PATCH without tags: omits "tags"
            server.enqueue(
                MockResponse().setBody(
                    """{"task":{"id":"t1","title":"Patched","prompt":"Summarize","repeat":"daily","time":"09:00","enabled":true,"tags":["work"]}}""",
                ),
            )
            api.patchTask("t1", ScheduledTaskPatch(title = "Patched"))
            val patchKeepReq = server.takeRequest()
            assertEquals("PATCH", patchKeepReq.method)
            assertEquals("/api/v1/assistant/tasks/t1", patchKeepReq.requestUrl?.encodedPath)
            assertEquals("""{"title":"Patched"}""", patchKeepReq.body.readUtf8())

            // PATCH explicitly clearing tags: sends exact {"tags":[]}
            server.enqueue(
                MockResponse().setBody(
                    """{"task":{"id":"t1","title":"Patched","prompt":"Summarize","repeat":"daily","time":"09:00","enabled":true,"tags":[]}}""",
                ),
            )
            val patchedClear = api.patchTask("t1", ScheduledTaskPatch(tags = emptyList()))
            val patchClearReq = server.takeRequest()
            assertEquals("PATCH", patchClearReq.method)
            assertEquals("""{"tags":[]}""", patchClearReq.body.readUtf8())
            assertEquals(emptyList<String>(), patchedClear.tags)
        }
    }

    @Test fun tagValidationErrorsMapToNonRetryableHubFailures() = runBlocking {
        MockWebServer().use { server ->
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient())
            server.enqueue(
                MockResponse()
                    .setResponseCode(400)
                    .setBody("""{"error":"A task can have at most 16 tags.","code":"invalid_tags"}"""),
            )
            val tooMany = runCatching {
                api.patchTask("t1", ScheduledTaskPatch(tags = (1..17).map { "t$it" }))
            }.exceptionOrNull() as HubFailure
            assertEquals(400, tooMany.status)
            assertEquals("invalid_tags", tooMany.code)
            assertEquals("A task can have at most 16 tags.", tooMany.message)
            assertFalse(tooMany.retryable)

            server.enqueue(
                MockResponse()
                    .setResponseCode(404)
                    .setBody("""{"error":"no such task"}"""),
            )
            val missing = runCatching {
                api.patchTask("missing", ScheduledTaskPatch(tags = emptyList()))
            }.exceptionOrNull() as HubFailure
            assertEquals(404, missing.status)
            assertEquals("no such task", missing.message)
            assertFalse(missing.retryable)
        }
    }
}
