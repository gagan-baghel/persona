package persona.feature.terminal

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.res.Resources
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalResources
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.style.TextOverflow
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import androidx.lifecycle.repeatOnLifecycle
import androidx.lifecycle.viewmodel.compose.viewModel
import persona.core.contracts.SessionKey
import persona.core.contracts.api.HomeShellFailureKind
import persona.core.contracts.api.TerminalTransport
import persona.core.contracts.generated.UIPlacementVisibility
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.JAction
import persona.core.designsystem.JActionSheet
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JDialog
import persona.core.designsystem.JDivider
import persona.core.designsystem.JEmptyState
import persona.core.designsystem.JIcon
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JMenu
import persona.core.designsystem.JNotice
import persona.core.designsystem.JPage
import persona.core.designsystem.JSpinner
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.LocalAppStyleStore
import persona.core.designsystem.LocalIsSidebarRoot
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.pagePadding
import persona.core.moduleapi.SecondaryAction
import persona.core.moduleapi.SecondaryPlacementRegion
import persona.core.moduleapi.rememberSecondaryPlacement
import persona.core.navigation.MachineDetailRoute
import persona.core.navigation.MachinesRoute
import persona.core.navigation.Navigator
import persona.core.navigation.PendingPaste
import persona.core.navigation.PendingTerminalPaste
import persona.core.navigation.TerminalPanesRoute
import persona.core.designsystem.R as DesignR

private data class HomeTabMenuTarget(val machineId: String, val shell: HomeShell, val hostKind: String)
private data class HomeCloseConfirmTarget(val machineId: String, val shell: HomeShell, val hostKind: String, val stop: TabCloseStop)

/** Banner shown above the Home Terminal after consuming a chat's "Put in terminal" command. */
sealed interface HomePendingPasteBanner {
    val message: String

    data class Pasted(override val message: String) : HomePendingPasteBanner
    data class CopiedInstead(override val message: String, val command: String) : HomePendingPasteBanner
}

/**
 * Native Terminal home space (`HomeTerminalRoute`, docs/integrations/terminal.md "Home space"):
 * one-step personal shell entry with computer switcher, My terminals strip, tab rename & safe close,
 * device-local saved commands, and plain-language degraded states.
 */
