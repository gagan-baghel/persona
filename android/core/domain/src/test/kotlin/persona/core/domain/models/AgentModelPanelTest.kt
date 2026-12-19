package persona.core.domain.models

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.BuiltinDrivers
import persona.core.contracts.DriverBehaviorsWire
import persona.core.contracts.DriverDescriptorWire
import persona.core.contracts.DriverEffortLevel
import persona.core.contracts.DriverFamily
import persona.core.contracts.DriverRuntimeWire
import persona.core.contracts.PendingSwitch
import persona.core.contracts.Session
import persona.core.contracts.ServiceTier
import persona.core.contracts.SessionCapabilities
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.AgentModel
import persona.core.contracts.api.LauncherModels
import persona.core.contracts.generated.AgentPhase
import persona.core.contracts.generated.AgentView
import persona.core.contracts.generated.ReasonBackground
import persona.core.contracts.generated.ReasonTurn

/**
 * An Agent chat's pill and panel (the web's `lib/session-panel.test.ts`, #5055): the providers, the switch to another
 * launcher only on a hub with `launcher_switch`, what a pick sends and the pending switch the pill and the panel show.
 */
class AgentModelPanelTest {
    private val agent = Session(machineId = "m1", sessionId = "s1", agent = "claude", launcher = "example", model = "claude-opus-5-5",
        effort = "high", status = "idle", state = "idle", paneId = "w1:p1")
    private val launchers = listOf(AgentLauncher("example"), AgentLauncher("work", displayName = "Work"), AgentLauncher("cx", agentType = "codex"))
    private val lists = mapOf(
        "example" to LauncherModels("claude", listOf(AgentModel("default", "Default", resolved = "claude-opus-5-5", isDefault = true),
            AgentModel("opus", "Opus 5.5", resolved = "claude-opus-5-5", efforts = listOf("low", "high")), AgentModel("sonnet", "Sonnet 4.5"))),
        "work" to LauncherModels("claude", listOf(AgentModel("default", "Default", isDefault = true), AgentModel("glm-5.3", "GLM 5.3"))),
        "cx" to LauncherModels("codex", listOf(AgentModel("gpt-5.5", "GPT-5.5"))),
    )
    private fun read(name: String) = ModelList(read = true, list = lists[name])
    private val switching = setOf(AgentModelPanel.LAUNCHER_SWITCH)

    @Test fun desktopEffortComesFromTheSession() {
        val list = LauncherModels("claude", listOf(AgentModel("opus", "Opus", efforts = listOf("low", "high"), defaultEffort = "high")))
        fun shown(effort: String?): String {
            val session = agent.copy(sourceKind = "claude_desktop", model = "opus", paneId = null, effort = effort)
            val panel = AgentModelPanel.panel(session, launchers, { ModelList(read = true, list = list) }, emptySet())
            val provider = panel.providers.first()
            val model = provider.models!!.single()
            assertTrue(model.sessionEffortOnly)
            val setup = ModelPanel.rowSetup(provider, model, panel.state, PanelOverride(effort = "low"))
            return PanelRow("current", PanelRow.Kind.Model, provider, model, setup, current = true).shownEffort
        }
        assertEquals("", shown(null))
        assertEquals("high", shown("high"))
        // #26575: "auto" means the model decides and is never shown as an effort level of its own.
        assertEquals("", shown("auto"))
    }

    @Test fun anotherLauncherIsOffWithoutTheSwitch() {
        val panel = AgentModelPanel.panel(agent, launchers, ::read, emptySet())
        assertEquals(listOf("example", "work", "cx"), panel.providers.map { it.id })
        assertNull(panel.providers[0].unavailable)
        assertEquals(PanelReason.OtherProvider, panel.providers[1].unavailable)
        assertEquals(PanelReason.OtherEngine("claude", "codex"), panel.providers[2].unavailable)
        assertEquals("Work", panel.providers[1].name)
        // what runs: the alias row that stands for it, not the default entry
        assertEquals(PanelConfig("example", "opus", "high"), panel.state.current)
        assertEquals(listOf("example"), panel.state.recommended)
        assertNull(AgentModelPanel.pickPlan(agent, PanelConfig("work", "glm-5.3"), { lists[it] }, emptySet()))
    }

