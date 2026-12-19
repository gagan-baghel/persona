package persona.feature.terminal

import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalResources
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.viewmodel.compose.viewModel
import androidx.navigation3.runtime.EntryProviderScope
import androidx.navigation3.runtime.NavKey
import dagger.hilt.EntryPoint
import dagger.hilt.InstallIn
import dagger.hilt.android.EntryPointAccessors
import dagger.hilt.components.SingletonComponent
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.launch
import persona.core.contracts.SessionKey
import persona.core.contracts.api.MachineManagement
import persona.core.contracts.api.PaneGitOp
import persona.core.contracts.api.PaneSplitDirection
import persona.core.contracts.api.SessionsRepository
import persona.core.contracts.api.TerminalAddress
import persona.core.contracts.api.TerminalPanes
import persona.core.contracts.api.TerminalTransport
import persona.core.contracts.api.isPaneAddress
import persona.core.designsystem.FeedbackAction
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.LocalAppStyleStore
import persona.core.domain.engines.HostAbilitiesSnapshot
import persona.core.navigation.HomeTerminalRoute
import persona.core.navigation.Navigator
import persona.core.navigation.TerminalPanesRoute
import persona.core.navigation.TerminalRoute

@EntryPoint
@InstallIn(SingletonComponent::class)
interface TerminalServices { fun terminal(): TerminalTransport }

/**
 * The terminal page, and with [panes] and [sessions] the "Terminal" page that lists every machine's panes (docs/integrations/terminal.md
 * "Standalone terminal"). A pane's terminal comes with its own title in the route; a session's is [title]'s. [routed] gives the
 * terminal of a machine in another hub group (its own hub, its own features); others use [transport].
 */
fun EntryProviderScope<NavKey>.terminalEntries(
    navigator: Navigator,
    transport: TerminalTransport? = null,
    title: (SessionKey) -> String? = { null },
    panes: TerminalPanes? = null,
    sessions: SessionsRepository? = null,
    routed: (SessionKey) -> TerminalTransport? = { null },
    resumer: TerminalResumer? = null,
    machines: MachineManagement? = null,
    hostAbilities: StateFlow<HostAbilitiesSnapshot>? = null,
) {
    entry<TerminalRoute> { route ->
        val context = LocalContext.current.applicationContext
        val styleStore = LocalAppStyleStore.current
        val services = remember(context, transport) { if (transport == null) EntryPointAccessors.fromApplication(context, TerminalServices::class.java) else null }
        val model = viewModel {
            val key = SessionKey(route.machineId, route.sessionId)
            TerminalViewModel(key, routed(key) ?: transport ?: requireNotNull(services).terminal(),
                preferences = SharedTerminalPreferences(context, styleStore), resumer = resumer)
        }
        val pageTitle = route.title.ifEmpty { null } ?: title(model.key) ?: model.key.sessionId
        val paneActions = rememberTerminalPaneQuickActions(
            key = model.key,
            pageTitle = pageTitle,
            panes = panes,
            sessions = sessions,
            hostAbilities = hostAbilities,
            navigator = navigator,
        )
        TerminalPage(
            model,
            navigator::back,
            pageTitle,
            grab = null,
            resumeOnOpen = route.resume,
            paneActions = paneActions,
        )
    }
    if (panes != null && sessions != null) {
        entry<TerminalPanesRoute> {
            val model = viewModel(key = "terminal-panes:${System.identityHashCode(panes)}:${System.identityHashCode(sessions)}:${System.identityHashCode(machines)}") {
                TerminalPanesViewModel(panes, sessions, machines)
            }
            TerminalPanesScreen(model, navigator)
        }
        entry<HomeTerminalRoute> { route ->
            val context = LocalContext.current.applicationContext
            val styleStore = LocalAppStyleStore.current
            val services = remember(context, transport) {
                if (transport == null) EntryPointAccessors.fromApplication(context, TerminalServices::class.java) else null
            }
            val preferences = remember(context, styleStore) { SharedTerminalPreferences(context, styleStore) }
            val model = viewModel(
                key = "home-terminal:${System.identityHashCode(panes)}:${System.identityHashCode(sessions)}:${route.machineId.orEmpty()}:${route.terminal.orEmpty()}",
            ) {
                HomeTerminalViewModel(
                    panes = panes,
                    sessions = sessions,
                    preferences = preferences,
                    initialMachineId = route.machineId,
                    initialTerminalId = route.terminal,
                )
            }
            HomeTerminalScreen(
                model = model,
                navigator = navigator,
                transportFor = { key -> routed(key) ?: transport ?: services?.terminal() },
                preferencesForTerminal = { preferences },
            )
        }
    }
}

