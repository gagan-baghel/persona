package persona.core.designsystem

import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.compositeOver
import androidx.compose.ui.text.AnnotatedString
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.ExtensionTheme
import persona.core.contracts.api.PersonaManifest
import persona.core.designsystem.icons.PhIcons

/**
 * Rich-text palette, contrast, theme-color overrides, semantic file-chip icon mapping, and smart path folding
 * for the Brief editorial rich-text design and shared Glass/Board defaults.
 */
class BriefRichTextPaletteTest {

    @Test fun briefLightAndDarkUseEditorialLinkAndRichTextSurfaces() {
        val light = Palettes.BriefLight
        val dark = Palettes.BriefDark

        // Brief decouples hyperlink ink from black/white primary ink.
        assertEquals(Color(0xFF1B5698), light.link)
        assertEquals(Color(0xFF7AB8FF), dark.link)
        assertNotEquals(light.accent, light.link)
        assertNotEquals(dark.accent, dark.link)

        // Brief editorial rich-text surface tokens.
        assertEquals(Color(0xFFF2F6FB), light.fileChipFill)
        assertEquals(Color(0xFFD3DFEE), light.fileChipBorder)
        assertEquals(Color(0xFF525C6B), light.fileChipMeta)
        assertEquals(Color(0xFFF1F3F6), light.inlineCodeFill)
        assertEquals(Color(0xFFF6F7F9), light.codeSurface)
        assertEquals(Color(0xFFEEF0F4), light.codeHeader)
        assertEquals(Color(0xFFE2E6EC), light.codeBorder)
        assertEquals(Color(0xFF95A2B4), light.quoteBar)
        assertEquals(Color(0xFFF7F8FA), light.quoteFill)
        assertEquals(Color.Transparent, light.quoteMark)

        assertEquals(Color(0xFF161E2C), dark.fileChipFill)
        assertEquals(Color(0xFF2A374C), dark.fileChipBorder)
        assertEquals(Color(0xFF94A0B4), dark.fileChipMeta)
        assertEquals(Color(0xFF191E28), dark.inlineCodeFill)
        assertEquals(Color(0xFF141820), dark.codeSurface)
        assertEquals(Color(0xFF1A1F2A), dark.codeHeader)
        assertEquals(Color(0xFF252C38), dark.codeBorder)
        assertEquals(Color(0xFF4C596E), dark.quoteBar)
        assertEquals(Color(0xFF141820), dark.quoteFill)
        assertEquals(Color.Transparent, dark.quoteMark)

        // BriefDark sunken (#101012) and codeSurface (#141820) stay distinct from the page background (#111113).
        assertNotEquals(dark.background, dark.sunken)
        assertNotEquals(dark.background, dark.codeSurface)
        assertEquals(Color(0xFF101012), dark.sunken)

        // WCAG AAA on Brief links (>= 7:1 light, >= 9:1 dark) and AA (>= 4.5:1) on rich-text surfaces.
        assertTrue(ExtensionThemeColors.contrast(light.link, light.background) >= 7.0)
        assertTrue(ExtensionThemeColors.contrast(dark.link, dark.background) >= 9.0)
        for (p in listOf(light, dark)) {
            assertTrue(ExtensionThemeColors.contrast(p.link, p.fileChipFill.compositeOver(p.background)) >= 6.5)
            assertTrue(ExtensionThemeColors.contrast(p.ink, p.fileChipFill.compositeOver(p.background)) >= 12.0)
            assertTrue(ExtensionThemeColors.contrast(p.fileChipMeta, p.fileChipFill.compositeOver(p.background)) >= 5.5)
            assertTrue(ExtensionThemeColors.contrast(p.replyCodeInk, p.inlineCodeFill.compositeOver(p.background)) >= 4.5)
            assertTrue(ExtensionThemeColors.contrast(p.ink, p.codeSurface.compositeOver(p.background)) >= 12.0)
            assertTrue(ExtensionThemeColors.contrast(p.ink2, p.quoteFill.compositeOver(p.background)) >= 4.5)
        }
        assertEquals(0.34f, light.linkUnderline.alpha, 0.005f)
        assertEquals(0.36f, dark.linkUnderline.alpha, 0.005f)
    }

    @Test fun glassAndBoardInheritAccentForLinksWithoutVisualRegression() {
        for (style in listOf(AppStyle.Glass, AppStyle.Board)) {
            for (dark in listOf(false, true)) {
                val p = Palettes.of(style, dark)
                assertEquals("$style dark=$dark link should equal accent", p.accent, p.link)
                assertNotEquals("$style dark=$dark keeps decorative quote mark", Color.Transparent, p.quoteMark)
                assertTrue(
                    "$style dark=$dark inlineCodeFill contrast",
                    ExtensionThemeColors.contrast(p.replyCodeInk, p.inlineCodeFill.compositeOver(p.background)) >= 4.5,
                )
            }
        }
    }

