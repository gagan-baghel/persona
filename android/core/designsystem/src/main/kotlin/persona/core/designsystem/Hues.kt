package persona.core.designsystem

import androidx.compose.ui.graphics.Color

// Named colours (an extension's `Color`, UI version 6, docs/extensions.md "UI version 6"): a category, not a meaning (that is
// Tone). Each has a solid [StatusColors.dot] for icons, lines and an on tile's edge (3:1 on the page in every style), a
// [StatusColors.text] for a badge's words (4.5:1), a [StatusColors.tint] wash and the ink on the solid colour. Text of a
// page is never drawn in them.

/** The eleven named colours an extension may pick. */
enum class JHue { Red, Orange, Amber, Yellow, Green, Teal, Blue, Indigo, Purple, Pink, Gray;

    companion object {
        /** The extension's name for it (`red`, `amber`…); one this app does not know is none (the quiet ink). */
        fun of(name: String?): JHue? = entries.firstOrNull { it.name.equals(name, ignoreCase = true) }
    }
}

private class HueValues(val dot: Color, val text: Color)

private fun rgb(value: Long) = Color(0xFF000000L or value)

private val LightHues = mapOf(
    JHue.Red to HueValues(rgb(0xD63A30), rgb(0xB3261E)),
    JHue.Orange to HueValues(rgb(0xD9590C), rgb(0xA84300)),
    JHue.Amber to HueValues(rgb(0xB87A00), rgb(0x8A5A00)),
    JHue.Yellow to HueValues(rgb(0xA68A00), rgb(0x6E5A00)),
    JHue.Green to HueValues(rgb(0x258A4F), rgb(0x1D7A4C)),
    JHue.Teal to HueValues(rgb(0x0E8A84), rgb(0x0B6E69)),
    JHue.Blue to HueValues(rgb(0x2E6FD0), rgb(0x2259B0)),
    JHue.Indigo to HueValues(rgb(0x4F55D9), rgb(0x3E43B8)),
    JHue.Purple to HueValues(rgb(0x7A5AF8), rgb(0x6544D6)),
    JHue.Pink to HueValues(rgb(0xD6337A), rgb(0xAD2662)),
    JHue.Gray to HueValues(rgb(0x7C7C82), rgb(0x5E5E62)),
)

private val DarkHues = mapOf(
    JHue.Red to HueValues(rgb(0xFF6B61), rgb(0xFF8A82)),
    JHue.Orange to HueValues(rgb(0xFF9F0A), rgb(0xFFB04A)),
    JHue.Amber to HueValues(rgb(0xFFC233), rgb(0xFFD066)),
    JHue.Yellow to HueValues(rgb(0xFFE14D), rgb(0xFFE97A)),
    JHue.Green to HueValues(rgb(0x4CC38A), rgb(0x6FD6A1)),
    JHue.Teal to HueValues(rgb(0x3CC9C0), rgb(0x6EDCD5)),
    JHue.Blue to HueValues(rgb(0x5B9BFF), rgb(0x8AB8FF)),
    JHue.Indigo to HueValues(rgb(0x8088FF), rgb(0xA3A9FF)),
    JHue.Purple to HueValues(rgb(0x9D8BFF), rgb(0xB9ACFF)),
    JHue.Pink to HueValues(rgb(0xFF6FA8), rgb(0xFF95BF)),
    JHue.Gray to HueValues(rgb(0x98989F), rgb(0xB5B5BB)),
)

/** How strongly an on tile, a badge or an icon's well is washed in its colour. */
const val HueTintAlpha = 0.14f

/** [hue] in this palette's mode; dark washes a little more, or the tint vanishes into the page. */
fun PersonaPalette.hue(hue: JHue): StatusColors {
    val values = (if (dark) DarkHues else LightHues).getValue(hue)
    val alpha = if (dark) HueTintAlpha + 0.04f else HueTintAlpha
    return StatusColors(values.dot, values.text, values.dot.copy(alpha = alpha), ExtensionThemeColors.on(values.dot))
}

/** A named colour, or the quiet ink when none (or one this app does not know). */
fun PersonaPalette.hueOr(hue: JHue?, quiet: Color = ink2): Color = hue?.let { hue(it).dot } ?: quiet

/**
 * v3.5 Borderless Seamless Flat + 90/8/2 Semantic Color tokens shared across Glass, Brief, and Board
 * for Intelligent Chat UI cards, UI v14 reactive primitives, and `--p-*` HTML sandbox injection.
 */
