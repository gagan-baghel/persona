package persona.core.contracts.api

import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import persona.core.contracts.FeedItem
import persona.core.contracts.FeedResponse
import persona.core.contracts.JsonCodec
import persona.core.contracts.TaskPlan
import persona.core.contracts.Todo

class AcceptVerificationsContractTest {

    @Test
    fun requestSerializationMatchesWireContractAndOmitsNullAskedAt() {
        val request = AcceptVerificationsRequest(
            conversation = "main",
            items = listOf(
                AcceptVerificationItem(todoId = "t1", askedAt = "2026-12-03T13:00:00Z"),
                AcceptVerificationItem(todoId = "t2", askedAt = null),
            ),
        )
        val encoded = JsonCodec.encodeToString(AcceptVerificationsRequest.serializer(), request)
        assertEquals(
            """{"conversation":"main","items":[{"todo_id":"t1","asked_at":"2026-12-03T13:00:00Z"},{"todo_id":"t2"}]}""",
            encoded,
        )
        assertFalse(encoded.contains("null"))
    }

    @Test
    fun responseDeserializationIgnoresUnknownFieldsAndComputesCounts() {
        val raw = """
            {
              "results": [
                {"todo_id": "t1", "result": "accepted", "future_field": true},
                {"todo_id": "t2", "result": "handled"},
                {"todo_id": "t3", "result": "skipped", "code": "active_work"},
                {"todo_id": "t4", "result": "failed", "code": "todo_accept_round_changed", "error": "Round changed"}
              ],
              "accepted": 1,
              "handled": 1,
              "skipped": 1,
              "failed": 1,
              "extra_meta": "ignored"
            }
        """.trimIndent()
        val decoded = JsonCodec.decodeFromString(AcceptVerificationsResponse.serializer(), raw)
        assertEquals(4, decoded.results.size)
        assertEquals(2, decoded.verifiedCount)
        assertEquals(2, decoded.remainingCount)
        assertEquals(1, decoded.activeWorkSkippedCount)
        assertEquals("Round changed", decoded.results[3].error)
    }

    @Test
    fun defaultTasksApiThrowsUnsupportedException() = runBlocking {
        val stub = object : TasksApi {
            override suspend fun todos(): List<Todo> = emptyList()
            override suspend fun feed(conversation: String, since: String?): FeedResponse = FeedResponse()
            override suspend fun startPlan(id: String, remember: Boolean): TaskPlan = error("unused")
            override suspend fun dismissPlan(id: String): TaskPlan = error("unused")
            override suspend fun retryTask(todoId: String): Todo = error("unused")
            override suspend fun removeTask(todoId: String) = Unit
            override suspend fun route(conversation: String, todoId: String, text: String): FeedItem = error("unused")
            override suspend fun today(conversation: String): FeedItem = error("unused")
            override suspend fun mainConversation(): String? = null
            override suspend fun inboxReply(itemId: String, text: String, card: String?) = Unit
        }
        try {
            stub.acceptVerifications("main", listOf(AcceptVerificationItem("t1")))
            fail("Expected AcceptVerificationsUnsupportedException")
        } catch (error: AcceptVerificationsUnsupportedException) {
            assertTrue(error.message.orEmpty().isNotBlank())
        }
    }
}
