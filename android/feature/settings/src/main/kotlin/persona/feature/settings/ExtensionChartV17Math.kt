package persona.feature.settings

import java.util.Locale
import kotlin.math.abs
import kotlin.math.floor
import kotlin.math.max
import kotlin.math.min
import persona.core.contracts.api.ExtensionChartPoint
import persona.core.contracts.api.ExtensionChartSeries
import persona.core.contracts.api.ExtensionViewItem
import persona.core.contracts.generated.ExtensionChartAxis
import persona.core.contracts.generated.ExtensionChartSeriesKind
import persona.core.designsystem.ChartMath
import persona.core.designsystem.JHue
import persona.core.designsystem.Tone

// Pure UI v17 XY chart geometry: per-series kinds and axes, annotation-aware ranges, gap runs, bar/area stacks,
// and collision-free reference label placement. Kept Compose-free so every rule is verified directly on the JVM.

internal enum class V17Axis { Left, Right }

internal enum class V17SeriesKind { Bar, Line, Area }

internal data class V17Point(
    val label: String,
    val value: Double,
    val display: String,
    val missing: Boolean,
)

internal data class V17Series(
    val index: Int,
    val name: String?,
    val kind: V17SeriesKind,
    val axis: V17Axis,
    val points: List<V17Point>,
    val tone: Tone?,
    val hue: JHue?,
)

internal data class V17ReferenceLine(
    val value: Double,
    val label: String?,
    val tone: Tone,
    val axis: V17Axis,
)

internal data class V17ReferenceBand(
    val from: Double,
    val to: Double,
    val label: String?,
    val tone: Tone,
    val axis: V17Axis,
)

internal data class V17AxisScale(
    val low: Double,
    val high: Double,
    val ticks: List<Double>,
)

internal data class V17BarSpan(
    val seriesIndex: Int,
    val from: Double,
    val to: Double,
    val isEnd: Boolean,
)

internal data class V17BarGroup(
    val slot: Int,
    val axis: V17Axis,
    val members: List<V17Series>,
    val columns: List<List<V17BarSpan>>,
)

internal data class V17AreaBand(
    val from: Double,
    val to: Double,
    val missing: Boolean,
)

internal data class V17AreaGroup(
    val axis: V17Axis,
    val members: List<V17Series>,
    val bands: List<List<V17AreaBand>>,
)

internal data class V17LabelInput(
    val id: String,
    val axis: V17Axis,
    val desiredY: Float,
    val text: String,
)

internal data class V17PlacedLabel(
    val id: String,
    val axis: V17Axis,
    val text: String,
    val placedY: Float,
    val visible: Boolean,
)

internal data class V17ChartModel(
    val chartKind: V17SeriesKind,
    val labels: List<String>,
    val series: List<V17Series>,
    val stacked: Boolean,
    val leftUnit: String?,
    val rightUnit: String?,
    val referenceLines: List<V17ReferenceLine>,
    val referenceBands: List<V17ReferenceBand>,
    val leftAxisLabel: (Double) -> String,
    val rightAxisLabel: (Double) -> String,
) {
    val hasLeftContent: Boolean
        get() = hasAxisContent(V17Axis.Left)

    val usesRightAxis: Boolean
        get() = hasAxisContent(V17Axis.Right)

    val hasBars: Boolean
        get() = series.any { it.kind == V17SeriesKind.Bar }

    val hasLineOrArea: Boolean
        get() = series.any { it.kind == V17SeriesKind.Line || it.kind == V17SeriesKind.Area }

    fun hasAxisContent(side: V17Axis): Boolean =
        series.any { it.axis == side } ||
            referenceLines.any { it.axis == side } ||
            referenceBands.any { it.axis == side }

    fun unitFor(side: V17Axis): String? = if (side == V17Axis.Right) rightUnit else leftUnit
}

internal object ExtensionChartV17Math {
    private const val MaxSeries = 4
    private const val MaxPoints = 120
    private const val MaxReferenceLines = 8
    private const val MaxReferenceBands = 6

    /** Whether [item] carries any UI v17 XY chart field that the legacy renderer cannot represent. */
    fun isV17Chart(item: ExtensionViewItem): Boolean {
        if (item.type != "chart") return false
        if (chartKindOf(item.kind) == null) return false
        val series = item.series.orEmpty().take(MaxSeries)
        if (series.isEmpty()) return false
        return !item.rightUnit.isNullOrBlank() ||
            !item.referenceLines.isNullOrEmpty() ||
            !item.referenceBands.isNullOrEmpty() ||
            series.any { s ->
                s.kind != null ||
                    s.axis != null ||
                    s.points.take(MaxPoints).any(::isPointMissing)
            }
    }

