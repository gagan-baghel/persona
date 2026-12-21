package persona.android.assist

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.ModelPick
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.AgentModel
import persona.core.contracts.api.DigitalAssistantModelCatalog
import persona.core.contracts.api.DigitalAssistantModelChoice
import persona.core.contracts.api.DigitalAssistantModelGroup
import persona.core.contracts.api.DigitalAssistantModelOption
import persona.core.contracts.api.LauncherModels
import persona.core.contracts.api.ModelEffortOption
import persona.core.contracts.api.OrchestratorSpec

class AssistModelPickerModelTest {
    @Test
    fun buildsEffortCatalogRespectingEffortOptionsEffortRuleNoneAndOrchestrator() {
        val launchers = listOf(
            AgentLauncher(name = "opencode", displayName = "OpenCode", agentType = "opencode"),
            AgentLauncher(name = "claude", displayName = "Claude Code", agentType = "claude"),
            AgentLauncher(name = "agy", displayName = "Antigravity", agentType = "agy"),
            AgentLauncher(name = "fixed-none", displayName = "Plain", agentType = "opencode"),
        )
        val modelsByLauncher = mapOf(
            "opencode" to LauncherModels(
                agent = "opencode",
                models = listOf(
                    AgentModel(
                        id = "google-ai-plan/gemini-4-neon",
                        name = "google-ai-plan/gemini-4-neon",
                        efforts = listOf("low", "medium", "high", "xhigh"),
                        defaultEffort = "high",
                    ),
                    AgentModel(
                        id = "opencode-go/pilot-no-effort",
                        name = "opencode-go/pilot-no-effort",
                        efforts = emptyList(),
                    ),
                ),
            ),
            "claude" to LauncherModels(
                agent = "claude",
                models = listOf(
                    AgentModel(
                        id = "claude-opus-4-6",
                        name = "Opus 4.6",
                        effortOptions = listOf(
                            ModelEffortOption("low"),
                            ModelEffortOption("medium"),
                            ModelEffortOption("high"),
                            ModelEffortOption("max"),
                        ),
                        defaultEffort = "high",
                    ),
                ),
            ),
            "agy" to LauncherModels(
                agent = "agy",
                models = listOf(
                    AgentModel(
                        id = "gemini-pro-orchestrator-neon",
                        name = "Gemini Pro Orchestrator (Neon)",
                        efforts = listOf("low", "high"),
                        defaultEffort = "high",
                        orchestrator = OrchestratorSpec(defaultPlanner = "gemini-4-neon-high"),
                    ),
                ),
            ),
            "fixed-none" to LauncherModels(
                agent = "opencode",
                effortRule = "none",
                models = listOf(
                    AgentModel(
                        id = "pilot/fast",
                        name = "Fast Pilot",
                        efforts = listOf("low", "high"),
                        defaultEffort = "high",
                    ),
                ),
            ),
        )

        val specs = buildAssistModelEffortCatalog(launchers, modelsByLauncher)

        val neon = specs[AssistModelMetaKey("opencode", "google-ai-plan/gemini-4-neon")]!!
        assertEquals(listOf("low", "medium", "high", "xhigh"), neon.efforts)
        assertEquals("high", neon.defaultEffort)
        assertFalse(neon.explicitNoEfforts)

        val pilot = specs[AssistModelMetaKey("opencode", "opencode-go/pilot-no-effort")]!!
        assertTrue(pilot.efforts.isEmpty())
        assertTrue(pilot.explicitNoEfforts)

        val opus = specs[AssistModelMetaKey("claude", "claude-opus-4-6")]!!
        assertEquals(listOf("low", "medium", "high", "max"), opus.efforts)
        assertEquals("high", opus.defaultEffort)

        val orch = specs[AssistModelMetaKey("agy", "gemini-pro-orchestrator-neon")]!!
        assertTrue(orch.efforts.isEmpty())
        assertTrue(orch.explicitNoEfforts)

        val ruledNone = specs[AssistModelMetaKey("fixed-none", "pilot/fast")]!!
        assertTrue(ruledNone.efforts.isEmpty())
        assertTrue(ruledNone.explicitNoEfforts)
    }

