package persona.core.designsystem

import android.content.Context
import android.content.res.Configuration
import android.graphics.Bitmap
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.getBoundsInRoot
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasContentDescription
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.unit.Density
import androidx.test.core.app.ApplicationProvider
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
import persona.core.domain.models.PanelConfig
import persona.core.domain.models.PanelModel
import persona.core.domain.models.PanelPrefs
import persona.core.domain.models.PanelProvider
import persona.core.domain.models.PanelReason
import persona.core.domain.models.PanelState

/**
 * Verifies direct API visual distinction in [JModelPanel] on a 360dp phone viewport in light and dark modes:
 * - Same-named `opencode` direct API beside the `OpenCode` runtime launcher renders the neutral globe icon,
 *   compact `API` badge, and localized `Direct API` summary (never the Claude Code mark or label).
 * - Available direct API providers and long provider names keep the `API` badge visible without clipping or overlap.
 * - Captures light and dark 360dp screenshots when `-Dpersona.shots=<dir>` is provided.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
class DirectApiModelPanelTest {
    @get:Rule val rule = createComposeRule()

    private val words = ModelPanelWords(
        reason = { reason ->
            when (reason) {
                is PanelReason.Hub -> reason.words
                else -> ""
            }
        },
        effort = { level ->
            when (level) {
                "low" -> "Low"
                "medium" -> "Medium"
                "high" -> "High"
                else -> level
            }
        },
        engine = { engine ->
            when (engine) {
                "claude" -> "Claude Code"
                "opencode" -> "OpenCode"
                "api" -> "Direct API"
                else -> engine
            }
        },
        note = { "" },
        mark = { engine ->
            when (engine) {
                "claude" -> AgentMarkSpec(AgentMarkKind.Claude, "Claude Code", null)
                "opencode" -> AgentMarkSpec(AgentMarkKind.OpenCode, "OpenCode", null)
                "api" -> AgentMarkSpec(null, "Direct API", null, directApi = true)
                else -> null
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
                    id = "opus",
                    name = "Opus 4.6",
                    efforts = listOf("low", "medium", "high"),
                    defaultEffort = "high",
                ),
            ),
        ),
        PanelProvider(
            id = "opencode-rt",
            name = "OpenCode",
            engine = "opencode",
            models = listOf(
                PanelModel(
                    id = "opencode/model-a",
                    name = "Model A",
                ),
            ),
        ),
        PanelProvider(
            id = "opencode",
            name = "opencode",
            engine = "api",
            direct = true,
            models = null,
            unavailable = PanelReason.Hub("Chat Completions cannot run main chat"),
        ),
        PanelProvider(
            id = "direct-messages",
            name = "Direct Gateway",
            engine = "api",
            direct = true,
            models = listOf(
                PanelModel(
                    id = "claude-sonnet-4-6",
                    name = "Sonnet 4.6",
                ),
            ),
        ),
        PanelProvider(
            id = "long-direct-api",
            name = "Enterprise Production Direct API Gateway East Region",
            engine = "api",
            direct = true,
            models = null,
            unavailable = PanelReason.Hub("Responses protocol cannot run main chat"),
        ),
    )

    private val state = PanelState(
        current = PanelConfig("claude", "opus", effort = "high"),
        recommended = listOf("claude"),
    )

    private fun renderPanel(dark: Boolean) {
        rule.setContent {
            val configuration = Configuration(LocalConfiguration.current).apply {
                uiMode = (uiMode and Configuration.UI_MODE_NIGHT_MASK.inv()) or
                    if (dark) Configuration.UI_MODE_NIGHT_YES else Configuration.UI_MODE_NIGHT_NO
            }
            val density = LocalDensity.current
            CompositionLocalProvider(
                LocalConfiguration provides configuration,
                LocalDensity provides Density(density.density, 1f),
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
                        onConfigure = {},
                    )
                }
            }
        }
        rule.waitForIdle()
    }

    private fun saveShot(name: String, bitmap: Bitmap) {
        val dir = System.getProperty("persona.shots")?.takeIf(String::isNotBlank)
            ?: System.getenv("PERSONA_SHOTS")?.takeIf(String::isNotBlank)
            ?: "build/direct-api-model-picker-shots"
        val out = File(dir).apply { mkdirs() }
        File(out, "$name.png").outputStream().use {
            assertTrue(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it))
        }
    }

    private fun assertDirectApiVisualContract(shotName: String) {
        // Scroll so OpenCode runtime, same-named opencode direct API, available direct API, and long-named direct API are in view.
        rule.onNodeWithTag("model-panel-list").performScrollToNode(hasTestTag("model-panel-group-long-direct-api"))
        rule.waitForIdle()

        val dialog = rule.onNode(isDialog())
        val dialogBounds = dialog.getBoundsInRoot()
        saveShot(shotName, dialog.captureToImage().asAndroidBitmap())

        // Rail separates OpenCode runtime from same-named opencode direct API via accessible label and neutral globe icon.
        rule.onNode(hasTestTag("model-panel-rail-opencode-rt") and hasContentDescription("OpenCode")).assertIsDisplayed()
        rule.onNode(hasTestTag("model-panel-rail-opencode") and hasContentDescription("opencode · Direct API")).assertIsDisplayed()

        // Same-named OpenCode runtime keeps its OpenCode brand mark and has no API badge.
        rule.onNodeWithTag("model-panel-provider-mark-opencode-rt", useUnmergedTree = true).assertIsDisplayed()
        rule.onNodeWithTag("model-panel-direct-api-badge-opencode-rt", useUnmergedTree = true).assertDoesNotExist()

        // Same-named opencode direct API renders neutral globe icon, compact API badge, and Direct API summary.
        rule.onNodeWithTag("model-panel-direct-api-icon-opencode", useUnmergedTree = true).assertIsDisplayed()
        val opencodeBadge = rule.onNodeWithTag("model-panel-direct-api-badge-opencode", useUnmergedTree = true)
        opencodeBadge.assertIsDisplayed()
        val opencodeBadgeBounds = opencodeBadge.getBoundsInRoot()
        assertTrue("opencode API badge must fit within dialog width", opencodeBadgeBounds.right <= dialogBounds.right)
        rule.onNode(hasText("Direct API · Chat Completions cannot run main chat") and hasAnyAncestor(isDialog()), useUnmergedTree = true)
            .assertIsDisplayed()

        // Available direct API renders neutral globe icon + API badge on its group header and API badge on its model row.
        rule.onNodeWithTag("model-panel-direct-api-icon-direct-messages", useUnmergedTree = true).assertIsDisplayed()
        rule.onNodeWithTag("model-panel-direct-api-badge-direct-messages", useUnmergedTree = true).assertIsDisplayed()

        // Long-named direct API truncates its title while keeping the API badge fully visible without clipping or overlap.
        rule.onNodeWithTag("model-panel-direct-api-icon-long-direct-api", useUnmergedTree = true).assertIsDisplayed()
        val longBadge = rule.onNodeWithTag("model-panel-direct-api-badge-long-direct-api", useUnmergedTree = true)
        longBadge.assertIsDisplayed()
        val longBadgeBounds = longBadge.getBoundsInRoot()
        assertTrue("Long-name API badge must stay inside dialog right edge", longBadgeBounds.right <= dialogBounds.right)
        assertTrue("Long-name API badge must stay inside dialog bottom edge", longBadgeBounds.bottom <= dialogBounds.bottom)
    }

    @Test fun directApiProvidersRenderDistinctlyOn360dpLight() {
        renderPanel(dark = false)
        assertDirectApiVisualContract("direct-api-model-picker-360dp-light")
    }

    @Test fun directApiProvidersRenderDistinctlyOn360dpDark() {
        renderPanel(dark = true)
        assertDirectApiVisualContract("direct-api-model-picker-360dp-dark")
    }

    @Test fun trilingualDirectApiStringsMatchWeb() {
        val context = ApplicationProvider.getApplicationContext<Context>()
        val cases = listOf(
            Locale.ENGLISH to ("Direct API" to "API"),
            Locale.SIMPLIFIED_CHINESE to ("直接 API" to "API"),
            Locale.JAPANESE to ("直接 API" to "API"),
        )
        for ((locale, expected) in cases) {
            val cfg = Configuration(context.resources.configuration).apply { setLocale(locale) }
            val res = context.createConfigurationContext(cfg).resources
            assertEquals(expected.first, res.getString(R.string.designsystem_modelpanel_direct_api))
            assertEquals(expected.second, res.getString(R.string.designsystem_modelpanel_direct_api_badge))
        }
    }
}
