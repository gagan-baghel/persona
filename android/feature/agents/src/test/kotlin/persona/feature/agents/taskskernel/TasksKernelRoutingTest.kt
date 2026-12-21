package persona.feature.agents.taskskernel

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Todo
import persona.core.contracts.TodoAgent
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.CoreTasksAccess
import persona.core.contracts.api.CurrentAssistant
import persona.core.contracts.api.HubManager
import persona.core.contracts.api.ManagerRoster
import persona.core.contracts.api.PersonalTodosModule
import persona.core.navigation.CoreTaskDetailRoute
import persona.core.navigation.CoreTasksRoute
import persona.core.navigation.PersonalTodoDetailRoute
import persona.core.navigation.PersonalTodosRoute

class TasksKernelRoutingTest {
    private fun manager(
        id: String = ManagerRoster.ASSISTANT_MANAGER,
        online: Boolean = true,
        isDefault: Boolean = id == ManagerRoster.ASSISTANT_MANAGER,
        tasksContractsV1: Boolean? = true,
        tasksWriteRoutesV1: Boolean? = true,
        tasksSearchV1: Boolean? = true,
        moduleFeatures: Set<String>? = emptySet(),
    ) = HubManager(
        id = id,
        name = id,
        online = online,
        isDefault = isDefault,
        tasksContractsV1 = tasksContractsV1,
        tasksWriteRoutesV1 = tasksWriteRoutesV1,
        tasksSearchV1 = tasksSearchV1,
        moduleFeatures = moduleFeatures,
    )

    private fun current(vararg managers: HubManager, id: String = ManagerRoster.ASSISTANT_MANAGER): CurrentAssistant {
        val roster = if (managers.isEmpty()) null else ManagerRoster(managers = managers.toList(), defaultId = managers.first().id)
        return CurrentAssistant(
            roster = roster,
            choice = AssistantManagerChoice.Choice(manager = id, defaultId = managers.firstOrNull()?.id ?: ManagerRoster.ASSISTANT_MANAGER),
        )
    }

    @Test
    fun dualViewsWhenContractsAndPersonalTodosModuleAreActive() {
        val m = manager(moduleFeatures = setOf(PersonalTodosModule.FEATURE))
        val state = resolveTasksKernelRouting(
            current = current(m),
            hubFeatures = emptySet(),
            hasCoreApi = true,
            hasPersonalApi = true,
        )
        assertEquals(TasksKernelMode.DualViews, state.mode)
        assertTrue(state.coreTasksActive)
        assertTrue(state.canWriteCore)
        assertTrue(state.canSearchCore)
        assertTrue(state.personalTodosAvailable)
        assertEquals(PersonalTodosRoute, state.personalListRoute())
        assertEquals(CoreTasksRoute, state.primaryListRoute)
    }

    @Test
    fun coreTasksOnlyWhenPersonalTodosModuleIsOffHidesPersonalPlaceholder() {
        val m = manager(moduleFeatures = emptySet())
        val state = resolveTasksKernelRouting(
            current = current(m),
            hubFeatures = setOf(PersonalTodosModule.FEATURE),
            hasCoreApi = true,
            hasPersonalApi = true,
        )
        assertEquals(TasksKernelMode.CoreTasksOnly, state.mode)
        assertTrue(state.coreTasksActive)
        assertFalse(state.personalTodosAvailable)
        assertEquals(CoreTasksRoute, state.personalListRoute())
        val personalLegacy = Todo(id = "todo-1", title = "Buy milk")
        assertEquals(CoreTaskDetailRoute(ManagerRoster.ASSISTANT_MANAGER, "todo-1"), state.detailRouteForTodo("todo-1", personalLegacy))
    }

    @Test
    fun personalLegacyTodoRoutesToPersonalDetailOnlyWhenModuleActive() {
        val m = manager(moduleFeatures = setOf(PersonalTodosModule.FEATURE))
        val state = resolveTasksKernelRouting(
            current = current(m),
            hubFeatures = emptySet(),
            hasCoreApi = true,
            hasPersonalApi = true,
        )
        val personalOnly = Todo(id = "todo-1", title = "Buy milk")
        val agentTask = Todo(id = "todo-2", title = "Run tests", agents = listOf(TodoAgent("m1", "s1")))
        val afterTask = Todo(id = "todo-3", title = "Deploy app", after = listOf("todo-2"))
        val waitTask = Todo(
            id = "todo-4",
            title = "Wait for review",
            wait = persona.core.contracts.generated.TodoWait(kind = persona.core.contracts.generated.TodoWaitKind.PrMerge),
        )
        val serverTask = Todo(id = "todo-5", title = "Tracked task", itemType = "task")
        assertEquals(PersonalTodoDetailRoute(ManagerRoster.ASSISTANT_MANAGER, "todo-1"), state.detailRouteForTodo("todo-1", personalOnly))
        assertEquals(CoreTaskDetailRoute(ManagerRoster.ASSISTANT_MANAGER, "todo-2"), state.detailRouteForTodo("todo-2", agentTask))
        assertEquals(CoreTaskDetailRoute(ManagerRoster.ASSISTANT_MANAGER, "todo-3"), state.detailRouteForTodo("todo-3", afterTask))
        assertEquals(CoreTaskDetailRoute(ManagerRoster.ASSISTANT_MANAGER, "todo-4"), state.detailRouteForTodo("todo-4", waitTask))
        assertEquals(CoreTaskDetailRoute(ManagerRoster.ASSISTANT_MANAGER, "todo-5"), state.detailRouteForTodo("todo-5", serverTask))
    }

