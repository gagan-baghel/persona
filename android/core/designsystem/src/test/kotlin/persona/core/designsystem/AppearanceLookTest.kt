package persona.core.designsystem

import android.content.Context
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.unit.Density
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config

/**
 * Settings › Appearance's Tone, Text size, eight theme colors and Processing & working status (#32656): kept on the phone
 * with defaults that leave nothing behind, a tone that replaces only the neutrals of its own appearance, theme colors that
 * still read on every tone, and a text size that steps the system's once and keeps reading words past the interface cap.
 */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "notnight")
class AppearanceLookTest {
    @get:Rule val rule = createComposeRule()

    private val context = ApplicationProvider.getApplicationContext<Context>()
    private val preferences get() = context.getSharedPreferences("persona-appearance", Context.MODE_PRIVATE)
    private val keys = listOf("tone-light", "tone-dark", "text-size", "turn-loading-icon", "turn-loading-surface")

    @Before fun clear() {
        preferences.edit().clear().commit()
    }

    @After fun reset() {
        preferences.edit().clear().commit()
        AppAppearance.tones = ToneChoice.Default
        AppAppearance.textSize = TextSize.Default
        AppAppearance.turnLoading = TurnLoadingStyle.Default
        AppAppearance.accent = null
        AppAppearance.scheme = ColorSchemeChoice.Default
        LayoutDensity.apply(LayoutDensity.Standard)
    }

    // ── AppStyleStore ─────────────────────────────────────

    @Test fun aPhoneThatNeverChoseReadsTheDefaultsAndWritesNothing() {
        val store = AppStyleStore(context)
        assertEquals(ToneChoice.Default, store.tones.value)
        assertEquals(TextSize.Standard, store.textSize.value)
        assertEquals(TurnLoadingStyle.Default, store.turnLoading.value)
        assertTrue(store.turnLoading.value.isDefault)
        assertEquals(ToneChoice.Default, AppAppearance.tones)
        keys.forEach { assertFalse(it, preferences.contains(it)) }
    }

    @Test fun lightAndDarkTonesAreKeptApartAndSurviveReopening() {
        val store = AppStyleStore(context)
        store.setTone(dark = true, tone = SurfaceTone.Oled)
        assertEquals(ToneChoice(light = SurfaceTone.Default, dark = SurfaceTone.Oled), store.tones.value)
        store.setTone(dark = false, tone = SurfaceTone.Warm)
        assertEquals(ToneChoice(SurfaceTone.Warm, SurfaceTone.Oled), AppAppearance.tones)
        val reopened = AppStyleStore(context)
        assertEquals(ToneChoice(SurfaceTone.Warm, SurfaceTone.Oled), reopened.tones.value)
        assertEquals("warm", preferences.getString("tone-light", null))
        assertEquals("oled", preferences.getString("tone-dark", null))
        // Back to Default removes the key: the phone is as if it never chose.
        reopened.setTone(dark = false, tone = SurfaceTone.Default)
        assertFalse(preferences.contains("tone-light"))
        assertEquals(SurfaceTone.Oled, AppStyleStore(context).tones.value.dark)
    }

    @Test fun textSizeAndLoadingStylePersistAndClearAtTheirDefaults() {
        val store = AppStyleStore(context)
        store.setTextSize(TextSize.Large)
        store.setTurnLoadingIcon(TurnLoadingIcon.Pulse)
        store.setTurnLoadingSurface(TurnLoadingSurface.Glow)
        val reopened = AppStyleStore(context)
        assertEquals(TextSize.Large, reopened.textSize.value)
        assertEquals(TurnLoadingStyle(TurnLoadingIcon.Pulse, TurnLoadingSurface.Glow), reopened.turnLoading.value)
        assertEquals(TextSize.Large, AppAppearance.textSize)
        reopened.setTextSize(TextSize.Standard)
        reopened.setTurnLoadingIcon(TurnLoadingIcon.Auto)
        reopened.setTurnLoadingSurface(TurnLoadingSurface.Plain)
        keys.forEach { assertFalse(it, preferences.contains(it)) }
        assertTrue(AppStyleStore(context).turnLoading.value.isDefault)
    }

