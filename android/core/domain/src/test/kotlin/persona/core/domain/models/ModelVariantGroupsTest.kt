package persona.core.domain.models

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.ModelPick
import persona.core.contracts.Session
import persona.core.contracts.SessionCapabilities
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.AgentModel
import persona.core.contracts.api.AssistantLaunchers
import persona.core.contracts.api.LauncherDefault
import persona.core.contracts.api.LauncherModels
import persona.core.contracts.api.OrchestratorSpec

class ModelVariantGroupsTest {
    private val agyLevels = listOf("low", "medium", "high", "xhigh")

    private fun agyVariant(base: String, title: String, level: String, levels: List<String> = agyLevels, window: String = "") =
        AgentModel(
            id = "$base-$level$window",
            name = "$title (${levelLabel(level)})${if (window.isNotEmpty()) " (1M context)" else ""}",
            efforts = levels,
            defaultEffort = level,
        )

    private fun levelLabel(level: String): String = when (level) {
        "xhigh" -> "XHigh"
        else -> level.replaceFirstChar(Char::uppercaseChar)
    }

    private fun agyNeonCatalog(): LauncherModels = LauncherModels(
        agent = "agy",
        models = listOf(
            agyVariant("gemini-4-neon", "Gemini 4 Neon", "low"),
            agyVariant("gemini-4-neon", "Gemini 4 Neon", "medium"),
            agyVariant("gemini-4-neon", "Gemini 4 Neon", "high"),
            agyVariant("gemini-4-neon", "Gemini 4 Neon", "xhigh"),
            AgentModel("gemini-pro-orchestrator-neon", "Orchestrator (Neon)", orchestrator = OrchestratorSpec("gemini-4-neon-high", "gemini-4-hydrogen-high")),
            AgentModel("gemini-4-solo-high", "Gemini 4 Solo (High)", defaultEffort = "high"),
        ),
    )

    private fun agyPanelProvider(models: List<PanelModel> = agyPanelModels()): PanelProvider =
        PanelProvider(id = "agy", name = "Antigravity CLI", engine = "agy", models = models)

    private fun agyPanelModels(): List<PanelModel> = listOf(
        PanelModel("gemini-4-neon-low", "Gemini 4 Neon (Low)", defaultEffort = "low"),
        PanelModel("gemini-4-neon-medium", "Gemini 4 Neon (Medium)", defaultEffort = "medium"),
        PanelModel("gemini-4-neon-high", "Gemini 4 Neon (High)", defaultEffort = "high"),
        PanelModel("gemini-4-neon-xhigh", "Gemini 4 Neon (XHigh)", defaultEffort = "xhigh"),
        PanelModel("gemini-pro-orchestrator-neon", "Orchestrator (Neon)"),
        PanelModel("gemini-4-solo-high", "Gemini 4 Solo (High)", defaultEffort = "high"),
    )

    @Test fun withoutEffortQualifierStripsEffortSuffixAndPreservesContextAndOrchestratorNames() {
        assertEquals("Gemini 4 Neon", ModelVariantGroups.withoutEffortQualifier("Gemini 4 Neon (Low)"))
        assertEquals("Gemini 4 Neon", ModelVariantGroups.withoutEffortQualifier("Gemini 4 Neon (Medium)"))
        assertEquals("Gemini 4 Neon", ModelVariantGroups.withoutEffortQualifier("Gemini 4 Neon (High)"))
        assertEquals("Gemini 4 Neon", ModelVariantGroups.withoutEffortQualifier("Gemini 4 Neon (XHigh)"))
        assertEquals("Gemini 4 Neon", ModelVariantGroups.withoutEffortQualifier("Gemini 4 Neon (Max)"))
        assertEquals("Gemini 4 Neon", ModelVariantGroups.withoutEffortQualifier("Gemini 4 Neon（XHigh）"))
        assertEquals("Gemini 4 Neon (1M context)", ModelVariantGroups.withoutEffortQualifier("Gemini 4 Neon (XHigh) (1M context)"))
        assertEquals("Gemini 4 Neon [1m]", ModelVariantGroups.withoutEffortQualifier("Gemini 4 Neon (High) [1m]"))
        assertEquals("Orchestrator (Neon)", ModelVariantGroups.withoutEffortQualifier("Orchestrator (Neon)"))
    }

