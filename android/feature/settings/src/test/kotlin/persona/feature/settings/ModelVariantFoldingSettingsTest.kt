package persona.feature.settings

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.AgentModel
import persona.core.contracts.api.ModelBinding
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

class ModelVariantFoldingSettingsTest {
    private val neonEfforts = listOf("low", "medium", "high", "xhigh")

    private val agyModels = listOf(
        AgentModel("gemini-4-neon-low", "Gemini 4 Neon (Low)", efforts = neonEfforts, defaultEffort = "low"),
        AgentModel("gemini-4-neon-medium", "Gemini 4 Neon (Medium)", efforts = neonEfforts, defaultEffort = "medium"),
        AgentModel("gemini-4-neon-high", "Gemini 4 Neon (High)", efforts = neonEfforts, defaultEffort = "high"),
        AgentModel("gemini-4-neon-xhigh", "Gemini 4 Neon (XHigh)", efforts = neonEfforts, defaultEffort = "xhigh"),
        AgentModel("gemini-4-solo-high", "Gemini 4 Solo (High)", defaultEffort = "high"),
    )

    @Test fun modelPurposeStateFoldsAgyVariantsAndMapsEffortToConcreteSibling() {
        val provider = ModelProvider(id = "launcher.agy", name = "Antigravity CLI", kind = "launcher", agent = "agy")
        val purpose = ModelPurpose(
            id = "assistant",
            name = "Assistant",
            group = "Assistant",
            kind = "launcher",
            fields = listOf("provider", "model", "effort"),
            effective = ModelBinding(provider = "launcher.agy", model = "gemini-4-neon-medium"),
            override = ModelBinding(provider = "launcher.agy", model = "gemini-4-neon-xhigh"),
        )
        val state = ModelPurposeState(
            detail = ModelPurposeDetail(purpose = purpose, providers = listOf(provider)),
            draft = ModelConfigurationDraft(provider = "launcher.agy", model = "gemini-4-neon-xhigh", effort = ""),
            models = ProviderModelsState(
                provider = "launcher.agy",
                list = ProviderModels(agent = "agy", models = agyModels),
                loaded = true,
            ),
        )
        assertTrue(state.launcherBinding.folded)
        assertEquals("xhigh", state.launcherBinding.value)
        assertEquals("medium", state.launcherBinding.defaultEffort)
        assertEquals(listOf("low", "medium", "high", "xhigh"), state.launcherBinding.choices)

        val pickedLow = state.draftPickingEffort("low")
        assertEquals("gemini-4-neon-low", pickedLow.model)
        assertEquals("", pickedLow.effort)

        val pickedDefault = state.draftPickingEffort("")
        assertEquals("gemini-4-neon-medium", pickedDefault.model)
        assertEquals("", pickedDefault.effort)
    }

    @Test fun switchAllModelFoldsAgyVariantsAndResolvesEffortSelection() {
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
                ModelSwitchSourceModel(ModelSwitchModelID("gemini-4-solo-high"), "Gemini 4 Solo (High)", null, "high"),
            ),
        )
        val folded = foldSwitchSourceModels(agySource.models)
        assertEquals(2, folded.size)
        assertEquals("Gemini 4 Neon", folded[0].name)
        assertEquals("gemini-4-neon-medium", folded[0].id)
        assertEquals("gemini-4-neon", folded[0].baseId)
        assertEquals(listOf("low", "medium", "high", "xhigh"), folded[0].efforts)
        assertEquals("Gemini 4 Solo (High)", folded[1].name)
        assertNull(folded[1].baseId)

        val stateXHigh = ModelSwitchAllState(
            sources = listOf(agySource),
            choice = ModelSwitchAllChoice(provider = "launcher.agy", model = "gemini-4-neon-xhigh", effort = ""),
        )
        assertEquals("xhigh", stateXHigh.selectedEffort)
        assertEquals(listOf("low", "medium", "high", "xhigh"), stateXHigh.efforts)
    }

    @Test fun switchAllModelPreservesEffortAcrossFoldedModelSwitchesAndRespectsExplicitVariant() {
        val proEfforts = listOf("medium", "high", "xhigh")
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
                ModelSwitchSourceModel(ModelSwitchModelID("gemini-4-pro-medium"), "Gemini 4 Pro (Medium)", proEfforts, "medium"),
                ModelSwitchSourceModel(ModelSwitchModelID("gemini-4-pro-high"), "Gemini 4 Pro (High)", proEfforts, "high"),
                ModelSwitchSourceModel(ModelSwitchModelID("gemini-4-pro-xhigh"), "Gemini 4 Pro (XHigh)", proEfforts, "xhigh"),
            ),
        )
        val hub = object : persona.core.contracts.api.ModelConfiguration by SwitchAllFakeHub() {
            override suspend fun switchSources() = persona.core.contracts.generated.ModelSwitchSources(sources = listOf(agySource))
        }
        val vm = ModelSwitchAllModel(hub, revision = { "rev-1" }, reload = {})
        kotlinx.coroutines.runBlocking { vm.loadSources() }
        vm.pickSource("launcher.agy")
        vm.pickModel("gemini-4-neon")
        vm.pickEffort("xhigh")
        assertEquals("gemini-4-neon-xhigh", vm.state.value.choice.model)
        assertEquals("xhigh", vm.state.value.selectedEffort)

        // Switching to another folded model by base ID preserves the active xhigh effort.
        vm.pickModel("gemini-4-pro")
        assertEquals("gemini-4-pro-xhigh", vm.state.value.choice.model)
        assertEquals("", vm.state.value.choice.effort)
        assertEquals("xhigh", vm.state.value.selectedEffort)

        // Explicit concrete variant ID is still honored directly.
        vm.pickModel("gemini-4-neon-low")
        assertEquals("gemini-4-neon-low", vm.state.value.choice.model)
        assertEquals("low", vm.state.value.selectedEffort)

        // Switching to a folded model that lacks "low" falls back to its recommended default ("medium").
        vm.pickModel("gemini-4-pro")
        assertEquals("gemini-4-pro-medium", vm.state.value.choice.model)
        assertEquals("medium", vm.state.value.selectedEffort)
    }
}
