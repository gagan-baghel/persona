package persona.feature.settings

import java.util.Locale
import org.junit.Assert.*
import org.junit.Test
import persona.core.contracts.api.ExtensionChartPoint
import persona.core.contracts.api.ExtensionChartSeries
import persona.core.contracts.api.ExtensionViewItem
import persona.core.contracts.generated.ExtensionChartAxis
import persona.core.contracts.generated.ExtensionChartReferenceBand
import persona.core.contracts.generated.ExtensionChartReferenceLine
import persona.core.contracts.generated.ExtensionChartSeriesKind
import persona.core.designsystem.Tone

class ExtensionChartV17MathTest {
    @Test fun detectsOnlyValidV17XyChartsAndKeepsLegacyChartsUnchanged() {
        val legacy = ExtensionViewItem(
            type = "chart",
            kind = "bar",
            unit = "steps",
            series = listOf(
                ExtensionChartSeries(
                    name = "Steps",
                    points = listOf(
                        ExtensionChartPoint("Mon", 9000.0, missing = false),
                        ExtensionChartPoint("Tue", 8200.0),
                    ),
                ),
            ),
            rightUnit = "",
        )
        assertFalse(ExtensionChartV17Math.isV17Chart(legacy))
        assertNull(ExtensionChartV17Math.build(legacy))

        val pieWithV17 = legacy.copy(
            kind = "pie",
            referenceLines = listOf(ExtensionChartReferenceLine(50.0, "Half")),
        )
        assertFalse(ExtensionChartV17Math.isV17Chart(pieWithV17))
        assertNull(ExtensionChartV17Math.build(pieWithV17))

        val unknownChartKind = legacy.copy(
            kind = "future_radar",
            referenceLines = listOf(ExtensionChartReferenceLine(50.0)),
        )
        assertFalse(ExtensionChartV17Math.isV17Chart(unknownChartKind))
        assertFalse(ExtensionViewText.drawable(unknownChartKind))

        val withRefLine = legacy.copy(referenceLines = listOf(ExtensionChartReferenceLine(8000.0, "Goal", "positive")))
        assertTrue(ExtensionChartV17Math.isV17Chart(withRefLine))
        assertNotNull(ExtensionChartV17Math.build(withRefLine))

        val withMissing = legacy.copy(
            series = listOf(
                ExtensionChartSeries(
                    name = "Steps",
                    points = listOf(
                        ExtensionChartPoint("Mon", 9000.0),
                        ExtensionChartPoint("Tue", 0.0, missing = true),
                    ),
                ),
            ),
        )
        assertTrue(ExtensionChartV17Math.isV17Chart(withMissing))
        val missingModel = requireNotNull(ExtensionChartV17Math.build(withMissing))
        assertTrue(missingModel.series.single().points[1].missing)
        assertEquals("—", missingModel.series.single().points[1].display)

        val withNaN = legacy.copy(
            series = listOf(
                ExtensionChartSeries(
                    name = "Steps",
                    points = listOf(
                        ExtensionChartPoint("Mon", Double.NaN),
                        ExtensionChartPoint("Tue", 7000.0),
                    ),
                ),
            ),
        )
        assertTrue(ExtensionChartV17Math.isV17Chart(withNaN))
        assertTrue(requireNotNull(ExtensionChartV17Math.build(withNaN)).series.single().points[0].missing)
    }

    @Test fun fallsBackGracefullyOnUnknownSeriesKindAndAxis() {
        val item = ExtensionViewItem(
            type = "chart",
            kind = "area",
            unit = "kcal",
            series = listOf(
                ExtensionChartSeries(
                    name = "Intake",
                    kind = ExtensionChartSeriesKind.Unknown("radar"),
                    axis = ExtensionChartAxis.Unknown("top"),
                    points = listOf(ExtensionChartPoint("Mon", 2100.0), ExtensionChartPoint("Tue", 1950.0)),
                ),
            ),
        )
        val model = requireNotNull(ExtensionChartV17Math.build(item))
        val series = model.series.single()
        assertEquals(V17SeriesKind.Area, series.kind)
        assertEquals(V17Axis.Left, series.axis)
        assertTrue(model.hasLeftContent)
        assertFalse(model.usesRightAxis)
    }

