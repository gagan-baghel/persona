package persona.feature.settings

import androidx.activity.ComponentActivity
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.api.AgentModel
import persona.core.contracts.api.ModelBinding
import persona.core.contracts.api.ModelCatalog
import persona.core.contracts.api.ModelConfiguration
import persona.core.contracts.api.ModelConfigurationDraft
import persona.core.contracts.api.ModelProvider
import persona.core.contracts.api.ModelPurpose
import persona.core.contracts.api.ModelPurposeDetail
import persona.core.contracts.api.ProviderModels
import persona.core.contracts.generated.ModelSwitchModelID
import persona.core.contracts.generated.ModelSwitchSource
import persona.core.contracts.generated.ModelSwitchSourceGroup
import persona.core.contracts.generated.ModelSwitchSourceHealth
import persona.core.contracts.generated.ModelSwitchSourceModel
import persona.core.contracts.generated.ModelSwitchSources
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.domain.models.ModelVariantGroups

/** Compose UI regressions for folded effort variants across Switch-all-models and Settings model fields. */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w400dp-h1400dp-xhdpi")
class ModelVariantFoldingSettingsUiTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private val neonEfforts = listOf("low", "medium", "high", "xhigh")
    private val agyAgentModels = listOf(
        AgentModel("gemini-4-neon-low", "Gemini 4 Neon (Low)", efforts = neonEfforts, defaultEffort = "low"),
        AgentModel("gemini-4-neon-medium", "Gemini 4 Neon (Medium)", efforts = neonEfforts, defaultEffort = "medium"),
        AgentModel("gemini-4-neon-high", "Gemini 4 Neon (High)", efforts = neonEfforts, defaultEffort = "high"),
        AgentModel("gemini-4-neon-xhigh", "Gemini 4 Neon (XHigh)", efforts = neonEfforts, defaultEffort = "xhigh"),
    )

    @Test fun switchAllPageOmitsBlankEffortRowForFoldedModelAndKeepsXHighOnReclick() {
        val agySource = ModelSwitchSource(
            provider = "launcher.agy",
            name = "Antigravity CLI",
            group = ModelSwitchSourceGroup.Launcher,
            agent = "agy",
            health = ModelSwitchSourceHealth.Ok,
            models = listOf(
                ModelSwitchSourceModel(ModelSwitchModelID("gemini-4-neon-low"), "Gemini 4 Neon (Low)", neonEfforts, "low"),
                ModelSwitchSourceModel(ModelSwitchModelID("gemini-4-neon-medium"), "Gemini 4 Neon (Medium)", neonEfforts, "medium"),
                ModelSwitchSourceModel(ModelSwitchModelID("gemini-4-neon-high"), "Gemini 4 Neon (High)", neonEfforts, "high"),
                ModelSwitchSourceModel(ModelSwitchModelID("gemini-4-neon-xhigh"), "Gemini 4 Neon (XHigh)", neonEfforts, "xhigh"),
            ),
        )
        val hub = object : ModelConfiguration by SwitchAllFakeHub() {
            override suspend fun switchSources() = ModelSwitchSources(sources = listOf(agySource))
        }
        val vm = ModelSwitchAllModel(hub, revision = { "rev-1" }, reload = {})
        runBlocking { vm.loadSources() }
        vm.pickSource("launcher.agy")
        vm.pickModel("gemini-4-neon")
        vm.pickEffort("xhigh")

        val keepEffortLabel = rule.activity.getString(R.string.settings_switch_all_keep_effort)
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                ModelSwitchAllPage(model = vm, onBack = {})
            }
        }
        rule.waitForIdle()

        // Folded model must not render an unselectable blank "keep effort" row.
        rule.onAllNodesWithText(keepEffortLabel).assertCountEquals(0)
        rule.onNodeWithText("xhigh").assertExists()

        // Re-clicking the already selected folded model row must NOT reset xhigh back to medium.
        rule.onNodeWithText("Gemini 4 Neon").performClick()
        rule.waitForIdle()
        assertEquals("gemini-4-neon-xhigh", vm.state.value.choice.model)
        assertEquals("xhigh", vm.state.value.selectedEffort)
    }

    @Test fun purposeScreenAndProfileModelFieldShowCanonicalVariantIdForLegacyMisalignedDraft() {
        val provider = ModelProvider(id = "launcher.agy", name = "Antigravity CLI", kind = "launcher", agent = "agy")
        val purpose = ModelPurpose(
            id = "assistant",
            name = "Assistant",
            group = "Assistant",
            kind = "launcher",
            fields = listOf("provider", "model", "effort"),
            effective = ModelBinding(provider = "launcher.agy", model = "gemini-4-pro-high"),
            override = ModelBinding(provider = "launcher.agy", model = "gemini-4-neon-medium", effort = "xhigh"),
        )
        val detail = ModelPurposeDetail(purpose = purpose, providers = listOf(provider))
        val providerModels = ProviderModels(agent = "agy", models = agyAgentModels)
        val hub = object : ModelConfiguration by SwitchAllFakeHub() {
            override suspend fun catalog() = ModelCatalog(purposes = listOf(purpose), providers = listOf(provider))
            override suspend fun purpose(id: String) = detail
            override suspend fun providerModels(provider: String, refresh: Boolean, machine: String?) = providerModels
        }
        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                ModelPurposePage(models = hub, purposeId = "assistant", onBack = {})
            }
        }
        rule.waitUntil(5_000) {
            rule.onAllNodesWithText("Gemini 4 Neon").fetchSemanticsNodes().isNotEmpty()
        }
        // Legacy misaligned draft (gemini-4-neon-medium + xhigh) must show canonical variant ID subtitle gemini-4-neon-xhigh.
        rule.onNodeWithText("Gemini 4 Neon").assertExists()
        rule.onNodeWithText("gemini-4-neon-xhigh").assertExists()
        rule.onAllNodesWithText("gemini-4-neon-medium").assertCountEquals(0)
    }

    @Test fun profileModelFieldShowsCanonicalVariantIdWhenPassedBindingModel() {
        val providerModels = ProviderModels(agent = "agy", models = agyAgentModels)
        val binding = ModelVariantGroups.launcherBindingState(
            models = agyAgentModels,
            model = "gemini-4-neon-medium",
            effort = "xhigh",
        )
        assertEquals("gemini-4-neon-xhigh", binding.model)

        rule.setContent {
            PersonaTheme(darkTheme = false, reduceMotion = true, style = AppStyle.Glass) {
                ProfileModelField(
                    value = "gemini-4-neon-medium",
                    resolvedModelId = binding.model,
                    inheritedModel = "",
                    defaultLabel = "Default",
                    providerName = "Antigravity CLI",
                    list = providerModels,
                    loading = false,
                    error = null,
                    enabled = true,
                    testTagPrefix = "profile-model-test",
                    onPickSheet = {},
                    onChange = {},
                    onRetry = null,
                )
            }
        }
        rule.waitForIdle()
        rule.onNodeWithText("Gemini 4 Neon").assertExists()
        rule.onNodeWithText("gemini-4-neon-xhigh").assertExists()
        rule.onAllNodesWithText("gemini-4-neon-medium").assertCountEquals(0)
    }
}
