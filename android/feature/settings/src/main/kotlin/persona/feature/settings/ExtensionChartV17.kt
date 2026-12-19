package persona.feature.settings

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.detectHorizontalDragGestures
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.PathEffect
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.TextLayoutResult
import androidx.compose.ui.text.drawText
import androidx.compose.ui.text.rememberTextMeasurer
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Constraints
import kotlin.math.abs
import kotlin.math.max
import kotlin.math.min
import persona.core.designsystem.ChartMath
import persona.core.designsystem.PersonaPalette
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.Tone
import persona.core.designsystem.dense
import persona.core.designsystem.hue
import persona.core.designsystem.R as DesignSystemR
import persona.core.designsystem.series
import persona.core.designsystem.tone

/**
 * UI v17 XY chart renderer: mixed bar/line/area series on one plot, independent left and right value axes with unit
 * labels, reference bands and dashed reference lines, real gaps at missing points, and touch/drag inspection.
 */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun ExtensionChartV17(
    model: V17ChartModel,
    modifier: Modifier = Modifier,
    compact: Boolean = false,
    title: String? = null,
    detail: String? = null,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val n = model.labels.size
    var picked by remember(model) { mutableStateOf<Int?>(null) }
    val colors = remember(model.series, palette) {
        model.series.mapIndexed { index, s ->
            s.tone?.let { palette.tone(it).dot }
                ?: s.hue?.let { palette.hue(it).dot }
                ?: palette.series(index)
        }
    }

    val separator = stringResource(DesignSystemR.string.designsystem_separator)
    val seriesSeparator = stringResource(DesignSystemR.string.designsystem_series_separator)
    val labeled = stringResource(DesignSystemR.string.designsystem_labeled)
    val referencesFmt = stringResource(R.string.settings_ext_chart_references)
    val refLineFmt = stringResource(R.string.settings_ext_chart_reference_line)
    val refLineLabeledFmt = stringResource(R.string.settings_ext_chart_reference_line_labeled)
    val refBandFmt = stringResource(R.string.settings_ext_chart_reference_band)
    val refBandLabeledFmt = stringResource(R.string.settings_ext_chart_reference_band_labeled)

    val summary = remember(
        model,
        separator,
        seriesSeparator,
        labeled,
        referencesFmt,
        refLineFmt,
        refLineLabeledFmt,
        refBandFmt,
        refBandLabeledFmt,
    ) {
        buildV17AccessibilitySummary(
            model = model,
            separator = separator,
            seriesSeparator = seriesSeparator,
            labeled = labeled,
            referencesFmt = referencesFmt,
            refLineFmt = refLineFmt,
            refLineLabeledFmt = refLineLabeledFmt,
            refBandFmt = refBandFmt,
            refBandLabeledFmt = refBandLabeledFmt,
        )
    }

    val dualAxis = model.hasLeftContent && model.usesRightAxis
    val plotHeight = if (compact) Tokens.Size.box80 else Tokens.Size.box150 + Tokens.Space.xxl

    Column(
        modifier = modifier.fillMaxWidth().testTag("extension_chart_v17"),
        verticalArrangement = Arrangement.spacedBy(if (compact) Tokens.Space.xs else Tokens.Space.sm),
    ) {
        if (title != null) {
            Text(
                text = title,
                style = if (compact) type.caption else type.headline,
                color = if (compact) palette.ink2 else palette.ink,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
        if (model.series.size > 1) {
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m.dense),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs.dense),
            ) {
                model.series.forEachIndexed { index, s ->
                    V17Swatch(
                        color = colors[index],
                        kind = s.kind,
                        name = s.name.orEmpty(),
                        value = null,
                    )
                }
            }
        }
        val activeIndex = picked?.takeIf { it in 0 until n }
        if (activeIndex != null) {
            FlowRow(
                modifier = Modifier.testTag("extension_chart_v17_readout"),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.m.dense),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs.dense),
            ) {
                Text(
                    text = model.labels[activeIndex],
                    style = type.micro,
                    color = palette.ink2,
                    maxLines = 1,
                )
                model.series.forEachIndexed { i, s ->
                    val point = s.points.getOrNull(activeIndex)
                    V17Swatch(
                        color = colors[i],
                        kind = s.kind,
                        name = s.name?.takeIf { model.series.size > 1 },
                        value = point?.display ?: "—",
                    )
                }
            }
        }
        if (!compact) {
            V17AxisUnitRow(model = model, dualAxis = dualAxis)
        }
        V17ChartPlot(
            model = model,
            colors = colors,
            compact = compact,
            dualAxis = dualAxis,
            picked = activeIndex,
            onPick = { picked = it },
            modifier = Modifier
                .fillMaxWidth()
                .height(plotHeight)
                .testTag("extension_chart_v17_plot")
                .semantics { contentDescription = summary },
        )
        if (detail != null) {
            Text(detail, style = type.caption, color = palette.ink3)
        }
    }
}

