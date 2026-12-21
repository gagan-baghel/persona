package persona.feature.chat

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.feature.chat.SharePreviewMarkdown.Mark

/** Lossless Markdown preview tests for Issue #26554 / DESIGN_SYSTEM.md §4.9. */
class SharePreviewMarkdownTest {
    private fun SharePreviewMarkdown.Formatted.marked(mark: Mark) =
        spans.filter { it.mark == mark }.map { text.substring(it.start, it.end) }

    @Test fun preservesUnderscoresTildesAndAsterisksInIdentifiersAndPaths() {
        val raw = "Call `render_markdown` and check render_markdown in ~/dir (~14~16 ms) with 2 * 3."
        val formatted = SharePreviewMarkdown.format(raw)
        assertEquals("Call render_markdown and check render_markdown in ~/dir (~14~16 ms) with 2 * 3.", formatted.text)
        assertEquals(listOf("render_markdown"), formatted.marked(Mark.Code))
        assertTrue(formatted.text.contains("render_markdown"))
        assertTrue(formatted.text.contains("~/dir"))
        assertTrue(formatted.text.contains("2 * 3"))
    }

    @Test fun rendersHeadingsEmphasisStrikeLinksCodeAndTablesWithoutPipeChrome() {
        val md = """
            ## Release checklist
            - Run **full verification** and *visual review* for [PR](https://example.com/pr/1)
            - Replace ~~old_helper~~ with `render_markdown` in ~/dir

            | Check | Result |
            | --- | --- |
            | `render_markdown` | Pass |
        """.trimIndent()
        val formatted = SharePreviewMarkdown.format(md)
        assertEquals(
            "Release checklist\n" +
                "• Run full verification and visual review for PR\n" +
                "• Replace old_helper with render_markdown in ~/dir\n" +
                "Check · Result\n" +
                "render_markdown · Pass",
            formatted.text,
        )
        assertEquals(listOf("Release checklist", "full verification", "Check · Result"), formatted.marked(Mark.Strong))
        assertEquals(listOf("visual review"), formatted.marked(Mark.Emphasis))
        assertEquals(listOf("old_helper"), formatted.marked(Mark.Strike))
        assertEquals(listOf("render_markdown", "render_markdown"), formatted.marked(Mark.Code))
    }

    @Test fun fencedCodeBlocksKeepLiteralCharactersIntact() {
        val md = """
            ```sh
            cd ~/dir && ./render_markdown --mode=strict *
            ```
        """.trimIndent()
        val formatted = SharePreviewMarkdown.format(md)
        assertEquals("cd ~/dir && ./render_markdown --mode=strict *", formatted.text)
        assertEquals(listOf("cd ~/dir && ./render_markdown --mode=strict *"), formatted.marked(Mark.Code))
    }
}
