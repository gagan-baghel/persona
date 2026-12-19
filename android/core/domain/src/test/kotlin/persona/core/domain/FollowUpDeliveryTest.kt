package persona.core.domain

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.HeldAgentMessage
import persona.core.contracts.PendingSwitch
import persona.core.contracts.Session
import persona.core.contracts.SessionCapabilities
import persona.core.contracts.SessionCompaction
import persona.core.contracts.UndeliveredReason

class FollowUpDeliveryTest {
    private fun workingSession(
        assistant: Boolean = false,
        agent: String? = "claude",
        sourceKind: String? = null,
        spaceKind: String? = null,
        capabilities: SessionCapabilities? = null,
        status: String = "working",
        state: String? = "working",
        queued: List<String>? = null,
        queuedRelayed: Int? = null,
        pendingInteractions: Int = 0,
        pendingSwitch: PendingSwitch? = null,
        bypassPending: Boolean = false,
        compaction: SessionCompaction? = null,
        backgroundWorking: Boolean? = null,
        backgroundWaiting: Boolean = false,
        guest: Boolean = false,
        origin: String? = null,
        launcher: String? = null,
        model: String? = null,
        undelivered: List<HeldAgentMessage>? = null,
    ) = Session(
        machineId = "box",
        sessionId = "s1",
        status = status,
        state = state,
        agent = agent,
        sourceKind = sourceKind,
        spaceKind = spaceKind,
        capabilities = capabilities,
        assistant = assistant,
        queued = queued,
        queuedRelayed = queuedRelayed,
        pendingInteractions = pendingInteractions,
        pendingSwitch = pendingSwitch,
        bypassPending = bypassPending,
        compaction = compaction,
        backgroundWorking = backgroundWorking,
        backgroundWaiting = backgroundWaiting,
        guest = guest,
        origin = origin,
        launcher = launcher,
        model = model,
        undelivered = undelivered,
    )

    @Test fun defaultQueueAndSteerForAssistantAndCodingAgents() {
        val assistantSession = workingSession(assistant = true, agent = "claude")
        val queueOpts = FollowUpDeliveryOptions(assistant = true, interject = false, interjectAvailable = true)
        assertEquals(FollowUpDeliveryMode.Queue, FollowUpDelivery.deliveryMode(assistantSession, queueOpts))
        assertEquals(FollowUpSendPlan(queueing = true, steer = false), FollowUpDelivery.sendPlan(assistantSession, queueOpts))
        assertTrue(FollowUpDelivery.showsModeToggle(assistantSession, queueOpts))

        val steerOpts = FollowUpDeliveryOptions(assistant = true, interject = true, interjectAvailable = true)
        assertEquals(FollowUpDeliveryMode.Immediate, FollowUpDelivery.deliveryMode(assistantSession, steerOpts))
        assertEquals(FollowUpSendPlan(queueing = false, steer = true), FollowUpDelivery.sendPlan(assistantSession, steerOpts))
        assertTrue(FollowUpDelivery.showsModeToggle(assistantSession, steerOpts))

        // Coding Agents across Claude, Codex app-server, Antigravity, and capability-declaring runtimes
        val agents = listOf(
            workingSession(assistant = false, agent = "claude"),
            workingSession(assistant = false, agent = "codex", spaceKind = "codex_app"),
            workingSession(assistant = false, agent = "agy"),
            workingSession(
                assistant = false,
                agent = "cursor",
                sourceKind = "runtime",
                capabilities = SessionCapabilities(read = true, send = true, queueSendNow = true),
            ),
        )
        for (agent in agents) {
            val agentQueue = FollowUpDeliveryOptions(assistant = false, interject = false, interjectAvailable = true)
            assertEquals(FollowUpDeliveryMode.Queue, FollowUpDelivery.deliveryMode(agent, agentQueue))
            assertEquals(FollowUpSendPlan(queueing = true, steer = false), FollowUpDelivery.sendPlan(agent, agentQueue))
            assertTrue(FollowUpDelivery.showsModeToggle(agent, agentQueue))

            val agentSteer = FollowUpDeliveryOptions(assistant = false, interject = true, interjectAvailable = true)
            assertEquals(FollowUpDeliveryMode.Immediate, FollowUpDelivery.deliveryMode(agent, agentSteer))
            assertEquals(FollowUpSendPlan(queueing = false, steer = true), FollowUpDelivery.sendPlan(agent, agentSteer))
            assertTrue(FollowUpDelivery.showsModeToggle(agent, agentSteer))
        }
    }

    @Test fun strictSafetyGuardsForceQueueAndNeverSendSteerTrue() {
        val guardedCases = listOf(
            "needs_you" to (workingSession(state = "needs_you", status = "blocked") to FollowUpDeliveryOptions(assistant = false, interject = true)),
            "blocked status" to (workingSession(state = "working", status = "blocked") to FollowUpDeliveryOptions(assistant = false, interject = true)),
            "cardWaits" to (workingSession() to FollowUpDeliveryOptions(assistant = true, interject = true, cardWaits = true)),
            "pending_interactions" to (workingSession(pendingInteractions = 1) to FollowUpDeliveryOptions(assistant = false, interject = true)),
            "pending_switch" to (workingSession(pendingSwitch = PendingSwitch(launcher = "codex")) to FollowUpDeliveryOptions(assistant = false, interject = true)),
            "bypass_pending" to (workingSession(bypassPending = true) to FollowUpDeliveryOptions(assistant = false, interject = true)),
            "heldBackground" to (workingSession() to FollowUpDeliveryOptions(assistant = true, interject = true, heldBackground = true)),
            "compaction running" to (workingSession(compaction = SessionCompaction(state = "running")) to FollowUpDeliveryOptions(assistant = true, interject = true)),
        )
        for ((name, pair) in guardedCases) {
            val (session, opts) = pair
            assertTrue("$name should be safety guarded", FollowUpDelivery.isSafetyGuarded(session, opts.heldBackground, opts.cardWaits))
            assertFalse("$name must not allow steering", FollowUpDelivery.canSteer(session, opts))
            assertEquals("$name must predict Queue", FollowUpDeliveryMode.Queue, FollowUpDelivery.deliveryMode(session, opts))
            val plan = FollowUpDelivery.sendPlan(session, opts, override = FollowUpOverride.Immediate)
            assertTrue("$name must stay queued", plan.queueing)
            assertNull("$name must never send steer: true", plan.steer)
            assertFalse("$name must hide composer toggle", FollowUpDelivery.showsModeToggle(session, opts))
        }
    }