    /** Builds a v17 XY chart model, or returns null when [item] should stay on the legacy renderer or cannot draw. */
    fun build(item: ExtensionViewItem, locale: Locale = Locale.ENGLISH): V17ChartModel? {
        if (!isV17Chart(item)) return null
        val fallbackKind = chartKindOf(item.kind) ?: return null
        val rawSeries = item.series.orEmpty().take(MaxSeries)
        val firstPoints = rawSeries.firstOrNull()?.points.orEmpty().take(MaxPoints)
        val labels = firstPoints.map { it.label }
        if (labels.isEmpty()) return null

        val leftUnit = item.unit?.takeIf { it.isNotBlank() }
        val rightUnit = item.rightUnit?.takeIf { it.isNotBlank() }
        val builtSeries = rawSeries.mapIndexed { idx, s ->
            val axis = axisOf(s.axis)
            val kind = kindOf(s, fallbackKind)
            val unit = if (axis == V17Axis.Right) rightUnit else leftUnit
            val points = labels.indices.map { i ->
                val raw = s.points.getOrNull(i)
                if (raw == null || isPointMissing(raw)) {
                    V17Point(labels[i], Double.NaN, "—", missing = true)
                } else {
                    V17Point(labels[i], raw.value, ExtensionViewText.display(raw.value, raw.display, unit, locale), missing = false)
                }
            }
            V17Series(
                index = idx,
                name = s.name?.takeIf { it.isNotBlank() },
                kind = kind,
                axis = axis,
                points = points,
                tone = s.tone?.takeIf { it.isNotBlank() }?.let(ExtensionViewText::tone),
                hue = ExtensionViewText.hue(s.color),
            )
        }

        val lines = item.referenceLines.orEmpty()
            .take(MaxReferenceLines)
            .filter { it.value.isFinite() }
            .map { line ->
                V17ReferenceLine(
                    value = line.value,
                    label = line.label?.takeIf { it.isNotBlank() },
                    tone = ExtensionViewText.tone(line.tone),
                    axis = axisOf(line.axis),
                )
            }

        val bands = item.referenceBands.orEmpty()
            .take(MaxReferenceBands)
            .filter { it.from.isFinite() && it.to.isFinite() && it.from < it.to }
            .map { band ->
                V17ReferenceBand(
                    from = band.from,
                    to = band.to,
                    label = band.label?.takeIf { it.isNotBlank() },
                    tone = ExtensionViewText.tone(band.tone),
                    axis = axisOf(band.axis),
                )
            }

        return V17ChartModel(
            chartKind = fallbackKind,
            labels = labels,
            series = builtSeries,
            stacked = item.stacked == true && builtSeries.size > 1,
            leftUnit = leftUnit,
            rightUnit = rightUnit,
            referenceLines = lines,
            referenceBands = bands,
            leftAxisLabel = { v -> ExtensionViewText.chartAxisNumber(v, leftUnit, locale) },
            rightAxisLabel = { v -> ExtensionViewText.chartAxisNumber(v, rightUnit, locale) },
        )
    }

    fun chartKindOf(raw: String?): V17SeriesKind? = when (raw) {
        "bar" -> V17SeriesKind.Bar
        "line" -> V17SeriesKind.Line
        "area" -> V17SeriesKind.Area
        else -> null
    }

    fun kindOf(series: ExtensionChartSeries, fallback: V17SeriesKind): V17SeriesKind = when (series.kind) {
        ExtensionChartSeriesKind.Bar -> V17SeriesKind.Bar
        ExtensionChartSeriesKind.Line -> V17SeriesKind.Line
        ExtensionChartSeriesKind.Area -> V17SeriesKind.Area
        else -> fallback
    }

    fun axisOf(axis: ExtensionChartAxis?): V17Axis =
        if (axis == ExtensionChartAxis.Right) V17Axis.Right else V17Axis.Left

    fun isPointMissing(point: ExtensionChartPoint): Boolean =
        point.missing == true || !point.value.isFinite()

    /** Consecutive point indexes with real readings; any missing or non-finite reading splits the run. */
    fun valueRuns(points: List<V17Point>, n: Int = points.size): List<List<Int>> {
        val runs = mutableListOf<List<Int>>()
        var run = mutableListOf<Int>()
        for (i in 0 until n) {
            val p = points.getOrNull(i)
            if (p != null && !p.missing && p.value.isFinite()) {
                run.add(i)
            } else if (run.isNotEmpty()) {
                runs.add(run)
                run = mutableListOf()
            }
        }
        if (run.isNotEmpty()) runs.add(run)
        return runs
    }