    @Test fun unknownOrMistypedSavedValuesReadAsTheDefaults() {
        preferences.edit().putString("tone-light", "sepia").putInt("tone-dark", 3).putString("text-size", "huge")
            .putBoolean("turn-loading-icon", true).putString("turn-loading-surface", "neon").commit()
        val store = AppStyleStore(context)
        assertEquals(ToneChoice.Default, store.tones.value)
        assertEquals(TextSize.Standard, store.textSize.value)
        assertEquals(TurnLoadingStyle.Default, store.turnLoading.value)
    }

    @Test fun theWebsSavedIdsReadTheSame() {
        // Slate keeps the web's id "dimmed" (web/src/ui/tone.ts), as the web's earlier dark-only picker saved it.
        assertEquals(SurfaceTone.Slate, SurfaceTone.fromKey("dimmed"))
        assertEquals(listOf("default", "graphite", "dimmed", "warm", "midnight", "oled", "forest", "lavender", "paper"), SurfaceTone.entries.map { it.key })
        assertEquals(listOf("auto", "persona", "arc", "ring", "grid", "pulse"), TurnLoadingIcon.entries.map { it.key })
        assertEquals(listOf("plain", "capsule", "glow"), TurnLoadingSurface.entries.map { it.key })
        assertEquals(listOf("small", "standard", "large"), TextSize.entries.map { it.key })
        assertEquals(TurnLoadingIcon.Auto, TurnLoadingIcon.fromKey(null))
        assertEquals(TurnLoadingSurface.Plain, TurnLoadingSurface.fromKey("bogus"))
        assertFalse(TurnLoadingStyle(surface = TurnLoadingSurface.Capsule).isDefault)
        assertFalse(TurnLoadingStyle(icon = TurnLoadingIcon.Ring).isDefault)
    }

    // ── Tone ──────────────────────────────────────────────

    @Test fun theDefaultToneIsEveryStylesOwnPaletteItself() {
        for (style in AppStyle.entries) for (dark in listOf(false, true)) {
            val base = Palettes.of(style, dark)
            assertSame(base, SurfaceTones.palette(base, SurfaceTone.Default))
        }
    }

    @Test fun aToneReplacesOnlyTheNeutralsOfItsAppearance() {
        val choice = ToneChoice(light = SurfaceTone.Warm, dark = SurfaceTone.Oled)
        assertEquals(SurfaceTone.Warm, choice.of(dark = false))
        assertEquals(SurfaceTone.Oled, choice.of(dark = true))
        for (style in AppStyle.entries) {
            val light = SurfaceTones.palette(Palettes.of(style, false), SurfaceTone.Warm)
            assertEquals(Tokens.Tone.Light.Warm.page, light.background)
            assertEquals(Tokens.Tone.Light.Warm.surface, light.surfaceOpaque)
            assertEquals(Tokens.Tone.Light.Warm.ink, light.ink)
            // The warm light tones bring the web's quieter blue.
            assertEquals(Tokens.Tone.Light.Warm.accent, light.accent)
            val dark = SurfaceTones.palette(Palettes.of(style, true), SurfaceTone.Oled)
            val base = Palettes.of(style, true)
            assertEquals(Tokens.Tone.Dark.Oled.page, dark.background)
            assertEquals(Tokens.Tone.Dark.Oled.ink2, dark.ink2)
            // State colors, the accent (no tone accent in dark) and the bubble keep the style's.
            assertEquals(base.working, dark.working)
            assertEquals(base.needsYou, dark.needsYou)
            assertEquals(base.accent, dark.accent)
            assertEquals(base.userBubble, dark.userBubble)
            assertEquals(base.terminalBackground, dark.terminalBackground)
            // A translucent card keeps its see-through.
            assertEquals(base.surface.alpha, dark.surface.alpha)
        }
    }

    @Test fun everyToneKeepsItsWordsReadableOnItsPageAndCards() {
        for (tone in SurfaceTone.entries.filter { it != SurfaceTone.Default }) for (style in AppStyle.entries) for (dark in listOf(false, true)) {
            val p = SurfaceTones.palette(Palettes.of(style, dark), tone)
            for (ground in listOf(p.background, p.surfaceOpaque, p.surface.compositeOn(p.background))) {
                for ((role, ink) in listOf("ink" to p.ink, "ink2" to p.ink2, "ink3" to p.ink3)) {
                    val ratio = ExtensionThemeColors.contrast(ink, ground)
                    assertTrue("${tone.key} ${style.key} dark=$dark $role $ratio", ratio >= 4.5)
                }
            }
            val onSoft = ExtensionThemeColors.contrast(p.ink, p.accentSoft.compositeOn(p.surfaceOpaque))
            assertTrue("${tone.key} ${style.key} dark=$dark ink on accentSoft $onSoft", onSoft >= 4.5)
        }
    }

