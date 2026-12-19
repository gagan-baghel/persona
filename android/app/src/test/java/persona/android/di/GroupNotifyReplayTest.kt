package persona.android.di

import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.serialization.json.JsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.NotifyEvent
import persona.core.contracts.ServerEvent
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection

class GroupNotifyReplayTest {
    @Test fun sessionlessAlertIsAcknowledgedOnItsOriginatingGroup() {
        val ack = mutableListOf<JsonObject>()
        val origin = object : HubConnection {
            override val events = MutableSharedFlow<ServerEvent>()
            override val state = MutableStateFlow(ConnectionState.Online)
            override fun reconnect() = Unit
            override fun send(message: JsonObject) = ack.add(message)
        }
        val group = "g1234abcd"
        val event = NotifyEvent("alert", "", "", id = "replace", deliveryId = "delivery")
        val translated = GroupNames(group).event(event) as NotifyEvent
        assertEquals("", translated.machineId)
        val id = requireNotNull(translated.deliveryId)
        assertFalse(acknowledgeGroupNotify(id) { null })
        assertTrue(acknowledgeGroupNotify(id) { namespace -> origin.takeIf { namespace == group } })
        assertEquals("""{"type":"notify_ack","delivery_id":"delivery"}""", ack.single().toString())
    }
}
