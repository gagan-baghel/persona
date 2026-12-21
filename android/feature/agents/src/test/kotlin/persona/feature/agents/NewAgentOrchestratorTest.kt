package persona.feature.agents

import androidx.lifecycle.viewModelScope
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.resetMain
import kotlinx.coroutines.test.runTest
import kotlinx.coroutines.test.setMain
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.api.AgentCreationService
import persona.core.contracts.api.AgentDirectories
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.AgentModel
import persona.core.contracts.api.AgentStartRequest
import persona.core.contracts.api.AgentStartResult
import persona.core.contracts.api.AssistantLaunchers
import persona.core.contracts.api.LauncherModels
import persona.core.contracts.api.LocalCLIDefault
import persona.core.contracts.api.ModelBinding
import persona.core.contracts.api.ModelProvider
import persona.core.contracts.api.ModelPurpose
import persona.core.contracts.api.ModelPurposeDetail
import persona.core.contracts.api.OrchestratorConfig
import persona.core.contracts.api.OrchestratorSpec
import persona.core.contracts.api.PickerTier

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
@OptIn(kotlinx.coroutines.ExperimentalCoroutinesApi::class)
class NewAgentOrchestratorTest {
    private val machines = MutableStateFlow(listOf(Machine("m1", online = true)))
    private val agyModels = LauncherModels(
        agent = "agy",
        models = listOf(
            AgentModel(id = "gemini-4-neon", name = "Gemini 4 Neon", isDefault = true, efforts = listOf("low", "high")),
            AgentModel(
                id = "gemini-pro-orchestrator",
                name = "Gemini Pro Orchestrator",
                orchestrator = OrchestratorSpec(defaultPlanner = "gemini-4-neon-high", defaultExecutor = "claude-4"),
            ),
            AgentModel(id = "claude-4", name = "Claude 4"),
        ),
        localDefault = LocalCLIDefault(
            model = "gemini-4-neon",
            orchestrator = OrchestratorConfig(planner = "claude-4"),
        ),
    )

    private fun test(block: suspend TestScope.() -> Unit) = runTest {
        Dispatchers.setMain(StandardTestDispatcher(testScheduler))
        try {
            block()
        } finally {
            Dispatchers.resetMain()
        }
    }

    @Test fun orchestratorSelectionClearsEffortBlocksRecursiveRolesAndSendsRoles() = test {
        val service = FakeService()
        val store = FakeStore()
        val form = NewAgentViewModel(service, store, machines)
        try {
            advanceUntilIdle()
            form.selection(form.state.value.selection.copy(launcher = "agy-work", effort = "high"))
            advanceUntilIdle()
            assertFalse(form.state.value.isOrchestratorActive)

            form.pickModel("gemini-pro-orchestrator")
            assertTrue(form.state.value.isOrchestratorActive)
            assertNull(form.state.value.sentEffort)
            assertEquals(
                OrchestratorConfig(planner = "gemini-4-neon-high", executor = "claude-4"),
                form.state.value.orchestratorDefaults,
            )

            // Recursive planner blocks Start
            form.orchestrator(OrchestratorConfig(planner = "gemini-pro-orchestrator"))
            assertTrue(form.state.value.orchestratorProblem)
            assertFalse(startable(form.state.value, machines.value))
            form.submit()
            advanceUntilIdle()
            assertEquals(0, service.starts)

            // Valid planner: switching to non-Orchestrator concrete default pins that model and clears stale orchestrator
            form.orchestrator(OrchestratorConfig(planner = "claude-4"))
            assertEquals(OrchestratorConfig(planner = "claude-4"), form.state.value.orchestrator)
            form.pickModel("gemini-4-neon")
            assertEquals("gemini-4-neon", form.state.value.model)
            assertEquals("gemini-4-neon", form.state.value.sentModel)
            assertFalse(form.state.value.isOrchestratorActive)
            assertNull(form.state.value.orchestrator)
            // Clearing back to follow-default keeps non-Orchestrator default with null sentModel
            form.pickModel("")
            assertEquals("", form.state.value.model)
            assertNull(form.state.value.sentModel)
            assertFalse(form.state.value.isOrchestratorActive)

            // Switching back to Orchestrator starts with orchestrator roles and no effort
            form.pickModel("gemini-pro-orchestrator")
            form.orchestrator(OrchestratorConfig(planner = "claude-4"))
            form.prompt("hello")
            assertFalse(form.state.value.orchestratorProblem)
            assertTrue(startable(form.state.value, machines.value))
            form.submit()
            advanceUntilIdle()
            val req = requireNotNull(service.request)
            assertEquals("gemini-pro-orchestrator", req.model)
            assertNull(req.effort)
            assertEquals(OrchestratorConfig(planner = "claude-4"), req.orchestrator)
        } finally {
            form.viewModelScope.cancel()
        }
    }

