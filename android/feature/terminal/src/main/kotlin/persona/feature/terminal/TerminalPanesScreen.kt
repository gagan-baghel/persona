package persona.feature.terminal

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.text.style.TextOverflow
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.repeatOnLifecycle
import persona.core.contracts.generated.UIPlacementVisibility
import persona.core.moduleapi.SecondaryAction
import persona.core.moduleapi.SecondaryPlacementRegion
import persona.core.moduleapi.rememberSecondaryPlacement
import persona.core.contracts.AgentState
import persona.core.contracts.api.PaneGitOp
import persona.core.contracts.api.PaneSplitDirection
import persona.core.contracts.api.isPaneAddress
import persona.core.designsystem.*
import persona.core.designsystem.icons.PhIcons
import persona.core.designsystem.icons.PersonaIcons
import persona.core.navigation.ChatRoute
import persona.core.navigation.HomeTerminalRoute
import persona.core.navigation.Navigator
import persona.core.navigation.TerminalRoute

private data class TabTarget(val machineId: String, val space: TermSpace, val tab: TermTab)
private data class HomeStripTabTarget(val machineId: String, val shell: HomeShell, val hostKind: String, val abilities: persona.core.domain.engines.HostAbilities)
private data class HomeStripCloseConfirmTarget(val target: HomeStripTabTarget, val stop: TabCloseStop)
private data class PaneTarget(val machineId: String, val space: TermSpace, val tab: TermTab, val pane: TermPane)
private data class SpaceTarget(val machineId: String, val space: TermSpace)
private data class GitPushTarget(val machineId: String, val pane: String?, val workspaceId: String?, val kind: String?, val branch: String)

/**
 * "Terminal" (docs/integrations/terminal.md "Standalone terminal"): machine -> workspace -> tab -> pane, agents and plain shells, each opened in the
 * terminal page; "New tab" opens a shell tab in a workspace. A pane with an agent opens by its session (the stream its
 * chat's terminal uses), the others by their address.
 */