    @Test fun theThemeIsTonedOnlyInTheAppearanceItsToneWasChosenFor() {
        AppAppearance.tones = ToneChoice(light = SurfaceTone.Default, dark = SurfaceTone.Midnight)
        var light: PersonaPalette? = null
        var dark: PersonaPalette? = null
        rule.setContent {
            PersonaTheme(darkTheme = false, style = AppStyle.Glass) { light = PersonaTheme.palette }
            PersonaTheme(darkTheme = true, style = AppStyle.Glass) { dark = PersonaTheme.palette }
        }
        rule.waitForIdle()
        assertSame(Palettes.of(AppStyle.Glass, false), light)
        assertEquals(Tokens.Tone.Dark.Midnight.page, dark!!.background)
    }

    @Test fun anExtensionThemeStillGoesOverToneAndThemeColor() {
        AppAppearance.tones = ToneChoice(SurfaceTone.Paper, SurfaceTone.Paper)
        AppAppearance.accent = ThemeColor.Rose.preset
        val role = persona.core.contracts.api.ExtensionTheme("example", "Example", "ocean", "Ocean", mapOf("accent" to "#0059A6"), mapOf("accent" to "#8BC4FF"))
        var palette: PersonaPalette? = null
        rule.setContent {
            CompositionLocalProvider(LocalExtensionRoleTheme provides role) {
                PersonaTheme(darkTheme = false, style = AppStyle.Glass) { palette = PersonaTheme.palette }
            }
        }
        rule.waitForIdle()
        assertEquals(ExtensionThemeColors.palette(role, AppStyle.Glass, false), palette)
    }

    // ── Theme colors ──────────────────────────────────────

    @Test fun eightThemeColorsInTheWebsOrder() {
        assertEquals(listOf("blue", "indigo", "lavender", "rose", "coral", "green", "teal", "lark"), ThemeColor.presets.map { it.key })
        assertEquals(Tokens.Preset.Light.indigo, ThemeColor.Indigo.preset!!.of(false))
        assertEquals(Tokens.Preset.Dark.rose, ThemeColor.Rose.preset!!.of(true))
        assertEquals(Tokens.Preset.Light.green, ThemeColor.Green.preset!!.of(false))
        assertEquals(ThemeColor.Green, ThemeColor.fromKey("green"))
    }

    @Test fun everyThemeColorHoldsItsFloorsOnEveryToneAndStyle() {
        for (tone in SurfaceTone.entries) for (preset in ThemeColor.presets) for (style in AppStyle.entries) for (dark in listOf(false, true)) {
            val base = SurfaceTones.palette(Palettes.of(style, dark), tone)
            val p = ThemeColors.palette(base, preset.preset!!, toned = tone != SurfaceTone.Default)
            val floor = if (base.whiteOnAccent) ThemeColors.LinkFloorIos else 4.5
            for (ground in listOf(p.background, p.surface.compositeOn(p.background), p.surfaceOpaque)) {
                val ratio = ExtensionThemeColors.contrast(p.accent, ground)
                assertTrue("${tone.key} ${preset.key} ${style.key} dark=$dark link $ratio", ratio >= floor)
            }
            if (base.whiteOnAccent && (tone != SurfaceTone.Default || preset in setOf(ThemeColor.Indigo, ThemeColor.Rose, ThemeColor.Green))) {
                val onAccent = ExtensionThemeColors.contrast(p.onAccent, p.accent)
                assertTrue("${tone.key} ${preset.key} dark=$dark white on accent $onAccent", onAccent >= ThemeColors.OnAccentFloorIos)
            }
            assertTrue("${tone.key} ${preset.key} ${style.key} dark=$dark bubble",
                ExtensionThemeColors.contrast(p.userBubbleText ?: p.ink, p.userBubble) >= 4.5)
        }
    }

    // ── Text size ─────────────────────────────────────────

