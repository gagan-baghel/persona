package persona.core.designsystem

import androidx.annotation.StringRes
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.clearAndSetSemantics

/**
 * Settings › Appearance › Tone (#32656, the web's `web/src/ui/tone.ts`): the neutral palette of one appearance, chosen apart
 * for light and dark. [Default] adds nothing: every style keeps its own page, cards, lines and ink, so the app is what it
 * was. The others replace only those neutrals (generated `Tokens.Tone`, from `spec/tokens/color.tone.json`); state
 * colors, the user's bubble and the terminal keep theirs. [Slate] keeps the web's id `dimmed`, so a choice reads the same.
 */
enum class SurfaceTone(val key: String, @StringRes val labelRes: Int) {
    Default("default", R.string.designsystem_tone_default),
    Graphite("graphite", R.string.designsystem_tone_graphite),
    Slate("dimmed", R.string.designsystem_tone_slate),
    Warm("warm", R.string.designsystem_tone_warm),
    Midnight("midnight", R.string.designsystem_tone_midnight),
    Oled("oled", R.string.designsystem_tone_oled),
    Forest("forest", R.string.designsystem_tone_forest),
    Lavender("lavender", R.string.designsystem_tone_lavender),
    Paper("paper", R.string.designsystem_tone_paper);

    val label: String @Composable get() = stringResource(labelRes)

    companion object {
        fun fromKey(key: String?): SurfaceTone = entries.firstOrNull { it.key == key } ?: Default
    }
}

/** The tone of each appearance; the one in use depends on light or dark, never on which one was picked last. */
@Immutable
data class ToneChoice(val light: SurfaceTone = SurfaceTone.Default, val dark: SurfaceTone = SurfaceTone.Default) {
    fun of(dark: Boolean): SurfaceTone = if (dark) this.dark else light

    companion object {
        val Default = ToneChoice()
    }
}

/** A preview's tones over the app's ([AppAppearance.tones]); null: the app's. */
val LocalToneChoice = staticCompositionLocalOf<ToneChoice?> { null }

/** One tone's neutrals: the web's `--tone-canvas`, `--tone-page`, `--surface`, `--inset`, `--hover`, lines, inks and its accent. */
@Immutable
internal data class ToneColors(
    val canvas: Color, val page: Color, val surface: Color, val inset: Color, val hover: Color,
    val line: Color, val lineStrong: Color, val ink: Color, val ink2: Color, val ink3: Color,
    /** The web's quieter blue for the warm light tones (`--accent` there); null keeps the style's. */
    val accent: Color? = null,
)

internal fun SurfaceTone.colors(dark: Boolean): ToneColors? = if (dark) darkColors() else lightColors()

private fun SurfaceTone.lightColors(): ToneColors? = when (this) {
    SurfaceTone.Default -> null
    SurfaceTone.Graphite -> with(Tokens.Tone.Light.Graphite) { ToneColors(canvas, page, surface, inset, hover, line, lineStrong, ink, ink2, ink3) }
    SurfaceTone.Slate -> with(Tokens.Tone.Light.Dimmed) { ToneColors(canvas, page, surface, inset, hover, line, lineStrong, ink, ink2, ink3) }
    SurfaceTone.Warm -> with(Tokens.Tone.Light.Warm) { ToneColors(canvas, page, surface, inset, hover, line, lineStrong, ink, ink2, ink3, accent) }
    SurfaceTone.Midnight -> with(Tokens.Tone.Light.Midnight) { ToneColors(canvas, page, surface, inset, hover, line, lineStrong, ink, ink2, ink3) }
    SurfaceTone.Oled -> with(Tokens.Tone.Light.Oled) { ToneColors(canvas, page, surface, inset, hover, line, lineStrong, ink, ink2, ink3) }
    SurfaceTone.Forest -> with(Tokens.Tone.Light.Forest) { ToneColors(canvas, page, surface, inset, hover, line, lineStrong, ink, ink2, ink3, accent) }
    SurfaceTone.Lavender -> with(Tokens.Tone.Light.Lavender) { ToneColors(canvas, page, surface, inset, hover, line, lineStrong, ink, ink2, ink3, accent) }
    SurfaceTone.Paper -> with(Tokens.Tone.Light.Paper) { ToneColors(canvas, page, surface, inset, hover, line, lineStrong, ink, ink2, ink3, accent) }
}

private fun SurfaceTone.darkColors(): ToneColors? = when (this) {
    SurfaceTone.Default -> null
    SurfaceTone.Graphite -> with(Tokens.Tone.Dark.Graphite) { ToneColors(canvas, page, surface, inset, hover, line, lineStrong, ink, ink2, ink3) }
    SurfaceTone.Slate -> with(Tokens.Tone.Dark.Dimmed) { ToneColors(canvas, page, surface, inset, hover, line, lineStrong, ink, ink2, ink3) }
    SurfaceTone.Warm -> with(Tokens.Tone.Dark.Warm) { ToneColors(canvas, page, surface, inset, hover, line, lineStrong, ink, ink2, ink3) }
    SurfaceTone.Midnight -> with(Tokens.Tone.Dark.Midnight) { ToneColors(canvas, page, surface, inset, hover, line, lineStrong, ink, ink2, ink3) }
    SurfaceTone.Oled -> with(Tokens.Tone.Dark.Oled) { ToneColors(canvas, page, surface, inset, hover, line, lineStrong, ink, ink2, ink3) }
    SurfaceTone.Forest -> with(Tokens.Tone.Dark.Forest) { ToneColors(canvas, page, surface, inset, hover, line, lineStrong, ink, ink2, ink3) }
    SurfaceTone.Lavender -> with(Tokens.Tone.Dark.Lavender) { ToneColors(canvas, page, surface, inset, hover, line, lineStrong, ink, ink2, ink3) }
    SurfaceTone.Paper -> with(Tokens.Tone.Dark.Paper) { ToneColors(canvas, page, surface, inset, hover, line, lineStrong, ink, ink2, ink3) }
}