@Composable
fun TerminalPanesScreen(model: TerminalPanesViewModel, navigator: Navigator) {
    val state by model.state.collectAsStateWithLifecycle()
    val confirmation by model.confirmation.collectAsStateWithLifecycle()
    val closing by model.closing.collectAsStateWithLifecycle()
    val closingMachine by model.closingMachine.collectAsStateWithLifecycle()
    val acting by model.acting.collectAsStateWithLifecycle()
    val runHereLaunchers by model.runHereLaunchers.collectAsStateWithLifecycle()
    val actionBusy = closing || acting
    var closePane by remember { mutableStateOf<TermPane?>(null) }
    var spaceMenuTarget by remember { mutableStateOf<SpaceTarget?>(null) }
    var tabMenuTarget by remember { mutableStateOf<TabTarget?>(null) }
    var paneMenuTarget by remember { mutableStateOf<PaneTarget?>(null) }
    var renameTabTarget by remember { mutableStateOf<TabTarget?>(null) }
    var closeTabTarget by remember { mutableStateOf<TabTarget?>(null) }
    var homeStripMenuTarget by remember { mutableStateOf<HomeStripTabTarget?>(null) }
    var homeStripRenameTarget by remember { mutableStateOf<HomeStripTabTarget?>(null) }
    var homeStripCloseConfirmTarget by remember { mutableStateOf<HomeStripCloseConfirmTarget?>(null) }
    var runAgentTarget by remember { mutableStateOf<PaneTarget?>(null) }
    var gitPushTarget by remember { mutableStateOf<GitPushTarget?>(null) }
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    LaunchedEffect(model, lifecycle) { lifecycle.repeatOnLifecycle(Lifecycle.State.RESUMED) { model.poll() } }
    val feedback = LocalAppFeedback.current
    val resources = LocalResources.current
    LaunchedEffect(model, feedback, resources, navigator) {
        model.events.collect { event ->
            when (event) {
                is TerminalPanesEvent.Open -> navigator.navigate(TerminalRoute(event.machineId, event.terminal,
                    event.title.ifEmpty { resources.getString(R.string.terminal_panes_untitled) }))
                is TerminalPanesEvent.NewTabFailed -> feedback?.notice(resources.getString(R.string.terminal_panes_new_tab_failed, event.error), FeedbackStyle.Error)
                is TerminalPanesEvent.CloseFailed -> feedback?.notice(resources.getString(R.string.terminal_panes_close_failed, event.error), FeedbackStyle.Error)
                is TerminalPanesEvent.Closed -> feedback?.notice(resources.getQuantityString(R.plurals.terminal_panes_closed, event.count, event.count) +
                    if (event.kept == 0) "" else " " + resources.getQuantityString(R.plurals.terminal_panes_kept, event.kept, event.kept), FeedbackStyle.Success)
                TerminalPanesEvent.NoFinished -> feedback?.notice(resources.getString(R.string.terminal_panes_no_finished))
                is TerminalPanesEvent.SplitCreated -> {
                    val message = resources.getString(R.string.terminal_panes_split_created)
                    val openAction = FeedbackAction(resources.getString(R.string.terminal_panes_open_split)) {
                        navigator.navigate(TerminalRoute(event.machineId, event.terminal,
                            event.title.ifEmpty { resources.getString(R.string.terminal_panes_untitled) }))
                    }
                    if (feedback?.notice(message, openAction, FeedbackStyle.Success) != true) {
                        feedback?.notice(message, FeedbackStyle.Success)
                    }
                }
                is TerminalPanesEvent.SplitFailed -> feedback?.notice(resources.getString(R.string.terminal_panes_split_failed, event.error), FeedbackStyle.Error)
                is TerminalPanesEvent.AgentStarted -> {
                    runAgentTarget = null
                    feedback?.notice(resources.getString(R.string.terminal_panes_started_in_pane, event.displayName), FeedbackStyle.Success)
                    if (event.sessionId.isNotEmpty()) navigator.navigate(ChatRoute(event.machineId, event.sessionId))
                }
                is TerminalPanesEvent.AgentStartFailed -> feedback?.notice(resources.getString(R.string.terminal_panes_start_failed, event.error), FeedbackStyle.Error)
                is TerminalPanesEvent.GitFinished -> feedback?.notice(formatGitOutcome(resources, event.op, event.result), FeedbackStyle.Success)
                is TerminalPanesEvent.GitFailed -> feedback?.notice(formatGitFailure(resources, event.op, event.error), FeedbackStyle.Error)
                TerminalPanesEvent.TabClosed -> {
                    closeTabTarget = null
                    feedback?.notice(resources.getString(R.string.terminal_panes_tab_closed), FeedbackStyle.Success)
                }
                is TerminalPanesEvent.CloseTabFailed -> {
                    closeTabTarget = null
                    feedback?.notice(resources.getString(R.string.terminal_panes_close_tab_failed, event.error), FeedbackStyle.Error)
                }
                TerminalPanesEvent.TabRenamed -> {
                    renameTabTarget = null
                    feedback?.notice(resources.getString(R.string.terminal_panes_tab_renamed), FeedbackStyle.Success)
                }
                is TerminalPanesEvent.RenameTabFailed -> feedback?.notice(resources.getString(R.string.terminal_panes_rename_failed, event.error), FeedbackStyle.Error)
            }
        }
    }
    val untitled = stringResource(R.string.terminal_panes_untitled)
    val myTerminalsTitle = stringResource(R.string.terminal_my_terminals)
    val newPlacement = rememberSecondaryPlacement(SecondaryPlacementRegion.Terminal).choice(SecondaryAction.TerminalNew)
    JListPage(
        title = stringResource(R.string.terminal_panes_title), summary = stringResource(R.string.terminal_panes_summary),
        onBack = if (persona.core.designsystem.LocalIsSidebarRoot.current) null else navigator::back, refreshing = state.busy, onRefresh = model::refresh,
        actions = { JIconButton(PhIcons.ArrowClockwise, stringResource(R.string.terminal_panes_refresh), model::refresh, enabled = !state.busy) },
    ) {
        if (state.machines.isEmpty()) item("empty") {
            JEmptyState(stringResource(R.string.terminal_panes_no_computers), stringResource(R.string.terminal_panes_no_computers_detail),
                icon = PhIcons.TerminalWindow)
        }
        for (entry in state.machines) {
            val machine = entry.machine
            val canWrite = entry.canWrite
            item("machine-${machine.id}", contentType = "machine") {
                Column {
                    JSectionHeader(machine.displayName, trailing = if (machine.online) null else stringResource(R.string.terminal_panes_offline))
                    if (canWrite && hasFinished(entry.listing?.response)) Row(verticalAlignment = Alignment.CenterVertically) {
                        JTextButton(stringResource(R.string.terminal_panes_close_finished),
                            { model.previewFinished(machine.id) }, enabled = !actionBusy)
                        if (closingMachine == machine.id) JSpinner(Modifier.size(Tokens.Space.Standard.l))
                    }
                }
            }
            if (!machine.online) continue
            val listing = entry.listing
            val showMyTerminals = entry.canOpenHome || entry.homeSpace != null
            if (showMyTerminals) {
                val homeSpace = entry.homeSpace
                val homeShellList = homeSpace?.shells.orEmpty()
                val hasStripTabActions = canWrite && homeSpace != null && (homeSpace.abilities.rename || homeSpace.abilities.closeTab)
                item("my-terminals-${machine.id}", contentType = "my-terminals") {
                    MyTerminalsGroupCard(
                        shells = homeShellList,
                        canOpenHome = entry.canOpenHome && canWrite,
                        opening = state.opening != null,
                        openingThis = state.opening == homeSpaceOpeningKey(machine.id),
                        hasTabActions = hasStripTabActions,
                        placement = newPlacement,
                        onOpenPage = { navigator.navigate(HomeTerminalRoute(machineId = machine.id)) },
                        onNewShell = { model.openHomeShell(machine.id, reuse = false) },
                        onSelectShell = { shell ->
                            navigator.navigate(HomeTerminalRoute(machineId = machine.id, terminal = shell.id))
                        },
                        onTabMenu = homeSpace?.let { space ->
                            { shell ->
                                homeStripMenuTarget = HomeStripTabTarget(machine.id, shell, space.host.kind, space.abilities)
                            }
                        },
                    )
                }
            }
            val visibleSpaces = entry.spaces.mapNotNull { space ->
                if (!space.isHome) {
                    space
                } else {
                    // Plain shells of the home space live in the My terminals strip; keep any Agent/Finished rows below.
                    val nonPlainTabs = space.tabs.mapNotNull { tab ->
                        val panes = tab.panes.filter { it.kind != TermPaneKind.Plain }
                        if (panes.isEmpty()) null else tab.copy(panes = panes)
                    }
                    if (nonPlainTabs.isEmpty()) null else space.copy(label = myTerminalsTitle, tabs = nonPlainTabs)
                }
            }
            when {
                listing == null -> item("loading-${machine.id}", contentType = "note") { Note(stringResource(R.string.terminal_panes_loading)) }
                listing.error != null && listing.response == null -> item("error-${machine.id}", contentType = "error") {
                    JNotice(listing.error, status = Status.NeedsYou, actionLabel = stringResource(R.string.terminal_retry), onAction = model::refresh)
                }
                !showMyTerminals && visibleSpaces.isEmpty() -> item("none-${machine.id}", contentType = "note") {
                    val kind = if (canWrite && model.opensNewSpaces(machine.id)) homeShellHost(listing.response) else null
                    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                        Note(stringResource(if (kind == null) R.string.terminal_panes_no_panes_agent else R.string.terminal_panes_no_panes),
                            Modifier.weight(1f))
                        if (kind != null) OpenButton(stringResource(R.string.terminal_panes_new_terminal), opening = state.opening != null,
                            thisOne = state.opening == homeOpeningKey(machine.id, kind), placement = newPlacement) { model.newTerminal(machine.id, kind) }
                    }
                }
            }
            for (space in visibleSpaces) {
                item(spaceItemKey(machine.id, space), contentType = "space") {
                    SpaceHeader(
                        space = space,
                        canWrite = canWrite,
                        opening = state.opening != null,
                        thisOne = state.opening == openingKey(machine.id, space),
                        actionBusy = actionBusy,
                        placement = newPlacement,
                        onNewTab = { model.newTab(machine.id, space) },
                        onActions = if (canWrite && space.canGit) ({ spaceMenuTarget = SpaceTarget(machine.id, space) }) else null,
                    )
                }
                for (tab in space.tabs) {
                    val hasTabActions = canWrite && (tab.canRename || tab.canClose)
                    // A tab named like its workspace, the only one there, needs no heading unless it offers tab actions.
                    if (space.tabs.size > 1 || tab.label != space.label || hasTabActions) {
                        item(tabItemKey(machine.id, space, tab), contentType = "tab") {
                            TabHeader(
                                tab = tab,
                                enabled = !actionBusy,
                                onActions = if (hasTabActions) ({ tabMenuTarget = TabTarget(machine.id, space, tab) }) else null,
                            )
                        }
                    }
                    tab.panes.forEachIndexed { index, pane ->
                        val hasPaneActions = canWrite && (pane.canSplit || pane.canRunHere || pane.canGit)
                        item(paneItemKey(machine.id, space, pane), contentType = "pane") {
                            JGroupItem(GroupPosition.of(index, tab.panes.size)) {
                                PaneRow(
                                    pane = pane,
                                    untitled = untitled,
                                    enabled = !actionBusy,
                                    onActions = if (hasPaneActions) ({ paneMenuTarget = PaneTarget(machine.id, space, tab, pane) }) else null,
                                    onClose = if (canWrite && pane.canClose) ({ closePane = pane }) else null,
                                ) {
                                    // A session's terminal is titled by the session; a pane by its place.
                                    navigator.navigate(TerminalRoute(pane.key.machineId, pane.key.sessionId,
                                        if (pane.key.isPaneAddress) paneTrail(space, tab, pane, untitled) else ""))
                                }
                            }
                        }
                    }
                }
            }
        }
    }
    spaceMenuTarget?.let { target ->
        val gitSection = gitSectionLabel(target.space.branch)
        val actions = listOf(
            JAction(stringResource(R.string.terminal_git_fetch), PersonaIcons.retry, enabled = !actionBusy, section = gitSection) {
                model.runGitAction(target.machineId, PaneGitOp.Fetch, workspaceId = target.space.id, kind = target.space.host.ifEmpty { null })
            },
            JAction(stringResource(R.string.terminal_git_pull), PersonaIcons.down, enabled = !actionBusy) {
                model.runGitAction(target.machineId, PaneGitOp.Pull, workspaceId = target.space.id, kind = target.space.host.ifEmpty { null })
            },
            JAction(stringResource(R.string.terminal_git_push), PersonaIcons.send, enabled = !actionBusy) {
                gitPushTarget = GitPushTarget(target.machineId, pane = null, workspaceId = target.space.id,
                    kind = target.space.host.ifEmpty { null }, branch = target.space.branch)
            },
        )
        JActionSheet(actions = actions, onDismiss = { spaceMenuTarget = null }, title = target.space.label)
    }
    tabMenuTarget?.let { target ->
        val actions = buildList {
            if (target.tab.canRename) {
                add(JAction(stringResource(R.string.terminal_panes_rename_tab), PersonaIcons.edit, enabled = !actionBusy) {
                    renameTabTarget = target
                })
            }
            if (target.tab.canClose) {
                add(JAction(stringResource(R.string.terminal_panes_close_tab), PersonaIcons.close, destructive = true,
                    enabled = !actionBusy, separatorBefore = isNotEmpty()) {
                    closeTabTarget = target
                })
            }
        }
        if (actions.isNotEmpty()) {
            JActionSheet(actions = actions, onDismiss = { tabMenuTarget = null }, title = target.tab.label)
        } else {
            tabMenuTarget = null
        }
    }
    paneMenuTarget?.let { target ->
        val pane = target.pane
        val gitSection = gitSectionLabel(target.space.branch)
        val actions = buildList {
            if (pane.canSplit) {
                add(JAction(stringResource(R.string.terminal_panes_split_right), PersonaIcons.sidebar, enabled = !actionBusy) {
                    model.splitPane(target.machineId, pane.pane, PaneSplitDirection.Right, target.space.label)
                })
                add(JAction(stringResource(R.string.terminal_panes_split_down), PersonaIcons.space, enabled = !actionBusy) {
                    model.splitPane(target.machineId, pane.pane, PaneSplitDirection.Down, target.space.label)
                })
            }
            if (pane.canRunHere) {
                add(JAction(stringResource(R.string.terminal_panes_run_agent_here), PersonaIcons.agents, enabled = !actionBusy) {
                    model.loadLaunchersForRunHere(target.machineId)
                    runAgentTarget = target
                })
            }
            if (pane.canGit) {
                add(JAction(stringResource(R.string.terminal_git_fetch), PersonaIcons.retry, enabled = !actionBusy, section = gitSection) {
                    model.runGitAction(target.machineId, PaneGitOp.Fetch, pane = pane.pane)
                })
                add(JAction(stringResource(R.string.terminal_git_pull), PersonaIcons.down, enabled = !actionBusy) {
                    model.runGitAction(target.machineId, PaneGitOp.Pull, pane = pane.pane)
                })
                add(JAction(stringResource(R.string.terminal_git_push), PersonaIcons.send, enabled = !actionBusy) {
                    gitPushTarget = GitPushTarget(target.machineId, pane = pane.pane, workspaceId = null, kind = null, branch = target.space.branch)
                })
            }
        }
        if (actions.isNotEmpty()) {
            JActionSheet(actions = actions, onDismiss = { paneMenuTarget = null }, title = paneLabel(pane, untitled))
        } else {
            paneMenuTarget = null
        }
    }
    renameTabTarget?.let { target ->
        RenameTabSheet(
            initialLabel = target.tab.label,
            busy = actionBusy,
            onDismiss = { if (!actionBusy) renameTabTarget = null },
            onSave = { newLabel -> model.renameTab(target.machineId, target.tab.id, newLabel, target.space.host.ifEmpty { null }) },
        )
    }
    closeTabTarget?.let { target ->
        CloseTabDialog(
            tabLabel = target.tab.label,
            paneCount = target.tab.panes.size,
            busy = actionBusy,
            onDismiss = { if (!actionBusy) closeTabTarget = null },
            onConfirm = { model.closeTab(target.machineId, target.tab.id, target.space.host.ifEmpty { null }) },
        )
    }
    homeStripMenuTarget?.let { target ->
        val actions = buildList {
            if (target.abilities.rename && target.shell.tabId.isNotEmpty()) {
                add(JAction(stringResource(R.string.terminal_panes_rename_tab), PersonaIcons.edit, enabled = !actionBusy) {
                    homeStripRenameTarget = target
                })
            }
            if (target.abilities.closeTab && target.shell.tabId.isNotEmpty()) {
                add(
                    JAction(
                        stringResource(R.string.terminal_panes_close_tab),
                        PersonaIcons.close,
                        destructive = true,
                        enabled = !actionBusy,
                        separatorBefore = isNotEmpty(),
                    ) {
                        val response = state.machines.firstOrNull { it.machine.id == target.machineId }?.listing?.response
                        val stop = closeTabStops(response, target.shell.tabId)
                        if (stop != null) {
                            homeStripCloseConfirmTarget = HomeStripCloseConfirmTarget(target, stop)
                        } else {
                            model.closeTab(target.machineId, target.shell.tabId, target.hostKind.ifEmpty { null })
                        }
                    },
                )
            }
        }
        if (actions.isNotEmpty()) {
            val title = target.shell.label.trim().ifEmpty { stringResource(R.string.terminal_home_title) }
            JActionSheet(actions = actions, onDismiss = { homeStripMenuTarget = null }, title = title)
        } else {
            homeStripMenuTarget = null
        }
    }
    homeStripRenameTarget?.let { target ->
        RenameTabSheet(
            initialLabel = target.shell.label,
            busy = actionBusy,
            onDismiss = { if (!actionBusy) homeStripRenameTarget = null },
            onSave = { newLabel ->
                model.renameTab(target.machineId, target.shell.tabId, newLabel, target.hostKind.ifEmpty { null })
                homeStripRenameTarget = null
            },
        )
    }
    homeStripCloseConfirmTarget?.let { confirm ->
        val target = confirm.target
        val title = target.shell.label.trim().ifEmpty { stringResource(R.string.terminal_home_title) }
        val detail = when (val stop = confirm.stop) {
            is TabCloseStop.Agent -> stringResource(R.string.terminal_home_close_running, stop.kind)
            is TabCloseStop.Program -> if (stop.name.isNotBlank()) {
                stringResource(R.string.terminal_home_close_running, stop.name)
            } else {
                stringResource(R.string.terminal_home_close_running_unknown)
            }
        }
        JDialog(
            onDismiss = { if (!actionBusy) homeStripCloseConfirmTarget = null },
            title = stringResource(R.string.terminal_home_close_title, title),
            text = detail,
            destructive = true,
            confirmEnabled = !actionBusy,
            confirmLoading = actionBusy,
            confirm = stringResource(R.string.terminal_panes_close_tab) to {
                homeStripCloseConfirmTarget = null
                model.closeTab(target.machineId, target.shell.tabId, target.hostKind.ifEmpty { null })
            },
        )
    }
    runAgentTarget?.let { target ->
        RunAgentHereSheet(
            state = runHereLaunchers,
            busy = actionBusy,
            onDismiss = { if (!actionBusy) runAgentTarget = null },
            onRun = { launcher, displayName ->
                model.runAgentInPane(target.machineId, target.pane.pane, launcher, displayName)
            },
        )
    }
    gitPushTarget?.let { target ->
        GitPushConfirmDialog(
            branch = target.branch,
            busy = actionBusy,
            onDismiss = { if (!actionBusy) gitPushTarget = null },
            onConfirm = {
                gitPushTarget = null
                model.runGitAction(target.machineId, PaneGitOp.Push, pane = target.pane, workspaceId = target.workspaceId, kind = target.kind)
            },
        )
    }
    closePane?.let { pane ->
        JDialog(onDismiss = { closePane = null }, title = stringResource(R.string.terminal_panes_close_title, paneLabel(pane, untitled)),
            text = stringResource(R.string.terminal_panes_close_detail), destructive = true,
            confirm = stringResource(R.string.terminal_close) to { closePane = null; model.close(pane.key.machineId, pane.pane) })
    }
    confirmation?.let { confirmed ->
        JDialog(onDismiss = model::dismissFinished,
            title = pluralStringResource(R.plurals.terminal_panes_finish_title, confirmed.preview.closed.size, confirmed.preview.closed.size), destructive = true,
            confirmEnabled = !actionBusy,
            confirm = stringResource(R.string.terminal_panes_confirm_close) to model::confirmFinished,
            content = { FinishedPreview(confirmed, untitled) })
    }
}

