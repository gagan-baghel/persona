package persona.core.designsystem

import androidx.annotation.StringRes
import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.RowScope
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.State
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import kotlin.math.abs
import kotlin.math.max

/**
 * Settings › Appearance › Processing & working status › Loading indicator (#32656, the web's `turn-loading-style.ts`).
 * [Auto], the default, keeps each place's own indicator (the typing dots, the spinner); the others draw the web's marks
 * in every place that shows Persona processing or an agent working. Every one holds still with Reduce Motion.
 */
enum class TurnLoadingIcon(val key: String, @StringRes val labelRes: Int) {
    Auto("auto", R.string.designsystem_turn_loading_icon_auto),
    Persona("persona", R.string.designsystem_turn_loading_icon_persona),
    Arc("arc", R.string.designsystem_turn_loading_icon_arc),
    Ring("ring", R.string.designsystem_turn_loading_icon_ring),
    Grid("grid", R.string.designsystem_turn_loading_icon_grid),
    Pulse("pulse", R.string.designsystem_turn_loading_icon_pulse);

    val label: String @Composable get() = stringResource(labelRes)

    companion object {
        val Default = Auto
        fun fromKey(key: String?): TurnLoadingIcon = entries.firstOrNull { it.key == key } ?: Default
    }
}

/** Processing & working status › Capsule background: none (the default), a flat neutral capsule, or one with a warm tint while working. */
enum class TurnLoadingSurface(val key: String, @StringRes val labelRes: Int) {
    Plain("plain", R.string.designsystem_turn_loading_surface_plain),
    Capsule("capsule", R.string.designsystem_turn_loading_surface_capsule),
    Glow("glow", R.string.designsystem_turn_loading_surface_glow);

    val label: String @Composable get() = stringResource(labelRes)

    companion object {
        val Default = Plain
        fun fromKey(key: String?): TurnLoadingSurface = entries.firstOrNull { it.key == key } ?: Default
    }
}

/** Both choices together; [isDefault] draws every indicator exactly as before. */
@Immutable
data class TurnLoadingStyle(
    val icon: TurnLoadingIcon = TurnLoadingIcon.Default,
    val surface: TurnLoadingSurface = TurnLoadingSurface.Default,
) {
    val isDefault: Boolean get() = icon == TurnLoadingIcon.Auto && surface == TurnLoadingSurface.Plain

    companion object {
        val Default = TurnLoadingStyle()
    }
}

/** A preview's choice over the app's ([AppAppearance.turnLoading]); null: the app's. */
val LocalTurnLoadingStyle = staticCompositionLocalOf<TurnLoadingStyle?> { null }

/** The working indicator chosen for this window. */
@Composable
fun currentTurnLoadingStyle(): TurnLoadingStyle = LocalTurnLoadingStyle.current ?: AppAppearance.turnLoading

/**
 * The leading mark of a working or processing line: [TurnLoadingIcon.Auto] the typing dots, Avatar the persona's face,
 * Amber Arc a turning arc in the working color, Minimal Ring the quiet spinner, Pixel Grid a 3 × 3 grid lit in turn,
 * Pulse Dot a breathing dot in a halo. While [working] is false (received, not started) the marks take the quiet ink.
 * A picture: screen readers read the words beside it.
 */
@Composable
fun TurnLoadingMark(icon: TurnLoadingIcon, modifier: Modifier = Modifier, working: Boolean = true) {
    val palette = PersonaTheme.palette
    val tint = if (working) palette.working.dot else palette.ink3
    Box(modifier.clearAndSetSemantics {}, contentAlignment = Alignment.Center) {
        when (icon) {
            TurnLoadingIcon.Auto -> TypingDots()
            TurnLoadingIcon.Persona -> PersonaFace(if (working) PersonaState.Working else PersonaState.Thinking, size = Tokens.Size.iconXS)
            TurnLoadingIcon.Arc -> ArcMark(tint)
            TurnLoadingIcon.Ring -> JSpinner(Modifier.size(Tokens.Size.markS), color = palette.ink3, stroke = Tokens.Android.Size.spinnerStroke)
            TurnLoadingIcon.Grid -> GridMark(tint)
            TurnLoadingIcon.Pulse -> PulseMark(tint)
        }
    }
}

/**
 * What a working line sits in ([TurnLoadingSurface]): nothing, a flat capsule on the card color with a hairline, or the
 * same capsule washed with the working color while [working] (the web's 7 % fill and 18 % edge).
 */
