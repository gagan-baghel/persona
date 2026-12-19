package persona.feature.agents.taskskernel

import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.ui.platform.LocalContext
import androidx.lifecycle.ViewModel
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewModelScope
import androidx.lifecycle.viewmodel.compose.LocalViewModelStoreOwner
import androidx.lifecycle.viewmodel.compose.viewModel
import dagger.hilt.android.EntryPointAccessors
import persona.core.contracts.GroupKeys
import persona.core.contracts.Interaction
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.Todo
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.CoreTasksApi
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.PersonalTodosApi
import persona.core.contracts.api.StandingAuthorizationsSource
import persona.core.contracts.api.TaskAddress
import persona.core.contracts.api.forManager
import persona.core.contracts.generated.TaskID
import persona.core.contracts.generated.TaskManagerID
import persona.core.contracts.generated.TodoID
import persona.core.designsystem.LocalManagerGroup
import persona.core.designsystem.currentAssistant
import persona.core.moduleapi.LocalModulePlaces
import persona.core.navigation.ChatRoute
import persona.core.navigation.CoreTaskDetailRoute
import persona.core.navigation.CoreTasksRoute
import persona.core.navigation.Navigator
import persona.core.navigation.PersonalTodoDetailRoute
import persona.core.navigation.PersonalTodosRoute
import persona.core.navigation.TaskWorkspaceRoute
import persona.core.navigation.TerminalRoute
import persona.feature.agents.AgentsDependencies
import kotlinx.coroutines.flow.MutableStateFlow

/**
 * Retains per-manager [CoreTasksController] and [PersonalTodosController] instances across detail navigation
 * without touching legacy `TasksStore`.
 */
internal class TasksKernelControllersViewModel : ViewModel() {
    private val coreControllers = mutableMapOf<Pair<TaskManagerID, Int>, CoreTasksController>()
    private val personalControllers = mutableMapOf<Pair<TaskManagerID, Int>, PersonalTodosController>()

    fun core(manager: TaskManagerID, api: CoreTasksApi, connection: HubConnection? = null): CoreTasksController {
        val key = manager to System.identityHashCode(api)
        return coreControllers.getOrPut(key) {
            CoreTasksController(manager, api, connection = connection, scope = viewModelScope)
        }
    }

    fun personal(manager: TaskManagerID, api: PersonalTodosApi): PersonalTodosController {
        val key = manager to System.identityHashCode(api)
        return personalControllers.getOrPut(key) { PersonalTodosController(manager, api) }
    }
}

@Composable
private fun rememberAgentsDependencies(dependenciesOverride: AgentsDependencies?): AgentsDependencies {
    val context = LocalContext.current.applicationContext
    return remember(context, dependenciesOverride) {
        dependenciesOverride ?: EntryPointAccessors.fromApplication(context, AgentsDependencies::class.java)
    }
}

@Composable
private fun rememberCoreController(
    manager: TaskManagerID,
    api: CoreTasksApi,
    connection: HubConnection? = null,
): CoreTasksController {
    val owner = LocalViewModelStoreOwner.current
    return if (owner != null) {
        val holder = viewModel<TasksKernelControllersViewModel>(viewModelStoreOwner = owner)
        remember(holder, manager, api, connection) { holder.core(manager, api, connection) }
    } else {
        remember(manager, api) { CoreTasksController(manager, api) }
    }
}

@Composable
private fun rememberPersonalController(manager: TaskManagerID, api: PersonalTodosApi): PersonalTodosController {
    val owner = LocalViewModelStoreOwner.current
    return if (owner != null) {
        val holder = viewModel<TasksKernelControllersViewModel>(viewModelStoreOwner = owner)
        remember(holder, manager, api) { holder.personal(manager, api) }
    } else {
        remember(manager, api) { PersonalTodosController(manager, api) }
    }
}

