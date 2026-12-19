package persona.core.designsystem

import android.content.res.Configuration
import android.graphics.Bitmap
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.getBoundsInRoot
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasContentDescription
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.text.TextLayoutResult
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.domain.models.PanelConfig
import persona.core.domain.models.PanelModel
import persona.core.domain.models.PanelPrefs
import persona.core.domain.models.PanelProvider
import persona.core.domain.models.PanelState
import persona.core.domain.models.SessionSpeed
import persona.core.domain.models.SpeedOption
import java.io.File

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h640dp-xhdpi")
class ModelPanelNarrowLayoutTest {
    @get:Rule val rule = createComposeRule()

    private val words = ModelPanelWords(
        reason = { "" },
        effort = {
            when (it) {
                "low" -> "Low"
                "medium" -> "Medium"
                "high" -> "High"
                "xhigh" -> "Very high"
                else -> it
            }
        },
        engine = {
            when (it) {
                "claude" -> "Claude Code"
                "codex" -> "Codex"
                else -> it
            }
        },
        note = { "" },
        mark = { engine ->
            when (engine) {
                "claude" -> AgentMarkSpec(AgentMarkKind.Claude, "Claude Code", null)
                "codex" -> AgentMarkSpec(AgentMarkKind.Codex, "Codex", null)
                else -> null
            }
        },
        speed = {
            when (it.id) {
                SessionSpeed.FAST -> "Fast"
                else -> "Standard"
            }
        },
    )

    private val providers = listOf(
        PanelProvider(
            id = "claude",
            name = "Claude Code",
            engine = "claude",
            models = listOf(
                PanelModel(
                    id = "default",
                    name = "Default (recommended)",
                    resolved = "claude-opus-5-5",
                    efforts = listOf("low", "medium", "high", "xhigh"),
                    defaultEffort = "high",
                    speeds = listOf(SpeedOption(SessionSpeed.STANDARD), SpeedOption(SessionSpeed.FAST)),
                    providerDefault = true,
                ),
                PanelModel(
                    id = "opus",
                    name = "Opus 4.6",
                    efforts = listOf("low", "medium", "high", "xhigh"),
                    defaultEffort = "high",
                ),
                PanelModel(
                    id = "haiku",
                    name = "Haiku 4.5",
                ),
            ),
        ),
        PanelProvider(
            id = "codex",
            name = "Codex",
            engine = "codex",
            models = listOf(
                PanelModel(
                    id = "gpt-5.3-codex",
                    name = "GPT-5.3 Codex",
                    efforts = listOf("low", "medium", "high"),
                    defaultEffort = "medium",
                ),
                PanelModel(
                    id = "o4-mini",
                    name = "o4-mini",
                ),
            ),
        ),
        PanelProvider(
            id = "team",
            name = "Team API",
            engine = "claude",
            models = listOf(
                PanelModel(
                    id = "sonnet-4.5",
                    name = "Sonnet 4.5",
                    efforts = listOf("low", "medium", "high"),
                    defaultEffort = "medium",
                ),
                PanelModel(
                    id = "sonnet-5",
                    name = "Sonnet 5",
                    efforts = listOf("low", "medium", "high"),
                    defaultEffort = "medium",
                ),
            ),
        ),
    )

    private val state = PanelState(
        current = PanelConfig("claude", "default", effort = "high", speed = SessionSpeed.FAST),
        recommended = listOf("claude"),
    )

    @Composable
    private fun ChatLikeHeader() {
        val palette = PersonaTheme.palette
        Column(Modifier.fillMaxWidth()) {
            Row(
                Modifier.fillMaxWidth().padding(horizontal = pagePadding, vertical = Tokens.Space.xs),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                Text("Picked for this chat · Claude Code · Default", Modifier.weight(1f), style = PersonaTheme.type.micro, color = palette.ink2)
                JTextButton("Follow default", {})
            }
            JDivider()
            JSwitchRow(
                "Keep this model when switching all models",
                checked = true,
                onCheckedChange = {},
                subtitle = "Changing models for all chats leaves this conversation on its own pick.",
                titleLines = 2,
                subtitleLines = 3,
            )
            JDivider()
        }
    }

