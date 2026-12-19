package persona.feature.settings

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Slider
import androidx.compose.material3.SliderState
import androidx.compose.material3.Text
import androidx.compose.material3.minimumInteractiveComponentSize
import androidx.compose.runtime.Composable
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.remember
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.DrawScope
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextMeasurer
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.drawText
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.rememberTextMeasurer
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.doubleOrNull
import persona.core.contracts.api.ExtensionView
import persona.core.contracts.api.ExtensionViewItem
import persona.core.contracts.generated.ExtensionCellItem
import persona.core.contracts.generated.ExtensionCellStripComponent
import persona.core.contracts.generated.ExtensionControlBarComponent
import persona.core.contracts.generated.ExtensionDiagramComponent
import persona.core.contracts.generated.ExtensionDiagramNode
import persona.core.contracts.generated.ExtensionDiagramNodeKind
import persona.core.contracts.generated.ExtensionFormulaComponent
import persona.core.contracts.generated.ExtensionFormulaTerm
import persona.core.contracts.generated.ExtensionFormulaTermKind
import persona.core.contracts.generated.ExtensionMatrixGridComponent
import persona.core.designsystem.EditorialV35
import persona.core.designsystem.EditorialV35Palette
import persona.core.designsystem.JSparkline
import persona.core.designsystem.JSpinner
import persona.core.designsystem.JStat
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.Tone
import persona.core.designsystem.rollingText
import persona.core.designsystem.splitStatValue
import persona.core.domain.views.AssistantCard
import persona.core.domain.views.ViewExpr
import kotlin.math.abs
import kotlin.math.acos
import kotlin.math.ceil
import kotlin.math.cos
import kotlin.math.sin
import kotlin.math.sqrt
import kotlin.math.tan
import kotlin.math.roundToInt

/** Live client-local UI v14 reactive model state supplied by [AssistantViewCard] or a v14 view host. */
@Immutable
internal data class ReactiveViewModelState(
    val model: Map<String, JsonElement> = emptyMap(),
    val onBind: (bind: String, value: JsonElement) -> Unit = { _, _ -> },
    val interactive: Boolean = true,
)

internal val LocalReactiveViewModel = staticCompositionLocalOf { ReactiveViewModelState() }

internal fun ExtensionView.bindFields(model: Map<String, JsonElement>, drafts: Map<String, String>): Map<String, JsonElement> {
    if (drafts.isEmpty()) return model
    var result = model
    for (section in sections) for (item in section.items) {
        val binding = item.bind ?: continue
        if (item.type != "field" || item.kind == "secret") continue
        val value = drafts[item.name] ?: continue
        val input = if (item.kind == "toggle") JsonPrimitive(value == "true") else JsonPrimitive(value)
        result = ViewExpr.applyControlBind(result, binding, input)
    }
    return result
}

/** True when rendering inside a unified v3.5 borderless flat editorial card container. */
internal val LocalIntelligentCardSurface = staticCompositionLocalOf { false }

private const val V35Tabular = "tnum"

private val UnifiedV35ItemTypes = setOf("control_bar", "diagram", "matrix_grid", "cell_strip", "formula")

internal fun isUnifiedV35Card(card: AssistantCard, page: ExtensionView): Boolean {
    val hasHtml = page.sections.any { s -> s.items.any { it.type == "html" } }
    if (hasHtml) return false
    if (card.model.isNotEmpty()) return true
    return page.sections.any { s -> s.items.any { it.type in UnifiedV35ItemTypes } }
}

/** Unified borderless flat v3.5 outer card: `20.dp` radius, neutral card surface, zero border, zero shadow. */
@Composable
internal fun IntelligentCardContainer(
    modifier: Modifier = Modifier,
    content: @Composable ColumnScope.() -> Unit,
) {
    val v35 = EditorialV35.of(PersonaTheme.palette.dark)
    val cardShape = RoundedCornerShape(Tokens.Radius.Standard.bubble)
    Column(
        modifier
            .fillMaxWidth()
            .clip(cardShape)
            .background(v35.card)
            .padding(horizontal = Tokens.Radius.Standard.bubble, vertical = Tokens.Space.l),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.l),
        content = content,
    )
}

/** Wraps a standalone v14 block in a borderless flat card only when rendered outside a unified card. */
@Composable
private fun V35BlockSurface(
    modifier: Modifier,
    compact: Boolean,
    content: @Composable ColumnScope.() -> Unit,
) {
    if (compact || LocalIntelligentCardSurface.current || LocalExtensionCard.current) {
        Column(modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(Tokens.Space.s), content = content)
    } else {
        IntelligentCardContainer(modifier, content)
    }
}

private fun resolveV35SegmentColor(
    v35: EditorialV35Palette,
    toneName: String?,
    colorName: String?,
    index: Int,
    active: Boolean,
): Color {
    if (!active) return v35.tileIdle
    when (colorName?.lowercase()) {
        "blue", "indigo" -> return v35.slateIndigo
        "amber", "orange", "yellow" -> return v35.ochreSand
        "green", "teal" -> return v35.tealSage
        "red", "pink" -> return v35.terracotta
        "purple" -> return v35.iris
        "gray" -> return v35.ink3
    }
    when (toneName?.lowercase()) {
        "positive" -> return v35.tealSage
        "caution" -> return v35.ochreSand
        "danger" -> return v35.terracotta
        "neutral" -> return v35.ink3
    }
    return when (index) {
        0 -> v35.slateIndigo
        1 -> v35.ochreSand
        2 -> v35.tealSage
        else -> v35.ink3
    }
}

private fun resolveV35VectorColor(
    v35: EditorialV35Palette,
    toneName: String?,
    colorName: String?,
    opacity: Float,
): Color? {
    val base = when (colorName?.lowercase()) {
        "red", "pink" -> v35.terracotta
        "green", "teal" -> v35.tealSage
        "amber", "orange", "yellow" -> v35.ochreSand
        "blue", "indigo" -> v35.slateIndigo
        "purple" -> v35.iris
        "gray" -> v35.ink3
        else -> when (toneName?.lowercase()) {
            "positive" -> v35.tealSage
            "caution" -> v35.ochreSand
            "danger" -> v35.terracotta
            "neutral" -> v35.ink3
            else -> null
        }
    } ?: return null
    return base.copy(alpha = (base.alpha * opacity).coerceIn(0f, 1f))
}

private data class MatrixTileColors(val wash: Color, val ink: Color)

private fun resolveV35MatrixTile(
    v35: EditorialV35Palette,
    toneName: String?,
    colorName: String?,
    active: Boolean,
): MatrixTileColors {
    if (!active) return MatrixTileColors(wash = v35.tileIdle, ink = v35.ink3)
    val washAlpha = if (v35.dark) 0.14f else 0.10f
    return when {
        colorName.equals("blue", ignoreCase = true) || colorName.equals("indigo", ignoreCase = true) ->
            MatrixTileColors(wash = v35.slateTileWash, ink = v35.slateTileReadout)
        toneName.equals("positive", ignoreCase = true) || colorName.equals("green", ignoreCase = true) || colorName.equals("teal", ignoreCase = true) ->
            MatrixTileColors(wash = v35.tealResultWash, ink = v35.tealFormula)
        toneName.equals("caution", ignoreCase = true) || colorName.equals("amber", ignoreCase = true) || colorName.equals("orange", ignoreCase = true) ->
            MatrixTileColors(wash = v35.ochreSand.copy(alpha = washAlpha), ink = v35.ochreFormula)
        toneName.equals("danger", ignoreCase = true) || colorName.equals("red", ignoreCase = true) ->
            MatrixTileColors(wash = v35.terracotta.copy(alpha = washAlpha), ink = v35.terracotta)
        colorName.equals("purple", ignoreCase = true) ->
            MatrixTileColors(wash = v35.iris.copy(alpha = washAlpha), ink = v35.iris)
        else -> MatrixTileColors(wash = v35.slateTileWash, ink = v35.slateTileReadout)
    }
}