    @Test
    fun foldsSiblingEffortVariantsAndExtractsFriendlyNamesAndProviderTags() {
        val catalog = DigitalAssistantModelCatalog(
            groups = listOf(
                DigitalAssistantModelGroup(
                    launcher = "agy",
                    title = "Antigravity",
                    options = listOf(
                        DigitalAssistantModelOption(
                            pick = ModelPick("agy", "gemini-4-neon-xhigh", effort = "xhigh"),
                            modelLabel = "Gemini 4 Neon (XHigh)",
                            launcherLabel = "Antigravity",
                        ),
                        DigitalAssistantModelOption(
                            pick = ModelPick("agy", "gemini-4-neon-low", effort = "low"),
                            modelLabel = "Gemini 4 Neon (Low)",
                            launcherLabel = "Antigravity",
                        ),
                        DigitalAssistantModelOption(
                            pick = ModelPick("agy", "gemini-4-neon-medium", effort = "medium"),
                            modelLabel = "Gemini 4 Neon (Medium)",
                            launcherLabel = "Antigravity",
                        ),
                        DigitalAssistantModelOption(
                            pick = ModelPick("agy", "gemini-4-neon-high", effort = "high"),
                            modelLabel = "Gemini 4 Neon (High)",
                            launcherLabel = "Antigravity",
                        ),
                        DigitalAssistantModelOption(
                            pick = ModelPick("agy", "gemini-pro-orchestrator-neon"),
                            modelLabel = "Gemini Pro Orchestrator (Neon)",
                            launcherLabel = "Antigravity",
                        ),
                    ),
                ),
                DigitalAssistantModelGroup(
                    launcher = "opencode",
                    title = "OpenCode",
                    options = listOf(
                        DigitalAssistantModelOption(
                            pick = ModelPick("opencode", "google-ai-plan/gemini-4-neon", effort = "high"),
                            modelLabel = "google-ai-plan/gemini-4-neon",
                            launcherLabel = "OpenCode",
                        ),
                        DigitalAssistantModelOption(
                            pick = ModelPick("opencode", "opencode-go/kimi-k2.5"),
                            modelLabel = "opencode-go/kimi-k2.5",
                            launcherLabel = "OpenCode",
                        ),
                        DigitalAssistantModelOption(
                            pick = ModelPick("opencode", "models/gemini-2.5-pro-preview-06-05"),
                            modelLabel = "models/gemini-2.5-pro-preview-06-05",
                            launcherLabel = "OpenCode",
                        ),
                    ),
                ),
            ),
        )
        val effortSpecs = mapOf(
            AssistModelMetaKey("opencode", "google-ai-plan/gemini-4-neon") to AssistModelEffortSpec(
                efforts = listOf("low", "medium", "high", "xhigh"),
                defaultEffort = "high",
            ),
            AssistModelMetaKey("opencode", "opencode-go/kimi-k2.5") to AssistModelEffortSpec(
                efforts = emptyList(),
                explicitNoEfforts = true,
            ),
        )

        val groups = buildAssistPickerGroups(catalog, effortSpecs)
        assertEquals(2, groups.size)

        // Antigravity: 4 sibling effort variants fold into 1 item; Orchestrator stays standalone & effort-free.
        val agyItems = groups[0].items
        assertEquals(2, agyItems.size)
        val foldedNeon = agyItems[0]
        assertEquals("Gemini 4 Neon", foldedNeon.displayName)
        assertNull(foldedNeon.providerTag)
        assertTrue(foldedNeon.foldedVariants)
        assertTrue(foldedNeon.supportsThinkingEffort)
        assertEquals(listOf("low", "medium", "high", "xhigh"), foldedNeon.efforts)
        assertEquals("medium", foldedNeon.defaultEffort)
        assertEquals(ModelPick("agy", "gemini-4-neon-medium", effort = "medium"), foldedNeon.primaryPick)
        assertEquals(
            ModelPick("agy", "gemini-4-neon-high", effort = "high"),
            foldedNeon.choiceForEffort("high")?.pick,
        )
        assertNull("Unsupported effort must never be produced", foldedNeon.choiceForEffort("ultra"))

        val orch = agyItems[1]
        assertFalse(orch.supportsThinkingEffort)
        assertNull(orch.choiceForEffort("high"))

        // OpenCode: provider prefix becomes lightweight badge, friendly name matches bottom pill.
        val openCodeItems = groups[1].items
        assertEquals(3, openCodeItems.size)
        val ocNeon = openCodeItems[0]
        assertEquals("Gemini 4 Neon", ocNeon.displayName)
        assertEquals("google-ai-plan", ocNeon.providerTag)
        assertFalse(ocNeon.foldedVariants)
        assertTrue(ocNeon.supportsThinkingEffort)
        assertEquals(
            ModelPick("opencode", "google-ai-plan/gemini-4-neon", effort = null),
            ocNeon.choiceForEffort(null)?.pick,
        )
        assertEquals(
            ModelPick("opencode", "google-ai-plan/gemini-4-neon", effort = "low"),
            ocNeon.choiceForEffort("low")?.pick,
        )

        val kimi = openCodeItems[1]
        assertEquals("Kimi K2.5", kimi.displayName)
        assertEquals("opencode-go", kimi.providerTag)
        assertFalse(kimi.supportsThinkingEffort)
        assertNull(kimi.primaryPick.effort)
        assertNull("Model with empty efforts must reject effort picks", kimi.choiceForEffort("high"))

        val geminiPro = openCodeItems[2]
        assertEquals("Gemini 2.5 Pro", geminiPro.displayName)
        assertNull("Generic models/ path prefix should not render as provider badge", geminiPro.providerTag)
    }