object SurfaceTones {
    /**
     * [base] with [tone]'s neutrals: the page, the cards (a translucent card keeps its own see-through), the fills, lines
     * and inks, and what was drawn from them (the action button's ink, words on a marker, inline code and file chips).
     * A fill the style keeps translucent (Glass's wells and pressed fills) stays as it is: it already takes the tone
     * through what is behind it. The warm light tones bring the web's quieter blue for the accent; a theme color still
     * goes over it ([ThemeColors.palette]). [SurfaceTone.Default] returns [base] itself.
     */
    fun palette(base: PersonaPalette, tone: SurfaceTone): PersonaPalette {
        val t = tone.colors(base.dark) ?: return base
        fun opaque(baseColor: Color, toneColor: Color) = if (baseColor.alpha < 1f) baseColor else toneColor
        val sunken = opaque(base.sunken, t.inset)
        val surface = if (base.surface.alpha < 1f) t.surface.copy(alpha = base.surface.alpha) else t.surface
        var p = base.copy(
            background = t.page,
            surface = surface,
            surfaceOpaque = t.surface,
            surfaceStrong = opaque(base.surfaceStrong, t.hover),
            sunken = sunken,
            line = opaque(base.line, t.line),
            ink = t.ink,
            ink2 = t.ink2,
            ink3 = t.ink3,
            action = if (base.action == base.ink) t.ink else base.action,
            onAction = if (base.onAction == base.background) t.page else base.onAction,
            onMarker = if (base.onMarker == base.ink) t.ink else base.onMarker,
            fileChipMeta = if (base.fileChipMeta == base.ink2) t.ink2 else base.fileChipMeta,
            inlineCodeFill = if (base.inlineCodeFill == base.sunken) sunken else base.inlineCodeFill,
            codeSurface = if (base.codeSurface == base.sunken) sunken else base.codeSurface,
            fileChipFill = chipFill(base.link, t.surface, base.dark).takeIf { base.fileChipFill == chipFill(base.link, base.surfaceOpaque, base.dark) }
                ?: base.fileChipFill,
            fileChipBorder = chipBorder(base.link, t.surface, base.dark).takeIf { base.fileChipBorder == chipBorder(base.link, base.surfaceOpaque, base.dark) }
                ?: base.fileChipBorder,
        )
        val accent = t.accent ?: return p
        val softAlpha = if (p.accentSoft.alpha < 1f) p.accentSoft.alpha else if (p.dark) 0.16f else 0.12f
        val soft = accent.copy(alpha = softAlpha)
        val derivedChips = p.fileChipFill == chipFill(p.link, p.surfaceOpaque, p.dark) &&
            p.fileChipBorder == chipBorder(p.link, p.surfaceOpaque, p.dark)
        p = p.copy(
            accent = accent,
            link = if (p.link == p.accent) accent else p.link,
            accentSoft = soft,
            marker = if (p.marker == p.accentSoft) soft else p.marker,
            quoteBar = if (p.quoteBar == p.accent) accent else p.quoteBar,
            quoteFill = if (p.quoteFill == p.accentSoft) soft else p.quoteFill,
            quoteMark = if (p.quoteMark == p.accent) accent else p.quoteMark,
        )
        if (!derivedChips) return p
        return p.copy(fileChipFill = chipFill(p.link, p.surfaceOpaque, p.dark), fileChipBorder = chipBorder(p.link, p.surfaceOpaque, p.dark))
    }

    private fun chipFill(link: Color, surface: Color, dark: Boolean) = link.copy(alpha = if (dark) 0.14f else 0.08f).compositeOn(surface)
    private fun chipBorder(link: Color, surface: Color, dark: Boolean) = link.copy(alpha = if (dark) 0.28f else 0.20f).compositeOn(surface)
}

/**
 * What [tone] looks like in one appearance, for its picker: a disc of its page with its card in the lower half and a dot of
 * its ink, drawn over the current style's palette ([SurfaceTone.Default] shows the style's own). A picture: the option's
 * name says which tone it is.
 */
@Composable
fun ToneSwatch(tone: SurfaceTone, dark: Boolean, modifier: Modifier = Modifier) {
    val p = SurfaceTones.palette(Palettes.of(PersonaTheme.style, dark), tone)
    val edge = p.line.compositeOn(p.surfaceOpaque)
    Canvas(modifier.size(Tokens.Size.wellXS).clearAndSetSemantics {}) {
        val stroke = Tokens.Size.line.toPx()
        drawCircle(p.background)
        drawArc(p.surfaceOpaque, 0f, 180f, useCenter = true)
        drawCircle(p.ink, radius = Tokens.Size.dotS.toPx() / 2)
        drawCircle(edge, radius = size.minDimension / 2 - stroke / 2, style = Stroke(stroke))
    }
}
