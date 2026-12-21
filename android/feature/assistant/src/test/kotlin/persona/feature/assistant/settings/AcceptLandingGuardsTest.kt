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
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.assertIsOff
import androidx.compose.ui.test.assertIsOn
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasScrollToNodeAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.text.TextLayoutResult
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.async
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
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
import persona.feature.assistant.R
import java.io.File

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@OptIn(ExperimentalCoroutinesApi::class)
class AcceptLandingGuardsTest {
    @get:Rule val rule = createComposeRule()

    private class FakeGuardManagement(initial: AssistantConfig = defaultGuardConfig()) : AssistantManagement {
        var config: AssistantConfig = initial
        val updates = mutableListOf<AssistantConfigUpdate>()
        var failWith: Throwable? = null
        var echoOverride: ((AssistantConfigUpdate, AssistantConfig) -> AssistantConfig)? = null
        var gate: CompletableDeferred<Unit>? = null

        override suspend fun warm() = Unit
        override suspend fun config(): AssistantConfig = config
        override suspend fun updateConfig(update: AssistantConfigUpdate): AssistantConfig {
            updates += update
            gate?.await()
            failWith?.let { throw it }
            val next = config.copy(
                acceptGoalLandingCheck = update.acceptGoalLandingCheck ?: config.acceptGoalLandingCheck,
                acceptUnlandedFollowupRequired = update.acceptUnlandedFollowupRequired ?: config.acceptUnlandedFollowupRequired,
                handoffRequiresStructure = update.handoffRequiresStructure ?: config.handoffRequiresStructure,
            )
            config = echoOverride?.invoke(update, next) ?: next
            return config
        }
        override suspend fun endConversation(session: SessionKey) = Unit
        override suspend fun tasks(): List<ScheduledTask> = emptyList()
        override suspend fun saveTask(task: ScheduledTask) = task
        override suspend fun deleteTask(id: String) = Unit
        override suspend fun runTask(id: String) = SessionKey("workstation", id)
        override suspend fun freshTask(id: String) = ScheduledTask(id = id)
        override suspend fun runs(): List<Run> = emptyList()
        override suspend fun notes() = AssistantNotes()
        override suspend fun setNotes(text: String) = Unit
        override suspend fun memory(): List<MemoryFile> = emptyList()
        override suspend fun saveMemory(name: String, content: String) = Unit
        override suspend fun deleteMemory(name: String) = Unit
    }

    private class FixedZone : TimezoneChoice {
        override val phoneZone = "Asia/Shanghai"
        override var followPhone = false
    }

    private val machines = listOf(
        Machine("workstation", name = "Workstation", kind = "local", online = true, home = "/home/me"),
    )

    private val roster = ManagerRoster(
        listOf(HubManager("assistant", "Persona", online = true, isDefault = true)),
        "assistant",
    )

