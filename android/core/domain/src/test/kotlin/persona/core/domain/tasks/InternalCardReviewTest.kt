package persona.core.domain.tasks

import org.junit.Assert.*
import org.junit.Test
import persona.core.contracts.*
import persona.core.domain.lines.*

/** Web #22683 parity: a routed internal card review turn folds into one line in every Persona conversation. */
class InternalCardReviewTest {
    private fun user(n: Int, text: String, injected: Injected? = null) =
        Item("u$n", n, ts = "2026-11-10T10:00:${n.toString().padStart(2, '0')}Z", role = "user", kind = "text",
            text = text, injected = injected)
    private fun reply(n: Int, text: String) = Item("a$n", n, role = "assistant", kind = "text", text = text)
    private fun use(n: Int, tool: String) =
        Item("use$n", n, role = "assistant", kind = "tool_use", toolUseId = "call$n", toolName = tool)
    private fun result(n: Int, call: Int, text: String = "ok") =
        Item("res$n", n, role = "user", kind = "tool_result", toolUseId = "call$call", text = text)

    private fun project(items: List<Item>, folding: BackgroundFolding? = BackgroundFolding(rounds = false), live: Boolean = false) =
        AssistantConversation.project(chatLines(items.map(::LineItem), LineOptions(live = live)).lines, items, folding)

    private fun folds(lines: List<ChatLine>) = lines.mapNotNull { (it as? ChatLine.Extra)?.payload as? BackgroundRound }

    // The hub's routed_card prompts as server/internal/prompts/assistant/routed_card.md renders them.
    private val zh = "请审核这张内部卡片（agent_question）。\ninteraction_id=ix_1 kind=question machine=m1 session_id=s1 tool=ask" // i18n-ignore: canonical server routed_card prompt
    private val en = "Non-owner card (agent_question) routed to you for a decision.\ninteraction_id=ix_1 kind=question"
    private val supervisory = "Card (confirm_outbound) routed to you for a decision.\ninteraction_id=ix_2 kind=permission"
    private val ja = "この内部カード（agent_question）を審査してください。\ninteraction_id=ix_1 kind=question" // i18n-ignore: canonical server routed_card prompt

    @Test fun recognizesTheCanonicalPromptsInEveryLanguage() {
        assertEquals(InternalCardReview("agent_question"), InternalCardReview.parse(zh))
        assertEquals(InternalCardReview("agent_question"), InternalCardReview.parse(en))
        assertEquals(InternalCardReview("confirm_outbound"), InternalCardReview.parse(supervisory))
        assertEquals(InternalCardReview("agent_question"), InternalCardReview.parse(ja))
        // ASCII parentheses, as the web's patterns allow.
        assertEquals(InternalCardReview("agent_question"), InternalCardReview.parse("请审核这张内部卡片(agent_question)。")) // i18n-ignore: canonical server routed_card prompt
        assertEquals(InternalCardReview("agent_question"), InternalCardReview.parse("この内部カード(agent_question)を審査してください。")) // i18n-ignore: canonical server routed_card prompt
        assertEquals(InternalCardReview("agent_question"), InternalCardReview.parse("card (agent_question) ROUTED TO YOU FOR A DECISION."))
    }

    @Test fun recognizesALeadingMention() {
        assertEquals(InternalCardReview("confirm_outbound"), InternalCardReview.parse("@Persona 请审核这张内部卡片（confirm_outbound）。")) // i18n-ignore: canonical server routed_card prompt
        assertEquals(InternalCardReview("agent_question"), InternalCardReview.parse("@Persona Card (agent_question) routed to you for a decision."))
        assertEquals(InternalCardReview("agent_question"), InternalCardReview.parse("@Persona この内部カード（agent_question）を審査してください。")) // i18n-ignore: canonical server routed_card prompt
        assertEquals(InternalCardReview("agent_question"), InternalCardReview.parse("  @Persona Non-owner card (agent_question) routed to you for a decision.  "))
    }