@Composable
fun HomeTerminalScreen(
    model: HomeTerminalViewModel,
    navigator: Navigator,
    transportFor: (SessionKey) -> TerminalTransport?,
    preferencesForTerminal: (() -> TerminalPreferences)? = null,
    initialPasteBanner: HomePendingPasteBanner? = null,
) {
    val state by model.state.collectAsStateWithLifecycle()
    val lifecycle = LocalLifecycleOwner.current.lifecycle
    LaunchedEffect(model, lifecycle) {
        lifecycle.repeatOnLifecycle(Lifecycle.State.RESUMED) { model.poll() }
    }

    val context = LocalContext.current.applicationContext
    val feedback = LocalAppFeedback.current
    val resources = LocalResources.current
    var pasteBanner by remember { mutableStateOf(initialPasteBanner) }
    val pendingPaste by PendingTerminalPaste.current.collectAsStateWithLifecycle()
    LaunchedEffect(model, feedback, resources) {
        model.events.collect { event ->
            when (event) {
                is HomeTerminalEvent.TabRenamed ->
                    feedback?.notice(resources.getString(R.string.terminal_panes_tab_renamed), FeedbackStyle.Success)
                is HomeTerminalEvent.RenameTabFailed ->
                    feedback?.notice(resources.getString(R.string.terminal_panes_rename_failed, event.error), FeedbackStyle.Error)
                HomeTerminalEvent.TabClosed ->
                    feedback?.notice(resources.getString(R.string.terminal_panes_tab_closed), FeedbackStyle.Success)
                is HomeTerminalEvent.CloseTabFailed ->
                    feedback?.notice(resources.getString(R.string.terminal_panes_close_tab_failed, event.error), FeedbackStyle.Error)
            }
        }
    }

    val resolution = state.resolution
    LaunchedEffect(resolution) {
        when (resolution) {
            is HomeTerminalResolution.Show -> model.noteShown(resolution.machineId, resolution.terminalId)
            is HomeTerminalResolution.Create -> model.autoOpenIfNeeded(resolution.machineId)
            else -> Unit
        }
    }

    var showComputerPicker by remember { mutableStateOf(false) }
    var tabMenuTarget by remember { mutableStateOf<HomeTabMenuTarget?>(null) }
    var renameTarget by remember { mutableStateOf<HomeTabMenuTarget?>(null) }
    var closeConfirmTarget by remember { mutableStateOf<HomeCloseConfirmTarget?>(null) }

    val onBack: (() -> Unit)? = if (LocalIsSidebarRoot.current) null else navigator::back
    val newPlacement = rememberSecondaryPlacement(SecondaryPlacementRegion.Terminal).choice(SecondaryAction.TerminalNew)
    val homeSpace = state.homeSpace
    val canRenameTab = state.canWrite && homeSpace?.abilities?.rename == true
    val canCloseTab = state.canWrite && homeSpace?.abilities?.closeTab == true
    val hasTabActions = canRenameTab || canCloseTab
    val currentMid = state.currentMachineId
    val currentComputerName = state.currentComputer?.name ?: currentMid.orEmpty()
    val currentShell = state.shownTerminalId?.let { id -> state.shells.firstOrNull { it.id == id } }

    fun copyAndReportFallback(command: String, reasonText: String) {
        copyTerminalText(context, command)
        val fullMessage = resources.getString(R.string.terminal_put_copied_instead, reasonText)
        pasteBanner = HomePendingPasteBanner.CopiedInstead(fullMessage, command)
        feedback?.notice(fullMessage, FeedbackStyle.Info)
    }

    LaunchedEffect(pendingPaste, resolution) {
        val pending = pendingPaste ?: return@LaunchedEffect
        val missed = missedPendingPaste(resolution, pending) ?: return@LaunchedEffect
        if (PendingTerminalPaste.take(pending)) {
            copyAndReportFallback(pending.text, missedPasteReasonText(resources, missed, pending.computerName))
        }
    }

    val stripHeader: @Composable () -> Unit = {
        if (resolution != HomeTerminalResolution.HubOutdated) {
            HomeTerminalStripBar(
                computerName = state.currentComputer?.name ?: stringResource(R.string.terminal_home_choose_computer),
                hasComputers = state.computers.isNotEmpty(),
                shells = state.shells,
                selectedId = state.shownTerminalId,
                opening = state.isOpeningCurrent,
                closingTabIds = state.closingTabIds,
                hasTabActions = hasTabActions,
                canAdd = state.canAdd,
                newPlacement = newPlacement,
                onPickComputer = { showComputerPicker = true },
                onSelectShell = { shell ->
                    pasteBanner = null
                    currentMid?.let { mid -> model.selectShell(mid, shell.id) }
                },
                onTabMenu = { shell ->
                    if (currentMid != null && homeSpace != null) {
                        tabMenuTarget = HomeTabMenuTarget(currentMid, shell, homeSpace.host.kind)
                    }
                },
                onAdd = {
                    currentMid?.let { mid -> model.openShell(mid, reuse = false, atTerminal = state.shownTerminalId) }
                },
            )
        }
        pasteBanner?.let { banner ->
            HomePendingPasteNoticeBar(
                banner = banner,
                onCopy = { cmd ->
                    copyTerminalText(context, cmd)
                    feedback?.notice(resources.getString(R.string.terminal_put_copied), FeedbackStyle.Success)
                },
                onDismiss = { pasteBanner = null },
            )
        }
        val activeFailure = state.openFailure
        if (resolution is HomeTerminalResolution.Show &&
            activeFailure != null &&
            activeFailure.machineId == resolution.machineId &&
            activeFailure.atTerminal == resolution.terminalId
        ) {
            HomeOpenFailureBanner(
                failure = activeFailure,
                computerName = currentComputerName,
                onOpenComputer = { navigator.navigate(MachineDetailRoute(activeFailure.machineId)) },
                onRetry = { model.openShell(activeFailure.machineId, reuse = activeFailure.reuse, atTerminal = activeFailure.atTerminal) },
            )
        }
    }

    val allTabsAction: @Composable () -> Unit = {
        JIconButton(
            icon = PersonaIcons.moreMenu,
            contentDescription = stringResource(R.string.terminal_home_all_tabs),
            onClick = { navigator.navigate(TerminalPanesRoute) },
        )
    }

    val shownKey = (resolution as? HomeTerminalResolution.Show)?.let { SessionKey(it.machineId, it.terminalId) }
    val shownTransport = shownKey?.let(transportFor)

    if (shownKey != null && shownTransport != null) {
        val styleStore = LocalAppStyleStore.current
        val termPrefs = remember(context, styleStore, preferencesForTerminal) {
            preferencesForTerminal?.invoke() ?: SharedTerminalPreferences(context, styleStore)
        }
        val terminalModel = viewModel(key = "home-terminal:${shownKey.machineId}:${shownKey.sessionId}") {
            TerminalViewModel(shownKey, shownTransport, preferences = termPrefs)
        }
        val terminalState by terminalModel.state.collectAsStateWithLifecycle()
        LaunchedEffect(pendingPaste, shownKey, terminalState, state.listings, state.shells) {
            val pending = pendingPaste ?: return@LaunchedEffect
            if (pending.machineId != shownKey.machineId || pending.terminalId != shownKey.sessionId) return@LaunchedEffect
            val listing = state.listings[pending.machineId]?.response
            val pane = findListedPane(listing, pending.terminalId)
            val step = evaluatePendingPaste(
                PendingPasteFacts(
                    typing = terminalState.driving || terminalState.fitted,
                    canBracketedPaste = terminalState.driving,
                    wantsDrive = terminalState.drive,
                    control = pendingPasteControlOf(terminalState),
                    listed = pane != null,
                    foreground = effectivePasteForeground(pane),
                    lines = pending.lines,
                    fresh = pending.fresh,
                ),
            )
            if (step == PendingPasteStep.Wait) return@LaunchedEffect
            if (!PendingTerminalPaste.take(pending)) return@LaunchedEffect
            val tabLabel = state.shells.firstOrNull { it.id == pending.terminalId }?.label?.trim()
                ?.takeIf(String::isNotEmpty)
                ?: resources.getString(R.string.terminal_home_title)
            when (step) {
                PendingPasteStep.Paste -> {
                    val sent = terminalModel.pasteCommandWithoutEnter(pending.text, multiline = pending.lines > 1)
                    if (sent) {
                        val msg = resources.getString(R.string.terminal_put_pasted_touch, tabLabel, pending.computerName)
                        pasteBanner = HomePendingPasteBanner.Pasted(msg)
                        feedback?.notice(msg, FeedbackStyle.Success)
                    } else {
                        copyAndReportFallback(
                            pending.text,
                            resources.getString(R.string.terminal_put_why_unreachable, pending.computerName),
                        )
                    }
                }
                is PendingPasteStep.Copy -> {
                    copyAndReportFallback(pending.text, copyPasteReasonText(resources, step.reason, tabLabel))
                }
                PendingPasteStep.Wait -> Unit
            }
        }
        val pageTitle = currentShell?.label?.trim()?.takeIf(String::isNotEmpty)
            ?: stringResource(R.string.terminal_home_title)
        val savedCommandsController = SavedCommandsController(
            commands = state.savedCommands,
            onAdd = model::addSavedCommand,
            onUpdate = model::updateSavedCommand,
            onRemove = model::removeSavedCommand,
            onMove = model::moveSavedCommand,
            onReset = model::resetSavedCommands,
        )
        TerminalPage(
            model = terminalModel,
            onBack = onBack,
            sessionTitle = pageTitle,
            grab = null,
            savedCommands = savedCommandsController,
            extraTopBarActions = allTabsAction,
            headerBelowTopBar = stripHeader,
        )
    } else {
        JPage(
            title = stringResource(R.string.terminal_home_title),
            onBack = onBack,
            actions = { allTabsAction() },
        ) { padding ->
            Column(Modifier.fillMaxSize().padding(padding)) {
                stripHeader()
                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .weight(1f)
                        .verticalScroll(rememberScrollState())
                        .padding(horizontal = pagePadding, vertical = Tokens.Space.l),
                    contentAlignment = Alignment.Center,
                ) {
                    HomeTerminalEmptyState(
                        state = state,
                        onPickComputer = model::selectComputer,
                        onRetryOpen = { mid, reuse -> model.openShell(mid, reuse = reuse, atTerminal = null) },
                        onNewShell = { mid -> model.openShell(mid, reuse = false, atTerminal = null) },
                        onReloadMachine = model::reloadMachine,
                        onRefreshAll = model::refresh,
                        onOpenMachines = { navigator.navigate(MachinesRoute) },
                        onOpenComputer = { mid -> navigator.navigate(MachineDetailRoute(mid)) },
                    )
                }
            }
        }
    }

    if (showComputerPicker && state.computers.isNotEmpty()) {
        val actions = state.computers.map { computer ->
            val isCurrent = computer.id == currentMid
            val reason = if (isCurrent) null else computerUnavailableReason(resources, computer, state.listings[computer.id])
            val label = if (reason != null) "${computer.name} · $reason" else computer.name
            JAction(
                label = label,
                icon = PersonaIcons.machine,
                checked = isCurrent,
                enabled = reason == null,
                onClick = { model.selectComputer(computer.id) },
            )
        }
        JActionSheet(
            actions = actions,
            onDismiss = { showComputerPicker = false },
            title = stringResource(R.string.terminal_home_choose_computer),
            multilineActions = true,
        )
    }

    tabMenuTarget?.let { target ->
        val actions = buildList {
            if (canRenameTab && target.shell.tabId.isNotEmpty()) {
                add(JAction(stringResource(R.string.terminal_panes_rename_tab), PersonaIcons.edit) {
                    renameTarget = target
                })
            }
            if (canCloseTab && target.shell.tabId.isNotEmpty()) {
                add(
                    JAction(
                        label = stringResource(R.string.terminal_panes_close_tab),
                        icon = PersonaIcons.close,
                        destructive = true,
                        separatorBefore = isNotEmpty(),
                    ) {
                        val listing = state.listings[target.machineId]?.response
                        val stop = closeTabStops(listing, target.shell.tabId)
                        if (stop != null) {
                            closeConfirmTarget = HomeCloseConfirmTarget(target.machineId, target.shell, target.hostKind, stop)
                        } else {
                            model.closeTab(target.machineId, target.shell, target.hostKind)
                        }
                    },
                )
            }
        }
        if (actions.isNotEmpty()) {
            val title = target.shell.label.trim().ifEmpty { stringResource(R.string.terminal_home_title) }
            JActionSheet(actions = actions, onDismiss = { tabMenuTarget = null }, title = title)
        } else {
            tabMenuTarget = null
        }
    }

    renameTarget?.let { target ->
        RenameTabSheet(
            initialLabel = target.shell.label,
            busy = false,
            onDismiss = { renameTarget = null },
            onSave = { newLabel ->
                model.renameTab(target.machineId, target.shell.tabId, newLabel, target.hostKind)
                renameTarget = null
            },
        )
    }

    closeConfirmTarget?.let { target ->
        val title = target.shell.label.trim().ifEmpty { stringResource(R.string.terminal_home_title) }
        val detail = when (val stop = target.stop) {
            is TabCloseStop.Agent -> stringResource(R.string.terminal_home_close_running, agentDisplayName(stop.kind))
            is TabCloseStop.Program -> if (stop.name.isNotBlank()) {
                stringResource(R.string.terminal_home_close_running, stop.name)
            } else {
                stringResource(R.string.terminal_home_close_running_unknown)
            }
        }
        JDialog(
            onDismiss = { closeConfirmTarget = null },
            title = stringResource(R.string.terminal_home_close_title, title),
            text = detail,
            destructive = true,
            confirm = stringResource(R.string.terminal_panes_close_tab) to {
                closeConfirmTarget = null
                model.closeTab(target.machineId, target.shell, target.hostKind)
            },
        )
    }
}

