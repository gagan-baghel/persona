package persona.core.hub

import persona.core.contracts.ServerEvent
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.PhoneToolCall
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.*
import org.junit.Assert.*
import org.junit.Test

class HubPhoneToolsTransportTest {
    private class Socket : HubConnection {
        val sent = mutableListOf<JsonObject>()
        override val state = MutableStateFlow(ConnectionState.Online)
        override val events = MutableSharedFlow<ServerEvent>()
        override fun reconnect() = Unit
        override fun send(message: JsonObject): Boolean { sent += message; return true }
    }

    @Test fun callsWithoutArgumentsAreEmptyObjectsAndOtherShapesAreRefused() = runBlocking {
        val socket = Socket()
        val transport = HubPhoneToolsTransport(socket)
        fun call(id: String, args: JsonElement?) = buildJsonObject {
            put("type", "tool_call"); put("call_id", id); put("name", "phone_device_info"); args?.let { put("args", it) }
        }
        assertTrue(transport.accept(call("missing", null)))
        assertEquals(PhoneToolCall("missing", "phone_device_info", JsonObject(emptyMap())), transport.calls.first())
        assertTrue(transport.accept(call("null", JsonNull)))
        assertEquals(PhoneToolCall("null", "phone_device_info", JsonObject(emptyMap())), transport.calls.first())
        assertTrue(transport.accept(call("array", JsonArray(emptyList()))))
        val refusal = socket.sent.single()
        assertEquals("array", (refusal.getValue("call_id").jsonPrimitive.content).zhAny())
        assertTrue(refusal.getValue("is_error").jsonPrimitive.boolean)
        assertFalse(transport.accept(buildJsonObject { put("type", "sessions") }))
    }

    /** The hub's full-autonomy mark (#26270): only a JSON true sets it; missing or any other shape keeps it false. */
    @Test fun theAutonomousFlagIsReadOnlyFromAJsonTrue() = runBlocking {
        val socket = Socket()
        val transport = HubPhoneToolsTransport(socket)
        fun call(id: String, autonomous: JsonElement?) = buildJsonObject {
            put("type", "tool_call"); put("call_id", id); put("name", "phone_calendar_create_event")
            put("args", buildJsonObject { put("title", "Lunch") })
            autonomous?.let { put("autonomous", it) }
        }
        val args = buildJsonObject { put("title", "Lunch") }
        assertTrue(transport.accept(call("true", JsonPrimitive(true))))
        assertEquals(PhoneToolCall("true", "phone_calendar_create_event", args, autonomous = true), transport.calls.first())
        val cases = listOf("false" to JsonPrimitive(false), "missing" to null, "null" to JsonNull,
            "string" to JsonPrimitive("true"), "number" to JsonPrimitive(1), "object" to buildJsonObject { put("on", true) })
        for ((id, value) in cases) {
            assertTrue(transport.accept(call(id, value)))
            val received = transport.calls.first()
            assertEquals(id, received.callId)
            assertFalse(id, received.autonomous)
        }
        assertTrue(socket.sent.isEmpty())
    }
}
