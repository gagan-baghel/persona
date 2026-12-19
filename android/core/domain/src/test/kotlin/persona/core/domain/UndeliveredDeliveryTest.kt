package persona.core.domain

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.BlockingBackgroundTask
import persona.core.contracts.UndeliveredBlocker
import persona.core.contracts.UndeliveredMessage
import persona.core.contracts.UndeliveredReason
import java.time.Instant

class UndeliveredDeliveryTest {
    @Test fun summaryIgnoresLegacyKeptAndHeldMessagesWithoutReason() {
        val legacy = listOf(
            UndeliveredMessage("k1", "kept", state = "waiting", error = "offline"),
            UndeliveredMessage("h1", "held", state = "waiting", computer = "Studio Mac"),
        )
        val summary = deliverySummary(legacy)
        assertFalse(summary.hasAny)
        assertNull(summary.head)
        assertEquals(0, summary.waiting)
        assertTrue(summary.expired.isEmpty())
        assertNull(summary.backgroundBlocked)
    }

    @Test fun summaryTracksHeadWaitingAndExpiredInputs() {
        val awaiting = UndeliveredMessage("m1", "first", state = "waiting", reason = UndeliveredReason.AWAITING_RECEIPT, behind = 2)
        val behind = UndeliveredMessage("m2", "second", state = "waiting", reason = UndeliveredReason.BEHIND_UNCONFIRMED, ahead = 1, blockedBy = "m1")
        val queued = UndeliveredMessage("m3", "third", state = "waiting", reason = UndeliveredReason.QUEUED, ahead = 2)
        val expired = UndeliveredMessage("m0", "old", state = "failed", reason = UndeliveredReason.RECEIPT_EXPIRED)
        val legacy = UndeliveredMessage("k1", "kept", state = "waiting")

        val summary = deliverySummary(listOf(legacy, expired, awaiting, behind, queued))
        assertTrue(summary.hasAny)
        assertEquals(awaiting, summary.head)
        assertEquals(3, summary.waiting)
        assertEquals(listOf(expired), summary.expired)
        assertNull(summary.backgroundBlocked)
    }

    @Test fun summaryTracksFirstWaitingBackgroundBlockedMessageAndIgnoresFailed() {
        val failedBlocked = UndeliveredMessage(
            id = "bg-failed",
            text = "gave up",
            state = "failed",
            blocker = UndeliveredBlocker.BACKGROUND_TASKS,
        )
        val firstBlocked = UndeliveredMessage(
            id = "bg-1",
            text = "check status",
            state = "waiting",
            queued = true,
            blocker = UndeliveredBlocker.BACKGROUND_TASKS,
            backgroundTasks = listOf(BlockingBackgroundTask("sleep 4200")),
            backgroundTasksCount = 1,
            error = "Waiting for 1 background task: sleep 4200",
        )
        val secondBlocked = firstBlocked.copy(id = "bg-2", text = "second")

        assertFalse(deliverySummary(listOf(failedBlocked)).hasAny)
        assertNull(deliverySummary(listOf(failedBlocked)).backgroundBlocked)

        val summary = deliverySummary(listOf(failedBlocked, firstBlocked, secondBlocked))
        assertTrue(summary.hasAny)
        assertNull(summary.head)
        assertEquals(0, summary.waiting)
        assertTrue(summary.expired.isEmpty())
        assertEquals(firstBlocked, summary.backgroundBlocked)
    }

    @Test fun secondsLeftCeilsPositiveAndClampsPastDeadlinesToZero() {
        val deadline = "2026-11-28T10:02:30Z"
        val at = Instant.parse(deadline).toEpochMilli()
        assertEquals(15, deliverySecondsLeft(deadline, at - 14_001L))
        assertEquals(14, deliverySecondsLeft(deadline, at - 14_000L))
        assertEquals(1, deliverySecondsLeft(deadline, at - 1L))
        assertEquals(0, deliverySecondsLeft(deadline, at))
        assertEquals(0, deliverySecondsLeft(deadline, at + 5_000L))
        assertNull(deliverySecondsLeft(null, at))
        assertNull(deliverySecondsLeft("", at))
        assertNull(deliverySecondsLeft("not-a-timestamp", at))
    }
}