    /** Unstacked bars each get a slot; stacked bars share one slot per axis so different units never stack together. */
    fun layoutBars(model: V17ChartModel): List<V17BarGroup> {
        val bars = model.series.filter { it.kind == V17SeriesKind.Bar }
        if (bars.isEmpty()) return emptyList()
        val groups: List<List<V17Series>> = if (model.stacked) {
            listOf(V17Axis.Left, V17Axis.Right).mapNotNull { axis ->
                bars.filter { it.axis == axis }.takeIf { it.isNotEmpty() }
            }
        } else {
            bars.map { listOf(it) }
        }
        val n = model.labels.size
        return groups.mapIndexed { slot, members ->
            val isStackedGroup = model.stacked && members.size > 1
            val columns = List(n) { i ->
                if (!isStackedGroup) {
                    val m = members.single()
                    val p = m.points.getOrNull(i)
                    if (p == null || p.missing || !p.value.isFinite()) emptyList()
                    else listOf(V17BarSpan(m.index, 0.0, p.value, isEnd = true))
                } else {
                    var up = 0.0
                    var down = 0.0
                    val raw = mutableListOf<Triple<Int, Double, Double>>()
                    var lastPositive = -1
                    var lastNegative = -1
                    for (m in members) {
                        val p = m.points.getOrNull(i) ?: continue
                        if (p.missing || !p.value.isFinite()) continue
                        val v = p.value
                        if (v >= 0.0) {
                            val from = up
                            up += v
                            raw.add(Triple(m.index, from, up))
                            lastPositive = raw.lastIndex
                        } else {
                            val from = down
                            down += v
                            raw.add(Triple(m.index, from, down))
                            lastNegative = raw.lastIndex
                        }
                    }
                    raw.mapIndexed { idx, (seriesIndex, from, to) ->
                        V17BarSpan(seriesIndex, from, to, isEnd = idx == lastPositive || idx == lastNegative)
                    }
                }
            }
            V17BarGroup(slot = slot, axis = members.first().axis, members = members, columns = columns)
        }
    }

    /** Areas stack only with areas on the same axis; missing readings never contribute to stacks or bridge gaps. */
    fun layoutAreas(model: V17ChartModel): List<V17AreaGroup> {
        val areas = model.series.filter { it.kind == V17SeriesKind.Area }
        if (areas.isEmpty()) return emptyList()
        val groups: List<List<V17Series>> = if (model.stacked) {
            listOf(V17Axis.Left, V17Axis.Right).mapNotNull { axis ->
                areas.filter { it.axis == axis }.takeIf { it.isNotEmpty() }
            }
        } else {
            areas.map { listOf(it) }
        }
        val n = model.labels.size
        return groups.map { members ->
            val isStackedGroup = model.stacked && members.size > 1
            val acc = DoubleArray(n)
            val bands = members.map { member ->
                List(n) { i ->
                    val p = member.points.getOrNull(i)
                    if (p == null || p.missing || !p.value.isFinite()) {
                        V17AreaBand(from = if (isStackedGroup) acc[i] else 0.0, to = if (isStackedGroup) acc[i] else 0.0, missing = true)
                    } else if (!isStackedGroup) {
                        V17AreaBand(from = 0.0, to = p.value, missing = false)
                    } else {
                        val from = acc[i]
                        acc[i] = from + p.value
                        V17AreaBand(from = from, to = acc[i], missing = false)
                    }
                }
            }
            V17AreaGroup(axis = members.first().axis, members = members, bands = bands)
        }
    }

    /** Continuous index runs for an area series whose bands are valid and non-missing. */
    fun areaRuns(series: V17Series, bands: List<V17AreaBand>, n: Int): List<List<Int>> {
        val runs = mutableListOf<List<Int>>()
        for (segment in valueRuns(series.points, n)) {
            var current = mutableListOf<Int>()
            for (i in segment) {
                val band = bands.getOrNull(i)
                if (band != null && !band.missing && band.from.isFinite() && band.to.isFinite()) {
                    current.add(i)
                } else if (current.isNotEmpty()) {
                    runs.add(current)
                    current = mutableListOf()
                }
            }
            if (current.isNotEmpty()) runs.add(current)
        }
        return runs
    }

