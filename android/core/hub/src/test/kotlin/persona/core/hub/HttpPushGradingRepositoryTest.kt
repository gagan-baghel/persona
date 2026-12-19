package persona.core.hub

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.int
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.OkHttpClient
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import persona.core.contracts.JsonCodec as ContractJsonCodec
import persona.core.contracts.api.AttentionMode
import persona.core.contracts.api.AttentionUpdateRequest

class HttpPushGradingRepositoryTest {
    @Test fun lnModeAndInterceptsHandleSuccessOlderHubAndMalformedPayloads() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(MockResponse().setBody("""{"enabled":true}"""))
            server.enqueue(MockResponse().setBody("""{"enabled":false}"""))
            server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"not found"}"""))
            server.enqueue(MockResponse().setResponseCode(405))
            server.enqueue(
                MockResponse().setBody(
                    """{"intercepts":[
                        {"at":"2026-11-14T09:00:00+08:00","level":"P1","reason":"ln_p1_held","title":"Held 1","also":["Extra"]},
                        {"at":42,"level":"P2","reason":"ln_p2_silent"},
                        {"at":"2026-11-14T09:05:00+08:00","level":"P2","reason":"ln_p2_silent","body":"Quiet 2"}
                    ]}""",
                ),
            )
            server.enqueue(MockResponse().setBody("""{"intercepts":"not-an-array"}"""))
            server.enqueue(MockResponse().setResponseCode(404))

            val repo = HttpPushGradingRepository(
                baseUrl = server.url("/").toString(),
                token = "tok",
                client = OkHttpClient(),
                knownTodoIdsProvider = { setOf("todo_1") },
            )

            assertEquals(true, repo.pushGradingEnabled())
            assertEquals("/api/v1/push/ln-mode", server.takeRequest().path)

            assertEquals(false, repo.setPushGradingEnabled(false))
            val put = server.takeRequest()
            assertEquals("PUT", put.method)
            assertEquals("/api/v1/push/ln-mode", put.path)
            assertEquals(false, ContractJsonCodec.parseToJsonElement(put.body.readUtf8()).jsonObject.getValue("enabled").jsonPrimitive.boolean)

            assertNull(repo.pushGradingEnabled())
            assertNotNull(server.takeRequest())
            assertNull(repo.pushGradingEnabled())
            assertNotNull(server.takeRequest())

            val intercepts = repo.heldPushes()!!
            assertEquals(listOf("Held 1", "Quiet 2"), intercepts.intercepts.map { it.title ?: it.body })
            assertEquals("/api/v1/push/intercepts", server.takeRequest().path)
            assertEquals(setOf("todo_1"), repo.knownTodoIds())

            try {
                val unexpected = repo.heldPushes()
                fail("Non-array intercepts must fail with protocol error, got $unexpected")
            } catch (e: HubFailure) {
                assertEquals(HubError.Protocol, e.kind)
            }
            assertNotNull(server.takeRequest())

            assertNull(repo.heldPushes())
            assertNotNull(server.takeRequest())
        }
    }

    @Test fun attentionUrgentCallAndWorkspacePrefsRespectMultiManagerHeader() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(
                MockResponse().setBody(
                    """{"attention":{"mode":"normal"},"modes":["normal","fragment","immersive","quiet"],"can_write":true,"max_minutes":1440}""",
                ),
            )
            server.enqueue(
                MockResponse().setBody(
                    """{"attention":{"mode":"immersive","until":"2026-12-04T03:00:00Z","set_by":"user"},"modes":["normal","fragment","immersive","quiet"],"can_write":true,"max_minutes":1440}""",
                ),
            )
            server.enqueue(MockResponse().setResponseCode(404))
            server.enqueue(
                MockResponse().setBody(
                    """{"settings":{"enabled":true,"ring_computers":true,"custom_keep":"yes"},"can_write":true}""",
                ),
            )
            server.enqueue(
                MockResponse().setBody(
                    """{"settings":{"enabled":true,"ring_computers":false,"custom_keep":"yes"},"can_write":true}""",
                ),
            )
            server.enqueue(MockResponse().setBody("""{"settings":{"ring_computers":true},"can_write":false}"""))
            server.enqueue(MockResponse().setBody("""{"manager":"mgr_2","digest_window_minutes":60}"""))
            server.enqueue(MockResponse().setResponseCode(404))

            val repo = HttpPushGradingRepository(
                baseUrl = server.url("/").toString(),
                token = "tok",
                client = OkHttpClient(),
            )

            // Default manager (null) omits X-Persona-Manager.
            val initial = repo.attentionMode(manager = null)!!
            assertEquals(AttentionMode.NORMAL, initial.attention.mode)
            val req1 = server.takeRequest()
            assertEquals("/api/v1/assistant/attention", req1.path)
            assertNull(req1.getHeader(ManagerHeader))

            // Secondary manager attaches X-Persona-Manager.
            val updated = repo.setAttentionMode(AttentionUpdateRequest(mode = AttentionMode.IMMERSIVE, minutes = 120), manager = "mgr_2")
            assertEquals(AttentionMode.IMMERSIVE, updated.attention.mode)
            val req2 = server.takeRequest()
            assertEquals("PUT", req2.method)
            assertEquals("mgr_2", req2.getHeader(ManagerHeader))
            assertEquals(120, ContractJsonCodec.parseToJsonElement(req2.body.readUtf8()).jsonObject.getValue("minutes").jsonPrimitive.int)

            assertNull(repo.attentionMode(manager = "mgr_2"))
            assertNotNull(server.takeRequest())

            // Urgent call preserves sibling fields on PUT.
            val urgent = repo.urgentCallRing(manager = "mgr_2")!!
            assertTrue(urgent.ringComputers)
            assertEquals("mgr_2", server.takeRequest().getHeader(ManagerHeader))

            val urgentSaved = repo.setUrgentCallRingComputers(urgent, ringComputers = false, manager = "mgr_2")
            assertFalse(urgentSaved.ringComputers)
            val reqUrgentPut = server.takeRequest()
            val putBody = ContractJsonCodec.parseToJsonElement(reqUrgentPut.body.readUtf8()).jsonObject
            assertEquals("yes", putBody.getValue("custom_keep").jsonPrimitive.content)
            assertEquals(false, putBody.getValue("ring_computers").jsonPrimitive.boolean)

            // Read-only device hides urgent call toggle.
            assertNull(repo.urgentCallRing(manager = null))
            assertNotNull(server.takeRequest())

            // Task workspace attention prefs.
            val ws = repo.workspaceAttentionPrefs(manager = "mgr_2")!!
            assertEquals(60, ws.digestWindowMinutes)
            assertEquals("mgr_2", server.takeRequest().getHeader(ManagerHeader))

            assertNull(repo.saveWorkspaceDigestWindow(120, manager = "mgr_2"))
            assertNotNull(server.takeRequest())
        }
    }

    @Test fun retiredScopeCancelsBeforeNetworkCall() = runBlocking {
        val repo = HttpPushGradingRepository(
            baseUrl = "https://example.test",
            token = "tok",
            client = OkHttpClient(),
            isCurrent = { false },
        )
        try {
            val unexpected = repo.pushGradingEnabled()
            fail("Retired scope must throw CancellationException, got $unexpected")
        } catch (_: CancellationException) {
            // expected
        }
    }
}