    @Test
    fun readOnlyCoreAccessWhenWriteRoutesFlagMissing() {
        val m = manager(tasksContractsV1 = true, tasksWriteRoutesV1 = false, tasksSearchV1 = false)
        val state = resolveTasksKernelRouting(
            current = current(m),
            hubFeatures = emptySet(),
            hasCoreApi = true,
            hasPersonalApi = true,
        )
        assertEquals(TasksKernelMode.CoreTasksOnly, state.mode)
        assertEquals(CoreTasksAccess.ReadOnly, state.coreAccess)
        assertTrue(state.canReadCore)
        assertFalse(state.canWriteCore)
        assertFalse(state.canSearchCore)
    }

    @Test
    fun olderHubWithoutTasksContractsShowsUpgradeNoticeInsteadOfLegacyFallback() {
        val oldHubManager = manager(tasksContractsV1 = false, tasksWriteRoutesV1 = false)
        val state = resolveTasksKernelRouting(
            current = current(oldHubManager),
            hubFeatures = emptySet(),
            hasCoreApi = true,
            hasPersonalApi = true,
        )
        assertEquals(TasksKernelMode.UpgradeRequired, state.mode)
        assertFalse(state.coreTasksActive)
        assertFalse(state.canWriteCore)
        assertFalse(state.personalTodosAvailable)
    }

    @Test
    fun unknownManagerCapabilityForbidsBlindWrites() {
        val state = resolveTasksKernelRouting(
            current = current(),
            hubFeatures = setOf(PersonalTodosModule.FEATURE),
            hasCoreApi = true,
            hasPersonalApi = true,
        )
        assertEquals(TasksKernelMode.CapabilityUnknown, state.mode)
        assertFalse(state.managerKnown)
        assertFalse(state.coreTasksActive)
        assertFalse(state.canReadCore)
        assertFalse(state.canWriteCore)
        assertFalse(state.personalTodosAvailable)
    }

    @Test
    fun offlineManagerIsReadOnlyOfflineState() {
        val offline = manager(online = false)
        val state = resolveTasksKernelRouting(
            current = current(offline),
            hubFeatures = setOf(PersonalTodosModule.FEATURE),
            hasCoreApi = true,
            hasPersonalApi = true,
        )
        assertEquals(TasksKernelMode.AssistantOffline, state.mode)
        assertEquals(CoreTasksAccess.Offline, state.coreAccess)
        assertFalse(state.coreTasksActive)
        assertFalse(state.canWriteCore)
    }

    @Test
    fun explicitTargetManagerEvaluatesOwnCapabilities() {
        val primary = manager(id = "assistant", tasksContractsV1 = true, moduleFeatures = setOf(PersonalTodosModule.FEATURE))
        val secondary = manager(id = "ops", isDefault = false, tasksContractsV1 = false, moduleFeatures = emptySet())
        val state = resolveTasksKernelRouting(
            current = current(primary, secondary, id = "assistant"),
            hubFeatures = emptySet(),
            hasCoreApi = true,
            hasPersonalApi = true,
            targetManagerId = "ops",
        )
        assertEquals("ops", state.managerId.raw)
        assertEquals(TasksKernelMode.UpgradeRequired, state.mode)
        assertFalse(state.canWriteCore)
    }

    @Test
    fun missingModuleFeaturesFallsBackToHubFeaturesOnlyOnDefaultAssistant() {
        val def = manager(id = "assistant", isDefault = true, moduleFeatures = null)
        val other = manager(id = "ops", isDefault = false, moduleFeatures = null)
        assertTrue(hasPersonalTodosModule(def, isDefaultAssistant = true, hubFeatures = setOf(PersonalTodosModule.FEATURE)))
        assertFalse(hasPersonalTodosModule(other, isDefaultAssistant = false, hubFeatures = setOf(PersonalTodosModule.FEATURE)))
    }
}
