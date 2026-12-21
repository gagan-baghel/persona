package persona.core.hub

import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withContext
import okhttp3.Request
import okhttp3.mockwebserver.MockResponse
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import persona.core.contracts.GroupKeys
import persona.core.contracts.api.RequestManager
import persona.core.contracts.api.SkillCatalogEntry
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer

class HttpSkillCatalogApiTest {
    private fun apiFor(server: MockWebServer): HttpSkillCatalogApi {
        val hubHttp = HubHttpClient(
            fingerprint = null,
            version = "test",
            localAddressPolicy = LocalAddressPolicy { true },
            hubId = "hub-test",
        )
        return HttpSkillCatalogApi(
            execute = { path, headers, readTimeoutSeconds ->
                val url = server.url(path).withRequestManager()
                val req = Request.Builder()
                    .url(url)
                    .get()
                    .apply { headers.forEach { (k, v) -> header(k, v) } }
                    .build()
                val client = if (readTimeoutSeconds != null) {
                    hubHttp.client.newBuilder()
                        .readTimeout(readTimeoutSeconds, java.util.concurrent.TimeUnit.SECONDS)
                        .build()
                } else {
                    hubHttp.client
                }
                client.newCall(req).execute()
            },
        )
    }

    @Test fun sessionSkillsStripsGroupPrefixEncodesSegmentsAndDecodesPartialCatalog() = runBlocking {
        MockWebServer().use { server ->
            val api = apiFor(server)
            server.enqueue(
                MockResponse().setBody(
                    """{"catalog_version":1,"complete":false,"skills":[{"id":"s1","name":"review","description":"Check PRs","source":"project · ."}]}""",
                ),
            )

            val groupedMachine = GroupKeys.machine("work/box 1", "g12345678")
            val catalog = api.sessionSkills(groupedMachine, "sess/a b")

            assertNotNull(catalog)
            assertEquals(1, catalog!!.catalogVersion)
            assertFalse(catalog.complete)
            assertEquals(
                listOf(SkillCatalogEntry("s1", "review", "Check PRs", "project · .")),
                catalog.skills,
            )

            val recorded = server.takeRequest()
            assertEquals("GET", recorded.method)
            assertEquals("/api/v1/sessions/work%2Fbox%201/sess%2Fa%20b/skills", recorded.requestUrl?.encodedPath)
        }
    }

    @Test fun assistantSkillsSendsQueryParamsAndExplicitManagerHeader() = runBlocking {
        MockWebServer().use { server ->
            val api = apiFor(server)
            server.enqueue(
                MockResponse().setBody(
                    """{"catalog_version":1,"complete":true,"skills":[{"id":"a1","name":"persona-office","description":"Docs helper","source":"user"}]}""",
                ),
            )
            server.enqueue(
                MockResponse().setBody(
                    """{"catalog_version":1,"complete":true,"skills":[]}""",
                ),
            )

            val groupedMachine = GroupKeys.machine("mac-studio", "g12345678")
            val withManager = withContext(RequestManager("mgr-ambient")) {
                api.assistantSkills(
                    machineId = groupedMachine,
                    sessionId = "conv-42",
                    launcher = "claude",
                    manager = "mgr-work",
                )
            }
            assertNotNull(withManager)
            assertTrue(withManager!!.complete)
            assertEquals("persona-office", withManager.skills.single().name)

            val first = server.takeRequest()
            assertEquals("/api/v1/assistant/skills", first.requestUrl?.encodedPath)
            assertEquals("mac-studio", first.requestUrl?.queryParameter("machine_id"))
            assertEquals("conv-42", first.requestUrl?.queryParameter("session_id"))
            assertEquals("claude", first.requestUrl?.queryParameter("launcher"))
            assertNull(first.requestUrl?.queryParameter(ManagerQuery))
            assertEquals("mgr-work", first.getHeader(ManagerHeader))

            // Default manager (null) must NOT inherit an ambient RequestManager header or query.
            val defaultManager = withContext(RequestManager("mgr-ambient")) {
                api.assistantSkills(machineId = "mac-studio", sessionId = null, launcher = null, manager = null)
            }
            assertNotNull(defaultManager)
            val second = server.takeRequest()
            assertEquals("mac-studio", second.requestUrl?.queryParameter("machine_id"))
            assertNull(second.requestUrl?.queryParameter("session_id"))
            assertNull(second.requestUrl?.queryParameter("launcher"))
            assertNull(second.requestUrl?.queryParameter(ManagerQuery))
            assertNull(second.getHeader(ManagerHeader))
        }
    }

    @Test fun rejectsUnsupportedCatalogVersionAsProtocolError() = runBlocking {
        MockWebServer().use { server ->
            val api = apiFor(server)
            server.enqueue(
                MockResponse().setBody(
                    """{"catalog_version":2,"complete":true,"skills":[{"id":"s1","name":"future","source":"user"}]}""",
                ),
            )
            try {
                api.sessionSkills("mac", "sess-1")
                fail("Expected unsupported catalog_version to throw HubFailure")
            } catch (failure: HubFailure) {
                assertEquals(HubError.Protocol, failure.kind)
            }
        }
    }

    @Test fun degradesSilentlyToNullWhenOlderHubReturns404() = runBlocking {
        MockWebServer().use { server ->
            val api = apiFor(server)
            server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"not found"}"""))
            server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"not found"}"""))

            assertNull(api.sessionSkills("mac", "sess-1"))
            assertNull(api.assistantSkills("mac", "main", "claude", "mgr-work"))
        }
    }

    @Test fun propagatesNon404ServerFailure() = runBlocking {
        MockWebServer().use { server ->
            val api = apiFor(server)
            server.enqueue(MockResponse().setResponseCode(503).setBody("""{"error":"node offline"}"""))
            try {
                api.assistantSkills("mac", "main")
                fail("Expected 503 to throw HubFailure")
            } catch (failure: HubFailure) {
                assertEquals(503, failure.status)
            }
        }
    }
}
