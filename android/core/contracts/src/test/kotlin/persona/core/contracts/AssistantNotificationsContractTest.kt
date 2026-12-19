package persona.core.contracts

import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Test

class AssistantNotificationsContractTest {
    @Test fun decodesNotificationsResponseWithAckAndHeldFields() {
        val raw = """
            {
              "notifications": [
                {
                  "id": "ntf-1",
                  "kind": "notify_user",
                  "title": "Flight check-in open",
                  "body": "Boarding pass is ready.",
                  "at": "2026-12-05T08:30:00Z",
                  "machine_id": "mac-1",
                  "session_id": "s-1",
                  "conversation_title": "Trip planning",
                  "held": true,
                  "held_reason": "ln_p1_held",
                  "ack": { "state": "unhandled" }
                },
                {
                  "id": "run:r2",
                  "kind": "routine_push",
                  "title": "Morning brief",
                  "task_id": "t-1",
                  "task_title": "Daily brief",
                  "run_status": "ok",
                  "at": "2026-12-05T07:00:00Z",
                  "ack": { "state": "handled", "at": "2026-12-05T07:10:00Z" }
                }
              ]
            }
        """.trimIndent()

        val decoded = JsonCodec.decodeFromString<AssistantNotificationsResponse>(raw)
        assertEquals(2, decoded.notifications.size)
        val first = decoded.notifications[0]
        assertEquals("ntf-1", first.id)
        assertEquals("notify_user", first.kind)
        assertTrue(first.held)
        assertEquals("ln_p1_held", first.heldReason)
        assertFalse(first.isHandled)
        assertEquals("mac-1", first.machineId)
        assertEquals("s-1", first.sessionId)

        val second = decoded.notifications[1]
        assertEquals("run:r2", second.id)
        assertEquals("routine_push", second.kind)
        assertTrue(second.isHandled)
        assertEquals("2026-12-05T07:10:00Z", second.ack.at)
    }

    @Test fun decodesAndEncodesNotificationAndPushGradingEvents() {
        assertEquals(
            AssistantNotificationsEvent(manager = null),
            ServerEvent.decode("""{"type":"assistant_notifications"}"""),
        )
        assertEquals(
            AssistantNotificationsEvent(manager = "work"),
            ServerEvent.decode("""{"type":"assistant_notifications","manager":"work"}"""),
        )
        assertSame(PushGradingEvent, ServerEvent.decode("""{"type":"push_grading","enabled":true}"""))

        val encodedNotif = JsonCodec.parseToJsonElement(
            JsonCodec.encodeToString(ServerEvent.serializer(), AssistantNotificationsEvent("work")),
        ).jsonObject
        assertEquals("assistant_notifications", encodedNotif.getValue("type").jsonPrimitive.content)
        assertEquals("work", encodedNotif.getValue("manager").jsonPrimitive.content)

        val encodedGrading = JsonCodec.parseToJsonElement(
            JsonCodec.encodeToString(ServerEvent.serializer(), PushGradingEvent),
        ).jsonObject
        assertEquals("push_grading", encodedGrading.getValue("type").jsonPrimitive.content)
    }
}
