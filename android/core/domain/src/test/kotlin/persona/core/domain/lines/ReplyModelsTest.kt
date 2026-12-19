package persona.core.domain.lines

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Item
import persona.core.contracts.ModelPick
import persona.core.contracts.ModelRefusal
import persona.core.contracts.Session
import persona.core.domain.tasks.AssistantConversation

/**
 * Tests for #26575 / #26534 / #27373 per-reply model labels, silent `model_switch` folding,
 * mismatch detection, legacy hub compatibility, and `requested_model` vs `model_pick`.
 */
class ReplyModelsTest {
    private var seq = 0
    private fun user(text: String = "hello") = LineItem(Item("${++seq}#0", seq, role = "user", kind = "text", text = text))
    private fun answer(model: String?, text: String = "ok") =
        LineItem(Item("${++seq}#0", seq, role = "assistant", kind = "text", text = text, model = model))
    private fun switchNotice(model: String) = LineItem(
        Item("${++seq}#0", seq, role = "system", kind = "notice", text = "Switched model", modelSwitch = model),
    )
    private fun legacyNotice(text: String) = LineItem(
        Item("${++seq}#0", seq, role = "system", kind = "notice", text = text),
    )

    @Test fun modelSwitchEndsExchangeBeforeItAndFoldsOntoNextReply() {
        val u1 = user("first")
        val a1 = answer("claude-opus-5-5", "first answer")
        val sw = switchNotice("model_api/seed-lite-20261124-1")
        val u2 = user("second")
        val a2 = answer("seed-lite", "second answer")

        val snapshot = chatLines(listOf(u1, a1, sw, u2, a2))
        val projection = ModelChanges.markReplyModels(snapshot.lines)

        // The silent model_switch notice must not take a standalone row in the visible transcript.
        assertFalse(projection.lines.any { it is ChatLine.Row && it.row.item?.item?.modelSwitch != null })
        assertEquals(2, projection.byId.size)

        val first = projection.byId.getValue(a1.id)
        assertEquals("claude-opus-5-5", first.answered)
        assertNull(first.switched)
        assertFalse(first.off)

        val second = projection.byId.getValue(a2.id)
        assertEquals("seed-lite", second.answered)
        assertEquals("model_api/seed-lite-20261124-1", second.switched)
        assertEquals("model_api/seed-lite-20261124-1", second.picked)
        assertFalse("gateway path + snapshot date match the same model", second.off)
    }

    @Test fun mismatchMarksWarningWhileSameModelUnderGatewayOrMarkdownStaysQuiet() {
        val u1 = user("one")
        val a1 = answer("vendor/seed-lite-20261124-1")
        val sw1 = switchNotice("`seed Lite` and saved as your default for new sessions")
        val u2 = user("two")
        val a2 = answer("seed-lite")
        val sw2 = switchNotice("seed-ultrafast[1m]")
        val u3 = user("three")
        val a3 = answer("claude-haiku-4-5-20251001")

        val projection = ModelChanges.markReplyModels(chatLines(listOf(u1, a1, sw1, u2, a2, sw2, u3, a3)).lines)

        // #27373: wrapped Markdown + "and saved as ..." matches bare seed-lite quietly.
        val r2 = projection.byId.getValue(a2.id)
        assertFalse(r2.off)
        assertEquals("`seed Lite` and saved as your default for new sessions", r2.switched)

        // Actual answering model (Haiku) disagrees with picked model (Seed Ultrafast) -> warning.
        val r3 = projection.byId.getValue(a3.id)
        assertTrue(r3.off)
        assertEquals("claude-haiku-4-5-20251001", r3.answered)
        assertEquals("seed-ultrafast[1m]", r3.picked)
    }

