package persona.feature.settings

import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.test.assert
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.assertTextEquals
import androidx.compose.ui.test.hasAnyDescendant
import androidx.compose.ui.test.hasScrollToKeyAction
import androidx.compose.ui.test.hasScrollToNodeAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToKey
import androidx.compose.ui.test.performScrollToNode
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.generated.ModelDirectionLead
import persona.core.contracts.generated.ModelSwitchProfileID
import persona.core.contracts.generated.ModelSwitchTargetID
import persona.core.contracts.generated.SessionID
import persona.core.designsystem.AppFeedback
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.PersonaTheme

/**
 * Saving a direction pin closes its editor. The save must outlive the editor item: it reloads the pins and says
 * "Pinned …" (found on a device, where the editor's own scope was cancelled before either happened).
 */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-xhdpi")
class ModelSwitchAllPinPageTest {
    @get:Rule val rule = createComposeRule()

    // Edit opens the editor with the pin's own effort, and saving sends it back (#30537 review).
    @Test fun editingAPinFromThePageKeepsItsEffort() {
        val hub = SwitchAllFakeHub().apply {
            pins = mutableListOf(persona.core.contracts.generated.ModelDirectionPin(SessionID("lead-1"), "launcher.claude", "claude-default", "high"))
            leads = listOf(ModelDirectionLead(SessionID("lead-1"), "Release lead", pinned = true))
            picks = emptyList()
        }
        var revision = hub.revision
        val model = ModelSwitchAllModel(hub, { revision }, { revision = hub.catalog().overridesRevision ?: revision })
        val notices = mutableListOf<String>()
        rule.setContent {
            CompositionLocalProvider(LocalAppFeedback provides object : AppFeedback {
                override fun failure(error: Throwable, operation: Boolean) = false
                override fun notice(message: String): Boolean { notices += message; return true }
            }) {
                PersonaTheme { ModelSwitchAllPage(model) {} }
            }
        }
        val list = rule.onNode(hasScrollToNodeAction())
        list.performScrollToNode(hasTestTag("direction-pin-lead-1"))
        rule.onNodeWithTag("direction-pin-lead-1").performClick()
        list.performScrollToNode(hasTestTag("direction-pin-save"))
        rule.onNodeWithTag("direction-pin-save").performClick()
        rule.waitUntil(5_000) { notices.isNotEmpty() }
        assertEquals(listOf(persona.core.contracts.generated.ModelDirectionPinRequest("launcher.claude", "claude-default", "high")), hub.pinRequests)
        assertEquals(listOf("Pinned “Release lead” to Claude Code · claude-default · high"), notices)
    }

    @Test fun savingAPinReloadsTheRowAndSaysSoAfterTheEditorCloses() {
        val hub = SwitchAllFakeHub().apply {
            pins = mutableListOf()
            leads = listOf(ModelDirectionLead(SessionID("lead-2"), "Docs lead"))
            picks = emptyList()
            framesOnPinRead = true
        }
        var revision = hub.revision
        val model = ModelSwitchAllModel(hub, { revision }, { revision = hub.catalog().overridesRevision ?: revision })
        val notices = mutableListOf<String>()
        rule.setContent {
            CompositionLocalProvider(LocalAppFeedback provides object : AppFeedback {
                override fun failure(error: Throwable, operation: Boolean) = false
                override fun notice(message: String): Boolean { notices += message; return true }
            }) {
                PersonaTheme { ModelSwitchAllPage(model) {} }
            }
        }
        val list = rule.onNode(hasScrollToNodeAction())
        list.performScrollToNode(hasTestTag("direction-pin-lead-2"))
        rule.onNodeWithTag("direction-pin-lead-2").performClick()
        list.performScrollToNode(hasTestTag("direction-pin-save"))
        rule.onNodeWithTag("direction-pin-save").performClick()
        rule.waitUntil(5_000) { notices.isNotEmpty() }
        assertEquals(listOf("PUT lead-2 launcher.claude "), hub.pinCalls.map { it.replace("null", "") })
        assertEquals(listOf("Pinned “Docs lead” to Claude Code"), notices)
        list.performScrollToNode(hasTestTag("direction-unpin-lead-2"))
        rule.onNodeWithTag("direction-unpin-lead-2").assertExists()
    }