    @Test fun withTheSwitchAnotherLauncherOfTheEngineIsAPickForTheNextMessage() {
        val panel = AgentModelPanel.panel(agent, launchers, ::read, switching)
        assertNull(panel.providers[1].unavailable)
        assertTrue(panel.providers[1].typable)
        assertEquals("another engine still needs a new conversation", PanelReason.OtherEngine("claude", "codex"), panel.providers[2].unavailable)
        assertEquals(listOf(ModeStep.Launcher("work", from = "example", model = "glm-5.3", effort = "high")),
            AgentModelPanel.pickPlan(agent, PanelConfig("work", "glm-5.3", "high"), { lists[it] }, switching))
        // its default entry sends no model
        assertEquals(listOf(ModeStep.Launcher("work", from = "example")),
            AgentModelPanel.pickPlan(agent, PanelConfig("work", "default"), { lists[it] }, switching))
        // not for an Agent whose model can't be switched (offline, a Persona chat, Codex)
        assertNull(AgentModelPanel.pickPlan(agent.copy(status = "offline", state = "offline"), PanelConfig("work", "glm-5.3"), { lists[it] }, switching))
        assertFalse(AgentModelPanel.switchesLauncher(agent.copy(assistant = true), switching))
        assertFalse(AgentModelPanel.switchesLauncher(agent.copy(agent = "codex"), switching))
    }

    @Test fun theOtherEngineIsSupportedInBothDirectionsOnlyWithTheFeature() {
        val features = setOf(AgentModelPanel.ENGINE_SWITCH)
        val pick = PanelConfig("cx", "gpt-5.5")
        val claude = AgentModelPanel.panel(agent, launchers, ::read, features)
        assertNull(claude.providers.single { it.id == "cx" }.unavailable)
        assertEquals(PanelReason.OtherProvider, claude.providers.single { it.id == "work" }.unavailable)
        val step = ModeStep.Launcher("cx", "example", "gpt-5.5", agent = "codex")
        assertEquals(listOf(step), AgentModelPanel.pickPlan(agent, pick, { lists[it] }, features, launchers))
        assertTrue(AgentModelPanel.needsEngineConfirmation(agent, step))
        val pending = agent.copy(pendingSwitch = PendingSwitch("cx", "gpt-5.5", agent = "codex"))
        assertFalse(AgentModelPanel.needsEngineConfirmation(pending, step))
        assertEquals(emptyList<ModeStep>(), AgentModelPanel.pickPlan(pending, pick, { lists[it] }, features, launchers))
        assertEquals(PanelNote.Engine, AgentModelPanel.panel(pending, launchers, ::read, features).state.note)
        assertEquals(PillSetup("codex", "cx", AgentModelPanel.modelLabel("gpt-5.5")), AgentModelPanel.pendingPill(pending, ::read, launchers, "Default"))
        assertEquals(listOf(ModeStep.Launcher("example", "example")),
            AgentModelPanel.pickPlan(pending, PanelConfig("example", "opus", "high"), { lists[it] }, features, launchers))

        val codex = agent.copy(agent = "codex", launcher = null, model = "gpt-5.5")
        assertEquals(listOf(ModeStep.Launcher("example", "codex", "opus", agent = "claude")),
            AgentModelPanel.pickPlan(codex, PanelConfig("example", "opus"), { lists[it] }, features, launchers))
        assertNull(AgentModelPanel.pickPlan(codex, PanelConfig("example", "opus"), { lists[it] }, switching, launchers))
    }

    @Test fun unsupportedOrBusySessionsCannotScheduleAHandoff() {
        val features = setOf(AgentModelPanel.ENGINE_SWITCH)
        val codex = agent.copy(agent = "codex", launcher = "cx")
        val pick = PanelConfig("example", "opus")
        val unsupported = listOf(
            codex.copy(assistant = true),
            codex.copy(archived = true),
            codex.copy(awaitingFirstMessage = true),
            codex.copy(spaceKind = "codex_app"),
            codex.copy(paneId = null),
            codex.copy(sourceKind = "codex_app_server"),
            codex.copy(sourceKind = "runtime"),
            codex.copy(state = "offline"),
            codex.copy(capabilities = SessionCapabilities(send = false)),
            codex.copy(state = "working"),
            codex.copy(state = "needs_you"),
        )
        for (session in unsupported) {
            assertNull("unexpected pick for $session", AgentModelPanel.pickPlan(session, pick, { lists[it] }, features, launchers))
        }
        assertNull(AgentModelPanel.pickPlan(agent, PanelConfig("ghost", "gpt-5.5"), { lists["cx"] }, features, launchers))
    }

    @Test fun aLauncherThatFixesItsModelTakesOnlyItsDefault() {
        val locked = lists + ("work" to lists.getValue("work").copy(locked = "--model is set"))
        val panel = AgentModelPanel.panel(agent, launchers, { ModelList(read = true, list = locked[it]) }, switching)
        assertEquals(listOf("default"), panel.providers[1].models?.map { it.id })
        assertNull(AgentModelPanel.pickPlan(agent, PanelConfig("work", "glm-5.3"), { locked[it] }, switching))
    }