@Composable
fun TurnLoadingCapsule(
    surface: TurnLoadingSurface,
    modifier: Modifier = Modifier,
    working: Boolean = true,
    content: @Composable RowScope.() -> Unit,
) {
    val palette = PersonaTheme.palette
    val edge = palette.line.compositeOn(palette.surfaceOpaque)
    val warm = surface == TurnLoadingSurface.Glow && working
    val frame = if (surface == TurnLoadingSurface.Plain) Modifier else {
        val fill = if (warm) palette.working.dot.copy(alpha = 0.07f).compositeOn(palette.surfaceOpaque) else palette.surfaceOpaque
        val border = if (warm) palette.working.dot.copy(alpha = 0.18f).compositeOn(edge) else edge
        Modifier.clip(CircleShape).background(fill).border(Tokens.Size.line, border, CircleShape)
            .heightIn(min = Tokens.Size.wellXS).padding(start = Tokens.Space.s, end = Tokens.Space.m, top = Tokens.Space.xxs, bottom = Tokens.Space.xxs)
    }
    Row(
        modifier.then(frame),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(if (surface == TurnLoadingSurface.Plain) Tokens.Space.sm else Tokens.Space.s),
        content = content,
    )
}

/** A working line drawn with the chosen [style]: its mark and words, in its capsule. */
@Composable
fun TurnLoadingLine(text: String, style: TurnLoadingStyle, modifier: Modifier = Modifier, working: Boolean = true) {
    val plain = style.surface == TurnLoadingSurface.Plain
    Row(modifier.fillMaxWidth().semantics(mergeDescendants = true) {}, verticalAlignment = Alignment.CenterVertically) {
        TurnLoadingCapsule(style.surface, Modifier.weight(1f, fill = false), working) {
            TurnLoadingMark(style.icon, working = working)
            Text(text, Modifier.weight(1f, fill = false), style = PersonaTheme.type.callout, color = PersonaTheme.palette.ink2,
                maxLines = if (plain) Int.MAX_VALUE else 2, overflow = TextOverflow.Ellipsis)
        }
    }
}

/** A value that runs 0 → 1 over one [PersonaMotion.breathe] (back and forth when [reverse]), or holds [still] with Reduce Motion. */
@Composable
private fun loopPhase(label: String, still: Float, reverse: Boolean = false): State<Float> =
    if (PersonaTheme.reduceMotion) remember { mutableFloatStateOf(still) }
    else rememberInfiniteTransition(label = label).animateFloat(0f, 1f,
        infiniteRepeatable(tween(PersonaTheme.motion.breathe, easing = LinearEasing), if (reverse) RepeatMode.Reverse else RepeatMode.Restart),
        label = "$label-phase")

/** The web's amber arc: a faint ring and a turning arc in [tint]; at rest it points up. */
@Composable
private fun ArcMark(tint: Color) {
    val phase = loopPhase("turn-arc", still = 0f)
    Canvas(Modifier.size(Tokens.Size.markS)) {
        val width = Tokens.Android.Size.spinnerStroke.toPx()
        val inset = width / 2
        val arc = Size(size.width - width, size.height - width)
        drawArc(tint.copy(alpha = 0.2f), 0f, 360f, false, Offset(inset, inset), arc, style = Stroke(width))
        drawArc(tint, phase.value * 360f - 90f, 100f, false, Offset(inset, inset), arc, style = Stroke(width, cap = StrokeCap.Round))
    }
}

/** The web's pixel grid: nine cells, a light running through them in reading order; still, the center and corners lit. */
@Composable
private fun GridMark(tint: Color) {
    val phase = loopPhase("turn-grid", still = -1f)
    Canvas(Modifier.size(Tokens.Size.markS)) {
        val cell = size.width / 4f
        val gap = cell / 2f
        val lit = phase.value * GridCells
        for (i in 0 until GridCells) {
            val alpha = if (lit < 0f) {
                if (i % 2 == 0) 1f else 0.35f
            } else {
                val d = abs(lit - i).let { minOf(it, GridCells - it) }
                0.25f + 0.75f * max(0f, 1f - d / 2f)
            }
            val x = (i % 3) * (cell + gap)
            val y = (i / 3) * (cell + gap)
            drawRect(tint.copy(alpha = tint.alpha * alpha), Offset(x, y), Size(cell, cell))
        }
    }
}

/** The web's pulse dot: a dot in a soft halo that breathe together; still, at full strength. */
@Composable
private fun PulseMark(tint: Color) {
    val breath = loopPhase("turn-pulse", still = 1f, reverse = true)
    Box(Modifier.size(Tokens.Size.markS), contentAlignment = Alignment.Center) {
        Canvas(Modifier.size(Tokens.Size.markS).graphicsLayer { alpha = 0.4f + 0.6f * breath.value }) {
            drawCircle(Brush.radialGradient(listOf(tint.copy(alpha = 0.32f), tint.copy(alpha = 0f))))
        }
        Box(Modifier.size(Tokens.Size.dotS).graphicsLayer { alpha = 0.55f + 0.45f * breath.value }.clip(CircleShape).background(tint))
    }
}

private const val GridCells = 9