    @Test fun directionLeadsShowTitlesAndFallBackToShortIdWhenBlank() {
        val namedId = "agy-11112222-3333-4444-5555-666677778888"
        val unnamedId = "agy-a1b2c3d4-0000-4000-8000-000000000001"
        val hub = SwitchAllFakeHub().apply {
            pins = mutableListOf(persona.core.contracts.generated.ModelDirectionPin(SessionID(unnamedId), "launcher.claude", "claude-default"))
            leads = listOf(
                ModelDirectionLead(SessionID(namedId), "Platform supervisor", pinned = false),
                ModelDirectionLead(SessionID(unnamedId), "   ", pinned = true),
            )
            picks = emptyList()
        }
        var revision = hub.revision
        val model = ModelSwitchAllModel(hub, { revision }, { revision = hub.catalog().overridesRevision ?: revision })
        val notices = mutableListOf<String>()
        rule.setContent {
            CompositionLocalProvider(LocalAppFeedback provides object : AppFeedback {
                override fun failure(error: Throwable, operation: Boolean) = false
                override fun notice(message: String): Boolean { notices += message; return true }
            }) {
                PersonaTheme { ModelSwitchAllPage(model) {} }
            }
        }
        val list = rule.onNode(hasScrollToNodeAction())
        list.performScrollToNode(hasTestTag("direction-pin-row-$namedId"))
        rule.onNodeWithText("Platform supervisor").assertIsDisplayed()
        list.performScrollToNode(hasTestTag("direction-pin-row-$unnamedId"))
        rule.onNodeWithText("agy-a1b2").assertIsDisplayed()
        rule.onNodeWithTag("direction-unpin-$unnamedId").performClick()
        rule.waitUntil(5_000) { notices.isNotEmpty() }
        assertEquals(listOf("“agy-a1b2” now follows the global defaults"), notices)
    }

    @Test fun applyButtonOmitsZeroCountBeforePreviewAndWhenChangesAreEmpty() {
        var mode = "with-changes"
        val hub = SwitchAllFakeHub().apply {
            switchAnswer = { req ->
                val base = switchResult(req.dryRun)
                val out = when (mode) {
                    "conversations-only" -> base.copy(changes = emptyList(), conversations = followingPicks.take(1), willCreateProfile = false)
                    "profile-only" -> base.copy(changes = emptyList(), conversations = emptyList(), willCreateProfile = true, activeProfileId = ModelSwitchProfileID("balanced"), activeProfileName = "Balanced")
                    "empty" -> base.copy(changes = emptyList(), conversations = emptyList(), willCreateProfile = false)
                    else -> base
                }
                persona.core.contracts.api.ModelSwitchAllOutcome.Done(out)
            }
        }
        var revision = hub.revision
        val model = ModelSwitchAllModel(hub, { revision }, { revision = hub.catalog().overridesRevision ?: revision })
        rule.setContent { PersonaTheme { ModelSwitchAllPage(model) {} } }
        fun scrollToKey(key: String) {
            rule.onNode(hasScrollToKeyAction()).performScrollToKey(key)
            rule.waitForIdle()
        }
        rule.waitForIdle()
        // Before preview: disabled, plain "Apply" without "(0)".
        scrollToKey("actions")
        rule.onNodeWithTag("switch-all-apply").assertIsNotEnabled()
        rule.onNodeWithTag("switch-all-apply").assertTextEquals("Apply")

        // Preview with 2 changes: enabled with count.
        scrollToKey("source-launcher.claude")
        rule.onNodeWithTag("switch-all-source-launcher.claude").performClick()
        scrollToKey("actions")
        rule.onNodeWithTag("switch-all-preview").performClick()
        rule.waitForIdle()
        scrollToKey("actions")
        rule.onNodeWithTag("switch-all-apply").assertIsEnabled()
        rule.onNodeWithTag("switch-all-apply").assertTextEquals("Apply (2)")

        // Changing an option clears preview and reverts to plain "Apply".
        scrollToKey("option-follow")
        rule.onNodeWithTag("switch-all-option-3").performClick()
        scrollToKey("actions")
        rule.onNodeWithTag("switch-all-apply").assertIsNotEnabled()
        rule.onNodeWithTag("switch-all-apply").assertTextEquals("Apply")

        // Preview with changes empty + conversations non-empty: enabled, no "(0)".
        mode = "conversations-only"
        rule.onNodeWithTag("switch-all-preview").performClick()
        rule.waitForIdle()
        scrollToKey("actions")
        rule.onNodeWithTag("switch-all-apply").assertIsEnabled()
        rule.onNodeWithTag("switch-all-apply").assertTextEquals("Apply")

        // Preview with changes empty + willCreateProfile: enabled, no "(0)".
        mode = "profile-only"
        rule.onNodeWithTag("switch-all-preview").performClick()
        rule.waitForIdle()
        scrollToKey("actions")
        rule.onNodeWithTag("switch-all-apply").assertIsEnabled()
        rule.onNodeWithTag("switch-all-apply").assertTextEquals("Apply")

        // Preview with nothing to apply: disabled, no "(0)".
        mode = "empty"
        rule.onNodeWithTag("switch-all-preview").performClick()
        rule.waitForIdle()
        scrollToKey("actions")
        rule.onNodeWithTag("switch-all-apply").assertIsNotEnabled()
        rule.onNodeWithTag("switch-all-apply").assertTextEquals("Apply")
    }