    @Test fun splitAndResolveAgyEffortVariantPreserveWindowAndIgnoreOrchestrator() {
        assertEquals(
            EffortVariantParts("gemini-4-neon", "medium", ""),
            ModelVariantGroups.splitAgyEffortVariant("gemini-4-neon-medium"),
        )
        assertEquals(
            EffortVariantParts("gemini-4-neon", "xhigh", "[1m]"),
            ModelVariantGroups.splitAgyEffortVariant("gemini-4-neon-xhigh[1m]"),
        )
        assertEquals("gemini-4-neon-xhigh", ModelVariantGroups.resolveAgyEffortVariant("gemini-4-neon-medium", "xhigh"))
        assertEquals("gemini-4-neon-low[1m]", ModelVariantGroups.resolveAgyEffortVariant("gemini-4-neon-xhigh[1m]", "low"))
        assertNull(ModelVariantGroups.splitAgyEffortVariant("gemini-pro-orchestrator-neon"))
        assertNull(ModelVariantGroups.splitAgyEffortVariant("gemini-orchestrator-high"))
        assertNull(ModelVariantGroups.resolveAgyEffortVariant("gemini-orchestrator-high", "low"))
        assertNull(ModelVariantGroups.splitAgyEffortVariant("claude-opus-4-6"))
    }

    @Test fun panelFoldsFourAgyVariantsIntoSingleRowAndKeepsStandaloneAndOrchestratorSeparate() {
        val sections = ModelPanel.sections(
            providers = listOf(agyPanelProvider()),
            state = PanelState(),
            chosen = PanelView.All,
            query = "",
            prefs = PanelPrefs(),
        )
        val rows = sections.single().rows
        assertEquals(3, rows.size)
        val neon = rows[0]
        assertEquals("model:agy\ngemini-4-neon", neon.key)
        assertEquals("Gemini 4 Neon", neon.model.name)
        assertEquals("gemini-4-neon-medium", neon.model.id)
        assertEquals(listOf("low", "medium", "high", "xhigh"), neon.model.efforts)
        assertEquals("medium", neon.model.variants?.first)
        assertEquals("gemini-4-neon", neon.model.variants?.base)
        assertEquals(PanelConfig("agy", "gemini-4-neon-medium"), neon.setup)
        assertEquals("medium", neon.shownEffort)

        // Orchestrator and lone standalone suffixed variant are never mis-folded.
        assertEquals("gemini-pro-orchestrator-neon", rows[1].model.id)
        assertEquals("Orchestrator (Neon)", rows[1].model.name)
        assertNull(rows[1].model.variants)
        assertEquals("gemini-4-solo-high", rows[2].model.id)
        assertEquals("Gemini 4 Solo (High)", rows[2].model.name)
        assertNull(rows[2].model.variants)
    }

