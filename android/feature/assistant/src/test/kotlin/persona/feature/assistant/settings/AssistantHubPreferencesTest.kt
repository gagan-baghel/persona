package persona.feature.assistant.settings

import android.content.Context
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.semantics.Role
import androidx.test.core.app.ApplicationProvider
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.assertIsNotSelected
import androidx.compose.ui.test.assertIsOff
import androidx.compose.ui.test.assertIsOn
import androidx.compose.ui.test.assertIsSelected
import androidx.compose.ui.test.assertTextEquals
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasNoClickAction
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.isToggleable
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.performTextClearance
import androidx.compose.ui.test.performTextInput
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.api.AssistantConfig
import persona.core.contracts.api.AssistantConfigUpdate
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.AutoSupervisionMode
import persona.core.contracts.api.OrchestrationPolicy
import persona.core.contracts.api.HubManager
import persona.core.contracts.api.ManagerRoster
import persona.core.contracts.api.StandingMemoryBytes
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalManagerRoster
import persona.core.designsystem.PersonaTheme
import persona.feature.assistant.R

/**
 * Compose UI regression tests for automatic supervision mode (#16475) and standing memory budget (#17862)
 * in Settings › Assistant across modern hubs, legacy boolean-only hubs, older hubs, unknown values, and all three styles.
 */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h2600dp")
class AssistantHubPreferencesTest {
    private companion object {
        const val RUNTIME = "Shorter Assistant instructions"
        const val DEDUP = "Fewer repeated context"
        const val WORKER = "Shorter task worker instructions"
    }

    @get:Rule val rule = createComposeRule()
    @After fun reset() = AssistantManagerChoice.reset()

    private val roster = ManagerRoster(
        listOf(HubManager("assistant", "Personal", online = true, isDefault = true)),
        "assistant",
    )