    @Test fun theOwnLauncherSwitchesAtOnceInOrder() {
        assertEquals(listOf(ModeStep.Model("sonnet")),
            AgentModelPanel.pickPlan(agent, PanelConfig("example", "sonnet"), { lists[it] }, emptySet()))
        assertEquals(listOf(ModeStep.Model("sonnet"), ModeStep.Effort("low")),
            AgentModelPanel.pickPlan(agent, PanelConfig("example", "sonnet", "low"), { lists[it] }, emptySet()))
        // the model that runs, picked again with its effort: nothing to send
        assertEquals(emptyList<ModeStep>(), AgentModelPanel.pickPlan(agent, PanelConfig("example", "opus", "high"), { lists[it] }, emptySet()))
        // a waiting switch is dropped first, by naming the own launcher
        val waiting = agent.copy(pendingSwitch = PendingSwitch("work", "glm-5.3"))
        assertEquals(listOf(ModeStep.Launcher("example", "example")),
            AgentModelPanel.pickPlan(waiting, PanelConfig("example", "opus", "high"), { lists[it] }, switching))
        // an id typed by hand goes as it is; one the hub would refuse doesn't
        assertEquals(listOf(ModeStep.Model("claude-opus-5-6")),
            AgentModelPanel.pickPlan(agent, PanelConfig("example", "claude-opus-5-6"), { lists[it] }, emptySet()))
        assertNull(AgentModelPanel.pickPlan(agent, PanelConfig("example", "two words"), { lists[it] }, emptySet()))
    }

    @Test fun theSameSwitchAgainSendsNothing() {
        val waiting = agent.copy(pendingSwitch = PendingSwitch("work", "glm-5.3", "high"))
        assertEquals(emptyList<ModeStep>(), AgentModelPanel.pickPlan(waiting, PanelConfig("work", "glm-5.3", "high"), { lists[it] }, switching))
    }

    @Test fun aWaitingSwitchIsThePanelsPendingSetupAndItsNote() {
        val waiting = agent.copy(pendingSwitch = PendingSwitch("work", effort = "max"))
        val state = AgentModelPanel.panel(waiting, launchers, ::read, switching).state
        assertEquals(PanelConfig("work", "default", "max"), state.pending)
        assertEquals(PanelNote.Pending("Work"), state.note)
        val pill = AgentModelPanel.pendingPill(waiting, ::read, launchers, "Default model")
        assertEquals(PillSetup("claude", "Work", "Default", "max"), pill)
        assertNull("its own launcher is no switch", AgentModelPanel.pendingPill(agent.copy(pendingSwitch = PendingSwitch("example")), ::read, launchers, "x"))
    }

    @Test fun picksWaitWhileTheAgentWorks() {
        val working = agent.copy(status = "working", state = "working")
        assertEquals(PanelReason.Busy, AgentModelPanel.panel(working, launchers, ::read, switching).state.busy)
        assertNull(AgentModelPanel.panel(agent, launchers, ::read, switching).state.busy)
    }

    // #6294 (the web's canSwitchModel): a runtime's session switches its model where its node says so, on its own launcher
    // only (POST …/modes {model}, then {effort}); the node moves no runtime's session to another launcher.
    @Test fun aRuntimesSessionSwitchesItsModelWhereItsNodeSays() {
        val paseo = agent.copy(sourceKind = "runtime", paneId = null,
            capabilities = SessionCapabilities(read = true, send = true, interrupt = true, approve = true, model = true))
        assertTrue(AgentModelPanel.canSwitchModel(paseo))
        assertTrue(AgentModelPanel.switches(paseo).first)
        assertFalse(AgentModelPanel.switchesLauncher(paseo, switching))
        assertEquals(listOf(ModeStep.Model("sonnet"), ModeStep.Effort("low")),
            AgentModelPanel.pickPlan(paseo, PanelConfig("example", "sonnet", "low"), { lists[it] }, switching))
        assertNull(AgentModelPanel.pickPlan(paseo, PanelConfig("work", "glm-5.3"), { lists[it] }, switching))
        val panel = AgentModelPanel.panel(paseo, launchers, ::read, switching)
        assertNull(panel.providers.first { it.id == "example" }.unavailable)
        assertEquals(PanelReason.OtherProvider, panel.providers.first { it.id == "work" }.unavailable)
        assertEquals(listOf("example"), panel.state.recommended)
        // The node's no, no sending, not running, or a Persona chat: its model stays.
        assertFalse(AgentModelPanel.canSwitchModel(paseo.copy(capabilities = paseo.capabilities!!.copy(model = false))))
        assertFalse(AgentModelPanel.canSwitchModel(paseo.copy(capabilities = paseo.capabilities!!.copy(send = false))))
        assertFalse(AgentModelPanel.canSwitchModel(paseo.copy(status = "offline", state = "offline")))
        assertFalse(AgentModelPanel.canSwitchModel(paseo.copy(assistant = true)))
        assertEquals(PanelReason.ModelFixed("claude"),
            AgentModelPanel.panel(paseo.copy(capabilities = paseo.capabilities!!.copy(model = false)), launchers, ::read, switching)
                .providers.first { it.id == "example" }.unavailable)
        // An older node says nothing: a session with a source keeps its model, as before; any agent the node says yes for switches.
        assertFalse(AgentModelPanel.canSwitchModel(paseo.copy(capabilities = SessionCapabilities(read = true, send = true))))
        assertTrue(AgentModelPanel.canSwitchModel(paseo.copy(agent = "agy")))
        // Claude Code in a terminal, nothing said: as before.
        assertTrue(AgentModelPanel.canSwitchModel(agent) && AgentModelPanel.switchesLauncher(agent, switching))
    }