    @Test fun panelEchoesSelectedXHighVariantByConcreteIdBaseIdAndLegacyMisalignedPair() {
        val concreteXHigh = ModelPanel.sections(
            providers = listOf(agyPanelProvider()),
            state = PanelState(current = PanelConfig("agy", "gemini-4-neon-xhigh")),
            chosen = PanelView.All,
            query = "",
            prefs = PanelPrefs(),
        ).flatMap { it.rows }.first { it.model.variants?.base == "gemini-4-neon" }
        assertTrue(concreteXHigh.current)
        assertEquals("Gemini 4 Neon", concreteXHigh.model.name)
        assertEquals("gemini-4-neon-xhigh", concreteXHigh.model.id)
        assertEquals("xhigh", concreteXHigh.shownEffort)
        assertEquals(PanelConfig("agy", "gemini-4-neon-low"), ModelPanel.levelSetup(concreteXHigh, "low"))
        assertNull(ModelPanel.levelSetup(concreteXHigh, "max"))

        val basePlusEffort = ModelPanel.sections(
            providers = listOf(agyPanelProvider()),
            state = PanelState(current = PanelConfig("agy", "gemini-4-neon", effort = "xhigh")),
            chosen = PanelView.All,
            query = "",
            prefs = PanelPrefs(),
        ).flatMap { it.rows }.first { it.model.variants?.base == "gemini-4-neon" }
        assertTrue(basePlusEffort.current)
        assertEquals("gemini-4-neon-xhigh", basePlusEffort.model.id)
        assertEquals("xhigh", basePlusEffort.shownEffort)

        val legacyMisaligned = ModelPanel.sections(
            providers = listOf(agyPanelProvider()),
            state = PanelState(current = PanelConfig("agy", "gemini-4-neon-medium", effort = "xhigh")),
            chosen = PanelView.All,
            query = "",
            prefs = PanelPrefs(),
        ).flatMap { it.rows }.first { it.model.variants?.base == "gemini-4-neon" }
        assertTrue(legacyMisaligned.current)
        assertEquals("gemini-4-neon-xhigh", legacyMisaligned.model.id)
        assertEquals("xhigh", legacyMisaligned.shownEffort)
    }

    @Test fun panelDoesNotLeakRunningClaudeMediumEffortIntoFoldedAgyRow() {
        val claude = PanelProvider(
            id = "claude",
            name = "Claude Code",
            engine = "claude",
            models = listOf(
                PanelModel("opus", "Opus 5.5", efforts = AgentModelPanel.CLAUDE_EFFORTS, defaultEffort = "high"),
            ),
        )
        val rows = ModelPanel.sections(
            providers = listOf(claude, agyPanelProvider()),
            state = PanelState(current = PanelConfig("claude", "opus", effort = "medium"), recommended = listOf("claude")),
            chosen = PanelView.All,
            query = "",
            prefs = PanelPrefs(overrides = mapOf(PanelPrefs.overrideKey("agy", "gemini-4-neon") to PanelOverride(effort = "xhigh"))),
        ).flatMap { it.rows }
        val neon = rows.first { it.provider.id == "agy" && it.model.variants?.base == "gemini-4-neon" }
        assertFalse(neon.current)
        assertTrue(neon.customized)
        assertEquals("gemini-4-neon-xhigh", neon.model.id)
        assertEquals("xhigh", neon.shownEffort)
        assertEquals(PanelConfig("agy", "gemini-4-neon-xhigh"), neon.setup)
    }

    @Test fun panelKeepsWindowedVariantsSeparateAndPreserves1mSuffix() {
        val models = listOf(
            PanelModel("gemini-4-neon-low[1m]", "Gemini 4 Neon (Low) (1M context)", defaultEffort = "low"),
            PanelModel("gemini-4-neon-xhigh[1m]", "Gemini 4 Neon (XHigh) (1M context)", defaultEffort = "xhigh"),
        )
        val rows = ModelPanel.sections(
            providers = listOf(agyPanelProvider(models)),
            state = PanelState(current = PanelConfig("agy", "gemini-4-neon-xhigh[1m]")),
            chosen = PanelView.All,
            query = "",
            prefs = PanelPrefs(),
        ).flatMap { it.rows }
        assertEquals(1, rows.size)
        assertEquals("Gemini 4 Neon (1M context)", rows[0].model.name)
        assertEquals("gemini-4-neon[1m]", rows[0].model.variants?.base)
        assertEquals("xhigh", rows[0].shownEffort)
        assertEquals(PanelConfig("agy", "gemini-4-neon-low[1m]"), ModelPanel.levelSetup(rows[0], "low"))
    }

