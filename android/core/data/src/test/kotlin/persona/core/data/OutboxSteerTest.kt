package persona.core.data

import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import persona.core.contracts.HubScope
import persona.core.contracts.SessionKey
import persona.core.contracts.api.MessageRequest
import persona.core.contracts.api.MessageTransport
import persona.core.contracts.api.MessageTransportResult

@OptIn(ExperimentalCoroutinesApi::class)
class OutboxSteerTest {
    private val scope = HubScope("hub", "steer-test")
    private val session = SessionKey("machine", "session")

    private class RecordingTransport : MessageTransport {
        override val readyToSend = MutableStateFlow(true)
        override val supportsClientOps = false
        val requests = mutableListOf<MessageRequest>()
        override suspend fun send(request: MessageRequest): MessageTransportResult {
            requests += request
            return MessageTransportResult.Accepted
        }
    }

    @Test fun forwardsExplicitSteerTrueFalseAndNullPerMessage() = runTest {
        val transport = RecordingTransport()
        val sender = OutboxMessageSender(scope, MemoryOutboxStore(), transport, backgroundScope)

        sender.send(session, "steer me", "m1", null, null, null, null, emptyList(), steer = true)
        sender.send(session, "queue me", "m2", null, null, null, null, emptyList(), steer = false)
        sender.send(session, "default me", "m3", null, null, null, null, emptyList(), steer = null)
        runCurrent()

        assertEquals(3, transport.requests.size)
        assertEquals(true, transport.requests[0].steer)
        assertEquals(false, transport.requests[1].steer)
        assertNull(transport.requests[2].steer)
        sender.close()
    }

    @Test fun explicitQueueAndSteerSurviveAFreshSenderOverTheSameStore() = runTest {
        val store = MemoryOutboxStore()
        val offline = RecordingTransport().apply { readyToSend.value = false }
        val first = OutboxMessageSender(scope, store, offline, backgroundScope)

        first.send(session, "queue offline", "m-queue", null, null, null, null, emptyList(), steer = false)
        first.send(session, "steer offline", "m-steer", null, null, null, null, emptyList(), steer = true)
        first.send(session, "legacy offline", "m-null", null, null, null, null, emptyList(), steer = null)
        runCurrent()
        assertEquals(0, offline.requests.size)
        first.close()

        val online = RecordingTransport().apply { readyToSend.value = true }
        val restarted = OutboxMessageSender(scope, store, online, backgroundScope)
        runCurrent()

        assertEquals(3, online.requests.size)
        assertEquals(false, online.requests[0].steer)
        assertEquals(true, online.requests[1].steer)
        assertNull(online.requests[2].steer)
        restarted.close()
    }
}