private fun resolveV35FormulaInk(
    v35: EditorialV35Palette,
    toneName: String?,
    colorName: String?,
    inFraction: Boolean,
    isDenominator: Boolean,
): Color {
    when (colorName?.lowercase()) {
        "blue", "indigo" -> return v35.slateFormula
        "amber", "orange", "yellow" -> return v35.ochreFormula
        "green", "teal" -> return v35.tealFormula
        "red", "pink" -> return v35.terracotta
        "purple" -> return v35.iris
    }
    when (toneName?.lowercase()) {
        "positive" -> return v35.tealFormula
        "caution" -> return v35.ochreFormula
        "danger" -> return v35.terracotta
    }
    return when {
        inFraction && isDenominator -> v35.ochreFormula
        inFraction -> v35.slateFormula
        else -> v35.ink
    }
}

private fun resolveV35FormulaResultWash(
    v35: EditorialV35Palette,
    toneName: String?,
    colorName: String?,
): Color {
    val washAlpha = if (v35.dark) 0.13f else 0.09f
    return when {
        toneName.equals("positive", ignoreCase = true) || colorName.equals("green", ignoreCase = true) || colorName.equals("teal", ignoreCase = true) ->
            v35.tealResultWash
        toneName.equals("caution", ignoreCase = true) || colorName.equals("amber", ignoreCase = true) || colorName.equals("orange", ignoreCase = true) ->
            v35.ochreSand.copy(alpha = washAlpha)
        toneName.equals("danger", ignoreCase = true) || colorName.equals("red", ignoreCase = true) ->
            v35.terracotta.copy(alpha = washAlpha)
        colorName.equals("blue", ignoreCase = true) || colorName.equals("indigo", ignoreCase = true) ->
            v35.slateTileWash
        else -> v35.inset
    }
}

/**
 * Responsive v3.5 borderless `stat_grid`:
 * - Wraps to 2 columns below `420dp` (phone portrait) and expands to 3 columns on wider surfaces.
 * - Splits trailing units at `11sp` muted ink (`198.05 FLOP/B`, `100.0%`, `22286 tok/s`) with tabular figures
 *   and NEVER applies `TextOverflow.Ellipsis` to core metric values.
 */
@Composable
internal fun ExtensionStatGridV35(
    stats: List<JStat>,
    modifier: Modifier = Modifier,
) {
    if (stats.isEmpty()) return
    val v35 = EditorialV35.of(PersonaTheme.palette.dark)
    BoxWithConstraints(modifier.fillMaxWidth()) {
        val columns = when {
            stats.size <= 1 -> 1
            stats.size == 2 || stats.size == 4 -> 2
            maxWidth.value < 420f -> 2
            else -> 3
        }
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
            stats.chunked(columns).forEach { row ->
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Tokens.Space.l)) {
                    row.forEach { stat -> StatCellV35(stat, v35, Modifier.weight(1f)) }
                    repeat(columns - row.size) { Spacer(Modifier.weight(1f)) }
                }
            }
        }
    }
}

