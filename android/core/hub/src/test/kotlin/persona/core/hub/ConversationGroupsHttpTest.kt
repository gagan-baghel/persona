package persona.core.hub

import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.OkHttpClient
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ConversationGroup
import persona.core.contracts.api.ConversationGroupConflictException
import persona.core.contracts.api.ConversationGroupNotFoundException
import persona.core.contracts.api.ConversationGroupUnconfirmedException

class ConversationGroupsHttpTest {
    @Test fun saveConversationGroupsSendsDedicatedConditionalPut() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(MockResponse().setBody("""{"ok":true,"changed":true}"""))
            val api = HttpAssistantManagement(server.url("/").toString(), "tok", OkHttpClient())
            val expected = listOf(ConversationGroup("Work", "blue"))
            val next = listOf(ConversationGroup("Work", "teal"), ConversationGroup("Home", "green"))

            val answer = api.saveConversationGroups(groups = next, expected = expected)
            assertTrue(answer.ok)
            assertTrue(answer.changed)

            val recorded = server.takeRequest()
            assertEquals("PUT", recorded.method)
            assertEquals("/api/v1/assistant/conversation-groups", recorded.requestUrl?.encodedPath)
            val body = Json.parseToJsonElement(recorded.body.readUtf8()).jsonObject
            assertEquals(2, body["conversation_groups"]?.jsonArray?.size)
            assertEquals("teal", body["conversation_groups"]?.jsonArray?.get(0)?.jsonObject?.get("color")?.jsonPrimitive?.content)
            assertEquals(1, body["expected_conversation_groups"]?.jsonArray?.size)
        }
    }

    @Test fun setConversationGroupHandlesMoveCreateAndRemove() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(MockResponse().setBody("""{"ok":true,"changed":true}"""))
            server.enqueue(MockResponse().setBody("""{"ok":true,"changed":true}"""))
            val api = HttpAssistantManagement(server.url("/").toString(), "tok", OkHttpClient())
            val key = SessionKey("hub", "chat-1")

            val moved = api.setConversationGroup(
                session = key,
                group = "Planning",
                color = "purple",
                expected = emptyList(),
            )
            assertTrue(moved.ok)
            val req1 = server.takeRequest()
            assertEquals("PUT", req1.method)
            assertEquals("/api/v1/assistant/conversations/chat-1/group", req1.requestUrl?.encodedPath)
            val body1 = Json.parseToJsonElement(req1.body.readUtf8()).jsonObject
            assertEquals("Planning", body1["group"]?.jsonPrimitive?.content)
            assertEquals("purple", body1["color"]?.jsonPrimitive?.content)
            assertEquals(0, body1["expected_conversation_groups"]?.jsonArray?.size)

            val removed = api.setConversationGroup(session = key, group = "")
            assertTrue(removed.ok)
            val req2 = server.takeRequest()
            val body2 = Json.parseToJsonElement(req2.body.readUtf8()).jsonObject
            assertEquals("", body2["group"]?.jsonPrimitive?.content)
            assertNull(body2["color"])
            assertNull(body2["expected_conversation_groups"])
        }
    }

    @Test fun renameConversationGroupMaps409Conflict404NotFoundAnd502Unconfirmed() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(MockResponse().setBody("""{"ok":true,"changed":true}"""))
            server.enqueue(MockResponse().setResponseCode(409).setBody("""{"error":"There is already a group with that name."}"""))
            server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"That group no longer exists."}"""))
            server.enqueue(
                MockResponse().setResponseCode(502).setBody(
                    """{"code":"assistant_in_doubt","error":"in doubt","delivered":"unknown","retryable":false}""",
                ),
            )
            val api = HttpAssistantManagement(server.url("/").toString(), "tok", OkHttpClient())
            val expected = listOf(ConversationGroup("Old", "blue"))

            val ok = api.renameConversationGroup("Old", "New", expected)
            assertTrue(ok.ok)
            val req = server.takeRequest()
            assertEquals("POST", req.method)
            assertEquals("/api/v1/assistant/conversation-groups/rename", req.requestUrl?.encodedPath)
            val body = Json.parseToJsonElement(req.body.readUtf8()).jsonObject
            assertEquals("Old", body["from"]?.jsonPrimitive?.content)
            assertEquals("New", body["to"]?.jsonPrimitive?.content)
            assertEquals(1, body["expected_conversation_groups"]?.jsonArray?.size)

            try {
                api.renameConversationGroup("Old", "Taken", expected)
                fail("Expected 409 conflict")
            } catch (e: ConversationGroupConflictException) {
                assertEquals(409, e.status)
                assertTrue(e.message.orEmpty().contains("already"))
            }

            try {
                api.renameConversationGroup("Gone", "New", expected)
                fail("Expected 404 not found")
            } catch (e: ConversationGroupNotFoundException) {
                assertEquals(404, e.status)
            }

            try {
                api.renameConversationGroup("Old", "Uncertain", expected)
                fail("Expected 502 unconfirmed")
            } catch (e: ConversationGroupUnconfirmedException) {
                assertEquals("unknown", e.delivered)
                assertFalse(e.message.isNullOrBlank())
            }
        }
    }
}
