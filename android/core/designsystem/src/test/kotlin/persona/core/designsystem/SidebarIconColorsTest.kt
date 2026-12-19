package persona.core.designsystem

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * Built-in sidebar icon color mapping and WCAG non-text contrast (>= 3:1) checks across
 * Glass / Brief / Board in both light and dark modes (#10822, aligned with `web/src/lib/sidebar-icons.ts`).
 */
class SidebarIconColorsTest {
    @Test fun builtinPageMapAlignsWithWebAndDesignSystem() {
        val expected = mapOf(
            "home" to JHue.Amber,
            "inbox" to JHue.Orange,
            "health" to JHue.Pink,
            "messages" to JHue.Green,
            "workspace-board" to JHue.Yellow,
            "tasks" to JHue.Pink,
            "todos" to JHue.Blue,
            "routines" to JHue.Purple,
            "kb" to JHue.Indigo,
            "machines" to JHue.Teal,
            "settings" to JHue.Gray,
        )
        assertEquals(expected, SidebarIconColors.builtinPageHues)
        // Like Web, each built-in page gets its own hue. Health is a module page and can share a hue.
        val builtinHues = SidebarIconColors.builtinPageHues.filterKeys { it != "health" }.values
        assertEquals(builtinHues.size, builtinHues.toSet().size)
        assertFalse(JHue.Red in SidebarIconColors.builtinPageHues.values)
        assertEquals(JHue.Red, JHue.of("red"))

        // Starred, terminal, and unknown keys remain neutral.
        assertNull(SidebarIconColors.builtinHue("starred"))
        assertNull(SidebarIconColors.builtinHue("terminal"))
        assertNull(SidebarIconColors.builtinHue("unknown-page"))
        assertNull(SidebarIconColors.builtinHue(""))

        // Extension hues resolve directly; unknown/missing names stay neutral.
        assertEquals(JHue.Green, SidebarIconColors.resolveHue("p:example-garden/garden", JHue.of("green")))
        assertNull(SidebarIconColors.resolveHue("p:example-notes/notes", JHue.of(null)))
        assertNull(SidebarIconColors.resolveHue("p:example-odd/odd", JHue.of("brown")))
        assertEquals(JHue.Green, SidebarIconColors.resolveHue("messages", null))
        assertEquals(JHue.Teal, SidebarIconColors.resolveHue("machines", null))
        assertNull(SidebarIconColors.resolveHue("starred", null))
    }

    @Test fun everyNamedHueMeetsWcagNonTextContrastAcrossAllThreeStylesInLightAndDark() {
        for (style in AppStyle.entries) {
            for (dark in listOf(false, true)) {
                val palette = Palettes.of(style, dark)
                val sidebarSurfaces = when (style) {
                    AppStyle.Glass -> listOf(
                        "drawer" to (if (dark) HomeTokens.drawerDark else HomeTokens.drawerLight),
                        "surfaceOpaque" to palette.surfaceOpaque,
                        "background" to palette.background,
                    )
                    AppStyle.Brief -> listOf(
                        "sidebar(surfaceOpaque)" to palette.surfaceOpaque,
                        "background" to palette.background,
                    )
                    AppStyle.Board -> listOf(
                        "sidebar(surfaceOpaque)" to palette.surfaceOpaque,
                        "row(surface)" to palette.surface,
                    )
                }
                for (hue in JHue.entries) {
                    val iconColor = palette.hue(hue).dot
                    for ((surfaceName, bg) in sidebarSurfaces) {
                        val ratio = ExtensionThemeColors.contrast(iconColor, bg)
                        assertTrue(
                            "${style.key} dark=$dark hue=${hue.name} on $surfaceName contrast=$ratio < 3.0",
                            ratio >= 3.0,
                        )
                    }
                    // Theme color presets must not shift named hue colors.
                    for (preset in ThemeColor.presets) {
                        val themed = ThemeColors.palette(palette, preset.preset!!)
                        assertEquals(iconColor, themed.hue(hue).dot)
                    }
                }
            }
        }
    }

    @Test fun iconTintHonorsMonochromeSelectedAndUnmappedNeutrality() {
        for (style in AppStyle.entries) {
            for (dark in listOf(false, true)) {
                val palette = Palettes.of(style, dark)
                for (hue in JHue.entries) {
                    assertNull(SidebarIconColors.iconTint(palette, SidebarIconMode.Monochrome, hue, selected = false))
                    assertNull(SidebarIconColors.iconTint(palette, SidebarIconMode.Monochrome, hue, selected = true))
                    assertNull(SidebarIconColors.iconTint(palette, SidebarIconMode.Colored, hue, selected = true))
                    assertEquals(
                        palette.hue(hue).dot,
                        SidebarIconColors.iconTint(palette, SidebarIconMode.Colored, hue, selected = false),
                    )
                }
                assertNull(SidebarIconColors.iconTint(palette, SidebarIconMode.Colored, null, selected = false))
                assertNull(SidebarIconColors.iconTint(palette, SidebarIconMode.Colored, null, selected = true))
            }
        }
    }
}
