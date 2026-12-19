package persona.feature.chat

import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.DialogOption
import persona.core.contracts.Elicitation
import persona.core.contracts.Interaction
import persona.core.contracts.InteractionField
import persona.core.contracts.Item
import persona.core.contracts.Question
import persona.core.contracts.QuestionOption
import persona.core.contracts.ScreenDialog
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ChatSnapshot
import persona.core.designsystem.DecisionKind

class ToDecideTest {
    @Test fun ownCardsLeadThenTaskCardsAreOldestFirstWithoutDuplicates() {
        val own = card("own", "main", "permission", 9)
        val otherOwn = card("other", "main", "question", 1)
        val old = card("old", "task", "question", 3)
        val plan = card("plan", "task", "plan", 6)
        val tool = card("tool", "task", "permission", 6)
        val foreign = card("foreign", "unrelated", "question", 0)
        val cards = toDecideCards(listOf(own, otherOwn), listOf(tool, plan, old, foreign, own),
            setOf(SessionKey("host", "task"), SessionKey("host", "main"))) { "Example task" }
        // plan/tool share a timestamp; the id tie-breaker makes the order deterministic (plan before tool).
        assertEquals(listOf("own", "other", "old", "plan", "tool"), cards.map { it.id })
        assertFalse(cards.first().task)
        assertEquals("Example task", cards.last().title)
    }

    @Test fun arrivalsKeepTheShownCardAndAnswersAdvanceInPlace() {
        val state = ToDecideState()
        val original = listOf("one", "two", "three")
        state.select(original, 1)
        val new = listOf("new") + original
        assertEquals(2, state.selected(new))
        state.select(new, 2)
        assertEquals(2, state.selected(new - "two"))
        assertEquals(1, state.selected(listOf("new", "one")))
        assertNull(state.selected(emptyList()))
    }

    @Test fun collapseOutlastsArrivalsAndResetsWhenTheFoldedCardsLeave() {
        val state = ToDecideState()
        state.collapse(listOf("one", "two"))
        assertTrue(state.isCollapsed(listOf("two", "new")))
        assertEquals(1, state.newSinceCollapse(listOf("two", "new")))
        assertFalse(state.isCollapsed(listOf("new")))
        state.show(listOf("one", "two"), "two")
        assertFalse(state.isCollapsed(listOf("one", "two")))
        assertEquals(1, state.selected(listOf("one", "two")))
    }

    @Test fun equalTimestampsUseStableSessionAndIdTieBreakers() {
        val sameTime = "2026-01-01T00:00:05Z"
        val z = cardAt("z-id", "task", "question", sameTime)
        val a = cardAt("a-id", "task", "question", sameTime)
        val m = cardAt("m-id", "task", "question", sameTime)
        val later = cardAt("later", "task", "question", "2026-01-01T00:00:09Z")
        val cards = toDecideCards(emptyList(), listOf(z, later, m, a),
            setOf(SessionKey("host", "task"))) { null }
        assertEquals(listOf("a-id", "m-id", "z-id", "later"), cards.map { it.id })
    }

    @Test fun collapsedChoiceThatDisappearsResetsInsteadOfReusingTheStaleIndex() {
        val state = ToDecideState()
        val ids = listOf("one", "two", "three")
        state.select(ids, 2)
        state.collapse(ids)
        // The saved card is handled elsewhere/expires while collapsed.
        val remaining = listOf("one", "two")
        val resolved = state.selected(remaining)
        state.reconcile(remaining, resolved)
        assertEquals(0, state.selected(remaining))
    }

    @Test fun openPagerKeepsFollowingTheSlotWhenTheSavedCardLeaves() {
        val state = ToDecideState()
        val ids = listOf("one", "two", "three")
        state.select(ids, 0)
        val afterAnswer = listOf("two", "three")
        val resolved = state.selected(afterAnswer)
        state.reconcile(afterAnswer, resolved)
        assertEquals(0, state.selected(afterAnswer))
    }

    @Test fun skipReasonsAndDotWindowMatchTheCardKindAndPosition() {
        assertEquals(ToDecideSkipReason.Terminal, card("x", "main", "screen", 0).toDecideSkipReason())
        assertEquals(ToDecideSkipReason.Permission, card("y", "main", "permission", 0).toDecideSkipReason())
        assertEquals(ToDecideSkipReason.Plan, card("z", "main", "plan", 0).toDecideSkipReason())
        assertNull(card("q", "main", "question", 0).toDecideSkipReason())
        assertEquals(2..8, toDecideDots(9, 8))
        assertEquals(0..2, toDecideDots(3, 0))
    }