@Composable
private fun gitSectionLabel(branch: String): String =
    if (branch.isNotBlank()) stringResource(R.string.terminal_git_section_branch, branch)
    else stringResource(R.string.terminal_git_section)

@Composable
internal fun FinishedPreview(confirmed: FinishedConfirmation, untitled: String) {
    Column(Modifier.verticalScroll(androidx.compose.foundation.rememberScrollState()),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        Text(stringResource(R.string.terminal_panes_finish_detail), style = PersonaTheme.type.callout, color = PersonaTheme.palette.ink2)
        confirmed.rows.forEach { row ->
            Column {
                Text(paneLabel(row, untitled), style = PersonaTheme.type.body, color = PersonaTheme.palette.ink)
                Text(paneSubtitle(row), style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2)
            }
        }
        if (confirmed.preview.kept.isNotEmpty()) Text(pluralStringResource(R.plurals.terminal_panes_kept, confirmed.preview.kept.size, confirmed.preview.kept.size),
            style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink2)
    }
}

@Composable
private fun MyTerminalsGroupCard(
    shells: List<HomeShell>,
    canOpenHome: Boolean,
    opening: Boolean,
    openingThis: Boolean,
    hasTabActions: Boolean,
    placement: UIPlacementVisibility,
    onOpenPage: () -> Unit,
    onNewShell: () -> Unit,
    onSelectShell: (HomeShell) -> Unit,
    onTabMenu: ((HomeShell) -> Unit)?,
) {
    JCard(modifier = Modifier.fillMaxWidth().padding(vertical = Tokens.Space.xs)) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
        ) {
            JIcon(
                PersonaIcons.terminal,
                contentDescription = null,
                size = Tokens.Space.l,
                tint = PersonaTheme.palette.accent,
                decorative = true,
            )
            Text(
                text = stringResource(R.string.terminal_my_terminals),
                style = PersonaTheme.type.body,
                color = PersonaTheme.palette.ink,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            if (canOpenHome) {
                if (placement == UIPlacementVisibility.Pinned) {
                    if (openingThis) {
                        JSpinner(Modifier.size(Tokens.Space.Standard.m))
                    } else {
                        JIconButton(
                            icon = PersonaIcons.add,
                            contentDescription = stringResource(R.string.terminal_home_new),
                            enabled = !opening,
                            onClick = onNewShell,
                        )
                    }
                }
                JTextButton(
                    text = stringResource(R.string.terminal_home_open),
                    onClick = onOpenPage,
                )
            }
        }
        if (shells.isNotEmpty()) {
            Spacer(Modifier.height(Tokens.Space.s))
            MyTerminalsStrip(
                shells = shells,
                opening = openingThis,
                hasTabActions = hasTabActions,
                onSelect = onSelectShell,
                onTabMenu = onTabMenu,
                modifier = Modifier.fillMaxWidth(),
            )
        } else if (canOpenHome) {
            Spacer(Modifier.height(Tokens.Space.s))
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                Text(
                    text = stringResource(R.string.terminal_home_strip_empty),
                    style = PersonaTheme.type.caption,
                    color = PersonaTheme.palette.ink3,
                    modifier = Modifier.weight(1f),
                )
            }
        }
    }
}

