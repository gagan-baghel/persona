package persona.core.hub

import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.OkHttpClient
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.JsonCodec as ContractJsonCodec
import persona.core.contracts.api.InboxHistoryFetchResult

class HttpInboxHistoryApiTest {
    @Test fun listsNotificationsAcksAndDegradesOnOlderHub() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(
                MockResponse().setBody(
                    """{"notifications":[
                        {"id":"run:r2","kind":"routine_push","title":"Morning brief","at":"2026-12-05T08:00:00Z","ack":{"state":"unhandled"}},
                        {"bad":123},
                        {"id":"ntf-1","kind":"notify_user","title":"Reminder","held":true,"held_reason":"ln_p1_held","at":"2026-12-05T07:00:00Z","ack":{"state":"handled"}}
                    ]}""",
                ),
            )
            server.enqueue(
                MockResponse().setBody(
                    """{"notification":{"id":"run:r2","kind":"routine_push","title":"Morning brief","at":"2026-12-05T08:00:00Z","ack":{"state":"handled","at":"2026-12-05T08:05:00Z"}}}""",
                ),
            )
            server.enqueue(
                MockResponse().setBody(
                    """{"notification":{"id":"run:r2","kind":"routine_push","title":"Morning brief","at":"2026-12-05T08:00:00Z","ack":{"state":"unhandled"}}}""",
                ),
            )
            server.enqueue(MockResponse().setResponseCode(404).setBody("""{"error":"not found"}"""))
            server.enqueue(MockResponse().setResponseCode(405))
            server.enqueue(MockResponse().setResponseCode(404))
            server.enqueue(MockResponse().setResponseCode(404))

            val api = HttpInboxHistoryApi(
                baseUrl = server.url("/").toString(),
                token = "tok",
                client = OkHttpClient(),
            )

            val listResult = api.notifications(limit = 50, manager = "work")
            assertTrue(listResult is InboxHistoryFetchResult.Ok)
            val ok = listResult as InboxHistoryFetchResult.Ok
            assertEquals(listOf("run:r2", "ntf-1"), ok.value.notifications.map { it.id })
            val listReq = server.takeRequest()
            assertEquals("GET", listReq.method)
            assertEquals("/api/v1/assistant/notifications?limit=50", listReq.path)
            assertEquals("work", listReq.getHeader(ManagerHeader))

            val acked = api.setNotificationAck("run:r2", handled = true, manager = "work")
            assertTrue(acked?.isHandled == true)
            val ackReq = server.takeRequest()
            assertEquals("POST", ackReq.method)
            assertEquals("/api/v1/assistant/notifications/run:r2/ack", ackReq.path)
            assertEquals("work", ackReq.getHeader(ManagerHeader))
            val ackBody = ContractJsonCodec.parseToJsonElement(ackReq.body.readUtf8()).jsonObject
            assertEquals("handled", ackBody.getValue("state").jsonPrimitive.content)

            val reopened = api.setNotificationAck("run:r2", handled = false)
            assertFalse(reopened?.isHandled == true)
            val reopenReq = server.takeRequest()
            assertEquals("POST", reopenReq.method)
            assertNull(reopenReq.getHeader(ManagerHeader))
            val reopenBody = ContractJsonCodec.parseToJsonElement(reopenReq.body.readUtf8()).jsonObject
            assertEquals("unhandled", reopenBody.getValue("state").jsonPrimitive.content)

            assertEquals(InboxHistoryFetchResult.Unsupported, api.notifications())
            server.takeRequest()
            assertEquals(InboxHistoryFetchResult.Unsupported, api.notifications())
            server.takeRequest()

            assertNull(api.pushGradingEnabled())
            server.takeRequest()
            assertNull(api.heldPushes())
            server.takeRequest()
            Unit
        }
    }
}
