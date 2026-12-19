package persona.feature.chat

import persona.core.contracts.Interaction
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.CodexAnswerGoneException
import persona.core.contracts.api.CodexAnswerUnconfirmedException
import persona.core.contracts.api.InteractionGoneException
import persona.core.contracts.api.InteractionPromptChangedException
import persona.core.contracts.Resolution
import persona.core.contracts.api.HubCodedFailure
import persona.core.contracts.api.ResolveOutcome
import persona.core.domain.CardAnswer
import persona.core.domain.answer.AnswerAction
import persona.core.domain.answer.AnswerBuilder
import persona.core.domain.answer.AnswerContext
import persona.core.domain.answer.AnswerDraft
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.test.runTest
import org.junit.Assert.*
import org.junit.Test

class InteractionSubmissionTest {
    @Test fun codexQueueAndUnconfirmedKeepTheCardWhileGoneClosesIt() = runTest {
        val queued = submitInteraction { ResolveOutcome(status = "queued") }
        assertEquals(InteractionSubmission.Queued, queued.submission)
        assertFalse(queued.withdraw)
        val unconfirmed = submitInteraction { throw CodexAnswerUnconfirmedException() }
        assertEquals(InteractionSubmission.DeliveryUnconfirmed, unconfirmed.submission)
        assertFalse(unconfirmed.withdraw)
        val gone = submitInteraction { throw CodexAnswerGoneException() }
        assertEquals(InteractionSubmission.CodexGone, gone.submission)
        assertTrue(gone.withdraw)
    }

    @Test fun terminalOutcomesWithdrawStaleCardsAndOnlyLostReceiptsStayUncertain() = runTest {
        assertEquals(InteractionSubmission.Answered, submitInteraction { ResolveOutcome() }.submission)
        val gone = submitInteraction { throw InteractionGoneException() }
        assertEquals(R.string.chat_interaction_resolved_elsewhere, gone.submission.notice)
        assertTrue(gone.withdraw)
        val expired = submitInteraction { throw InteractionGoneException("expired") }
        assertEquals(InteractionReply(InteractionSubmission.ResolvedElsewhere, endedStatus = "expired"), expired)
        val already = submitInteraction { ResolveOutcome(already = true, resolution = Resolution(allow = false)) }
        assertEquals(InteractionReply(InteractionSubmission.AlreadyAnswered, effective = Resolution(allow = false)), already)
        assertTrue(already.withdraw)
        val changed = submitInteraction { throw InteractionPromptChangedException() }
        assertEquals(InteractionSubmission.PromptChanged, changed.submission)
        assertTrue(changed.withdraw)
        assertFalse(submitInteraction { throw IllegalStateException() }.withdraw)
        try {
            submitInteraction { throw CancellationException() }
            fail("Cancellation must propagate")
        } catch (_: CancellationException) { }
    }

    // As iOS AppModel.resolve: answered succeeds, a changed dialog nudges, gone plays nothing, unconfirmed is an error.
    @Test fun eachOutcomePlaysWhatIosPlays() {
        assertEquals(mapOf(
            InteractionSubmission.Answered to persona.core.designsystem.Haptic.Success,
            // iOS plays success for a card the hub says was answered already, too.
            InteractionSubmission.AlreadyAnswered to persona.core.designsystem.Haptic.Success,
            InteractionSubmission.ResolvedElsewhere to null,
            InteractionSubmission.PromptChanged to persona.core.designsystem.Haptic.Attention,
            InteractionSubmission.Queued to null,
            InteractionSubmission.DeliveryUnconfirmed to persona.core.designsystem.Haptic.Error,
            InteractionSubmission.CodexGone to null,
            InteractionSubmission.Refused to persona.core.designsystem.Haptic.Error,
            InteractionSubmission.Unknown to persona.core.designsystem.Haptic.Error,
        ), InteractionSubmission.entries.associateWith { it.haptic })
    }

    /** What the hub's transport throws for an answer it refused: the hub's words, its status and its code. */
    private class HubAnswer(override val status: Int?, override val code: String? = null, message: String = "HTTP $status") :
        java.io.IOException(message), HubCodedFailure

    @Test fun aCommandInputReplyRetainsTheHubReasonWithoutAssumingDelivery() = runTest {
        val error = HubAnswer(502, "internal", "The command refused the line")
        val chat = submitInteraction(keepUnconfirmedReason = true) { throw error }
        assertEquals(InteractionReply(InteractionSubmission.Unknown, reason = "The command refused the line"), chat)
        assertEquals(CardAnswer.Unconfirmed, chat.card)
        assertEquals(chat, classifyInteractionFailure(error, keepUnconfirmedReason = true))
        assertNull(submitInteraction { throw error }.reason)
        val unconfirmed = classifyInteractionFailure(HubAnswer(409, "command_input_unconfirmed", "Computer did not confirm"), true)
        assertEquals(CardAnswer.Unconfirmed, unconfirmed.card)
        assertEquals("Computer did not confirm", unconfirmed.reason)
        val definite = classifyInteractionFailure(HubAnswer(409, "command_input_refused", "Nothing was typed"), true)
        assertEquals(CardAnswer.Refused, definite.card)
        assertEquals("Nothing was typed", definite.reason)
    }