    /**
     * Independent value scale for [side]. Missing values never contribute; reference lines and both band endpoints do.
     * Any bar or area series on [side] pins the scale to include zero; a line-only or annotation-only axis fits its data.
     */
    fun axisScale(model: V17ChartModel, side: V17Axis, compact: Boolean): V17AxisScale {
        val members = model.series.filter { it.axis == side }
        val values = mutableListOf<Double>()

        val bars = layoutBars(model).filter { it.axis == side }
        for (group in bars) {
            for (col in group.columns) {
                for (span in col) {
                    if (span.from.isFinite()) values.add(span.from)
                    if (span.to.isFinite()) values.add(span.to)
                }
            }
        }

        val areas = layoutAreas(model).filter { it.axis == side }
        for (group in areas) {
            for (seriesBands in group.bands) {
                for (band in seriesBands) {
                    if (!band.missing && band.from.isFinite() && band.to.isFinite()) {
                        values.add(band.from)
                        values.add(band.to)
                    }
                }
            }
        }

        for (lineSeries in members.filter { it.kind == V17SeriesKind.Line }) {
            for (p in lineSeries.points) {
                if (!p.missing && p.value.isFinite()) values.add(p.value)
            }
        }

        for (line in model.referenceLines) {
            if (line.axis == side && line.value.isFinite()) values.add(line.value)
        }
        for (band in model.referenceBands) {
            if (band.axis == side) {
                if (band.from.isFinite()) values.add(band.from)
                if (band.to.isFinite()) values.add(band.to)
            }
        }

        val pinsZero = members.any { it.kind == V17SeriesKind.Bar || it.kind == V17SeriesKind.Area }
        var low = if (values.isNotEmpty()) values.min() else 0.0
        var high = if (values.isNotEmpty()) values.max() else 1.0
        if (pinsZero) {
            low = min(low, 0.0)
            high = max(high, 0.0)
        }
        if (high <= low) {
            val pad = if (low == 0.0) 1.0 else max(abs(low) * 0.1, 1.0)
            if (pinsZero && low >= 0.0) {
                low = 0.0
                high = if (high == 0.0) 1.0 else high + pad
            } else {
                low -= pad
                high += pad
            }
        }
        val ticks = if (compact) listOf(low, high) else ChartMath.ticks(low, high, count = 3)
        val bottom = ticks.minOrNull() ?: low
        val top = (ticks.maxOrNull() ?: high).let { if (it <= bottom) bottom + 1.0 else it }
        return V17AxisScale(low = bottom, high = top, ticks = ticks)
    }

    /** X centers for each label index within [plotLeft]..([plotLeft]+[plotWidth]). */
    fun xPositions(n: Int, plotLeft: Float, plotWidth: Float, banded: Boolean, edgePad: Float): List<Float> {
        if (n <= 0) return emptyList()
        if (banded) {
            val slot = plotWidth / n
            return List(n) { i -> plotLeft + slot * (i + 0.5f) }
        }
        if (n == 1) return listOf(plotLeft + plotWidth / 2f)
        val inner = max(0f, plotWidth - 2f * edgePad)
        return List(n) { i -> plotLeft + edgePad + inner * i / (n - 1) }
    }

    /** Nearest point index for touch coordinate [x] given precomputed [xs]. */
    fun nearestIndex(x: Float, xs: List<Float>): Int {
        if (xs.isEmpty()) return 0
        var best = 0
        var bestDist = abs(xs[0] - x)
        for (i in 1 until xs.size) {
            val dist = abs(xs[i] - x)
            if (dist < bestDist) {
                bestDist = dist
                best = i
            }
        }
        return best
    }

    /**
     * Collision-free top-Y positions for reference labels on each side of the plot.
     * Labels move no more than needed to keep [minGap] spacing; excess labels are omitted instead of overlapping.
     */
    fun layoutReferenceLabels(
        labels: List<V17LabelInput>,
        top: Float,
        bottom: Float,
        minGap: Float,
    ): List<V17PlacedLabel> {
        val result = labels.map { V17PlacedLabel(it.id, it.axis, it.text, it.desiredY, visible = false) }.toMutableList()
        if (minGap <= 0f || bottom < top) return result
        val capacity = max(0, floor(((bottom - top) / minGap).toDouble()).toInt() + 1)
        if (capacity == 0) return result

        for (axis in listOf(V17Axis.Left, V17Axis.Right)) {
            val group = labels.withIndex()
                .filter { (_, l) -> l.axis == axis && l.text.isNotBlank() && l.desiredY.isFinite() }
                .sortedWith(compareBy<IndexedValue<V17LabelInput>> { it.value.desiredY }.thenBy { it.index })
                .take(capacity)
            if (group.isEmpty()) continue

            val placed = FloatArray(group.size)
            var previous = top - minGap
            for (i in group.indices) {
                val y = max(max(top, min(bottom, group[i].value.desiredY)), previous + minGap)
                placed[i] = y
                previous = y
            }
            if (placed.last() > bottom) {
                placed[placed.lastIndex] = bottom
                for (i in placed.lastIndex - 1 downTo 0) {
                    placed[i] = min(placed[i], placed[i + 1] - minGap)
                }
            }
            for (i in group.indices) {
                val orig = group[i]
                result[orig.index] = V17PlacedLabel(
                    id = orig.value.id,
                    axis = orig.value.axis,
                    text = orig.value.text,
                    placedY = placed[i].coerceIn(top, bottom),
                    visible = true,
                )
            }
        }
        return result
    }
}
