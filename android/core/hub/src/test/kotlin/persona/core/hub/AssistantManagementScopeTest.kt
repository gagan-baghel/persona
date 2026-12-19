package persona.core.hub

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.async
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeout
import okhttp3.OkHttpClient
import okhttp3.mockwebserver.MockResponse
import org.junit.After
import org.junit.Assert.*
import org.junit.Test
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.RequestManager
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit

class AssistantManagementScopeTest {
    @After fun reset() = AssistantManagerChoice.reset()

    @Test fun pinnedManagerAndDefaultSurviveSelectionChangeBeforeInterceptorsRun() = runBlocking {
        for (manager in listOf("work", null)) {
            MockWebServer().use { server ->
                HubHttpClient("hub-a", null, "test").use { hub ->
                    val entered = CompletableDeferred<Unit>()
                    val release = CountDownLatch(1)
                    val builder = hub.client.newBuilder()
                    builder.interceptors().add(0) { chain ->
                        entered.complete(Unit)
                        check(release.await(5, TimeUnit.SECONDS)) { "Timed out waiting for selection change" }
                        chain.proceed(chain.request())
                    }
                    val api = HttpAssistantManagement(server.url("/").toString(), "test-token", builder.build())
                        .forManager(manager)
                    AssistantManagerChoice.choose("hub-a", manager, "assistant")
                    server.enqueue(MockResponse().setBody("{}"))
                    val request = async { api.warm() }
                    try {
                        withTimeout(5_000) { entered.await() }
                        AssistantManagerChoice.pick("other-manager")
                    } finally {
                        release.countDown()
                    }
                    request.await()
                    server.takeRequest().let { wire ->
                        assertEquals(manager, wire.requestUrl?.queryParameter(ManagerQuery))
                        assertEquals(manager, wire.getHeader(ManagerHeader))
                        assertEquals("Bearer test-token", wire.getHeader("Authorization"))
                    }
                }
            }
        }
    }

    @Test fun coroutineScopePinsRequestsAndExplicitInstanceTakesPrecedence() = runBlocking {
        MockWebServer().use { server ->
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient())
            server.enqueue(MockResponse().setBody("{}"))
            withContext(RequestManager("work")) { api.warm() }
            assertEquals("work", server.takeRequest().requestUrl?.queryParameter(ManagerQuery))

            server.enqueue(MockResponse().setBody("{}"))
            withContext(RequestManager("other")) { api.forManager("work").warm() }
            assertEquals("work", server.takeRequest().requestUrl?.queryParameter(ManagerQuery))

            server.enqueue(MockResponse().setBody("{}"))
            api.warm()
            assertEquals("/api/v1/assistant/warm", server.takeRequest().path)
        }
    }

    @Test fun managerCloneKeepsPairingGuardAndCanBeRebound() = runBlocking {
        MockWebServer().use { server ->
            var current = true
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient()) { current }
                .forManager("work")
            server.enqueue(MockResponse().setBody("{}"))
            api.forManager("other").warm()
            assertEquals("other", server.takeRequest().requestUrl?.queryParameter(ManagerQuery))
            current = false
            assertTrue(runCatching { api.warm() }.exceptionOrNull() is CancellationException)
            assertEquals(1, server.requestCount)
        }
    }

    @Test fun conversationPinAndEndAndPinCarryManagerScopeAndNeverFallbackToLegacyEnd() = runBlocking {
        MockWebServer().use { server ->
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient())
                .forManager("work")
            val chat = persona.core.contracts.SessionKey("mac", "chat-1")

            server.enqueue(MockResponse().setBody("""{"conversation_id":"chat-1","pinned":true,"changed":true}"""))
            val pinned = api.pinConversation(chat)
            assertEquals("chat-1", pinned.conversationId)
            assertTrue(pinned.pinned)
            assertTrue(pinned.changed)
            server.takeRequest().let { wire ->
                assertEquals("POST", wire.method)
                assertEquals("/api/v1/assistant/conversations/chat-1/pin", wire.requestUrl?.encodedPath)
                assertEquals("work", wire.requestUrl?.queryParameter(ManagerQuery))
                assertEquals("work", wire.getHeader(ManagerHeader))
            }

            server.enqueue(MockResponse().setBody("""{"conversation_id":"chat-1","pinned":false,"changed":true}"""))
            val unpinned = api.unpinConversation(chat)
            assertFalse(unpinned.pinned)
            server.takeRequest().let { wire ->
                assertEquals("DELETE", wire.method)
                assertEquals("/api/v1/assistant/conversations/chat-1/pin", wire.requestUrl?.encodedPath)
                assertEquals("work", wire.requestUrl?.queryParameter(ManagerQuery))
                assertEquals("work", wire.getHeader(ManagerHeader))
            }

            server.enqueue(MockResponse().setBody("""{"conversation_id":"chat-1","pinned":true,"changed":true,"ended":true}"""))
            val converted = api.endDirectionAndPin(chat)
            assertTrue(converted.ended)
            assertTrue(converted.pinned)
            server.takeRequest().let { wire ->
                assertEquals("POST", wire.method)
                assertEquals("/api/v1/assistant/directions/chat-1/end-and-pin", wire.requestUrl?.encodedPath)
                assertEquals("work", wire.requestUrl?.queryParameter(ManagerQuery))
                assertEquals("work", wire.getHeader(ManagerHeader))
            }

            // Scenario H: old server returns 404 on /end-and-pin; client must fail and NEVER call legacy /end.
            server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"not found"}"""))
            val failure = runCatching { api.endDirectionAndPin(chat) }.exceptionOrNull()
            assertTrue(failure is HubFailure)
            assertEquals(4, server.requestCount)
            assertEquals("/api/v1/assistant/directions/chat-1/end-and-pin", server.takeRequest().requestUrl?.encodedPath)

            // Conflict codes surface as AssistantRefused with the hub's message.
            server.enqueue(MockResponse().setResponseCode(409).setBody("""{"code":"conversation_pin_limit","error":"Too many pinned chats"}"""))
            val refused = runCatching { api.pinConversation(chat) }.exceptionOrNull()
            assertTrue(refused is persona.core.contracts.api.AssistantRefused)
            assertEquals("conversation_pin_limit", (refused as persona.core.contracts.api.AssistantRefused).code)
        }
    }
}
