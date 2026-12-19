package persona.core.domain.rewind

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.HeldAgentMessage
import persona.core.contracts.Item
import persona.core.contracts.JsonCodec
import persona.core.contracts.Session
import persona.core.contracts.SessionCapabilities
import persona.core.contracts.SessionCompaction
import persona.core.contracts.api.DeliveryState
import persona.core.contracts.api.RewindReason
import persona.core.contracts.api.RewindTarget
import persona.core.contracts.generated.AgentPhase
import persona.core.contracts.generated.AgentView
import persona.core.contracts.generated.ReasonNotRunning

/** "Rewind to here" and in-place edit target / session rules (web lib/rewind.test.ts, #18238). */
class RewindTest {
    private fun user(id: String, text: String?, kind: String = "text") = Item(id, role = "user", kind = kind, text = text)

    private val assistant = Session(
        "m", "s", status = "offline", assistant = true,
        view = AgentView(AgentPhase.Idle, ReasonNotRunning(), rank = 42),
        capabilities = SessionCapabilities(read = true, send = true, rewind = true, rewindCode = true, editInPlace = true),
    )

    @Test fun assistantCanEditAndRewindWhileAtRest() {
        val message = user("u#0", "Draft a reply")
        for (session in listOf(
            assistant,
            assistant.copy(view = null),
            assistant.copy(view = null, status = "idle", state = "idle"),
            assistant.copy(view = null, status = "done", state = "unread"),
            assistant.copy(view = null, status = "done", state = null),
        )) {
            assertNull(Rewind.block(session, busy = false))
            assertFalse(Rewind.restoresCode(session))
            val eligibility = Rewind.eligibility(session, message)
            assertTrue(eligibility.canEditInPlace)
            assertTrue(eligibility.canRewind)
            assertFalse(eligibility.canRewindCode)
            assertNull(eligibility.blockReason)
            assertEquals(RewindConfirmNotice.AssistantBaseline, eligibility.confirmNotice)
        }
    }

    @Test fun bothActionsUseTheSameTransientPriority() {
        val message = user("u#0", "Draft a reply")
        fun assertBlocked(reason: EditBlockReason, session: Session, sending: Boolean = false) {
            assertEquals(reason.name, Rewind.block(session, busy = sending)?.name)
            val eligibility = Rewind.eligibility(session, message, localSending = sending)
            assertEquals(EditActionLabel.Edit, eligibility.actionLabel)
            assertTrue(eligibility.isEditDisabled)
            assertFalse(eligibility.canRewind)
            assertEquals(reason, eligibility.blockReason)
        }

        val waiting = assistant.copy(undelivered = listOf(HeldAgentMessage("next")))
        val working = waiting.copy(view = null, state = "working")
        val compacting = waiting.copy(compaction = SessionCompaction(state = "running"))
        val needsYou = compacting.copy(view = null, state = "needs_you")
        val switching = needsYou.copy(undelivered = listOf(HeldAgentMessage("next", reason = "switch_pending")))
        assertBlocked(EditBlockReason.Queued, waiting)
        assertBlocked(EditBlockReason.Queued, assistant.copy(queued = listOf("mine", "relayed"), queuedRelayed = 1))
        assertBlocked(EditBlockReason.Working, waiting, sending = true)
        assertBlocked(EditBlockReason.Working, working)
        assertBlocked(EditBlockReason.Working, waiting.copy(starting = true))
        assertBlocked(EditBlockReason.Working, compacting)
        assertBlocked(EditBlockReason.NeedsYou, needsYou)
        assertBlocked(EditBlockReason.NeedsYou, compacting.copy(pendingInteractions = 1))
        assertBlocked(EditBlockReason.Switching, switching)
        assertBlocked(EditBlockReason.Offline, compacting.copy(assistant = false))
        assertBlocked(EditBlockReason.Offline, switching.copy(assistant = false, starting = true))
    }