    // #1881: a refusal the hub answered leaves the card answerable with its words; only a lost receipt stays unconfirmed.
    @Test fun aRefusalTheHubAnsweredIsNotUnconfirmed() = runTest {
        val codex = submitInteraction { throw HubAnswer(409, "input_draft", "The terminal has a draft in its input box") }
        assertEquals(InteractionReply(InteractionSubmission.Refused, reason = "The terminal has a draft in its input box"), codex)
        assertFalse(codex.withdraw)
        assertEquals(InteractionReply(InteractionSubmission.Refused, reason = "Only the card's own choices"),
            submitInteraction { throw HubAnswer(403, "answer_only", "Only the card's own choices") })
        // the hub answered 503 itself before passing it on: nothing was done, after the transport's retries
        assertEquals(InteractionReply(InteractionSubmission.Refused, reason = "The assistant isn't connected"),
            submitInteraction { throw HubAnswer(503, "assistant_offline", "The assistant isn't connected") })
        // a status alone gives no words to show
        assertEquals(InteractionReply(InteractionSubmission.Refused), submitInteraction { throw HubAnswer(400) })
        // may have gone through: a proxy's 503, a 500, a 502, no answer at all, wrapped or not
        for (lost in listOf(HubAnswer(503), HubAnswer(500, "internal", "boom"), HubAnswer(502, "node_unreachable", "gone"),
                java.io.IOException("reset"), IllegalStateException(HubAnswer(504))))
            assertEquals(InteractionSubmission.Unknown, submitInteraction { throw lost }.submission)
        assertEquals(InteractionSubmission.Refused, submitInteraction { throw IllegalStateException(HubAnswer(409, "x", "no")) }.submission)
    }

    // What the page's taps (ChatTaps) make of each outcome: only a withdrawn card goes, only a lost reply locks it.
    @Test fun eachOutcomeTellsTheCardWhatHappened() {
        assertEquals(mapOf(
            InteractionSubmission.Answered to CardAnswer.Withdrawn,
            InteractionSubmission.AlreadyAnswered to CardAnswer.Withdrawn,
            InteractionSubmission.ResolvedElsewhere to CardAnswer.Withdrawn,
            InteractionSubmission.PromptChanged to CardAnswer.Withdrawn,
            InteractionSubmission.Queued to CardAnswer.DeliveryPending,
            InteractionSubmission.DeliveryUnconfirmed to CardAnswer.DeliveryPending,
            InteractionSubmission.CodexGone to CardAnswer.Withdrawn,
            InteractionSubmission.Refused to CardAnswer.Refused,
            InteractionSubmission.Unknown to CardAnswer.Unconfirmed,
        ), InteractionSubmission.entries.associateWith { InteractionReply(it).card })
    }

    @Test fun planApprovalUsesTheModeRecordedByTheHub() {
        val request = JsonCodec.decodeFromString<Interaction>(
            """{"id":"plan-then","kind":"plan","plan":"1. Ship it","plan_then":"default"}""",
        )
        for (action in listOf(AnswerAction.ApproveAll, AnswerAction.ApproveEdits, AnswerAction.ApproveStepwise)) {
            val result = AnswerBuilder.build(request, action, context = AnswerContext(fullPlanRead = true))
            assertTrue(action.name, result.allowed)
            assertEquals(action.name, Resolution(approve = true, mode = "default"), result.resolution)
        }
        for (recorded in listOf(null, "")) {
            assertEquals("acceptEdits", AnswerBuilder.build(request.copy(planThen = recorded), AnswerAction.ApproveEdits).resolution?.mode)
        }
    }

    @Test fun recordedBypassRequiresTheFullPlanRead() {
        val request = JsonCodec.decodeFromString<Interaction>(
            """{"id":"plan-bypass","kind":"plan","plan":"1. Ship it","plan_then":"bypassPermissions"}""",
        )
        assertFalse(AnswerBuilder.build(request, AnswerAction.ApproveAll,
            context = AnswerContext(fullPlanRead = false)).allowed)
        val read = AnswerBuilder.build(request, AnswerAction.ApproveAll,
            context = AnswerContext(fullPlanRead = true))
        assertTrue(read.allowed)
        assertEquals(Resolution(approve = true, mode = "bypassPermissions"), read.resolution)
    }

    @Test fun unknownPlanThenKeepsTheSelectedLegacyMode() {
        val future = JsonCodec.decodeFromString<Interaction>(
            """{"id":"plan-future","kind":"plan","plan":"1. Ship it","plan_then":"futureMode"}""",
        )
        assertEquals(Resolution(approve = true, mode = "default"),
            AnswerBuilder.build(future, AnswerAction.ApproveStepwise).resolution)
        val plan = JsonCodec.decodeFromString<Interaction>(
            """{"id":"plan-again","kind":"plan","plan":"1. Ship it","plan_then":"plan"}""",
        )
        assertEquals(Resolution(approve = true, mode = "acceptEdits"),
            AnswerBuilder.build(plan, AnswerAction.ApproveEdits).resolution)
    }

    @Test fun passwordPreservesWhitespaceOnTheWireButNeverEntersSavedDrafts() {
        val request = Interaction("request", kind = "screen", secret = true)
        val draft = AnswerDraft(text = "  sample input  ", other = mapOf("question" to "sample input"))
        val result = AnswerBuilder.build(request, AnswerAction.TerminalText, draft)
        assertTrue(result.allowed)
        assertEquals(draft.text, result.resolution?.text)
        assertEquals(listOf("enter"), result.resolution?.keys)
        assertEquals(AnswerDraft(), result.draft.forStorage(request))
        assertEquals(draft, draft.forStorage(request.copy(secret = false)))
    }
}