@Composable
private fun HomeTerminalStripBar(
    computerName: String,
    hasComputers: Boolean,
    shells: List<HomeShell>,
    selectedId: String?,
    opening: Boolean,
    closingTabIds: Set<String>,
    hasTabActions: Boolean,
    canAdd: Boolean,
    newPlacement: UIPlacementVisibility,
    onPickComputer: () -> Unit,
    onSelectShell: (HomeShell) -> Unit,
    onTabMenu: (HomeShell) -> Unit,
    onAdd: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val shapes = PersonaTheme.shapes
    Column(Modifier.fillMaxWidth().background(palette.background)) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = pagePadding, vertical = Tokens.Space.xs),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Row(
                modifier = Modifier
                    .heightIn(min = Tokens.MinTouch.android)
                    .widthIn(max = Tokens.Size.cardColumn / 2)
                    .clip(shapes.controlShape)
                    .background(palette.sunken)
                    .clickable(enabled = hasComputers, role = Role.Button, onClick = onPickComputer)
                    .padding(horizontal = Tokens.Space.s, vertical = Tokens.Space.xs)
                    .testTag("home-terminal-computer-switcher"),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                JIcon(PersonaIcons.machine, contentDescription = null, size = Tokens.Space.m, tint = palette.ink2, decorative = true)
                Text(
                    text = computerName,
                    style = PersonaTheme.type.caption,
                    color = palette.ink,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f, fill = false),
                )
                JIcon(PersonaIcons.expand, contentDescription = null, size = Tokens.Space.m, tint = palette.ink3, decorative = true)
            }
            MyTerminalsStrip(
                shells = shells,
                selectedId = selectedId,
                opening = opening,
                closingTabIds = closingTabIds,
                hasTabActions = hasTabActions,
                onSelect = onSelectShell,
                onTabMenu = onTabMenu,
                modifier = Modifier.weight(1f),
            )
            if (canAdd && newPlacement == UIPlacementVisibility.Pinned) {
                JIconButton(
                    icon = PersonaIcons.add,
                    contentDescription = stringResource(R.string.terminal_home_new),
                    onClick = onAdd,
                    modifier = Modifier.testTag("home-terminal-new"),
                )
            } else if (canAdd && newPlacement == UIPlacementVisibility.More) {
                var open by remember { mutableStateOf(false) }
                Box {
                    JIconButton(
                        icon = PersonaIcons.moreMenu,
                        contentDescription = stringResource(R.string.terminal_home_new),
                        onClick = { open = true },
                    )
                    JMenu(
                        expanded = open,
                        onDismiss = { open = false },
                        actions = listOf(JAction(stringResource(R.string.terminal_home_new), PersonaIcons.add, onClick = onAdd)),
                    )
                }
            }
        }
        JDivider()
    }
}