    @Test fun modernHubShowsBothPickersAndSavesChoicesAcrossAllThreeStyles() {
        val values = mutableMapOf(
            "assistant" to AssistantConfig(
                manager = "assistant",
                machineId = "server",
                mainSupervisesOwnTasks = false,
                autoSupervisionMode = AutoSupervisionMode.All,
                autoSupervisionMessages = true,
                memoryExtensionStandingBytes = StandingMemoryBytes.Kb4,
                orchestrationPolicy = OrchestrationPolicy.Guided,
                interjectBackground = false,
            ),
        )
        var style by mutableStateOf(AppStyle.Glass)
        rule.setContent {
            CompositionLocalProvider(LocalManagerRoster provides roster) {
                PersonaTheme(style = style, reduceMotion = true) {
                    AssistantSettingsScreen(AssistantSettingsManagerTest.Hub(values), emptyList(), onBack = {})
                }
            }
        }
        AssistantManagerChoice.choose("hub", null, "assistant")
        rule.waitForIdle()

        // Verify both rows render cleanly across Glass, Brief, and Board.
        for (s in AppStyle.entries) {
            rule.runOnIdle { style = s }
            rule.waitForIdle()
            rule.onNodeWithTag("assistant-standing-memory").performScrollTo().assertIsDisplayed()
            rule.onNodeWithTag("assistant-supervision-mode").performScrollTo().assertIsDisplayed()
            rule.onNodeWithTag("assistant-orchestration-policy").performScrollTo().assertIsDisplayed()
            rule.onNodeWithTag("assistant-follow-up-behavior").performScrollTo().assertIsDisplayed()
        }

        // Standing memory: 4 KB (default) -> 16 KB
        rule.onNodeWithTag("assistant-standing-memory").performScrollTo()
        rule.onNodeWithText("4 KB (default)").assertExists()
        rule.onNodeWithTag("assistant-standing-memory").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("8 KB").assertExists()
        rule.onNodeWithText("16 KB").performClick()
        rule.waitForIdle()
        assertEquals(StandingMemoryBytes.Kb16, values.getValue("assistant").memoryExtensionStandingBytes)
        rule.onNodeWithText("16 KB").assertExists()

        // Supervision mode: All (default) -> Results and decisions only -> Off
        rule.onNodeWithTag("assistant-supervision-mode").performScrollTo()
        rule.onNodeWithText("All (default)").assertExists()
        rule.onNodeWithTag("assistant-supervision-mode").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Results and decisions only").performClick()
        rule.waitForIdle()
        assertEquals(AutoSupervisionMode.Outcomes, values.getValue("assistant").autoSupervisionMode)
        rule.onNodeWithText("Results and decisions only").assertExists()

        rule.onNodeWithTag("assistant-supervision-mode").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Off").performClick()
        rule.waitForIdle()
        assertEquals(AutoSupervisionMode.Off, values.getValue("assistant").autoSupervisionMode)
        assertEquals(false, values.getValue("assistant").autoSupervisionMessages)

        // Orchestration policy: two choices only (Conservative / Autonomous); Autonomous asks first, stepping down is one tap.
        rule.onNodeWithTag("assistant-orchestration-policy").performScrollTo()
        policySegment("Guided").assertIsSelected()
        policySegment("Full autonomy").assertIsNotSelected()
        rule.onAllNodes(hasRole(Role.Tab) and hasAnyAncestor(hasTestTag("assistant-orchestration-policy"))).assertCountEquals(2)
        rule.onAllNodesWithText("Fewer check-ins").assertCountEquals(0)

        // Escalating to Autonomous opens the dialog; cancelling leaves Guided unchanged.
        policySegment("Full autonomy").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Enable Full autonomy?").assertIsDisplayed()
        rule.onNodeWithText("Cancel").performClick()
        rule.waitForIdle()
        assertEquals(OrchestrationPolicy.Guided, values.getValue("assistant").orchestrationPolicy)

        // Confirming the dialog sends confirm_autonomous=true and updates the policy.
        policySegment("Full autonomy").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Enable Full autonomy").performClick()
        rule.waitForIdle()
        assertEquals(OrchestrationPolicy.Autonomous, values.getValue("assistant").orchestrationPolicy)
        policySegment("Full autonomy").assertIsSelected()

        // One-tap downgrade back to Guided requires no dialog.
        policySegment("Guided").performClick()
        rule.waitForIdle()
        rule.onAllNodesWithText("Enable Full autonomy?").assertCountEquals(0)
        assertEquals(OrchestrationPolicy.Guided, values.getValue("assistant").orchestrationPolicy)

        // Follow-up behavior: Queue (default) -> Steer
        val steerLabel = ApplicationProvider.getApplicationContext<Context>()
            .getString(R.string.assistant_settings_follow_up_behavior_immediate)
        rule.onNodeWithTag("assistant-follow-up-behavior").performScrollTo()
        rule.onNodeWithText("Queue (default)").assertExists()
        rule.onNodeWithTag("assistant-follow-up-behavior").performClick()
        rule.waitForIdle()
        rule.onNodeWithText(steerLabel).performClick()
        rule.waitForIdle()
        assertEquals(true, values.getValue("assistant").interjectBackground)
        rule.onNodeWithText(steerLabel).assertExists()
    }

    @Test fun legacyHubOffersTwoSupervisionChoicesAndHidesStandingMemory() {
        val values = mutableMapOf(
            "assistant" to AssistantConfig(
                manager = "assistant",
                machineId = "server",
                autoSupervisionMessages = true,
            ),
        )
        rule.setContent {
            CompositionLocalProvider(LocalManagerRoster provides roster) {
                PersonaTheme(reduceMotion = true) {
                    AssistantSettingsScreen(AssistantSettingsManagerTest.Hub(values), emptyList(), onBack = {})
                }
            }
        }
        AssistantManagerChoice.choose("hub", null, "assistant")
        rule.waitForIdle()

        rule.onNodeWithTag("assistant-standing-memory").assertDoesNotExist()
        rule.onNodeWithTag("assistant-supervision-mode").performScrollTo().performClick()
        rule.waitForIdle()
        assertEquals(0, rule.onAllNodesWithText("Results and decisions only").fetchSemanticsNodes().size)
        rule.onNodeWithText("Off").performClick()
        rule.waitForIdle()
        assertNull(values.getValue("assistant").autoSupervisionMode)
        assertEquals(false, values.getValue("assistant").autoSupervisionMessages)
    }

