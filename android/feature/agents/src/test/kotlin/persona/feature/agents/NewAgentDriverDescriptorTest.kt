package persona.feature.agents

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.BuiltinDrivers
import persona.core.contracts.DriverBehaviorsWire
import persona.core.contracts.DriverDescriptorWire
import persona.core.contracts.DriverEffortLevel
import persona.core.contracts.DriverFamily
import persona.core.contracts.DriverPermissionMode
import persona.core.contracts.PaseoAgent
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.AgentModel
import persona.core.contracts.api.LauncherModels

/**
 * Verifies descriptor-first behavior on [NewAgentState] and [launcherAgentLine] across three states:
 * descriptor present (built-in and unknown), descriptor absent (legacy fallback), and unknown enum tokens.
 */
class NewAgentDriverDescriptorTest {
    @Test fun codexDescriptorDirectStartAppliesOnlyWhenLauncherOmitsPromptOptional() {
        // The family descriptor's first_message_direct_start=true is a default for launchers that do not advertise
        // prompt_optional. The default is now null (absent), so the descriptor still removes the prompt requirement.
        val codexWithDirectStart = AgentLauncher(
            name = "codex",
            agentType = "codex",
            driver = BuiltinDrivers.Codex,
        )
        val state = NewAgentState(
            initialized = true,
            machineId = "m1",
            selection = AgentDefaults("/work", "codex"),
            launchers = listOf(codexWithDirectStart),
        )
        assertFalse(state.promptRequired)
        assertFalse(state.claudeModes)
        assertFalse(state.takesAttachments)

        // Explicit first_message_direct_start=false requires a first message even when prompt_optional is absent.
        val strictCodex = codexWithDirectStart.copy(
            driver = BuiltinDrivers.Codex.copy(behaviors = DriverBehaviorsWire(firstMessageDirectStart = false)),
        )
        assertTrue(state.copy(launchers = listOf(strictCodex)).promptRequired)

        // Legacy Codex without descriptor still requires prompt when promptOptional is absent/false.
        val legacyCodex = AgentLauncher(name = "codex", agentType = "codex", driver = null)
        assertTrue(state.copy(launchers = listOf(legacyCodex)).promptRequired)
    }

    // #33387 review P1: an explicit per-launcher prompt_optional=false (e.g. codex-app) is authoritative and must
    // not be flipped to direct start by the Codex family descriptor's behaviors.first_message_direct_start=true.
    @Test fun explicitPromptOptionalFalseWinsOverCodexDescriptorDirectStart() {
        val codexAppLike = AgentLauncher(
            name = "codex-app",
            agentType = "codex",
            source = "codex_app",
            promptOptional = false,
            driver = BuiltinDrivers.Codex,
        )
        val state = NewAgentState(
            initialized = true,
            machineId = "m1",
            selection = AgentDefaults("/work", "codex-app"),
            launchers = listOf(codexAppLike),
        )
        assertTrue(state.promptRequired)
        // The same explicit false also wins when the descriptor is strict; the requirement never disappears.
        val strict = codexAppLike.copy(
            driver = BuiltinDrivers.Codex.copy(behaviors = DriverBehaviorsWire(firstMessageDirectStart = false)),
        )
        assertTrue(state.copy(launchers = listOf(strict)).promptRequired)

        // Explicit prompt_optional=true still removes the requirement regardless of the descriptor.
        val optional = codexAppLike.copy(promptOptional = true)
        assertFalse(state.copy(launchers = listOf(optional)).promptRequired)
    }

    // #33387 review P2: a Paseo provider keeps the after-start first message and attachments even when its
    // provider-specific descriptor family is unknown / not Claude.
    @Test fun paseoProviderKeepsAfterStartFirstMessageWithProviderDescriptor() {
        val grokDescriptor = DriverDescriptorWire(
            family = DriverFamily.Unknown("grok"),
            runtimeId = "paseo",
            displayName = "Grok Brand",
        )
        val grok = AgentLauncher(name = "grok", agentType = PaseoAgent, driver = grokDescriptor)
        val state = NewAgentState(
            initialized = true,
            machineId = "m1",
            selection = AgentDefaults("/work", "grok"),
            launchers = listOf(grok),
        )
        assertTrue(state.firstMessageAfterStart)
        assertTrue(state.takesAttachments)

        // A provider-specific known family that is not Claude must not disable the delivery either.
        val trae = AgentLauncher(name = "trae", agentType = PaseoAgent, driver = BuiltinDrivers.Traex)
        assertTrue(state.copy(launchers = listOf(trae)).firstMessageAfterStart)
    }

    @Test fun traexDescriptorRefusesStartPermissionModesAndOffersListedEfforts() {
        val traex = AgentLauncher(name = "traex", agentType = "traex", driver = BuiltinDrivers.Traex)
        val models = LauncherModels(
            agent = "traex",
            models = listOf(AgentModel("gpt-5", "GPT-5", isDefault = true, efforts = listOf("low", "high"))),
        )
        val state = NewAgentState(
            initialized = true,
            machineId = "m1",
            selection = AgentDefaults("/work", "traex"),
            launchers = listOf(traex),
            models = NewAgentModels(machineId = "m1", launcher = "traex", list = models),
        )
        assertNull(state.providerModes)
        assertFalse(state.claudeModes)
        assertFalse(state.promptRequired)
        assertTrue(state.listedEffortControl)
        assertEquals(listOf("low", "high"), state.providerEfforts)
        assertEquals("TRAE CLI", launcherAgentLine(traex))
    }

    @Test fun unknownDriverDegradesSafelyAndNeverMisclassifiesAsClaude() {
        val futureDescriptor = DriverDescriptorWire(
            family = DriverFamily.Unknown("future-driver"),
            displayName = "Future Agent",
            permissionModes = listOf(
                DriverPermissionMode.Default,
                DriverPermissionMode.BypassPermissions,
                DriverPermissionMode.Unknown("future-mode"),
            ),
            effortLevels = listOf(
                DriverEffortLevel.Low,
                DriverEffortLevel.High,
                DriverEffortLevel.Unknown("quantum"),
            ),
        )
        val futureLauncher = AgentLauncher(
            name = "future-driver",
            agentType = "claude", // Even a stale default agentType is overridden by the descriptor.
            driver = futureDescriptor,
        )
        val models = LauncherModels(
            agent = "future-driver",
            models = listOf(AgentModel("f-1", "Future 1", isDefault = true, efforts = listOf("low", "high"))),
        )
        val state = NewAgentState(
            initialized = true,
            machineId = "m1",
            selection = AgentDefaults("/work", "future-driver"),
            launchers = listOf(futureLauncher),
            models = NewAgentModels(machineId = "m1", launcher = "future-driver", list = models),
        )
        assertEquals("future-driver", state.agentType)
        assertFalse(state.claudeModes)
        assertFalse(state.takesAttachments)
        assertFalse(state.promptRequired)
        // Unknown permission token filtered out; known modes surfaced via providerModes.
        assertEquals(listOf("default", "bypassPermissions"), state.providerModes)
        assertEquals(listOf("low", "high"), state.providerEfforts)
        assertEquals("Future Agent", launcherAgentLine(futureLauncher))
        assertEquals("Future Agent", state.modelLauncherTitle)
    }
}
