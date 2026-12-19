package persona.core.designsystem

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.SemanticsNodeInteraction
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.getUnclippedBoundsInRoot
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.text.TextLayoutResult
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.designsystem.icons.PersonaIcons
import java.io.File

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h900dp-xhdpi")
class RowFrameWidthTest {
    @get:Rule val rule = createComposeRule()

    private fun textLayout(node: SemanticsNodeInteraction): TextLayoutResult {
        val layouts = mutableListOf<TextLayoutResult>()
        val action = node.fetchSemanticsNode().config[SemanticsActions.GetTextLayoutResult].action!!
        assertTrue(action(layouts))
        return layouts.single()
    }

    private fun assertNotTruncated(label: String, context: String): TextLayoutResult {
        val layout = textLayout(rule.onNodeWithText(label, useUnmergedTree = true))
        val lastLine = layout.lineCount - 1
        assertFalse("'$label' must not ellipsize ($context)", layout.isLineEllipsized(lastLine))
        assertFalse("'$label' must not overflow vertically ($context)", layout.didOverflowHeight)
        assertEquals("'$label' must show all characters ($context)", label.length, layout.getLineEnd(lastLine, visibleEnd = true))
        return layout
    }

    @Test fun narrowScreenPreservesHubVersionTitleAlongsideLongValue() {
        var dark by mutableStateOf(false)
        val longVersion = "1.42.0-dev-7c8a8dbb-20261213"
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                Column(
                    Modifier
                        .testTag("shot")
                        .width(360.dp)
                        .background(PersonaTheme.palette.background)
                        .padding(PaddingValues(Tokens.Space.l)),
                ) {
                    JSectionHeader("System")
                    JGroup(rows = listOf(
                        {
                            JRow(
                                title = "Hub version",
                                leadingIcon = PersonaIcons.retry,
                                subtitle = "Version, check for and install updates, automatic updates",
                                value = longVersion,
                                onClick = {},
                            )
                        },
                        {
                            JRow(
                                title = "Appearance",
                                leadingIcon = PersonaIcons.lightMode,
                                value = "Glass",
                                onClick = {},
                            )
                        },
                        {
                            JRow(
                                title = "Connection",
                                leadingIcon = PersonaIcons.link,
                                subtitle = "Server address and network status",
                                value = "Connected",
                                onClick = {},
                            )
                        },
                        {
                            JRow(
                                title = "Default digital assistant",
                                leadingIcon = PersonaIcons.ai,
                                subtitle = "Hold the power button to talk to Persona",
                                value = "Not set",
                                onClick = {},
                            )
                        },
                        {
                            JRow(
                                title = "Version",
                                value = longVersion,
                            )
                        },
                    ))
                }
            }
        }
        val out = File(System.getProperty("persona.shots") ?: "build/row-frame-shots").also { it.mkdirs() }
        for (d in listOf(false, true)) {
            rule.runOnIdle { dark = d }
            rule.waitForIdle()

            val hubTitle = assertNotTruncated("Hub version", "360dp dark=$d")
            assertEquals("Hub version title should fit on one line (dark=$d)", 1, hubTitle.lineCount)

            for (label in listOf("Appearance", "Glass", "Connection", "Connected", "Default digital assistant", "Not set", "Version")) {
                assertNotTruncated(label, "360dp dark=$d")
            }

            // Short title without subtitle ("Version") lets the long value use more horizontal space than a row with icon/subtitle/chevron.
            val versionValues = rule.onAllNodesWithText(longVersion, useUnmergedTree = true)
            val hubValueWidth = versionValues[0].getUnclippedBoundsInRoot().let { it.right - it.left }
            val plainVersionValueWidth = versionValues[1].getUnclippedBoundsInRoot().let { it.right - it.left }
            assertTrue(
                "Short-title row value ($plainVersionValueWidth) should be wider than icon+subtitle row value ($hubValueWidth)",
                plainVersionValueWidth > hubValueWidth,
            )

            val bmp = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
            File(out, "hub-version-after-${if (d) "dark" else "light"}.png").outputStream()
                .use { bmp.compress(Bitmap.CompressFormat.PNG, 100, it) }
        }
    }

    @Test fun switchRowWrapsLongTitleWhileSidebarHistoryRowStaysSingleLine() {
        val longSwitchTitle = "Close an Agent's terminal when it ends"
        val longSidebarTitle = "A very long sidebar conversation title that must stay on a single line in the drawer"
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                Column(Modifier.width(360.dp).padding(Tokens.Space.l)) {
                    JGroup(rows = listOf(
                        {
                            JSwitchRow(
                                title = longSwitchTitle,
                                checked = true,
                                onCheckedChange = {},
                                leadingIcon = PersonaIcons.terminal,
                            )
                        },
                        {
                            JSidebarHistoryRow(
                                title = longSidebarTitle,
                                status = Status.Idle,
                                selected = false,
                                onClick = {},
                                onMenu = {},
                                menuLabel = "More",
                            )
                        },
                    ))
                }
            }
        }
        rule.waitForIdle()

        val switchLayout = assertNotTruncated(longSwitchTitle, "JSwitchRow 360dp")
        assertEquals("Long JSwitchRow title should wrap onto two lines on 360dp", 2, switchLayout.lineCount)

        val sidebarLayout = textLayout(rule.onNodeWithText(longSidebarTitle, useUnmergedTree = true))
        assertEquals("JSidebarHistoryRow title must remain single-line", 1, sidebarLayout.lineCount)
        assertTrue("Long JSidebarHistoryRow title should ellipsize on one line", sidebarLayout.isLineEllipsized(0))
    }

    @Test fun rowWithValueSupportsIntrinsicMeasurements() {
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                JRow(
                    title = "Hub version",
                    value = "1.42.0-dev-7c8a8dbb-20261213",
                    modifier = Modifier.width(360.dp).height(IntrinsicSize.Min),
                )
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("Hub version").assertIsDisplayed()
    }
}