@Composable
private fun TasksUnavailableHost(
    mode: TasksKernelMode,
    onBack: () -> Unit,
) {
    when (mode) {
        TasksKernelMode.CapabilityUnknown -> TasksCapabilityUnknownScreen(onBack = onBack)
        TasksKernelMode.AssistantOffline -> TasksAssistantOfflineScreen(onBack = onBack)
        TasksKernelMode.UpgradeRequired,
        TasksKernelMode.CoreTasksOnly,
        TasksKernelMode.DualViews,
        -> TasksUpgradeNoticeScreen(onBack = onBack)
    }
}

private data class CoreTasksPaneEnvironment(
    val machines: List<Machine>,
    val sessions: List<Session>,
    val pendingInteractions: List<Interaction>,
    val todos: List<Todo>,
    val loadLaunchers: (suspend (String) -> List<AgentLauncher>)?,
    val standingAuthorizations: StandingAuthorizationsSource?,
)

@Composable
private fun rememberCoreTasksPaneEnvironment(
    dependencies: AgentsDependencies,
    managerId: TaskManagerID,
    managerGroup: String?,
): CoreTasksPaneEnvironment {
    val sessionsRepo = dependencies.sessions()
    val allMachines by sessionsRepo.machines.collectAsStateWithLifecycle()
    val allSessions by sessionsRepo.sessions.collectAsStateWithLifecycle()
    val machines = remember(allMachines, managerGroup) { filterMachinesForHubGroup(allMachines, managerGroup) }
    val sessions = remember(allSessions, managerGroup) { filterSessionsForHubGroup(allSessions, managerGroup) }
    val pendingInteractions by dependencies.interactions().pending.collectAsStateWithLifecycle()
    val tasksStore = dependencies.tasks()
    val emptyTodos = remember { MutableStateFlow<List<Todo>>(emptyList()) }
    val todos by (tasksStore?.todos ?: emptyTodos).collectAsStateWithLifecycle()
    val machineManagement = dependencies.machines()
    val loadLaunchers = remember(machineManagement) {
        machineManagement?.let { mgmt -> suspend { machineId: String -> mgmt.launchers(machineId) } }
    }
    val standingSource = remember(dependencies, managerId) {
        val raw = dependencies.standingAuthorizations() ?: return@remember null
        val mgr = managerId.raw.trim()
        if (mgr.isEmpty()) raw else raw.forManager(mgr)
    }
    return CoreTasksPaneEnvironment(
        machines = machines,
        sessions = sessions,
        pendingInteractions = pendingInteractions,
        todos = todos,
        loadLaunchers = loadLaunchers,
        standingAuthorizations = standingSource,
    )
}