@Composable
private fun HomeOpenFailureBanner(
    failure: HomeOpenFailure,
    computerName: String,
    onOpenComputer: () -> Unit,
    onRetry: () -> Unit,
) {
    val message = when (failure.kind) {
        HomeShellFailureKind.NodeOutdated -> stringResource(R.string.terminal_home_outdated_title, computerName)
        HomeShellFailureKind.Forbidden -> stringResource(R.string.terminal_home_forbidden)
        HomeShellFailureKind.Other -> stringResource(R.string.terminal_panes_new_tab_failed, failure.detail)
    }
    val actionLabel = when (failure.kind) {
        HomeShellFailureKind.NodeOutdated -> stringResource(R.string.terminal_home_open_computer, computerName)
        HomeShellFailureKind.Forbidden -> null
        HomeShellFailureKind.Other -> stringResource(R.string.terminal_retry)
    }
    val onAction: (() -> Unit)? = when (failure.kind) {
        HomeShellFailureKind.NodeOutdated -> onOpenComputer
        HomeShellFailureKind.Forbidden -> null
        HomeShellFailureKind.Other -> onRetry
    }
    JNotice(
        text = message,
        modifier = Modifier.padding(horizontal = pagePadding, vertical = Tokens.Space.s),
        status = Status.NeedsYou,
        actionLabel = actionLabel,
        onAction = onAction,
    )
}