    // #8143: Paseo calls every provider but Claude Code and Codex "paseo"; each is an engine of its own, named and marked as
    // itself: the panel never says "paseo", and moving to another provider or to Claude Code needs a new conversation.
    @Test fun eachOfPaseosOtherProvidersIsItsOwnEngine() {
        val caps = SessionCapabilities(read = true, send = true, interrupt = true, approve = true, modes = false, model = true)
        val grok = agent.copy(agent = "paseo", agentLabelHint = "My Grok", launcher = "grok", model = "grok-5", effort = null,
            sourceKind = "runtime", spaceKind = "paseo", paneId = null, capabilities = caps)
        val paseo = listOf(AgentLauncher("claude"), AgentLauncher("grok", agentType = "paseo"), AgentLauncher("kimi", agentType = "paseo"),
            AgentLauncher("codex", agentType = "codex"))
        val models = mapOf("grok" to LauncherModels("paseo", listOf(AgentModel("grok-5", "Grok 5", isDefault = true, efforts = listOf("low", "high")))),
            "kimi" to LauncherModels("paseo", listOf(AgentModel("kimi-k3", "Kimi K3"))))
        assertEquals("grok", AgentModelPanel.engine(grok))
        assertEquals(listOf("claude", "grok", "kimi", "codex"), paseo.map { AgentModelPanel.launcherEngine(it.name, it.agentType) })
        val panel = AgentModelPanel.panel(grok, paseo, { ModelList(read = true, list = models[it]) }, switching)
        assertEquals(listOf("claude", "grok", "kimi", "codex"), panel.providers.map { it.engine })
        assertNull(panel.providers.first { it.id == "grok" }.unavailable)
        assertEquals(PanelReason.OtherEngine("grok", "claude"), panel.providers.first { it.id == "claude" }.unavailable)
        assertEquals(PanelReason.OtherEngine("grok", "kimi"), panel.providers.first { it.id == "kimi" }.unavailable)
        assertEquals(listOf("low", "high"), panel.providers.first { it.id == "grok" }.models?.single()?.efforts)
        assertEquals(PillSetup("grok", "grok", "Grok 5", null), AgentModelPanel.pill(grok, ModelList(read = true, list = models["grok"]), paseo).setup)
        // Its own models and their efforts switch at once.
        assertEquals(listOf(ModeStep.Effort("high")), AgentModelPanel.pickPlan(grok, PanelConfig("grok", "grok-5", "high"), { models[it] }, switching))
        assertNull(AgentModelPanel.pickPlan(grok, PanelConfig("kimi", "kimi-k3"), { models[it] }, switching))
        // What the words call them: its own by its label, the others by their launcher's; Claude Code and Codex keep theirs.
        assertEquals(mapOf("grok" to "My Grok", "kimi" to "kimi"), AgentModelPanel.engineNames(grok, paseo))
        assertEquals(mapOf("grok" to "grok", "kimi" to "kimi"), AgentModelPanel.engineNames(agent, paseo))
        // A row with no launcher at all stays the catch-all, never Claude Code.
        assertEquals("paseo", AgentModelPanel.engine(grok.copy(launcher = null)))
    }

    @Test fun aCodexThreadKeepsItsModel() {
        val codex = agent.copy(agent = "codex", launcher = "cx", model = "gpt-5.5", efforts = listOf("low", "medium", "high"))
        val panel = AgentModelPanel.panel(codex, launchers, ::read, switching)
        assertEquals(PanelReason.ModelFixed("codex"), panel.providers.first { it.id == "cx" }.unavailable)
        assertEquals("its own levels", listOf("low", "medium", "high"), panel.providers.first { it.id == "cx" }.models?.single()?.efforts)
        assertTrue(panel.state.recommended.isEmpty())
    }