    private fun renderPanel(dark: Boolean, fontScale: Float = 1f) {
        rule.setContent {
            val configuration = Configuration(LocalConfiguration.current).apply {
                this.fontScale = fontScale
                uiMode = (uiMode and Configuration.UI_MODE_NIGHT_MASK.inv()) or
                    if (dark) Configuration.UI_MODE_NIGHT_YES else Configuration.UI_MODE_NIGHT_NO
            }
            val density = androidx.compose.ui.platform.LocalDensity.current
            CompositionLocalProvider(
                LocalConfiguration provides configuration,
                androidx.compose.ui.platform.LocalDensity provides androidx.compose.ui.unit.Density(density.density, fontScale),
            ) {
                PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                    JModelPanel(
                        providers = providers,
                        state = state,
                        prefs = PanelPrefs(),
                        onPrefs = {},
                        words = words,
                        onPick = {},
                        onDismiss = {},
                        header = { ChatLikeHeader() },
                        onApplyCurrent = {},
                        onApplySpeed = {},
                        onConfigure = {},
                    )
                }
            }
        }
        rule.waitForIdle()
    }

    private fun saveShot(name: String, bitmap: Bitmap) {
        val out = File(System.getProperty("persona.shots") ?: "build/model-panel-narrow-shots").apply { mkdirs() }
        File(out, "$name.png").outputStream().use {
            assertTrue(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it))
        }
    }

    @Test fun defaultRecommendedIsNotTruncatedOn360dpDark() {
        renderPanel(dark = true)
        saveShot("dark", rule.onNode(isDialog()).captureToImage().asAndroidBitmap())
        assertDefaultLabelNotTruncated()
        assertRowActionTouchTargets()
    }

    @Test fun defaultRecommendedIsNotTruncatedOn360dpLight() {
        renderPanel(dark = false)
        saveShot("light", rule.onNode(isDialog()).captureToImage().asAndroidBitmap())
        assertDefaultLabelNotTruncated()
        assertRowActionTouchTargets()
    }

    @Test fun defaultRecommendedWrapsWithoutEllipsisAtLargeFontScale() {
        renderPanel(dark = true, fontScale = 1.6f)
        saveShot("large-font-dark", rule.onNode(isDialog()).captureToImage().asAndroidBitmap())
        assertDefaultLabelNotTruncated()
        assertRowActionTouchTargets()
    }

    @Test
    @Config(sdk = [35], qualifiers = "en-w360dp-h560dp-xhdpi")
    fun compactViewportLastRowDoesNotOverlapConfigureModels() {
        renderPanel(dark = true)
        rule.onNodeWithTag("model-panel-list").performScrollToNode(hasText("Sonnet 5"))
        rule.waitForIdle()
        val dialog = rule.onNode(isDialog())
        saveShot("compact-viewport-dark", dialog.captureToImage().asAndroidBitmap())

        val lastRow = rule.onNode(hasText("Sonnet 5") and hasAnyAncestor(isDialog()), useUnmergedTree = true)
        val configure = rule.onNode(hasText("Configure models") and hasAnyAncestor(isDialog()), useUnmergedTree = true)
        val list = rule.onNodeWithTag("model-panel-list")

        lastRow.assertIsDisplayed()
        configure.assertIsDisplayed()

        val lastRowBounds = lastRow.getBoundsInRoot()
        val listBounds = list.getBoundsInRoot()
        val configureBounds = configure.getBoundsInRoot()
        val dialogBounds = dialog.getBoundsInRoot()

        assertTrue(
            "List bottom (${listBounds.bottom}) must not exceed Configure models top (${configureBounds.top})",
            listBounds.bottom <= configureBounds.top,
        )
        assertTrue(
            "Last row bottom (${lastRowBounds.bottom}) must sit cleanly above Configure models top (${configureBounds.top})",
            lastRowBounds.bottom <= configureBounds.top,
        )
        assertTrue(
            "Configure models bottom (${configureBounds.bottom}) must remain inside sheet (${dialogBounds.bottom})",
            configureBounds.bottom <= dialogBounds.bottom,
        )
    }

    private fun assertDefaultLabelNotTruncated() {
        val expected = "Default model"
        val node = rule.onNode(hasText(expected) and hasAnyAncestor(isDialog()), useUnmergedTree = true)
        node.assertIsDisplayed()
        val layouts = mutableListOf<TextLayoutResult>()
        assertTrue(
            "Expected GetTextLayoutResult action to succeed",
            node.fetchSemanticsNode().config[SemanticsActions.GetTextLayoutResult].action?.invoke(layouts) == true,
        )
        assertTrue("Expected a text layout result for $expected", layouts.isNotEmpty())
        val layout = layouts.first()
        val lastLine = layout.lineCount - 1
        val visibleEnd = layout.getLineEnd(lastLine, visibleEnd = true)
        assertFalse(
            "$expected was ellipsized on 360dp width (lines=${layout.lineCount}, width=${layout.size.width}, visibleEnd=$visibleEnd)",
            layout.isLineEllipsized(lastLine),
        )
        assertFalse(
            "$expected overflowed vertically on 360dp width (lines=${layout.lineCount}, height=${layout.size.height})",
            layout.didOverflowHeight,
        )
        assertTrue(
            "Expected full '$expected' (${expected.length} chars) to be visible, got $visibleEnd",
            visibleEnd >= expected.length,
        )
    }

    private fun assertRowActionTouchTargets() {
        val minTouchPx = with(rule.density) { Tokens.MinTouch.android.toPx() }
        val star = rule.onAllNodes(hasContentDescription("Save to favorites") and hasAnyAncestor(isDialog())).fetchSemanticsNodes().first()
        val customize = rule.onAllNodes(hasContentDescription("Customize") and hasAnyAncestor(isDialog())).fetchSemanticsNodes().first()
        assertTrue("Star touch width ${star.touchBoundsInRoot.width} < $minTouchPx", star.touchBoundsInRoot.width >= minTouchPx)
        assertTrue("Star touch height ${star.touchBoundsInRoot.height} < $minTouchPx", star.touchBoundsInRoot.height >= minTouchPx)
        assertTrue("Customize touch width ${customize.touchBoundsInRoot.width} < $minTouchPx", customize.touchBoundsInRoot.width >= minTouchPx)
        assertTrue("Customize touch height ${customize.touchBoundsInRoot.height} < $minTouchPx", customize.touchBoundsInRoot.height >= minTouchPx)
    }
}
