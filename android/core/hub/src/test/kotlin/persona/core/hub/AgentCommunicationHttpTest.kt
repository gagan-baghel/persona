package persona.core.hub

import kotlinx.coroutines.runBlocking
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.mockwebserver.MockResponse
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import persona.core.contracts.OutboundApprovalStatus
import persona.core.contracts.OutboundMessagesUnsupportedException
import persona.core.contracts.Session
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer

class AgentCommunicationHttpTest {
    @Test
    fun outboundMessagesToggleAndPollingEndpointsWorkAndDegradeOnOlderHubs() = runBlocking {
        MockWebServer().use { server ->
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient()) { true }

            server.enqueue(
                MockResponse().setBody(
                    """{"identity":"bot","privacy":"rules_and_model","agent_communication":false}""",
                ),
            )
            val initial = api.outboundMessages()
            val getReq = server.takeRequest()
            assertEquals("GET", getReq.method)
            assertEquals("/api/v1/assistant/outbound-messages", getReq.path)
            assertFalse(initial.agentCommunication)
            assertEquals("bot", initial.identity)
            assertNull(initial.approvalId)

            server.enqueue(
                MockResponse().setResponseCode(202).setBody(
                    """{"status":"pending","approval_id":"ix_outbound_settings_42"}""",
                ),
            )
            val postResult = api.setAgentCommunication(true)
            val postReq = server.takeRequest()
            assertEquals("POST", postReq.method)
            assertEquals("/api/v1/assistant/outbound-messages", postReq.path)
            assertEquals("""{"agent_communication":true}""", postReq.body.readUtf8())
            assertEquals(OutboundApprovalStatus.Pending, postResult.status)
            assertEquals("ix_outbound_settings_42", postResult.approvalId)

            server.enqueue(MockResponse().setBody("""{"status":"approved"}"""))
            val pollStatus = api.outboundApprovalStatus("ix_outbound_settings_42")
            val pollReq = server.takeRequest()
            assertEquals("GET", pollReq.method)
            assertEquals("/api/v1/assistant/outbound-messages?approval=ix_outbound_settings_42", pollReq.path)
            assertEquals(OutboundApprovalStatus.Approved, pollStatus)

            server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"not found"}"""))
            try {
                api.outboundMessages()
                fail("404 should map to OutboundMessagesUnsupportedException")
            } catch (_: OutboundMessagesUnsupportedException) {
                // expected on older hubs
            }

            server.enqueue(MockResponse().setResponseCode(405).setBody("""{"error":"method not allowed"}"""))
            try {
                api.setAgentCommunication(false)
                fail("405 should map to OutboundMessagesUnsupportedException")
            } catch (_: OutboundMessagesUnsupportedException) {
                // expected on older hubs
            }
        }
    }

    @Test
    fun chatActionsReadsAndRevokesScopedStandingAuthorizationsWithManagerHeader() = runBlocking {
        MockWebServer().use { server ->
            val client = OkHttpClient()
            val actions = HttpChatActions(
                slowRequest = null,
                request = { path, method, body ->
                    val req = Request.Builder()
                        .url(server.url(path))
                        .method(method, body)
                        .build()
                    client.newCall(req).execute()
                },
                requestWithHeaders = { path, method, body, headers ->
                    val builder = Request.Builder()
                        .url(server.url(path))
                        .method(method, body)
                    headers.forEach { (k, v) -> builder.header(k, v) }
                    client.newCall(builder.build()).execute()
                },
            )
            val session = Session(
                machineId = "mac-mini",
                sessionId = "sess-1",
                manager = "work",
            )

            server.enqueue(
                MockResponse().setBody(
                    """
                    {
                      "revision": 5,
                      "authorizations": [
                        {
                          "id": "sa_comm_9",
                          "actions": ["send"],
                          "reversible": true,
                          "source": "Main chat",
                          "messages": {
                            "channel": "larkcli",
                            "identity": "user",
                            "delegation": {
                              "machine_id": "mac-mini",
                              "session_id": "sess-1",
                              "recipients": ["oc_qa"],
                              "topic": "QA sign-off",
                              "expires_at": "2026-12-15T12:00:00Z",
                              "allow_groups": true,
                              "allow_everyone": false
                            }
                          }
                        }
                      ]
                    }
                    """.trimIndent(),
                ),
            )
            val list = actions.standingAuthorizations(session)
            val listed = server.takeRequest()
            assertEquals("GET", listed.method)
            assertEquals("/api/v1/assistant/standing-authorizations?manager=work", listed.path)
            assertEquals("work", listed.getHeader("X-Persona-Manager"))
            assertEquals(1, list?.authorizations?.size)
            assertTrue(list!!.authorizations.single().isAgentCommunication)

            server.enqueue(MockResponse().setBody("""{"ok":true,"revision":6}"""))
            actions.revokeStandingAuthorization(session, "sa/comm?9")
            val revoked = server.takeRequest()
            assertEquals("DELETE", revoked.method)
            assertEquals("/api/v1/assistant/standing-authorizations/sa%2Fcomm%3F9?manager=work", revoked.path)
            assertEquals("work", revoked.getHeader("X-Persona-Manager"))

            server.enqueue(MockResponse().setResponseCode(403).setBody("""{"error":"forbidden"}"""))
            assertNull(actions.standingAuthorizations(session))

            server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"not found"}"""))
            assertNull(actions.standingAuthorizations(session))
        }
    }
}