    @Test fun computesIndependentAxesWithAnnotationInclusionAndZeroPinRules() {
        val item = ExtensionViewItem(
            type = "chart",
            kind = "bar",
            unit = "steps",
            rightUnit = "h",
            referenceLines = listOf(
                ExtensionChartReferenceLine(10000.0, "Goal", "positive"),
                ExtensionChartReferenceLine(6.0, "Min", "caution", ExtensionChartAxis.Right),
            ),
            referenceBands = listOf(
                ExtensionChartReferenceBand(7.0, 9.0, "Normal", "positive", ExtensionChartAxis.Right),
                // Invalid band (from >= to) must be filtered out.
                ExtensionChartReferenceBand(12.0, 10.0, "Invalid", "danger", ExtensionChartAxis.Right),
            ),
            series = listOf(
                ExtensionChartSeries(
                    name = "Steps",
                    points = listOf(
                        ExtensionChartPoint("Mon", 9000.0),
                        ExtensionChartPoint("Tue", 0.0, missing = true),
                        ExtensionChartPoint("Wed", 7200.0),
                    ),
                ),
                ExtensionChartSeries(
                    name = "Sleep",
                    kind = ExtensionChartSeriesKind.Line,
                    axis = ExtensionChartAxis.Right,
                    points = listOf(
                        ExtensionChartPoint("Mon", 7.5),
                        ExtensionChartPoint("Tue", 6.2),
                        ExtensionChartPoint("Wed", 8.1),
                    ),
                ),
            ),
        )
        val model = requireNotNull(ExtensionChartV17Math.build(item, Locale.ENGLISH))
        assertTrue(model.hasLeftContent)
        assertTrue(model.usesRightAxis)
        assertEquals(1, model.referenceBands.size)
        assertEquals("7.5 h", model.series[1].points[0].display)
        assertEquals("—", model.series[0].points[1].display)

        val leftScale = ExtensionChartV17Math.axisScale(model, V17Axis.Left, compact = false)
        assertEquals(0.0, leftScale.low, 0.0)
        assertTrue(leftScale.high >= 10000.0)

        // Right axis has only a line series and annotations (6..9): should fit tightly without forcing zero.
        val rightScale = ExtensionChartV17Math.axisScale(model, V17Axis.Right, compact = false)
        assertTrue("Right axis should stay close-fitting above 0, got ${rightScale.low}", rightScale.low >= 5.0)
        assertTrue(rightScale.high >= 9.0)
    }

    @Test fun splitsMissingRunsAndKeepsStackedBarsAndAreasPerAxis() {
        val item = ExtensionViewItem(
            type = "chart",
            kind = "bar",
            stacked = true,
            unit = "min",
            rightUnit = "bpm",
            series = listOf(
                ExtensionChartSeries(
                    name = "Cardio",
                    kind = ExtensionChartSeriesKind.Bar,
                    points = listOf(
                        ExtensionChartPoint("Mon", 30.0),
                        ExtensionChartPoint("Tue", 0.0, missing = true),
                        ExtensionChartPoint("Wed", 45.0),
                        ExtensionChartPoint("Thu", 0.0, missing = true),
                        ExtensionChartPoint("Fri", 20.0),
                    ),
                ),
                ExtensionChartSeries(
                    name = "Strength",
                    kind = ExtensionChartSeriesKind.Bar,
                    points = listOf(
                        ExtensionChartPoint("Mon", 20.0),
                        ExtensionChartPoint("Tue", 0.0, missing = true),
                        ExtensionChartPoint("Wed", 15.0),
                        ExtensionChartPoint("Thu", 0.0, missing = true),
                        ExtensionChartPoint("Fri", 25.0),
                    ),
                ),
                ExtensionChartSeries(
                    name = "Zone",
                    kind = ExtensionChartSeriesKind.Area,
                    axis = ExtensionChartAxis.Right,
                    points = listOf(
                        ExtensionChartPoint("Mon", 120.0),
                        ExtensionChartPoint("Tue", 130.0),
                        ExtensionChartPoint("Wed", 0.0, missing = true),
                        ExtensionChartPoint("Thu", 118.0),
                        ExtensionChartPoint("Fri", 0.0, missing = true),
                    ),
                ),
                ExtensionChartSeries(
                    name = "Peak",
                    kind = ExtensionChartSeriesKind.Line,
                    axis = ExtensionChartAxis.Right,
                    points = listOf(
                        ExtensionChartPoint("Mon", 155.0),
                        ExtensionChartPoint("Tue", 0.0, missing = true),
                        ExtensionChartPoint("Wed", 162.0),
                        ExtensionChartPoint("Thu", 158.0),
                        ExtensionChartPoint("Fri", 0.0, missing = true),
                    ),
                ),
            ),
        )
        val model = requireNotNull(ExtensionChartV17Math.build(item))

        val bars = ExtensionChartV17Math.layoutBars(model)
        assertEquals(1, bars.size)
        assertEquals(V17Axis.Left, bars.single().axis)
        assertTrue(bars.single().columns[1].isEmpty())
        assertEquals(2, bars.single().columns[0].size)
        assertEquals(30.0, bars.single().columns[0][0].to, 0.0)
        assertEquals(50.0, bars.single().columns[0][1].to, 0.0)

        val areas = ExtensionChartV17Math.layoutAreas(model)
        assertEquals(1, areas.size)
        val areaRuns = ExtensionChartV17Math.areaRuns(areas.single().members.single(), areas.single().bands.single(), model.labels.size)
        assertEquals(listOf(listOf(0, 1), listOf(3)), areaRuns)

        val lineRuns = ExtensionChartV17Math.valueRuns(model.series[3].points, model.labels.size)
        assertEquals(listOf(listOf(0), listOf(2, 3)), lineRuns)
    }