/** Host for `CoreTasksRoute`, `TodosRoute`, and `NewTodoRoute` (never falls back to legacy `TodosScreen`). */
@Composable
fun TasksKernelCoreListHost(
    navigator: Navigator,
    dependenciesOverride: AgentsDependencies? = null,
    openCreateInitially: Boolean = false,
) {
    val dependencies = rememberAgentsDependencies(dependenciesOverride)
    val hubFeatures by dependencies.hubFeatures().collectAsStateWithLifecycle()
    val assistant = currentAssistant()
    val managerGroup = LocalManagerGroup.current
    val coreApi = dependencies.coreTasksApi()
    val personalApi = dependencies.personalTodosApi()
    val routeState = remember(assistant, hubFeatures, coreApi, personalApi) {
        resolveTasksKernelRouting(
            current = assistant,
            hubFeatures = hubFeatures,
            hasCoreApi = coreApi != null,
            hasPersonalApi = personalApi != null,
        )
    }
    if (!routeState.coreTasksActive || coreApi == null) {
        TasksUnavailableHost(mode = routeState.mode, onBack = { navigator.back() })
        return
    }
    val controller = rememberCoreController(routeState.managerId, coreApi, dependencies.connection())
    val env = rememberCoreTasksPaneEnvironment(dependencies, routeState.managerId, managerGroup)
    val modulePlaces = LocalModulePlaces.current
    val onOpenTaskWorkspace: (() -> Unit)? = if (modulePlaces != null && TaskWorkspaceRoute::class in modulePlaces) {
        {
            navigator.navigate(
                TaskWorkspaceRoute(manager = routeState.managerId.raw.trim().takeIf { it.isNotEmpty() }),
            )
        }
    } else {
        null
    }
    CoreTasksWorkspace(
        controller = controller,
        access = routeState.coreAccess,
        canSearchRemote = routeState.canSearchCore,
        onOpenTaskSinglePane = { address ->
            navigator.navigate(CoreTaskDetailRoute(address.manager.raw, address.id.raw))
        },
        onOpenSession = { key ->
            val scoped = scopeSessionKeyForHubGroup(key, managerGroup)
            navigator.navigate(ChatRoute(scoped.machineId, scoped.sessionId))
        },
        onBack = { navigator.back() },
        onOpenPersonalTodos = if (routeState.personalTodosAvailable) {
            { navigator.navigate(PersonalTodosRoute) }
        } else {
            null
        },
        onOpenTaskWorkspace = onOpenTaskWorkspace,
        initialCreateOpen = openCreateInitially,
        machines = env.machines,
        sessions = env.sessions,
        pendingInteractions = env.pendingInteractions,
        todos = env.todos,
        loadLaunchers = env.loadLaunchers,
        standingAuthorizations = env.standingAuthorizations,
        onOpenTerminal = { key ->
            val scoped = scopeSessionKeyForHubGroup(key, managerGroup)
            navigator.navigate(TerminalRoute(scoped.machineId, scoped.sessionId))
        },
    )
}

/** Keeps only machines belonging to the currently selected hub group (`LocalManagerGroup`). */
internal fun filterMachinesForHubGroup(machines: List<Machine>, managerGroup: String?): List<Machine> =
    machines.filter { GroupKeys.namespaceOf(it.id) == managerGroup }

/** Keeps only sessions belonging to the currently selected hub group (`LocalManagerGroup`). */
internal fun filterSessionsForHubGroup(sessions: List<Session>, managerGroup: String?): List<Session> =
    sessions.filter { GroupKeys.namespaceOf(it.machineId) == managerGroup }

/** Restores the active hub group namespace on a raw [SessionKey] returned by a hub-scoped API. */
internal fun scopeSessionKeyForHubGroup(key: SessionKey, managerGroup: String?): SessionKey =
    if (managerGroup != null && GroupKeys.namespaceOf(key.machineId) == null) {
        SessionKey(GroupKeys.machine(key.machineId, managerGroup), key.sessionId)
    } else {
        key
    }

/** Host for `CoreTaskDetailRoute` and bare `TodoDetailRoute` (cold read by `(manager, id)`). */
@Composable
fun TasksKernelCoreDetailHost(
    manager: String?,
    taskId: String,
    navigator: Navigator,
    dependenciesOverride: AgentsDependencies? = null,
) {
    val dependencies = rememberAgentsDependencies(dependenciesOverride)
    val hubFeatures by dependencies.hubFeatures().collectAsStateWithLifecycle()
    val assistant = currentAssistant()
    val managerGroup = LocalManagerGroup.current
    val coreApi = dependencies.coreTasksApi()
    val personalApi = dependencies.personalTodosApi()
    val routeState = remember(assistant, hubFeatures, coreApi, personalApi, manager) {
        resolveTasksKernelRouting(
            current = assistant,
            hubFeatures = hubFeatures,
            hasCoreApi = coreApi != null,
            hasPersonalApi = personalApi != null,
            targetManagerId = manager,
        )
    }
    if (!routeState.coreTasksActive || coreApi == null) {
        TasksUnavailableHost(mode = routeState.mode, onBack = { navigator.back() })
        return
    }
    val address = remember(routeState.managerId, taskId) { TaskAddress(routeState.managerId, TaskID(taskId)) }
    val controller = rememberCoreController(routeState.managerId, coreApi, dependencies.connection())
    val env = rememberCoreTasksPaneEnvironment(dependencies, routeState.managerId, managerGroup)
    CoreTaskDetailWithSessionPane(
        address = address,
        controller = controller,
        canWrite = routeState.canWriteCore,
        onBack = { navigator.back() },
        onOpenTask = { next -> navigator.navigate(CoreTaskDetailRoute(next.manager.raw, next.id.raw)) },
        onOpenSession = { key ->
            val scoped = scopeSessionKeyForHubGroup(key, managerGroup)
            navigator.navigate(ChatRoute(scoped.machineId, scoped.sessionId))
        },
        machines = env.machines,
        sessions = env.sessions,
        pendingInteractions = env.pendingInteractions,
        todos = env.todos,
        loadLaunchers = env.loadLaunchers,
        standingAuthorizations = env.standingAuthorizations,
        onOpenTerminal = { key ->
            val scoped = scopeSessionKeyForHubGroup(key, managerGroup)
            navigator.navigate(TerminalRoute(scoped.machineId, scoped.sessionId))
        },
    )
}

