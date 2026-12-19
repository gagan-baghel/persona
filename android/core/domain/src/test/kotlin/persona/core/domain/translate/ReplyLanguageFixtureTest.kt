package persona.core.domain.translate

import kotlinx.serialization.json.boolean
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.ReplyTranslationBlock
import java.io.File

/**
 * Replays every case and every interface language in `spec/fixtures/reply-language/cases.json` (#21695, #21713)
 * and verifies pure block assembly for reply translation.
 */
class ReplyLanguageFixtureTest {
    private fun fixtureFile(): File {
        System.getProperty("persona.repo.root")?.let { root ->
            val candidate = File(root, "spec/fixtures/reply-language/cases.json")
            if (candidate.isFile) return candidate
        }
        var dir: File? = File(System.getProperty("user.dir")).canonicalFile
        while (dir != null) {
            val candidate = File(dir, "spec/fixtures/reply-language/cases.json")
            if (candidate.isFile) return candidate
            dir = dir.parentFile
        }
        error("Unable to locate spec/fixtures/reply-language/cases.json")
    }

    @Test
    fun replaysEveryCaseAndInterfaceLanguageInSharedReplyLanguageFixture() {
        val root = JsonCodec.parseToJsonElement(fixtureFile().readText()).jsonObject
        val cases = root.getValue("cases").jsonArray
        assertTrue("Expected non-empty reply-language cases", cases.isNotEmpty())

        var assertions = 0
        for (element in cases) {
            val obj = element.jsonObject
            val name = obj.getValue("name").jsonPrimitive.content
            val expected = obj.getValue("expected").jsonObject
            val lang = expected["lang"]?.jsonPrimitive?.contentOrNull
            val offer = expected.getValue("offer").jsonObject
            assertTrue("Case $name must declare at least one UI locale", offer.isNotEmpty())
            for ((uiLocale, expectedOfferEl) in offer) {
                val expectedOffer = expectedOfferEl.jsonPrimitive.boolean
                val actual = ReplyLanguage.offersTranslation(lang, uiLocale)
                assertEquals(
                    "Case '$name' (text_lang=$lang, uiLocale=$uiLocale)",
                    expectedOffer,
                    actual,
                )
                assertions++
            }
        }
        assertTrue("Expected full replay across cases x locales", assertions >= cases.size * 3)
    }

    @Test
    fun languageFamilyTreatsChineseScriptsAsOneFamilyAndHandlesLocaleVariants() {
        assertEquals("zh", ReplyLanguage.family("zh-Hans"))
        assertEquals("zh", ReplyLanguage.family("zh-Hant"))
        assertEquals("zh", ReplyLanguage.family("zh_CN"))
        assertEquals("en", ReplyLanguage.family("en-US"))
        assertEquals("ja", ReplyLanguage.family("ja-JP"))
        assertEquals("", ReplyLanguage.family(null))
        assertEquals("", ReplyLanguage.family("   "))

        assertFalse(ReplyLanguage.offersTranslation("zh", "zh-Hans"))
        assertFalse(ReplyLanguage.offersTranslation("zh", "zh-Hant"))
        assertFalse(ReplyLanguage.offersTranslation("zh-Hant", "zh-Hans"))
        assertFalse(ReplyLanguage.offersTranslation("en", "en-US"))
        assertFalse(ReplyLanguage.offersTranslation("ja", "ja-JP"))
        assertTrue(ReplyLanguage.offersTranslation("en", "zh-Hans"))
        assertTrue(ReplyLanguage.offersTranslation("zh", "en"))
        assertTrue(ReplyLanguage.offersTranslation(null, "zh-Hans"))
        assertTrue(ReplyLanguage.offersTranslation("", "en"))
        assertTrue(ReplyLanguage.offersTranslation("ko", "zh-Hans"))
    }