    @Test fun thePillNamesWhatRuns() {
        assertEquals(PillView(PillSetup("claude", "example", "Opus 5.5", "high")), AgentModelPanel.pill(agent, read("example"), launchers))
        // before the list: a short form of the id
        assertEquals("Opus 5.5", AgentModelPanel.pill(agent, ModelList(loading = true), null).setup.model)
        val unknown = agent.copy(model = null)
        assertTrue(AgentModelPanel.pill(unknown, ModelList(loading = true), null).loading)
        assertTrue(AgentModelPanel.pill(unknown, ModelList(error = "offline"), null).failed)
    }

    @Test fun aModelTheListLacksStaysListed() {
        val odd = agent.copy(model = "vendor/glm-5.1")
        val own = AgentModelPanel.panel(odd, launchers, ::read, emptySet()).providers.first()
        assertEquals("vendor/glm-5.1", own.models?.last()?.id)
        // while its list is read, what runs is there already
        val reading = AgentModelPanel.panel(agent, launchers, { ModelList(loading = true) }, emptySet()).providers.first()
        assertEquals(listOf("claude-opus-5-5"), reading.models?.map { it.id })
        assertTrue(reading.loading)
    }

    @Test fun aSavedAliasSelectsTheFoldedRowAndSendsNoSecondSwitch() {
        val folded = AgentModel("claude-opus-5-5", "Opus 5.5", aliases = listOf("opus", "fable"), efforts = listOf("low", "high"))
        val own = LauncherModels("claude", listOf(folded, AgentModel("sonnet", "Sonnet 4.5")))
        val saved = agent.copy(model = "opus")
        val panel = AgentModelPanel.panel(saved, launchers, { name -> if (name == "example") ModelList(read = true, list = own) else read(name) }, emptySet())
        assertEquals(PanelConfig("example", "claude-opus-5-5", "high"), panel.state.current)
        assertEquals(listOf("claude-opus-5-5", "sonnet"), panel.providers.first().models?.map { it.id })
        assertEquals(emptyList<ModeStep>(), AgentModelPanel.pickPlan(saved,
            PanelConfig("example", "claude-opus-5-5", "high"), { if (it == "example") own else lists[it] }, emptySet()))
        assertEquals("Opus 5.5", AgentModelPanel.pill(saved, ModelList(read = true, list = own), launchers).setup.model)

        val waiting = saved.copy(pendingSwitch = PendingSwitch("work", "fable"))
        assertEquals("Opus 5.5", AgentModelPanel.pendingPill(waiting, { ModelList(read = true, list = own) }, launchers, "Default")?.model)
    }

    @Test fun switchRefusalsAreTheSwitches() {
        assertTrue(AgentModelPanel.switchRefused(409, "switch_failed"))
        assertFalse(AgentModelPanel.switchRefused(409, "input_draft"))
        assertFalse(AgentModelPanel.switchRefused(400, "switch_stale"))
    }

    @Test fun liveAgentSpeedAdvertisesTiersAndOmitsStandardOrOlderHub() {
        val tiers = listOf(
            persona.core.contracts.ServiceTier("default", "Standard"),
            persona.core.contracts.ServiceTier("priority", "Fast"),
            persona.core.contracts.ServiceTier("ultrafast", "Ultrafast"),
        )
        val codex = agent.copy(
            agent = "codex",
            sourceKind = "codex_app_server",
            launcher = "cx",
            model = "gpt-5.5",
            effort = "high",
            efforts = listOf("low", "medium", "high"),
            capabilities = SessionCapabilities(read = true, send = true),
            serviceTiers = tiers,
        )
        val panel = AgentModelPanel.panel(codex, launchers, ::read, emptySet())
        val cxModel = panel.providers.first { it.id == "cx" }.models!!.single()
        assertEquals(listOf("standard", "fast", "ultrafast"), cxModel.speeds.map { it.id })
        assertNull("pill hides speed at standard/unreported", AgentModelPanel.pill(codex, read("cx"), launchers).setup.speed)
        assertEquals("fast", AgentModelPanel.pill(codex.copy(serviceTier = "priority"), read("cx"), launchers).setup.speed)
        assertEquals("ultrafast", AgentModelPanel.pill(codex.copy(serviceTier = "ultrafast"), read("cx"), launchers).setup.speed)

        // Default standard is omitted; switching speed sends standalone ModeStep.Speed.
        assertEquals(emptyList<ModeStep>(), AgentModelPanel.pickPlan(codex, PanelConfig("cx", "gpt-5.5", "high", speed = "standard"), { lists[it] }, emptySet()))
        assertEquals(listOf(ModeStep.Speed("priority")), AgentModelPanel.pickPlan(codex, PanelConfig("cx", "gpt-5.5", "high", speed = "fast"), { lists[it] }, emptySet()))
        assertEquals(listOf(ModeStep.Speed("default")), AgentModelPanel.pickPlan(codex.copy(serviceTier = "priority"), PanelConfig("cx", "gpt-5.5", "high", speed = "standard"), { lists[it] }, emptySet()))

        // Older hub (no service_tiers): no speeds offered, no speed step emitted.
        val oldCodex = codex.copy(serviceTiers = emptyList())
        assertTrue(AgentModelPanel.panel(oldCodex, launchers, ::read, emptySet()).providers.first { it.id == "cx" }.models!!.single().speeds.isEmpty())
        assertEquals(emptyList<ModeStep>(), AgentModelPanel.pickPlan(oldCodex, PanelConfig("cx", "gpt-5.5", "high", speed = "fast"), { lists[it] }, emptySet()))
    }