@Composable
private fun rememberTerminalPaneQuickActions(
    key: SessionKey,
    pageTitle: String,
    panes: TerminalPanes?,
    sessions: SessionsRepository?,
    hostAbilities: StateFlow<HostAbilitiesSnapshot>?,
    navigator: Navigator,
): TerminalPaneQuickActions? {
    if (panes == null || !panes.lists(key.machineId) || !panes.canWrite(key.machineId)) return null
    val sessionList by (sessions?.sessions ?: remember { MutableStateFlow(emptyList()) }).collectAsStateWithLifecycle()
    val abilitiesSnapshot by (hostAbilities ?: remember { MutableStateFlow(HostAbilitiesSnapshot.EMPTY) }).collectAsStateWithLifecycle()
    val session = remember(sessionList, key) {
        sessionList.firstOrNull { it.key == key }
            ?: if (key.isPaneAddress) {
                val barePane = key.sessionId.removePrefix(TerminalAddress.PREFIX)
                sessionList.firstOrNull { it.machineId == key.machineId && it.paneId == barePane }
            } else null
    }
    val paneId = when {
        key.isPaneAddress -> key.sessionId.removePrefix(TerminalAddress.PREFIX)
        !session?.paneId.isNullOrBlank() -> session.paneId
        else -> null
    } ?: return null
    val abilities = if (session != null) abilitiesSnapshot.forSession(session)
    else abilitiesSnapshot.forHost(key.machineId, paneHostKind(paneId))
    val canClose = key.isPaneAddress && session == null && abilities.closePane
    val branch = session?.branch.orEmpty()
    if (!abilities.split && !abilities.git && !canClose) return null

    val scope = rememberCoroutineScope()
    val feedback = LocalAppFeedback.current
    val resources = LocalResources.current
    var busy by remember(key) { mutableStateOf(false) }

    fun run(block: suspend () -> Unit) {
        if (busy) return
        busy = true
        scope.launch {
            try { block() }
            catch (e: CancellationException) { throw e }
            finally { busy = false }
        }
    }

    return TerminalPaneQuickActions(
        canSplit = abilities.split,
        canGit = abilities.git,
        canClose = canClose,
        branch = branch,
        busy = busy,
        onSplit = { direction: PaneSplitDirection ->
            run {
                try {
                    val result = panes.splitPane(key.machineId, paneId, direction)
                    val targetTerminal = TerminalAddress.key(key.machineId, result.terminal.ifEmpty { result.pane }).sessionId
                    val msg = resources.getString(R.string.terminal_panes_split_created)
                    val open = FeedbackAction(resources.getString(R.string.terminal_panes_open_split)) {
                        navigator.navigate(TerminalRoute(key.machineId, targetTerminal, pageTitle))
                    }
                    if (feedback?.notice(msg, open, FeedbackStyle.Success) != true) {
                        feedback?.notice(msg, FeedbackStyle.Success)
                    }
                } catch (e: CancellationException) {
                    throw e
                } catch (e: Exception) {
                    feedback?.notice(resources.getString(R.string.terminal_panes_split_failed, e.message.orEmpty()), FeedbackStyle.Error)
                }
            }
        },
        onGit = { op: PaneGitOp ->
            run {
                try {
                    val result = panes.gitPaneAction(key.machineId, op, pane = paneId)
                    feedback?.notice(formatGitOutcome(resources, op, result), FeedbackStyle.Success)
                } catch (e: CancellationException) {
                    throw e
                } catch (e: Exception) {
                    feedback?.notice(formatGitFailure(resources, op, e.message.orEmpty()), FeedbackStyle.Error)
                }
            }
        },
        onClosePane = {
            run {
                try {
                    panes.close(key.machineId, paneId)
                    feedback?.notice(resources.getString(R.string.terminal_pane_closed), FeedbackStyle.Success)
                    navigator.back()
                } catch (e: CancellationException) {
                    throw e
                } catch (e: Exception) {
                    feedback?.notice(resources.getString(R.string.terminal_panes_close_failed, e.message.orEmpty()), FeedbackStyle.Error)
                }
            }
        },
    )
}