    @Test
    fun filtersByLauncherAndSearchTermsAcrossNameRawIdProviderAndLauncher() {
        val catalog = DigitalAssistantModelCatalog(
            groups = listOf(
                DigitalAssistantModelGroup(
                    launcher = "opencode",
                    title = "OpenCode",
                    options = listOf(
                        DigitalAssistantModelOption(
                            pick = ModelPick("opencode", "google-ai-plan/gemini-4-neon"),
                            modelLabel = "google-ai-plan/gemini-4-neon",
                            launcherLabel = "OpenCode",
                        ),
                        DigitalAssistantModelOption(
                            pick = ModelPick("opencode", "opencode-go/kimi-k2.5"),
                            modelLabel = "opencode-go/kimi-k2.5",
                            launcherLabel = "OpenCode",
                        ),
                    ),
                ),
                DigitalAssistantModelGroup(
                    launcher = "claude",
                    title = "Claude Code",
                    options = listOf(
                        DigitalAssistantModelOption(
                            pick = ModelPick("claude", "claude-sonnet-4-5-20250929"),
                            modelLabel = "Claude Sonnet 4.5",
                            launcherLabel = "Claude Code",
                        ),
                    ),
                ),
            ),
        )
        val groups = buildAssistPickerGroups(catalog)

        // Launcher filter isolates Claude Code.
        val claudeOnly = filterAssistPickerGroups(groups, selectedLauncher = "claude", query = "")
        assertEquals(1, claudeOnly.size)
        assertEquals("claude", claudeOnly.single().launcher)
        assertEquals("Sonnet 4.5", claudeOnly.single().items.single().displayName)

        // Search by provider prefix finds OpenCode's google-ai-plan model.
        val byProvider = filterAssistPickerGroups(groups, selectedLauncher = null, query = "google-ai-plan")
        assertEquals(1, byProvider.size)
        assertEquals("google-ai-plan/gemini-4-neon", byProvider.single().items.single().rawModelId)

        // Search by raw ID token finds Kimi.
        val byRawId = filterAssistPickerGroups(groups, selectedLauncher = null, query = "kimi-k2.5")
        assertEquals(1, byRawId.size)
        assertEquals("Kimi K2.5", byRawId.single().items.single().displayName)

        // Search by launcher title + model name works across multiple terms.
        val byLauncherAndModel = filterAssistPickerGroups(groups, selectedLauncher = null, query = "claude sonnet")
        assertEquals(1, byLauncherAndModel.size)
        assertEquals("Sonnet 4.5", byLauncherAndModel.single().items.single().displayName)
    }

    @Test
    fun resolvesRecentEntriesDeduplicatingVariantsAndSanitizingUnsupportedEfforts() {
        val catalog = DigitalAssistantModelCatalog(
            groups = listOf(
                DigitalAssistantModelGroup(
                    launcher = "agy",
                    title = "Antigravity",
                    options = listOf(
                        DigitalAssistantModelOption(
                            pick = ModelPick("agy", "gemini-4-neon-low", effort = "low"),
                            modelLabel = "Gemini 4 Neon (Low)",
                            launcherLabel = "Antigravity",
                        ),
                        DigitalAssistantModelOption(
                            pick = ModelPick("agy", "gemini-4-neon-high", effort = "high"),
                            modelLabel = "Gemini 4 Neon (High)",
                            launcherLabel = "Antigravity",
                        ),
                    ),
                ),
                DigitalAssistantModelGroup(
                    launcher = "opencode",
                    title = "OpenCode",
                    options = listOf(
                        DigitalAssistantModelOption(
                            pick = ModelPick("opencode", "opencode-go/pilot-no-effort"),
                            modelLabel = "opencode-go/pilot-no-effort",
                            launcherLabel = "OpenCode",
                        ),
                    ),
                ),
            ),
        )
        val effortSpecs = mapOf(
            AssistModelMetaKey("opencode", "opencode-go/pilot-no-effort") to AssistModelEffortSpec(
                efforts = emptyList(),
                explicitNoEfforts = true,
            ),
        )
        val groups = buildAssistPickerGroups(catalog, effortSpecs)
        val recent = listOf(
            DigitalAssistantModelChoice(
                pick = ModelPick("agy", "gemini-4-neon-high", effort = "high"),
                modelLabel = "Gemini 4 Neon",
                launcherLabel = "Antigravity",
            ),
            DigitalAssistantModelChoice(
                pick = ModelPick("agy", "gemini-4-neon-low", effort = "low"),
                modelLabel = "Gemini 4 Neon",
                launcherLabel = "Antigravity",
            ),
            DigitalAssistantModelChoice(
                pick = ModelPick("retired", "gone-model"),
                modelLabel = "Gone",
                launcherLabel = "Retired",
            ),
            DigitalAssistantModelChoice(
                pick = ModelPick("opencode", "opencode-go/pilot-no-effort", effort = "high"),
                modelLabel = "Pilot",
                launcherLabel = "OpenCode",
            ),
        )

        val entries = resolveRecentAssistPickerEntries(recent, groups)
        assertEquals(2, entries.size)
        assertEquals(ModelPick("agy", "gemini-4-neon-high", effort = "high"), entries[0].choice.pick)
        assertEquals("high", entries[0].effort)
        assertEquals(ModelPick("opencode", "opencode-go/pilot-no-effort", effort = null), entries[1].choice.pick)
        assertNull(entries[1].effort)
    }
}
