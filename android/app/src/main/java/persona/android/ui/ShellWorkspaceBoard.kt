package persona.android.ui

import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.navigation3.runtime.EntryProviderScope
import androidx.navigation3.runtime.NavKey
import kotlin.coroutines.ContinuationInterceptor
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import persona.core.navigation.WorkspaceBoardRoute
import persona.core.contracts.Interaction
import persona.core.contracts.Session
import persona.core.contracts.Todo
import persona.core.contracts.api.CurrentAssistant
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.WorkspaceBoardApi
import persona.core.designsystem.LocalIsSidebarRoot
import persona.core.domain.sort.AgentPreferences
import persona.core.hub.HttpWorkspaceBoardApi
import persona.core.hub.OkHttpHubConnection
import persona.core.navigation.ChatRoute
import persona.core.navigation.ConversationKind
import persona.core.navigation.Navigator
import persona.core.navigation.NewAgentRoute
import persona.core.navigation.TodoDetailRoute
import persona.feature.agents.workspaceboard.LocalWorkspaceBoardHost
import persona.feature.agents.workspaceboard.WorkspaceBoardHostBindings
import persona.feature.agents.workspaceboard.WorkspaceBoardScreen
import persona.feature.agents.workspaceboard.WorkspaceBoardSettingStore

/**
 * Provides hub-scoped [WorkspaceBoardApi] (`HttpWorkspaceBoardApi`) and [WorkspaceBoardSettingStore]
 * for the active hub pairing, mirroring [OverviewPreferencesHost].
 */
@Composable
internal fun WorkspaceBoardHost(
    connection: OkHttpHubConnection?,
    identity: String,
    content: @Composable () -> Unit,
) {
    val api: WorkspaceBoardApi? = remember(connection) { connection?.let { HttpWorkspaceBoardApi(it) } }
    WorkspaceBoardHost(
        connection = connection,
        identity = identity,
        api = api,
        content = content,
    )
}

@Composable
internal fun WorkspaceBoardHost(
    connection: HubConnection?,
    identity: String,
    api: WorkspaceBoardApi?,
    content: @Composable () -> Unit,
) {
    val compositionScope = rememberCoroutineScope()
    val hostScope = remember(connection, identity, api) {
        val dispatcher = compositionScope.coroutineContext[ContinuationInterceptor] ?: Dispatchers.Main.immediate
        CoroutineScope(SupervisorJob(compositionScope.coroutineContext[Job]) + dispatcher)
    }
    DisposableEffect(hostScope) {
        onDispose { hostScope.cancel() }
    }
    val bindings = remember(hostScope, api, connection) {
        WorkspaceBoardHostBindings(
            api = api,
            settingStore = WorkspaceBoardSettingStore(api = api, connection = connection, scope = hostScope),
        )
    }
    CompositionLocalProvider(LocalWorkspaceBoardHost provides bindings, content = content)
}

/** Registers [WorkspaceBoardRoute] cleanly outside `PersonaShell`'s body. */
internal fun EntryProviderScope<NavKey>.shellWorkspaceBoardEntry(
    navigator: Navigator,
    session: ShellSession,
    currentAssistant: CurrentAssistant,
    sessions: List<Session>,
    todos: List<Todo>,
    pending: List<Interaction>,
    mutes: AgentPreferences,
    onOpenSettings: () -> Unit,
) {
    entry<WorkspaceBoardRoute> {
        ShellWorkspaceBoardPage(
            navigator = navigator,
            session = session,
            currentAssistant = currentAssistant,
            sessions = sessions,
            todos = todos,
            pending = pending,
            mutes = mutes,
            onOpenSettings = onOpenSettings,
        )
    }
    shellCompareRunsEntry(
        navigator = navigator,
        session = session,
        sessions = sessions,
        mutes = mutes,
    )
}

@Composable
private fun ShellWorkspaceBoardPage(
    navigator: Navigator,
    session: ShellSession,
    currentAssistant: CurrentAssistant,
    sessions: List<Session>,
    todos: List<Todo>,
    pending: List<Interaction>,
    mutes: AgentPreferences,
    onOpenSettings: () -> Unit,
) {
    val machines by session.sessions.machines.collectAsStateWithLifecycle()
    val host = LocalWorkspaceBoardHost.current
    val fallbackScope = rememberCoroutineScope()
    val fallbackStore = remember(fallbackScope) {
        WorkspaceBoardSettingStore(api = null, connection = null, scope = fallbackScope)
    }
    val settingStore = host?.settingStore ?: fallbackStore
    val api = host?.api

    val scopedSessions = remember(sessions, currentAssistant) {
        sessions.filter { currentAssistant.ownsOn(it.machineId, it.manager) }
    }
    val scopedTodos = remember(todos, currentAssistant) {
        todos.filter { currentAssistant.owns(it.manager) }
    }
    val pendingBySession = remember(pending, currentAssistant) {
        pending.filter { currentAssistant.ownsOn(it.machineId, it.manager) }.groupBy { it.homeKey }
    }
    val wiringState by session.agentsWiring.state.collectAsStateWithLifecycle()
    val browseDirectories: (suspend (String, String) -> persona.core.contracts.api.AgentDirectories)? =
        remember(wiringState.creation) {
            wiringState.creation?.let { creation ->
                { machineId: String, path: String -> creation.directories(machineId, path) }
            }
        }
    val onBack = if (LocalIsSidebarRoot.current) null else navigator::back

    WorkspaceBoardScreen(
        settingStore = settingStore,
        api = api,
        connection = session.connection,
        machines = machines,
        sessions = scopedSessions,
        todos = scopedTodos,
        pendingCards = pendingBySession,
        mutes = mutes,
        scopeKey = session.identity,
        browseDirectories = browseDirectories,
        onBack = onBack,
        onOpenAgent = { key -> navigator.navigate(ChatRoute(key.machineId, key.sessionId, ConversationKind.Agent)) },
        onOpenTodo = { todoId -> navigator.navigate(TodoDetailRoute(todoId)) },
        onOpenNewAgent = { card -> navigator.navigate(NewAgentRoute(machineId = card.machineId, cwd = card.cwd)) },
        onOpenSettings = onOpenSettings,
    )
}
