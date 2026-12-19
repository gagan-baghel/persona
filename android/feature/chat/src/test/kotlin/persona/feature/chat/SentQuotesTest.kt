package persona.feature.chat

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

/** [splitSentQuotes]: where a sent message's leading `> ` blocks end and what was typed under them begins (web `splitQuotes`). */
class SentQuotesTest {
    @Test fun ordinaryMessagesHaveNoQuote() {
        assertNull(splitSentQuotes("Just a normal message"))
        assertNull(splitSentQuotes(""))
        // a `>` later in the message, or not at a line's start, is the user's own text
        assertNull(splitSentQuotes("see below\n> not a leading quote"))
        assertNull(splitSentQuotes("a > b"))
        // four spaces is a code block in Markdown, not a quote
        assertNull(splitSentQuotes("    > indented code"))
        // only marks, nothing quoted
        assertNull(splitSentQuotes(">\n>\nhello"))
    }

    @Test fun splitsTheQuoteFromTheTypedWords() {
        assertEquals(SentQuotes(listOf("the long passage"), "ok"), splitSentQuotes("> the long passage\n\nok"))
        // no blank line between them, `>` without a space, up to three spaces before it, leading blank lines
        assertEquals(SentQuotes(listOf("a\nb"), "reply"), splitSentQuotes(">a\n   > b\nreply"))
        assertEquals(SentQuotes(listOf("q"), "x"), splitSentQuotes("\n\n> q\nx"))
        assertEquals(SentQuotes(listOf("q"), "x"), splitSentQuotes("> q\r\n\r\nx"))
    }

    @Test fun keepsAQuotesParagraphsAndNesting() {
        // an empty `>` line joins the paragraphs; a nested quote keeps its inner mark
        assertEquals(SentQuotes(listOf("first\n\nsecond\n> inner"), "mine"),
            splitSentQuotes("> first\n>\n> second\n> > inner\n\nmine"))
    }

    @Test fun takesEachLeadingBlock() {
        // two passages quoted one after the other, and web's comment blocks after a quote
        assertEquals(SentQuotes(listOf("one", "two"), "both of these"), splitSentQuotes("> one\n\n> two\n\nboth of these"))
        assertEquals(SentQuotes(listOf("passage", "Comment 1\nfix this"), "thanks"),
            splitSentQuotes("> passage\n\n> Comment 1\n> fix this\n\nthanks"))
        // a block after the typed words stays in them
        assertEquals(SentQuotes(listOf("q"), "mine\n\n> later"), splitSentQuotes("> q\n\nmine\n\n> later"))
    }

    @Test fun aMessageOfOnlyAQuoteHasNoRest() {
        assertEquals(SentQuotes(listOf("just this"), ""), splitSentQuotes("> just this\n\n"))
    }

    @Test fun readsATasksQuote() {
        assertEquals(SentQuoteWords("It last said: done", "整理发布说明"),
            sentQuoteWords("任务「整理发布说明」（todo id: todo_123）\n\nIt last said: done"))
        assertEquals(SentQuoteWords("", "t"), sentQuoteWords("任务「t」"))
        assertEquals(SentQuoteWords("plain words"), sentQuoteWords("plain words"))
    }
}