    @Test fun liveRowsUseSwitchingAndPendingInputFromTheWire() {
        val message = user("u#0", "Draft a reply")
        for ((flags, reason) in listOf(
            "\"pending_input\":true" to EditBlockReason.Queued,
            "\"switching\":true,\"pending_input\":true" to EditBlockReason.Switching,
        )) {
            val session = JsonCodec.decodeFromString<Session>(
                """{"machine_id":"m","session_id":"s","assistant":true,"state":"offline","capabilities":{"send":true,"rewind":true},$flags}""",
            )
            assertEquals(reason.name, Rewind.block(session, busy = false)?.name)
            assertEquals(reason, Rewind.eligibility(session, message).blockReason)
        }
    }

    @Test fun relayedAndFailedMessagesDoNotHoldEitherAction() {
        val session = assistant.copy(
            view = null, state = "idle",
            queued = listOf("relayed"), queuedRelayed = 1,
            undelivered = listOf(HeldAgentMessage("failed", state = "failed", reason = "switch_pending")),
        )
        assertNull(Rewind.block(session, busy = false))
        val eligibility = Rewind.eligibility(session, user("u#0", "Draft a reply"))
        assertTrue(eligibility.canEditInPlace)
        assertTrue(eligibility.canRewind)
    }

    @Test fun aMessageIsCountedFromTheEndAmongTheSameWords() {
        val items = listOf(
            user("a#0", "跑测试"), Item("r#0", role = "assistant", kind = "text", text = "好"),
            user("b#0", "改一下"), user("b#1", "再看看"), // one transcript entry: one message
            user("c#0", "跑  测试"), // the same words, spaces aside
            user("q", "排队中", kind = "text").copy(queued = true),
            user("img#0", null, kind = "image"),
        )
        assertEquals(listOf("跑测试", "改一下\n再看看", "跑  测试", ""), Rewind.prompts(items).map { it.raw })
        assertEquals(
            RewindTarget("跑测试", occurrence = 2, promptsAfter = 3, targetItemId = "a#0"),
            Rewind.target(items, "a#0"),
        )
        assertEquals(
            RewindTarget("改一下\n再看看", 1, 2, targetItemId = "b#0", expectedHistory = "h1", reason = RewindReason.Edit),
            Rewind.target(items, "b#0", expectedHistory = "h1", reason = RewindReason.Edit),
        )
        assertNull(Rewind.target(items, "img#0")) // photos alone have no words unless allowImageOnly is set
        assertEquals(
            RewindTarget("", occurrence = 1, promptsAfter = 0, targetItemId = "img#0"),
            Rewind.target(items, "img#0", allowImageOnly = true),
        )
        assertNull(Rewind.target(items, "missing"))
        assertEquals(3, Rewind.laterTurnsAfter(items, "a#0"))
        assertEquals(0, Rewind.laterTurnsAfter(items, "img#0"))
    }

    @Test fun onlyAnIdleClaudeSessionOrRewindCapableSessionCanRewind() {
        val idle = Session("m", "s", status = "idle", state = "idle")
        assertNull(Rewind.block(idle, busy = false))
        assertEquals(Rewind.Block.Working, Rewind.block(idle, busy = true))
        assertEquals(Rewind.Block.Working, Rewind.block(idle.copy(status = "working", state = "working"), false))
        assertEquals(Rewind.Block.NeedsYou, Rewind.block(idle.copy(pendingInteractions = 1), false))
        assertEquals(Rewind.Block.Offline, Rewind.block(idle.copy(status = "offline", state = "offline"), false))
        assertEquals(Rewind.Block.ClaudeOnly, Rewind.block(idle.copy(agent = "codex"), false))
        assertEquals(Rewind.Block.Unsupported, Rewind.block(idle.copy(assistant = true), false))
        assertEquals(Rewind.Block.ClaudeOnly, Rewind.block(null, false))
    }

