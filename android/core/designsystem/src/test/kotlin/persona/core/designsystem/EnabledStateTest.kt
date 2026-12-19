package persona.core.designsystem

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import kotlin.math.abs

/**
 * Controls that turn enabled after being disabled keep what they draw behind their content. They used to lose it:
 * Modifier.alpha(1f) drops its layer, and with the layer gone from behind clip + background Compose stopped drawing
 * the fill (a JButton showed only its label). Disabled [JButton]s also dim their entire frame together with their
 * content so dark-mode primary pills do not stay solid white under faint text. Rendered with Robolectric's native
 * graphics, one density pixel per dp.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "zh-w400dp-h900dp-mdpi")
class EnabledStateTest {
    @get:Rule val rule = createComposeRule()

    @Test fun buttonKeepsItsFillWhenItTurnsEnabled() {
        var enabled by mutableStateOf(false)
        val fills = mutableMapOf<String, Color>()
        val dimmedFills = mutableMapOf<String, Color>()
        rule.setContent {
            Column {
                for (style in AppStyle.entries) for (dark in listOf(false, true)) PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                    val tag = "$style dark=$dark"
                    val fill = PersonaTheme.palette.action
                    val background = PersonaTheme.palette.background
                    fills[tag] = fill
                    dimmedFills[tag] = fill.copy(alpha = 0.4f).compositeOn(background)
                    Box(Modifier.background(background)) {
                        JButton("下一步", {}, Modifier.testTag(tag).width(160.dp), enabled = enabled)
                    }
                }
            }
        }
        rule.waitForIdle()
        dimmedFills.forEach { (tag, dimmed) ->
            val actual = pixel(tag, 10)
            assertNotEquals("disabled fill should be dimmed: $tag", hex(fills.getValue(tag)), hex(actual))
            assertCloseColor("disabled $tag", dimmed, actual)
        }
        enabled = true
        rule.waitForIdle()
        fills.forEach { (tag, fill) -> assertEquals("enabled again $tag", hex(fill), hex(pixel(tag, 10))) }
        enabled = false
        rule.waitForIdle()
        dimmedFills.forEach { (tag, dimmed) -> assertCloseColor("disabled again $tag", dimmed, pixel(tag, 10)) }
        enabled = true
        rule.waitForIdle()
        fills.forEach { (tag, fill) -> assertEquals("enabled a second time $tag", hex(fill), hex(pixel(tag, 10))) }
    }

    @Test fun disabledButtonDimsFrameAcrossKindsAndKeepsLoadingOpaque() {
        val cases = listOf(
            AppStyle.Glass to true,
            AppStyle.Glass to false,
            AppStyle.Brief to true,
            AppStyle.Board to true,
        )
        val expectedFills = mutableMapOf<String, Color>()
        val expectedDimmed = mutableMapOf<String, Color>()
        rule.setContent {
            Column {
                for ((style, dark) in cases) PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
                    val palette = PersonaTheme.palette
                    val bg = palette.background
                    val prefix = "$style dark=$dark"
                    val primaryTag = "$prefix primary"
                    val secondaryTag = "$prefix secondary"
                    val loadingTag = "$prefix loading"
                    val secondaryFill = (if (style == AppStyle.Board) palette.surface else palette.surfaceStrong).compositeOn(bg)
                    expectedFills[primaryTag] = palette.action
                    expectedDimmed[primaryTag] = palette.action.copy(alpha = 0.4f).compositeOn(bg)
                    expectedFills[secondaryTag] = secondaryFill
                    expectedDimmed[secondaryTag] = secondaryFill.copy(alpha = 0.4f).compositeOn(bg)
                    expectedFills[loadingTag] = palette.action
                    Box(Modifier.background(bg)) {
                        Column {
                            Row {
                                JButton("Apply", {}, Modifier.testTag("$primaryTag on").width(120.dp), kind = JButtonKind.Primary, enabled = true)
                                JButton("Apply", {}, Modifier.testTag("$primaryTag off").width(120.dp), kind = JButtonKind.Primary, enabled = false)
                                JButton("Apply", {}, Modifier.testTag(loadingTag).width(120.dp), kind = JButtonKind.Primary, enabled = false, loading = true)
                            }
                            Row {
                                JButton("Apply", {}, Modifier.testTag("$secondaryTag on").width(120.dp), kind = JButtonKind.Secondary, enabled = true)
                                JButton("Apply", {}, Modifier.testTag("$secondaryTag off").width(120.dp), kind = JButtonKind.Secondary, enabled = false)
                            }
                        }
                    }
                }
            }
        }
        rule.waitForIdle()
        for ((style, dark) in cases) {
            val prefix = "$style dark=$dark"
            for (kind in listOf("primary", "secondary")) {
                val key = "$prefix $kind"
                val enabledPx = pixel("$key on", 12)
                val disabledPx = pixel("$key off", 12)
                assertCloseColor("enabled $key", expectedFills.getValue(key), enabledPx)
                assertNotEquals("disabled frame must dim $key", hex(enabledPx), hex(disabledPx))
                assertCloseColor("disabled $key", expectedDimmed.getValue(key), disabledPx)
            }
            val loadingKey = "$prefix loading"
            assertEquals("loading keeps full opacity $loadingKey", hex(expectedFills.getValue(loadingKey)), hex(pixel(loadingKey, 12)))
        }
    }

    /** Fields, switches and decision options draw their frame behind the dimmed content in the same way. */
    @Test fun controlsKeepTheirFrameWhenTheyTurnEnabled() {
        var enabled by mutableStateOf(false)
        // Where each control's frame shows, clear of its content: x in dp from its left edge.
        val probes = mutableMapOf<String, Int>()
        rule.setContent {
            Column(Modifier.background(Backdrop)) {
                for (style in AppStyle.entries) PersonaTheme(darkTheme = false, reduceMotion = true, style = style) {
                    JTextField("hub", {}, Modifier.testTag("field $style").width(200.dp), enabled = enabled, singleLine = true)
                    probes["field $style"] = 8
                    JSwitch(false, {}, Modifier.testTag("switch $style"), enabled = enabled)
                    probes["switch $style"] = 40
                    DecisionOption("允许", {}, Modifier.testTag("option $style").width(200.dp), recommended = true, enabled = enabled)
                    probes["option $style"] = 8
                }
            }
        }
        rule.waitForIdle()
        val before = probes.mapValues { (tag, x) -> pixel(tag, x) }
        before.forEach { (tag, color) -> assertNotEquals("frame drawn while disabled: $tag", hex(Backdrop), hex(color)) }
        enabled = true
        rule.waitForIdle()
        probes.forEach { (tag, x) -> assertEquals("frame kept once enabled: $tag", hex(before.getValue(tag)), hex(pixel(tag, x))) }
    }

    private fun pixel(tag: String, x: Int): Color {
        val bitmap = rule.onNodeWithTag(tag).captureToImage().asAndroidBitmap()
        return Color(bitmap.getPixel(x, bitmap.height / 2))
    }

    private fun hex(color: Color) = String.format("#%08X", color.toArgb())

    private fun assertCloseColor(label: String, expected: Color, actual: Color, tolerance: Int = 2) {
        val e = expected.toArgb()
        val a = actual.toArgb()
        val dr = abs(((e shr 16) and 0xFF) - ((a shr 16) and 0xFF))
        val dg = abs(((e shr 8) and 0xFF) - ((a shr 8) and 0xFF))
        val db = abs((e and 0xFF) - (a and 0xFF))
        assertTrue("$label expected ${hex(expected)} got ${hex(actual)}", dr <= tolerance && dg <= tolerance && db <= tolerance)
    }

    private companion object {
        /** Not a colour of any style: a frame that is not drawn shows it. */
        val Backdrop = Color(0xFFFF00FF)
    }
}