@Composable
private fun HomeTerminalEmptyState(
    state: HomeTerminalUiState,
    onPickComputer: (String) -> Unit,
    onRetryOpen: (String, Boolean) -> Unit,
    onNewShell: (String) -> Unit,
    onReloadMachine: (String) -> Unit,
    onRefreshAll: () -> Unit,
    onOpenMachines: () -> Unit,
    onOpenComputer: (String) -> Unit,
) {
    fun computerName(mid: String): String = state.computers.firstOrNull { it.id == mid }?.name ?: mid

    @Composable
    fun openFailureState(failure: HomeOpenFailure) {
        val computer = computerName(failure.machineId)
        when (failure.kind) {
            HomeShellFailureKind.NodeOutdated -> JEmptyState(
                title = stringResource(R.string.terminal_home_outdated_title, computer),
                description = stringResource(R.string.terminal_home_outdated_detail),
                icon = PersonaIcons.machine,
                action = {
                    JButton(
                        text = stringResource(R.string.terminal_home_open_computer, computer),
                        onClick = { onOpenComputer(failure.machineId) },
                        kind = JButtonKind.Secondary,
                    )
                },
            )
            HomeShellFailureKind.Forbidden -> JEmptyState(
                title = stringResource(R.string.terminal_home_forbidden),
                description = "",
                icon = PersonaIcons.locked,
            )
            HomeShellFailureKind.Other -> JEmptyState(
                title = stringResource(R.string.terminal_home_open_failed, computer),
                description = failure.detail,
                icon = PersonaIcons.error,
                action = {
                    JButton(
                        text = stringResource(R.string.terminal_retry),
                        onClick = { onRetryOpen(failure.machineId, failure.reuse) },
                        kind = JButtonKind.Secondary,
                    )
                },
            )
        }
    }

    when (val r = state.resolution) {
        HomeTerminalResolution.HubOutdated -> JEmptyState(
            title = stringResource(R.string.terminal_home_hub_outdated_title),
            description = stringResource(R.string.terminal_home_hub_outdated_detail),
            icon = PersonaIcons.terminal,
        )
        HomeTerminalResolution.NoComputers -> JEmptyState(
            title = stringResource(R.string.terminal_home_no_computers_title),
            description = stringResource(R.string.terminal_home_no_computers_detail),
            icon = PersonaIcons.machine,
            action = {
                JButton(
                    text = stringResource(R.string.terminal_home_choose_computer),
                    onClick = onOpenMachines,
                    kind = JButtonKind.Secondary,
                )
            },
        )
        HomeTerminalResolution.NoneOnline -> JEmptyState(
            title = stringResource(R.string.terminal_home_none_online_title),
            description = stringResource(R.string.terminal_home_none_online_detail),
            icon = PersonaIcons.machine,
        )
        HomeTerminalResolution.NoneCapable -> JEmptyState(
            title = stringResource(R.string.terminal_home_none_capable_title),
            description = stringResource(R.string.terminal_home_none_capable_detail),
            icon = PersonaIcons.machine,
        )
        HomeTerminalResolution.Reading -> HomeTerminalLoadingState(
            label = stringResource(R.string.terminal_home_checking),
            onRetry = onRefreshAll,
        )
        is HomeTerminalResolution.Pick -> Column(
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
            modifier = Modifier.fillMaxWidth(),
        ) {
            JEmptyState(
                title = stringResource(R.string.terminal_home_pick_title),
                description = stringResource(R.string.terminal_home_pick_detail),
                icon = PersonaIcons.machine,
            )
            Column(
                modifier = Modifier.fillMaxWidth(),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                for (computer in r.computers) {
                    JButton(
                        text = computer.name,
                        onClick = { onPickComputer(computer.id) },
                        modifier = Modifier.fillMaxWidth(),
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Medium,
                    )
                }
            }
        }
        is HomeTerminalResolution.Unknown -> JEmptyState(
            title = stringResource(R.string.terminal_home_unknown_title),
            description = stringResource(R.string.terminal_home_unknown_detail),
            icon = PersonaIcons.machine,
        )
        is HomeTerminalResolution.Offline -> JEmptyState(
            title = stringResource(R.string.terminal_home_offline_title, computerName(r.machineId)),
            description = stringResource(R.string.terminal_home_offline_detail),
            icon = PersonaIcons.machine,
        )
        is HomeTerminalResolution.Loading -> HomeTerminalLoadingState(
            label = stringResource(R.string.terminal_home_opening, computerName(r.machineId)),
            onRetry = { onReloadMachine(r.machineId) },
        )
        is HomeTerminalResolution.ReadError -> JEmptyState(
            title = stringResource(R.string.terminal_home_read_failed, computerName(r.machineId)),
            description = r.error,
            icon = PersonaIcons.error,
            action = {
                JButton(
                    text = stringResource(R.string.terminal_retry),
                    onClick = { onReloadMachine(r.machineId) },
                    kind = JButtonKind.Secondary,
                )
            },
        )
        is HomeTerminalResolution.Unsupported -> {
            val computer = computerName(r.machineId)
            when (r.reason) {
                HomeUnavailable.HubOutdated -> JEmptyState(
                    title = stringResource(R.string.terminal_home_hub_outdated_title),
                    description = stringResource(R.string.terminal_home_hub_outdated_detail),
                    icon = PersonaIcons.terminal,
                )
                HomeUnavailable.NodeOutdated -> JEmptyState(
                    title = stringResource(R.string.terminal_home_outdated_title, computer),
                    description = stringResource(R.string.terminal_home_outdated_detail),
                    icon = PersonaIcons.machine,
                    action = {
                        JButton(
                            text = stringResource(R.string.terminal_home_open_computer, computer),
                            onClick = { onOpenComputer(r.machineId) },
                            kind = JButtonKind.Secondary,
                        )
                    },
                )
                HomeUnavailable.OtherEngine -> JEmptyState(
                    title = stringResource(R.string.terminal_home_other_engine_title, computer),
                    description = stringResource(R.string.terminal_home_other_engine_detail),
                    icon = PersonaIcons.machine,
                    action = {
                        JButton(
                            text = stringResource(R.string.terminal_home_open_computer, computer),
                            onClick = { onOpenComputer(r.machineId) },
                            kind = JButtonKind.Secondary,
                        )
                    },
                )
                HomeUnavailable.NoEngine -> JEmptyState(
                    title = stringResource(R.string.terminal_home_no_engine_title, computer),
                    description = stringResource(R.string.terminal_home_no_engine_detail),
                    icon = PersonaIcons.machine,
                    action = {
                        JButton(
                            text = stringResource(R.string.terminal_home_open_computer, computer),
                            onClick = { onOpenComputer(r.machineId) },
                            kind = JButtonKind.Secondary,
                        )
                    },
                )
                HomeUnavailable.Offline -> JEmptyState(
                    title = stringResource(R.string.terminal_home_offline_title, computer),
                    description = stringResource(R.string.terminal_home_offline_detail),
                    icon = PersonaIcons.machine,
                )
                HomeUnavailable.UnknownComputer -> JEmptyState(
                    title = stringResource(R.string.terminal_home_unknown_title),
                    description = stringResource(R.string.terminal_home_unknown_detail),
                    icon = PersonaIcons.machine,
                )
                HomeUnavailable.Loading -> HomeTerminalLoadingState(
                    label = stringResource(R.string.terminal_home_opening, computer),
                    onRetry = { onReloadMachine(r.machineId) },
                )
            }
        }
        is HomeTerminalResolution.Closed -> {
            val failure = state.openFailure?.takeIf { it.machineId == r.machineId }
            if (failure != null) {
                openFailureState(failure)
            } else {
                JEmptyState(
                    title = stringResource(R.string.terminal_home_closed_title),
                    description = stringResource(R.string.terminal_home_closed_detail, computerName(r.machineId)),
                    icon = PersonaIcons.terminal,
                    action = if (state.canWrite) {
                        {
                            JButton(
                                text = stringResource(R.string.terminal_home_new),
                                onClick = { onNewShell(r.machineId) },
                                kind = JButtonKind.Primary,
                                loading = r.machineId in state.openingMachineIds,
                                enabled = r.machineId !in state.openingMachineIds,
                            )
                        }
                    } else null,
                )
            }
        }
        is HomeTerminalResolution.Create -> {
            val failure = state.openFailure?.takeIf { it.machineId == r.machineId }
            if (failure != null) {
                openFailureState(failure)
            } else {
                HomeTerminalLoadingState(
                    label = stringResource(R.string.terminal_home_opening, computerName(r.machineId)),
                    onRetry = { onRetryOpen(r.machineId, true) },
                )
            }
        }
        is HomeTerminalResolution.Show -> Unit
    }
}

