package persona.feature.agents

import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.setValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.lifecycle.viewmodel.compose.viewModel
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.navigation3.runtime.EntryProviderScope
import androidx.navigation3.runtime.NavKey
import dagger.hilt.EntryPoint
import dagger.hilt.InstallIn
import dagger.hilt.android.EntryPointAccessors
import dagger.hilt.components.SingletonComponent
import persona.core.contracts.api.*
import persona.core.contracts.SessionKey
import persona.core.contracts.Todo
import persona.core.contracts.api.AgentStartRequest
import persona.core.contracts.api.AgentStartResult
import persona.core.designsystem.PlaceholderScreen
import persona.core.navigation.AgentsRoute
import persona.core.navigation.CompareRunsRoute
import persona.core.navigation.ChatRoute
import persona.core.navigation.ConnectionSettingsRoute
import persona.core.navigation.CoreTaskDetailRoute
import persona.core.navigation.CoreTasksRoute
import persona.core.navigation.Navigator
import persona.core.navigation.NewAgentRoute
import persona.core.navigation.PersonalTodoDetailRoute
import persona.core.navigation.PersonalTodosRoute
import persona.core.navigation.TodoDetailRoute
import persona.core.navigation.TodosRoute
import persona.core.navigation.NewTodoRoute
import persona.feature.agents.taskskernel.TasksKernelCoreDetailHost
import persona.feature.agents.taskskernel.TasksKernelCoreListHost
import persona.feature.agents.taskskernel.TasksKernelPersonalDetailHost
import persona.feature.agents.taskskernel.TasksKernelPersonalListHost
import persona.core.domain.answer.requestSourceLabel
import kotlinx.coroutines.flow.flowOf
import kotlinx.coroutines.launch

@EntryPoint
@InstallIn(SingletonComponent::class)
interface AgentsDependencies {
    fun sessions(): SessionsRepository
    fun interactions(): InteractionCenter
    fun connection(): HubConnection
    fun sender(): MessageSender
    fun preferences(): AgentsPreferences
    fun wiring(): AgentsWiring = AgentsWiring.Empty
    /** The phone's hub groups: the list labels and filters by them when there is more than one. */
    fun groups(): persona.core.contracts.api.HubGroups = persona.core.contracts.api.HubGroups.None
    fun tasks(): persona.core.domain.tasks.TasksStore? = null
    fun hubUpdates(): persona.core.contracts.api.HubUpdates? = null
    fun machines(): MachineManagement?
    fun listAdapter(): persona.core.data.AgentListAdapter = persona.core.data.AgentListAdapters.create()
    /** The current Agent chat and the id the shell captured as Unread on entry, before its read receipt could arrive. */
    fun visibleChat(): kotlinx.coroutines.flow.StateFlow<persona.core.contracts.SessionKey?> = kotlinx.coroutines.flow.MutableStateFlow(null)
    fun heldChat(): kotlinx.coroutines.flow.StateFlow<persona.core.contracts.SessionKey?> = kotlinx.coroutines.flow.MutableStateFlow(null)
    /** The id the shell captured as Just finished on entry (#9786): its row keeps that place until the chat is left. */
    fun finishedChat(): kotlinx.coroutines.flow.StateFlow<persona.core.contracts.SessionKey?> = kotlinx.coroutines.flow.MutableStateFlow(null)
    /** Latest reported host abilities from `GET /machines/{mid}/panes` (#17053). */
    fun hostAbilities(): kotlinx.coroutines.flow.StateFlow<persona.core.domain.engines.HostAbilitiesSnapshot> =
        kotlinx.coroutines.flow.MutableStateFlow(persona.core.domain.engines.HostAbilitiesSnapshot.EMPTY)
    /** Scoped Tasks Kernel APIs; null in demo mode or tests that do not supply them. */
    fun coreTasksApi(): CoreTasksApi? = null
    fun personalTodosApi(): PersonalTodosApi? = null
    fun assistantModulesApi(): AssistantModulesApi? = null
    fun standingAuthorizations(): StandingAuthorizationsSource? = null
    fun hubFeatures(): kotlinx.coroutines.flow.StateFlow<Set<String>> = kotlinx.coroutines.flow.MutableStateFlow(emptySet())
}

/** Supply one immutable pairing scope; close callbacks synchronize navigation and notifications. */
data class AgentsOperationsBindings(
    val operations: AgentOperations,
    val assistant: AssistantConversations,
    val onSessionClosed: (SessionKey) -> Unit = {},
)
val LocalAgentsOperations = staticCompositionLocalOf<AgentsOperationsBindings?> { null }

/** The composition root can supply shared draft and source metadata without importing app implementations. */
val LocalAgentsMetadata = staticCompositionLocalOf { AgentsMetadata() }