    // #6294 + #18238: capabilities.rewind wins where it says, including Assistant conversations when true.
    @Test fun theNodesWordDecidesWhereItSaysIt() {
        val runtime = Session("m", "s", status = "idle", state = "idle", agent = "agy", sourceKind = "runtime",
            capabilities = SessionCapabilities(read = true, send = true, rewind = true, rewindCode = false))
        assertNull(Rewind.block(runtime, busy = false))
        assertEquals(Rewind.Block.Working, Rewind.block(runtime, busy = true))
        assertEquals(Rewind.Block.NeedsYou, Rewind.block(runtime.copy(pendingInteractions = 1), false))
        assertEquals(Rewind.Block.Offline, Rewind.block(runtime.copy(status = "offline", state = "offline"), false))
        assertEquals(Rewind.Block.Unsupported, Rewind.block(runtime.copy(capabilities = runtime.capabilities!!.copy(rewind = false)), false))
        // An older node says nothing: a runtime's session is no Claude in a terminal.
        assertEquals(Rewind.Block.ClaudeOnly, Rewind.block(runtime.copy(capabilities = SessionCapabilities(read = true, send = true)), false))
        // Assistant conversations allow rewind when capabilities.rewind == true (#18238), never when absent/false.
        assertNull(Rewind.block(runtime.copy(assistant = true), false))
        assertEquals(Rewind.Block.Unsupported, Rewind.block(runtime.copy(assistant = true, capabilities = SessionCapabilities(read = true, send = true)), false))
        assertEquals(Rewind.Block.Unsupported, Rewind.block(runtime.copy(assistant = true, guest = true), false))
        // A Codex thread the node can rewind; a Claude terminal the node says can't.
        val claude = Session("m", "s", status = "idle", state = "idle")
        assertNull(Rewind.block(claude.copy(agent = "codex", capabilities = SessionCapabilities(read = true, send = true, terminal = true, rewind = true)), false))
        assertEquals(Rewind.Block.Unsupported, Rewind.block(claude.copy(capabilities = SessionCapabilities(read = true, send = true, terminal = true, rewind = false)), false))
    }

    @Test fun codeGoesBackOnlyWhereTheNodeSaysOrNothingIsDeclared() {
        val claude = Session("m", "s", status = "idle", state = "idle")
        // A Claude terminal, nothing declared: both choices, as before.
        assertTrue(Rewind.restoresCode(claude))
        assertTrue(Rewind.restoresCode(claude.copy(capabilities = SessionCapabilities(read = true, send = true, terminal = true))))
        // A declared rewind without rewind_code, or with it false: the conversation only.
        assertFalse(Rewind.restoresCode(claude.copy(capabilities = SessionCapabilities(read = true, rewind = true))))
        assertFalse(Rewind.restoresCode(claude.copy(capabilities = SessionCapabilities(read = true, rewind = true, rewindCode = false))))
        assertTrue(Rewind.restoresCode(claude.copy(capabilities = SessionCapabilities(read = true, rewind = true, rewindCode = true))))
        // Assistant conversations never restore code even if rewind_code were set.
        assertFalse(Rewind.restoresCode(claude.copy(assistant = true, capabilities = SessionCapabilities(read = true, rewind = true, rewindCode = true))))
    }

    @Test fun aFailedMessageDoesNotHoldTheRewind() {
        assertFalse(Rewind.outgoing(emptyList()))
        assertFalse(Rewind.outgoing(listOf(DeliveryState.Rejected, DeliveryState.Refused)))
        assertTrue(Rewind.outgoing(listOf(DeliveryState.Refused, DeliveryState.Sending)))
        assertTrue(Rewind.outgoing(listOf(DeliveryState.Queued)))
    }

    @Test fun onlyATranscriptLineCanBeBranchedOff() {
        assertTrue(Rewind.forkable("6f1c2a#3"))
        assertFalse(Rewind.forkable("line12"))
        assertFalse(Rewind.forkable("no-separator"))
        assertFalse(Rewind.forkable("realtime-delta:m1/s1:1#0"))
        assertFalse(Rewind.forkable("realtime-screen:m1/s1#0"))
    }
}