    @Test fun olderHubOmittingBothFieldsHidesBothControls() {
        val values = mutableMapOf(
            "assistant" to AssistantConfig(manager = "assistant", machineId = "server"),
        )
        rule.setContent {
            CompositionLocalProvider(LocalManagerRoster provides roster) {
                PersonaTheme(reduceMotion = true) {
                    AssistantSettingsScreen(AssistantSettingsManagerTest.Hub(values), emptyList(), onBack = {})
                }
            }
        }
        AssistantManagerChoice.choose("hub", null, "assistant")
        rule.waitForIdle()

        rule.onNodeWithTag("assistant-supervision-mode").assertDoesNotExist()
        rule.onNodeWithTag("assistant-standing-memory").assertDoesNotExist()
        rule.onNodeWithTag("assistant-orchestration-policy").assertDoesNotExist()
        rule.onNodeWithTag("assistant-follow-up-behavior").assertDoesNotExist()
    }

    @Test fun digestSwitchAndMinutesWriteThroughAndOlderHubHidesThem() {
        val values = mutableMapOf(
            "assistant" to AssistantConfig(
                manager = "assistant", machineId = "server", autoSupervisionMode = AutoSupervisionMode.All,
                supervisionDigestEnabled = false, supervisionBatchMinutes = 10,
                supervisionTodoIntervalMinutes = 10, supervisionDedupWindowMinutes = 30,
            ),
        )
        rule.setContent {
            CompositionLocalProvider(LocalManagerRoster provides roster) {
                PersonaTheme(reduceMotion = true) {
                    AssistantSettingsScreen(AssistantSettingsManagerTest.Hub(values), emptyList(), onBack = {})
                }
            }
        }
        AssistantManagerChoice.choose("hub", null, "assistant")
        rule.waitForIdle()
        rule.onNodeWithTag("assistant-supervision-digest").performScrollTo().assertIsDisplayed()
        rule.onNodeWithTag("assistant-digest-batch").assertDoesNotExist()
        rule.onNodeWithTag("assistant-supervision-digest").performClick()
        rule.waitForIdle()
        assertEquals(true, values.getValue("assistant").supervisionDigestEnabled)
        rule.onNodeWithTag("assistant-digest-batch").performScrollTo().performClick()
        rule.waitForIdle()
        val minutesInput = rule.onNode(hasSetTextAction() and hasAnyAncestor(hasTestTag("assistant-digest-minutes-input")))
        minutesInput.performTextClearance()
        minutesInput.performTextInput("15")
        rule.onNodeWithTag("assistant-digest-minutes-save").performClick()
        rule.waitForIdle()
        assertEquals(15, values.getValue("assistant").supervisionBatchMinutes)
    }

    @Test fun unknownFutureValuesStayVisibleWithoutCoercionAndAllowSwitchingToKnownOptions() {
        val values = mutableMapOf(
            "assistant" to AssistantConfig(
                manager = "assistant",
                machineId = "server",
                autoSupervisionMode = AutoSupervisionMode.Unknown("digest_only"),
                memoryExtensionStandingBytes = StandingMemoryBytes.Unknown(32768),
                orchestrationPolicy = OrchestrationPolicy.Unknown("custom_future"),
            ),
        )
        rule.setContent {
            CompositionLocalProvider(LocalManagerRoster provides roster) {
                PersonaTheme(reduceMotion = true) {
                    AssistantSettingsScreen(AssistantSettingsManagerTest.Hub(values), emptyList(), onBack = {})
                }
            }
        }
        AssistantManagerChoice.choose("hub", null, "assistant")
        rule.waitForIdle()

        rule.onNodeWithTag("assistant-standing-memory").performScrollTo()
        rule.onNodeWithText("32768").assertExists()
        rule.onNodeWithTag("assistant-standing-memory").performClick()
        rule.waitForIdle()
        rule.onNode(hasText("32768") and hasNoClickAction()).assertExists()
        rule.onNodeWithText("8 KB").assertIsEnabled().performClick()
        rule.waitForIdle()
        assertEquals(StandingMemoryBytes.Kb8, values.getValue("assistant").memoryExtensionStandingBytes)

        rule.onNodeWithTag("assistant-supervision-mode").performScrollTo()
        rule.onNodeWithText("digest_only").assertExists()
        rule.onNodeWithTag("assistant-supervision-mode").performClick()
        rule.waitForIdle()
        rule.onNode(hasText("digest_only") and hasNoClickAction()).assertExists()
        rule.onNodeWithText("All (default)").assertIsEnabled().performClick()
        rule.waitForIdle()
        assertEquals(AutoSupervisionMode.All, values.getValue("assistant").autoSupervisionMode)

        // An unknown policy stays visible without coercion: no segment is selected and Conservative switches to guided.
        rule.onNodeWithTag("assistant-orchestration-policy").performScrollTo()
        rule.onNodeWithText("custom_future").assertExists()
        policySegment("Guided").assertIsNotSelected()
        policySegment("Full autonomy").assertIsNotSelected()
        policySegment("Guided").assertIsEnabled().performClick()
        rule.waitForIdle()
        assertEquals(OrchestrationPolicy.Guided, values.getValue("assistant").orchestrationPolicy)
    }