    @Test fun textSizeStepsTheSystemsLadderOnce() {
        assertEquals(1f, TextSize.Standard.applied(1f))
        assertEquals(1.3f, TextSize.Standard.applied(1.3f))
        assertEquals(0.85f, TextSize.Small.applied(1f))
        assertEquals(1.15f, TextSize.Large.applied(1f))
        assertEquals(1.5f, TextSize.Large.applied(1.3f))
        assertEquals(1.15f, TextSize.Small.applied(1.3f))
        // Between two steps: the next one each way.
        assertEquals(1.15f, TextSize.Large.applied(1.1f))
        assertEquals(1f, TextSize.Small.applied(1.1f))
        // At the ends: the foot stays, past the top grows by the last interval.
        assertEquals(0.85f, TextSize.Small.applied(0.85f))
        assertEquals(2.2f, TextSize.Large.applied(2f), 0.0001f)
        assertEquals(1.15f, TextSize.Large.applied(Float.NaN))
    }

    @Test fun standardKeepsTheSystemsDensityObjects() {
        val system = Density(2f, 1f)
        var interfaceDensity: Density? = null
        var reading: Density? = null
        rule.setContent {
            CompositionLocalProvider(LocalDensity provides system) {
                PersonaTheme {
                    interfaceDensity = LocalDensity.current
                    ReadingContent { reading = LocalDensity.current }
                }
            }
        }
        rule.waitForIdle()
        assertSame(system, interfaceDensity)
        assertSame(system, reading)
    }

    @Test fun largeStepsInterfaceAndReadingOnceThroughNestedThemes() {
        AppAppearance.textSize = TextSize.Large
        var outer = 0f
        var nested = 0f
        var nestedReading = 0f
        rule.setContent {
            CompositionLocalProvider(LocalDensity provides Density(2f, 1f)) {
                PersonaTheme {
                    outer = LocalDensity.current.fontScale
                    PersonaTheme(darkTheme = true) {
                        nested = LocalDensity.current.fontScale
                        ReadingContent { nestedReading = LocalDensity.current.fontScale }
                    }
                }
            }
        }
        rule.waitForIdle()
        assertEquals(1.15f, outer)
        assertEquals(1.15f, nested)
        assertEquals(1.15f, nestedReading)
    }

    @Test fun pastTheInterfaceCapReadingWordsStillFollowTheStep() {
        var interfaceScale = 0f
        var readingScale = 0f
        var compactScale = 0f
        rule.setContent {
            CompositionLocalProvider(LocalDensity provides Density(2f, 1.3f), LocalTextSize provides TextSize.Large) {
                PersonaTheme {
                    interfaceScale = LocalDensity.current.fontScale
                    ReadingContent {
                        readingScale = LocalDensity.current.fontScale
                        InterfaceContent { compactScale = LocalDensity.current.fontScale }
                    }
                }
            }
        }
        rule.waitForIdle()
        assertEquals(InterfaceFontScaleCap, interfaceScale)
        assertEquals(1.5f, readingScale)
        assertEquals(InterfaceFontScaleCap, compactScale)
    }

    @Test fun compactDensityLeavesTheTextSizeAlone() {
        LayoutDensity.apply(LayoutDensity.Compact)
        var scale = 0f
        rule.setContent {
            CompositionLocalProvider(LocalDensity provides Density(2f, 1f), LocalTextSize provides TextSize.Small) {
                PersonaTheme { scale = LocalDensity.current.fontScale }
            }
        }
        rule.waitForIdle()
        assertEquals(0.85f, scale)
        assertEquals(LayoutDensity.Compact.scale, LayoutDensity.spaceScale)
    }

    @Test fun aRawWindowKeepsTheSteppedSizeAcrossItsBoundary() {
        var captured: TextDensities? = null
        var restored = 0f
        rule.setContent {
            CompositionLocalProvider(LocalDensity provides Density(2f, 1f), LocalTextSize provides TextSize.Large) {
                PersonaTheme {
                    captured = currentTextDensities()
                    // A dialog's own view puts the system's density back; the retained one wins.
                    CompositionLocalProvider(LocalDensity provides Density(2f, 1f)) {
                        RetainedTextDensity(captured) { restored = LocalDensity.current.fontScale }
                    }
                }
            }
        }
        rule.waitForIdle()
        assertTrue(captured != null)
        assertEquals(1.15f, restored)
    }
}
