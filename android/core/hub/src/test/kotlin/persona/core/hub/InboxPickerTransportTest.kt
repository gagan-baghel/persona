package persona.core.hub

import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.*
import okhttp3.OkHttpClient
import okhttp3.Protocol
import okhttp3.Request
import okhttp3.Response
import okhttp3.ResponseBody.Companion.toResponseBody
import org.junit.Assert.*
import org.junit.Test
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AgentArchives

/** Intercept before DNS: no server, pairing or socket. */
class InboxPickerTransportTest {
    @Test fun managerPinnedReadsAndReceiptUseTheExactWirePaths() = runBlocking {
        val requests = mutableListOf<Request>()
        val client = OkHttpClient.Builder().addInterceptor { chain ->
            val request = chain.request()
            requests += request
            val body = when (request.url.encodedPath) {
                "/api/v1/sessions/archived" -> """{"sessions":[
                    {"machine_id":"m","session_id":"filed","manager":"work","archived":true},
                    {"machine_id":"m","session_id":"unexpected","manager":"work"}]}"""
                "/api/v1/sessions" -> """{"sessions":[{"machine_id":"other","session_id":"same"}]}"""
                "/api/v1/assistant/search" -> """{"results":[{"machine_id":"m","session_id":"s","hits":[{"snippet":"history"}]}]}"""
                else -> "{}"
            }
            Response.Builder().request(request).protocol(Protocol.HTTP_1_1).message("OK")
                .code(200).body(body.toResponseBody()).build()
        }.build()
        val transport = HttpInboxAssistantTransport("local", "https://example.invalid", "fixture", client)
        transport.handOffPage("mail/1", "work")
        assertNull(transport.handOffAgent(SessionKey("m", "same"), "work"))
        val answer = transport.handOffSearch("  project & plan  ", "work")
        assertEquals("history", answer.results.single().hits.single().snippet)
        transport.queueHandOff("mail/1", "work", buildJsonObject { put("client_id", "op") })
        transport.handOffReceipt("op", "work")
        assertEquals(listOf("GET", "GET", "GET", "POST", "GET"), requests.map { it.method })
        assertEquals(listOf("/api/v1/inbox/mail%2F1", "/api/v1/sessions", "/api/v1/assistant/search",
            "/api/v1/inbox/mail%2F1/handoff/queue", "/api/v1/assistant/turns/op"), requests.map { it.url.encodedPath })
        assertTrue(transport.archivedHandOffAgents("work", emptySet()).isEmpty())
        assertEquals(5, requests.size)
        assertEquals("filed", transport.archivedHandOffAgents("work", setOf(AgentArchives.FEATURE)).single().sessionId)
        assertEquals("GET", requests.last().method)
        assertEquals("/api/v1/sessions/archived", requests.last().url.encodedPath)
        requests.forEach { assertEquals("work", it.url.queryParameter("manager")) }
        assertEquals("all", requests[0].url.queryParameter("handoff_conversations"))
        assertEquals("1", requests[0].url.queryParameter("handoff_resume"))
        assertEquals("m", requests[1].url.queryParameter("machine_id"))
        assertEquals("same", requests[1].url.queryParameter("session_id"))
        assertEquals("0", requests[1].url.queryParameter("summary"))
        assertEquals("project & plan", requests[2].url.queryParameter("q"))
    }
}