@Composable
private fun HomeTerminalLoadingState(label: String, onRetry: () -> Unit) {
    Column(
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
    ) {
        JSpinner()
        Text(
            text = label,
            style = PersonaTheme.type.callout,
            color = PersonaTheme.palette.ink2,
        )
        Spacer(Modifier.height(Tokens.Space.xs))
        JButton(
            text = stringResource(R.string.terminal_retry),
            onClick = onRetry,
            kind = JButtonKind.Quiet,
            size = JButtonSize.Small,
        )
    }
}

private fun computerUnavailableReason(
    resources: Resources,
    computer: HomeTerminalComputer,
    listing: HomeTerminalListing?,
): String? {
    if (!computer.supportsHomeSpace) return resources.getString(R.string.terminal_home_reason_hub_outdated)
    if (!computer.online) return resources.getString(R.string.terminal_home_reason_offline)
    val response = listing?.response
    if (response == null) {
        return resources.getString(
            if (listing?.error != null) R.string.terminal_home_reason_read_failed
            else R.string.terminal_home_reason_reading,
        )
    }
    return when (homeUnavailable(response)) {
        null -> null
        HomeUnavailable.NodeOutdated -> resources.getString(R.string.terminal_home_reason_outdated)
        HomeUnavailable.OtherEngine -> resources.getString(R.string.terminal_home_reason_other_engine)
        HomeUnavailable.NoEngine -> resources.getString(R.string.terminal_home_reason_no_engine)
        HomeUnavailable.HubOutdated -> resources.getString(R.string.terminal_home_reason_hub_outdated)
        HomeUnavailable.Offline, HomeUnavailable.UnknownComputer -> resources.getString(R.string.terminal_home_reason_offline)
        HomeUnavailable.Loading -> resources.getString(R.string.terminal_home_reason_reading)
    }
}

