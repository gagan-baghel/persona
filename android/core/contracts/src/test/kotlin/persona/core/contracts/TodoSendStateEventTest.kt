package persona.core.contracts

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import persona.core.contracts.api.CoreTaskAcceptance
import persona.core.contracts.api.TaskAnswerDelivery

class TodoSendStateEventTest {
    private fun frame(state: String, at: String = "2026-12-10T09:00:00.123456789Z") =
        """{"type":"todo_send_state","todo_id":"todo_kyoto","client_op_id":"op-uuid-1","state":"$state","at":"$at"}"""

    @Test fun todoSendStateEventsDecodeAndRoundTripWithNanosecondTime() {
        for (state in listOf("processing", "delivered", "failed", "unknown")) {
            val event = ServerEvent.decode(frame(state)) as TodoSendStateEvent
            assertEquals("todo_kyoto", event.todoId)
            assertEquals("op-uuid-1", event.clientOpId)
            assertEquals(state, event.state)
            assertEquals("2026-12-10T09:00:00.123456789Z", event.at)
            assertEquals(event, ServerEvent.decode(JsonCodec.encodeToString<ServerEvent>(event)))
        }
    }

    @Test fun helloCarriesTodoSendStateVersionAndWireFramesCannotSupplySocketIdentity() {
        val hello = ServerEvent.decode("""{"type":"hello","todo_send_state":1,"features":["todo_send_state"]}""") as Hello
        assertEquals(1, hello.todoSendState)
        val old = ServerEvent.decode("""{"type":"hello","features":["todo_send_state"]}""") as Hello
        assertNull(old.todoSendState)
        val forged = ServerEvent.decode(frame("delivered").dropLast(1) + ",\"socketGeneration\":99}") as TodoSendStateEvent
        assertNull(forged.socketGeneration)
        val roundTripped = ServerEvent.decode(JsonCodec.encodeToString<ServerEvent>(forged.copy(socketGeneration = 99))) as TodoSendStateEvent
        assertNull(roundTripped.socketGeneration)
    }

    @Test fun malformedOrUnknownTodoSendStateFramesNeverEnterTheStream() {
        assertNull(ServerEvent.decode(frame("kept")))
        assertNull(ServerEvent.decode(frame("pending")))
        assertNull(ServerEvent.decode(frame("processing", "not-a-timestamp")))
        assertNull(ServerEvent.decode(frame("delivered").replace("\"op-uuid-1\"", "\"\"")))
        assertNull(ServerEvent.decode(frame("delivered").replace("\"todo_kyoto\"", "\"\"")))
    }

    @Test fun coreTaskAcceptanceDecodesPendingDeliveryRefAndLegacyMissingFields() {
        val pending = JsonCodec.decodeFromString<CoreTaskAcceptance>(
            """{"ok":true,"delivered":"pending","delivery_ref":"todo_kyoto@ref1"}""",
        )
        assertEquals(CoreTaskAcceptance.Delivery.Pending, pending.delivered)
        assertEquals(TaskAnswerDelivery.Pending, pending.toTaskAnswerDelivery())
        assertEquals("todo_kyoto@ref1", pending.deliveryRef)

        val supervisor = JsonCodec.decodeFromString<CoreTaskAcceptance>(
            """{"ok":true,"delivered":"none","reason":"No running Agent"}""",
        )
        assertEquals(CoreTaskAcceptance.Delivery.None, supervisor.delivered)
        assertEquals(TaskAnswerDelivery.RecordedForSupervisor, supervisor.toTaskAnswerDelivery())
        assertNull(supervisor.deliveryRef)

        val legacy = JsonCodec.decodeFromString<CoreTaskAcceptance>("""{"ok":true}""")
        assertNull(legacy.delivered)
        assertEquals(TaskAnswerDelivery.Delivered, legacy.toTaskAnswerDelivery())
    }
}
