package persona.android.assist

import android.content.Context
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.ModelPick
import persona.core.contracts.SessionKey
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.AgentModel
import persona.core.contracts.api.DigitalAssistantModelChoice
import persona.core.contracts.api.LauncherModels
import persona.core.contracts.api.OrchestratorSpec

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class AssistModelPreferencesTest {
    @Test
    fun persistsChoicePerHubScopeAndClearsToDefaultCleanly() {
        val context = ApplicationProvider.getApplicationContext<Context>()
        val prefs = context.getSharedPreferences("test_assist_model_prefs", Context.MODE_PRIVATE)
        prefs.edit().clear().commit()
        val store = AssistModelPreferences(prefs)

        assertTrue(store.read("hub-a").isDefault)
        assertTrue(store.read("hub-b").isDefault)

        val fastChoice = DigitalAssistantModelChoice(
            pick = ModelPick(launcher = "gemini", model = "gemini-2.5-flash"),
            modelLabel = "Gemini 2.5 Flash",
            launcherLabel = "Gemini",
        )
        store.write("hub-a", fastChoice)

        assertEquals(fastChoice, store.read("hub-a"))
        assertTrue("Other paired Hubs must remain isolated", store.read("hub-b").isDefault)

        store.clear("hub-a")
        assertTrue(store.read("hub-a").isDefault)
    }

    @Test
    fun encodeDecodeHandlesRoundTripAndMalformedJsonGracefully() {
        val original = DigitalAssistantModelChoice(
            pick = ModelPick(launcher = "claude", model = "claude-haiku-4-5", effort = "low"),
            modelLabel = "Claude Haiku 4.5",
            launcherLabel = "Claude",
        )
        val encoded = AssistModelPreferences.encodeChoice(original)
        assertEquals(original, AssistModelPreferences.decodeChoice(encoded))
        assertNull(AssistModelPreferences.decodeChoice(""))
        assertNull(AssistModelPreferences.decodeChoice("not-json"))
        assertNull(AssistModelPreferences.decodeChoice("{}"))
    }

    @Test
    fun buildModelGroupsMapsUnlockedModelsAndFallsBackForLockedOrEmptyLaunchers() {
        val launchers = listOf(
            AgentLauncher(name = "claude", displayName = "Claude", model = "claude-haiku-4-5", agentType = "claude"),
            AgentLauncher(name = "locked-cli", displayName = "Locked CLI", model = "fixed-fast", agentType = "claude"),
            AgentLauncher(name = "no-list", displayName = "Custom", model = null, agentType = "codex"),
        )
        val models = mapOf(
            "claude" to LauncherModels(
                agent = "claude",
                models = listOf(
                    AgentModel(id = "claude-haiku-4-5", name = "Haiku 4.5", description = "Fast everyday model"),
                    AgentModel(id = "claude-sonnet-4-5", name = "Sonnet 4.5"),
                ),
            ),
            "locked-cli" to LauncherModels(
                agent = "claude",
                models = listOf(AgentModel(id = "ignored", name = "Ignored")),
                locked = "Configured by launcher flags",
            ),
            "no-list" to null,
        )

        val groups = buildDigitalAssistantModelGroups(launchers, models)
        assertEquals(3, groups.size)

        assertEquals("Claude Code", groups[0].title)
        assertEquals(2, groups[0].options.size)
        assertEquals(ModelPick("claude", "claude-haiku-4-5"), groups[0].options[0].pick)
        assertEquals("Haiku 4.5", groups[0].options[0].modelLabel)
        assertTrue(groups[0].options[0].isDefaultForLauncher)

        assertEquals("Locked CLI", groups[1].title)
        assertEquals(1, groups[1].options.size)
        assertEquals(ModelPick("locked-cli", "fixed-fast"), groups[1].options.single().pick)

        assertEquals("Custom", groups[2].title)
        assertEquals(1, groups[2].options.size)
        assertEquals(ModelPick("no-list", null), groups[2].options.single().pick)
    }

    @Test
    fun persistsOverlayTargetAndModelSelectionPerHubScopeAndHandlesMalformedJson() {
        val context = ApplicationProvider.getApplicationContext<Context>()
        val prefs = context.getSharedPreferences("test_assist_selection_prefs", Context.MODE_PRIVATE)
        prefs.edit().clear().commit()
        val store = AssistModelPreferences(prefs)

        assertEquals(AssistOverlaySelection(), store.readSelection("hub-a"))

        val existingSelection = AssistOverlaySelection(
            target = AssistTargetConversation.Existing(
                key = SessionKey("machine-1", "conv-roadmap"),
                title = "Roadmap",
            ),
            targetModelChoice = DigitalAssistantModelChoice(
                pick = ModelPick(launcher = "agy", model = "gemini-4-neon", effort = "xhigh"),
                modelLabel = "Gemini 4 Neon (XHigh)",
                launcherLabel = "Antigravity",
            ),
        )
        store.writeSelection("hub-a", existingSelection)
        assertEquals(existingSelection, store.readSelection("hub-a"))
        assertEquals("Other Hub must remain isolated", AssistOverlaySelection(), store.readSelection("hub-b"))

        val plainNewChatSelection = AssistOverlaySelection(target = AssistTargetConversation.NewChat)
        store.writeSelection("hub-a", plainNewChatSelection)
        assertEquals(plainNewChatSelection, store.readSelection("hub-a"))

        val explicitDefaultSelection = AssistOverlaySelection(
            target = AssistTargetConversation.NewChat,
            targetModelChoice = null,
            explicitDefaultModel = true,
        )
        store.writeSelection("hub-a", explicitDefaultSelection)
        assertEquals(explicitDefaultSelection, store.readSelection("hub-a"))

        store.writeSelection("hub-a", AssistOverlaySelection(target = AssistTargetConversation.Main))
        assertEquals(AssistOverlaySelection(), store.readSelection("hub-a"))

        assertNull(AssistModelPreferences.decodeSelection(""))
        assertNull(AssistModelPreferences.decodeSelection("broken-json"))
        assertNull(AssistModelPreferences.decodeSelection("""{"kind":"existing","machineId":"m1"}"""))
        assertNull(AssistModelPreferences.decodeSelection("""{"kind":"unknown"}"""))
    }

    @Test
    fun formatCompactAssistModelLabelCompactsRawIdsClaudePrefixAndEffort() {
        assertEquals(
            "Sonnet 4.5",
            formatCompactAssistModelLabel(
                DigitalAssistantModelChoice(
                    pick = ModelPick("claude", "claude-sonnet-4-5-20250929"),
                    modelLabel = "claude-sonnet-4-5-20250929",
                    launcherLabel = "Claude Code",
                ),
            ),
        )
        assertEquals(
            "Opus 4.6",
            formatCompactAssistModelLabel(
                DigitalAssistantModelChoice(
                    pick = ModelPick("claude", "us.anthropic.claude-opus-4-6-v1:0"),
                    modelLabel = "us.anthropic.claude-opus-4-6-v1:0",
                    launcherLabel = "Claude Code",
                ),
            ),
        )
        assertEquals(
            "GPT-5.3 Codex · XHigh",
            formatCompactAssistModelLabel(
                DigitalAssistantModelChoice(
                    pick = ModelPick("codex", "openai/gpt-5.3-codex-20260401", effort = "xhigh"),
                    modelLabel = "openai/gpt-5.3-codex-20260401",
                    launcherLabel = "Codex",
                ),
            ),
        )
        assertEquals(
            "Gemini 2.5 Pro",
            formatCompactAssistModelLabel(
                DigitalAssistantModelChoice(
                    pick = ModelPick("gemini", "models/gemini-2.5-pro-preview-06-05"),
                    modelLabel = "models/gemini-2.5-pro-preview-06-05",
                    launcherLabel = "Gemini",
                ),
            ),
        )
        assertEquals(
            "Gemini 4 Neon Medium",
            formatCompactAssistModelLabel(
                DigitalAssistantModelChoice(
                    pick = ModelPick("agy", "gemini-4-neon-medium"),
                    modelLabel = "gemini-4-neon-medium",
                    launcherLabel = "Antigravity",
                ),
            ),
        )
        assertEquals(
            "Sonnet 4.5 (High)",
            formatCompactAssistModelLabel(
                DigitalAssistantModelChoice(
                    pick = ModelPick("claude", "claude-sonnet-4-5", effort = "high"),
                    modelLabel = "Claude Sonnet 4.5 (High)",
                    launcherLabel = "Claude Code",
                ),
            ),
        )
        assertEquals(
            "Gemini 4 Neon (XHigh)",
            formatCompactAssistModelLabel(
                DigitalAssistantModelChoice(
                    pick = ModelPick("agy", "gemini-4-neon-xhigh"),
                    modelLabel = "Gemini 4 Neon (XHigh)",
                    launcherLabel = "Antigravity",
                ),
            ),
        )
        assertEquals(
            "Gemini 4 Neon (Low)",
            formatCompactAssistModelLabel(
                DigitalAssistantModelChoice(
                    pick = ModelPick("agy", "gemini-4-neon-low", effort = "low"),
                    modelLabel = "Gemini 4 Neon (Low)",
                    launcherLabel = "Antigravity",
                ),
            ),
        )
    }

    @Test
    fun buildModelGroupsPopulatesEffortFromCatalogDefaultOrAgySuffixWhileKeepingOrchestratorEffortFree() {
        val launchers = listOf(
            AgentLauncher(name = "agy", displayName = "Antigravity", model = "gemini-4-neon-xhigh", agentType = "agy"),
            AgentLauncher(name = "agy-fallback", displayName = "Antigravity Fallback", model = "gemini-4-neon-low", agentType = "agy"),
            AgentLauncher(name = "claude", displayName = "Claude", model = "claude-opus-5-5", agentType = "claude"),
            AgentLauncher(name = "codex", displayName = "Codex", model = "gpt-5.3-codex", agentType = "codex"),
        )
        val models = mapOf(
            "agy" to LauncherModels(
                agent = "agy",
                models = listOf(
                    AgentModel(
                        id = "gemini-4-neon-low",
                        name = "Gemini 4 Neon (Low)",
                        efforts = listOf("low", "medium", "high", "xhigh"),
                        defaultEffort = "low",
                    ),
                    AgentModel(
                        id = "gemini-4-neon-medium",
                        name = "Gemini 4 Neon (Medium)",
                        efforts = listOf("low", "medium", "high", "xhigh"),
                        defaultEffort = null,
                    ),
                    AgentModel(
                        id = "gemini-4-neon-xhigh",
                        name = "Gemini 4 Neon (XHigh)",
                        efforts = listOf("low", "medium", "high", "xhigh"),
                        defaultEffort = "XHIGH",
                    ),
                    AgentModel(
                        id = "gemini-pro-orchestrator-neon",
                        name = "Gemini Pro Orchestrator (Neon)",
                        defaultEffort = "high",
                        orchestrator = OrchestratorSpec(defaultPlanner = "gemini-4-neon-high"),
                    ),
                    AgentModel(
                        id = "gemini-2.5-flash",
                        name = "Gemini 2.5 Flash",
                    ),
                ),
            ),
            "agy-fallback" to null,
            "claude" to LauncherModels(
                agent = "claude",
                models = listOf(
                    AgentModel(
                        id = "claude-opus-5-5",
                        name = "Opus 5.5",
                        efforts = listOf("low", "medium", "high", "xhigh"),
                        defaultEffort = "high",
                    ),
                    AgentModel(
                        id = "claude-haiku-4-5",
                        name = "Haiku 4.5",
                    ),
                    AgentModel(
                        id = "custom-model-low",
                        name = "Custom Low-Suffixed Model",
                        defaultEffort = "off",
                    ),
                ),
            ),
            "codex" to LauncherModels(
                agent = "codex",
                models = listOf(
                    AgentModel(
                        id = "gpt-5.3-codex",
                        name = "GPT-5.3 Codex",
                        efforts = listOf("low", "medium", "high", "xhigh"),
                        defaultEffort = "medium",
                    ),
                ),
            ),
        )

        val groups = buildDigitalAssistantModelGroups(launchers, models)
        assertEquals(4, groups.size)

        val agyOptions = groups[0].options
        assertEquals(ModelPick("agy", "gemini-4-neon-low", effort = "low"), agyOptions[0].pick)
        assertEquals(ModelPick("agy", "gemini-4-neon-medium", effort = "medium"), agyOptions[1].pick)
        assertEquals(ModelPick("agy", "gemini-4-neon-xhigh", effort = "xhigh"), agyOptions[2].pick)
        assertEquals(ModelPick("agy", "gemini-pro-orchestrator-neon", effort = null), agyOptions[3].pick)
        assertEquals(ModelPick("agy", "gemini-2.5-flash", effort = null), agyOptions[4].pick)

        val agyFallbackOption = groups[1].options.single()
        assertEquals(ModelPick("agy-fallback", "gemini-4-neon-low", effort = "low"), agyFallbackOption.pick)

        val claudeOptions = groups[2].options
        assertEquals(ModelPick("claude", "claude-opus-5-5", effort = "high"), claudeOptions[0].pick)
        assertEquals(ModelPick("claude", "claude-haiku-4-5", effort = null), claudeOptions[1].pick)
        assertEquals(ModelPick("claude", "custom-model-low", effort = null), claudeOptions[2].pick)

        val codexOption = groups[3].options.single()
        assertEquals(ModelPick("codex", "gpt-5.3-codex", effort = "medium"), codexOption.pick)
    }

    @Test
    fun persistsRecentModelsPerHubScopeDeduplicatedAndCappedAtThree() {
        val context = ApplicationProvider.getApplicationContext<Context>()
        val prefs = context.getSharedPreferences("test_assist_recent_prefs", Context.MODE_PRIVATE)
        prefs.edit().clear().commit()
        val store = AssistModelPreferences(prefs)

        val neonLow = DigitalAssistantModelChoice(
            pick = ModelPick("agy", "gemini-4-neon-low", effort = "low"),
            modelLabel = "Gemini 4 Neon",
            launcherLabel = "Antigravity",
        )
        val neonHigh = DigitalAssistantModelChoice(
            pick = ModelPick("agy", "gemini-4-neon-high", effort = "high"),
            modelLabel = "Gemini 4 Neon",
            launcherLabel = "Antigravity",
        )
        val sonnet = DigitalAssistantModelChoice(
            pick = ModelPick("claude", "claude-sonnet-4-5", effort = "medium"),
            modelLabel = "Sonnet 4.5",
            launcherLabel = "Claude Code",
        )
        val kimi = DigitalAssistantModelChoice(
            pick = ModelPick("opencode", "opencode-go/kimi-k2.5"),
            modelLabel = "Kimi K2.5",
            launcherLabel = "OpenCode",
        )
        val codex = DigitalAssistantModelChoice(
            pick = ModelPick("codex", "gpt-5.4", effort = "xhigh"),
            modelLabel = "GPT-5.4",
            launcherLabel = "Codex",
        )

        store.recordRecentModel("hub-a", neonLow)
        store.recordRecentModel("hub-a", sonnet)
        store.recordRecentModel("hub-a", neonHigh)
        // Sibling variant replaces previous Neon entry at top without duplicating.
        assertEquals(listOf(neonHigh, sonnet), store.readRecentModels("hub-a"))
        assertTrue("Other Hub must remain isolated", store.readRecentModels("hub-b").isEmpty())

        store.recordRecentModel("hub-a", kimi)
        store.recordRecentModel("hub-a", codex)
        assertEquals(listOf(codex, kimi, neonHigh), store.readRecentModels("hub-a"))
        assertTrue(AssistModelPreferences.decodeRecentModels("not-json").isEmpty())
    }

    @Test
    fun formatCompactAssistModelLabelSupportsLocalizedEffortWithoutDuplicatingQualifier() {
        val zhEffort: (String) -> String = { level ->
            when (level.lowercase()) {
                "high" -> "高"
                "xhigh" -> "很高"
                "low" -> "低"
                else -> level
            }
        }
        assertEquals(
            "Gemini 4 Neon · 高",
            formatCompactAssistModelLabel(
                choice = DigitalAssistantModelChoice(
                    pick = ModelPick("agy", "gemini-4-neon-high", effort = "high"),
                    modelLabel = "Gemini 4 Neon (High)",
                    launcherLabel = "Antigravity",
                ),
                effortLabel = zhEffort,
            ),
        )
        assertEquals(
            "Gemini 4 Neon · 很高",
            formatCompactAssistModelLabel(
                choice = DigitalAssistantModelChoice(
                    pick = ModelPick("opencode", "google-ai-plan/gemini-4-neon", effort = "xhigh"),
                    modelLabel = "google-ai-plan/gemini-4-neon",
                    launcherLabel = "OpenCode",
                ),
                effortLabel = zhEffort,
            ),
        )
    }
}