    @Config(sdk = [35])
    @Test fun stateTogglesEachGuardSparselyTracksSavingAndRollsBackOnErrorOrUnconfirmedEcho() = runTest {
        val hub = FakeGuardManagement()
        val controller = AssistantSettingsState(hub.settingsApi(), FixedZone())
        controller.load()
        hub.updates.clear()

        // 1. Saving-in-progress state is exposed while request is in flight and blocks concurrent toggles.
        val hold = CompletableDeferred<Unit>()
        hub.gate = hold
        val savingJob = async { controller.setAcceptLandingGuard(AcceptLandingGuardSwitch.GoalLandingCheck, true, expectedOwner = "assistant") }
        runCurrent()
        assertTrue(controller.state.value.busy)
        assertEquals(AcceptLandingGuardSwitch.GoalLandingCheck, controller.state.value.savingAcceptLandingGuard)
        assertEquals(true, controller.state.value.config?.acceptGoalLandingCheck)
        assertFalse(controller.setAcceptLandingGuard(AcceptLandingGuardSwitch.HandoffRequiresStructure, true, expectedOwner = "assistant"))
        hold.complete(Unit)
        assertTrue(savingJob.await())
        hub.gate = null
        assertFalse(controller.state.value.busy)
        assertNull(controller.state.value.savingAcceptLandingGuard)
        assertEquals(1, hub.updates.size)
        assertEquals(AssistantConfigUpdate(acceptGoalLandingCheck = true), hub.updates.single())
        assertEquals("merged", controller.state.value.config?.deliveryGate)
        assertEquals(false, controller.state.value.config?.acceptUnlandedFollowupRequired)
        assertEquals(false, controller.state.value.config?.handoffRequiresStructure)

        // 2. Remaining two guards toggle independently and reversibly.
        assertTrue(controller.setAcceptLandingGuard(AcceptLandingGuardSwitch.UnlandedFollowupRequired, true, expectedOwner = "assistant"))
        assertEquals(AssistantConfigUpdate(acceptUnlandedFollowupRequired = true), hub.updates.last())
        assertTrue(controller.setAcceptLandingGuard(AcceptLandingGuardSwitch.HandoffRequiresStructure, true, expectedOwner = "assistant"))
        assertEquals(AssistantConfigUpdate(handoffRequiresStructure = true), hub.updates.last())
        assertTrue(controller.setAcceptLandingGuard(AcceptLandingGuardSwitch.GoalLandingCheck, false, expectedOwner = "assistant"))
        assertEquals(AssistantConfigUpdate(acceptGoalLandingCheck = false), hub.updates.last())
        assertEquals(false, controller.state.value.config?.acceptGoalLandingCheck)
        assertEquals(true, controller.state.value.config?.acceptUnlandedFollowupRequired)
        assertEquals(true, controller.state.value.config?.handoffRequiresStructure)

        // 3. Server error rolls back only the failed switch and reports the error notice.
        hub.failWith = IllegalStateException("Hub write refused")
        assertFalse(controller.setAcceptLandingGuard(AcceptLandingGuardSwitch.UnlandedFollowupRequired, false, expectedOwner = "assistant"))
        assertEquals(true, controller.state.value.config?.acceptUnlandedFollowupRequired)
        assertEquals(true, controller.state.value.config?.handoffRequiresStructure)
        assertEquals(SettingsNotice(SettingsText.plain("Hub write refused"), error = true), controller.state.value.notice)
        hub.failWith = null

        // 4. Unconfirmed echo rolls back and sets localized unconfirmed notice.
        hub.echoOverride = { _, cfg -> cfg.copy(handoffRequiresStructure = true) }
        assertFalse(controller.setAcceptLandingGuard(AcceptLandingGuardSwitch.HandoffRequiresStructure, false, expectedOwner = "assistant"))
        assertEquals(true, controller.state.value.config?.handoffRequiresStructure)
        assertEquals(
            SettingsNotice(SettingsText(R.string.assistant_governance_accept_landing_unconfirmed), error = true),
            controller.state.value.notice,
        )

        // 5. Mismatched manager echo also rolls back without accepting foreign state.
        hub.echoOverride = { _, cfg -> cfg.copy(manager = "other") }
        assertFalse(controller.setAcceptLandingGuard(AcceptLandingGuardSwitch.GoalLandingCheck, true, expectedOwner = "assistant"))
        assertEquals(false, controller.state.value.config?.acceptGoalLandingCheck)
        hub.echoOverride = null

        // 6. Wrong expectedOwner refuses write without calling hub.
        val countBefore = hub.updates.size
        assertFalse(controller.setAcceptLandingGuard(AcceptLandingGuardSwitch.GoalLandingCheck, true, expectedOwner = "other"))
        assertEquals(countBefore, hub.updates.size)

        // 7. Older hub omitting the three fields performs no writes.
        val legacyHub = FakeGuardManagement(
            AssistantConfig(
                machineId = "workstation",
                timezone = "Asia/Shanghai",
                manager = "assistant",
                deliveryGate = "merged",
            ),
        )
        val legacyController = AssistantSettingsState(legacyHub.settingsApi(), FixedZone())
        legacyController.load()
        legacyHub.updates.clear()
        for (guard in AcceptLandingGuardSwitch.entries) {
            assertFalse(legacyController.setAcceptLandingGuard(guard, true, expectedOwner = "assistant"))
        }
        assertTrue(legacyHub.updates.isEmpty())
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h800dp-xhdpi")
    @Test fun uiRendersThreeIndependentSwitchesShowsSavingStateAndRollsBackOnError() {
        val hub = FakeGuardManagement()
        var style by mutableStateOf(AppStyle.Glass)
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = style) {
                CompositionLocalProvider(LocalManagerRoster provides roster) {
                    AssistantSettingsScreen(management = hub, machines = machines, onBack = {})
                }
            }
        }
        rule.waitForIdle()