    @Test fun idleBackgroundOnlyNativeQueueAndOlderHubsHideToggleAndOmitSteer() {
        val idle = workingSession(status = "idle", state = "idle")
        val opts = FollowUpDeliveryOptions(assistant = false, interject = true, interjectAvailable = true)
        assertFalse(FollowUpDelivery.showsModeToggle(idle, opts))
        assertEquals(FollowUpSendPlan(queueing = false, steer = null), FollowUpDelivery.sendPlan(idle, opts))

        val bgOnly = workingSession(backgroundWorking = true)
        assertFalse(FollowUpDelivery.showsModeToggle(bgOnly, opts))
        assertEquals(FollowUpSendPlan(queueing = false, steer = null), FollowUpDelivery.sendPlan(bgOnly, opts))

        val withOwnQueue = workingSession(queued = listOf("first"), queuedRelayed = 0)
        assertFalse(FollowUpDelivery.canSteer(withOwnQueue, opts))
        assertFalse(FollowUpDelivery.showsModeToggle(withOwnQueue, opts))
        assertEquals(FollowUpSendPlan(queueing = true, steer = null), FollowUpDelivery.sendPlan(withOwnQueue, opts))

        // Relayed-only queue does not block steering own follow-ups.
        val relayedOnly = workingSession(assistant = true, queued = listOf("relayed"), queuedRelayed = 1)
        val assistantSteer = FollowUpDeliveryOptions(assistant = true, interject = true, interjectAvailable = true)
        assertTrue(FollowUpDelivery.canSteer(relayedOnly, assistantSteer))
        assertEquals(FollowUpSendPlan(queueing = false, steer = true), FollowUpDelivery.sendPlan(relayedOnly, assistantSteer))

        // Older hub omitting interject_background hides toggle and omits steer wire field.
        val olderHubOpts = FollowUpDeliveryOptions(assistant = true, interject = false, interjectAvailable = false)
        val busyAssistant = workingSession(assistant = true)
        assertFalse(FollowUpDelivery.showsModeToggle(busyAssistant, olderHubOpts))
        assertEquals(FollowUpSendPlan(queueing = true, steer = null), FollowUpDelivery.sendPlan(busyAssistant, olderHubOpts))

        // Direct unqueued Codex peer (no space_kind=codex_app, no queue caps) hides toggle and omits steer when Queue.
        val directCodex = workingSession(assistant = false, agent = "codex", sourceKind = "codex_cli")
        val codexQueue = FollowUpDeliveryOptions(assistant = false, interject = false, interjectAvailable = true)
        assertFalse(FollowUpDelivery.agentQueuesFollowUp(directCodex))
        assertFalse(FollowUpDelivery.showsModeToggle(directCodex, codexQueue))
        assertEquals(FollowUpSendPlan(queueing = false, steer = null), FollowUpDelivery.sendPlan(directCodex, codexQueue))
    }

    @Test fun assistantTurnOptionChangesGuestInboxAndControlCommandsStayQueuedOrOmitSteer() {
        val busyAssistant = workingSession(assistant = true, launcher = "claude", model = "claude-sonnet")
        val switchingModel = FollowUpDeliveryOptions(
            assistant = true,
            interject = true,
            interjectAvailable = true,
            next = FollowUpTurnOptions(model = "claude-opus"),
        )
        assertFalse(FollowUpDelivery.canSteer(busyAssistant, switchingModel))
        assertEquals(FollowUpSendPlan(queueing = true, steer = null), FollowUpDelivery.sendPlan(busyAssistant, switchingModel))

        val guest = workingSession(assistant = true, guest = true)
        val steerOpts = FollowUpDeliveryOptions(assistant = true, interject = true, interjectAvailable = true)
        assertFalse(FollowUpDelivery.canSteer(guest, steerOpts))

        val inbox = workingSession(assistant = true, origin = "inbox")
        assertFalse(FollowUpDelivery.canSteer(inbox, steerOpts))

        // Control commands / edits always omit steer.
        assertEquals(
            FollowUpSendPlan(queueing = false, steer = null),
            FollowUpDelivery.sendPlan(busyAssistant, steerOpts, controlOrEdit = true),
        )
    }

    @Test fun expiredReceiptsOnlyIdleRowIsNotSafetyGuarded() {
        val expiredOnly = workingSession(
            status = "idle",
            state = "needs_you",
            undelivered = listOf(HeldAgentMessage(id = "u1", state = "failed", reason = UndeliveredReason.RECEIPT_EXPIRED)),
        )
        assertFalse(FollowUpDelivery.isSafetyGuarded(expiredOnly))
        assertEquals(
            FollowUpDeliveryMode.Send,
            FollowUpDelivery.deliveryMode(expiredOnly, FollowUpDeliveryOptions(assistant = true, interject = false)),
        )
    }
}
