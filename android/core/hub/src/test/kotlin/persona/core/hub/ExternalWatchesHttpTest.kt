package persona.core.hub

import kotlinx.coroutines.runBlocking
import okhttp3.OkHttpClient
import okhttp3.mockwebserver.MockResponse
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import persona.core.contracts.ExternalWatchCounts
import persona.core.contracts.ExternalWatchStatus
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.ExternalWatchAlreadyCompletedException
import persona.core.contracts.api.ExternalWatchNotFoundException
import persona.core.contracts.api.ExternalWatchesForbiddenException
import persona.core.contracts.api.ExternalWatchesUnsupportedException
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer

class ExternalWatchesHttpTest {
    @After fun resetChoice() = AssistantManagerChoice.reset()

    @Test fun listPauseResumeDeleteUseExpectedRoutesMethodsAndEncodedIds() = runBlocking {
        MockWebServer().use { server ->
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient()) { true }
                .forManager(null)

            server.enqueue(
                MockResponse().setBody(
                    """
                    {
                      "watches": [
                        {
                          "id": "w_mail",
                          "title": "Mail from Alice",
                          "source": "mail",
                          "match_summary": "Mail · From Alice",
                          "on_match": "notify",
                          "on_match_label": "Notify me directly",
                          "lifecycle_label": "Always on until turned off",
                          "status": "active",
                          "status_label": "Watching",
                          "trigger_count": 2
                        }
                      ],
                      "counts": {"active": 1, "paused": 0, "completed": 0, "total": 1}
                    }
                    """.trimIndent(),
                ),
            )
            val listed = api.watches()
            val listReq = server.takeRequest()
            assertEquals("GET", listReq.method)
            assertEquals("/api/v1/assistant/watches", listReq.requestUrl?.encodedPath)
            assertEquals("Bearer test-token", listReq.getHeader("Authorization"))
            assertNull(listReq.getHeader(ManagerHeader))
            assertEquals(1, listed.watches.size)
            assertEquals(ExternalWatchCounts(active = 1, paused = 0, completed = 0, total = 1), listed.counts)

            server.enqueue(
                MockResponse().setBody("""{"watch":{"id":"a/b c?#","status":"paused","status_label":"Paused"}}"""),
            )
            val paused = api.pauseWatch("a/b c?#")
            val pauseReq = server.takeRequest()
            assertEquals("POST", pauseReq.method)
            assertEquals("/api/v1/assistant/watches/a%2Fb%20c%3F%23/pause", pauseReq.requestUrl?.encodedPath)
            assertEquals(ExternalWatchStatus.Paused, paused.status)

            server.enqueue(
                MockResponse().setBody("""{"watch":{"id":"a/b c?#","status":"active","status_label":"Watching"}}"""),
            )
            val resumed = api.resumeWatch("a/b c?#")
            val resumeReq = server.takeRequest()
            assertEquals("POST", resumeReq.method)
            assertEquals("/api/v1/assistant/watches/a%2Fb%20c%3F%23/resume", resumeReq.requestUrl?.encodedPath)
            assertEquals(ExternalWatchStatus.Active, resumed.status)

            server.enqueue(MockResponse().setResponseCode(204))
            api.deleteWatch("a/b c?#")
            val deleteReq = server.takeRequest()
            assertEquals("DELETE", deleteReq.method)
            assertEquals("/api/v1/assistant/watches/a%2Fb%20c%3F%23", deleteReq.requestUrl?.encodedPath)
        }
    }

    @Test fun pinnedManagerHeaderStaysOnOriginalAssistantAfterGlobalSwitch() = runBlocking {
        MockWebServer().use { server ->
            val workApi = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient()) { true }
                .forManager("work")

            server.enqueue(MockResponse().setBody("""{"watches":[],"counts":{"active":0,"paused":0,"completed":0,"total":0}}"""))
            workApi.watches()
            val listReq = server.takeRequest()
            assertEquals("work", listReq.getHeader(ManagerHeader))

            // Switching the active assistant elsewhere must not redirect pinned mutations.
            AssistantManagerChoice.choose("hub-1", "personal", "assistant")

            server.enqueue(MockResponse().setBody("""{"watch":{"id":"w_1","status":"paused"}}"""))
            workApi.pauseWatch("w_1")
            assertEquals("work", server.takeRequest().getHeader(ManagerHeader))

            server.enqueue(MockResponse().setBody("""{"watch":{"id":"w_1","status":"active"}}"""))
            workApi.resumeWatch("w_1")
            assertEquals("work", server.takeRequest().getHeader(ManagerHeader))

            server.enqueue(MockResponse().setResponseCode(204))
            workApi.deleteWatch("w_1")
            assertEquals("work", server.takeRequest().getHeader(ManagerHeader))
        }
    }

    @Test fun mapsUnsupportedForbiddenConflictAndNotFoundErrors() = runBlocking {
        MockWebServer().use { server ->
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient()) { true }

            for (status in listOf(404, 405, 501)) {
                server.enqueue(MockResponse().setResponseCode(status).setBody("""{"error":"not found"}"""))
                try {
                    api.watches()
                    fail("expected ExternalWatchesUnsupportedException for HTTP $status")
                } catch (_: ExternalWatchesUnsupportedException) {
                    // expected
                }
            }

            server.enqueue(MockResponse().setResponseCode(403).setBody("""{"error":"full access required","code":"forbidden"}"""))
            try {
                api.watches()
                fail("expected ExternalWatchesForbiddenException")
            } catch (_: ExternalWatchesForbiddenException) {
                // expected
            }

            server.enqueue(
                MockResponse().setResponseCode(409)
                    .setBody("""{"error":"This one-time watch has already triggered.","code":"watch_already_completed"}"""),
            )
            try {
                api.pauseWatch("w_once")
                fail("expected ExternalWatchAlreadyCompletedException")
            } catch (_: ExternalWatchAlreadyCompletedException) {
                // expected
            }

            server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"not found","code":"watch_not_found"}"""))
            try {
                api.deleteWatch("w_missing")
                fail("expected ExternalWatchNotFoundException")
            } catch (_: ExternalWatchNotFoundException) {
                // expected
            }

            server.enqueue(
                MockResponse().setResponseCode(503)
                    .setBody("""{"error":"watches unavailable","code":"external_watches_unavailable"}"""),
            )
            try {
                api.watches()
                fail("expected HubFailure for 503")
            } catch (failure: HubFailure) {
                assertEquals(503, failure.status)
                assertTrue(failure.code == "external_watches_unavailable")
            }
        }
    }
}
