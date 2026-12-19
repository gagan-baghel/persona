package persona.core.designsystem

import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.luminance
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.math.roundToInt

/**
 * Regression contract for the calibrated dark neutral graphite palettes of Brief and Board (#20698),
 * aligned with `DESIGN.md` dark neutral tokens while leaving Glass untouched.
 */
class DarkGraphitePaletteTest {
    private fun rgb(c: Color): Triple<Int, Int, Int> = Triple(
        (c.red * 255f).roundToInt(),
        (c.green * 255f).roundToInt(),
        (c.blue * 255f).roundToInt(),
    )

    private fun assertNeutralGraphite(label: String, c: Color, maxBlueLead: Int) {
        val (r, g, b) = rgb(c)
        assertEquals("$label should keep R == G (no teal/slate cast), got RGB($r,$g,$b)", r, g)
        val blueLead = b - r
        assertTrue(
            "$label blue lead $blueLead exceeds neutral graphite bound 0..$maxBlueLead (RGB($r,$g,$b))",
            blueLead in 0..maxBlueLead,
        )
    }

    @Test fun briefAndBoardDarkNeutralsStayNeutralGraphiteWithoutCoolBlueCast() {
        for ((name, p) in listOf("BriefDark" to Palettes.BriefDark, "BoardDark" to Palettes.BoardDark)) {
            for ((slot, color) in listOf(
                "background" to p.background,
                "surface" to p.surface,
                "surfaceOpaque" to p.surfaceOpaque,
                "surfaceStrong" to p.surfaceStrong,
                "sunken" to p.sunken,
                "line" to p.line,
                "strokeTop" to p.strokeTop,
                "strokeBottom" to p.strokeBottom,
                "terminalBackground" to p.terminalBackground,
            )) {
                assertNeutralGraphite("$name.$slot", color, maxBlueLead = 5)
            }
            for ((slot, color) in listOf(
                "ink" to p.ink,
                "ink2" to p.ink2,
                "ink3" to p.ink3,
                "idle.dot" to p.idle.dot,
                "idle.text" to p.idle.text,
                "idle.tint" to p.idle.tint,
                "offline.dot" to p.offline.dot,
                "offline.text" to p.offline.text,
                "offline.tint" to p.offline.tint,
            )) {
                assertNeutralGraphite("$name.$slot", color, maxBlueLead = 9)
            }
        }
        // Brief keeps monochrome neutral source chips.
        for ((slot, source) in listOf("sourceFeishu" to Palettes.BriefDark.sourceFeishu, "sourceTerminal" to Palettes.BriefDark.sourceTerminal)) {
            assertNeutralGraphite("BriefDark.$slot.dot", source.dot, maxBlueLead = 9)
            assertNeutralGraphite("BriefDark.$slot.text", source.text, maxBlueLead = 9)
            assertNeutralGraphite("BriefDark.$slot.tint", source.tint, maxBlueLead = 5)
        }
    }

    @Test fun briefAndBoardDarkPreserveStrictLuminanceHierarchyAndStyleDistinction() {
        val brief = Palettes.BriefDark
        assertEquals(brief.surface, brief.surfaceOpaque)
        assertTrue(brief.terminalBackground.luminance() < brief.sunken.luminance())
        assertTrue(brief.sunken.luminance() < brief.background.luminance())
        assertTrue(brief.background.luminance() < brief.surface.luminance())
        assertTrue(brief.surface.luminance() < brief.surfaceStrong.luminance())
        assertTrue(brief.surfaceStrong.luminance() < brief.line.luminance())
        assertTrue(brief.ink3.luminance() < brief.ink2.luminance())
        assertTrue(brief.ink2.luminance() < brief.ink.luminance())

        val board = Palettes.BoardDark
        assertEquals(board.surface, board.surfaceOpaque)
        assertTrue(board.terminalBackground.luminance() < board.background.luminance())
        assertTrue(board.background.luminance() < board.sunken.luminance())
        assertTrue(board.sunken.luminance() < board.surface.luminance())
        assertTrue(board.surface.luminance() < board.surfaceStrong.luminance())
        assertTrue(board.surfaceStrong.luminance() < board.line.luminance())
        assertTrue(board.ink3.luminance() < board.ink2.luminance())
        assertTrue(board.ink2.luminance() < board.ink.luminance())

        // Board sits on a deeper canvas with crisper strip borders than Brief.
        assertTrue(board.background.luminance() < brief.background.luminance())
        assertTrue(board.line.luminance() > brief.line.luminance())

        // Style signatures remain distinct.
        assertEquals(Color(0xFFE9C846), brief.marker)
        assertEquals(Color(0xFFE9C846), brief.needsYou.dot)
        assertEquals(brief.sourceFeishu, brief.sourceTerminal)
        assertEquals(Color(0xFF4C8DFF), board.accent)
        assertEquals(Color(0xFF4C8DFF), board.working.dot)
    }