    @Test fun terminalAgyResolvesAgyLauncherAndSupportsLiveModelAndEffortSwitching() {
        val agyCatalog = LauncherModels("agy", listOf(
            AgentModel("gemini-4-neon", "Gemini 4 Neon", isDefault = true, efforts = listOf("low", "medium", "high")),
            AgentModel("gemini-4-flash", "Gemini 4 Flash", efforts = listOf("low", "high")),
        ))
        val agyLaunchers = launchers + AgentLauncher("agy", agentType = "agy", displayName = "Antigravity CLI")
        val agyTerminal = Session(
            machineId = "box",
            sessionId = "s-agy-term",
            agent = "agy",
            status = "idle",
            state = "idle",
            paneId = "herdr:w1:p1",
            model = "gemini-4-neon",
            effort = "high",
            efforts = listOf("low", "medium", "high"),
            capabilities = SessionCapabilities(read = true, send = true, modes = false, model = true),
        )
        assertEquals("agy", AgentModelPanel.launcher(agyTerminal))
        assertNull("terminal agy uses default local CLI host", AgentModelPanel.modelHost(agyTerminal))
        assertEquals("agy", AgentModelPanel.modelHost(agyTerminal.copy(sourceKind = "runtime", sourceInstanceId = "agy")))
        assertTrue(AgentModelPanel.canSwitchModel(agyTerminal))
        assertEquals(true to true, AgentModelPanel.switches(agyTerminal))
        assertNull("background-waiting terminal agy is not busy (#14889)", AgentModelPanel.busy(agyTerminal.copy(status = "working", state = "working", backgroundWorking = true, backgroundWaiting = true)))
        assertEquals(PanelReason.Busy, AgentModelPanel.busy(agyTerminal.copy(status = "working", state = "working")))
        assertEquals(PanelReason.Busy, AgentModelPanel.busy(agyTerminal.copy(status = "blocked", state = "needs_you")))
        assertFalse(AgentModelPanel.canSwitchModel(agyTerminal.copy(status = "offline", state = "offline")))
        assertFalse(AgentModelPanel.canSwitchModel(agyTerminal.copy(capabilities = agyTerminal.capabilities!!.copy(model = false))))

        val listFor = { name: String -> if (name == "agy") agyCatalog else lists[name] }
        val panel = AgentModelPanel.panel(agyTerminal, agyLaunchers, { name -> ModelList(read = true, list = listFor(name)) }, emptySet())
        val agyProvider = panel.providers.first { it.id == "agy" }
        assertNull(agyProvider.unavailable)
        assertEquals(listOf("low", "medium", "high"), agyProvider.models!!.first().efforts)
        assertEquals(
            listOf(ModeStep.Model("gemini-4-flash"), ModeStep.Effort("low")),
            AgentModelPanel.pickPlan(agyTerminal, PanelConfig("agy", "gemini-4-flash", "low"), listFor, emptySet()),
        )
    }