    @Test fun personaModelPanelDeduplicatesPillReconcilesStaleSessionEffortAndMapsPicks() {
        val catalog = agyNeonCatalog()
        val info = AssistantLaunchers(
            launchers = listOf(AgentLauncher("agy", agentType = "agy", displayName = "Antigravity CLI", assistant = true)),
            default = LauncherDefault("agy", "gemini-4-neon-medium"),
        )
        val session = Session(
            machineId = "box",
            sessionId = "main",
            assistant = true,
            agent = "agy",
            launcher = "agy",
            model = "gemini-4-neon-xhigh",
            requestedModel = "gemini-4-neon-xhigh",
            effort = "medium",
            modelPick = ModelPick("agy", "gemini-4-neon-xhigh"),
        )
        val chat = PersonaModelPanel.Chat(session = session, isMain = true, kept = true)
        val setup = PersonaModelPanel.setup(chat, info)
        assertEquals("gemini-4-neon-xhigh", setup.model)
        assertNull("Concrete agy variant pick must not inherit stale session effort", setup.effort)

        val pill = PersonaModelPanel.pill(chat, setup, info, ModelList(read = true, list = catalog))
        assertEquals("Gemini 4 Neon", pill.setup.model)
        assertEquals("xhigh", pill.setup.effort)

        val preCatalogPill = PersonaModelPanel.pill(chat, setup, info, ModelList(read = false, loading = true))
        assertEquals("Gemini 4 Neon", preCatalogPill.setup.model)
        assertEquals("xhigh", preCatalogPill.setup.effort)

        val panel = PersonaModelPanel.panel(setup, info, { ModelList(read = true, list = catalog) }, typed = false, engine = "agy")
        val folded = ModelPanel.sections(panel.providers, panel.state, PanelView.All, "", PanelPrefs())
            .flatMap { it.rows }
            .first { it.model.variants?.base == "gemini-4-neon" }
        assertTrue(folded.current)
        assertEquals("Gemini 4 Neon", folded.model.name)
        assertEquals("xhigh", folded.shownEffort)

        assertEquals(
            ModelPick("agy", "gemini-4-neon-low", null),
            PersonaModelPanel.pickOf(ModelPanel.levelSetup(folded, "low")!!, catalog, panel.state.current),
        )
        assertEquals(
            ModelPick("agy", "gemini-4-neon-high", null),
            PersonaModelPanel.pickOf(PanelConfig("agy", "gemini-4-neon-xhigh", "high"), catalog, panel.state.current),
        )
    }

    @Test fun agentModelPanelFoldsAgyVariantsDeduplicatesPillAndPlansModelSwitchWithoutRedundantEffort() {
        val catalog = agyNeonCatalog()
        val launchers = listOf(AgentLauncher("agy", agentType = "agy", displayName = "Antigravity CLI"))
        val session = Session(
            machineId = "box",
            sessionId = "s-agy",
            agent = "agy",
            status = "idle",
            state = "idle",
            launcher = "agy",
            model = "gemini-4-neon-xhigh",
            requestedModel = "gemini-4-neon-xhigh",
            effort = "medium",
            capabilities = SessionCapabilities(read = true, send = true, modes = false, model = true),
        )
        val pill = AgentModelPanel.pill(session, ModelList(read = true, list = catalog), launchers)
        assertEquals("Gemini 4 Neon", pill.setup.model)
        assertEquals("xhigh", pill.setup.effort)

        val panel = AgentModelPanel.panel(session, launchers, { ModelList(read = true, list = catalog) }, emptySet())
        val rows = ModelPanel.sections(panel.providers, panel.state, PanelView.All, "", PanelPrefs()).flatMap { it.rows }
        assertEquals(3, rows.size)
        val neon = rows.first { it.model.variants?.base == "gemini-4-neon" }
        assertTrue(neon.current)
        assertEquals("Gemini 4 Neon", neon.model.name)
        assertEquals("xhigh", neon.shownEffort)

        val lowSetup = ModelPanel.levelSetup(neon, "low")!!
        assertEquals(
            listOf(ModeStep.Model("gemini-4-neon-low")),
            AgentModelPanel.pickPlan(session, lowSetup, { catalog }, emptySet(), launchers),
        )
    }