@Composable
private fun StatCellV35(
    stat: JStat,
    v35: EditorialV35Palette,
    modifier: Modifier = Modifier,
) {
    val type = PersonaTheme.type
    val unitSize = Tokens.Type.Label.size * (11f / 12f)
    val displayText = rollingText(stat.value)
    val parts = remember(displayText) { splitStatValue(displayText) }
    val dotColor = when (stat.tone) {
        Tone.Positive -> v35.tealSage
        Tone.Caution -> v35.ochreSand
        Tone.Danger -> v35.terracotta
        Tone.Neutral -> null
    }
    Column(modifier, verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
        Text(
            text = stat.label,
            style = type.micro.copy(fontWeight = FontWeight.Medium),
            color = v35.ink3,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
        if (parts != null) {
            val styled = buildAnnotatedString {
                pushStyle(
                    SpanStyle(
                        color = v35.ink,
                        fontSize = Tokens.Type.Title.size,
                        fontWeight = FontWeight.SemiBold,
                        fontFeatureSettings = V35Tabular,
                    ),
                )
                append(parts.main)
                pop()
                append(parts.sep)
                pushStyle(
                    SpanStyle(
                        color = v35.ink3,
                        fontSize = unitSize,
                        fontWeight = FontWeight.Medium,
                        fontFeatureSettings = V35Tabular,
                    ),
                )
                append(parts.unit)
                pop()
            }
            Text(
                text = styled,
                style = type.title.copy(
                    fontSize = Tokens.Type.Title.size,
                    fontWeight = FontWeight.SemiBold,
                    fontFeatureSettings = V35Tabular,
                ),
                maxLines = 2,
                softWrap = true,
                overflow = TextOverflow.Clip,
            )
        } else {
            Text(
                text = displayText,
                style = type.title.copy(
                    fontSize = Tokens.Type.Title.size,
                    fontWeight = FontWeight.SemiBold,
                    fontFeatureSettings = V35Tabular,
                ),
                color = v35.ink,
                maxLines = 2,
                softWrap = true,
                overflow = TextOverflow.Clip,
            )
        }
        stat.spark?.let { JSparkline(it, Modifier.fillMaxWidth().height(Tokens.Space.l)) }
        stat.detail?.takeIf { it.isNotBlank() }?.let { detail ->
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.sm),
            ) {
                if (dotColor != null) {
                    Box(Modifier.size(Tokens.Space.sm).clip(CircleShape).background(dotColor))
                }
                Text(
                    text = detail,
                    style = type.micro.copy(fontFeatureSettings = V35Tabular),
                    color = v35.ink2,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
    }
}

/** Borderless flat tonal inline CTA or matte ink primary/modal CTA button inside a v3.5 card. */
@Composable
internal fun EditorialCardButton(
    text: String,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    primary: Boolean = false,
    destructive: Boolean = false,
    loading: Boolean = false,
    enabled: Boolean = true,
) {
    val v35 = EditorialV35.of(PersonaTheme.palette.dark)
    val type = PersonaTheme.type
    val bg = when {
        destructive -> v35.terracotta.copy(alpha = if (v35.dark) 0.16f else 0.10f)
        primary -> v35.ink
        else -> v35.inset
    }
    val fg = when {
        destructive -> v35.terracotta
        primary -> v35.onInk
        else -> v35.ink
    }
    val pill = RoundedCornerShape(percent = 50)
    Row(
        modifier
            .minimumInteractiveComponentSize()
            .heightIn(min = Tokens.Size.slimBar)
            .clip(pill)
            .background(if (enabled) bg else bg.copy(alpha = 0.5f))
            .clickable(enabled = enabled && !loading, role = Role.Button, onClick = onClick)
            .padding(horizontal = Tokens.Space.l, vertical = Tokens.Space.s),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.CenterHorizontally),
    ) {
        if (loading) JSpinner()
        Text(
            text = text,
            style = type.labelSmall.copy(fontWeight = FontWeight.Medium),
            color = if (enabled) fg else fg.copy(alpha = 0.5f),
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
    }
}

/** UI v14 `cell_strip`: borderless proportional segmented bar + crisp dot legend. */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun ExtensionCellStrip(
    item: ExtensionViewItem,
    modifier: Modifier = Modifier,
    compact: Boolean = false,
) {
    val strip: ExtensionCellStripComponent = item.cellStrip ?: return
    val reactive = LocalReactiveViewModel.current
    val v35 = EditorialV35.of(PersonaTheme.palette.dark)
    val type = PersonaTheme.type
    val title = item.title?.takeIf { it.isNotBlank() }
    val caption = item.caption?.takeIf { it.isNotBlank() }
    val cells = strip.cells.take(64)
    if (cells.isEmpty()) return

    val hasProportionalWidths = cells.any { it.widthRatio != null }
    val useSegmentedBar = hasProportionalWidths || cells.size <= 8

    V35BlockSurface(modifier, compact) {
        if (title != null) {
            Text(title, style = type.micro.copy(fontWeight = FontWeight.Medium), color = v35.ink3, maxLines = 2, overflow = TextOverflow.Ellipsis)
        }
        if (useSegmentedBar) {
            val segColors = cells.mapIndexed { idx, cell ->
                val toneName = cell.tone?.let { ViewExpr.evalTone(it, reactive.model) }
                val colorName = cell.color?.let { ViewExpr.evalColor(it, reactive.model) }
                val active = cell.active?.let { ViewExpr.evalBoolean(it, reactive.model, true) } ?: true
                resolveV35SegmentColor(v35, toneName, colorName, idx, active)
            }
            Row(
                Modifier
                    .fillMaxWidth()
                    .height(Tokens.Size.dotS)
                    .clip(RoundedCornerShape(percent = 50))
                    .background(v35.inset),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
            ) {
                cells.forEachIndexed { idx, cell ->
                    val ratio = if (hasProportionalWidths) {
                        cell.widthRatio?.let { ViewExpr.evalNumber(it, reactive.model) }
                            ?.takeIf { it.isFinite() && it > 0.0 }?.toFloat()?.coerceIn(0.04f, 10f) ?: 0.15f
                    } else 1f
                    Box(
                        Modifier
                            .weight(ratio)
                            .fillMaxHeight()
                            .clip(RoundedCornerShape(Tokens.Space.xxs))
                            .background(segColors[idx]),
                    )
                }
            }
            FlowRow(
                Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.l),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                cells.forEachIndexed { idx, cell ->
                    val label = ViewExpr.evalString(cell.label, reactive.model, "")
                    val value = cell.value?.let { ViewExpr.evalString(it, reactive.model, "") }?.takeIf { it.isNotEmpty() }
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.sm),
                    ) {
                        Box(Modifier.size(Tokens.Space.sm).clip(CircleShape).background(segColors[idx]))
                        Text(label, style = type.micro, color = v35.ink2, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        if (value != null) {
                            Text(
                                value,
                                style = type.codeSmall.copy(fontWeight = FontWeight.SemiBold, fontFeatureSettings = V35Tabular),
                                color = v35.ink,
                                maxLines = 1,
                            )
                        }
                    }
                }
            }
        } else {
            Row(
                Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                cells.forEachIndexed { idx, cell ->
                    StripPillTile(cell, reactive.model, v35, idx, Modifier.widthIn(min = Tokens.Size.box64))
                }
            }
        }
        if (caption != null) {
            Text(caption, style = type.micro, color = v35.ink3)
        }
    }
}

@Composable
private fun StripPillTile(
    cell: ExtensionCellItem,
    model: Map<String, JsonElement>,
    v35: EditorialV35Palette,
    index: Int,
    modifier: Modifier = Modifier,
) {
    val type = PersonaTheme.type
    val label = ViewExpr.evalString(cell.label, model, "")
    val value = cell.value?.let { ViewExpr.evalString(it, model, "") }?.takeIf { it.isNotEmpty() }
    val toneName = cell.tone?.let { ViewExpr.evalTone(it, model) }
    val colorName = cell.color?.let { ViewExpr.evalColor(it, model) }
    val active = cell.active?.let { ViewExpr.evalBoolean(it, model, false) } ?: false
    val accent = resolveV35SegmentColor(v35, toneName, colorName, index, active)
    val fill = if (active) accent.copy(alpha = if (v35.dark) 0.16f else 0.11f) else v35.tileIdle
    val shape = RoundedCornerShape(Tokens.Radius.Standard.control)
    Column(
        modifier
            .clip(shape)
            .background(fill)
            .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.s),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
    ) {
        Text(label, style = type.micro, color = if (active) v35.ink else v35.ink3, maxLines = 1, overflow = TextOverflow.Ellipsis)
        if (value != null) {
            Text(
                value,
                style = type.codeSmall.copy(fontWeight = FontWeight.SemiBold, fontFeatureSettings = V35Tabular),
                color = if (active) accent else v35.ink3,
                maxLines = 1,
            )
        }
    }
}

