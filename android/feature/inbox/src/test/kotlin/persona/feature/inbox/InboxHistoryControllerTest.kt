package persona.feature.inbox

import java.io.IOException
import java.time.Clock
import java.time.Instant
import java.time.ZoneOffset
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.AssistantNotificationAck
import persona.core.contracts.AssistantNotificationRecord
import persona.core.contracts.AssistantNotificationsResponse
import persona.core.contracts.PushInterceptsResponse
import persona.core.contracts.api.InboxHistoryApi
import persona.core.contracts.api.InboxHistoryFetchResult

@OptIn(ExperimentalCoroutinesApi::class)
class InboxHistoryControllerTest {
    private val fixedClock = Clock.fixed(Instant.parse("2026-12-05T12:00:00Z"), ZoneOffset.UTC)

    @Test fun failedConcurrentAckRevertsOnlyFailedEntryWithoutClobberingSibling() = runTest {
        val recA = AssistantNotificationRecord(
            id = "ntf-a",
            title = "First alert",
            at = "2026-12-05T11:30:00Z",
            ack = AssistantNotificationAck(state = AssistantNotificationAck.UNHANDLED),
        )
        val recB = AssistantNotificationRecord(
            id = "ntf-b",
            title = "Second alert",
            at = "2026-12-05T11:00:00Z",
            ack = AssistantNotificationAck(state = AssistantNotificationAck.UNHANDLED),
        )
        val deferredA = CompletableDeferred<AssistantNotificationRecord>()
        val deferredB = CompletableDeferred<AssistantNotificationRecord>()
        val api = ControlledHistoryApi(
            initialRecords = listOf(recA, recB),
            ackHandler = { id, _ ->
                when (id) {
                    "ntf-a" -> deferredA.await()
                    "ntf-b" -> deferredB.await()
                    else -> error("unexpected id $id")
                }
            },
        )

        val controller = InboxHistoryController(api = api, scope = this, clock = fixedClock)
        controller.loadIfNeeded()
        advanceUntilIdle()

        val entryA = controller.entries.first { it.id == "ntf-a" }
        val entryB = controller.entries.first { it.id == "ntf-b" }

        // Trigger both toggles concurrently.
        controller.toggleAck(entryA)
        controller.toggleAck(entryB)
        assertTrue(controller.entries.first { it.id == "ntf-a" }.isHandled)
        assertTrue(controller.entries.first { it.id == "ntf-b" }.isHandled)

        // Second notification succeeds on the hub first.
        deferredB.complete(
            recB.copy(ack = AssistantNotificationAck(state = AssistantNotificationAck.HANDLED, at = "2026-12-05T12:00:05Z")),
        )
        advanceUntilIdle()
        assertTrue(controller.entries.first { it.id == "ntf-b" }.isHandled)

        // First notification fails: only ntf-a rolls back; ntf-b stays handled with server ack timestamp.
        deferredA.completeExceptionally(IOException("network down"))
        advanceUntilIdle()

        val afterA = controller.entries.first { it.id == "ntf-a" }
        val afterB = controller.entries.first { it.id == "ntf-b" }
        assertFalse(afterA.isHandled)
        assertNull(afterA.record?.ack?.at)
        assertTrue(afterB.isHandled)
        assertEquals("2026-12-05T12:00:05Z", afterB.record?.ack?.at)
        assertTrue(controller.ackError)
        assertTrue(controller.busyIds.isEmpty())
    }

    @Test fun failedAckAfterInFlightRefreshPreservesNewlyFetchedRecordsAndRestoresPriorAck() = runTest {
        val originalHandledAt = "2026-12-05T10:15:00Z"
        val recA = AssistantNotificationRecord(
            id = "ntf-a",
            title = "Handled briefing",
            at = "2026-12-05T10:00:00Z",
            ack = AssistantNotificationAck(state = AssistantNotificationAck.HANDLED, at = originalHandledAt),
        )
        val recNew = AssistantNotificationRecord(
            id = "ntf-new",
            title = "Fresh alert from websocket refresh",
            at = "2026-12-05T11:55:00Z",
            ack = AssistantNotificationAck(state = AssistantNotificationAck.UNHANDLED),
        )
        val ackDeferred = CompletableDeferred<AssistantNotificationRecord>()
        val api = ControlledHistoryApi(
            initialRecords = listOf(recA),
            ackHandler = { _, _ -> ackDeferred.await() },
        )

        val controller = InboxHistoryController(api = api, scope = this, clock = fixedClock)
        controller.loadIfNeeded()
        advanceUntilIdle()

        // User taps Reopen on ntf-a (handled -> unhandled optimistically).
        controller.toggleAck(controller.entries.first { it.id == "ntf-a" })
        assertFalse(controller.entries.first { it.id == "ntf-a" }.isHandled)

        // While Reopen is in flight, a WebSocket refresh fetches a new record ntf-new.
        api.records = listOf(recNew, recA)
        controller.refresh(pull = false)
        advanceUntilIdle()
        assertEquals(listOf("ntf-new", "ntf-a"), controller.entries.map { it.id })

        // Reopen then fails: ntf-new must remain in the list and ntf-a must retain its prior handled ack.
        ackDeferred.completeExceptionally(IOException("timeout"))
        advanceUntilIdle()

        assertEquals(listOf("ntf-new", "ntf-a"), controller.entries.map { it.id })
        val afterA = controller.entries.first { it.id == "ntf-a" }
        assertTrue(afterA.isHandled)
        assertEquals(originalHandledAt, afterA.record?.ack?.at)
        assertFalse(controller.entries.first { it.id == "ntf-new" }.isHandled)
        assertTrue(controller.ackError)
        assertTrue(controller.busyIds.isEmpty())
    }

    private class ControlledHistoryApi(
        initialRecords: List<AssistantNotificationRecord>,
        private val ackHandler: suspend (String, Boolean) -> AssistantNotificationRecord,
    ) : InboxHistoryApi {
        var records: List<AssistantNotificationRecord> = initialRecords

        override suspend fun notifications(
            limit: Int,
            manager: String?,
        ): InboxHistoryFetchResult<AssistantNotificationsResponse> =
            InboxHistoryFetchResult.Ok(AssistantNotificationsResponse(notifications = records))

        override suspend fun setNotificationAck(
            id: String,
            handled: Boolean,
            manager: String?,
        ): AssistantNotificationRecord = ackHandler(id, handled)

        override suspend fun pushGradingEnabled(): Boolean? = false

        override suspend fun heldPushes(): PushInterceptsResponse? = null
    }
}