@Composable
private fun V17AxisUnitRow(model: V17ChartModel, dualAxis: Boolean) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val leftUnit = model.leftUnit?.takeIf { model.hasLeftContent }
    val rightUnit = model.rightUnit?.takeIf { model.usesRightAxis }
    if (leftUnit == null && rightUnit == null) return

    if (dualAxis) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.SpaceBetween,
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(
                text = leftUnit.orEmpty(),
                modifier = Modifier.weight(1f, fill = false).testTag("extension_chart_v17_left_unit"),
                style = type.micro,
                color = palette.ink3,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            Spacer(Modifier.width(Tokens.Space.s))
            Text(
                text = rightUnit.orEmpty(),
                modifier = Modifier.testTag("extension_chart_v17_right_unit"),
                style = type.micro,
                color = palette.ink3,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
        }
    } else {
        val singleUnit = if (model.usesRightAxis && !model.hasLeftContent) rightUnit else leftUnit
        if (singleUnit != null) {
            Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
                Text(
                    text = singleUnit,
                    modifier = Modifier.testTag("extension_chart_v17_single_unit"),
                    style = type.micro,
                    color = palette.ink3,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
    }
}

@Composable
private fun V17Swatch(color: Color, kind: V17SeriesKind, name: String?, value: String?) {
    val palette = PersonaTheme.palette
    Row(verticalAlignment = Alignment.CenterVertically) {
        if (kind == V17SeriesKind.Line) {
            Box(Modifier.width(Tokens.Space.m).height(Tokens.Space.xxs).background(color, CircleShape))
        } else {
            Box(Modifier.size(Tokens.Space.s).background(color, PersonaTheme.shapes.controlShape))
        }
        if (!name.isNullOrEmpty()) {
            Spacer(Modifier.width(Tokens.Space.xs.dense))
            Text(name, style = PersonaTheme.type.micro, color = palette.ink2, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
        if (value != null) {
            Spacer(Modifier.width(Tokens.Space.xs.dense))
            Text(value, style = PersonaTheme.type.micro, color = palette.ink, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
    }
}

@Composable
private fun V17ChartPlot(
    model: V17ChartModel,
    colors: List<Color>,
    compact: Boolean,
    dualAxis: Boolean,
    picked: Int?,
    onPick: (Int?) -> Unit,
    modifier: Modifier,
) {
    val palette = PersonaTheme.palette
    val measurer = rememberTextMeasurer()
    val axisTextStyle = PersonaTheme.type.micro.copy(color = palette.ink3)
    val n = model.labels.size

    val leftScale = remember(model, compact) { ExtensionChartV17Math.axisScale(model, V17Axis.Left, compact) }
    val rightScale = remember(model, compact) { ExtensionChartV17Math.axisScale(model, V17Axis.Right, compact) }
    val barGroups = remember(model) { ExtensionChartV17Math.layoutBars(model) }
    val areaGroups = remember(model) { ExtensionChartV17Math.layoutAreas(model) }

    val leftTickLayouts = remember(model, leftScale, compact, dualAxis, axisTextStyle) {
        if (compact || !dualAxis) emptyList()
        else leftScale.ticks.map { measurer.measure(model.leftAxisLabel(it), axisTextStyle, maxLines = 1) }
    }
    val rightSideScale = if (model.usesRightAxis) rightScale else leftScale
    val rightSideFormatter = if (model.usesRightAxis) model.rightAxisLabel else model.leftAxisLabel
    val rightTickLayouts = remember(model, rightSideScale, compact, axisTextStyle) {
        if (compact) emptyList()
        else rightSideScale.ticks.map { measurer.measure(rightSideFormatter(it), axisTextStyle, maxLines = 1) }
    }
    val xLabels: List<TextLayoutResult> = remember(model.labels, axisTextStyle) {
        model.labels.map { measurer.measure(it, axisTextStyle, maxLines = 1) }
    }

    val currentPick by rememberUpdatedState(picked)
    val pick by rememberUpdatedState(onPick)
    val rawLeftGutter = (leftTickLayouts.maxOfOrNull { it.size.width } ?: 0).toFloat()
    val rawRightGutter = (rightTickLayouts.maxOfOrNull { it.size.width } ?: 0).toFloat()

    Canvas(
        modifier
            .pointerInput(n, rawLeftGutter, rawRightGutter, model.hasBars, compact) {
                val gap = Tokens.Space.s.dense.toPx()
                val edgePad = (if (compact) Tokens.Space.xs else Tokens.Space.sm).toPx()
                fun geometry(): Pair<Float, Float> {
                    val maxGutter = size.width * 0.24f
                    val leftGutter = if (rawLeftGutter > 0f) min(rawLeftGutter, maxGutter) + gap else 0f
                    val rightGutter = if (rawRightGutter > 0f) min(rawRightGutter, maxGutter) + gap else 0f
                    val plotW = (size.width - leftGutter - rightGutter).coerceAtLeast(1f)
                    return leftGutter to plotW
                }
                detectTapGestures { offset ->
                    val (plotLeft, plotW) = geometry()
                    if (offset.x < plotLeft || offset.x > plotLeft + plotW) {
                        pick(null)
                    } else {
                        val xs = ExtensionChartV17Math.xPositions(n, plotLeft, plotW, model.hasBars, edgePad)
                        val idx = ExtensionChartV17Math.nearestIndex(offset.x, xs)
                        pick(if (currentPick == idx) null else idx)
                    }
                }
            }
            .pointerInput(n, rawLeftGutter, rawRightGutter, model.hasBars, compact) {
                val gap = Tokens.Space.s.dense.toPx()
                val edgePad = (if (compact) Tokens.Space.xs else Tokens.Space.sm).toPx()
                fun geometry(): Pair<Float, Float> {
                    val maxGutter = size.width * 0.24f
                    val leftGutter = if (rawLeftGutter > 0f) min(rawLeftGutter, maxGutter) + gap else 0f
                    val rightGutter = if (rawRightGutter > 0f) min(rawRightGutter, maxGutter) + gap else 0f
                    val plotW = (size.width - leftGutter - rightGutter).coerceAtLeast(1f)
                    return leftGutter to plotW
                }
                detectHorizontalDragGestures(onDragEnd = {}) { change, _ ->
                    change.consume()
                    val (plotLeft, plotW) = geometry()
                    val xs = ExtensionChartV17Math.xPositions(n, plotLeft, plotW, model.hasBars, edgePad)
                    pick(ExtensionChartV17Math.nearestIndex(change.position.x.coerceIn(plotLeft, plotLeft + plotW), xs))
                }
            },
    ) {
        val gap = Tokens.Space.s.dense.toPx()
        val labelTopGap = Tokens.Space.sm.toPx()
        val topPad = Tokens.Space.xs.toPx()
        val edgePad = (if (compact) Tokens.Space.xs else Tokens.Space.sm).toPx()
        val lineStrokePx = Tokens.Size.line.toPx()
        val refStrokePx = Tokens.Size.lineMedium.toPx()
        val dashPx = Tokens.Space.xs.toPx()
        val dataStrokePx = (if (compact) Tokens.Size.lineMedium else Tokens.Space.xxs).toPx()
        val dotRadiusPx = (if (compact) Tokens.Space.xxs else Tokens.Size.bar).toPx()
        val haloRadiusPx = Tokens.Space.xs.toPx() + Tokens.Size.line.toPx()
        val pickedDotRadiusPx = Tokens.Size.bar.toPx() + Tokens.Size.hairline.toPx()
        val padXs = Tokens.Space.xs.toPx()
        val padXxs = Tokens.Space.xxs.toPx()

        val maxGutter = size.width * 0.24f
        val leftGutterWidth = if (rawLeftGutter > 0f) min(rawLeftGutter, maxGutter) else 0f
        val rightGutterWidth = if (rawRightGutter > 0f) min(rawRightGutter, maxGutter) else 0f
        val plotLeft = if (leftGutterWidth > 0f) leftGutterWidth + gap else 0f
        val plotRight = (size.width - if (rightGutterWidth > 0f) rightGutterWidth + gap else 0f).coerceAtLeast(plotLeft + 1f)
        val plotWidth = (plotRight - plotLeft).coerceAtLeast(1f)

        val xLabelHeight = xLabels.maxOfOrNull { it.size.height }?.toFloat() ?: 0f
        val plotBottom = (size.height - xLabelHeight - labelTopGap).coerceAtLeast(topPad + 1f)
        val plotHeight = (plotBottom - topPad).coerceAtLeast(1f)

        fun yFor(side: V17Axis, value: Double): Float {
            val scale = if (side == V17Axis.Right) rightScale else leftScale
            val span = (scale.high - scale.low).takeIf { it > 0.0 } ?: 1.0
            return (topPad + plotHeight * (1.0 - (value - scale.low) / span)).toFloat()
        }

        fun zeroY(side: V17Axis): Float {
            val scale = if (side == V17Axis.Right) rightScale else leftScale
            return yFor(side, 0.0.coerceIn(scale.low, scale.high))
        }

        val xs = ExtensionChartV17Math.xPositions(n, plotLeft, plotWidth, model.hasBars, edgePad)
        val slotWidth = if (n > 0) plotWidth / n else plotWidth

        // 1. Reference bands (shaded range under grid and data)
        val bandAlpha = if (palette.dark) 0.14f else 0.09f
        for (band in model.referenceBands) {
            val y1 = yFor(band.axis, band.from)
            val y2 = yFor(band.axis, band.to)
            val bandTop = min(y1, y2).coerceIn(topPad, plotBottom)
            val bandBottom = max(y1, y2).coerceIn(topPad, plotBottom)
            if (bandBottom > bandTop) {
                drawRect(
                    color = annotationColor(palette, band.tone).copy(alpha = bandAlpha),
                    topLeft = Offset(plotLeft, bandTop),
                    size = Size(plotWidth, bandBottom - bandTop),
                )
            }
        }

        // 2. Grid lines & axis ticks
        val gridSide = if (model.hasLeftContent) V17Axis.Left else V17Axis.Right
        val gridScale = if (gridSide == V17Axis.Left) leftScale else rightScale
        if (!compact) {
            gridScale.ticks.forEachIndexed { k, tick ->
                val yy = yFor(gridSide, tick)
                val gridColor = if (tick == 0.0) palette.ink3.copy(alpha = 0.5f) else palette.line
                drawLine(gridColor, Offset(plotLeft, yy), Offset(plotRight, yy), lineStrokePx)
                if (dualAxis) {
                    leftTickLayouts.getOrNull(k)?.let { layout ->
                        val tx = (plotLeft - gap - layout.size.width).coerceAtLeast(0f)
                        val ty = (yy - layout.size.height / 2f).coerceIn(topPad, max(topPad, plotBottom - layout.size.height))
                        drawText(layout, topLeft = Offset(tx, ty))
                    }
                }
            }
            rightSideScale.ticks.forEachIndexed { k, tick ->
                val targetSide = if (model.usesRightAxis) V17Axis.Right else V17Axis.Left
                val yy = yFor(targetSide, tick)
                rightTickLayouts.getOrNull(k)?.let { layout ->
                    val ty = (yy - layout.size.height / 2f).coerceIn(topPad, max(topPad, plotBottom - layout.size.height))
                    drawText(layout, topLeft = Offset(plotRight + gap, ty))
                }
            }
        } else {
            val sides = buildList {
                if (model.hasLeftContent) add(V17Axis.Left)
                if (model.usesRightAxis) add(V17Axis.Right)
            }
            for (side in sides) {
                val scale = if (side == V17Axis.Right) rightScale else leftScale
                if (scale.low <= 0.0 && scale.high >= 0.0) {
                    drawLine(palette.line, Offset(plotLeft, zeroY(side)), Offset(plotRight, zeroY(side)), lineStrokePx)
                }
            }
        }

        // 3. Picked column highlight (when bars exist)
        if (picked != null && model.hasBars && picked in xs.indices) {
            drawRoundRect(
                color = palette.ink.copy(alpha = 0.06f),
                topLeft = Offset(plotLeft + slotWidth * picked, topPad),
                size = Size(slotWidth, plotHeight),
                cornerRadius = CornerRadius(padXs, padXs),
            )
        }

        // 4. Bars (bottom data layer)
        if (barGroups.isNotEmpty()) {
            val slotCount = barGroups.size
            val maxSingleBar = (if (compact) Tokens.Space.l else Tokens.Space.xl).toPx()
            val interBarGap = padXxs
            val available = slotWidth * (if (compact) 0.68f else 0.64f) - interBarGap * (slotCount - 1)
            val barWidth = max(lineStrokePx, min(maxSingleBar, available / slotCount))
            val totalGroupWidth = slotCount * barWidth + interBarGap * (slotCount - 1)
            val cornerPx = min(padXs, barWidth / 2f)

            for (group in barGroups) {
                for (i in 0 until n) {
                    val spans = group.columns.getOrNull(i).orEmpty()
                    if (spans.isEmpty()) continue
                    val alpha = if (picked != null && i != picked) 0.35f else 1f
                    val barX = xs[i] - totalGroupWidth / 2f + group.slot * (barWidth + interBarGap)
                    for (span in spans) {
                        var base = yFor(group.axis, span.from)
                        var end = yFor(group.axis, span.to)
                        if (abs(end - base) < 0.5f) continue
                        val dir = if (end < base) -1f else 1f
                        if (model.stacked && span.from != 0.0) base += dir * lineStrokePx
                        if (model.stacked && !span.isEnd) end -= dir * lineStrokePx
                        if ((end - base) * dir <= 0f) continue
                        val topY = min(base, end)
                        val height = max(lineStrokePx, abs(end - base))
                        val color = colors[span.seriesIndex].copy(alpha = alpha)
                        if (span.isEnd) {
                            drawRoundRect(
                                color = color,
                                topLeft = Offset(barX, topY),
                                size = Size(barWidth, height),
                                cornerRadius = CornerRadius(min(cornerPx, height / 2f), min(cornerPx, height / 2f)),
                            )
                        } else {
                            drawRect(color = color, topLeft = Offset(barX, topY), size = Size(barWidth, height))
                        }
                    }
                }
            }
        }

        // 5. Areas (middle data layer, broken at missing readings; isolated dots drawn after reference labels)
        val areaAlpha = if (model.stacked) 0.30f else if (model.series.size > 1) 0.16f else 0.22f
        val areaIsolatedDots = mutableListOf<Pair<Offset, Color>>()
        for (group in areaGroups) {
            group.members.forEachIndexed { local, member ->
                val bands = group.bands[local]
                val color = colors[member.index]
                val runs = ExtensionChartV17Math.areaRuns(member, bands, n)
                for (run in runs) {
                    if (run.size == 1) {
                        val idx = run[0]
                        val yy = yFor(member.axis, bands[idx].to)
                        areaIsolatedDots.add(Offset(xs[idx], yy) to color)
                        continue
                    }
                    val linePath = Path().apply {
                        run.forEachIndexed { pos, idx ->
                            val px = xs[idx]
                            val py = yFor(member.axis, bands[idx].to)
                            if (pos == 0) moveTo(px, py) else lineTo(px, py)
                        }
                    }
                    val fillPath = Path().apply {
                        addPath(linePath)
                        for (pos in run.lastIndex downTo 0) {
                            val idx = run[pos]
                            lineTo(xs[idx], yFor(member.axis, bands[idx].from))
                        }
                        close()
                    }
                    drawPath(fillPath, color.copy(alpha = areaAlpha))
                    drawPath(linePath, color, style = Stroke(dataStrokePx, cap = StrokeCap.Round, join = StrokeJoin.Round))
                }
            }
        }

        // 6. Line strokes (top data layer, broken at missing readings)
        for (member in model.series) {
            if (member.kind != V17SeriesKind.Line) continue
            val color = colors[member.index]
            val runs = ExtensionChartV17Math.valueRuns(member.points, n)
            for (run in runs) {
                if (run.size < 2) continue
                val linePath = Path().apply {
                    run.forEachIndexed { pos, idx ->
                        val px = xs[idx]
                        val py = yFor(member.axis, member.points[idx].value)
                        if (pos == 0) moveTo(px, py) else lineTo(px, py)
                    }
                }
                if (model.series.size == 1) {
                    val wash = Path().apply {
                        addPath(linePath)
                        lineTo(xs[run.last()], zeroY(member.axis))
                        lineTo(xs[run.first()], zeroY(member.axis))
                        close()
                    }
                    drawPath(wash, color.copy(alpha = 0.10f))
                }
                drawPath(linePath, color, style = Stroke(dataStrokePx, cap = StrokeCap.Round, join = StrokeJoin.Round))
            }
        }

        // 7. Reference lines (dashed across the plot)
        val dashEffect = PathEffect.dashPathEffect(floatArrayOf(dashPx, dashPx), 0f)
        for (line in model.referenceLines) {
            val yy = yFor(line.axis, line.value).coerceIn(topPad, plotBottom)
            drawLine(
                color = annotationColor(palette, line.tone),
                start = Offset(plotLeft, yy),
                end = Offset(plotRight, yy),
                strokeWidth = refStrokePx,
                pathEffect = dashEffect,
            )
        }

        // 8. Reference labels (collision-managed per axis, drawn below data dots and hidden while inspecting)
        if (picked == null && !compact && plotWidth > padXs * 4f) {
            val maxLabelW = max(1, ((plotWidth / 2f) - padXs * 2f).toInt())
            val labelMeasurements = LinkedHashMap<String, TextLayoutResult>()
            val inputs = mutableListOf<V17LabelInput>()

            model.referenceBands.forEachIndexed { i, band ->
                val text = band.label ?: return@forEachIndexed
                val id = "band-$i"
                val layout = measurer.measure(
                    text = text,
                    style = axisTextStyle.copy(color = annotationLabelColor(palette, band.tone)),
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    constraints = Constraints(maxWidth = maxLabelW),
                )
                labelMeasurements[id] = layout
                val bandTop = min(yFor(band.axis, band.from), yFor(band.axis, band.to))
                inputs.add(V17LabelInput(id = id, axis = band.axis, desiredY = bandTop + padXxs, text = text))
            }

            model.referenceLines.forEachIndexed { i, line ->
                val text = line.label ?: return@forEachIndexed
                val id = "line-$i"
                val layout = measurer.measure(
                    text = text,
                    style = axisTextStyle.copy(color = annotationLabelColor(palette, line.tone)),
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    constraints = Constraints(maxWidth = maxLabelW),
                )
                labelMeasurements[id] = layout
                val yy = yFor(line.axis, line.value)
                val above = yy - layout.size.height - padXxs
                val desired = if (above < topPad) yy + padXxs else above
                inputs.add(V17LabelInput(id = id, axis = line.axis, desiredY = desired, text = text))
            }

            val lineHeight = labelMeasurements.values.maxOfOrNull { it.size.height }?.toFloat() ?: 0f
            val placed = ExtensionChartV17Math.layoutReferenceLabels(
                labels = inputs,
                top = topPad,
                bottom = max(topPad, plotBottom - lineHeight),
                minGap = lineHeight + padXxs,
            )
            for (item in placed) {
                if (!item.visible) continue
                val layout = labelMeasurements[item.id] ?: continue
                val tx = if (item.axis == V17Axis.Right) plotRight - padXs - layout.size.width else plotLeft + padXs
                val pillLeft = (tx - padXxs).coerceAtLeast(plotLeft)
                val pillTop = (item.placedY - padXxs / 2f).coerceAtLeast(topPad)
                drawRoundRect(
                    color = palette.surface.copy(alpha = 0.85f),
                    topLeft = Offset(pillLeft, pillTop),
                    size = Size(layout.size.width + padXs, layout.size.height + padXxs),
                    cornerRadius = CornerRadius(padXxs, padXxs),
                )
                drawText(layout, topLeft = Offset(tx, item.placedY))
            }
        }

        // 8b. Data point dots (line dots and isolated area points drawn above reference labels so readings stay legible)
        val showAllDots = !compact && n <= 24
        for (member in model.series) {
            if (member.kind != V17SeriesKind.Line) continue
            val color = colors[member.index]
            val runs = ExtensionChartV17Math.valueRuns(member.points, n)
            val allValid = runs.flatten()
            val latest = allValid.lastOrNull()
            val isolated = runs.filter { it.size == 1 }.flatten().toSet()
            for (idx in allValid) {
                if (showAllDots || idx == latest || idx in isolated) {
                    val pt = Offset(xs[idx], yFor(member.axis, member.points[idx].value))
                    val r = if (idx == latest) pickedDotRadiusPx else dotRadiusPx
                    drawCircle(palette.surface, r + lineStrokePx, pt)
                    drawCircle(color, r, pt)
                }
            }
        }
        for ((pt, color) in areaIsolatedDots) {
            drawCircle(palette.surface, haloRadiusPx, pt)
            drawCircle(color, dotRadiusPx, pt)
        }

        // 9. Inspection crosshair and highlight dots (skipping missing readings)
        if (picked != null && model.hasLineOrArea && picked in xs.indices) {
            val px = xs[picked]
            drawLine(palette.ink3, Offset(px, topPad), Offset(px, plotBottom), lineStrokePx)
            val areaLookup = areaGroups.flatMap { group ->
                group.members.mapIndexed { local, member -> member.index to group.bands[local] }
            }.toMap()
            for (member in model.series) {
                if (member.kind != V17SeriesKind.Line && member.kind != V17SeriesKind.Area) continue
                val pt = member.points.getOrNull(picked) ?: continue
                if (pt.missing) continue
                val value = if (member.kind == V17SeriesKind.Area) {
                    val band = areaLookup[member.index]?.getOrNull(picked) ?: continue
                    if (band.missing) continue
                    band.to
                } else {
                    pt.value
                }
                if (!value.isFinite()) continue
                val center = Offset(px, yFor(member.axis, value))
                drawCircle(palette.surface, haloRadiusPx, center)
                drawCircle(colors[member.index], pickedDotRadiusPx, center)
            }
        }

        // 10. X-axis labels along the bottom
        val widths = xLabels.map { it.size.width.toFloat() }
        val shown = if (compact) {
            ChartMath.endIndices(n, plotWidth, widths.firstOrNull() ?: 0f, widths.lastOrNull() ?: 0f, gap)
        } else {
            ChartMath.labelIndices(widths, plotWidth, gap)
        }
        for (i in shown) {
            val w = widths[i]
            val localLeft = when {
                compact && i == 0 -> 0f
                compact && i == n - 1 -> plotWidth - w
                else -> (xs[i] - plotLeft - w / 2f).coerceIn(0f, max(0f, plotWidth - w))
            }
            drawText(xLabels[i], topLeft = Offset(plotLeft + localLeft, plotBottom + labelTopGap))
        }
    }
}

private fun annotationColor(palette: PersonaPalette, tone: Tone): Color =
    if (tone == Tone.Neutral) palette.ink3 else palette.tone(tone).dot

private fun annotationLabelColor(palette: PersonaPalette, tone: Tone): Color =
    if (tone == Tone.Neutral) palette.ink3 else palette.tone(tone).text

internal fun buildV17AccessibilitySummary(
    model: V17ChartModel,
    separator: String,
    seriesSeparator: String,
    labeled: String,
    referencesFmt: String,
    refLineFmt: String,
    refLineLabeledFmt: String,
    refBandFmt: String,
    refBandLabeledFmt: String,
): String {
    val seriesText = model.series.joinToString(seriesSeparator) { s ->
        val values = model.labels.indices.joinToString(separator) { i ->
            "${model.labels[i]} ${s.points.getOrNull(i)?.display.orEmpty()}"
        }
        s.name?.let { labeled.format(it, values) } ?: values
    }
    fun formatAmount(value: Double, axis: V17Axis): String {
        val number = if (axis == V17Axis.Right) model.rightAxisLabel(value) else model.leftAxisLabel(value)
        val unit = model.unitFor(axis)
        return if (unit != null) "$number $unit" else number
    }
    val refs = buildList {
        for (line in model.referenceLines) {
            val amount = formatAmount(line.value, line.axis)
            add(line.label?.let { refLineLabeledFmt.format(it, amount) } ?: refLineFmt.format(amount))
        }
        for (band in model.referenceBands) {
            val from = formatAmount(band.from, band.axis)
            val to = formatAmount(band.to, band.axis)
            add(band.label?.let { refBandLabeledFmt.format(it, from, to) } ?: refBandFmt.format(from, to))
        }
    }
    if (refs.isEmpty()) return seriesText
    val refBlock = referencesFmt.format(refs.joinToString(separator))
    return if (seriesText.isEmpty()) refBlock else "$seriesText$seriesSeparator$refBlock"
}