    @Test fun askedComesFromRequestedModelAndNeverModelPick() {
        val session = Session(
            machineId = "m1",
            sessionId = "s1",
            model = "claude-haiku-4-5",
            requestedModel = "claude-sonnet-4-5",
            // model_pick targets the NEXT message and must NOT be treated as the pick for the last reply.
            modelPick = ModelPick(launcher = "claude", model = "claude-opus-5-5"),
        )
        val asked = ModelChanges.effectiveRequestedModel(session)
        assertEquals("claude-sonnet-4-5", asked)

        val u1 = user("hi")
        val a1 = answer("claude-haiku-4-5")
        val projection = ModelChanges.markReplyModels(chatLines(listOf(u1, a1)).lines, asked = asked)
        val rm = projection.byId.getValue(a1.id)
        assertEquals("claude-sonnet-4-5", rm.picked)
        assertTrue(rm.off)

        // Without requested_model (older node), model_pick must still never be used as asked.
        val olderNode = session.copy(requestedModel = null)
        assertNull(ModelChanges.effectiveRequestedModel(olderNode))
    }

    @Test fun legacyHubSlashModelAndNoticeStayUntouched() {
        val u1 = user("/model sonnet")
        val n1 = legacyNotice("Set model to sonnet")
        val u2 = user("next")
        val a2 = answer("claude-sonnet-4-5")

        val snapshot = chatLines(listOf(u1, n1, u2, a2))
        val projection = ModelChanges.markReplyModels(snapshot.lines)

        // Legacy /model user message and notice without model_switch stay visible as before.
        assertTrue(projection.lines.any { it is ChatLine.Row && it.row.item?.text == "/model sonnet" })
        val reply = projection.byId.getValue(a2.id)
        assertNull(reply.switched)
        assertEquals("claude-sonnet-4-5", reply.answered)
    }

    @Test fun assistantConversationKeepsModelSwitchUntilReplyModelFolding() {
        val u1 = user("hello")
        val a1 = answer("claude-opus-5-5")
        val sw = switchNotice("claude-sonnet-4-5")
        val u2 = user("next")
        val a2 = answer("claude-sonnet-4-5")
        val items = listOf(u1, a1, sw, u2, a2)

        val snapshot = chatLines(items)
        val projected = AssistantConversation.project(snapshot.lines, items.map { it.item })
        val replyProjection = ModelChanges.markReplyModels(projected.foreground)

        // model_switch must be folded onto a2 even after AssistantConversation.project.
        assertFalse(replyProjection.lines.any { it is ChatLine.Row && it.row.item?.item?.modelSwitch != null })
        assertEquals("claude-sonnet-4-5", replyProjection.byId.getValue(a2.id).switched)
        assertFalse(replyProjection.byId.getValue(a2.id).off)
    }

    @Test fun orchestratorAttributionStaysQuietUnlessExplicitFallbackExists() {
        val u1 = user("plan")
        val a1 = answer("claude-sonnet-4-5")
        val lines = chatLines(listOf(u1, a1)).lines

        val quiet = ModelChanges.markReplyModels(
            lines = lines,
            asked = "gemini-orchestrator",
            replyModelAgent = "agy",
        )
        assertEquals("gemini-orchestrator", quiet.byId.getValue(a1.id).picked)
        assertFalse(quiet.byId.getValue(a1.id).off)

        val fallback = ModelChanges.markReplyModels(
            lines = lines,
            asked = "gemini-orchestrator",
            replyModelAgent = "agy",
            activeModelFallback = ModelRefusal(
                subtype = "model_refusal_fallback",
                originalModel = "gemini-orchestrator",
                fallbackModel = "claude-sonnet-4-5",
            ),
        )
        assertTrue(fallback.byId.getValue(a1.id).off)
    }

    @Test fun silentModelSwitchSuppressesDividerLineAcrossTheChat() {
        val u1 = user("first")
        val a1 = answer("claude-opus-5-5")
        val sw = switchNotice("claude-sonnet-4-5")
        val u2 = user("second")
        val a2 = answer("claude-sonnet-4-5")

        val marked = ModelChanges.mark(chatLines(listOf(u1, a1, sw, u2, a2)).lines)
        val projected = ModelChanges.markReplyModels(marked)

        assertFalse(projected.lines.any { it is ChatLine.ModelChange })
        assertFalse(projected.lines.any { it is ChatLine.Row && it.row.item?.item?.modelSwitch != null })
        assertEquals("claude-sonnet-4-5", projected.byId.getValue(a2.id).switched)
    }
}
