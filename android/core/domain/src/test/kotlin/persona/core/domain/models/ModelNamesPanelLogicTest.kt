package persona.core.domain.models

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.ModelPick
import persona.core.contracts.Session
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.AgentModel
import persona.core.contracts.api.AssistantLaunchers
import persona.core.contracts.api.LauncherDefault
import persona.core.contracts.api.LauncherModels

/**
 * Tests for #26575 / #27373 model pill/panel rules:
 * - requested_model / model_pick precedence over gateway echo Session.model
 * - empty requested_model resolving to launcher default entry
 * - "auto" never treated as an effort level
 * - running chat effort preservation and effortNotKept detection
 */
class ModelNamesPanelLogicTest {
    private val gatewayModels = LauncherModels(
        agent = "claude",
        models = listOf(
            AgentModel("default", "Default (recommended)", resolved = "seed-ultrafast[1m]", isDefault = true),
            AgentModel("seed-ultrafast[1m]", "seed-ultrafast[1m]", description = "From gateway", efforts = listOf("low", "high", "max")),
            AgentModel("seed-lite", "seed-lite", description = "From gateway", efforts = listOf("low", "medium")),
            AgentModel("glm-5.3", "glm-5.3", description = "From gateway", efforts = emptyList()),
        ),
    )

    @Test fun agentPillShowsRequestedModelNotGatewayEchoAndStripsAutoEffort() {
        val session = Session(
            machineId = "m1",
            sessionId = "s1",
            agent = "claude",
            launcher = "gw",
            model = "passthrough/internal/weird-echo-20261128",
            requestedModel = "seed-ultrafast[1m]",
            effort = "auto",
            status = "idle",
            state = "idle",
        )
        val launchers = listOf(AgentLauncher("gw", displayName = "Gateway"))
        val pill = AgentModelPanel.pill(session, ModelList(read = true, list = gatewayModels), launchers)
        assertEquals("Seed Ultrafast", pill.setup.model)
        assertNull("auto effort must not be shown", pill.setup.effort)

        // Empty requested_model means launcher default: resolves to default entry's target model name.
        val defaultSession = session.copy(requestedModel = "")
        val defaultPill = AgentModelPanel.pill(defaultSession, ModelList(read = true, list = gatewayModels), launchers)
        assertEquals("Seed Ultrafast", defaultPill.setup.model)
    }

    @Test fun personaPillShowsPickOrRequestedModelNeverGatewayEcho() {
        val launchers = listOf(AgentLauncher("gw", displayName = "Gateway", assistant = true))
        val info = AssistantLaunchers(launchers = launchers, default = LauncherDefault(provider = "gw"))

        val session = Session(
            machineId = "m1",
            sessionId = "p1",
            assistant = true,
            agent = "claude",
            launcher = "gw",
            model = "passthrough/internal/rewritten-echo",
            requestedModel = "seed-lite",
            effort = "auto",
            status = "idle",
            state = "idle",
        )
        val chat = PersonaModelPanel.Chat(session, isMain = false, kept = true, followsDefault = false)
        val setup = PersonaModelPanel.setup(chat, info)
        val pill = PersonaModelPanel.pill(chat, setup, info, ModelList(read = true, list = gatewayModels))
        assertEquals("Seed Lite", pill.setup.model)
        assertNull(pill.setup.effort)

        // Explicit model_pick overrides requested_model on the pill.
        val pickedSession = session.copy(modelPick = ModelPick(launcher = "gw", model = "seed-ultrafast[1m]", effort = "high"))
        val pickedChat = PersonaModelPanel.Chat(pickedSession, isMain = false, kept = true, followsDefault = false)
        val pickedSetup = PersonaModelPanel.setup(pickedChat, info)
        val pickedPill = PersonaModelPanel.pill(pickedChat, pickedSetup, info, ModelList(read = true, list = gatewayModels))
        assertEquals("Seed Ultrafast", pickedPill.setup.model)
        assertEquals("high", pickedPill.setup.effort)

        // Empty requested_model resolves to the launcher's default entry, never the gateway echo.
        val defaultReqSession = session.copy(requestedModel = "")
        val defaultChat = PersonaModelPanel.Chat(defaultReqSession, isMain = false, kept = true, followsDefault = false)
        val defaultSetup = PersonaModelPanel.setup(defaultChat, info)
        val defaultPill = PersonaModelPanel.pill(defaultChat, defaultSetup, info, ModelList(read = true, list = gatewayModels))
        assertEquals("Seed Ultrafast", defaultPill.setup.model)
    }

    @Test fun runningSwitchPreservesSupportedEffortAndReportsUnsupportedEffort() {
        val provider = PanelProvider(
            id = "gw",
            name = "Gateway",
            engine = "claude",
            models = listOf(
                PanelModel("seed-ultrafast[1m]", "Seed Ultrafast", efforts = listOf("low", "high", "max")),
                PanelModel("seed-lite", "Seed Lite", efforts = listOf("low", "medium")),
                PanelModel("claude-opus-5-5", "Opus 5.5", efforts = listOf("low", "high", "max")),
            ),
        )
        val runningState = PanelState(
            current = PanelConfig("gw", "seed-ultrafast[1m]", effort = "max"),
            starting = false,
        )
        val opusSetup = ModelPanel.rowSetup(provider, provider.models!![2], runningState, null)
        assertEquals("max", opusSetup.effort)
        assertFalse(ModelPanel.effortNotKept(PanelRow("k1", PanelRow.Kind.Model, provider, provider.models[2], opusSetup), runningState))

        val liteSetup = ModelPanel.rowSetup(provider, provider.models[1], runningState, null)
        assertNull(liteSetup.effort)
        assertTrue(ModelPanel.effortNotKept(PanelRow("k2", PanelRow.Kind.Model, provider, provider.models[1], liteSetup), runningState))

        // On a starting (not-yet-running) chat, switching models never carries over effort or reports effortNotKept.
        val startingState = runningState.copy(starting = true)
        val startingOpus = ModelPanel.rowSetup(provider, provider.models[2], startingState, null)
        assertNull(startingOpus.effort)
        assertFalse(ModelPanel.effortNotKept(PanelRow("k3", PanelRow.Kind.Model, provider, provider.models[1], liteSetup), startingState))

        // "auto" is not an effort level, so switching away from "auto" never triggers effortNotKept.
        val autoState = PanelState(current = PanelConfig("gw", "seed-ultrafast[1m]", effort = "auto"), starting = false)
        assertFalse(ModelPanel.effortNotKept(PanelRow("k4", PanelRow.Kind.Model, provider, provider.models[1], liteSetup), autoState))

        // Config-level effortNotKept strictly gates on running && !starting.
        assertEquals("Seed Lite" to "max", ModelPanel.effortNotKept(liteSetup, listOf(provider), runningState, running = true))
        assertNull(ModelPanel.effortNotKept(liteSetup, listOf(provider), runningState, running = false))
        assertNull(ModelPanel.effortNotKept(liteSetup, listOf(provider), startingState, running = true))
        assertNull(ModelPanel.effortNotKept(opusSetup, listOf(provider), runningState, running = true))
        assertNull(ModelPanel.effortNotKept(PanelConfig("gw", "seed-ultrafast[1m]"), listOf(provider), runningState, running = true))
    }
}