/**
 * Host for `PersonalTodosRoute`.
 * When `module.personal-todos` is off on the target manager, hides Personal To-dos completely
 * and routes single-home to [CoreTasksScreen] (never showing a Personal To-dos placeholder).
 */
@Composable
fun TasksKernelPersonalListHost(
    navigator: Navigator,
    dependenciesOverride: AgentsDependencies? = null,
) {
    val dependencies = rememberAgentsDependencies(dependenciesOverride)
    val hubFeatures by dependencies.hubFeatures().collectAsStateWithLifecycle()
    val assistant = currentAssistant()
    val coreApi = dependencies.coreTasksApi()
    val personalApi = dependencies.personalTodosApi()
    val routeState = remember(assistant, hubFeatures, coreApi, personalApi) {
        resolveTasksKernelRouting(
            current = assistant,
            hubFeatures = hubFeatures,
            hasCoreApi = coreApi != null,
            hasPersonalApi = personalApi != null,
        )
    }
    if (!routeState.coreTasksActive || coreApi == null) {
        TasksUnavailableHost(mode = routeState.mode, onBack = { navigator.back() })
        return
    }
    if (!routeState.personalTodosAvailable || personalApi == null) {
        val managerGroup = LocalManagerGroup.current
        val coreController = rememberCoreController(routeState.managerId, coreApi, dependencies.connection())
        val env = rememberCoreTasksPaneEnvironment(dependencies, routeState.managerId, managerGroup)
        val modulePlaces = LocalModulePlaces.current
        val onOpenTaskWorkspace: (() -> Unit)? = if (modulePlaces != null && TaskWorkspaceRoute::class in modulePlaces) {
            {
                navigator.navigate(
                    TaskWorkspaceRoute(manager = routeState.managerId.raw.trim().takeIf { it.isNotEmpty() }),
                )
            }
        } else {
            null
        }
        CoreTasksWorkspace(
            controller = coreController,
            access = routeState.coreAccess,
            canSearchRemote = routeState.canSearchCore,
            onOpenTaskSinglePane = { address -> navigator.navigate(CoreTaskDetailRoute(address.manager.raw, address.id.raw)) },
            onOpenSession = { key ->
                val scoped = scopeSessionKeyForHubGroup(key, managerGroup)
                navigator.navigate(ChatRoute(scoped.machineId, scoped.sessionId))
            },
            onBack = { navigator.back() },
            onOpenPersonalTodos = null,
            onOpenTaskWorkspace = onOpenTaskWorkspace,
            machines = env.machines,
            sessions = env.sessions,
            pendingInteractions = env.pendingInteractions,
            todos = env.todos,
            loadLaunchers = env.loadLaunchers,
            standingAuthorizations = env.standingAuthorizations,
            onOpenTerminal = { key ->
                val scoped = scopeSessionKeyForHubGroup(key, managerGroup)
                navigator.navigate(TerminalRoute(scoped.machineId, scoped.sessionId))
            },
        )
        return
    }
    val personalController = rememberPersonalController(routeState.managerId, personalApi)
    PersonalTodosScreen(
        controller = personalController,
        canDelegateToCore = routeState.canWriteCore,
        onOpenTodo = { id -> navigator.navigate(PersonalTodoDetailRoute(routeState.managerId.raw, id.raw)) },
        onOpenCoreTasks = { navigator.navigate(CoreTasksRoute) },
        onOpenCoreTask = { address -> navigator.navigate(CoreTaskDetailRoute(address.manager.raw, address.id.raw)) },
        onOpenSession = { key -> navigator.navigate(ChatRoute(key.machineId, key.sessionId)) },
        onBack = { navigator.back() },
    )
}