    @Test fun manualThemeColorAndExtensionAccentSyncLinkWhileStyleChoicePreservesBriefEditorialLink() {
        for (dark in listOf(false, true)) {
            val briefBase = Palettes.of(AppStyle.Brief, dark)
            assertEquals(null, ThemeColors.accent(ThemeColor.Style, null))

            for (choice in ThemeColor.presets.filter { it != ThemeColor.Style }) {
                val accent = checkNotNull(choice.preset)
                val overridden = ThemeColors.palette(briefBase, accent)
                assertEquals("Preset ${choice.key} dark=$dark must sync link to chosen accent", overridden.accent, overridden.link)
                assertTrue(ExtensionThemeColors.contrast(overridden.link, overridden.background) >= 4.5)
            }

            // Persona pack with an explicit accent overrides link; a bubble-only pack keeps Brief's editorial link.
            val packWithAccent = checkNotNull(
                ThemeColors.accent(ThemeColor.Persona, PersonaManifest.Colors(light = mapOf("accent" to "#8A4B08"), dark = mapOf("accent" to "#F0A84B"))),
            )
            val briefWithPackAccent = ThemeColors.palette(briefBase, packWithAccent)
            assertEquals(briefWithPackAccent.accent, briefWithPackAccent.link)

            val bubbleOnlyPack = checkNotNull(
                ThemeColors.accent(ThemeColor.Persona, PersonaManifest.Colors(light = mapOf("bubble" to "#E8EEF7", "bubble_text" to "#111827"))),
            )
            val briefWithBubbleOnly = ThemeColors.palette(briefBase, bubbleOnlyPack)
            assertEquals(briefBase.link, briefWithBubbleOnly.link)

            // Extension theme accent also syncs link.
            val extTheme = ExtensionTheme(
                "ocean-ext",
                "Ocean",
                "ocean",
                "Ocean Blue",
                mapOf("accent" to "#0059A6"),
                mapOf("accent" to "#8BC4FF"),
            )
            val extPalette = ExtensionThemeColors.palette(extTheme, AppStyle.Brief, dark)
            assertEquals(extPalette.accent, extPalette.link)
        }
    }

    @Test fun codeSyntaxUsesLinkColorForKeywords() {
        val highlighted = CodeSyntax.highlight(AnnotatedString("fun render() = 42"), "kotlin", Palettes.BriefLight)
        val keywordSpan = highlighted.spanStyles.first { highlighted.text.substring(it.start, it.end) == "fun" }
        assertEquals(Palettes.BriefLight.link, keywordSpan.item.color)

        val darkHighlighted = CodeSyntax.highlight(AnnotatedString("fun render() = 42"), "kotlin", Palettes.BriefDark)
        val darkKeywordSpan = darkHighlighted.spanStyles.first { darkHighlighted.text.substring(it.start, it.end) == "fun" }
        assertEquals(Palettes.BriefDark.link, darkKeywordSpan.item.color)
    }

    @Test fun fileChipIconMapsExtensionsAndFoldersSemantically() {
        assertEquals(PhIcons.Code, fileChipIcon("src/ChatContent.kt"))
        assertEquals(PhIcons.Code, fileChipIcon("web/src/app.tsx"))
        assertEquals(PhIcons.Code, fileChipIcon("scripts/build.py"))
        assertEquals(PhIcons.Code, fileChipIcon("Makefile"))
        assertEquals(PhIcons.Code, fileChipIcon("Dockerfile"))
        assertEquals(PhIcons.FileText, fileChipIcon("~/Documents/report.pdf"))
        assertEquals(PhIcons.FileText, fileChipIcon("docs/design-proposal.md"))
        assertEquals(PhIcons.FileText, fileChipIcon("metrics/daily.csv"))
        assertEquals(PhIcons.FileText, fileChipIcon("budget.xlsx"))
        assertEquals(PhIcons.Image, fileChipIcon("shots/brief-light.png"))
        assertEquals(PhIcons.Image, fileChipIcon("assets/logo.svg"))
        assertEquals(PhIcons.Folder, fileChipIcon("~/notes/"))
        assertEquals(PhIcons.Folder, fileChipIcon("C:\\Users\\me\\Folder\\"))
        assertEquals(PhIcons.Archive, fileChipIcon("dist/bundle.tar.gz"))
        assertEquals(PhIcons.Archive, fileChipIcon("release/app.zip"))
        assertEquals(PhIcons.VideoCamera, fileChipIcon("demo/walkthrough.mp4"))
        assertEquals(PhIcons.MusicNote, fileChipIcon("voice/memo.m4a"))
        assertEquals(PhIcons.File, fileChipIcon("bin/personad"))
    }

    @Test fun formatFileChipPartsFoldsLongParentFoldersAndFormatsLineNumbers() {
        assertEquals(
            FileChipParts(prefix = "", name = "Chat.kt", lineSuffix = ":520"),
            formatFileChipParts("Chat.kt", 520),
        )
        assertEquals(
            FileChipParts(prefix = "~/…/", name = "design-spec.md", lineSuffix = ""),
            formatFileChipParts("~/Documents/specs/design-spec.md", null),
        )
        assertEquals(
            FileChipParts(prefix = "~/", name = "notes.md", lineSuffix = ""),
            formatFileChipParts("~/notes.md", null),
        )
        assertEquals(
            FileChipParts(prefix = "~/", name = "notes/", lineSuffix = ""),
            formatFileChipParts("~/notes/", null),
        )
        assertEquals(
            FileChipParts(prefix = "src/", name = "a.ts", lineSuffix = ":12"),
            formatFileChipParts("src/a.ts", 12),
        )
        assertEquals(
            FileChipParts(prefix = "…/chat/", name = "ChatContent.kt", lineSuffix = ":250"),
            formatFileChipParts("android/feature/chat/src/main/kotlin/persona/feature/chat/ChatContent.kt", 250),
        )
        assertEquals(
            FileChipParts(prefix = "…/", name = "VeryLongComponentImplementationName.kt", lineSuffix = ":42"),
            formatFileChipParts("android/feature/chat/src/main/kotlin/persona/feature/chat/VeryLongComponentImplementationName.kt", 42),
        )
        assertEquals(
            FileChipParts(prefix = "/…/", name = "1664-lark-test.md", lineSuffix = ""),
            formatFileChipParts("/tmp/persona-tasks/1664-lark-test.md", null),
        )
    }
}