@androidx.compose.runtime.Immutable
data class EditorialV35Palette(
    val dark: Boolean,
    val page: Color,
    val card: Color,
    val inset: Color,
    val hover: Color,
    val ink: Color,
    val onInk: Color,
    val ink2: Color,
    val ink3: Color,
    val border: Color,
    val borderStrong: Color,
    /** Muted Slate-Indigo: slider fill/thumb, Seg 1 cell_strip, active matrix wash base, `--p-accent`. */
    val slateIndigo: Color,
    /** Muted Slate-Indigo formula numerator ink. */
    val slateFormula: Color,
    /** Active matrix tile readout ink. */
    val slateTileReadout: Color,
    /** Borderless active matrix tile wash (8.5%-14.5% light / 12%-20% dark). */
    val slateTileWash: Color,
    /** Stronger borderless active matrix tile wash. */
    val slateTileWashStrong: Color,
    /** Warm Ochre-Sand: Seg 2 cell_strip (KV Cache), caution dot, `--p-orange`. */
    val ochreSand: Color,
    /** Warm Ochre-Sand formula denominator KV ink. */
    val ochreFormula: Color,
    /** Muted Botanical Teal-Sage: healthy status dot, Roofline fill bar, `--p-green`. */
    val tealSage: Color,
    /** Muted Botanical Teal-Sage formula result ink. */
    val tealFormula: Color,
    /** Subtle borderless formula result wash (9% light / 13% dark). */
    val tealResultWash: Color,
    /** Muted Terracotta: 1.5dp vertical Roofline ridge tick, plain ridge caption, danger dot, `--p-red`. */
    val terracotta: Color,
    /** Muted Iris: `--p-ai`. */
    val iris: Color,
    /** Subtle horizontal fraction rule ink. */
    val fractionLine: Color,
    /** Subtle borderless inactive matrix tile fill. */
    val tileIdle: Color,
)

object EditorialV35 {
    val Light = EditorialV35Palette(
        dark = false,
        page = rgb(0xFFFFFF),
        card = rgb(0xF6F6F4),
        inset = rgb(0xECECE8),
        hover = rgb(0xE4E4DF),
        ink = rgb(0x18181B),
        onInk = rgb(0xFFFFFF),
        ink2 = rgb(0x6E6E75),
        ink3 = rgb(0x9A9AA2),
        border = rgb(0xE6E6E2),
        borderStrong = rgb(0xD6D6D0),
        slateIndigo = rgb(0x3B6399),
        slateFormula = rgb(0x33578A),
        slateTileReadout = rgb(0x355786),
        slateTileWash = rgb(0x3B6399).copy(alpha = 0.115f),
        slateTileWashStrong = rgb(0x3B6399).copy(alpha = 0.145f),
        ochreSand = rgb(0xC98A55),
        ochreFormula = rgb(0x9F6634),
        tealSage = rgb(0x397867),
        tealFormula = rgb(0x2D6455),
        tealResultWash = rgb(0x397867).copy(alpha = 0.09f),
        terracotta = rgb(0xBF6550),
        iris = rgb(0x6D62A6),
        fractionLine = rgb(0x18181B).copy(alpha = 0.22f),
        tileIdle = rgb(0xECECE8).copy(alpha = 0.72f),
    )

    val Dark = EditorialV35Palette(
        dark = true,
        page = rgb(0x0F0F11),
        card = rgb(0x18181B),
        inset = rgb(0x222226),
        hover = rgb(0x2A2A2F),
        ink = rgb(0xF0F0F2),
        onInk = rgb(0x111113),
        ink2 = rgb(0xA1A1AA),
        ink3 = rgb(0x6C6C74),
        border = rgb(0x27272B),
        borderStrong = rgb(0x36363C),
        slateIndigo = rgb(0x729AD1),
        slateFormula = rgb(0x84A8DC),
        slateTileReadout = rgb(0x98B8E3),
        slateTileWash = rgb(0x729AD1).copy(alpha = 0.16f),
        slateTileWashStrong = rgb(0x729AD1).copy(alpha = 0.20f),
        ochreSand = rgb(0xD89F6E),
        ochreFormula = rgb(0xE2B287),
        tealSage = rgb(0x5DA590),
        tealFormula = rgb(0x7AC0AB),
        tealResultWash = rgb(0x5DA590).copy(alpha = 0.13f),
        terracotta = rgb(0xDC8671),
        iris = rgb(0x9C92D4),
        fractionLine = rgb(0xF0F0F2).copy(alpha = 0.22f),
        tileIdle = rgb(0x222226).copy(alpha = 0.72f),
    )

    fun of(dark: Boolean): EditorialV35Palette = if (dark) Dark else Light
}
