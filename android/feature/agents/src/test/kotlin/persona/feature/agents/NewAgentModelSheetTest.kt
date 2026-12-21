package persona.feature.agents

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsNotSelected
import androidx.compose.ui.test.assertIsSelected
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onFirst
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.test.performClick
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.AgentModel
import persona.core.contracts.api.LauncherModels
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import java.io.File

/** New Agent's All models list names the owning launcher on every row and distinguishes follow-default from pinning the current default. */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w400dp-h900dp-xhdpi")
class NewAgentModelSheetTest {
    @get:Rule val rule = createComposeRule()

    @Test fun everyModelRowNamesItsLauncherInLightAndDark() {
        val state = NewAgentState(
            machineId = "box",
            selection = AgentDefaults(launcher = "team-relay"),
            launchers = listOf(AgentLauncher("team-relay", displayName = "Team Relay")),
            models = NewAgentModels("box", "team-relay", LauncherModels("claude", listOf(AgentModel("claude-fable-5-2", "Fable")))),
        )
        var dark by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                NewAgentModelSheet(state, onPick = {}, onRefresh = {}, onDismiss = {})
            }
        }
        val out = File(System.getProperty("persona.shots") ?: "build/new-agent-launcher-shots").apply { mkdirs() }
        for (night in listOf(false, true)) {
            rule.runOnIdle { dark = night }
            rule.waitForIdle()
            val bitmap = rule.onNode(isDialog()).captureToImage().asAndroidBitmap()
            File(out, "models-${if (night) "dark" else "light"}.png").outputStream().use {
                bitmap.compress(Bitmap.CompressFormat.PNG, 100, it)
            }
        }
        rule.onAllNodesWithText("Team Relay", substring = true).onFirst().assertExists()
        rule.onNodeWithText("claude-fable-5-2").assertExists()
    }

    @Test fun followDefaultAndPinnedCurrentDefaultRowStatesAreDistinct() {
        val codexModels = LauncherModels(
            "codex",
            listOf(
                AgentModel("default", "Follow Default", isDefault = true),
                AgentModel("gpt-5.5", "GPT-5.5", isDefault = true, description = "Balanced default model"),
                AgentModel("gpt-5.5-mini", "GPT-5.5-Mini", description = "Fast everyday model"),
            ),
        )
        var selected by mutableStateOf("")
        val pickedEvents = mutableListOf<String>()
        rule.setContent {
            val state = NewAgentState(
                initialized = true,
                machineId = "box",
                selection = AgentDefaults(launcher = "codex"),
                launchers = listOf(AgentLauncher("codex", agentType = "codex", displayName = "Codex")),
                models = NewAgentModels("box", "codex", codexModels),
                model = selected,
            )
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                NewAgentModelSheet(
                    state = state,
                    onPick = { id ->
                        pickedEvents += id
                        selected = id
                    },
                    onRefresh = {},
                    onDismiss = {},
                )
            }
        }
        // Synthetic placeholder "default" is excluded from concrete rows, while concrete isDefault "gpt-5.5" is shown with badge.
        rule.onNodeWithTag("modelSheet.row.default").assertIsDisplayed().assertIsSelected()
        rule.onNodeWithText("Default model").assertIsDisplayed()
        rule.onNodeWithTag("modelSheet.row.gpt-5.5").assertIsDisplayed().assertIsNotSelected()
        rule.onNodeWithText("Current default").assertIsDisplayed()
        rule.onNodeWithTag("modelSheet.row.gpt-5.5-mini").assertIsDisplayed().assertIsNotSelected()

        // Tap concrete current-default model row -> emits concrete ID and moves selection highlight to it.
        rule.onNodeWithTag("modelSheet.row.gpt-5.5").performClick()
        rule.waitForIdle()
        assertEquals(listOf("gpt-5.5"), pickedEvents)
        rule.onNodeWithTag("modelSheet.row.gpt-5.5").assertIsSelected()
        rule.onNodeWithTag("modelSheet.row.default").assertIsNotSelected()

        // Tap follow-default row -> emits "" and moves selection back to follow-default.
        rule.onNodeWithTag("modelSheet.row.default").performClick()
        rule.waitForIdle()
        assertEquals(listOf("gpt-5.5", ""), pickedEvents)
        rule.onNodeWithTag("modelSheet.row.default").assertIsSelected()
        rule.onNodeWithTag("modelSheet.row.gpt-5.5").assertIsNotSelected()
    }

    @Test
    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    fun capturePinDefaultModel360En() = capturePinDefaultModelShots("en")

    @Test
    @Config(sdk = [35], qualifiers = "zh-rCN-w360dp-h780dp-xhdpi")
    fun capturePinDefaultModel360Zh() = capturePinDefaultModelShots("zh")

    private fun capturePinDefaultModelShots(locale: String) {
        val codexModels = LauncherModels(
            "codex",
            listOf(
                AgentModel("gpt-5.5", "GPT-5.5", isDefault = true, description = "Balanced default model"),
                AgentModel("gpt-5.5-mini", "GPT-5.5-Mini", description = "Fast everyday model"),
                AgentModel("gpt-5.5-pro", "GPT-5.5 Pro", description = "Deep reasoning"),
            ),
        )
        var dark by mutableStateOf(false)
        var sheetOpen by mutableStateOf(true)
        var pinnedModel by mutableStateOf("")
        val baseState = NewAgentState(
            initialized = true,
            machineId = "studio",
            selection = AgentDefaults(launcher = "codex"),
            launchers = listOf(AgentLauncher("codex", agentType = "codex", displayName = "Codex")),
            models = NewAgentModels("studio", "codex", codexModels),
        )
        rule.setContent {
            val state = baseState.copy(model = pinnedModel)
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                LazyColumn(
                    modifier = Modifier.fillMaxSize().background(PersonaTheme.palette.background),
                    contentPadding = PaddingValues(horizontal = Tokens.Space.l, vertical = Tokens.Space.m),
                ) {
                    newAgentModelItems(state, editable = true, onOpen = { sheetOpen = true }, onRetry = {})
                }
                if (sheetOpen) {
                    NewAgentModelSheet(
                        state = state,
                        onPick = { pinnedModel = it },
                        onRefresh = {},
                        onDismiss = {},
                    )
                }
            }
        }
        val out = File(System.getProperty("persona.shots") ?: "build/new-agent-pin-default-shots").apply { mkdirs() }
        for (night in listOf(false, true)) {
            val theme = if (night) "dark" else "light"
            // 1. Sheet with Follow launcher default selected (model == "")
            rule.runOnIdle {
                dark = night
                sheetOpen = true
                pinnedModel = ""
            }
            rule.waitForIdle()
            rule.onNodeWithTag("modelSheet.row.default").assertIsSelected()
            rule.onNodeWithTag("modelSheet.row.gpt-5.5").assertIsNotSelected()
            val followSheetBmp = rule.onNode(isDialog()).captureToImage().asAndroidBitmap()
            File(out, "sheet-follow-$locale-$theme.png").outputStream().use {
                followSheetBmp.compress(Bitmap.CompressFormat.PNG, 100, it)
            }

            // 2. Sheet with concrete Current default model explicitly pinned (model == "gpt-5.5")
            rule.runOnIdle { pinnedModel = "gpt-5.5" }
            rule.waitForIdle()
            rule.onNodeWithTag("modelSheet.row.gpt-5.5").assertIsSelected()
            rule.onNodeWithTag("modelSheet.row.default").assertIsNotSelected()
            val pinnedSheetBmp = rule.onNode(isDialog()).captureToImage().asAndroidBitmap()
            File(out, "sheet-pinned-$locale-$theme.png").outputStream().use {
                pinnedSheetBmp.compress(Bitmap.CompressFormat.PNG, 100, it)
            }

            // 3. Form Model row showing pinned concrete model vs follow-default
            rule.runOnIdle { sheetOpen = false }
            rule.waitForIdle()
            assertEquals("gpt-5.5", baseState.copy(model = pinnedModel).sentModel)
            rule.onNodeWithTag("newAgent.model.row").assertIsDisplayed()
            rule.onNodeWithText("GPT-5.5").assertIsDisplayed()
            val formPinnedBmp = rule.onRoot().captureToImage().asAndroidBitmap()
            File(out, "form-pinned-$locale-$theme.png").outputStream().use {
                formPinnedBmp.compress(Bitmap.CompressFormat.PNG, 100, it)
            }

            rule.runOnIdle { pinnedModel = "" }
            rule.waitForIdle()
            assertNull(baseState.copy(model = pinnedModel).sentModel)
            val formFollowBmp = rule.onRoot().captureToImage().asAndroidBitmap()
            File(out, "form-follow-$locale-$theme.png").outputStream().use {
                formFollowBmp.compress(Bitmap.CompressFormat.PNG, 100, it)
            }
        }
    }
}