/** UI v14 `matrix_grid`: borderless flat tonal 2D tile grid with zero strokes. */
@Composable
internal fun ExtensionMatrixGrid(
    item: ExtensionViewItem,
    modifier: Modifier = Modifier,
    compact: Boolean = false,
) {
    val grid: ExtensionMatrixGridComponent = item.matrixGrid ?: return
    val reactive = LocalReactiveViewModel.current
    val v35 = EditorialV35.of(PersonaTheme.palette.dark)
    val type = PersonaTheme.type
    val cols = grid.columns.coerceIn(1, 16)
    val cells = grid.cells.take(256)
    if (cells.isEmpty()) return
    val rows = (cells.size + cols - 1) / cols
    val rowLabels = grid.rowLabels.orEmpty().map { ViewExpr.evalString(it, reactive.model, "") }
    val colLabels = grid.colLabels.orEmpty().map { ViewExpr.evalString(it, reactive.model, "") }
    val hasRowLabels = rowLabels.any { it.isNotEmpty() }
    val title = item.title?.takeIf { it.isNotBlank() }
    val scrollable = cols > 4

    V35BlockSurface(modifier, compact) {
        if (title != null) {
            Text(title, style = type.micro.copy(fontWeight = FontWeight.Medium), color = v35.ink3, maxLines = 2, overflow = TextOverflow.Ellipsis)
        }
        val gridModifier = if (scrollable) Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()) else Modifier.fillMaxWidth()
        Column(gridModifier, verticalArrangement = Arrangement.spacedBy(Tokens.Space.sm)) {
            if (colLabels.isNotEmpty()) {
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(Tokens.Space.sm)) {
                    if (hasRowLabels) Spacer(Modifier.width(Tokens.Size.wellXS))
                    for (c in 0 until cols) {
                        val lbl = colLabels.getOrNull(c).orEmpty()
                        val cellMod = if (scrollable) Modifier.widthIn(min = Tokens.Size.box64) else Modifier.weight(1f)
                        Text(
                            lbl,
                            cellMod,
                            style = type.codeSmall.copy(fontFeatureSettings = V35Tabular),
                            color = v35.ink3,
                            textAlign = TextAlign.Center,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
            }
            for (r in 0 until rows) {
                Row(
                    Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.sm),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    if (hasRowLabels) {
                        Text(
                            rowLabels.getOrNull(r).orEmpty(),
                            Modifier.width(Tokens.Size.wellXS),
                            style = type.codeSmall.copy(fontFeatureSettings = V35Tabular),
                            color = v35.ink3,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                    for (c in 0 until cols) {
                        val cellMod = if (scrollable) Modifier.widthIn(min = Tokens.Size.box64) else Modifier.weight(1f)
                        val cell = cells.getOrNull(r * cols + c)
                        if (cell != null) MatrixTileV35(cell, reactive.model, v35, cellMod) else Spacer(cellMod)
                    }
                }
            }
        }
    }
}

@Composable
private fun MatrixTileV35(
    cell: ExtensionCellItem,
    model: Map<String, JsonElement>,
    v35: EditorialV35Palette,
    modifier: Modifier = Modifier,
) {
    val type = PersonaTheme.type
    val shape = RoundedCornerShape(Tokens.Radius.Standard.control)
    val label = ViewExpr.evalString(cell.label, model, "")
    val value = cell.value?.let { ViewExpr.evalString(it, model, "") }?.takeIf { it.isNotEmpty() }
    val toneName = cell.tone?.let { ViewExpr.evalTone(it, model) }
    val colorName = cell.color?.let { ViewExpr.evalColor(it, model) }
    val active = cell.active?.let { ViewExpr.evalBoolean(it, model, false) } ?: false
    val tileColors = resolveV35MatrixTile(v35, toneName, colorName, active)

    Column(
        modifier
            .clip(shape)
            .background(tileColors.wash)
            .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.m),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
    ) {
        Text(
            label,
            style = type.codeSmall.copy(
                fontWeight = if (active) FontWeight.SemiBold else FontWeight.Normal,
                fontFeatureSettings = V35Tabular,
            ),
            color = tileColors.ink,
            textAlign = TextAlign.Center,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
        if (value != null) {
            Text(
                value,
                style = type.codeSmall.copy(
                    fontWeight = if (active) FontWeight.SemiBold else FontWeight.Normal,
                    fontFeatureSettings = V35Tabular,
                ),
                color = if (active) tileColors.ink else v35.ink3,
                textAlign = TextAlign.Center,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
    }
}

/** UI v14 `diagram`: allowlisted declarative vector primitives rendered directly via Compose `Canvas`. */
@Composable
internal fun ExtensionDiagram(
    item: ExtensionViewItem,
    modifier: Modifier = Modifier,
    compact: Boolean = false,
) {
    val diagram: ExtensionDiagramComponent = item.diagram ?: return
    val reactive = LocalReactiveViewModel.current
    val v35 = EditorialV35.of(PersonaTheme.palette.dark)
    val type = PersonaTheme.type
    val measurer = rememberTextMeasurer()
    if (diagram.viewBox.size != 4) return
    val vbX = diagram.viewBox[0].toFloat()
    val vbY = diagram.viewBox[1].toFloat()
    val vbW = diagram.viewBox[2].toFloat().takeIf { it > 0f } ?: return
    val vbH = diagram.viewBox[3].toFloat().takeIf { it > 0f } ?: return

    val aspectRatio = when (diagram.aspect) {
        "square" -> 1f
        "portrait" -> 3f / 4f
        "landscape" -> 4f / 3f
        "wide" -> (vbW / vbH).coerceIn(1.6f, 6f)
        else -> (vbW / vbH).coerceIn(0.6f, 6f)
    }
    val labelStyle = type.micro.copy(
        fontSize = Tokens.Type.Label.size * (11f / 12f),
        fontWeight = FontWeight.Medium,
        fontFeatureSettings = V35Tabular,
    )
    val title = item.title?.takeIf { it.isNotBlank() }

    V35BlockSurface(modifier, compact) {
        if (title != null) {
            Text(title, style = type.micro.copy(fontWeight = FontWeight.Medium), color = v35.ink3, maxLines = 2, overflow = TextOverflow.Ellipsis)
        }
        Box(
            Modifier
                .fillMaxWidth()
                .semantics { contentDescription = diagram.alt },
        ) {
            Canvas(Modifier.fillMaxWidth().aspectRatio(aspectRatio)) {
                val scale = minOf(size.width / vbW, size.height / vbH)
                val offsetX = (size.width - vbW * scale) / 2f - vbX * scale
                val offsetY = (size.height - vbH * scale) / 2f - vbY * scale
                val ridgeStrokePx = Tokens.Size.lineMedium.toPx()
                diagram.nodes.take(128).forEach { node ->
                    drawDiagramNode(
                        node = node,
                        model = reactive.model,
                        v35 = v35,
                        measurer = measurer,
                        labelStyle = labelStyle,
                        scale = scale,
                        ridgeStrokePx = ridgeStrokePx,
                        originX = offsetX,
                        originY = offsetY,
                        parentOpacity = 1f,
                        depth = 1,
                    )
                }
            }
        }
    }
}

private fun DrawScope.drawDiagramNode(
    node: ExtensionDiagramNode,
    model: Map<String, JsonElement>,
    v35: EditorialV35Palette,
    measurer: TextMeasurer,
    labelStyle: TextStyle,
    scale: Float,
    ridgeStrokePx: Float,
    originX: Float,
    originY: Float,
    parentOpacity: Float,
    depth: Int,
) {
    if (depth > 16) return
    val opacity = ((node.opacity?.let { ViewExpr.evalNumber(it, model)?.toFloat() } ?: 1f).coerceIn(0f, 1f) * parentOpacity)
    if (opacity <= 0f) return

    val x = (node.x?.let { ViewExpr.evalNumber(it, model)?.toFloat() } ?: 0f)
    val y = (node.y?.let { ViewExpr.evalNumber(it, model)?.toFloat() } ?: 0f)
    val fillTone = node.fillTone?.let { ViewExpr.evalTone(it, model) }
    val fillColor = node.fillColor?.let { ViewExpr.evalColor(it, model) }
    val strokeTone = node.strokeTone?.let { ViewExpr.evalTone(it, model) }
    val strokeColor = node.strokeColor?.let { ViewExpr.evalColor(it, model) }
    val fill = resolveV35VectorColor(v35, fillTone, fillColor, opacity)
    val stroke = resolveV35VectorColor(v35, strokeTone, strokeColor, opacity)
    val strokePx = ((node.strokeWidth?.let { ViewExpr.evalNumber(it, model)?.toFloat() } ?: 1.5f).coerceIn(0.5f, 24f)) * scale

    when (node.kind) {
        ExtensionDiagramNodeKind.Rect -> {
            val w = (node.w?.let { ViewExpr.evalNumber(it, model)?.toFloat() } ?: 0f).coerceAtLeast(0f)
            val h = (node.h?.let { ViewExpr.evalNumber(it, model)?.toFloat() } ?: 0f).coerceAtLeast(0f)
            val rx = (node.rx?.let { ViewExpr.evalNumber(it, model)?.toFloat() } ?: 0f).coerceAtLeast(0f) * scale
            val topLeft = Offset(originX + x * scale, originY + y * scale)
            val rectSize = Size(w * scale, h * scale)
            val corner = CornerRadius(rx, rx)
            if (fill != null) drawRoundRect(fill, topLeft, rectSize, corner)
            if (stroke != null) drawRoundRect(stroke, topLeft, rectSize, corner, style = Stroke(width = strokePx))
        }
        ExtensionDiagramNodeKind.Circle -> {
            val r = (node.r?.let { ViewExpr.evalNumber(it, model)?.toFloat() } ?: 0f).coerceAtLeast(0f) * scale
            val center = Offset(originX + x * scale, originY + y * scale)
            if (fill != null) drawCircle(fill, r, center)
            if (stroke != null) drawCircle(stroke, r, center, style = Stroke(width = strokePx))
        }
        ExtensionDiagramNodeKind.Line -> {
            val x2 = (node.x2?.let { ViewExpr.evalNumber(it, model)?.toFloat() } ?: x)
            val y2 = (node.y2?.let { ViewExpr.evalNumber(it, model)?.toFloat() } ?: y)
            val lineColor = stroke ?: fill ?: v35.ink2.copy(alpha = opacity)
            val isRidgeTick = abs(x - x2) < 0.01f &&
                (strokeColor.equals("red", ignoreCase = true) || strokeTone.equals("danger", ignoreCase = true))
            drawLine(
                color = lineColor,
                start = Offset(originX + x * scale, originY + y * scale),
                end = Offset(originX + x2 * scale, originY + y2 * scale),
                strokeWidth = if (isRidgeTick) ridgeStrokePx else strokePx,
                cap = StrokeCap.Round,
            )
        }
        ExtensionDiagramNodeKind.Path -> {
            val d = node.d?.takeIf { it.isNotBlank() } ?: return
            val path = parseSvgPath(d, originX, originY, scale)
            if (fill != null) drawPath(path, fill)
            if (stroke != null) drawPath(path, stroke, style = Stroke(width = strokePx))
        }
        ExtensionDiagramNodeKind.Text -> {
            val text = node.text?.let { ViewExpr.evalString(it, model, "") }?.takeIf { it.isNotEmpty() } ?: return
            val textColor = fill ?: stroke ?: v35.ink2.copy(alpha = opacity)
            val measured = measurer.measure(text, style = labelStyle.copy(color = textColor), maxLines = 1)
            val anchorX = originX + x * scale
            val drawX = when (node.textAnchor) {
                "middle" -> anchorX - measured.size.width / 2f
                "end" -> anchorX - measured.size.width.toFloat()
                else -> anchorX
            }.coerceIn(0f, (size.width - measured.size.width).coerceAtLeast(0f))
            val drawY = (originY + y * scale - measured.size.height * 0.75f)
                .coerceIn(0f, (size.height - measured.size.height).coerceAtLeast(0f))
            drawText(measured, topLeft = Offset(drawX, drawY))
        }
        ExtensionDiagramNodeKind.Group -> {
            val childOriginX = originX + x * scale
            val childOriginY = originY + y * scale
            node.children.orEmpty().take(64).forEach { child ->
                drawDiagramNode(child, model, v35, measurer, labelStyle, scale, ridgeStrokePx, childOriginX, childOriginY, opacity, depth + 1)
            }
        }
        is ExtensionDiagramNodeKind.Unknown -> Unit
    }
}

/** Minimal SVG path command sink, implemented by Compose [Path] in production and a recorder in tests. */
internal interface SvgPathSink {
    fun moveTo(x: Float, y: Float)
    fun lineTo(x: Float, y: Float)
    fun quadraticTo(x1: Float, y1: Float, x2: Float, y2: Float)
    fun cubicTo(x1: Float, y1: Float, x2: Float, y2: Float, x3: Float, y3: Float)
    fun close()
}

private class ComposeSvgPathSink(private val path: Path) : SvgPathSink {
    override fun moveTo(x: Float, y: Float) = path.moveTo(x, y)
    override fun lineTo(x: Float, y: Float) = path.lineTo(x, y)
    override fun quadraticTo(x1: Float, y1: Float, x2: Float, y2: Float) = path.quadraticTo(x1, y1, x2, y2)
    override fun cubicTo(x1: Float, y1: Float, x2: Float, y2: Float, x3: Float, y3: Float) =
        path.cubicTo(x1, y1, x2, y2, x3, y3)
    override fun close() = path.close()
}

/** Pure, bounded SVG path `d` subset parser (`M/m/L/l/H/h/V/v/Q/q/C/c/A/a/Z/z`) mapped into Compose [Path]. */
internal fun parseSvgPath(d: String, originX: Float, originY: Float, scale: Float): Path {
    val path = Path()
    parseSvgPathInto(d, originX, originY, scale, ComposeSvgPathSink(path))
    return path
}

internal fun parseSvgPathInto(d: String, originX: Float, originY: Float, scale: Float, sink: SvgPathSink) {
    // Mutable so a glued flag/number remainder ("0110" -> flags 0,1 and endpoint 10) can be
    // written back in place, mirroring the iOS SVGPathParser token remainder.
    val tokens = SvgPathTokenRegex.findAll(d.take(4096)).map { it.value }.toMutableList()
    var i = 0
    var cmd = ' '
    var curX = 0f
    var curY = 0f
    var startX = 0f
    var startY = 0f

    fun nextFloat(): Float? {
        val raw = tokens.getOrNull(i) ?: return null
        val value = raw.toFloatOrNull() ?: return null
        // Reject overflow ("1e40" -> Infinity) and NaN so non-finite geometry never reaches Path.
        if (!value.isFinite()) return null
        i++
        return value
    }

    fun nextFlag(): Boolean? {
        if (i >= tokens.size) return null
        val token = tokens[i]
        val flag = token.firstOrNull() ?: return null
        if (flag != '0' && flag != '1') return null
        val remainder = token.drop(1)
        if (remainder.isNotEmpty()) {
            // Keep the remainder at i so the following nextFlag()/nextFloat() consumes it.
            tokens[i] = remainder
        } else {
            i++
        }
        return flag == '1'
    }
    fun sx(x: Float) = originX + x * scale
    fun sy(y: Float) = originY + y * scale

    while (i < tokens.size) {
        val tok = tokens[i]
        if (tok.length == 1 && tok[0].isLetter()) {
            cmd = tok[0]
            i++
            if (cmd == 'Z' || cmd == 'z') {
                sink.close()
                curX = startX
                curY = startY
            }
            continue
        }
        when (cmd) {
            'M', 'm' -> {
                val x = nextFloat() ?: break
                val y = nextFloat() ?: break
                curX = if (cmd == 'm') curX + x else x
                curY = if (cmd == 'm') curY + y else y
                startX = curX; startY = curY
                sink.moveTo(sx(curX), sy(curY))
                cmd = if (cmd == 'm') 'l' else 'L'
            }
            'L', 'l' -> {
                val x = nextFloat() ?: break
                val y = nextFloat() ?: break
                curX = if (cmd == 'l') curX + x else x
                curY = if (cmd == 'l') curY + y else y
                sink.lineTo(sx(curX), sy(curY))
            }
            'H', 'h' -> {
                val x = nextFloat() ?: break
                curX = if (cmd == 'h') curX + x else x
                sink.lineTo(sx(curX), sy(curY))
            }
            'V', 'v' -> {
                val y = nextFloat() ?: break
                curY = if (cmd == 'v') curY + y else y
                sink.lineTo(sx(curX), sy(curY))
            }
            'Q', 'q' -> {
                val x1 = nextFloat() ?: break; val y1 = nextFloat() ?: break
                val x2 = nextFloat() ?: break; val y2 = nextFloat() ?: break
                val cx = if (cmd == 'q') curX + x1 else x1
                val cy = if (cmd == 'q') curY + y1 else y1
                curX = if (cmd == 'q') curX + x2 else x2
                curY = if (cmd == 'q') curY + y2 else y2
                sink.quadraticTo(sx(cx), sy(cy), sx(curX), sy(curY))
            }
            'C', 'c' -> {
                val x1 = nextFloat() ?: break; val y1 = nextFloat() ?: break
                val x2 = nextFloat() ?: break; val y2 = nextFloat() ?: break
                val x3 = nextFloat() ?: break; val y3 = nextFloat() ?: break
                val c1x = if (cmd == 'c') curX + x1 else x1; val c1y = if (cmd == 'c') curY + y1 else y1
                val c2x = if (cmd == 'c') curX + x2 else x2; val c2y = if (cmd == 'c') curY + y2 else y2
                curX = if (cmd == 'c') curX + x3 else x3; curY = if (cmd == 'c') curY + y3 else y3
                sink.cubicTo(sx(c1x), sy(c1y), sx(c2x), sy(c2y), sx(curX), sy(curY))
            }
            'A', 'a' -> {
                val rx = nextFloat() ?: break
                val ry = nextFloat() ?: break
                val rotation = nextFloat() ?: break
                val largeArc = nextFlag() ?: break
                val sweep = nextFlag() ?: break
                val ex = nextFloat() ?: break
                val ey = nextFloat() ?: break
                val endX = if (cmd == 'a') curX + ex else ex
                val endY = if (cmd == 'a') curY + ey else ey
                when {
                    endX == curX && endY == curY ->
                        // W3C F.6.2: identical endpoints make the arc degenerate and the whole
                        // command is omitted (no zero-length lineTo), matching iOS #35137.
                        Unit
                    else -> {
                        // svgArcToCubics returns empty for a zero radius (or guarded bad input),
                        // in which case F.6.2 falls back to a straight line to the endpoint.
                        val cubics = svgArcToCubics(curX, curY, endX, endY, rx, ry, rotation, largeArc, sweep)
                        if (cubics.isEmpty()) {
                            sink.lineTo(sx(endX), sy(endY))
                        } else {
                            cubics.forEach { c ->
                                sink.cubicTo(sx(c.x1), sy(c.y1), sx(c.x2), sy(c.y2), sx(c.x3), sy(c.y3))
                            }
                        }
                    }
                }
                curX = endX
                curY = endY
            }
            else -> i++
        }
    }
}

/** One cubic Bezier segment approximating an SVG arc, in the path's unscaled user coordinates. */
internal data class SvgArcCubic(
    val x1: Float, val y1: Float,
    val x2: Float, val y2: Float,
    val x3: Float, val y3: Float,
)

/**
 * Converts one SVG elliptical arc into cubic Bezier segments using the W3C endpoint-to-center
 * parameterization, splitting the sweep into pieces of at most 90 degrees. Coordinates and radii
 * stay in the path's user space; the caller applies the origin/scale transform to every point.
 * Returns an empty list for a zero-radius arc, identical endpoints, or non-finite input.
 */
internal fun svgArcToCubics(
    x1: Float, y1: Float, x2: Float, y2: Float,
    rxIn: Float, ryIn: Float, xAxisRotationDeg: Float,
    largeArcFlag: Boolean, sweepFlag: Boolean,
): List<SvgArcCubic> {
    if (!x1.isFinite() || !y1.isFinite() || !x2.isFinite() || !y2.isFinite() ||
        !rxIn.isFinite() || !ryIn.isFinite() || !xAxisRotationDeg.isFinite()
    ) {
        return emptyList()
    }
    if (x1 == x2 && y1 == y2) return emptyList()

    val rx = abs(rxIn).toDouble()
    val ry = abs(ryIn).toDouble()
    if (rx == 0.0 || ry == 0.0) return emptyList()

    val phi = Math.toRadians(xAxisRotationDeg.toDouble())
    val cosPhi = cos(phi)
    val sinPhi = sin(phi)

    // Translate the start/end delta into the ellipse's rotated local frame.
    val dx2 = (x1 - x2) / 2.0
    val dy2 = (y1 - y2) / 2.0
    val x1p = cosPhi * dx2 + sinPhi * dy2
    val y1p = -sinPhi * dx2 + cosPhi * dy2

    // If the radii cannot reach both endpoints, scale them up uniformly.
    var rxs = rx
    var rys = ry
    val lambda = (x1p * x1p) / (rxs * rxs) + (y1p * y1p) / (rys * rys)
    if (lambda > 1.0) {
        val radiusScale = sqrt(lambda)
        rxs *= radiusScale
        rys *= radiusScale
    }

    // Center in the rotated frame.
    val numerator = rxs * rxs * rys * rys - rxs * rxs * y1p * y1p - rys * rys * x1p * x1p
    val denominator = rxs * rxs * y1p * y1p + rys * rys * x1p * x1p
    var centerCoefficient = if (denominator > 0.0) {
        sqrt((numerator / denominator).coerceAtLeast(0.0))
    } else {
        0.0
    }
    if (largeArcFlag == sweepFlag) centerCoefficient = -centerCoefficient
    val cxp = centerCoefficient * (rxs * y1p / rys)
    val cyp = centerCoefficient * (-rys * x1p / rxs)

    // Rotate the center back into the path frame.
    val cx = cosPhi * cxp - sinPhi * cyp + (x1 + x2) / 2.0
    val cy = sinPhi * cxp + cosPhi * cyp + (y1 + y2) / 2.0

    fun signedAngle(ux: Double, uy: Double, vx: Double, vy: Double): Double {
        val norm = sqrt(ux * ux + uy * uy) * sqrt(vx * vx + vy * vy)
        if (norm == 0.0) return 0.0
        val angle = acos(((ux * vx + uy * vy) / norm).coerceIn(-1.0, 1.0))
        return if (ux * vy - uy * vx < 0.0) -angle else angle
    }

    val theta1 = signedAngle(1.0, 0.0, (x1p - cxp) / rxs, (y1p - cyp) / rys)
    var deltaTheta = signedAngle(
        (x1p - cxp) / rxs,
        (y1p - cyp) / rys,
        (-x1p - cxp) / rxs,
        (-y1p - cyp) / rys,
    )
    if (!sweepFlag && deltaTheta > 0.0) deltaTheta -= 2.0 * Math.PI
    if (sweepFlag && deltaTheta < 0.0) deltaTheta += 2.0 * Math.PI

    val segmentCount = ceil(abs(deltaTheta) / (Math.PI / 2.0) - 1e-9).toInt().coerceAtLeast(1)
    val segmentSpan = deltaTheta / segmentCount

    fun pointAt(theta: Double): Pair<Double, Double> {
        val localX = rxs * cos(theta)
        val localY = rys * sin(theta)
        return Pair(
            cx + localX * cosPhi - localY * sinPhi,
            cy + localX * sinPhi + localY * cosPhi,
        )
    }

    fun derivativeAt(theta: Double): Pair<Double, Double> {
        val localDx = -rxs * sin(theta)
        val localDy = rys * cos(theta)
        return Pair(
            localDx * cosPhi - localDy * sinPhi,
            localDx * sinPhi + localDy * cosPhi,
        )
    }

    return (0 until segmentCount).map { index ->
        val thetaStart = theta1 + index * segmentSpan
        val thetaEnd = theta1 + (index + 1) * segmentSpan
        val start = pointAt(thetaStart)
        val end = pointAt(thetaEnd)
        val kappa = (4.0 / 3.0) * tan(segmentSpan / 4.0)
        val startDerivative = derivativeAt(thetaStart)
        val endDerivative = derivativeAt(thetaEnd)
        val control1 = Pair(
            start.first + kappa * startDerivative.first,
            start.second + kappa * startDerivative.second,
        )
        val control2 = Pair(
            end.first - kappa * endDerivative.first,
            end.second - kappa * endDerivative.second,
        )
        // Pin the final cubic endpoint to the exact requested endpoint so rounding in the
        // trigonometric endpoint reconstruction cannot break closing/continuation seams.
        val endpointX = if (index == segmentCount - 1) x2.toDouble() else end.first
        val endpointY = if (index == segmentCount - 1) y2.toDouble() else end.second
        SvgArcCubic(
            x1 = control1.first.toFloat(),
            y1 = control1.second.toFloat(),
            x2 = control2.first.toFloat(),
            y2 = control2.second.toFloat(),
            x3 = endpointX.toFloat(),
            y3 = endpointY.toFloat(),
        )
    }
}

private val SvgPathTokenRegex = Regex("[MmLlHhVvQqCcZzAa]|[-+]?(?:\\d+\\.?\\d*|\\.\\d+)(?:[eE][-+]?\\d+)?")

/** UI v14 `formula`: frameless editorial mathematical formula with semantic ink and borderless result wash. */
@Composable
internal fun ExtensionFormula(
    item: ExtensionViewItem,
    modifier: Modifier = Modifier,
    compact: Boolean = false,
) {
    val formula: ExtensionFormulaComponent = item.formula ?: return
    val reactive = LocalReactiveViewModel.current
    val v35 = EditorialV35.of(PersonaTheme.palette.dark)
    val type = PersonaTheme.type
    val title = item.title?.takeIf { it.isNotBlank() }
    val caption = item.caption?.takeIf { it.isNotBlank() }
    val terms = formula.terms.take(32)
    if (terms.isEmpty()) return

    V35BlockSurface(modifier, compact) {
        if (title != null) {
            Text(title, style = type.micro.copy(fontWeight = FontWeight.Medium), color = v35.ink3, maxLines = 2, overflow = TextOverflow.Ellipsis)
        }
        Row(
            Modifier
                .fillMaxWidth()
                .horizontalScroll(rememberScrollState())
                .padding(vertical = Tokens.Space.xxs),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            terms.forEach { term -> FormulaTermNode(term, reactive.model, v35, depth = 1, inFraction = false, isDenominator = false) }
        }
        if (caption != null) {
            Text(caption, style = type.micro, color = v35.ink3)
        }
    }
}

@Composable
private fun FormulaTermNode(
    term: ExtensionFormulaTerm,
    model: Map<String, JsonElement>,
    v35: EditorialV35Palette,
    depth: Int,
    inFraction: Boolean,
    isDenominator: Boolean,
) {
    if (depth > 8) return
    val type = PersonaTheme.type
    val text = term.text?.let { ViewExpr.evalString(it, model, "") }.orEmpty()
    val sub = term.sub?.let { ViewExpr.evalString(it, model, "") }?.takeIf { it.isNotEmpty() }
    val sup = term.sup?.let { ViewExpr.evalString(it, model, "") }?.takeIf { it.isNotEmpty() }
    val toneName = term.tone?.let { ViewExpr.evalTone(it, model) }
    val colorName = term.color?.let { ViewExpr.evalColor(it, model) }

    when (term.kind) {
        ExtensionFormulaTermKind.Symbol -> Row(verticalAlignment = Alignment.CenterVertically) {
            Text(
                text,
                style = type.headline.copy(fontFamily = FontFamily.Serif, fontStyle = FontStyle.Italic, fontWeight = FontWeight.Medium),
                color = v35.ink,
                maxLines = 1,
            )
            if (sup != null || sub != null) {
                Column(Modifier.padding(start = Tokens.Space.xxs)) {
                    if (sup != null) Text(sup, style = type.micro, color = v35.ink2, maxLines = 1)
                    if (sub != null) Text(sub, style = type.micro, color = v35.ink2, maxLines = 1)
                }
            }
        }
        ExtensionFormulaTermKind.Op -> Text(text, style = type.code, color = v35.ink3, maxLines = 1)
        ExtensionFormulaTermKind.Value -> {
            val inkColor = resolveV35FormulaInk(v35, toneName, colorName, inFraction, isDenominator)
            if (inFraction) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Text(
                        text,
                        style = type.code.copy(fontWeight = FontWeight.Medium, fontFeatureSettings = V35Tabular),
                        color = inkColor,
                        maxLines = 1,
                    )
                    if (sup != null || sub != null) {
                        Column(Modifier.padding(start = Tokens.Space.xxs)) {
                            if (sup != null) Text(sup, style = type.micro, color = inkColor, maxLines = 1)
                            if (sub != null) Text(sub, style = type.micro, color = inkColor, maxLines = 1)
                        }
                    }
                }
            } else {
                val wash = resolveV35FormulaResultWash(v35, toneName, colorName)
                Row(
                    Modifier
                        .clip(RoundedCornerShape(Tokens.Space.s))
                        .background(wash)
                        .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xs),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(
                        text,
                        style = type.code.copy(fontWeight = FontWeight.SemiBold, fontFeatureSettings = V35Tabular),
                        color = inkColor,
                        maxLines = 1,
                    )
                    if (sup != null || sub != null) {
                        Column(Modifier.padding(start = Tokens.Space.xxs)) {
                            if (sup != null) Text(sup, style = type.micro, color = inkColor, maxLines = 1)
                            if (sub != null) Text(sub, style = type.micro, color = inkColor, maxLines = 1)
                        }
                    }
                }
            }
        }
        ExtensionFormulaTermKind.Fraction -> Column(
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            Row(
                Modifier.padding(horizontal = Tokens.Space.s),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                term.num.orEmpty().take(16).forEach { FormulaTermNode(it, model, v35, depth + 1, inFraction = true, isDenominator = false) }
            }
            Box(Modifier.widthIn(min = Tokens.Size.box120).height(Tokens.Size.line).background(v35.fractionLine))
            Row(
                Modifier.padding(horizontal = Tokens.Space.s),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                term.den.orEmpty().take(16).forEach { FormulaTermNode(it, model, v35, depth + 1, inFraction = true, isDenominator = true) }
            }
        }
        ExtensionFormulaTermKind.Group -> Row(
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
        ) {
            Text("(", style = type.body, color = v35.ink3)
            term.children.orEmpty().take(16).forEach { FormulaTermNode(it, model, v35, depth + 1, inFraction, isDenominator) }
            Text(")", style = type.body, color = v35.ink3)
        }
        is ExtensionFormulaTermKind.Unknown -> Unit
    }
}

/** UI v14 `control_bar`: matte ink active pills in a borderless inset groove, or Muted Slate-Indigo flat slider. */
@OptIn(ExperimentalLayoutApi::class, ExperimentalMaterial3Api::class)
@Composable
internal fun ExtensionControlBar(
    item: ExtensionViewItem,
    modifier: Modifier = Modifier,
    compact: Boolean = false,
) {
    val bar: ExtensionControlBarComponent = item.controlBar ?: return
    val reactive = LocalReactiveViewModel.current
    val v35 = EditorialV35.of(PersonaTheme.palette.dark)
    val type = PersonaTheme.type
    val currentValue = reactive.model[bar.bind]
    val label = bar.label?.takeIf { it.isNotBlank() }

    V35BlockSurface(modifier, compact) {
        when (bar.kind) {
            "pills" -> {
                if (label != null) {
                    Text(label, style = type.micro.copy(fontWeight = FontWeight.Medium), color = v35.ink2, maxLines = 1, overflow = TextOverflow.Ellipsis)
                }
                val grooveShape = RoundedCornerShape(percent = 50)
                FlowRow(
                    Modifier
                        .clip(grooveShape)
                        .background(v35.inset)
                        .padding(Tokens.Space.xxs),
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
                ) {
                    bar.options.orEmpty().take(8).forEach { option ->
                        val active = ViewExpr.valuesEqual(currentValue, option.value)
                        val pillShape = RoundedCornerShape(percent = 50)
                        Box(
                            Modifier
                                .clip(pillShape)
                                .background(if (active) v35.ink else Tokens.Android.RichText.transparent)
                                .clickable(
                                    enabled = reactive.interactive,
                                    role = Role.RadioButton,
                                    onClick = { reactive.onBind(bar.bind, option.value) },
                                )
                                .semantics { selected = active }
                                .padding(horizontal = Tokens.Space.m, vertical = Tokens.Space.sm),
                            contentAlignment = Alignment.Center,
                        ) {
                            Text(
                                text = option.label,
                                style = type.micro.copy(
                                    fontWeight = if (active) FontWeight.SemiBold else FontWeight.Medium,
                                    fontFeatureSettings = V35Tabular,
                                ),
                                color = if (active) v35.onInk else v35.ink2,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                }
            }
            "slider" -> {
                val min = (bar.min ?: 0.0).toFloat()
                val max = (bar.max ?: 100.0).coerceAtLeast(min + 0.0001).toFloat()
                val step = bar.step?.takeIf { it.isFinite() && it > 0.0 }?.toFloat()
                val numericCurrent = ((currentValue as? JsonPrimitive)?.doubleOrNull?.toFloat() ?: min).coerceIn(min, max)
                val unit = bar.unit?.takeIf { it.isNotBlank() }
                val numberText = ExtensionViewText.number(numericCurrent.toDouble(), bar.step)
                val unitGap = unit?.let { if (it == "%" || it.startsWith("°")) "" else " " }.orEmpty()
                val unitSize = Tokens.Type.Label.size * (11f / 12f)
                Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                    Text(label.orEmpty(), Modifier.weight(1f), style = type.micro.copy(fontWeight = FontWeight.Medium), color = v35.ink2, maxLines = 1, overflow = TextOverflow.Ellipsis)
                    Text(
                        text = buildAnnotatedString {
                            pushStyle(SpanStyle(color = v35.ink, fontWeight = FontWeight.SemiBold, fontFeatureSettings = V35Tabular))
                            append(numberText)
                            pop()
                            if (unit != null) {
                                append(unitGap)
                                pushStyle(SpanStyle(color = v35.ink3, fontSize = unitSize, fontWeight = FontWeight.Normal))
                                append(unit)
                                pop()
                            }
                        },
                        style = type.code,
                        maxLines = 1,
                    )
                }
                val steps = if (step != null && step > 0f) {
                    (((max - min) / step).roundToInt() - 1).coerceIn(0, 100)
                } else 0
                Slider(
                    value = numericCurrent,
                    onValueChange = { raw ->
                        val snapped = if (step != null && step > 0f) {
                            (min + ((raw - min) / step).roundToInt() * step).coerceIn(min, max)
                        } else raw
                        val asDouble = snapped.toDouble()
                        val jsonVal = if (asDouble == asDouble.toLong().toDouble()) JsonPrimitive(asDouble.toLong()) else JsonPrimitive(asDouble)
                        reactive.onBind(bar.bind, jsonVal)
                    },
                    valueRange = min..max,
                    steps = steps,
                    enabled = reactive.interactive,
                    thumb = { V35SliderThumb(v35) },
                    track = { sliderState -> V35SliderTrack(sliderState, v35) },
                )
                val minText = ExtensionViewText.number(min.toDouble(), bar.step) + (unit?.let { "$unitGap$it" }.orEmpty())
                val maxText = ExtensionViewText.number(max.toDouble(), bar.step) + (unit?.let { "$unitGap$it" }.orEmpty())
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                    Text(minText, style = type.codeSmall.copy(fontSize = unitSize, fontFeatureSettings = V35Tabular), color = v35.ink3, maxLines = 1)
                    Text(maxText, style = type.codeSmall.copy(fontSize = unitSize, fontFeatureSettings = V35Tabular), color = v35.ink3, maxLines = 1)
                }
            }
        }
    }
}

@Composable
private fun V35SliderThumb(v35: EditorialV35Palette) {
    Box(
        Modifier
            .size(Tokens.Size.badge)
            .clip(CircleShape)
            .background(v35.card)
            .padding(Tokens.Space.xxs),
        contentAlignment = Alignment.Center,
    ) {
        Box(
            Modifier
                .size(Tokens.Size.markS)
                .clip(CircleShape)
                .background(v35.slateIndigo),
        )
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun V35SliderTrack(state: SliderState, v35: EditorialV35Palette) {
    val range = state.valueRange
    val span = (range.endInclusive - range.start).takeIf { it > 0f } ?: 1f
    val fraction = ((state.value - range.start) / span).coerceIn(0f, 1f)
    Canvas(Modifier.fillMaxWidth().height(Tokens.Size.bar)) {
        val radius = CornerRadius(size.height / 2f, size.height / 2f)
        drawRoundRect(v35.inset, cornerRadius = radius)
        if (fraction > 0f) {
            drawRoundRect(v35.slateIndigo, size = Size(size.width * fraction, size.height), cornerRadius = radius)
        }
    }
}