    @Test fun retiredBalancedNoticeShowsOnceUntilGotIt() {
        val values = mutableMapOf(
            "assistant" to AssistantConfig(
                manager = "assistant",
                machineId = "server",
                mainSupervisesOwnTasks = false,
                orchestrationPolicy = OrchestrationPolicy.Guided,
                orchestrationPolicyNotice = ModelLedRetiredNotice,
                promptRuntimeSlim = false,
                promptContextDedup = true,
                promptWorkerSlim = false,
            ),
        )
        val hub = AssistantSettingsManagerTest.Hub(values)
        rule.setContent {
            CompositionLocalProvider(LocalManagerRoster provides roster) {
                PersonaTheme(reduceMotion = true) {
                    AssistantSettingsScreen(hub, emptyList(), onBack = {})
                }
            }
        }
        AssistantManagerChoice.choose("hub", null, "assistant")
        rule.waitForIdle()

        // The hub moved a stored model_led to guided: Conservative is selected, the notice says so, and nothing else is shown.
        rule.onNodeWithTag("assistant-orchestration-policy").performScrollTo()
        policySegment("Guided").assertIsSelected()
        rule.onAllNodesWithTag("assistant-orchestration-policy-current").assertCountEquals(0)
        rule.onNodeWithTag("assistant-orchestration-policy-notice").assertExists()
        rule.onNodeWithText("Fewer check-ins was retired", substring = true).assertExists()
        rule.onAllNodesWithText("Fewer check-ins").assertCountEquals(0)

        // Got it hides it, writes nothing to the hub, and is remembered on this device. (Opening the screen may save the
        // device's time zone; the notice never writes the tier.)
        val before = hub.updates.size
        rule.onNodeWithTag("assistant-orchestration-policy-notice-dismiss").performScrollTo().performClick()
        rule.waitForIdle()
        rule.onAllNodesWithTag("assistant-orchestration-policy-notice").assertCountEquals(0)
        assertEquals(before, hub.updates.size)
        assertTrue(hub.updates.none { it.orchestrationPolicy != null })
        val context = ApplicationProvider.getApplicationContext<Context>()
        assertTrue(OrchestrationNoticeSeen(context).seen(ModelLedRetiredNotice))
    }

