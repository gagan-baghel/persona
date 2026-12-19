package persona.feature.settings

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.click
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performTouchInput
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import java.util.Locale
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.api.ExtensionChartPoint
import persona.core.contracts.api.ExtensionChartSeries
import persona.core.contracts.api.ExtensionView
import persona.core.contracts.api.ExtensionViewItem
import persona.core.contracts.api.ExtensionViewSection
import persona.core.contracts.generated.ExtensionChartAxis
import persona.core.contracts.generated.ExtensionChartReferenceBand
import persona.core.contracts.generated.ExtensionChartReferenceLine
import persona.core.contracts.generated.ExtensionChartSeriesKind
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens

/**
 * 360dp Robolectric UI tests and optional screenshot captures (`-Dpersona.shots=<dir>`) for UI v17 mixed/dual-axis
 * charts: bar + area + line overlay, independent left/right axes and units, reference lines and bands, missing-point
 * gaps, touch inspection, wrapping legends, and legacy single-axis fallback.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "w360dp-h900dp-xhdpi")
class ExtensionChartV17UiTest {
    @get:Rule val rule = createComposeRule()

    private val handle = ExtensionViewHandle({ _, _ -> }, { _, _ -> }, {}, {})

    private fun englishMixedView(): ExtensionView = ExtensionView(
        title = "Weekly Health",
        sections = listOf(
            ExtensionViewSection(
                title = "Activity & Recovery",
                items = listOf(
                    ExtensionViewItem(
                        type = "chart",
                        key = "health-v17",
                        kind = "bar",
                        title = "Steps, active trend & sleep",
                        unit = "steps",
                        rightUnit = "h",
                        detail = "Missing readings appear as gaps instead of zero.",
                        referenceLines = listOf(
                            ExtensionChartReferenceLine(8000.0, "Goal 8K", "positive", ExtensionChartAxis.Left),
                            ExtensionChartReferenceLine(7.0, "Sleep min", "caution", ExtensionChartAxis.Right),
                        ),
                        referenceBands = listOf(
                            ExtensionChartReferenceBand(7.0, 9.0, "Normal sleep", "positive", ExtensionChartAxis.Right),
                        ),
                        series = listOf(
                            ExtensionChartSeries(
                                name = "Daily walking steps",
                                kind = ExtensionChartSeriesKind.Bar,
                                axis = ExtensionChartAxis.Left,
                                points = listOf(
                                    ExtensionChartPoint("Mon", 9200.0),
                                    ExtensionChartPoint("Tue", 0.0, missing = true),
                                    ExtensionChartPoint("Wed", 7400.0),
                                    ExtensionChartPoint("Thu", 10400.0),
                                    ExtensionChartPoint("Fri", 6800.0),
                                    ExtensionChartPoint("Sat", 11200.0),
                                    ExtensionChartPoint("Sun", 8600.0),
                                ),
                            ),
                            ExtensionChartSeries(
                                name = "Active baseline area",
                                kind = ExtensionChartSeriesKind.Area,
                                axis = ExtensionChartAxis.Left,
                                tone = "positive",
                                points = listOf(
                                    ExtensionChartPoint("Mon", 4800.0),
                                    ExtensionChartPoint("Tue", 4200.0),
                                    ExtensionChartPoint("Wed", 0.0, missing = true),
                                    ExtensionChartPoint("Thu", 5600.0),
                                    ExtensionChartPoint("Fri", 5100.0),
                                    ExtensionChartPoint("Sat", 0.0, missing = true),
                                    ExtensionChartPoint("Sun", 5400.0),
                                ),
                            ),
                            ExtensionChartSeries(
                                name = "Overnight sleep duration",
                                kind = ExtensionChartSeriesKind.Line,
                                axis = ExtensionChartAxis.Right,
                                tone = "caution",
                                points = listOf(
                                    ExtensionChartPoint("Mon", 7.6),
                                    ExtensionChartPoint("Tue", 6.2),
                                    ExtensionChartPoint("Wed", 8.1),
                                    ExtensionChartPoint("Thu", 0.0, missing = true),
                                    ExtensionChartPoint("Fri", 7.4),
                                    ExtensionChartPoint("Sat", 8.6),
                                    ExtensionChartPoint("Sun", 7.9),
                                ),
                            ),
                        ),
                    ),
                ),
            ),
        ),
    )

    private fun chineseMixedView(): ExtensionView = ExtensionView(
        title = "本周健康",
        sections = listOf(
            ExtensionViewSection(
                title = "步数与睡眠",
                items = listOf(
                    ExtensionViewItem(
                        type = "chart",
                        key = "health-v17-zh",
                        kind = "bar",
                        title = "每日步数、活动面积与睡眠时长",
                        unit = "步",
                        rightUnit = "小时",
                        detail = "缺失记录以断点显示，不连接至零。",
                        referenceLines = listOf(
                            ExtensionChartReferenceLine(8000.0, "目标 8千", "positive", ExtensionChartAxis.Left),
                        ),
                        referenceBands = listOf(
                            ExtensionChartReferenceBand(7.0, 9.0, "理想睡眠区间", "positive", ExtensionChartAxis.Right),
                        ),
                        series = listOf(
                            ExtensionChartSeries(
                                name = "每日步数统计",
                                kind = ExtensionChartSeriesKind.Bar,
                                axis = ExtensionChartAxis.Left,
                                points = listOf(
                                    ExtensionChartPoint("周一", 9200.0),
                                    ExtensionChartPoint("周二", 0.0, missing = true),
                                    ExtensionChartPoint("周三", 7400.0),
                                    ExtensionChartPoint("周四", 10400.0),
                                    ExtensionChartPoint("周五", 6800.0),
                                    ExtensionChartPoint("周六", 11200.0),
                                    ExtensionChartPoint("周日", 8600.0),
                                ),
                            ),
                            ExtensionChartSeries(
                                name = "活动基线面积",
                                kind = ExtensionChartSeriesKind.Area,
                                axis = ExtensionChartAxis.Left,
                                tone = "positive",
                                points = listOf(
                                    ExtensionChartPoint("周一", 4800.0),
                                    ExtensionChartPoint("周二", 4200.0),
                                    ExtensionChartPoint("周三", 0.0, missing = true),
                                    ExtensionChartPoint("周四", 5600.0),
                                    ExtensionChartPoint("周五", 5100.0),
                                    ExtensionChartPoint("周六", 0.0, missing = true),
                                    ExtensionChartPoint("周日", 5400.0),
                                ),
                            ),
                            ExtensionChartSeries(
                                name = "夜间睡眠时长",
                                kind = ExtensionChartSeriesKind.Line,
                                axis = ExtensionChartAxis.Right,
                                tone = "caution",
                                points = listOf(
                                    ExtensionChartPoint("周一", 7.6),
                                    ExtensionChartPoint("周二", 6.2),
                                    ExtensionChartPoint("周三", 8.1),
                                    ExtensionChartPoint("周四", 0.0, missing = true),
                                    ExtensionChartPoint("周五", 7.4),
                                    ExtensionChartPoint("周六", 8.6),
                                    ExtensionChartPoint("周日", 7.9),
                                ),
                            ),
                        ),
                    ),
                ),
            ),
        ),
    )

    private fun maybeCapture(name: String) {
        val dir = (System.getProperty("persona.shots") ?: System.getenv("PERSONA_SHOTS"))?.takeIf { it.isNotBlank() } ?: return
        val folder = File(dir).also { it.mkdirs() }
        val bitmap = rule.onNodeWithTag("shot_root").captureToImage().asAndroidBitmap()
        File(folder, "$name.png").outputStream().use { assertTrue(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it)) }
    }

    @Test fun rendersMixedDualAxisChartAndInspectsReadingsAt360dp() {
        var dark by mutableStateOf(false)
        var currentView by mutableStateOf(englishMixedView())
        var renderKey by mutableStateOf(0)

        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.testTag("shot_root").width(360.dp).background(PersonaTheme.palette.background)) {
                    androidx.compose.runtime.key(renderKey) {
                        LazyColumn(Modifier.fillMaxWidth(), contentPadding = PaddingValues(Tokens.Space.l)) {
                            extensionViewItems("v17", ExtensionViewState(currentView), handle)
                        }
                    }
                }
            }
        }

        // Glass Light: dual axis unit labels, wrapping legend, accessibility summary
        rule.waitForIdle()
        rule.onNodeWithTag("extension_chart_v17").assertIsDisplayed()
        rule.onNodeWithTag("extension_chart_v17_left_unit").assertIsDisplayed()
        rule.onNodeWithTag("extension_chart_v17_right_unit").assertIsDisplayed()
        rule.onNodeWithText("Daily walking steps").assertIsDisplayed()
        rule.onNodeWithText("Active baseline area").assertIsDisplayed()
        rule.onNodeWithText("Overnight sleep duration").assertIsDisplayed()
        val description = rule.onNodeWithTag("extension_chart_v17_plot")
            .fetchSemanticsNode().config[SemanticsProperties.ContentDescription].joinToString()
        assertTrue(description, description.contains("Goal 8K"))
        assertTrue(description, description.contains("Normal sleep"))
        assertTrue(description, description.contains("Tue —"))
        maybeCapture("v17-chart-glass-light-360dp")

        // Tap near Tue (~25% across the plot) to inspect a day with a missing bar reading and valid sleep reading
        rule.onNodeWithTag("extension_chart_v17_plot").performTouchInput {
            click(Offset(width * 0.25f, height * 0.5f))
        }
        rule.waitForIdle()
        rule.onNodeWithTag("extension_chart_v17_readout").assertIsDisplayed()
        rule.onNodeWithText("Tue").assertIsDisplayed()
        rule.onNodeWithText("—").assertIsDisplayed()
        rule.onNodeWithText("6.2 h").assertIsDisplayed()
        maybeCapture("v17-chart-glass-light-inspect-360dp")

        // Tapping the same slot again dismisses inspection
        rule.onNodeWithTag("extension_chart_v17_plot").performTouchInput {
            click(Offset(width * 0.25f, height * 0.5f))
        }
        rule.waitForIdle()
        assertEquals(0, rule.onAllNodesWithTag("extension_chart_v17_readout").fetchSemanticsNodes().size)

        // Glass Dark at 360dp
        rule.runOnIdle { dark = true; renderKey++ }
        rule.waitForIdle()
        rule.onNodeWithTag("extension_chart_v17").assertIsDisplayed()
        maybeCapture("v17-chart-glass-dark-360dp")

        // Chinese locale at 360dp (Light + Inspecting)
        val previousLocale = Locale.getDefault()
        try {
            Locale.setDefault(Locale.SIMPLIFIED_CHINESE)
            rule.runOnIdle { dark = false; currentView = chineseMixedView(); renderKey++ }
            rule.waitForIdle()
            rule.onNodeWithTag("extension_chart_v17").assertIsDisplayed()
            rule.onNodeWithText("步").assertIsDisplayed()
            rule.onNodeWithText("小时").assertIsDisplayed()
            maybeCapture("v17-chart-glass-light-zh-360dp")

            rule.onNodeWithTag("extension_chart_v17_plot").performTouchInput {
                click(Offset(width * 0.25f, height * 0.5f))
            }
            rule.waitForIdle()
            rule.onNodeWithTag("extension_chart_v17_readout").assertIsDisplayed()
            rule.onNodeWithText("周二").assertIsDisplayed()
            maybeCapture("v17-chart-glass-light-zh-inspect-360dp")
        } finally {
            Locale.setDefault(previousLocale)
        }
    }

    @Test fun keepsLegacySingleAxisChartOnJChart() {
        val legacyView = ExtensionView(
            title = "Usage",
            sections = listOf(
                ExtensionViewSection(
                    items = listOf(
                        ExtensionViewItem(
                            type = "chart",
                            kind = "bar",
                            title = "Daily tokens",
                            unit = "tokens",
                            series = listOf(
                                ExtensionChartSeries(
                                    name = "Input",
                                    points = listOf(
                                        ExtensionChartPoint("Mon", 1200.0),
                                        ExtensionChartPoint("Tue", 1800.0),
                                    ),
                                ),
                            ),
                        ),
                    ),
                ),
            ),
        )
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.width(360.dp)) {
                    LazyColumn(Modifier.fillMaxWidth()) {
                        extensionViewItems("legacy", ExtensionViewState(legacyView), handle)
                    }
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("Daily tokens").assertIsDisplayed()
        assertEquals(0, rule.onAllNodesWithTag("extension_chart_v17").fetchSemanticsNodes().size)
    }
}
