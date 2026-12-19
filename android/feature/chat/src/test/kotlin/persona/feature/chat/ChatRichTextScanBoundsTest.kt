package persona.feature.chat

import com.mikepenz.markdown.model.State as MarkdownResult
import com.mikepenz.markdown.model.parseMarkdown
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.designsystem.PersonaGfmFlavourDescriptor

/**
 * The rich-text scan reads node text by offset. A parse of other text than the one scanned (a streamed reply's older
 * delta still on screen, or the rewritten Markdown the parse ran on) must not throw StringIndexOutOfBounds.
 */
class ChatRichTextScanBoundsTest {
    private fun parse(text: String) =
        parseMarkdown(text, flavour = PersonaGfmFlavourDescriptor()) as MarkdownResult.Success

    private val longer = """
        ## Findings

        - first point with `inline code`
        - second point, see [the docs](https://example.com/docs/crypto) and <https://example.org/paper>
        - third point: [spec](https://example.net/spec/section-4)
    """.trimIndent()

    @Test fun olderParseOfLongerTextScansShorterTextWithoutThrowing() {
        val stale = parse(longer)
        // The streamed text shrank (a fence or a link was re-written) while the older parse is still the one drawn.
        val shorter = longer.substring(0, longer.indexOf("[spec]") + 8)
        val scan = scanRichTextInlines(stale.node, shorter)
        // The parse no longer fits the text, so nothing is read from it: the reply stays plain until the next parse.
        assertFalse(scan.externalLinks.values.any { it.url == "https://example.net/spec/section-4" })
        assertTrue(scan.fileChips.isEmpty())
    }

    @Test fun parseOfRewrittenMarkdownScansOriginalTextWithoutThrowing() {
        val text = "See https://a.example/one and https://b.example/two, then [the docs](https://example.com/docs)"
        val parsed = parse(chatMarkdown(text))
        assertTrue(parsed.content.length > text.length)
        scanRichTextInlines(parsed.node, text)
        val scan = scanRichTextInlines(parsed.node, parsed.content)
        assertTrue(scan.externalLinks.values.any { it.url == "https://example.com/docs" })
    }

    @Test fun everyShorterPrefixOfAStreamedReplyIsSafeAgainstTheWholeParse() {
        val stale = parse(longer)
        for (end in longer.length downTo 1) scanRichTextInlines(stale.node, longer.substring(0, end))
    }

    @Test fun fitsInRejectsRangesPastTheText() {
        val node = parse(longer).node
        assertTrue(node.fitsIn(longer))
        assertFalse(node.fitsIn(longer.dropLast(1)))
        assertEquals(longer.length, node.endOffset)
    }
}
