package persona.feature.settings

import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshots.Snapshot
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasTestTag
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.test.performTextInput
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import java.io.File
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.decodeFromJsonElement
import kotlinx.serialization.json.jsonObject
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.AssistantRepository
import persona.core.contracts.api.AssistantSnapshot
import persona.core.contracts.api.HubManager
import persona.core.contracts.api.ManagerRoster
import persona.core.contracts.api.ModelBinding
import persona.core.contracts.api.ModelCatalog
import persona.core.contracts.api.ModelConfiguration
import persona.core.contracts.api.ModelConfigurationDraft
import persona.core.contracts.api.ModelOverrideResetOutcome
import persona.core.contracts.api.ModelProfileTier
import persona.core.contracts.api.ModelPurpose
import persona.core.contracts.api.ModelPurposeDetail
import persona.core.contracts.api.ModelPurposeSave
import persona.core.contracts.api.ModelRestoreOutcome
import persona.core.contracts.api.ModelRole
import persona.core.contracts.api.ModelRolesView
import persona.core.contracts.api.ProviderModels
import persona.core.contracts.generated.ModelInheritanceCounts
import persona.core.contracts.generated.ModelInheritanceKind
import persona.core.contracts.generated.ModelInheritanceState
import persona.core.contracts.generated.ModelOverrideApplied
import persona.core.contracts.generated.ModelOverrideResetRequest
import persona.core.contracts.generated.ModelOverrideResetResult
import persona.core.contracts.generated.ModelOverrideScopeKind
import persona.core.contracts.generated.ModelOverrideSkipped
import persona.core.contracts.generated.ModelOverrideUndoReceipt
import persona.core.contracts.generated.ModelPurposeID
import persona.core.contracts.generated.ModelResetReason
import persona.core.designsystem.AppStyle
import persona.core.designsystem.LocalManagerRoster
import persona.core.designsystem.PersonaTheme

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h2400dp-xhdpi")
class ModelInheritanceScreenTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private val roster = ManagerRoster(
        listOf(HubManager("assistant", "Personal", online = true, isDefault = true)),
        "assistant",
    )

    private val catalogsFixture = Json.parseToJsonElement(
        File(System.getProperty("persona.repo.root"), "spec/fixtures/model-inheritance/catalogs.json").readText(),
    ).jsonObject

    private fun inheritanceCatalog(overrideWrites: Boolean = true): ModelCatalog =
        JsonCodec.decodeFromJsonElement<ModelCatalog>(catalogsFixture.getValue("inheritance"))
            .copy(overrideWrites = overrideWrites)

    @Before fun start() = AssistantManagerChoice.choose("example-hub", "assistant", "assistant")
    @After fun reset() = AssistantManagerChoice.reset()

    private fun shotDir(): File = File(
        System.getProperty("persona.inheritance.shots") ?: "/tmp/persona-android-model-inheritance-shots",
    ).also { it.mkdirs() }

    private fun saveShot(name: String, tag: String = "model-inheritance-shot") {
        val bitmap = rule.onNodeWithTag(tag).assertIsDisplayed().captureToImage().asAndroidBitmap()
        File(shotDir(), "$name.png").outputStream().use {
            assertTrue(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it))
        }
    }

    @Test fun unifiedThreeDefaultsMainChatShortcutGroupedOverridesAndReversibleReset() {
        var catalog = inheritanceCatalog(overrideWrites = true)
        val resetCalls = mutableListOf<ModelOverrideResetRequest>()
        val restoreCalls = mutableListOf<String>()
        var failNextWithConflict = false

        val api = object : ModelConfiguration {
            override suspend fun catalog() = catalog
            override suspend fun inheritanceCatalog() = catalog
            override suspend fun purpose(id: String) = ModelPurposeDetail(catalog.purposes.first { it.id == id }, catalog.providers)
            override suspend fun save(purpose: ModelPurpose, draft: ModelConfigurationDraft) = ModelPurposeSave.Conflict
            override suspend fun providerModels(provider: String, refresh: Boolean, machine: String?): ProviderModels? = null
            override suspend fun resetOverrides(request: ModelOverrideResetRequest): ModelOverrideResetOutcome {
                resetCalls += request
                if (failNextWithConflict) {
                    failNextWithConflict = false
                    catalog = catalog.copy(overridesRevision = "rev-fresh")
                    return ModelOverrideResetOutcome.Conflict
                }
                val afterCounts = ModelInheritanceCounts(
                    total = 6,
                    byRoot = mapOf("assistant" to 5, "agent.new" to 1, "kb" to 0),
                    plugins = 1,
                )
                catalog = catalog.copy(
                    overridesRevision = "rev-after-reset",
                    counts = afterCounts,
                    purposes = catalog.purposes.map { p ->
                        if (p.id in setOf("meeting.minutes", "inbox.triage", "agent.delegate", "translate", "owner_words.triage")) {
                            p.copy(
                                override = ModelBinding(),
                                inheritance = p.inheritance?.copy(
                                    modelState = ModelInheritanceState.Inherited,
                                    overriddenFields = emptyList(),
                                    reset = null,
                                ),
                            )
                        } else p
                    },
                )
                return ModelOverrideResetOutcome.Done(
                    ModelOverrideResetResult(
                        revision = "rev-after-reset",
                        planned = emptyList(),
                        applied = listOf(
                            ModelOverrideApplied(ModelPurposeID("meeting.minutes"), 4),
                            ModelOverrideApplied(ModelPurposeID("translate"), 4),
                        ),
                        skipped = listOf(
                            ModelOverrideSkipped(
                                id = ModelPurposeID("meeting.room"),
                                code = ModelResetReason.MeetingGuestIsolationRequired,
                                reason = "The default cannot keep meeting guests isolated.",
                            ),
                        ),
                        unchanged = emptyList(),
                        counts = afterCounts,
                        undoReceipt = ModelOverrideUndoReceipt("receipt-ui-1"),
                    ),
                )
            }
            override suspend fun restoreOverrides(receipt: ModelOverrideUndoReceipt): ModelRestoreOutcome {
                restoreCalls += receipt.raw
                catalog = inheritanceCatalog(overrideWrites = true).copy(overridesRevision = "rev-restored")
                return ModelRestoreOutcome.Restored
            }
        }

        val opened = mutableListOf<String>()
        val snapshot = MutableStateFlow(AssistantSnapshot(managerId = "assistant", collaborationRoles = true))
        val assistant = object : AssistantRepository {
            override val assistant = snapshot
            override suspend fun refresh() = Unit
        }
        val roles = RoleCatalogFixture(
            ModelRolesView(
                revision = 5,
                roles = mapOf("coder" to ModelRole(ModelProfileTier(launcher = "local", model = "sonnet"))),
                effectiveDefaultRole = "coder",
            ),
        )

        var dark by mutableStateOf(false)
        var shotHeight by mutableStateOf(1200.dp)
        rule.setContent {
            CompositionLocalProvider(LocalManagerRoster provides roster) {
                PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                    Box(
                        Modifier
                            .testTag("model-inheritance-shot")
                            .width(360.dp)
                            .height(shotHeight)
                            .background(PersonaTheme.palette.background),
                    ) {
                        ModelConfigurationPage(
                            models = api,
                            onBack = {},
                            onPurpose = { id, _ -> opened += id },
                            assistant = assistant,
                            assistantManagement = roles,
                        )
                    }
                }
            }
        }
        rule.waitForIdle()

        // 1. Everyday card shows all three unified defaults + Main chat shortcut + Collaboration roles chip.
        rule.onNodeWithTag("overview-slot-assistant").assertIsDisplayed()
        rule.onNodeWithTag("overview-slot-coding").assertIsDisplayed()
        rule.onNodeWithTag("overview-slot-background").assertIsDisplayed()
        rule.onNodeWithTag("overview-main-chat-shortcut").assertIsDisplayed()
        rule.onNodeWithTag("agent-dispatch-role-link").assertIsDisplayed()
        rule.onNodeWithText("Dispatch uses @coder").assertIsDisplayed()
        // Main chat in fixture has compatible = false -> inline reset button disabled & reason shown.
        rule.onNodeWithTag("main-chat-reset-reason", useUnmergedTree = true).assertIsDisplayed()
        rule.onNodeWithTag("reset-pinned-assistant.main").assertIsNotEnabled()

        // 2. Advanced overrides collapsed by default with server count "11 configured".
        rule.onNodeWithTag("model-config-advanced-overrides-header").assertIsDisplayed()
        rule.onNodeWithText("11 configured", useUnmergedTree = true).assertIsDisplayed()
        rule.onAllNodesWithText("Reset all to everyday defaults").fetchSemanticsNodes().let { assertTrue(it.isEmpty()) }

        // Capture 360dp collapsed Light & Dark screenshots.
        saveShot("model-inheritance-collapsed-360dp-light")
        dark = true
        Snapshot.sendApplyNotifications(); rule.waitForIdle()
        saveShot("model-inheritance-collapsed-360dp-dark")
        dark = false
        Snapshot.sendApplyNotifications(); rule.waitForIdle()

        // Tapping Main chat shortcut opens assistant.main.
        rule.onNodeWithTag("overview-main-chat-open").performClick()
        assertEquals(listOf("assistant.main"), opened)

        // 3. Expand Advanced overrides -> Reset all bar + 3 root groups + plugins visible.
        shotHeight = 2200.dp
        Snapshot.sendApplyNotifications(); rule.waitForIdle()
        rule.onNodeWithTag("model-config-advanced-overrides-header").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("reset-all-bar").assertIsDisplayed()
        rule.onNodeWithTag("reset-all-overrides").assertIsEnabled()
        rule.onNodeWithTag("root-header-assistant").assertIsDisplayed()
        rule.onNodeWithTag("purpose-row-meeting.room").assertIsDisplayed()
        rule.onNodeWithTag("purpose-reset-meeting.room").assertIsNotEnabled()
        rule.onNodeWithTag("purpose-reset-reason-meeting.room", useUnmergedTree = true).assertIsDisplayed()

        // 4. Perform Reset All -> shows partial skip reason + Undo button, updates counts to 6 configured.
        rule.onNodeWithTag("reset-all-overrides").performClick()
        rule.waitForIdle()
        assertEquals(ModelOverrideScopeKind.All, resetCalls.single().scope.kind)
        rule.onNodeWithTag("override-reset-feedback").assertIsDisplayed()
        rule.onNodeWithTag("override-reset-skipped-list").assertIsDisplayed()
        rule.onNodeWithText("In-meeting conversation · The default cannot keep meeting guests isolated.").assertIsDisplayed()
        rule.onNodeWithTag("override-reset-undo").assertIsDisplayed().assertIsEnabled()
        rule.onNodeWithText("6 configured", useUnmergedTree = true).assertIsDisplayed()

        // Capture 360dp expanded + post-reset partial-skip & Undo Light & Dark screenshots.
        saveShot("model-inheritance-expanded-reset-360dp-light")
        dark = true
        Snapshot.sendApplyNotifications(); rule.waitForIdle()
        saveShot("model-inheritance-expanded-reset-360dp-dark")
        dark = false
        Snapshot.sendApplyNotifications(); rule.waitForIdle()

        // 5. Tap Undo -> restores receipt and returns count to 11 configured.
        rule.onNodeWithTag("override-reset-undo").performClick()
        rule.waitForIdle()
        assertEquals(listOf("receipt-ui-1"), restoreCalls)
        rule.onNodeWithText("11 configured", useUnmergedTree = true).assertIsDisplayed()

        // 6. Trigger 409 Conflict -> auto-refreshes revision and surfaces conflict notice + Refresh button.
        failNextWithConflict = true
        rule.onNodeWithTag("reset-all-overrides").performClick()
        rule.waitForIdle()
        rule.onNodeWithTag("override-reset-error").assertIsDisplayed()
        assertEquals("rev-fresh", catalog.overridesRevision)

        // 7. Search filters without altering server count ("11 configured" stays stable) and opens review model in Advanced.
        rule.onNode(hasSetTextAction()).performTextInput("Code review")
        rule.waitForIdle()
        rule.onNodeWithText("11 configured", useUnmergedTree = true).assertIsDisplayed()
        rule.onNodeWithTag("independent-review-header").assertIsDisplayed()
        rule.onNodeWithTag("purpose-row-review.code").assertIsDisplayed()
    }

    @Test fun olderHubOmitsBatchResetAndKeepsLegacyLayout() {
        val legacy = JsonCodec.decodeFromJsonElement<ModelCatalog>(catalogsFixture.getValue("legacy"))
        val api = object : ModelConfiguration {
            override suspend fun catalog() = legacy
            override suspend fun inheritanceCatalog() = legacy
            override suspend fun purpose(id: String) = ModelPurposeDetail(legacy.purposes.first { it.id == id }, legacy.providers)
            override suspend fun save(purpose: ModelPurpose, draft: ModelConfigurationDraft) = ModelPurposeSave.Conflict
            override suspend fun providerModels(provider: String, refresh: Boolean, machine: String?): ProviderModels? = null
        }

        rule.setContent {
            CompositionLocalProvider(LocalManagerRoster provides roster) {
                PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                    ModelConfigurationPage(models = api, onBack = {}, onPurpose = { _, _ -> })
                }
            }
        }
        rule.waitForIdle()

        // Legacy layout renders "Running right now" and omits the inheritance-only Advanced overrides disclosure.
        rule.onNodeWithText("Running right now").assertIsDisplayed()
        assertTrue(rule.onAllNodesWithText("Reset all to everyday defaults").fetchSemanticsNodes().isEmpty())
    }
}
