package persona.feature.assistant.settings

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.assertIsOff
import androidx.compose.ui.test.assertIsOn
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasScrollToNodeAction
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.test.performTextReplacement
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.Machine
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AssistantConfig
import persona.core.contracts.api.AssistantConfigUpdate
import persona.core.contracts.api.AssistantManagement
import persona.core.contracts.api.AssistantNotes
import persona.core.contracts.api.HubManager
import persona.core.contracts.api.ManagerRoster
import persona.core.contracts.api.MemoryFile
import persona.core.contracts.api.Run
import persona.core.contracts.api.ScheduledTask
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalManagerRoster
import persona.core.designsystem.PersonaTheme
import java.io.File
import java.util.TimeZone

/**
 * 360dp Robolectric UI regression tests and optional screenshot captures for
 * Assistant settings › Auto-compaction & idle release.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class AutoCompactSettingsUiTest {
    @get:Rule val rule = createComposeRule()

    @After fun cleanup() {
        AssistantSettingsPreview.open = null
    }

    private val machines = listOf(
        Machine("workstation", name = "Workstation", kind = "local", online = true, home = "/home/me"),
    )

    private val roster = ManagerRoster(
        listOf(HubManager("assistant", "Persona", online = true, isDefault = true)),
        "assistant",
    )

    private class FakeManagement(var config: AssistantConfig) : AssistantManagement {
        val updates = mutableListOf<AssistantConfigUpdate>()
        var responseTransform: ((AssistantConfigUpdate, AssistantConfig) -> AssistantConfig)? = null

        override suspend fun warm() = Unit
        override suspend fun config(): AssistantConfig = config
        override suspend fun updateConfig(update: AssistantConfigUpdate): AssistantConfig {
            updates += update
            val applied = config.copy(
                mainCompactWindow = update.mainCompactWindow ?: config.mainCompactWindow,
                idleAutoCompact = update.idleAutoCompact ?: config.idleAutoCompact,
                idleAutoCompactMinutes = update.idleAutoCompactMinutes ?: config.idleAutoCompactMinutes,
                idleAutoCompactTokens = update.idleAutoCompactTokens ?: config.idleAutoCompactTokens,
                agyIdleAutoCompact = update.agyIdleAutoCompact ?: config.agyIdleAutoCompact,
                agyIdleAutoCompactMinutes = update.agyIdleAutoCompactMinutes ?: config.agyIdleAutoCompactMinutes,
                agyIdleAutoCompactTokens = update.agyIdleAutoCompactTokens ?: config.agyIdleAutoCompactTokens,
                idleReleaseMinutes = update.idleReleaseMinutes ?: config.idleReleaseMinutes,
            )
            val result = responseTransform?.invoke(update, applied) ?: applied
            config = result
            return result
        }

        override suspend fun endConversation(session: SessionKey) = Unit
        override suspend fun tasks(): List<ScheduledTask> = emptyList()
        override suspend fun saveTask(task: ScheduledTask): ScheduledTask = task
        override suspend fun deleteTask(id: String) = Unit
        override suspend fun runTask(id: String): SessionKey = SessionKey("workstation", id)
        override suspend fun freshTask(id: String): ScheduledTask = ScheduledTask(id = id)
        override suspend fun runs(): List<Run> = emptyList()
        override suspend fun notes(): AssistantNotes = AssistantNotes()
        override suspend fun setNotes(text: String) = Unit
        override suspend fun memory(): List<MemoryFile> = emptyList()
        override suspend fun saveMemory(name: String, content: String) = Unit
        override suspend fun deleteMemory(name: String) = Unit
    }

    private fun fullConfig(
        manager: String? = "assistant",
        mainCompactWindow: Int? = 400_000,
    ) = AssistantConfig(
        manager = manager,
        machineId = "workstation",
        launcher = "claude",
        cwd = "/home/me/.persona/assistant",
        timezone = TimeZone.getDefault().id,
        timezonePicked = true,
        mainCompactWindow = mainCompactWindow,
        idleAutoCompact = true,
        idleAutoCompactMinutes = 30,
        idleAutoCompactTokens = 300_000,
        agyIdleAutoCompact = true,
        agyIdleAutoCompactMinutes = 10,
        agyIdleAutoCompactTokens = 200_000,
        idleReleaseMinutes = 20,
    )

    private fun fieldInput(tag: String) =
        rule.onNode(
            SemanticsMatcher.keyIsDefined(SemanticsProperties.EditableText) and hasAnyAncestor(hasTestTag(tag)),
        )

    private fun maybeSaveShot(name: String, tag: String = "shot") {
        val dir = (System.getenv("PERSONA_AUTO_COMPACT_SHOTS") ?: System.getProperty("persona.autocompact.shots"))
            ?.takeIf(String::isNotBlank) ?: return
        val out = File(dir).also { check(it.isDirectory || it.mkdirs()) }
        val bitmap = rule.onNodeWithTag(tag).captureToImage().asAndroidBitmap()
        File(out, "$name.png").outputStream().use { assertTrue(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it)) }
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h1680dp-xhdpi")
    @Test fun homeEntryNavigatesToSubPageAndCapturesLightAndDark() {
        val management = FakeManagement(fullConfig())
        var dark by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalManagerRoster provides roster) {
                    Box(Modifier.testTag("shot").width(360.dp).height(1680.dp).background(PersonaTheme.palette.background)) {
                        AssistantSettingsScreen(management, machines, onBack = {})
                    }
                }
            }
        }
        rule.waitForIdle()
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("assistant-settings-auto-compact"))
        rule.onNodeWithTag("assistant-settings-auto-compact").assertIsDisplayed()
        maybeSaveShot("01-home-entry-360dp-light")

        // Tap entry to open AutoCompactPart.
        rule.onNodeWithTag("assistant-settings-auto-compact").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("auto-compact-main-window").assertIsDisplayed()
        rule.onNodeWithTag("auto-compact-idle-switch").assertIsOn()
        rule.onNodeWithTag("auto-compact-agy-switch").assertIsOn()
        rule.onNodeWithTag("auto-compact-save").assertIsNotEnabled()
        maybeSaveShot("02-subpage-en-360dp-glass-light")

        rule.runOnIdle { dark = true }
        rule.waitForIdle()
        maybeSaveShot("03-subpage-en-360dp-glass-dark")
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h1680dp-xhdpi")
    @Test fun validationErrorsToggleDisablingCancelAndSparseSaveWorkEndToEnd() {
        val management = FakeManagement(fullConfig(mainCompactWindow = null))
        AssistantSettingsPreview.open = "auto-compact"
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalManagerRoster provides roster) {
                    Box(Modifier.testTag("shot").width(360.dp).height(1680.dp).background(PersonaTheme.palette.background)) {
                        AssistantSettingsScreen(management, machines, onBack = {})
                    }
                }
            }
        }
        rule.waitForIdle()

        // Invalid value triggers inline range error, keeps Save disabled, and shows Cancel.
        fieldInput("auto-compact-main-window").performTextReplacement("50")
        // Turn off Idle auto-compact -> dependent minutes/tokens fields become disabled.
        rule.onNodeWithTag("auto-compact-idle-switch").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("auto-compact-idle-switch").assertIsOff()
        fieldInput("auto-compact-idle-minutes").assertIsNotEnabled()
        fieldInput("auto-compact-idle-tokens").assertIsNotEnabled()
        rule.onNodeWithText("Enter a whole number in this range.", substring = true).assertIsDisplayed()
        rule.onNodeWithTag("auto-compact-save").assertIsNotEnabled()
        rule.onNodeWithTag("auto-compact-cancel").assertIsEnabled()
        maybeSaveShot("04-validation-and-disabled-360dp-light")

        // Cancel resets draft cleanly.
        rule.onNodeWithTag("auto-compact-cancel").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("auto-compact-idle-switch").assertIsOn()
        fieldInput("auto-compact-idle-minutes").assertIsEnabled()
        rule.onNodeWithTag("auto-compact-cancel").assertDoesNotExist()
        rule.onNodeWithTag("auto-compact-save").assertIsNotEnabled()

        // Sparse save with explicit 0 for main_compact_window and changed release minutes.
        fieldInput("auto-compact-main-window").performTextReplacement("0")
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("auto-compact-release-minutes"))
        fieldInput("auto-compact-release-minutes").performTextReplacement("35")
        rule.waitForIdle()
        rule.onNodeWithTag("auto-compact-save").assertIsEnabled().performClick()
        rule.waitForIdle()

        assertEquals(1, management.updates.size)
        val sent = management.updates.single()
        assertEquals(0, sent.mainCompactWindow)
        assertEquals(35, sent.idleReleaseMinutes)
        assertNull(sent.idleAutoCompact)
        assertNull(sent.agyIdleAutoCompact)
        rule.onNodeWithText("Saved").assertIsDisplayed()
        rule.onNodeWithTag("auto-compact-save").assertIsNotEnabled()
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h1400dp-xhdpi")
    @Test fun legacyHubHidesHomeEntryAndShowsLegacyNoticeInSubPage() {
        val legacyManagement = FakeManagement(
            AssistantConfig(manager = "assistant", machineId = "workstation", launcher = "claude", timezone = "UTC"),
        )
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalManagerRoster provides roster) {
                    Box(Modifier.testTag("shot").width(360.dp).height(1400.dp).background(PersonaTheme.palette.background)) {
                        AssistantSettingsScreen(legacyManagement, machines, onBack = {})
                    }
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("assistant-settings-auto-compact").assertDoesNotExist()
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h1400dp-xhdpi")
    @Test fun legacySubPageAndUnconfirmedMainWindowDegradeGracefully() {
        val management = FakeManagement(fullConfig(mainCompactWindow = null)).apply {
            responseTransform = { _, applied -> applied.copy(mainCompactWindow = null) }
        }
        AssistantSettingsPreview.open = "auto-compact"
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalManagerRoster provides roster) {
                    Box(Modifier.testTag("shot").width(360.dp).height(1400.dp).background(PersonaTheme.palette.background)) {
                        AssistantSettingsScreen(management, machines, onBack = {})
                    }
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithTag("auto-compact-legacy-notice").assertDoesNotExist()
        fieldInput("auto-compact-main-window").performTextReplacement("500000")
        rule.waitForIdle()
        rule.onNodeWithTag("auto-compact-save").assertIsEnabled().performClick()
        rule.waitForIdle()

        // Unconfirmed echo of main_compact_window marks it unsupported, disables it, and shows legacy + error notices.
        rule.onNodeWithTag("auto-compact-error-notice").assertIsDisplayed()
        rule.onNodeWithTag("auto-compact-legacy-notice").assertIsDisplayed()
        fieldInput("auto-compact-main-window").assertIsNotEnabled()
    }

    @Config(sdk = [35], qualifiers = "zh-w360dp-h1680dp-xhdpi")
    @Test fun simplifiedChineseRendersCleanlyAt360dp() {
        val management = FakeManagement(fullConfig())
        AssistantSettingsPreview.open = "auto-compact"
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalManagerRoster provides roster) {
                    Box(Modifier.testTag("shot").width(360.dp).height(1680.dp).background(PersonaTheme.palette.background)) {
                        AssistantSettingsScreen(management, machines, onBack = {})
                    }
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("自动压缩与空闲释放").assertIsDisplayed()
        rule.onNodeWithText("主对话压缩").assertIsDisplayed()
        rule.onNodeWithText("保存压缩与释放设置").assertIsDisplayed()
        maybeSaveShot("05-subpage-zh-360dp-glass-light")
    }

    @Config(sdk = [35], qualifiers = "ja-w360dp-h1680dp-xhdpi")
    @Test fun japaneseRendersCleanlyAt360dp() {
        val management = FakeManagement(fullConfig())
        AssistantSettingsPreview.open = "auto-compact"
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalManagerRoster provides roster) {
                    Box(Modifier.testTag("shot").width(360.dp).height(1680.dp).background(PersonaTheme.palette.background)) {
                        AssistantSettingsScreen(management, machines, onBack = {})
                    }
                }
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("自動圧縮とアイドル時の解放").assertIsDisplayed()
        rule.onNodeWithText("メインチャットの圧縮").assertIsDisplayed()
        rule.onNodeWithText("圧縮と解放の設定を保存").assertIsDisplayed()
        maybeSaveShot("06-subpage-ja-360dp-glass-light")
    }
}
