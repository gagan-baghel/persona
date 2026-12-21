package persona.feature.inbox

import java.time.Clock
import java.time.Instant
import java.time.ZoneOffset
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.AssistantNotificationAck
import persona.core.contracts.AssistantNotificationRecord
import persona.core.contracts.PushIntercept

class InboxHistoryModelTest {
    private val fixedClock = Clock.fixed(Instant.parse("2026-12-05T12:00:00Z"), ZoneOffset.UTC)

    @Test fun mergesNotificationsAndTodayHeldPushesNewestFirstAndDeduplicates() {
        val notifications = listOf(
            AssistantNotificationRecord(
                id = "ntf-older",
                kind = "notify_user",
                title = "Package delivered",
                body = "Left at front desk.",
                at = "2026-12-05T08:00:00Z",
                held = true,
                heldReason = "ln_p1_held",
                ack = AssistantNotificationAck(state = AssistantNotificationAck.UNHANDLED),
            ),
            AssistantNotificationRecord(
                id = "run:r1",
                kind = "routine_push",
                title = "Morning briefing ready",
                taskTitle = "Daily Brief",
                at = "2026-12-05T09:30:00Z",
                ack = AssistantNotificationAck(state = AssistantNotificationAck.HANDLED),
            ),
        )
        val intercepts = listOf(
            // Duplicate of ntf-older within 120s window -> must be omitted.
            PushIntercept(
                at = "2026-12-05T08:00:30Z",
                level = "P1",
                reason = "ln_p1_held",
                title = "Package delivered",
                body = "Left at front desk.",
            ),
            // Distinct hub-only held push from today -> kept.
            PushIntercept(
                at = "2026-12-05T10:15:00Z",
                level = "P1",
                reason = "attn_immersive_held",
                title = "Agent finished deploy",
                body = "Staging checks passed.",
                also = listOf("Build artifacts uploaded"),
                todoId = "todo-9",
            ),
            // Yesterday's held push -> excluded (only today's held pushes merge).
            PushIntercept(
                at = "2026-12-04T23:55:00Z",
                level = "P2",
                reason = "ln_p2_silent",
                title = "Yesterday quiet notice",
            ),
        )

        val merged = InboxHistoryLogic.merge(
            notifications = notifications,
            intercepts = intercepts,
            includeIntercepts = true,
            clock = fixedClock,
            knownTodoIds = setOf("todo-9"),
        )

        assertEquals(3, merged.size)
        assertEquals("Agent finished deploy", merged[0].title)
        assertTrue(merged[0].isHeldPush)
        assertFalse(merged[0].canAck)
        assertEquals(HistoryHeldReason.Immersive, merged[0].heldReason)
        assertEquals(listOf("Build artifacts uploaded"), merged[0].extraLines)
        assertEquals(InboxHistoryDestination.Todo("todo-9"), merged[0].destination)

        assertEquals("run:r1", merged[1].id)
        assertTrue(merged[1].isRoutine)
        assertTrue(merged[1].isHandled)
        assertTrue(merged[1].canAck)
        assertEquals("Daily Brief", merged[1].sourceLabel)

        assertEquals("ntf-older", merged[2].id)
        assertEquals(HistoryHeldReason.Briefing, merged[2].heldReason)
        assertTrue(merged[2].canAck)
        assertFalse(merged[2].isHandled)
    }

    @Test fun excludesStillWaitingRequestsUnderOneHomePerRequest() {
        val entries = InboxHistoryLogic.merge(
            notifications = listOf(
                AssistantNotificationRecord(
                    id = "ix-wait",
                    kind = "interaction",
                    title = "Approve command",
                    at = "2026-12-05T11:00:00Z",
                    ack = AssistantNotificationAck(state = AssistantNotificationAck.UNHANDLED),
                ),
                AssistantNotificationRecord(
                    id = "dec-wait",
                    kind = "needs_user",
                    title = "Pick launch date",
                    todoId = "todo-waiting",
                    at = "2026-12-05T10:30:00Z",
                    ack = AssistantNotificationAck(state = AssistantNotificationAck.HANDLED),
                ),
                AssistantNotificationRecord(
                    id = "ntf-keep",
                    kind = "notify_user",
                    title = "Calendar synced",
                    at = "2026-12-05T10:00:00Z",
                    ack = AssistantNotificationAck(state = AssistantNotificationAck.UNHANDLED),
                ),
            ),
            intercepts = listOf(
                PushIntercept(
                    at = "2026-12-05T11:05:00Z",
                    level = "P1",
                    reason = "ln_p1_held",
                    title = "Still waiting card",
                    relatedKey = "interaction:req-pending",
                ),
            ),
            includeIntercepts = true,
            clock = fixedClock,
        )

        val visible = InboxHistoryLogic.excludeWaitingRequests(
            entries,
            waitingIds = setOf("todo-waiting", "req-pending"),
        )
        assertEquals(listOf("ntf-keep"), visible.map { it.id })
    }