@Composable
private fun SpaceHeader(
    space: TermSpace,
    canWrite: Boolean,
    opening: Boolean,
    thisOne: Boolean,
    actionBusy: Boolean,
    placement: UIPlacementVisibility,
    onNewTab: () -> Unit,
    onActions: (() -> Unit)?,
) {
    Row(Modifier.fillMaxWidth().padding(top = Tokens.Space.m, bottom = Tokens.Space.xs, start = Tokens.Space.xs),
        verticalAlignment = Alignment.CenterVertically) {
        Column(Modifier.weight(1f)) {
            Text(space.label, style = PersonaTheme.type.body, color = PersonaTheme.palette.ink, maxLines = 1, overflow = TextOverflow.Ellipsis)
            if (space.branch.isNotEmpty()) Text(space.branch, style = PersonaTheme.type.caption, color = PersonaTheme.palette.ink3, maxLines = 1,
                overflow = TextOverflow.Ellipsis)
        }
        Row(verticalAlignment = Alignment.CenterVertically) {
            if (canWrite && space.canOpen) OpenButton(stringResource(R.string.terminal_panes_new_tab), opening, thisOne, placement, onNewTab)
            onActions?.let { open ->
                JIconButton(PersonaIcons.more, stringResource(R.string.terminal_panes_workspace_actions), open, enabled = !actionBusy)
            }
        }
    }
}

