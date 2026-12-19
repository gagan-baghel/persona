package persona.android.ui

import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.ui.platform.LocalContext
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.navigation3.runtime.EntryProviderScope
import androidx.navigation3.runtime.NavKey
import kotlin.coroutines.ContinuationInterceptor
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import persona.core.contracts.GIT_REVIEW_FEATURE
import persona.core.contracts.Session
import persona.core.designsystem.LocalStarPrompt
import persona.core.domain.sort.AgentPreferences
import persona.core.navigation.AgentsRoute
import persona.core.navigation.ChatRoute
import persona.core.navigation.CompareRunsRoute
import persona.core.navigation.ConversationKind
import persona.core.navigation.Navigator
import persona.feature.agents.compareruns.CompareRunsHostBindings
import persona.feature.agents.compareruns.CompareRunsRunner
import persona.feature.agents.compareruns.CompareRunsScreen
import persona.feature.agents.compareruns.CompareRunsStore
import persona.feature.agents.compareruns.InMemoryCompareGroupsStorage
import persona.feature.agents.compareruns.LocalCompareRunsHost
import persona.feature.agents.compareruns.compareRunnerErrorFormatter
import persona.feature.agents.compareruns.compareRunnerFailureResolver
import persona.feature.agents.compareruns.defaultCompareGroupsStorage

/**
 * Provides hub-scoped [CompareRunsStore] and [CompareRunsRunner] outside `PersonaShell`,
 * mirroring [WorkspaceBoardHost].
 */
@Composable
internal fun CompareRunsHost(
    session: ShellSession,
    content: @Composable () -> Unit,
) {
    val context = LocalContext.current.applicationContext
    val starPrompt = LocalStarPrompt.current
    val wiring by session.agentsWiring.state.collectAsStateWithLifecycle()
    val features by session.features.collectAsStateWithLifecycle()
    val scopeKey = wiring.scope.ifBlank { session.identity }
    val storage = remember(context, session.demo != null) {
        if (session.demo != null) InMemoryCompareGroupsStorage() else defaultCompareGroupsStorage(context)
    }
    val compositionScope = rememberCoroutineScope()
    val hostScope = remember(session.identity, scopeKey) {
        val dispatcher = compositionScope.coroutineContext[ContinuationInterceptor] ?: Dispatchers.Main.immediate
        CoroutineScope(SupervisorJob(compositionScope.coroutineContext[Job]) + dispatcher)
    }
    DisposableEffect(hostScope) {
        onDispose { hostScope.cancel() }
    }
    val store = remember(hostScope, scopeKey, storage) {
        CompareRunsStore(scope = scopeKey, storage = storage, coroutineScope = hostScope)
    }
    val creation = wiring.creation
    val runner = remember(hostScope, scopeKey, store, creation, session.demo) {
        if (creation != null && session.demo == null) {
            CompareRunsRunner(
                scope = scopeKey,
                store = store,
                service = creation,
                machines = session.sessions.machines,
                sender = session.sender,
                adopt = session.sessions::adopt,
                coroutineScope = hostScope,
                resolveFailure = compareRunnerFailureResolver(context),
                formatError = compareRunnerErrorFormatter(context),
                onLaunched = { starPrompt?.launched() },
                currentScope = { session.agentsWiring.state.value.scope.ifBlank { session.identity } },
            )
        } else {
            null
        }
    }
    val reviewsSupported = GIT_REVIEW_FEATURE in features
    val bindings = remember(store, runner, session.files, reviewsSupported) {
        CompareRunsHostBindings(
            store = store,
            runner = runner,
            files = session.files,
            reviewsSupported = reviewsSupported,
        )
    }
    CompositionLocalProvider(LocalCompareRunsHost provides bindings, content = content)
}

/** Registers [CompareRunsRoute] cleanly outside `PersonaShell`'s body. */
internal fun EntryProviderScope<NavKey>.shellCompareRunsEntry(
    navigator: Navigator,
    session: ShellSession,
    sessions: List<Session>,
    mutes: AgentPreferences,
) {
    entry<CompareRunsRoute> { route ->
        ShellCompareRunsPage(
            groupId = route.groupId,
            navigator = navigator,
            session = session,
            sessions = sessions,
            mutes = mutes,
        )
    }
}

@Composable
private fun ShellCompareRunsPage(
    groupId: String,
    navigator: Navigator,
    session: ShellSession,
    sessions: List<Session>,
    mutes: AgentPreferences,
) {
    val machines by session.sessions.machines.collectAsStateWithLifecycle()
    val features by session.features.collectAsStateWithLifecycle()
    val host = LocalCompareRunsHost.current
    val fallbackScope = rememberCoroutineScope()
    val fallbackStore = remember(fallbackScope) {
        CompareRunsStore(scope = "", storage = InMemoryCompareGroupsStorage(), coroutineScope = fallbackScope)
    }
    val store = host?.store ?: fallbackStore
    val files = host?.files ?: session.files
    // Re-read per-machine git_review capability whenever server features update (multi-hub accurate).
    val reviewsSupported: Boolean? = if (files != null) {
        features.let { null }
    } else {
        host?.reviewsSupported ?: (GIT_REVIEW_FEATURE in features)
    }

    CompareRunsScreen(
        groupId = groupId,
        store = store,
        runner = host?.runner,
        files = files,
        reviewsSupported = reviewsSupported,
        machines = machines,
        sessions = sessions,
        mutes = mutes,
        onBack = navigator::back,
        onOpenSession = { target ->
            navigator.navigate(ChatRoute(target.machineId, target.sessionId, kind = ConversationKind.Agent))
        },
        onSelectGroup = { nextId ->
            navigator.navigate(CompareRunsRoute(nextId))
        },
        onGoAgents = {
            navigator.navigate(AgentsRoute)
        },
    )
}