private fun agentDisplayName(kind: String): String = when (kind.lowercase()) {
    "claude" -> "Claude Code" // i18n-ignore: product name
    "codex" -> "Codex" // i18n-ignore: product name
    "agy", "antigravity" -> "Antigravity" // i18n-ignore: product name
    else -> kind
}

@Composable
internal fun HomePendingPasteNoticeBar(
    banner: HomePendingPasteBanner,
    onCopy: (String) -> Unit,
    onDismiss: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val status = when (banner) {
        is HomePendingPasteBanner.Pasted -> Status.Idle
        is HomePendingPasteBanner.CopiedInstead -> Status.NeedsYou
    }
    val icon = when (banner) {
        is HomePendingPasteBanner.Pasted -> PersonaIcons.terminal
        is HomePendingPasteBanner.CopiedInstead -> PersonaIcons.info
    }
    val iconTint = when (banner) {
        is HomePendingPasteBanner.Pasted -> palette.accent
        is HomePendingPasteBanner.CopiedInstead -> palette.status(status).dot
    }
    JCard(
        modifier = modifier
            .fillMaxWidth()
            .padding(horizontal = pagePadding, vertical = Tokens.Space.s)
            .testTag("home-terminal-paste-banner"),
        status = status,
        padding = Tokens.Space.m,
    ) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                JIcon(
                    icon = icon,
                    contentDescription = null,
                    size = Tokens.Size.iconS,
                    tint = iconTint,
                    decorative = true,
                )
                Text(
                    text = banner.message,
                    style = PersonaTheme.type.callout,
                    color = palette.ink,
                    modifier = Modifier.weight(1f),
                )
                JIconButton(
                    icon = PersonaIcons.close,
                    contentDescription = stringResource(DesignR.string.designsystem_close),
                    onClick = onDismiss,
                    modifier = Modifier.testTag("home-terminal-paste-dismiss"),
                )
            }
            if (banner is HomePendingPasteBanner.CopiedInstead) {
                JButton(
                    text = stringResource(R.string.terminal_put_copy),
                    onClick = { onCopy(banner.command) },
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Small,
                    icon = PersonaIcons.copy,
                    modifier = Modifier.testTag("home-terminal-paste-copy"),
                )
            }
        }
    }
}