    @Test fun foldLauncherModelsAndBindingStateAlignWithWebRules() {
        val catalog = agyNeonCatalog()
        val folded = ModelVariantGroups.foldLauncherModels(catalog.models)
        assertEquals(3, folded.size)
        assertEquals("Gemini 4 Neon", folded[0].label)
        assertEquals("gemini-4-neon-medium", folded[0].id)
        assertEquals("gemini-4-neon", folded[0].resolved)
        assertTrue(ModelVariantGroups.isFoldedLauncherModel(folded[0]))
        assertEquals("gemini-pro-orchestrator-neon", folded[1].id)
        assertEquals("gemini-4-solo-high", folded[2].id)
        assertFalse(ModelVariantGroups.isFoldedLauncherModel(folded[2]))

        val xhighState = ModelVariantGroups.launcherBindingState(catalog.models, model = "gemini-4-neon-xhigh", effort = "")
        assertTrue(xhighState.folded)
        assertEquals("xhigh", xhighState.value)
        assertEquals("medium", xhighState.defaultEffort)
        assertEquals(listOf("low", "medium", "high", "xhigh"), xhighState.choices)
        assertEquals(LauncherBindingPatch(model = "gemini-4-neon-low", effort = ""), xhighState.pickEffort("low"))
        assertEquals(LauncherBindingPatch(model = "gemini-4-neon-medium", effort = ""), xhighState.pickEffort(""))

        val baseState = ModelVariantGroups.launcherBindingState(catalog.models, model = "gemini-4-neon", effort = "xhigh")
        assertTrue(baseState.folded)
        assertEquals("xhigh", baseState.value)
        assertEquals(LauncherBindingPatch(model = "gemini-4-neon-xhigh", effort = ""), baseState.legacy)

        // Non-agy Claude models remain untouched.
        val claudeModels = listOf(AgentModel("opus", "Opus 5.5", efforts = AgentModelPanel.CLAUDE_EFFORTS, defaultEffort = "high"))
        val claudeState = ModelVariantGroups.launcherBindingState(claudeModels, model = "opus", effort = "high")
        assertFalse(claudeState.folded)
        assertNull(claudeState.legacy)
        assertEquals(LauncherBindingPatch(effort = "low"), claudeState.pickEffort("low"))
    }

    @Test fun panelPrefsUpdateFavoriteEditsSavedSetupAndDeduplicatesMatchingFavorite() {
        val base = PanelPrefs(
            favorites = listOf(
                PanelFavorite("fav-1", PanelConfig("agy", "gemini-4-neon-xhigh")),
                PanelFavorite("fav-2", PanelConfig("agy", "gemini-4-neon-low")),
            ),
            overrides = mapOf(PanelPrefs.overrideKey("agy", "gemini-4-neon") to PanelOverride(effort = "high")),
        )

        // Editing fav-1 to a distinct variant updates only fav-1 and leaves overrides intact.
        val edited = base.updateFavorite("fav-1", PanelConfig("agy", "gemini-4-neon-medium", effort = ""))
        assertEquals(
            listOf(
                PanelFavorite("fav-1", PanelConfig("agy", "gemini-4-neon-medium")),
                PanelFavorite("fav-2", PanelConfig("agy", "gemini-4-neon-low")),
            ),
            edited.favorites,
        )
        assertEquals(base.overrides, edited.overrides)

        // Editing fav-1 to match fav-2 deduplicates by dropping fav-1.
        val deduped = base.updateFavorite("fav-1", PanelConfig("agy", "gemini-4-neon-low"))
        assertEquals(listOf(PanelFavorite("fav-2", PanelConfig("agy", "gemini-4-neon-low"))), deduped.favorites)
        assertEquals(base.overrides, deduped.overrides)

        // Unknown uid is a no-op.
        assertEquals(base, base.updateFavorite("missing", PanelConfig("agy", "gemini-4-neon-low")))
    }
}