    @Test fun routineResetPreviewMarksAfterAsFollowingDefaults() {
        val hub = SwitchAllFakeHub().apply {
            switchAnswer = { req ->
                persona.core.contracts.api.ModelSwitchAllOutcome.Done(
                    switchResult(req.dryRun).copy(
                        changes = listOf(
                            persona.core.contracts.generated.ModelSwitchChange(
                                persona.core.contracts.generated.ModelSwitchTargetKind.Routine,
                                ModelSwitchTargetID("task.daily-digest"),
                                "Daily digest",
                                persona.core.contracts.generated.ModelSwitchBinding("launcher.claude", "Claude Code"),
                                persona.core.contracts.generated.ModelSwitchBinding("launcher.claude", "Claude Code"),
                            ),
                            persona.core.contracts.generated.ModelSwitchChange(
                                persona.core.contracts.generated.ModelSwitchTargetKind.Routine,
                                ModelSwitchTargetID("task.weekly-sync"),
                                "Weekly sync",
                                persona.core.contracts.generated.ModelSwitchBinding("launcher.claude", "Claude Code", "claude-old"),
                                persona.core.contracts.generated.ModelSwitchBinding("launcher.codex", "Codex"),
                            ),
                        ),
                    ),
                )
            }
        }
        var revision = hub.revision
        val model = ModelSwitchAllModel(hub, { revision }, { revision = hub.catalog().overridesRevision ?: revision })
        rule.setContent { PersonaTheme { ModelSwitchAllPage(model) {} } }
        fun scrollToKey(key: String) {
            rule.onNode(hasScrollToKeyAction()).performScrollToKey(key)
            rule.waitForIdle()
        }
        rule.waitForIdle()
        scrollToKey("source-launcher.claude")
        rule.onNodeWithTag("switch-all-source-launcher.claude").performClick()
        scrollToKey("actions")
        rule.onNodeWithTag("switch-all-preview").performClick()
        rule.waitForIdle()
        scrollToKey("change-routine-task.daily-digest")
        rule.onNodeWithTag("switch-all-change-task.daily-digest").assert(
            hasAnyDescendant(
                hasText(
                    "Claude Code · Source's default model → Follows defaults · Claude Code · Source's default model",
                    substring = true,
                ),
            ),
        )
        scrollToKey("change-routine-task.weekly-sync")
        rule.onNodeWithTag("switch-all-change-task.weekly-sync").assert(
            hasAnyDescendant(
                hasText(
                    "Claude Code · claude-old → Follows defaults · Codex · Source's default model",
                    substring = true,
                ),
            ),
        )
    }
}