/**
 * Host for `PersonalTodoDetailRoute`.
 * Collapses single-home to Core Task detail when `module.personal-todos` is off.
 */
@Composable
fun TasksKernelPersonalDetailHost(
    manager: String?,
    todoId: String,
    navigator: Navigator,
    dependenciesOverride: AgentsDependencies? = null,
) {
    val dependencies = rememberAgentsDependencies(dependenciesOverride)
    val hubFeatures by dependencies.hubFeatures().collectAsStateWithLifecycle()
    val assistant = currentAssistant()
    val managerGroup = LocalManagerGroup.current
    val coreApi = dependencies.coreTasksApi()
    val personalApi = dependencies.personalTodosApi()
    val routeState = remember(assistant, hubFeatures, coreApi, personalApi, manager) {
        resolveTasksKernelRouting(
            current = assistant,
            hubFeatures = hubFeatures,
            hasCoreApi = coreApi != null,
            hasPersonalApi = personalApi != null,
            targetManagerId = manager,
        )
    }
    if (!routeState.coreTasksActive || coreApi == null) {
        TasksUnavailableHost(mode = routeState.mode, onBack = { navigator.back() })
        return
    }
    if (!routeState.personalTodosAvailable || personalApi == null) {
        val address = remember(routeState.managerId, todoId) { TaskAddress(routeState.managerId, TaskID(todoId)) }
        val coreController = rememberCoreController(routeState.managerId, coreApi, dependencies.connection())
        val env = rememberCoreTasksPaneEnvironment(dependencies, routeState.managerId, managerGroup)
        CoreTaskDetailWithSessionPane(
            address = address,
            controller = coreController,
            canWrite = routeState.canWriteCore,
            onBack = { navigator.back() },
            onOpenTask = { next -> navigator.navigate(CoreTaskDetailRoute(next.manager.raw, next.id.raw)) },
            onOpenSession = { key ->
                val scoped = scopeSessionKeyForHubGroup(key, managerGroup)
                navigator.navigate(ChatRoute(scoped.machineId, scoped.sessionId))
            },
            machines = env.machines,
            sessions = env.sessions,
            pendingInteractions = env.pendingInteractions,
            todos = env.todos,
            loadLaunchers = env.loadLaunchers,
            standingAuthorizations = env.standingAuthorizations,
            onOpenTerminal = { key ->
                val scoped = scopeSessionKeyForHubGroup(key, managerGroup)
                navigator.navigate(TerminalRoute(scoped.machineId, scoped.sessionId))
            },
        )
        return
    }
    val personalController = rememberPersonalController(routeState.managerId, personalApi)
    PersonalTodoDetailScreen(
        todoId = TodoID(todoId),
        controller = personalController,
        canDelegateToCore = routeState.canWriteCore,
        onBack = { navigator.back() },
        onOpenCoreTask = { address -> navigator.navigate(CoreTaskDetailRoute(address.manager.raw, address.id.raw)) },
        onOpenSession = { key -> navigator.navigate(ChatRoute(key.machineId, key.sessionId)) },
    )
}