    @Test fun olderHubStillOnModelLedShowsItsValueAndSwitchesInOneTap() {
        @Suppress("DEPRECATION")
        val legacy = OrchestrationPolicy.ModelLed
        val values = mutableMapOf(
            "assistant" to AssistantConfig(
                manager = "assistant",
                machineId = "server",
                mainSupervisesOwnTasks = false,
                orchestrationPolicy = legacy,
                promptRuntimeSlim = false,
                promptContextDedup = true,
                promptWorkerSlim = false,
            ),
        )
        rule.setContent {
            CompositionLocalProvider(LocalManagerRoster provides roster) {
                PersonaTheme(reduceMotion = true) {
                    AssistantSettingsScreen(AssistantSettingsManagerTest.Hub(values), emptyList(), onBack = {})
                }
            }
        }
        AssistantManagerChoice.choose("hub", null, "assistant")
        rule.waitForIdle()

        // Not passed off as Conservative: no segment is selected, it reads by its old name with a hint to pick a tier, and
        // there is no Balanced segment or bundle entry.
        rule.onNodeWithTag("assistant-orchestration-policy").performScrollTo()
        rule.onNodeWithTag("assistant-orchestration-policy-current").assertTextEquals("Fewer check-ins")
        rule.onNodeWithText("This hub still uses Fewer check-ins", substring = true).assertExists()
        policySegment("Guided").assertIsNotSelected()
        policySegment("Full autonomy").assertIsNotSelected()
        rule.onAllNodes(hasText("Fewer check-ins") and hasRole(Role.Tab)).assertCountEquals(0)
        rule.onAllNodesWithTag("assistant-model-led-bundle-entry").assertCountEquals(0)
        rule.onAllNodesWithTag("assistant-orchestration-policy-notice").assertCountEquals(0)

        // Autonomous still asks first; cancelling writes nothing.
        policySegment("Full autonomy").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Enable Full autonomy?").assertIsDisplayed()
        rule.onNodeWithText("Cancel").performClick()
        rule.waitForIdle()
        assertEquals(legacy, values.getValue("assistant").orchestrationPolicy)

        // Guided switches in one tap, and the prompt slimming values are left as stored.
        policySegment("Guided").performClick()
        rule.waitForIdle()
        assertEquals(OrchestrationPolicy.Guided, values.getValue("assistant").orchestrationPolicy)
        policySegment("Guided").assertIsSelected()
        rule.onAllNodesWithTag("assistant-orchestration-policy-current").assertCountEquals(0)
        assertEquals(false, values.getValue("assistant").promptRuntimeSlim)
        assertEquals(true, values.getValue("assistant").promptContextDedup)
        assertEquals(false, values.getValue("assistant").promptWorkerSlim)
    }

    @Test fun promptSlimSwitchesToggleUnderConservativeAndShowOnReadOnlyUnderAutonomous() {
        val values = mutableMapOf(
            "assistant" to AssistantConfig(
                manager = "assistant",
                machineId = "server",
                mainSupervisesOwnTasks = false,
                orchestrationPolicy = OrchestrationPolicy.Guided,
                promptRuntimeSlim = false,
                promptContextDedup = false,
                promptWorkerSlim = true,
            ),
        )
        val hub = AssistantSettingsManagerTest.Hub(values)
        rule.setContent {
            CompositionLocalProvider(LocalManagerRoster provides roster) {
                PersonaTheme(reduceMotion = true) {
                    AssistantSettingsScreen(hub, emptyList(), onBack = {})
                }
            }
        }
        AssistantManagerChoice.choose("hub", null, "assistant")
        rule.waitForIdle()

        // Conservative: each switch shows the stored value and writes only itself.
        slimSwitch(RUNTIME).performScrollTo().assertIsEnabled().assertIsOff()
        slimSwitch(DEDUP).assertIsEnabled().assertIsOff()
        slimSwitch(WORKER).assertIsEnabled().assertIsOn()
        rule.onNodeWithText("Shorter instructions tailored to the active runtime.").assertExists()
        rule.onAllNodesWithText("On with Full autonomy").assertCountEquals(0)
        slimSwitch(RUNTIME).performClick()
        rule.waitForIdle()
        assertEquals(AssistantConfigUpdate(promptRuntimeSlim = true), hub.updates.last())
        assertEquals(true, values.getValue("assistant").promptRuntimeSlim)
        slimSwitch(RUNTIME).assertIsOn()
        slimSwitch(WORKER).performClick()
        rule.waitForIdle()
        assertEquals(AssistantConfigUpdate(promptWorkerSlim = false), hub.updates.last())
        assertEquals(false, values.getValue("assistant").promptWorkerSlim)

        // Autonomous: the policy write carries only orchestration_policy + confirm_autonomous, and all three show on, read-only.
        policySegment("Full autonomy").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("Enable Full autonomy").performClick()
        rule.waitForIdle()
        assertEquals(
            AssistantConfigUpdate(orchestrationPolicy = OrchestrationPolicy.Autonomous, confirmAutonomous = true),
            hub.updates.last(),
        )
        val writes = hub.updates.size
        for (title in listOf(RUNTIME, DEDUP, WORKER)) {
            slimSwitch(title).performScrollTo().assertIsOn().assertIsNotEnabled()
            slimSwitch(title).performClick()
        }
        rule.waitForIdle()
        rule.onAllNodesWithText("On with Full autonomy").assertCountEquals(3)
        assertEquals(writes, hub.updates.size)

        // Back to Guided: the stored values come back unchanged and editable.
        policySegment("Guided").performClick()
        rule.waitForIdle()
        assertEquals(AssistantConfigUpdate(orchestrationPolicy = OrchestrationPolicy.Guided), hub.updates.last())
        slimSwitch(RUNTIME).performScrollTo().assertIsEnabled().assertIsOn()
        slimSwitch(DEDUP).assertIsEnabled().assertIsOff()
        slimSwitch(WORKER).assertIsEnabled().assertIsOff()
    }