    @Test fun backgroundWaitingWithoutBackgroundWorkingAllowsModelEffortAndSpeedSwitching() {
        val tiers = listOf(
            ServiceTier("default", "Standard"),
            ServiceTier("priority", "Fast"),
        )
        val agyCatalog = LauncherModels("agy", listOf(
            AgentModel("gemini-4-neon", "Gemini 4 Neon", isDefault = true, efforts = listOf("low", "high"), serviceTiers = tiers),
            AgentModel("gemini-4-flash", "Gemini 4 Flash", efforts = listOf("low", "high"), serviceTiers = tiers),
        ))
        val agyLaunchers = launchers + AgentLauncher("agy", agentType = "agy", displayName = "Antigravity CLI")
        val listFor = { name: String -> if (name == "agy") agyCatalog else lists[name] }

        // Node/runtime row shape: background_waiting=true with background_working omitted (null).
        val waitingWithoutFlag = Session(
            machineId = "box",
            sessionId = "s-bg-wait",
            agent = "agy",
            status = "working",
            state = "working",
            backgroundWorking = null,
            backgroundWaiting = true,
            paneId = "herdr:w1:p2",
            model = "gemini-4-neon",
            effort = "high",
            efforts = listOf("low", "high"),
            serviceTiers = tiers,
            capabilities = SessionCapabilities(read = true, send = true, modes = false, model = true),
        )
        assertNull("background_waiting without background_working is not busy", AgentModelPanel.busy(waitingWithoutFlag))
        assertNull(
            "panel state clears busy for background-waiting row",
            AgentModelPanel.panel(waitingWithoutFlag, agyLaunchers, { ModelList(read = true, list = listFor(it)) }, emptySet()).state.busy,
        )
        assertEquals(
            listOf(ModeStep.Model("gemini-4-flash"), ModeStep.Effort("low")),
            AgentModelPanel.pickPlan(waitingWithoutFlag, PanelConfig("agy", "gemini-4-flash", "low"), listFor, emptySet()),
        )
        assertEquals(
            listOf(ModeStep.Speed("priority")),
            AgentModelPanel.pickPlan(waitingWithoutFlag, PanelConfig("agy", "gemini-4-neon", "high", speed = "fast"), listFor, emptySet()),
        )

        // View-driven background waiting clears busy even when legacy booleans are absent.
        val viewWaiting = waitingWithoutFlag.copy(
            backgroundWaiting = false,
            view = AgentView(phase = AgentPhase.Working, reason = ReasonBackground(waiting = true), rank = 22),
        )
        assertNull("view reason background(waiting=true) is not busy", AgentModelPanel.busy(viewWaiting))

        // Active non-waiting background work, foreground turn view, explicit background_working=false, and needs_you remain busy.
        assertEquals(
            PanelReason.Busy,
            AgentModelPanel.busy(waitingWithoutFlag.copy(backgroundWorking = true, backgroundWaiting = false)),
        )
        assertEquals(
            PanelReason.Busy,
            AgentModelPanel.busy(waitingWithoutFlag.copy(backgroundWorking = false, backgroundWaiting = true)),
        )
        assertEquals(
            PanelReason.Busy,
            AgentModelPanel.busy(viewWaiting.copy(view = AgentView(phase = AgentPhase.Working, reason = ReasonBackground(waiting = null), rank = 21))),
        )
        assertEquals(
            PanelReason.Busy,
            AgentModelPanel.busy(waitingWithoutFlag.copy(view = AgentView(phase = AgentPhase.Working, reason = ReasonTurn(), rank = 20))),
        )
        assertEquals(
            PanelReason.Busy,
            AgentModelPanel.busy(waitingWithoutFlag.copy(status = "blocked", state = "needs_you")),
        )
    }

    @Test fun stoppedClaudeTerminalSessionAllowsModelAndEffortForNextStartWithoutLauncherSwitch() {
        val stopped = agent.copy(
            status = "offline",
            state = "offline",
            capabilities = SessionCapabilities(read = true, terminal = true),
        )
        assertTrue(AgentModelPanel.canSwitchModel(stopped))
        assertEquals(true to true, AgentModelPanel.switches(stopped))
        assertFalse(AgentModelPanel.switchesLauncher(stopped, switching))
        assertFalse(AgentModelPanel.switchesEngine(stopped, setOf(AgentModelPanel.ENGINE_SWITCH)))

        val panel = AgentModelPanel.panel(stopped, launchers, ::read, switching)
        assertEquals(PanelNote.NextStart, panel.state.note)
        assertNull(panel.providers.first { it.id == "example" }.unavailable)
        assertEquals(PanelReason.OtherProvider, panel.providers.first { it.id == "work" }.unavailable)
        assertEquals(
            listOf(ModeStep.Model("sonnet"), ModeStep.Effort("low")),
            AgentModelPanel.pickPlan(stopped, PanelConfig("example", "sonnet", "low"), { lists[it] }, switching),
        )
        assertNull(AgentModelPanel.pickPlan(stopped, PanelConfig("work", "glm-5.3"), { lists[it] }, switching))

        // Partial and full capability refusals are honored.
        val noModel = stopped.copy(capabilities = SessionCapabilities(read = true, terminal = true, model = false))
        assertFalse(AgentModelPanel.canSwitchModel(noModel))
        assertEquals(false to true, AgentModelPanel.switches(noModel))
        val noModes = stopped.copy(capabilities = SessionCapabilities(read = true, terminal = true, modes = false))
        assertEquals(true to false, AgentModelPanel.switches(noModes))
        val neither = stopped.copy(capabilities = SessionCapabilities(read = true, terminal = true, modes = false, model = false))
        assertEquals(false to false, AgentModelPanel.switches(neither))

        // Non-Claude, desktop, sourced, assistant, and archived stopped sessions remain non-editable.
        val blocked = listOf(
            stopped.copy(agent = "codex", sourceKind = "codex_history"),
            stopped.copy(agent = "codex"),
            stopped.copy(agentSurface = "desktop"),
            stopped.copy(sourceKind = "runtime"),
            stopped.copy(assistant = true),
            stopped.copy(archived = true),
        )
        for (other in blocked) {
            assertFalse("expected canSwitchModel=false for $other", AgentModelPanel.canSwitchModel(other))
            assertEquals(false to false, AgentModelPanel.switches(other))
        }
    }