        // All three switches appear default-off across Glass, Brief, and Board styles.
        for (nextStyle in AppStyle.entries) {
            rule.runOnIdle { style = nextStyle }
            for (guard in AcceptLandingGuardSwitch.entries) {
                rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag(guard.tag))
                rule.onNodeWithTag(guard.tag).assertIsDisplayed().assertIsEnabled().assertIsOff()
            }
        }

        // Toggle goal landing check ON and verify sparse write + saving indicator during flight.
        val hold = CompletableDeferred<Unit>()
        hub.gate = hold
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag(AcceptLandingGuardSwitch.GoalLandingCheck.tag))
        rule.onNodeWithTag(AcceptLandingGuardSwitch.GoalLandingCheck.tag).performClick()
        rule.waitForIdle()
        rule.onNodeWithTag(AcceptLandingGuardSwitch.GoalLandingCheck.tag).assertIsOn().assertIsNotEnabled()
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("governance-accept-landing-saving"))
        rule.onNodeWithTag("governance-accept-landing-saving").assertIsDisplayed()

        hold.complete(Unit)
        rule.waitForIdle()
        hub.gate = null
        rule.onNodeWithTag("governance-accept-landing-saving").assertDoesNotExist()
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag(AcceptLandingGuardSwitch.GoalLandingCheck.tag))
        rule.onNodeWithTag(AcceptLandingGuardSwitch.GoalLandingCheck.tag).assertIsOn().assertIsEnabled()
        assertEquals(AssistantConfigUpdate(acceptGoalLandingCheck = true), hub.updates.last())

        // Toggle third switch with server error: rolls back to OFF and displays error notice.
        hub.failWith = IllegalStateException("Save rejected by hub")
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag(AcceptLandingGuardSwitch.HandoffRequiresStructure.tag))
        rule.onNodeWithTag(AcceptLandingGuardSwitch.HandoffRequiresStructure.tag).performClick()
        rule.waitForIdle()
        rule.onNodeWithTag(AcceptLandingGuardSwitch.HandoffRequiresStructure.tag).assertIsOff().assertIsEnabled()
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("governance-delivery-gate"))
        rule.waitForIdle()
        assertEquals(false, hub.config.handoffRequiresStructure)
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h800dp-xhdpi")
    @Test fun uiHidesGuardsGracefullyOnOlderHub() {
        val hub = FakeGuardManagement(
            AssistantConfig(
                machineId = "workstation",
                launcher = "claude",
                cwd = "/home/me/.persona/assistant",
                timezone = "Asia/Shanghai",
                manager = "assistant",
                deliveryGate = "merged",
            ),
        )
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalManagerRoster provides roster) {
                    AssistantSettingsScreen(management = hub, machines = machines, onBack = {})
                }
            }
        }
        rule.waitForIdle()
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("governance-delivery-gate"))
        rule.onNodeWithTag("governance-delivery-gate").assertIsDisplayed()
        for (guard in AcceptLandingGuardSwitch.entries) {
            rule.onNodeWithTag(guard.tag).assertDoesNotExist()
        }
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h1000dp-xhdpi")
    @Test fun narrow360dpEnglishScreenshotsAndNoTruncation() = capture360dpLocale(
        locale = "en",
        expectedTexts = listOf(
            "Check accepted work against its goal",
            "Require a follow-up for local-only deliveries",
            "Require structured handoffs between conversations",
        ),
    )

    @Config(sdk = [35], qualifiers = "zh-w360dp-h1000dp-xhdpi")
    @Test fun narrow360dpChineseScreenshotsAndNoTruncation() = capture360dpLocale(
        locale = "zh",
        expectedTexts = listOf(
            "验收对照目标是否落地",
            "本地交付必须带后续待办",
            "跨对话交接必须结构化",
        ),
    )

    @Config(sdk = [35], qualifiers = "ja-w360dp-h1000dp-xhdpi")
    @Test fun narrow360dpJapaneseNoTruncation() = capture360dpLocale(
        locale = "ja",
        expectedTexts = listOf(
            "受け入れ時にゴールの着地を確認",
            "ローカル限定の成果物にフォローアップを必須化",
            "会話間の引き継ぎを構造化",
        ),
        writeShots = false,
    )

    private fun capture360dpLocale(
        locale: String,
        expectedTexts: List<String>,
        writeShots: Boolean = true,
    ) {
        val hub = FakeGuardManagement(defaultGuardConfig())
        var dark by mutableStateOf(false)
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                CompositionLocalProvider(LocalManagerRoster provides roster) {
                    Box(Modifier.testTag("accept-landing-shot").width(360.dp).height(1000.dp).background(PersonaTheme.palette.background)) {
                        AssistantSettingsScreen(management = hub, machines = machines, onBack = {})
                    }
                }
            }
        }
        rule.waitForIdle()

        // Scroll past the section and then anchor on the completion gate so header + gate + all three guards sit cleanly below the top bar.
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag(AcceptLandingGuardSwitch.HandoffRequiresStructure.tag))
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("governance-delivery-gate"))
        rule.waitForIdle()

        // Assert zero ellipsis / truncation for every title on 360dp (scrolling each into view for tall locales like JA).
        for ((guard, label) in AcceptLandingGuardSwitch.entries.zip(expectedTexts)) {
            rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag(guard.tag))
            rule.waitForIdle()
            assertTextNotTruncated(label)
            rule.onNodeWithTag(guard.tag).assertIsDisplayed().assertIsOff()
        }

        // Re-anchor on completion gate for clean framing of header + gate + all three guards in EN/ZH shots.
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("governance-delivery-gate"))
        rule.waitForIdle()
        val outDir = File(System.getProperty("persona.shots") ?: "build/accept-landing-shots").also { it.mkdirs() }
        if (writeShots) {
            saveShot(outDir, "accept-landing-360dp-$locale-light-off.png")
        }

        // Toggle all three switches ON and capture dark mode to verify checked contrast and layout.
        for (guard in AcceptLandingGuardSwitch.entries) {
            rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag(guard.tag))
            rule.onNodeWithTag(guard.tag).performClick()
            rule.waitForIdle()
            rule.onNodeWithTag(guard.tag).assertIsOn()
        }
        rule.onNode(hasScrollToNodeAction()).performScrollToNode(hasTestTag("governance-delivery-gate"))
        rule.runOnIdle { dark = true }
        rule.waitForIdle()
        if (writeShots) {
            saveShot(outDir, "accept-landing-360dp-$locale-dark-on.png")
        }
        assertNotNull(hub.updates.lastOrNull())
    }

    private fun assertTextNotTruncated(text: String) {
        val layouts = mutableListOf<TextLayoutResult>()
        val node = rule.onNodeWithText(text, useUnmergedTree = true).fetchSemanticsNode()
        val action = node.config[SemanticsActions.GetTextLayoutResult].action!!
        assertTrue("Expected text layout for '$text'", action(layouts))
        val layout = layouts.single()
        val lastLine = layout.lineCount - 1
        assertFalse("Text '$text' must not ellipsize on 360dp", layout.isLineEllipsized(lastLine))
        assertFalse("Text '$text' must not overflow vertically on 360dp", layout.didOverflowHeight)
        assertEquals("Text '$text' must render every character on 360dp", text.length, layout.getLineEnd(lastLine, visibleEnd = true))
    }

    private fun saveShot(dir: File, filename: String) {
        val bitmap = rule.onNodeWithTag("accept-landing-shot").captureToImage().asAndroidBitmap()
        File(dir, filename).outputStream().use { assertTrue(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it)) }
    }

    private companion object {
        fun defaultGuardConfig() = AssistantConfig(
            machineId = "workstation",
            launcher = "claude",
            cwd = "/home/me/.persona/assistant",
            timezone = "Asia/Shanghai",
            manager = "assistant",
            deliveryGate = "merged",
            acceptGoalLandingCheck = false,
            acceptUnlandedFollowupRequired = false,
            handoffRequiresStructure = false,
        )
    }
}