    @Test fun briefAndBoardDarkAlignWithDesignMdGraphiteScale() {
        val brief = Palettes.BriefDark
        assertEquals(Color(0xFF111113), brief.background)
        assertEquals(Color(0xFF161618), brief.surface)
        assertEquals(Color(0xFF161618), brief.surfaceOpaque)
        assertEquals(Color(0xFF1E1E21), brief.surfaceStrong)
        assertEquals(Color(0xFF101012), brief.sunken)
        assertEquals(Color(0xFF202024), brief.line)
        assertEquals(Color(0xFFF5F5F7), brief.ink)
        assertEquals(Color(0xFFA3A3AB), brief.ink2)
        assertEquals(Color(0xFF92929B), brief.ink3)
        assertEquals(Color(0xFF0B0B0C), brief.terminalBackground)

        val board = Palettes.BoardDark
        assertEquals(Color(0xFF0B0B0C), board.background)
        assertEquals(Color(0xFF161618), board.surface)
        assertEquals(Color(0xFF161618), board.surfaceOpaque)
        assertEquals(Color(0xFF1E1E21), board.surfaceStrong)
        assertEquals(Color(0xFF101012), board.sunken)
        assertEquals(Color(0xFF2E2E33), board.line)
        assertEquals(Color(0xFFF5F5F7), board.ink)
        assertEquals(Color(0xFFA3A3AB), board.ink2)
        assertEquals(Color(0xFF92929B), board.ink3)
        assertEquals(Color(0xFF070708), board.terminalBackground)
    }

    @Test fun themeColorPresetsKeepAAOnCalibratedDarkPalettesWithoutShiftingNeutrals() {
        for (style in listOf(AppStyle.Brief, AppStyle.Board)) {
            val base = Palettes.of(style, dark = true)
            for (preset in ThemeColor.presets) {
                val themed = ThemeColors.palette(base, preset.preset!!)
                // Neutral planes and inks remain calibrated graphite.
                assertEquals(base.background, themed.background)
                assertEquals(base.surface, themed.surface)
                assertEquals(base.surfaceOpaque, themed.surfaceOpaque)
                assertEquals(base.surfaceStrong, themed.surfaceStrong)
                assertEquals(base.sunken, themed.sunken)
                assertEquals(base.line, themed.line)
                assertEquals(base.ink, themed.ink)
                assertEquals(base.ink2, themed.ink2)
                assertEquals(base.ink3, themed.ink3)
                for (surface in listOf(themed.background, themed.surface, themed.surfaceOpaque, themed.surfaceStrong, themed.sunken)) {
                    val ratio = ExtensionThemeColors.contrast(themed.accent, surface)
                    assertTrue("${style.key} dark ${preset.key} accent contrast $ratio < 4.5", ratio >= 4.5)
                }
                assertTrue(ExtensionThemeColors.contrast(themed.userBubbleText ?: themed.ink, themed.userBubble) >= 4.5)
            }
        }
    }
}