    @Test fun sourceFindsTheAnsweringTurnByIdOrByQuestion() {
        val items = listOf(
            Item("asked", role = "user", kind = "text", text = "Do the work"),
            Item("first", role = "assistant", kind = "text", text = "I need one detail"),
            question("call-one", "First?"),
            Item("second", role = "assistant", kind = "text", text = "One more detail"),
            question("call-two", "Second?"),
        )
        assertEquals("first", decisionSourceItem(items, "call-one"))
        assertEquals("second", decisionSourceItem(items, null))
        assertEquals("first", decisionSourceItem(items, null, ownQuestion = "First?"))
        assertNull(decisionSourceItem(items, "absent"))
    }

    @Test fun sourceWaitsForVerifiedItemsWhileOnline() {
        val cached = ChatSnapshot(items = listOf(question("cached", "Earlier question?")), loading = false, verified = false)
        val fresh = cached.copy(items = cached.items + question("current", "Current question?"), verified = true)
        assertFalse(cached.readyForDecisionSource(offline = false))
        assertTrue(cached.readyForDecisionSource(offline = true))
        assertTrue(fresh.readyForDecisionSource(offline = false))
    }

    @Test fun decisionKindMapsSecretRunAndCommandInputToCommand() {
        assertEquals(DecisionKind.Command, card("sr", "main", "permission", 0).copy(toolName = "secret_run").toDecisionKind())
        assertEquals(DecisionKind.Command, card("ci", "main", "permission", 0).copy(toolName = "command_input").toDecisionKind())
        assertEquals(DecisionKind.Command, card("bash", "main", "permission", 0).copy(toolName = "Bash").toDecisionKind())
        assertEquals(DecisionKind.Tool, card("read", "main", "permission", 0).copy(toolName = "Read").toDecisionKind())
        assertEquals(DecisionKind.Plan, card("pl", "main", "plan", 0).toDecisionKind())
        assertEquals(DecisionKind.Question, card("q", "main", "question", 0).toDecisionKind())
        assertEquals(DecisionKind.Form, card("f", "main", "elicitation", 0).toDecisionKind())
        assertEquals(DecisionKind.Screen, card("s", "main", "screen", 0).toDecisionKind())
        assertEquals(DecisionKind.Other, card("o", "main", "unknown", 0).toDecisionKind())
    }

    @Test fun keepsInlineInputDockIdentifiesInlineInputCardsWithoutAffectingCompactNonInputCards() {
        assertTrue(card("sr", "main", "permission", 0).copy(toolName = "secret_run").keepsInlineInputDock())
        assertTrue(card("ci", "main", "permission", 0).copy(toolName = "command_input").keepsInlineInputDock())
        assertTrue(card("pf", "main", "permission", 0).copy(
            fields = listOf(InteractionField(key = "token", label = "Token", secret = true)),
        ).keepsInlineInputDock())
        assertTrue(card("ef", "main", "elicitation", 0).copy(elicitation = Elicitation(mode = "form")).keepsInlineInputDock())
        assertFalse(card("eu", "main", "elicitation", 0).copy(elicitation = Elicitation(mode = "url", url = "https://example.com")).keepsInlineInputDock())
        assertTrue(card("ss", "main", "screen", 0).copy(secret = true).keepsInlineInputDock())
        assertTrue(card("st", "main", "screen", 0).copy(dialog = ScreenDialog(
            options = listOf(DialogOption(key = "1", label = "Type", kind = "type_something")),
        )).keepsInlineInputDock())
        assertFalse(card("sp", "main", "screen", 0).copy(dialog = ScreenDialog(
            options = listOf(DialogOption(key = "1", label = "Yes", kind = "plain")),
        )).keepsInlineInputDock())
        assertTrue(card("qf", "main", "question", 0).copy(
            questions = listOf(Question(question = "Describe the path")),
        ).keepsInlineInputDock())
        assertFalse(card("qm", "main", "question", 0).copy(
            questions = listOf(Question(question = "Pick one", options = listOf(QuestionOption("A"), QuestionOption("B")))),
        ).keepsInlineInputDock())
        assertFalse(card("pl", "main", "plan", 0).keepsInlineInputDock())
        assertFalse(card("bash", "main", "permission", 0).copy(toolName = "Bash").keepsInlineInputDock())
    }

    private fun card(id: String, session: String, kind: String, second: Int): Interaction = Interaction(
        id = id, machineId = "host", sessionId = session, kind = kind, createdAt = "2026-01-01T00:00:0${second}Z",
    )

    private fun cardAt(id: String, session: String, kind: String, createdAt: String): Interaction = Interaction(
        id = id, machineId = "host", sessionId = session, kind = kind, createdAt = createdAt,
    )

    private fun question(id: String, text: String): Item = Item(id, role = "assistant", kind = "tool_use", toolUseId = id,
        toolName = "ask_user", toolInput = buildJsonObject { put("questions", buildJsonArray { add(buildJsonObject { put("question", text) }) }) })
}
