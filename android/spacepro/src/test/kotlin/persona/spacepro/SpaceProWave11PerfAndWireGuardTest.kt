package persona.spacepro

import androidx.compose.ui.graphics.Color
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Test
import persona.spacepro.ui.SpatialMarkdownBlock
import persona.spacepro.ui.SpatialMarkdownParser
import persona.spacepro.ui.SpatialTaskListItem
import persona.spacepro.ui.formatSpatialInlineMarkdown
import persona.spacepro.ui.formatSpatialInlineMarkdownCached
import persona.spacepro.ui.spatialInlineCacheSizeForTest
import kotlin.random.Random

/**
 * Wave 11 property & invariant tests:
 * - Proves exact algebraic equivalence of incremental streaming prefix parsing vs full parsing across
 *   randomized multi-block Markdown documents (including nested fences with internal blank lines & CRLF).
 * - Verifies multi-stream isolation (never evicting finalized chat history) and inline span LRU caching.
 * - Guards renamed `SpatialMarkdownBlock.Checklist` (#34487 wire schema collision fix).
 */
class SpaceProWave11PerfAndWireGuardTest {

    @Before
    fun resetCaches() {
        SpatialMarkdownParser.clearCachesForTest()
    }

    @Test
    fun incrementalStreamingMatchesFullParseAcross150FuzzedDocuments() {
        val rng = Random(20261218)
        val blockTemplates = listOf(
            "# Heading %d",
            "### Subheading %d with **bold** and `code`",
            "Paragraph %d line one.\nContinued on line two with https://example.com/path(%d).",
            "- [x] Done step %d\n  - [ ] Nested todo %d",
            "- Bullet A %d\n  - Nested bullet B %d",
            "1. First step %d\n2. Second step %d",
            "> Quoted line %d\n> Second quote %d",
            "---",
            "| Col A | Col B |\n| :--- | ---: |\n| v%d | **ok** |",
            "```kotlin\nfun block%d() {\n\n    println(\"blank line inside fence\")\n}\n```",
            "````markdown\nInner fence:\n```kotlin\nval x = %d\n```\n\nAfter blank line\n````",
            "~~~sh\necho %d\n\necho done\n~~~",
        )

        repeat(150) { docIdx ->
            val blockCount = rng.nextInt(2, 10)
            val useCrlf = docIdx % 5 == 0
            val sep = if (useCrlf) "\r\n\r\n" else "\n\n"
            val doc = buildString {
                repeat(blockCount) { b ->
                    if (b > 0) append(sep)
                    val tpl = blockTemplates[rng.nextInt(blockTemplates.size)]
                    val rendered = tpl.replace("%d", "${docIdx}_$b")
                    append(if (useCrlf) rendered.replace("\n", "\r\n") else rendered)
                }
            }

            // Stream incrementally in irregular chunk sizes (5..29 chars) mimicking LLM SSE token deltas.
            var cursor = 0
            while (cursor < doc.length) {
                cursor = (cursor + rng.nextInt(5, 30)).coerceAtMost(doc.length)
                val slice = doc.substring(0, cursor)
                val expected = SpatialMarkdownParser.parse(slice)
                val actual = SpatialMarkdownParser.parseForDisplay(slice, streaming = true)
                assertEquals(
                    "Incremental streaming parse diverged at doc=$docIdx cursor=$cursor",
                    expected,
                    actual,
                )
            }
        }
    }

    @Test
    fun fenceSafeSplitNeverSplitsInsideOpenFenceEvenWithBlankLines() {
        val openFenceWithBlank = "Intro paragraph.\n\n```kotlin\nval a = 1\n\nval b = 2\n"
        val split = SpatialMarkdownParser.findLastFenceSafeBlankSplit(openFenceWithBlank)
        assertEquals("Intro paragraph.\n\n".length, split)

        val closedFourBacktickFence = "````md\n```\n\n```\n````\n\nTail"
        val splitAfterClosed = SpatialMarkdownParser.findLastFenceSafeBlankSplit(closedFourBacktickFence)
        assertEquals("````md\n```\n\n```\n````\n\n".length, splitAfterClosed)
    }

    @Test
    fun concurrentStreamingSessionsSharePrefixSlotsWithoutEvictingFinalizedCache() {
        val finalized = "# Finalized report\n\nKeep me cached forever."
        SpatialMarkdownParser.parseForDisplay(finalized, streaming = false)
        assertTrue(SpatialMarkdownParser.isFinalizedCachedForTest(finalized))

        val streams = (1..4).map { id ->
            "# Stream $id\n\nParagraph one of stream $id.\n\n- [x] Task $id\n- [ ] Pending $id\n\nTail $id"
        }
        for (step in 1..6) {
            streams.forEach { full ->
                val end = ((full.length * step) / 6).coerceAtLeast(1)
                val partial = full.substring(0, end)
                assertEquals(
                    SpatialMarkdownParser.parse(partial),
                    SpatialMarkdownParser.parseForDisplay(partial, streaming = true),
                )
            }
        }
        assertTrue("Finalized cache must remain untouched by streaming", SpatialMarkdownParser.isFinalizedCachedForTest(finalized))
        assertTrue("Streaming prefix cache stays bounded <= 4", SpatialMarkdownParser.streamingPrefixCountForTest() in 1..4)
    }

    @Test
    fun inlineMarkdownCacheMatchesUncachedOutputAndStaysBounded() {
        val codeBg = Color(0x1E0064C8)
        val codeInk = Color(0xFF0051A8)
        val linkInk = Color(0xFF007AFF)
        val sample = "Check **Wave 11** `SpatialMarkdownBlock.Checklist` at https://example.com/docs"
        val direct = formatSpatialInlineMarkdown(sample, codeBg, codeInk, linkInk)
        val cached1 = formatSpatialInlineMarkdownCached(sample, codeBg, codeInk, linkInk)
        val cached2 = formatSpatialInlineMarkdownCached(sample, codeBg, codeInk, linkInk)
        assertEquals(direct, cached1)
        assertEquals(cached1, cached2)
        assertEquals(1, spatialInlineCacheSizeForTest())

        // Verify Checklist AST block contract (#34487)
        val blocks = SpatialMarkdownParser.parse("- [x] Rename block\n  - [ ] Verify wire schema")
        assertEquals(
            listOf(
                SpatialMarkdownBlock.Checklist(
                    listOf(
                        SpatialTaskListItem(checked = true, text = "Rename block", indentLevel = 0),
                        SpatialTaskListItem(checked = false, text = "Verify wire schema", indentLevel = 1),
                    ),
                ),
            ),
            blocks,
        )
        assertFalse(SpatialMarkdownParser.isFinalizedCachedForTest("never-cached"))
    }
}