/** Supply an adapter to the active shared DraftStore from the app composition root. */
val LocalAgentsDraftSource = staticCompositionLocalOf<AgentsDraftSource?> { null }

/** App supplies a service bound to the active pairing and pinned HTTP route. */
val LocalAgentCreationService = staticCompositionLocalOf<AgentCreationService?> { null }

/** App supplies the authority-bound sharing provider for the active hub groups. */
val LocalAgentSharesProvider = staticCompositionLocalOf<AgentSharesProvider?> { null }

@Suppress("UNUSED_PARAMETER")
fun EntryProviderScope<NavKey>.agentsEntries(
    navigator: Navigator,
    dependenciesOverride: AgentsDependencies? = null,
    initialMachine: String = "",
    onMachineSelected: (String) -> Unit = {},
    // Retained for source compatibility; the migrated route owns its screen now.
    agentsContent: @Composable () -> Unit = {},
    connectionSettingsContent: @Composable () -> Unit = { PlaceholderScreen(stringResource(R.string.agents_connection_settings)) },
    /** Whether a hub lists terminal panes (feature terminal_panes): the list menu then opens "Terminal". */
    terminalPanes: kotlinx.coroutines.flow.Flow<Boolean> = flowOf(false),
    /** Whether a hub supports the personal Terminal home space (feature pane_home_space). */
    homeTerminal: kotlinx.coroutines.flow.Flow<Boolean> = flowOf(false),
    /** Only the list's picks may replace an overlaid root detail; shared destinations use [navigator]. */
    listNavigator: Navigator = navigator,
    listOwner: androidx.lifecycle.ViewModelStoreOwner? = null,
    listReplacement: (@Composable () -> Unit)? = null,
) {
    entry<AgentsRoute> {
        if (listReplacement != null) listReplacement()
        else AgentsListHost(listNavigator, dependenciesOverride, initialMachine, onMachineSelected, terminalPanes, listOwner, homeTerminal = homeTerminal)
    }
    entry<ConnectionSettingsRoute> { connectionSettingsContent() }
    entry<NewAgentRoute> { NewAgentDestination(it, navigator, dependenciesOverride) }
    entry<CoreTasksRoute> {
        TasksKernelCoreListHost(navigator = navigator, dependenciesOverride = dependenciesOverride)
    }
    entry<CoreTaskDetailRoute> { route ->
        TasksKernelCoreDetailHost(
            manager = route.manager,
            taskId = route.taskId,
            navigator = navigator,
            dependenciesOverride = dependenciesOverride,
        )
    }
    entry<PersonalTodosRoute> {
        TasksKernelPersonalListHost(navigator = navigator, dependenciesOverride = dependenciesOverride)
    }
    entry<PersonalTodoDetailRoute> { route ->
        TasksKernelPersonalDetailHost(
            manager = route.manager,
            todoId = route.todoId,
            navigator = navigator,
            dependenciesOverride = dependenciesOverride,
        )
    }
    // Legacy to-do routes unconditionally enter Core Tasks (or show a read-only upgrade notice on older hubs).
    entry<TodosRoute> {
        TasksKernelCoreListHost(navigator = navigator, dependenciesOverride = dependenciesOverride)
    }
    entry<NewTodoRoute> {
        TasksKernelCoreListHost(
            navigator = navigator,
            dependenciesOverride = dependenciesOverride,
            openCreateInitially = true,
        )
    }
    entry<TodoDetailRoute> { route ->
        TasksKernelCoreDetailHost(
            manager = null,
            taskId = route.todoId,
            navigator = navigator,
            dependenciesOverride = dependenciesOverride,
        )
    }
}