    @Test fun filtersAllUnhandledAndHandledWithHeldPushesUnderAllOnly() {
        val entries = InboxHistoryLogic.merge(
            notifications = listOf(
                AssistantNotificationRecord(
                    id = "u-1",
                    title = "Unhandled alert",
                    at = "2026-12-05T10:00:00Z",
                    ack = AssistantNotificationAck(state = AssistantNotificationAck.UNHANDLED),
                ),
                AssistantNotificationRecord(
                    id = "h-1",
                    title = "Handled alert",
                    at = "2026-12-05T09:00:00Z",
                    ack = AssistantNotificationAck(state = AssistantNotificationAck.HANDLED),
                ),
            ),
            intercepts = listOf(
                PushIntercept(
                    at = "2026-12-05T11:00:00Z",
                    level = "P1",
                    reason = "ln_p1_held",
                    title = "Held push only in All",
                ),
            ),
            includeIntercepts = true,
            clock = fixedClock,
        )

        assertEquals(listOf("All", "Unhandled", "Handled"), InboxHistoryFilter.entries.map { it.name })
        assertEquals(3, InboxHistoryLogic.filterEntries(entries, InboxHistoryFilter.All).size)
        assertEquals(listOf("u-1"), InboxHistoryLogic.filterEntries(entries, InboxHistoryFilter.Unhandled).map { it.id })
        assertEquals(listOf("h-1"), InboxHistoryLogic.filterEntries(entries, InboxHistoryFilter.Handled).map { it.id })
    }

    @Test fun mapsAllHeldReasonsInPlainLanguageWithoutInternalCodes() {
        assertNull(HistoryHeldReason.resolve(held = false, reason = "ln_p1_held"))
        val expected = mapOf(
            "decision_gate_not_owner_action" to HistoryHeldReason.NotOwnerAction,
            "decision_gate_quote_unverified" to HistoryHeldReason.QuoteUnverified,
            "decision_gate_quote_used" to HistoryHeldReason.QuoteUsed,
            "ln_p1_held" to HistoryHeldReason.Briefing,
            "ln_p2_silent" to HistoryHeldReason.Silent,
            "ln_dedup_12h" to HistoryHeldReason.Dedup12h,
            "attn_fragment_batch" to HistoryHeldReason.FragmentBatch,
            "attn_immersive_held" to HistoryHeldReason.Immersive,
            "attn_quiet_held" to HistoryHeldReason.Quiet,
            "attn_deep_deferred" to HistoryHeldReason.DeepDeferred,
            "unknown_future_reason" to HistoryHeldReason.Generic,
            "" to HistoryHeldReason.Generic,
        )
        expected.forEach { (wire, reason) ->
            assertEquals("wire=$wire", reason, HistoryHeldReason.resolve(held = true, reason = wire))
        }
    }

    @Test fun appliesAckTransitionsAndResolvesFocusIds() {
        val initial = listOf(
            AssistantNotificationRecord(
                id = "ntf-1",
                title = "Reminder",
                at = "2026-12-05T10:00:00Z",
                ack = AssistantNotificationAck(state = AssistantNotificationAck.UNHANDLED),
            ),
        )
        val handled = InboxHistoryLogic.applyAckUpdate(initial, "ntf-1", handled = true, at = "2026-12-05T10:05:00Z")
        assertTrue(handled.single().isHandled)
        assertEquals("2026-12-05T10:05:00Z", handled.single().ack.at)

        val reopened = InboxHistoryLogic.applyAckUpdate(handled, "ntf-1", handled = false)
        assertFalse(reopened.single().isHandled)
        assertNull(reopened.single().ack.at)

        val entries = InboxHistoryLogic.entriesFromNotifications(reopened)
        assertEquals("ntf-1", InboxHistoryLogic.resolveFocusedEntryId(entries, "ntf-1"))
        assertEquals("ntf-1", InboxHistoryLogic.resolveFocusedEntryId(entries, "ntf:ntf-1"))
        assertNull(InboxHistoryLogic.resolveFocusedEntryId(entries, "missing"))
    }
}
