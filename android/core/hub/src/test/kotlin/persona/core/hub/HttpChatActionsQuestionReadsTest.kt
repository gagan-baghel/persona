package persona.core.hub

import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.mockwebserver.MockResponse
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.JsonCodec as ContractJsonCodec
import persona.core.contracts.SessionKey
import persona.core.contracts.api.QUESTION_READS_MAX_BATCH
import persona.core.contracts.api.QUESTION_READS_MAX_ID_BYTES
import persona.core.contracts.api.QuestionReadsResult
import persona.core.contracts.api.QuestionReadsSnapshot
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer

class HttpChatActionsQuestionReadsTest {
    private fun actions(server: MockWebServer): HttpChatActions {
        val http = OkHttpClient.Builder().retryOnConnectionFailure(false).build()
        return HttpChatActions { path, method, body ->
            http.newCall(Request.Builder().url(server.url(path)).method(method, body).build()).execute()
        }
    }

    @Test fun getAndPostEncodePathSegmentsAndParseWirePayloads() = runBlocking {
        MockWebServer().use { server ->
            val actions = actions(server)
            val key = SessionKey(machineId = "mac/one#a", sessionId = "conv%2Ftwo #3")
            val expectedPath = "/api/v1/sessions/mac%2Fone%23a/conv%252Ftwo%20%233/question-reads"

            server.enqueue(MockResponse().setBody("""{"since":"2026-11-01T09:00:00Z","ids":["u1","u2"]}"""))
            val loaded = actions.questionReads(key)
            assertEquals(
                QuestionReadsResult.Ok(QuestionReadsSnapshot(since = "2026-11-01T09:00:00Z", ids = listOf("u1", "u2"))),
                loaded,
            )
            val getReq = server.takeRequest()
            assertEquals("GET", getReq.method)
            assertEquals(expectedPath, getReq.path)

            server.enqueue(MockResponse().setBody("""{"since":"","ids":null}"""))
            val nullIds = actions.questionReads(key)
            assertEquals(QuestionReadsResult.Ok(QuestionReadsSnapshot(since = null, ids = emptyList())), nullIds)
            server.takeRequest()

            server.enqueue(MockResponse().setBody("""{"ok":true}"""))
            assertEquals(QuestionReadsResult.Ok(Unit), actions.markQuestionsRead(key, listOf("u3", "u4")))
            val postReq = server.takeRequest()
            assertEquals("POST", postReq.method)
            assertEquals(expectedPath, postReq.path)
            val body = ContractJsonCodec.parseToJsonElement(postReq.body.readUtf8()).jsonObject
            assertEquals(listOf("u3", "u4"), body["ids"]!!.jsonArray.map { it.jsonPrimitive.content })
        }
    }

    @Test fun postRespects200IdBatchLimitAndIdValidation() = runBlocking {
        MockWebServer().use { server ->
            val actions = actions(server)
            val key = SessionKey("mac", "main")

            // Empty list succeeds without hitting the network.
            assertEquals(QuestionReadsResult.Ok(Unit), actions.markQuestionsRead(key, emptyList()))
            assertEquals(0, server.requestCount)

            // Exact 200-ID boundary succeeds in one request.
            val exactly200 = (1..QUESTION_READS_MAX_BATCH).map { "q$it" }
            server.enqueue(MockResponse().setBody("""{"ok":true}"""))
            assertEquals(QuestionReadsResult.Ok(Unit), actions.markQuestionsRead(key, exactly200))
            val req = server.takeRequest()
            val posted = ContractJsonCodec.parseToJsonElement(req.body.readUtf8()).jsonObject["ids"]!!.jsonArray
            assertEquals(QUESTION_READS_MAX_BATCH, posted.size)

            // 201 IDs are rejected before issuing a request.
            val tooMany = runCatching {
                actions.markQuestionsRead(key, (1..(QUESTION_READS_MAX_BATCH + 1)).map { "q$it" })
            }.exceptionOrNull()
            assertTrue(tooMany is IllegalArgumentException)

            // Empty ID or >256 UTF-8 byte ID are rejected.
            val emptyId = runCatching { actions.markQuestionsRead(key, listOf("")) }.exceptionOrNull()
            assertTrue(emptyId is IllegalArgumentException)
            val oversizedId = runCatching {
                actions.markQuestionsRead(key, listOf("a".repeat(QUESTION_READS_MAX_ID_BYTES + 1)))
            }.exceptionOrNull()
            assertTrue(oversizedId is IllegalArgumentException)
            assertEquals(1, server.requestCount)
        }
    }

    @Test fun http404And405ReturnUnsupportedForBothResponseAndThrownHubFailure() = runBlocking {
        MockWebServer().use { server ->
            val actions = actions(server)
            val key = SessionKey("mac", "main")
            for (status in listOf(404, 405)) {
                server.enqueue(MockResponse().setResponseCode(status))
                assertEquals(QuestionReadsResult.Unsupported, actions.questionReads(key))
                server.takeRequest()

                server.enqueue(MockResponse().setResponseCode(status))
                assertEquals(QuestionReadsResult.Unsupported, actions.markQuestionsRead(key, listOf("u1")))
                server.takeRequest()
            }
        }

        // Production OkHttpHubConnection throws HubFailure on non-2xx; 404/405 must still map to Unsupported.
        for (status in listOf(404, 405)) {
            val throwingActions = HttpChatActions { _, _, _ ->
                throw HubFailure(HubError.Server, "HTTP $status", status = status)
            }
            assertEquals(QuestionReadsResult.Unsupported, throwingActions.questionReads(SessionKey("mac", "main")))
            assertEquals(QuestionReadsResult.Unsupported, throwingActions.markQuestionsRead(SessionKey("mac", "main"), listOf("u1")))
        }
    }

    @Test fun serverErrorsAndMalformedPayloadsMapToHubFailure() = runBlocking<Unit> {
        MockWebServer().use { server ->
            val actions = actions(server)
            val key = SessionKey("mac", "main")

            server.enqueue(MockResponse().setResponseCode(503).setBody("""{"error":"unavailable"}"""))
            val get503 = runCatching { actions.questionReads(key) }.exceptionOrNull() as? HubFailure
            assertEquals(503, get503?.status)
            server.takeRequest()

            server.enqueue(MockResponse().setResponseCode(500).setBody("""{"error":"boom"}"""))
            val post500 = runCatching { actions.markQuestionsRead(key, listOf("u1")) }.exceptionOrNull() as? HubFailure
            assertEquals(500, post500?.status)
            server.takeRequest()

            server.enqueue(MockResponse().setBody("""{"ok":false}"""))
            val unacked = runCatching { actions.markQuestionsRead(key, listOf("u1")) }.exceptionOrNull() as? HubFailure
            assertEquals(HubError.Protocol, unacked?.kind)
            assertNull(unacked?.status)
            server.takeRequest()

            server.enqueue(MockResponse().setBody("not json"))
            val badGet = runCatching { actions.questionReads(key) }.exceptionOrNull() as? HubFailure
            assertEquals(HubError.Protocol, badGet?.kind)
            server.takeRequest()
        }
    }
}