/** The primary list and the merged sidebar use the same model, rows and activation callbacks. */
@Composable
fun AgentsListHost(
    navigator: Navigator,
    dependenciesOverride: AgentsDependencies?,
    initialMachine: String,
    onMachineSelected: (String) -> Unit,
    terminalPanes: kotlinx.coroutines.flow.Flow<Boolean>,
    listOwner: androidx.lifecycle.ViewModelStoreOwner? = null,
    sidebar: AgentsSidebarLayout? = null,
    providedListState: LazyListState? = null,
    homeTerminal: kotlinx.coroutines.flow.Flow<Boolean> = flowOf(false),
) {
    val owner = listOwner ?: checkNotNull(androidx.lifecycle.viewmodel.compose.LocalViewModelStoreOwner.current)
    val context = LocalContext.current.applicationContext
    val dependencies = remember(context, dependenciesOverride) {
        dependenciesOverride ?: EntryPointAccessors.fromApplication(context, AgentsDependencies::class.java)
    }
    val wiring by dependencies.wiring().state.collectAsStateWithLifecycle()
    val renamer = remember(context) {
        if (context is dagger.hilt.internal.GeneratedComponentManager<*>)
            EntryPointAccessors.fromApplication(context, AgentsRenameDependencies::class.java).renamer()
        else null
    }
    val hostAbilities by dependencies.hostAbilities().collectAsStateWithLifecycle()
    androidx.compose.runtime.CompositionLocalProvider(
        LocalAgentsOperations provides (wiring.operations ?: LocalAgentsOperations.current),
        LocalAgentCreationService provides (wiring.creation ?: LocalAgentCreationService.current),
        LocalAgentSharesProvider provides (wiring.agentShares ?: LocalAgentSharesProvider.current),
        LocalAgentsDraftSource provides (wiring.drafts ?: LocalAgentsDraftSource.current),
        persona.feature.chat.LocalHostAbilities provides hostAbilities,
    ) {
        val operations = LocalAgentsOperations.current
        val tasksStore = dependencies.tasks() ?: wiring.tasks
        val assistant = persona.core.designsystem.currentAssistant()
        val appBuild = remember(context) {
            runCatching { context.packageManager.getPackageInfo(context.packageName, 0).longVersionCode }.getOrDefault(1L)
        }
        val model = viewModel(viewModelStoreOwner = owner, key = "agents:${wiring.scope}:${operations?.operations?.scope.orEmpty()}") {
            AgentsViewModel(dependencies.sessions(), dependencies.interactions(), dependencies.connection(), dependencies.sender(), dependencies.preferences(), operations, wiring.mainSender,
                wiring.scope.ifEmpty { operations?.operations?.scope.orEmpty() }, renamer, tasksStore, hubUpdates = dependencies.hubUpdates(), appBuild = appBuild, machineManagement = dependencies.machines(),
                hubGroups = dependencies.groups(), listContext = kotlinx.coroutines.Dispatchers.Default, archiveService = wiring.archives,
                listAdapter = dependencies.listAdapter(), visibleChat = dependencies.visibleChat(), heldChat = dependencies.heldChat(),
                finishedChat = dependencies.finishedChat())
                .also { it.machine(initialMachine); it.show(assistant) }
        }
        val source = LocalAgentsDraftSource.current
        val draftsFlow = remember(dependencies, source) {
            source?.let { observeAgentDrafts(dependencies.sessions().sessions, it) } ?: flowOf(emptyMap())
        }
        val drafts by draftsFlow.collectAsStateWithLifecycle(emptyMap())
        val outbox by dependencies.sender().outbox.collectAsStateWithLifecycle()
        val requests by dependencies.interactions().pending.collectAsStateWithLifecycle()
        val suppliedMetadata = LocalAgentsMetadata.current
        val metadata = suppliedMetadata.withOutbox(outbox).copy(requestSources = suppliedMetadata.requestSources +
            requests.mapNotNull { request -> request.requestSourceLabel()?.let { request.id to it.shown } }.toMap())
        val rows = metadata.rows.toMutableMap()
        drafts.forEach { (key, draft) ->
            val row = rows[key] ?: AgentRowMetadata()
            rows[key] = row.copy(draft = draft.text, hasAttachments = row.hasAttachments || draft.hasAttachments)
        }
        val creationService = LocalAgentCreationService.current
        val starPrompt = persona.core.designsystem.LocalStarPrompt.current
        val compareHost = persona.feature.agents.compareruns.LocalCompareRunsHost.current
        // New Agent's attachments go up through the chat's upload service of the machine's hub group (#2321).
        val uploads = rememberNewAgentUploads()
        val creationModel = creationService?.let { service ->
            viewModel(viewModelStoreOwner = owner, key = "new-agent:${service.scope}:${System.identityHashCode(service)}:${compareHost?.runner != null}") {
                NewAgentViewModel(service, wiring.creationPreferences?.let { AgentCreationPreferences(context, it) }
                    ?: AgentCreationPreferences(context), dependencies.sessions().machines,
                    sender = dependencies.sender(), adopt = dependencies.sessions()::adopt,
                    usage = dependencies.machines()?.let { m -> { id: String -> m.usageWindows(id) } },
                    launched = { starPrompt?.launched() }, uploads = uploads,
                    onStartCompare = compareHost?.runner?.let { r -> { input -> r.start(input) } })
            }
        }
        val groups by dependencies.groups().groups.collectAsStateWithLifecycle()
        val panes by terminalPanes.collectAsStateWithLifecycle(false)
        val homeTerm by homeTerminal.collectAsStateWithLifecycle(false)
        CompositionLocalProvider(
            persona.feature.agents.compareruns.LocalCompareRunsOpen provides { id ->
                navigator.navigate(CompareRunsRoute(id))
            },
        ) {
            AgentsScreen(model, navigator, metadata.copy(rows = rows), creationModel, onMachineSelected, groups, panes,
                homeTerminal = homeTerm, sidebar = sidebar, providedListState = providedListState)
        }
    }
}