    @Test
    fun targetResolutionFallsBackToUiLocaleWhenPreferredMissingOrBlank() {
        assertEquals("zh-Hans", ReplyLanguage.targetForLocale("zh-CN"))
        assertEquals("zh-Hans", ReplyLanguage.targetForLocale("zh-Hans-CN"))
        assertEquals("zh-Hant", ReplyLanguage.targetForLocale("zh-TW"))
        assertEquals("zh-Hant", ReplyLanguage.targetForLocale("zh-Hant-HK"))
        assertEquals("en", ReplyLanguage.targetForLocale("en-US"))
        assertEquals("ja", ReplyLanguage.targetForLocale("ja-JP"))

        assertEquals("en", ReplyLanguage.resolveTarget(null, "en-US"))
        assertEquals("ja", ReplyLanguage.resolveTarget("   ", "ja-JP"))
        assertEquals("zh-Hans", ReplyLanguage.resolveTarget("invalid-code", "zh-CN"))
        assertEquals("fr", ReplyLanguage.resolveTarget("fr", "en-US"))
    }

    @Test
    fun assemblerRebuildsTranslatedAndBilingualContent() {
        val original = "## Title\n\nFirst paragraph.\n\n> Quoted line\n\n```kt\nval x = 1\n```"
        val blocks = listOf(
            ReplyTranslationBlock(id = "1", kind = "heading", prefix = "## ", source = "Title"),
            ReplyTranslationBlock(id = "2", kind = "paragraph", prefix = "\n\n", source = "First paragraph."),
            ReplyTranslationBlock(id = "3", kind = "quote", prefix = "\n\n> ", source = "Quoted line", cont = "> "),
        )
        val suffix = "\n\n```kt\nval x = 1\n```"
        assertTrue(ReplyTranslationAssembler.layoutMatches(original, blocks, suffix))
        assertFalse(ReplyTranslationAssembler.layoutMatches("other", blocks, suffix))

        val partial = mapOf(
            "1" to ReplyTranslationBlockState("标题", ended = true),
            "2" to ReplyTranslationBlockState("第一", ended = false),
        )
        assertEquals(
            "## 标题\n\n第一",
            ReplyTranslationAssembler.translatedMarkdown(blocks, suffix, partial, running = true),
        )

        val done = mapOf(
            "1" to ReplyTranslationBlockState("标题", ended = true),
            "2" to ReplyTranslationBlockState("", ended = true, kept = true),
            "3" to ReplyTranslationBlockState("第一行\n第二行", ended = true),
        )
        assertEquals(
            "## 标题\n\nFirst paragraph.\n\n> 第一行\n> 第二行$suffix",
            ReplyTranslationAssembler.translatedMarkdown(blocks, suffix, done, running = false),
        )
        assertEquals(
            "## Title\n标题\n\nFirst paragraph.\n\n> Quoted line\n> 第一行\n> 第二行$suffix",
            ReplyTranslationAssembler.copiedBilingual(blocks, suffix, done, original),
        )

        val parts = ReplyTranslationAssembler.bilingualParts(blocks, suffix)
        assertEquals(4, parts.size)
        assertEquals("1", (parts[0] as ReplyBilingualPart.Block).id)
        assertEquals("```kt\nval x = 1\n```", (parts[3] as ReplyBilingualPart.Suffix).markdown)
    }

    @Test
    fun assemblerPreservesTableSyntaxInBilingualMode() {
        val cells = listOf(
            ReplyTranslationBlock(id = "c1", kind = "cell", prefix = "| ", source = "Name"),
            ReplyTranslationBlock(id = "c2", kind = "cell", prefix = " | ", source = "Status"),
            ReplyTranslationBlock(id = "c3", kind = "cell", prefix = " |\n| --- | --- |\n| ", source = "Build"),
            ReplyTranslationBlock(id = "c4", kind = "cell", prefix = " | ", source = "Passed"),
        )
        val suffix = " |\n\nDone."
        val parts = ReplyTranslationAssembler.bilingualParts(cells, suffix)
        assertEquals(2, parts.size)
        val table = parts[0] as ReplyBilingualPart.Table
        val states = mapOf(
            "c1" to ReplyTranslationBlockState("名称", ended = true),
            "c4" to ReplyTranslationBlockState("通过", ended = true),
        )
        val md = ReplyTranslationAssembler.bilingualTableMarkdown(table, states)
        assertTrue(md.contains("Name<br>名称"))
        assertTrue(md.contains("Passed<br>通过"))
        assertEquals("Done.", (parts[1] as ReplyBilingualPart.Suffix).markdown)
    }
}