    @Test fun tierAppliesOrchestratorAndSuppressesEffortAndSwitchingToClaudeClearsIt() = test {
        val service = FakeService()
        val store = FakeStore()
        val form = NewAgentViewModel(service, store, machines)
        try {
            advanceUntilIdle()
            form.pickTier(service.tiers.first())
            advanceUntilIdle()
            assertTrue(form.state.value.isOrchestratorActive)
            assertEquals(OrchestratorConfig(planner = "claude-4"), form.state.value.orchestrator)
            assertNull(form.state.value.sentEffort)

            form.selection(form.state.value.selection.copy(launcher = "claude"))
            advanceUntilIdle()
            assertFalse(form.state.value.isOrchestratorActive)
            assertNull(form.state.value.orchestrator)
        } finally {
            form.viewModelScope.cancel()
        }
    }

    private class FakeStore : AgentCreationStore {
        var operation: AgentStartOperation? = null
        override suspend fun recentSetups(scope: String) = emptyList<RecentSetup>()
        override suspend fun lastMachine(scope: String) = "m1"
        override suspend fun defaults(scope: String, machine: String) = AgentDefaults(cwd = "/code")
        override suspend fun saveDefaults(scope: String, machine: String, defaults: AgentDefaults) = Unit
        override suspend fun pending(scope: String) = operation
        override suspend fun pending(scope: String, value: AgentStartOperation?) {
            operation = value
        }
    }

    private inner class FakeService : AgentCreationService {
        override val scope = "hub/pairing"
        var starts = 0
        var request: AgentStartRequest? = null
        val tiers = listOf(
            PickerTier(
                name = "orch",
                launcher = "agy-work",
                model = "gemini-pro-orchestrator",
                effort = "high",
                orchestrator = OrchestratorConfig(planner = "claude-4"),
            ),
        )
        private val purpose = ModelPurposeDetail(
            purpose = ModelPurpose(
                id = "agent.new",
                kind = "launcher",
                effective = ModelBinding(provider = "launcher.claude"),
            ),
            providers = listOf(
                ModelProvider("launcher.claude", "Claude", kind = "launcher", agent = "claude"),
                ModelProvider("launcher.agy-work", "Antigravity Work", kind = "launcher", agent = "agy"),
            ),
        )

        override suspend fun launchers(machineId: String) = listOf(
            AgentLauncher("claude", agentType = "claude"),
            AgentLauncher("agy-work", agentType = "agy"),
        )
        override suspend fun launcherList(machineId: String) = AssistantLaunchers(launchers(machineId), tiers = tiers)
        override suspend fun directories(machineId: String, path: String) = AgentDirectories("/code")
        override suspend fun start(request: AgentStartRequest, operationId: String): AgentStartResult {
            starts++
            this.request = request
            return AgentStartResult.Created(Session(machineId = request.machineId, sessionId = "s1"))
        }
        override suspend fun operation(operationId: String) = AgentStartResult.Unknown
        override suspend fun newAgentModel() = purpose
        override suspend fun launcherModels(machineId: String, launcher: String, refresh: Boolean): LauncherModels? =
            if (launcher == "agy-work") agyModels else LauncherModels(agent = "claude")
    }
}