    @Test fun driverDescriptorControlsEngineEffortsAndTypedModelWithoutDefaultingUnknownToClaude() {
        val futureDriver = DriverDescriptorWire(
            family = DriverFamily.Unknown("future-driver"),
            runtimeId = "rt-future",
            displayName = "Future Agent",
            aliases = listOf("future-cli"),
            effortLevels = listOf(DriverEffortLevel.Low, DriverEffortLevel.High, DriverEffortLevel.Unknown("turbo")),
            runtime = DriverRuntimeWire(managed = true),
            behaviors = DriverBehaviorsWire(modelCatalog = true),
        )
        val futureSession = Session(
            machineId = "m1", sessionId = "s-future", agent = null, launcher = "future-cli",
            model = "future-1", status = "idle", state = "idle", sourceKind = "runtime",
            capabilities = SessionCapabilities(read = true, send = true, model = true),
            driver = futureDriver,
        )
        assertEquals("rt-future", AgentModelPanel.engine(futureSession))
        assertTrue(AgentModelPanel.typedModelOffered("rt-future", null, futureDriver))
        assertFalse(AgentModelPanel.typedModelOffered("rt-future", null, futureDriver.copy(runtime = DriverRuntimeWire(managed = false))))
        assertFalse(AgentModelPanel.typedModelOffered("traex", null, BuiltinDrivers.Traex))

        val futureLaunchers = listOf(AgentLauncher("future-cli", agentType = "future-driver", driver = futureDriver))
        val panel = AgentModelPanel.panel(futureSession, futureLaunchers, { ModelList(read = true, list = null) }, emptySet())
        val provider = panel.providers.single()
        assertEquals("rt-future", provider.engine)
        assertEquals("Future Agent", provider.name)
        assertTrue(provider.typable)
        // Unknown effort token "turbo" is filtered out; known descriptor efforts survive.
        assertEquals(listOf("low", "high"), provider.models?.single()?.efforts)
    }

    // #33387 review P2: a shared descriptor runtime_id such as "paseo" must not collapse distinct Paseo providers
    // (grok, kimi) into one engine; each stays keyed by its launcher id so cross-provider switches keep the engine flow.
    @Test fun paseoProvidersKeepPerProviderEngineEvenWithSharedDescriptorRuntimeId() {
        val paseoRuntime = DriverDescriptorWire(
            family = DriverFamily.Unknown("paseo-provider"),
            runtimeId = "paseo",
            displayName = "Paseo",
        )
        val grok = Session(
            machineId = "m1", sessionId = "grok-1", agent = "paseo", launcher = "grok",
            agentLabelHint = "My Grok", status = "idle", state = "idle", sourceKind = "runtime",
            capabilities = SessionCapabilities(read = true, send = true), driver = paseoRuntime,
        )
        val kimi = grok.copy(sessionId = "kimi-1", launcher = "kimi", agentLabelHint = "Kimi")

        assertEquals("grok", AgentModelPanel.engine(grok))
        assertEquals("kimi", AgentModelPanel.engine(kimi))
        assertNotEquals(AgentModelPanel.engine(grok), AgentModelPanel.engine(kimi))
        assertEquals("grok", AgentModelPanel.launcherEngine("grok", "paseo", paseoRuntime))
        assertEquals("kimi", AgentModelPanel.launcherEngine("kimi", "paseo", paseoRuntime))

        // The panel groups the two providers under distinct engines despite the shared runtime id.
        val launchers = listOf(
            AgentLauncher("grok", agentType = "paseo", driver = paseoRuntime),
            AgentLauncher("kimi", agentType = "paseo", driver = paseoRuntime),
        )
        val panel = AgentModelPanel.panel(
            grok, launchers,
            { ModelList(read = true, list = LauncherModels("paseo", listOf(AgentModel("grok-5", "Grok 5")))) },
            emptySet(),
        )
        assertEquals(listOf("grok", "kimi"), panel.providers.map { it.engine })
    }
}
