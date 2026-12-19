package persona.core.domain.tasks

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import persona.core.contracts.TodoAsk
import persona.core.contracts.generated.PendingCard
import persona.core.contracts.generated.PendingCardAction
import persona.core.contracts.generated.PendingCardActionKey
import persona.core.contracts.generated.TodoDecisionOption

class AskAboutDecisionTest {
    private fun ask(card: PendingCard? = null) = TodoAsk(
        outcome = "decide",
        verdict = "Needs your decision",
        askedAt = "2026-12-16T10:00:00Z",
        question = "Merge now or wait?",
        recommend = "Wait",
        options = listOf(
            TodoDecisionOption(label = "Merge now", leadsTo = "ships today"),
            TodoDecisionOption(label = "Wait", leadsTo = "safer"),
        ),
        card = card,
    )

    @Test fun directionAskTargetReadsHubActionTarget() {
        val card = PendingCard(actions = listOf(
            PendingCardAction(key = PendingCardActionKey.AskInMain),
            PendingCardAction(key = PendingCardActionKey.AskInDirection, target = "dir-leader"),
        ))
        assertEquals("dir-leader", ask(card).directionAskTarget())
    }

    @Test fun directionAskTargetNullWithoutActionOrTarget() {
        assertNull(ask(PendingCard(actions = listOf(PendingCardAction(key = PendingCardActionKey.AskInMain)))).directionAskTarget())
        assertNull(ask(PendingCard(actions = listOf(PendingCardAction(key = PendingCardActionKey.AskInDirection)))).directionAskTarget())
        assertNull(ask().directionAskTarget())
    }

    @Test fun discussionQuoteListsQuestionOptionsRecommendationAndContext() {
        val text = ask().discussionQuoteText(recommendedLine = "Recommended: Wait", discussionContext = "keep it open")
        val lines = text.split("\n")
        assertEquals("Merge now or wait?", lines.first())
        assert(lines.contains("- Merge now: ships today"))
        assert(lines.contains("- Wait: safer"))
        assert(lines.contains("Recommended: Wait"))
        assertEquals("keep it open", lines.last())
    }

    @Test fun fullQuoteStartsWithTheTaskProtocolLine() {
        val quote = buildDecisionDiscussionQuote("t1", "Release", ask(), "Recommended: Wait", "keep open")
        val first = quote.lineSequence().first()
        assertEquals("任务「Release」（todo id: t1）", first)
        assert(quote.contains("Merge now or wait?"))
    }

    @Test fun taskQuoteFirstLineMatchesTheSharedProtocolAndFlattensNewlines() {
        assertEquals("任务「Release fix」（todo id: t1）", taskQuoteFirstLine("Release\nfix", "t1"))
    }
}