    @Test fun neverMatchesOrdinaryMessages() {
        listOf(
            null, "", "   ", "Please review my PR", "Card", "Card (agent_question)", "Card () routed to you for a decision.",
            "Card (agent_question) routed to you", "Can you check why Card (agent_question) routed to you for a decision. appeared?",
            "请审核这个 PR", "帮我看看：请审核这张内部卡片（agent_question）", "この内部カードについて教えて", // i18n-ignore: user prose around the prompt
            "@Persona Please review my PR", "@Persona @Other Card (x) routed to you for a decision.",
        ).forEach { assertNull("must not fold: $it", InternalCardReview.parse(it)) }
    }

    @Test fun readsAUserTextMessageItsLeadingContextAndItsInjectedLine() {
        assertEquals(InternalCardReview("agent_question"), InternalCardReview.of(user(1, en)))
        val withContext = "<persona-context kind=\"context\" title=\"t\">\nbody\n</persona-context>\n\n$en"
        assertEquals(InternalCardReview("agent_question"), InternalCardReview.of(user(1, withContext)))
        assertEquals(InternalCardReview("agent_question"), InternalCardReview.of(user(1, "", Injected("system", line = en))))
        assertNull("only a user's message", InternalCardReview.of(reply(1, en)))
        assertNull(InternalCardReview.of(user(1, "Please review my PR", Injected("system", line = en))))
        assertEquals(InternalCardReview.KIND, InternalCardReview("agent_question").messageSource.kind)
        assertEquals("agent_question", InternalCardReview("agent_question").messageSource.title)
    }

    @Test fun aReviewTurnFoldsClosedWithItsWholeExchangeWhateverTheBackgroundSwitch() {
        val items = listOf(user(1, "My question"), reply(2, "My answer"),
            user(3, "@Persona $zh"), use(4, "interaction_answer"), result(5, 4), reply(6, "Approved: the caller owns the task."),
            user(7, "Next question"), reply(8, "Next answer"))
        for (folding in listOf(BackgroundFolding(rounds = false), BackgroundFolding(rounds = true))) {
            val closed = project(items, folding).foreground
            val round = folds(closed).single()
            assertTrue(round.cardReview)
            assertFalse(round.supervision)
            assertEquals("agent_question", round.source.title)
            assertEquals("bg-u3", round.id)
            assertFalse("collapsed by default", round.open)
            assertFalse(round.live)
            assertEquals(listOf("u1", "a2", "bg-u3", "u7", "a8"), closed.filter { it !is ChatLine.Work }.map { it.id })
            assertTrue("its final reply folds too", round.lines.map { it.id }.containsAll(listOf("u3", "a6")))
            assertTrue("no internal ids on screen", closed.none { it.id == "u3" || it.id == "a6" })
        }
        // Opened: the whole exchange right under the line; closed again by leaving the open set.
        val opened = project(items, BackgroundFolding(open = setOf("bg-u3"), rounds = false)).foreground
        val round = folds(opened).single()
        assertTrue(round.open)
        val at = opened.indexOfFirst { it.id == "bg-u3" }
        assertEquals(round.lines.map { it.id }, opened.subList(at + 1, at + 1 + round.lines.size).map { it.id })
        // A search or link landing inside it draws it open.
        assertTrue(folds(project(items, BackgroundFolding(reveal = "a6", rounds = false)).foreground).single().open)
    }

    @Test fun aRunningReviewIsLiveAndEachLanguageFolds() {
        for (text in listOf(zh, en, supervisory, ja)) {
            val items = listOf(user(1, "My question"), reply(2, "My answer"), user(3, text), use(4, "interaction_answer"))
            val round = folds(project(items, live = true).foreground).single()
            assertTrue("live while the review runs: $text", round.live)
            assertTrue(round.cardReview)
        }
    }

    @Test fun ordinaryTurnsAndUnfoldedConversationsAreUntouched() {
        val items = listOf(user(1, "Please review my PR"), reply(2, "Looks good."),
            user(3, "What does Card (agent_question) routed to you for a decision. mean?"), reply(4, "It is a routed card."))
        val projected = project(items).foreground
        assertTrue(folds(projected).isEmpty())
        assertEquals(listOf("u1", "a2", "u3", "a4"), projected.map { it.id })
        // Without folding (not a Persona conversation) a review reads as it is.
        val review = listOf(user(1, en), reply(2, "Done"))
        assertTrue(folds(project(review, folding = null).foreground).isEmpty())
    }
}