    @Test fun olderHubWhereTheSavedSwitchWinsKeepsAnOffSwitchEditableUnderAutonomous() {
        val values = mutableMapOf(
            "assistant" to AssistantConfig(
                manager = "assistant",
                machineId = "server",
                mainSupervisesOwnTasks = false,
                orchestrationPolicy = OrchestrationPolicy.Autonomous,
                promptRuntimeSlim = false,
                promptContextDedup = true,
                promptWorkerSlim = false,
            ),
        )
        val hub = AssistantSettingsManagerTest.Hub(values, savedSlimWins = true)
        rule.setContent {
            CompositionLocalProvider(LocalManagerRoster provides roster) {
                PersonaTheme(reduceMotion = true) {
                    AssistantSettingsScreen(hub, emptyList(), onBack = {})
                }
            }
        }
        AssistantManagerChoice.choose("hub", null, "assistant")
        rule.waitForIdle()

        // That hub applies what is saved, so the page shows it: the switch it reports on is read-only, the others edit.
        slimSwitch(RUNTIME).performScrollTo().assertIsEnabled().assertIsOff()
        slimSwitch(DEDUP).assertIsNotEnabled().assertIsOn()
        slimSwitch(WORKER).assertIsEnabled().assertIsOff()
        rule.onAllNodesWithText("On with Full autonomy").assertCountEquals(1)
        slimSwitch(RUNTIME).performClick()
        rule.waitForIdle()
        assertEquals(AssistantConfigUpdate(promptRuntimeSlim = true), hub.updates.last())
        slimSwitch(RUNTIME).assertIsOn().assertIsNotEnabled()
    }

    @Test fun olderHubWithoutPromptSlimFieldsHidesTheSwitches() {
        val values = mutableMapOf(
            "assistant" to AssistantConfig(
                manager = "assistant",
                machineId = "server",
                orchestrationPolicy = OrchestrationPolicy.Autonomous,
            ),
        )
        rule.setContent {
            CompositionLocalProvider(LocalManagerRoster provides roster) {
                PersonaTheme(reduceMotion = true) {
                    AssistantSettingsScreen(AssistantSettingsManagerTest.Hub(values), emptyList(), onBack = {})
                }
            }
        }
        AssistantManagerChoice.choose("hub", null, "assistant")
        rule.waitForIdle()
        rule.onNodeWithTag("assistant-orchestration-policy").performScrollTo().assertIsDisplayed()
        rule.onAllNodesWithTag("assistant-prompt-runtime-slim").assertCountEquals(0)
        rule.onAllNodesWithTag("assistant-prompt-context-dedup").assertCountEquals(0)
        rule.onAllNodesWithTag("assistant-prompt-worker-slim").assertCountEquals(0)
    }

    private fun slimSwitch(title: String) = rule.onNode(hasText(title) and isToggleable())

    private fun hasRole(role: Role) = SemanticsMatcher.expectValue(SemanticsProperties.Role, role)

    private fun policySegment(label: String) =
        rule.onNode(hasText(label) and hasRole(Role.Tab) and hasAnyAncestor(hasTestTag("assistant-orchestration-policy")))
}
