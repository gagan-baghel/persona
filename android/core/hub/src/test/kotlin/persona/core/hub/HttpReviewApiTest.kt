package persona.core.hub

import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withContext
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.Request
import okhttp3.mockwebserver.MockResponse
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import persona.core.contracts.JsonCodec
import persona.core.contracts.SecondOpinionKind
import persona.core.contracts.SecondOpinionOutcome
import persona.core.contracts.SecondOpinionRequest
import persona.core.contracts.SessionReviewRequest
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.RequestManager
import persona.core.contracts.api.SecondOpinionApiException
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer

class HttpReviewApiTest {

    private fun apiFor(
        server: MockWebServer,
        hubId: String = "hub-test",
        observedTimeouts: MutableList<Long?> = mutableListOf(),
    ): HttpReviewApi {
        val hubHttp = HubHttpClient(
            fingerprint = null,
            version = "test",
            localAddressPolicy = LocalAddressPolicy { true },
            hubId = hubId,
        )
        return HttpReviewApi(
            execute = { path, method, body, headers, readTimeoutSeconds ->
                observedTimeouts += readTimeoutSeconds
                val url = server.url(path).withRequestManager()
                val req = Request.Builder()
                    .url(url)
                    .method(method, body)
                    .apply {
                        headers.forEach { (k, v) -> header(k, v) }
                    }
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

    @Test
    fun sessionReviewGetAndPostEncodeSegmentsSendExpectedBodiesAndTimeout() = runBlocking {
        MockWebServer().use { server ->
            val timeouts = mutableListOf<Long?>()
            val api = apiFor(server, observedTimeouts = timeouts)

            server.enqueue(
                MockResponse().setBody(
                    """{"running":false,"has_changes":true,"default_launcher":"codex","reviewers":[{"launcher":"codex","label":"Codex"},{"launcher":"claude","label":"Claude"}]}""",
                ),
            )
            server.enqueue(
                MockResponse().setBody(
                    """{"running":true,"reviewer_session_id":"rev-1","started_at":"2026-12-06T12:00:00Z"}""",
                ),
            )
            server.enqueue(
                MockResponse().setBody(
                    """{"running":true,"reviewer_session_id":"rev-2"}""",
                ),
            )

            val state = api.getSessionReviewState("mac/1", "sess 2")
            assertFalse(state.running)
            assertTrue(state.hasChanges)
            assertEquals(2, state.reviewers.size)

            val getReq = server.takeRequest()
            assertEquals("GET", getReq.method)
            assertEquals("/api/v1/sessions/mac%2F1/sess%202/review", getReq.path)

            val startedDefault = api.startSessionReview("mac-1", "sess-1")
            assertTrue(startedDefault.running)
            assertEquals("rev-1", startedDefault.reviewerSessionId)
            val defaultPost = server.takeRequest()
            assertEquals("POST", defaultPost.method)
            assertEquals("/api/v1/sessions/mac-1/sess-1/review", defaultPost.path)
            assertEquals("", defaultPost.body.readUtf8())

            val startedCustom = api.startSessionReview(
                "mac-1",
                "sess-1",
                SessionReviewRequest(launcher = "claude", model = "opus"),
            )
            assertEquals("rev-2", startedCustom.reviewerSessionId)
            val customPost = server.takeRequest()
            val parsedBody = JsonCodec.parseToJsonElement(customPost.body.readUtf8()).jsonObject
            assertEquals("claude", parsedBody["launcher"]?.jsonPrimitive?.content)
            assertEquals("opus", parsedBody["model"]?.jsonPrimitive?.content)

            assertEquals(listOf(null, 60L, 60L), timeouts)
        }
    }

    @Test
    fun secondOpinionMultiManagerRoutingStrictlyHonorsExplicitManagerParameter() = runBlocking {
        try {
            // Simulate an active secondary assistant manager AND an outer coroutine RequestManager.
            AssistantManagerChoice.choose("hub-test", "mgr-secondary", "assistant")
            MockWebServer().use { server ->
                val timeouts = mutableListOf<Long?>()
                val api = apiFor(server, hubId = "hub-test", observedTimeouts = timeouts)

                server.enqueue(
                    MockResponse().setBody("""{"configured":true,"provider":"openai","model":"o3","daily_limit":10}"""),
                )
                server.enqueue(
                    MockResponse().setBody("""{"configured":true,"provider":"anthropic","model":"claude","daily_limit":15}"""),
                )
                server.enqueue(
                    MockResponse().setBody(
                        """{"opinion_id":"op-1","kind":"plan","plan_id":"p1","outcome":"no_blocking_found","summary":"OK","content_hash":"sha256:1","provider":"openai","model":"o3","advisory_only":true,"quota":{"used":1,"limit":10}}""",
                    ),
                )
                server.enqueue(
                    MockResponse().setBody(
                        """{"opinion_id":"op-2","kind":"decision","todo_id":"t1","outcome":"blocking_found","summary":"Wait","content_hash":"sha256:2","provider":"anthropic","model":"claude","advisory_only":true,"quota":{"used":2,"limit":10}}""",
                    ),
                )

                // Even inside RequestManager("mgr-outer"), manager == null MUST hit default manager (NO X-Persona-Manager, NO ?manager=).
                withContext(RequestManager("mgr-outer")) {
                    val defaultStatus = api.getSecondOpinionStatus(manager = null)
                    assertTrue(defaultStatus.configured)
                    val req1 = server.takeRequest()
                    assertEquals("/api/v1/modules/second-opinion/status", req1.path)
                    assertNull("Default manager status must NOT send X-Persona-Manager", req1.getHeader(ManagerHeader))
                    assertNull("Default manager status must NOT send ?manager=", req1.requestUrl?.queryParameter(ManagerQuery))

                    val workStatus = api.getSecondOpinionStatus(manager = "mgr-work")
                    assertEquals(15, workStatus.dailyLimit)
                    val req2 = server.takeRequest()
                    assertEquals("/api/v1/modules/second-opinion/status", req2.path)
                    assertEquals("mgr-work", req2.getHeader(ManagerHeader))
                    assertNull(req2.requestUrl?.queryParameter(ManagerQuery))

                    val defaultReview = api.requestSecondOpinion(
                        SecondOpinionRequest(kind = SecondOpinionKind.Plan, planId = "p1"),
                        manager = null,
                    )
                    assertEquals(SecondOpinionOutcome.NoBlockingFound, defaultReview.outcome)
                    val req3 = server.takeRequest()
                    assertEquals("/api/v1/modules/second-opinion/review", req3.path)
                    assertNull("Default manager review must NOT send X-Persona-Manager", req3.getHeader(ManagerHeader))
                    assertNull(req3.requestUrl?.queryParameter(ManagerQuery))

                    val workReview = api.requestSecondOpinion(
                        SecondOpinionRequest(kind = SecondOpinionKind.Decision, todoId = "t1"),
                        manager = "mgr-work",
                    )
                    assertEquals(SecondOpinionOutcome.BlockingFound, workReview.outcome)
                    val req4 = server.takeRequest()
                    assertEquals("/api/v1/modules/second-opinion/review", req4.path)
                    assertEquals("mgr-work", req4.getHeader(ManagerHeader))
                    assertNull(req4.requestUrl?.queryParameter(ManagerQuery))
                }

                assertEquals(listOf(null, null, 120L, 120L), timeouts)
            }
        } finally {
            AssistantManagerChoice.reset()
        }
    }

    @Test
    fun secondOpinionParsesStructuredErrorBodyAndPreservesUncodedPairingExpired() = runBlocking {
        MockWebServer().use { server ->
            val api = apiFor(server)

            server.enqueue(
                MockResponse()
                    .setResponseCode(429)
                    .setBody(
                        """{"code":"quota_exceeded","error":"daily limit reached","quota":{"direction_id":"dir-1","used":10,"limit":10,"resets_at":"2026-12-07T00:00:00Z"}}""",
                    ),
            )
            try {
                val unexpected = api.requestSecondOpinion(SecondOpinionRequest(kind = SecondOpinionKind.Plan, planId = "p1"))
                fail("Expected SecondOpinionApiException, got $unexpected")
            } catch (err: SecondOpinionApiException) {
                assertEquals("quota_exceeded", err.code)
                assertEquals("daily limit reached", err.serverMessage)
                assertEquals(429, err.httpStatus)
                assertNotNull(err.quota)
                assertEquals(10, err.quota?.used)
                assertEquals(10, err.quota?.limit)
            }

            server.enqueue(
                MockResponse()
                    .setResponseCode(503)
                    .setBody("""{"code":"not_configured","error":"no reviewer configured"}"""),
            )
            try {
                val unexpected = api.requestSecondOpinion(SecondOpinionRequest(kind = SecondOpinionKind.Plan, planId = "p1"))
                fail("Expected SecondOpinionApiException, got $unexpected")
            } catch (err: SecondOpinionApiException) {
                assertEquals("not_configured", err.code)
                assertEquals(503, err.httpStatus)
            }

            server.enqueue(MockResponse().setResponseCode(401).setBody(""))
            try {
                val unexpected = api.getSecondOpinionStatus()
                fail("Expected HubFailure(PairingExpired), got $unexpected")
            } catch (err: HubFailure) {
                assertEquals(HubError.PairingExpired, err.kind)
            }

            // 401 with structured JSON error code MUST still propagate PairingExpired (never downgraded to SecondOpinionApiException).
            server.enqueue(
                MockResponse()
                    .setResponseCode(401)
                    .setBody("""{"code":"token_expired","error":"session expired"}"""),
            )
            try {
                val unexpected = api.requestSecondOpinion(SecondOpinionRequest(kind = SecondOpinionKind.Plan, planId = "p1"))
                fail("Expected HubFailure(PairingExpired), got $unexpected")
            } catch (err: HubFailure) {
                assertEquals(HubError.PairingExpired, err.kind)
            }

            server.enqueue(
                MockResponse()
                    .setResponseCode(401)
                    .setBody("""{"code":"unauthorized","error":"pairing revoked"}"""),
            )
            try {
                val unexpected = api.getSecondOpinionStatus()
                fail("Expected HubFailure(PairingExpired), got $unexpected")
            } catch (err: HubFailure) {
                assertEquals(HubError.PairingExpired, err.kind)
            }
        }
    }
}