@Composable
private fun TabHeader(tab: TermTab, enabled: Boolean, onActions: (() -> Unit)?) {
    Row(
        modifier = Modifier.fillMaxWidth().padding(horizontal = Tokens.Space.xs),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(
            text = stringResource(R.string.terminal_panes_tab, tab.label),
            modifier = Modifier.weight(1f).padding(vertical = Tokens.Space.s),
            style = PersonaTheme.type.caption,
            color = PersonaTheme.palette.ink3,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
        onActions?.let { open ->
            JIconButton(PersonaIcons.more, stringResource(R.string.terminal_panes_tab_actions), open, enabled = enabled)
        }
    }
}

@Composable
private fun OpenButton(label: String, opening: Boolean, thisOne: Boolean, placement: UIPlacementVisibility, onClick: () -> Unit) {
    if (thisOne) {
        JSpinner(Modifier.size(Tokens.Space.Standard.l))
    } else if (placement == UIPlacementVisibility.Pinned) {
        JTextButton(label, onClick, enabled = !opening, icon = PersonaIcons.add)
    } else if (placement == UIPlacementVisibility.More) {
        var open by remember { mutableStateOf(false) }
        Box {
            JIconButton(PersonaIcons.moreMenu, label, { open = true }, enabled = !opening)
            JMenu(open, { open = false }, listOf(JAction(label, PersonaIcons.add, onClick = onClick)))
        }
    }
}

@Composable
private fun PaneRow(
    pane: TermPane,
    untitled: String,
    enabled: Boolean,
    onActions: (() -> Unit)?,
    onClose: (() -> Unit)?,
    onOpen: () -> Unit,
) {
    val status = pane.state?.let(::statusOf)
    val subtitle = paneSubtitle(pane)
    val trailing: (@Composable () -> Unit)? = if (onActions != null || onClose != null) {
        {
            Row(verticalAlignment = Alignment.CenterVertically) {
                onActions?.let { open ->
                    JIconButton(PersonaIcons.more, stringResource(R.string.terminal_panes_pane_actions), open, enabled = enabled)
                }
                onClose?.let { close ->
                    JIconButton(PersonaIcons.close, stringResource(R.string.terminal_close), close, enabled = enabled)
                }
            }
        }
    } else null
    JRow(paneLabel(pane, untitled), subtitle = subtitle.ifEmpty { null }, onClick = onOpen,
        trailing = trailing,
        leading = {
            if (status != null) JStatusDot(status)
            else JIcon(PhIcons.TerminalWindow, null, size = Tokens.Space.l, tint = PersonaTheme.palette.ink2, decorative = true)
        })
}

@Composable
private fun paneLabel(pane: TermPane, untitled: String): String =
    if (pane.finished) stringResource(R.string.terminal_panes_finished, pane.title.ifEmpty { untitled }) else pane.title.ifEmpty { untitled }

@Composable
private fun paneSubtitle(pane: TermPane): String = listOfNotNull(
    if (pane.finished) stringResource(R.string.terminal_panes_untitled) else pane.state?.let(::statusOf)?.localizedLabel,
    pane.detail.ifEmpty { null },
).joinToString(" · ")

@Composable
private fun Note(text: String, modifier: Modifier = Modifier) {
    Text(text, modifier.padding(horizontal = Tokens.Space.xs, vertical = Tokens.Space.s), style = PersonaTheme.type.caption,
        color = PersonaTheme.palette.ink3)
}

private fun statusOf(state: AgentState) = when (state) {
    AgentState.NeedsYou -> Status.NeedsYou; AgentState.Working -> Status.Working
    AgentState.Unread -> Status.Unread; AgentState.Idle -> Status.Idle
    AgentState.Offline -> Status.Offline; AgentState.Unknown -> Status.Unknown
}
