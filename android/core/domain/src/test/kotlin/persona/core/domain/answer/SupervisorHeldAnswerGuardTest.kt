package persona.core.domain.answer

import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.DialogOption
import persona.core.contracts.Elicitation
import persona.core.contracts.Interaction
import persona.core.contracts.Question
import persona.core.contracts.QuestionOption
import persona.core.contracts.ScreenDialog
import persona.core.domain.ChatTaps
import java.time.Instant

/**
 * Cards held by a task's supervisor (`delegating && kind != "question"`, #17453) cannot produce
 * answers or be tapped from any Android entry until escalated (`delegating == false`).
 * Delegating questions (`kind == "question"`) remain answerable by the user.
 */
class SupervisorHeldAnswerGuardTest {
    private val now = Instant.parse("2026-12-09T02:00:00Z")

    private val heldPermission = Interaction(
        id = "ix-held-perm",
        machineId = "m1",
        sessionId = "s1",
        kind = "permission",
        toolName = "Bash",
        toolInput = buildJsonObject { put("command", "rm -rf build") },
        delegating = true,
    )

    private val heldPlan = Interaction(
        id = "ix-held-plan",
        machineId = "m1",
        sessionId = "s1",
        kind = "plan",
        plan = "1. Run migration",
        delegating = true,
    )

    private val heldScreen = Interaction(
        id = "ix-held-screen",
        machineId = "m1",
        sessionId = "s1",
        kind = "screen",
        dialog = ScreenDialog(
            question = "Proceed?",
            options = listOf(DialogOption("1", "Yes"), DialogOption("2", "No")),
        ),
        delegating = true,
    )

    private val heldElicitation = Interaction(
        id = "ix-held-form",
        machineId = "m1",
        sessionId = "s1",
        kind = "elicitation",
        elicitation = Elicitation(mode = "form", message = "Provide details"),
        delegating = true,
    )

    private val delegatingQuestion = Interaction(
        id = "ix-delegating-q",
        machineId = "m1",
        sessionId = "s1",
        kind = "question",
        questions = listOf(
            Question(
                question = "Which driver?",
                options = listOf(QuestionOption("pgx"), QuestionOption("sqlc")),
            ),
        ),
        delegating = true,
    )

    @Test fun answerBuilderBlocksEveryActionAndEntryForSupervisorHeldCards() {
        for (entry in AnswerEntry.entries) {
            val ctx = AnswerContext(entry = entry, fullPlanRead = true)
            for (action in listOf(AnswerAction.Allow, AnswerAction.Deny, AnswerAction.Always, AnswerAction.Dismiss)) {
                val res = AnswerBuilder.build(heldPermission, action, context = ctx)
                assertFalse("permission/$entry/$action", res.allowed)
                assertNull("permission/$entry/$action", res.resolution)
            }
            for (action in listOf(AnswerAction.ApproveAll, AnswerAction.ApproveEdits, AnswerAction.ApproveStepwise, AnswerAction.Reject, AnswerAction.Dismiss)) {
                val res = AnswerBuilder.build(heldPlan, action, context = ctx)
                assertFalse("plan/$entry/$action", res.allowed)
                assertNull("plan/$entry/$action", res.resolution)
            }
            val screenRes = AnswerBuilder.build(heldScreen, AnswerAction.ScreenOption, AnswerDraft(option = "1"), ctx)
            assertFalse("screen/$entry", screenRes.allowed)
            assertNull("screen/$entry", screenRes.resolution)

            for (action in listOf(AnswerAction.SubmitElicitation, AnswerAction.DeclineElicitation, AnswerAction.CancelElicitation)) {
                val res = AnswerBuilder.build(heldElicitation, action, context = ctx)
                assertFalse("elicitation/$entry/$action", res.allowed)
                assertNull("elicitation/$entry/$action", res.resolution)
            }
        }
    }

    @Test fun answerBuilderKeepsDelegatingQuestionsAndEscalatedCardsAnswerable() {
        val questionRes = AnswerBuilder.build(delegatingQuestion, AnswerAction.PickOption, AnswerDraft(optionIndex = 1))
        assertTrue(questionRes.allowed)
        assertNotNull(questionRes.resolution)

        val escalatedPerm = heldPermission.copy(delegating = false)
        assertTrue(AnswerBuilder.build(escalatedPerm, AnswerAction.Allow).allowed)
        assertTrue(AnswerBuilder.build(escalatedPerm, AnswerAction.Deny).allowed)

        val escalatedPlan = heldPlan.copy(delegating = false)
        assertTrue(AnswerBuilder.build(escalatedPlan, AnswerAction.ApproveEdits).allowed)

        val escalatedScreen = heldScreen.copy(delegating = false)
        assertTrue(AnswerBuilder.build(escalatedScreen, AnswerAction.ScreenOption, AnswerDraft(option = "1")).allowed)
    }

    @Test fun chatTapsBlocksSupervisorHeldButAllowsDelegatingQuestionAndEscalatedCard() {
        val taps = ChatTaps()
        val escalatedPerm = heldPermission.copy(delegating = false)
        val pending = listOf(heldPermission, heldPlan, delegatingQuestion, escalatedPerm)

        assertFalse(taps.answerable(heldPermission, now))
        assertFalse(taps.canTap(heldPermission, pending, now))
        assertFalse(taps.answerable(heldPlan, now))
        assertFalse(taps.canTap(heldPlan, pending, now))

        assertTrue(taps.answerable(delegatingQuestion, now))
        assertTrue(taps.canTap(delegatingQuestion, pending, now))
        assertTrue(taps.answerable(escalatedPerm, now))
        assertTrue(taps.canTap(escalatedPerm, pending, now))
    }
}
