package persona.core.data

import java.time.Clock
import java.time.Instant
import java.time.ZoneOffset
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.JsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Hello
import persona.core.contracts.ServerEvent
import persona.core.contracts.TodoSendStateEvent
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.SocketHello
import persona.core.contracts.api.TodoAnswerDeliveryRecord
import persona.core.contracts.api.TodoAnswerDeliveryStatus

@OptIn(ExperimentalCoroutinesApi::class)
class TodoSendStateRepositoryTest {
    private val fixedClock = Clock.fixed(Instant.parse("2026-12-10T09:00:00Z"), ZoneOffset.UTC)

    @Test fun repositorySettlesPendingOpsOnlyOnTrustedSocketGenerationAndEmitsOnce() = runTest {
        val dispatcher = StandardTestDispatcher(testScheduler)
        val scope = TestScope(dispatcher)
        val events = MutableSharedFlow<ServerEvent>(extraBufferCapacity = 16)
        val currentHello = MutableStateFlow<SocketHello?>(SocketHello(1L, Hello(hubId = "hub", todoSendState = 1)))
        val connection = object : HubConnection {
            override val state = MutableStateFlow<ConnectionState>(ConnectionState.Online)
            override val currentHello = currentHello
            override val events = events
            override fun reconnect() = Unit
            override fun send(message: JsonObject) = true
        }
        val repo = TodoSendStateRepository(connection, scope, clock = fixedClock)
        val settled = mutableListOf<TodoAnswerDeliveryRecord>()
        val collectJob = scope.launch { repo.settlements.collect { settled += it } }
        scope.advanceUntilIdle()

        repo.trackPending("todo-1", "r1", "OP-DELIVER", "Ryokan Hanami", "ref-1")
        repo.trackPending("todo-2", "r2", "OP-REFUSE", "Kaede", "ref-2")

        // Unknown does not settle either op.
        events.tryEmit(TodoSendStateEvent("todo-1", "op-deliver", "unknown", "2026-12-10T09:00:01Z", socketGeneration = 1L))
        events.tryEmit(TodoSendStateEvent("todo-2", "op-refuse", "processing", "2026-12-10T09:00:01Z", socketGeneration = 1L))
        scope.advanceUntilIdle()
        assertTrue(settled.isEmpty())
        assertEquals(TodoAnswerDeliveryStatus.Pending, repo.deliveryFor("todo-1", "r1")?.status)
        assertEquals(TodoAnswerDeliveryStatus.Pending, repo.deliveryFor("todo-2", "r2")?.status)

        // Settled delivered + failed emit once.
        events.tryEmit(TodoSendStateEvent("todo-1", "op-deliver", "delivered", "2026-12-10T09:00:03Z", socketGeneration = 1L))
        events.tryEmit(TodoSendStateEvent("todo-1", "op-deliver", "failed", "2026-12-10T09:00:04Z", socketGeneration = 1L))
        events.tryEmit(TodoSendStateEvent("todo-2", "op-refuse", "failed", "2026-12-10T09:00:05Z", socketGeneration = 1L))
        scope.advanceUntilIdle()

        assertEquals(2, settled.size)
        assertEquals(TodoAnswerDeliveryStatus.Delivered, repo.deliveryFor("todo-1", "r1")?.status)
        assertEquals(TodoAnswerDeliveryStatus.RecordedRefused, repo.deliveryFor("todo-2", "r2")?.status)

        // Reconnect to legacy hub without todo_send_state: 1 does not trust events.
        currentHello.value = SocketHello(2L, Hello(hubId = "hub", features = listOf("todo_send_state")))
        repo.trackPending("todo-3", "r3", "op-legacy", "Option A")
        events.tryEmit(TodoSendStateEvent("todo-3", "op-legacy", "delivered", "2026-12-10T09:00:06Z", socketGeneration = 2L))
        scope.advanceUntilIdle()
        assertEquals(2, settled.size)
        assertEquals(TodoAnswerDeliveryStatus.Pending, repo.deliveryFor("todo-3", "r3")?.status)

        collectJob.cancel()
    }
}