private fun copyTerminalText(context: Context, text: String) {
    val clipboard = context.getSystemService(ClipboardManager::class.java) ?: return
    clipboard.setPrimaryClip(ClipData.newPlainText("command", text))
}

private fun copyPasteReasonText(
    resources: Resources,
    reason: PendingPasteCopyReason,
    tabLabel: String,
): String = when (reason) {
    PendingPasteCopyReason.Busy -> resources.getString(R.string.terminal_put_why_busy, tabLabel)
    PendingPasteCopyReason.Watching -> resources.getString(R.string.terminal_put_why_watching, tabLabel)
    is PendingPasteCopyReason.Program -> resources.getString(R.string.terminal_put_why_program, reason.program, tabLabel)
    PendingPasteCopyReason.Lines -> resources.getString(R.string.terminal_put_why_lines, tabLabel)
}

private fun missedPasteReasonText(
    resources: Resources,
    missed: PendingPasteMissedReason,
    computerName: String,
): String = when (missed) {
    PendingPasteMissedReason.Gone -> resources.getString(R.string.terminal_put_why_gone, computerName)
    PendingPasteMissedReason.Offline -> resources.getString(R.string.terminal_put_why_offline, computerName)
    PendingPasteMissedReason.Unreachable -> resources.getString(R.string.terminal_put_why_unreachable, computerName)
}