    @Test fun enforcesAnnotationLimitsAndAvoidsLabelOverlap() {
        val manyLines = (1..12).map { i -> ExtensionChartReferenceLine(i * 10.0, "L$i", "neutral") }
        val manyBands = (1..10).map { i -> ExtensionChartReferenceBand(i * 1.0, i * 1.0 + 0.5, "B$i", "positive") }
        val item = ExtensionViewItem(
            type = "chart",
            kind = "line",
            referenceLines = manyLines,
            referenceBands = manyBands,
            series = listOf(ExtensionChartSeries("Val", points = listOf(ExtensionChartPoint("Mon", 50.0)))),
        )
        val model = requireNotNull(ExtensionChartV17Math.build(item))
        assertEquals(8, model.referenceLines.size)
        assertEquals(6, model.referenceBands.size)

        // Tight vertical space: 2 labels colliding at y=20 push apart by minGap=16, excess labels omit safely.
        val placed = ExtensionChartV17Math.layoutReferenceLabels(
            labels = listOf(
                V17LabelInput("a", V17Axis.Left, 20f, "Goal"),
                V17LabelInput("b", V17Axis.Left, 22f, "Limit"),
                V17LabelInput("c", V17Axis.Left, 24f, "Max"),
                V17LabelInput("r", V17Axis.Right, 20f, "Normal"),
            ),
            top = 0f,
            bottom = 24f,
            minGap = 16f,
        )
        val leftVisible = placed.filter { it.axis == V17Axis.Left && it.visible }
        assertEquals(2, leftVisible.size)
        assertTrue(leftVisible[1].placedY - leftVisible[0].placedY >= 15.9f)
        assertFalse(placed.single { it.id == "c" }.visible)
        assertTrue(placed.single { it.id == "r" }.visible)
    }

    @Test fun handlesRightAxisOnlyWithoutFakeLeftAxisAndFormatsAccessibilitySummary() {
        val item = ExtensionViewItem(
            type = "chart",
            kind = "line",
            rightUnit = "h",
            referenceLines = listOf(ExtensionChartReferenceLine(8.0, "Target", "positive", ExtensionChartAxis.Right)),
            series = listOf(
                ExtensionChartSeries(
                    name = "Sleep",
                    axis = ExtensionChartAxis.Right,
                    points = listOf(
                        ExtensionChartPoint("Mon", 7.5),
                        ExtensionChartPoint("Tue", 0.0, missing = true),
                    ),
                ),
            ),
        )
        val model = requireNotNull(ExtensionChartV17Math.build(item, Locale.ENGLISH))
        assertFalse(model.hasLeftContent)
        assertTrue(model.usesRightAxis)

        val summary = buildV17AccessibilitySummary(
            model = model,
            separator = ", ",
            seriesSeparator = "; ",
            labeled = "%1\$s: %2\$s",
            referencesFmt = "References: %1\$s",
            refLineFmt = "Reference line at %1\$s",
            refLineLabeledFmt = "%1\$s, reference line at %2\$s",
            refBandFmt = "Reference range %1\$s to %2\$s",
            refBandLabeledFmt = "%1\$s, reference range %2\$s to %3\$s",
        )
        assertTrue(summary, summary.contains("Sleep: Mon 7.5 h, Tue —"))
        assertTrue(summary, summary.contains("References: Target, reference line at 8 h"))
    }
}
