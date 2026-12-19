package persona.feature.agents.workspaceboard

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import kotlinx.coroutines.launch
import persona.core.moduleapi.SecondaryAction
import persona.core.moduleapi.SecondaryAction.*
import persona.core.moduleapi.SecondaryPlacementRegion
import persona.core.moduleapi.rememberSecondaryPlacement
import persona.core.contracts.Interaction
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.Todo
import persona.core.contracts.WorkspaceBoardAction
import persona.core.contracts.WorkspaceBoardCard
import persona.core.contracts.WorkspaceBoardCardChange
import persona.core.contracts.WorkspaceBoardColumn
import persona.core.contracts.WorkspaceBoardMutation
import persona.core.contracts.WorkspaceBoardState
import persona.core.contracts.api.AgentDirectories
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.WorkspaceBoardApi
import persona.core.designsystem.JAction
import persona.core.designsystem.JActionSheet
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JChip
import persona.core.designsystem.JEmptyState
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JLoading
import persona.core.designsystem.JMenu
import persona.core.designsystem.JPage
import persona.core.designsystem.JSearchField
import persona.core.designsystem.JSegment
import persona.core.designsystem.JSegmented
import persona.core.designsystem.JTextButton
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.core.domain.sort.AgentPreferences
import persona.core.domain.workspaceboard.WorkspaceBoardIndex
import persona.core.domain.workspaceboard.buildWorkspaceAutoLanes
import persona.core.domain.workspaceboard.columnBoardCards
import persona.feature.agents.R

private sealed interface BoardNameEdit {
    data object AddColumn : BoardNameEdit
    data class RenameColumn(val column: WorkspaceBoardColumn) : BoardNameEdit
    data class RenameCard(val card: WorkspaceBoardCard) : BoardNameEdit
}

/**
 * Top-level Workspace Board screen gated by `workspace_board` setting (`web/src/views/WorkspaceBoard.tsx`):
 * - While disabled or checking the switch, ZERO board/catalog polling requests are issued.
 * - Setting read failure shows a Retry notice rather than infinite loading.
 * - Older hubs returning 404/409/501 on settings degrade gracefully and fall back to board support detection.
 */
@Composable
fun WorkspaceBoardScreen(
    settingStore: WorkspaceBoardSettingStore,
    api: WorkspaceBoardApi?,
    connection: HubConnection?,
    machines: List<Machine>,
    sessions: List<Session>,
    todos: List<Todo>,
    pendingCards: Map<SessionKey, List<Interaction>>,
    mutes: AgentPreferences,
    scopeKey: String,
    browseDirectories: (suspend (machineId: String, path: String) -> AgentDirectories)? = null,
    onBack: (() -> Unit)? = null,
    onOpenAgent: (SessionKey) -> Unit = {},
    onOpenTodo: (String) -> Unit = {},
    onOpenNewAgent: (WorkspaceBoardCard) -> Unit = {},
    onOpenSettings: (() -> Unit)? = null,
) {
    val setting by settingStore.state.collectAsStateWithLifecycle()

    LaunchedEffect(settingStore, scopeKey) {
        settingStore.ensureLoaded()
    }

    when {
        setting.enabled == true && api != null -> {
            WorkspaceBoardActivePane(
                api = api,
                connection = connection,
                setting = setting,
                machines = machines,
                sessions = sessions,
                todos = todos,
                pendingCards = pendingCards,
                mutes = mutes,
                scopeKey = scopeKey,
                browseDirectories = browseDirectories,
                onBack = onBack,
                onOpenAgent = onOpenAgent,
                onOpenTodo = onOpenTodo,
                onOpenNewAgent = onOpenNewAgent,
                onOpenSettings = onOpenSettings,
                onDisableBoard = if (setting.canWrite && !setting.unsupported) {
                    { settingStore.setEnabled(false) }
                } else {
                    null
                },
            )
        }
        else -> {
            JPage(
                title = stringResource(R.string.agents_workspace_board_title),
                onBack = onBack,
            ) { innerPadding ->
                Box(
                    modifier = Modifier
                        .fillMaxSize()
                        .padding(innerPadding)
                        .padding(Tokens.Space.page),
                    contentAlignment = Alignment.Center,
                ) {
                    when {
                        setting.enabled == false -> {
                            WorkspaceBoardOffNotice(
                                canWrite = setting.canWrite,
                                saving = setting.saving,
                                onEnable = { settingStore.setEnabled(true) },
                                onOpenSettings = onOpenSettings,
                            )
                        }
                        setting.error != null -> {
                            JEmptyState(
                                title = stringResource(R.string.agents_workspace_board_switch_failed),
                                description = setting.error.orEmpty(),
                                icon = PersonaIcons.error,
                                action = {
                                    JButton(
                                        text = stringResource(R.string.agents_workspace_board_retry),
                                        onClick = { settingStore.refresh() },
                                        kind = JButtonKind.Secondary,
                                        icon = PersonaIcons.retry,
                                        loading = setting.loading,
                                        modifier = Modifier.testTag("workspaceBoard.settingRetry"),
                                    )
                                },
                                modifier = Modifier.testTag("workspaceBoard.settingError"),
                            )
                        }
                        else -> {
                            JLoading(
                                text = stringResource(R.string.agents_workspace_board_loading_setting),
                                modifier = Modifier.testTag("workspaceBoard.settingLoading"),
                            )
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun WorkspaceBoardOffNotice(
    canWrite: Boolean,
    saving: Boolean,
    onEnable: () -> Unit,
    onOpenSettings: (() -> Unit)?,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    JEmptyState(
        title = stringResource(R.string.agents_workspace_board_off_title),
        description = stringResource(R.string.agents_workspace_board_off_body),
        icon = PersonaIcons.space,
        action = {
            Column(
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                if (canWrite) {
                    JButton(
                        text = stringResource(R.string.agents_workspace_board_enable_action),
                        onClick = onEnable,
                        kind = JButtonKind.Primary,
                        icon = PersonaIcons.space,
                        loading = saving,
                        enabled = !saving,
                        modifier = Modifier.testTag("workspaceBoard.enableButton"),
                    )
                } else {
                    Text(
                        text = stringResource(R.string.agents_workspace_board_setting_readonly),
                        style = type.caption,
                        color = palette.ink3,
                    )
                }
                if (onOpenSettings != null) {
                    JButton(
                        text = stringResource(R.string.agents_workspace_board_open_settings),
                        onClick = onOpenSettings,
                        kind = JButtonKind.Secondary,
                        icon = PersonaIcons.settings,
                        modifier = Modifier.testTag("workspaceBoard.openSettingsButton"),
                    )
                }
            }
        },
        modifier = Modifier.testTag("workspaceBoard.offNotice"),
    )
}

@Composable
private fun WorkspaceBoardActivePane(
    api: WorkspaceBoardApi,
    connection: HubConnection?,
    setting: WorkspaceBoardSettingState,
    machines: List<Machine>,
    sessions: List<Session>,
    todos: List<Todo>,
    pendingCards: Map<SessionKey, List<Interaction>>,
    mutes: AgentPreferences,
    scopeKey: String,
    browseDirectories: (suspend (machineId: String, path: String) -> AgentDirectories)?,
    onBack: (() -> Unit)?,
    onOpenAgent: (SessionKey) -> Unit,
    onOpenTodo: (String) -> Unit,
    onOpenNewAgent: (WorkspaceBoardCard) -> Unit,
    onOpenSettings: (() -> Unit)?,
    onDisableBoard: (() -> Unit)?,
) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val controller = remember(api, connection, scopeKey) {
        WorkspaceBoardController(api = api, connection = connection, scope = scope)
    }
    DisposableEffect(controller) {
        controller.start()
        onDispose { controller.stop() }
    }

    val uiState by controller.state.collectAsStateWithLifecycle()
    val board = uiState.board
    val disabled = uiState.busy || uiState.readonly

    var viewMode by remember(scopeKey) { mutableStateOf(WorkspaceBoardPrefs.readViewMode(context)) }
    var search by remember(scopeKey) { mutableStateOf("") }
    var selectedMachineId by remember(scopeKey) { mutableStateOf("") }
    var archived by remember(scopeKey) { mutableStateOf(false) }
    var selecting by remember(scopeKey) { mutableStateOf(false) }
    var selectedIds by remember(scopeKey) { mutableStateOf(emptySet<String>()) }
    var topMenuOpen by remember { mutableStateOf(false) }
    var detailCardId by remember { mutableStateOf<String?>(null) }
    var menuCard by remember { mutableStateOf<WorkspaceBoardCard?>(null) }
    var menuColumn by remember { mutableStateOf<WorkspaceBoardColumn?>(null) }
    var bindingColumn by remember { mutableStateOf<WorkspaceBoardColumn?>(null) }
    var nameEdit by remember { mutableStateOf<BoardNameEdit?>(null) }
    var deletingColumn by remember { mutableStateOf<WorkspaceBoardColumn?>(null) }
    var activityOpen by remember { mutableStateOf(false) }

    val index = remember(machines, sessions, uiState.discovery.workspaces) {
        WorkspaceBoardIndex(machines, sessions, uiState.discovery.workspaces)
    }
    val shownByColumn = remember(board, search, selectedMachineId, archived) {
        board?.columns?.associate { col ->
            col.id to columnBoardCards(board, col.id, search = search, machineId = selectedMachineId, archived = archived)
        }.orEmpty()
    }
    val visibleCardIds = remember(shownByColumn) {
        shownByColumn.values.flatten().mapTo(LinkedHashSet()) { it.id }
    }
    val bulkAllowed = viewMode == WorkspaceBoardViewMode.Manual && board?.batchCards == true && !uiState.readonly
    LaunchedEffect(bulkAllowed, uiState.busy, visibleCardIds) {
        if (uiState.busy) return@LaunchedEffect
        if (!bulkAllowed) {
            selecting = false
            selectedIds = emptySet()
        } else {
            val pruned = selectedIds.filterTo(LinkedHashSet()) { it in visibleCardIds }
            if (pruned.size != selectedIds.size) selectedIds = pruned
        }
    }

    val selectedCards = remember(board, selectedIds) {
        board?.cards?.filter { it.id in selectedIds }.orEmpty()
    }
    val autoLanes = remember(viewMode, board, index, sessions, todos, search, selectedMachineId, archived, mutes, pendingCards) {
        if (viewMode != WorkspaceBoardViewMode.Auto || board == null) emptyList()
        else buildWorkspaceAutoLanes(
            board = board,
            index = index,
            sessions = sessions,
            todos = todos,
            search = search,
            machineId = selectedMachineId,
            archived = archived,
            mutes = mutes,
            pendingCards = pendingCards,
        )
    }

    val machineFilterOptions = remember(machines, board) {
        val ids = LinkedHashSet<String>()
        machines.forEach { ids.add(it.id) }
        board?.cards?.forEach { ids.add(it.machineId) }
        ids.map { id -> id to (index.machineOf(id)?.displayName?.ifBlank { id } ?: id) }
    }

    fun changeView(next: WorkspaceBoardViewMode) {
        viewMode = next
        WorkspaceBoardPrefs.writeViewMode(context, next)
        if (next == WorkspaceBoardViewMode.Auto) {
            selecting = false
            selectedIds = emptySet()
        }
    }

    fun submitMutation(mutation: WorkspaceBoardMutation, onSuccess: () -> Unit = {}) {
        scope.launch {
            if (controller.mutate(mutation)) onSuccess()
        }
    }

    val placement = rememberSecondaryPlacement(SecondaryPlacementRegion.AgentsBoard)
    JPage(
        title = stringResource(R.string.agents_workspace_board_title),
        onBack = onBack,
        actions = {
            JIconButton(
                icon = PersonaIcons.retry,
                contentDescription = stringResource(R.string.agents_workspace_board_refresh),
                onClick = { scope.launch { controller.refresh(fresh = true) } },
                enabled = !uiState.busy,
                raised = false,
                modifier = Modifier.testTag("workspaceBoard.refreshButton"),
            )
            Box {
                JIconButton(
                    icon = PersonaIcons.moreMenu,
                    contentDescription = stringResource(R.string.agents_workspace_board_more_actions),
                    onClick = { topMenuOpen = true },
                    raised = false,
                    modifier = Modifier.testTag("workspaceBoard.moreButton"),
                )
                val topActions = buildList {
                    if (viewMode == WorkspaceBoardViewMode.Manual && board != null && !disabled) {
                        add(
                            JAction(
                                label = stringResource(R.string.agents_workspace_board_add_column),
                                icon = PersonaIcons.add,
                                onClick = {
                                    topMenuOpen = false
                                    nameEdit = BoardNameEdit.AddColumn
                                },
                            ),
                        )
                    }
                    if (bulkAllowed && !selecting && placement.shown(BoardSelect)) {
                        add(
                            JAction(
                                label = stringResource(R.string.agents_workspace_board_select_cards),
                                icon = PersonaIcons.done,
                                enabled = visibleCardIds.isNotEmpty() && !uiState.busy,
                                onClick = {
                                    topMenuOpen = false
                                    selectedIds = emptySet()
                                    selecting = true
                                },
                            ),
                        )
                    }
                    if (board?.activity == true) {
                        add(
                            JAction(
                                label = stringResource(R.string.agents_workspace_board_activity),
                                icon = PersonaIcons.time,
                                onClick = {
                                    topMenuOpen = false
                                    activityOpen = true
                                },
                            ),
                        )
                    }
                    add(
                        JAction(
                            label = stringResource(
                                if (archived) R.string.agents_workspace_board_back_to_board
                                else R.string.agents_workspace_board_archived,
                            ),
                            icon = PersonaIcons.archive,
                            checked = archived,
                            onClick = {
                                topMenuOpen = false
                                archived = !archived
                            },
                        ),
                    )
                    if (onDisableBoard != null) {
                        add(
                            JAction(
                                label = stringResource(R.string.agents_workspace_board_disable_action),
                                icon = PersonaIcons.close,
                                separatorBefore = true,
                                enabled = !setting.saving,
                                onClick = {
                                    topMenuOpen = false
                                    onDisableBoard()
                                },
                            ),
                        )
                    }
                }
                JMenu(
                    expanded = topMenuOpen,
                    onDismiss = { topMenuOpen = false },
                    actions = topActions,
                )
            }
        },
    ) { innerPadding ->
        Column(
            modifier = Modifier
                .fillMaxSize()
                .padding(innerPadding)
                .testTag("workspaceBoard.activePane"),
        ) {
            WorkspaceBoardControlsHeader(
                viewMode = viewMode,
                onViewChange = ::changeView,
                search = search,
                onSearchChange = { search = it },
                machineOptions = machineFilterOptions,
                selectedMachineId = selectedMachineId,
                onSelectMachine = { selectedMachineId = it },
                archived = archived,
                onToggleArchived = { archived = !archived },
                showBulkEntry = bulkAllowed && !selecting && placement.pinned(BoardSelect),
                bulkEntryEnabled = !uiState.busy && visibleCardIds.isNotEmpty(),
                onStartBulk = {
                    selectedIds = emptySet()
                    selecting = true
                },
                showActivity = board?.activity == true,
                onOpenActivity = { activityOpen = true },
            )

            WorkspaceBoardStatusBanners(
                uiState = uiState,
                viewMode = viewMode,
                disabled = disabled,
                index = index,
                onSwitchToAuto = { changeView(WorkspaceBoardViewMode.Auto) },
                onUndo = { scope.launch { controller.undo() } },
            )

            if (selecting && board != null) {
                WorkspaceBoardBulkBar(
                    board = board,
                    selectedCards = selectedCards,
                    visibleCount = visibleCardIds.size,
                    archived = archived,
                    busy = uiState.busy,
                    onSelectAll = { selectedIds = visibleCardIds },
                    onClear = { selectedIds = emptySet() },
                    onDone = {
                        selecting = false
                        selectedIds = emptySet()
                    },
                    onBulkMove = { targetColumnId ->
                        val changes = selectedCards.map { WorkspaceBoardCardChange(id = it.id, columnId = targetColumnId) }
                        submitMutation(
                            WorkspaceBoardMutation(
                                revision = board.revision,
                                action = WorkspaceBoardAction.BATCH_CARDS,
                                changes = changes,
                            ),
                            onSuccess = { selectedIds = emptySet() },
                        )
                    },
                    onBulkPin = { pin ->
                        val changes = selectedCards.map { WorkspaceBoardCardChange(id = it.id, pinned = pin) }
                        submitMutation(
                            WorkspaceBoardMutation(
                                revision = board.revision,
                                action = WorkspaceBoardAction.BATCH_CARDS,
                                changes = changes,
                            ),
                            onSuccess = { selectedIds = emptySet() },
                        )
                    },
                    onBulkArchive = { archiveNext ->
                        val changes = selectedCards.map { WorkspaceBoardCardChange(id = it.id, archived = archiveNext) }
                        submitMutation(
                            WorkspaceBoardMutation(
                                revision = board.revision,
                                action = WorkspaceBoardAction.BATCH_CARDS,
                                changes = changes,
                            ),
                            onSuccess = { selectedIds = emptySet() },
                        )
                    },
                )
            }

            when {
                uiState.loading && board == null -> {
                    Box(modifier = Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                        JLoading(text = stringResource(R.string.agents_workspace_board_loading))
                    }
                }
                uiState.unsupported && board == null -> {
                    Box(modifier = Modifier.fillMaxSize().padding(Tokens.Space.page), contentAlignment = Alignment.Center) {
                        JEmptyState(
                            title = stringResource(R.string.agents_workspace_board_unsupported_title),
                            description = stringResource(R.string.agents_workspace_board_unsupported_body),
                            icon = PersonaIcons.space,
                            action = onOpenSettings?.let { open ->
                                {
                                    JButton(
                                        text = stringResource(R.string.agents_workspace_board_open_settings),
                                        onClick = open,
                                        kind = JButtonKind.Secondary,
                                        icon = PersonaIcons.settings,
                                    )
                                }
                            },
                            modifier = Modifier.testTag("workspaceBoard.unsupportedNotice"),
                        )
                    }
                }
                board == null -> {
                    Box(modifier = Modifier.fillMaxSize().padding(Tokens.Space.page), contentAlignment = Alignment.Center) {
                        JEmptyState(
                            title = stringResource(R.string.agents_workspace_board_unavailable),
                            description = uiState.error,
                            icon = PersonaIcons.error,
                            action = {
                                JButton(
                                    text = stringResource(R.string.agents_workspace_board_retry),
                                    onClick = { scope.launch { controller.refresh(fresh = true) } },
                                    kind = JButtonKind.Secondary,
                                    icon = PersonaIcons.retry,
                                )
                            },
                        )
                    }
                }
                viewMode == WorkspaceBoardViewMode.Auto -> {
                    WorkspaceBoardAutoView(
                        lanes = autoLanes,
                        index = index,
                        disabled = disabled,
                        onOpenCard = { detailCardId = it.id },
                        onCardMenu = { menuCard = it },
                        onOpenAgent = onOpenAgent,
                        onOpenTodo = onOpenTodo,
                        onOpenNewAgent = onOpenNewAgent,
                        onToggleArchive = { card ->
                            submitMutation(
                                WorkspaceBoardMutation(
                                    revision = board.revision,
                                    action = WorkspaceBoardAction.UPDATE_CARD,
                                    id = card.id,
                                    archived = !card.archived,
                                ),
                            )
                        },
                        modifier = Modifier.weight(1f),
                    )
                }
                else -> {
                    WorkspaceBoardManualView(
                        board = board,
                        shownByColumn = shownByColumn,
                        index = index,
                        archived = archived,
                        hasFilter = search.isNotBlank() || selectedMachineId.isNotEmpty(),
                        disabled = disabled,
                        selecting = selecting,
                        selectedIds = selectedIds,
                        onToggleSelect = { card ->
                            if (selecting && !disabled && card.id in visibleCardIds) {
                                selectedIds = if (card.id in selectedIds) selectedIds - card.id else selectedIds + card.id
                            }
                        },
                        onOpenCard = { detailCardId = it.id },
                        onCardMenu = { menuCard = it },
                        onColumnMenu = { menuColumn = it },
                        onBindWorkspace = { bindingColumn = it },
                        modifier = Modifier.weight(1f),
                    )
                }
            }
        }
    }

    if (board != null) {
        WorkspaceBoardOverlays(
            board = board,
            uiState = uiState,
            index = index,
            machines = machines,
            api = api,
            detailCardId = detailCardId,
            menuCard = menuCard,
            menuColumn = menuColumn,
            bindingColumn = bindingColumn,
            nameEdit = nameEdit,
            deletingColumn = deletingColumn,
            activityOpen = activityOpen,
            browseDirectories = browseDirectories,
            onDismissDetail = { detailCardId = null },
            onOpenDetail = { detailCardId = it },
            onDismissCardMenu = { menuCard = null },
            onOpenCardMenu = { menuCard = it },
            onDismissColumnMenu = { menuColumn = null },
            onDismissBind = { bindingColumn = null },
            onEditName = { nameEdit = it },
            onDeleteColumn = { deletingColumn = it },
            onDismissActivity = { activityOpen = false },
            onSubmitMutation = ::submitMutation,
            onOpenAgent = onOpenAgent,
            onOpenNewAgent = onOpenNewAgent,
        )
    }
}

@Composable
private fun WorkspaceBoardControlsHeader(
    viewMode: WorkspaceBoardViewMode,
    onViewChange: (WorkspaceBoardViewMode) -> Unit,
    search: String,
    onSearchChange: (String) -> Unit,
    machineOptions: List<Pair<String, String>>,
    selectedMachineId: String,
    onSelectMachine: (String) -> Unit,
    archived: Boolean,
    onToggleArchived: () -> Unit,
    showBulkEntry: Boolean,
    bulkEntryEnabled: Boolean,
    onStartBulk: () -> Unit,
    showActivity: Boolean,
    onOpenActivity: () -> Unit,
) {
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .padding(horizontal = Tokens.Space.page, vertical = Tokens.Space.xs),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            JSegmented(
                options = listOf(
                    JSegment(stringResource(R.string.agents_workspace_board_view_auto)),
                    JSegment(stringResource(R.string.agents_workspace_board_view_manual)),
                ),
                selected = if (viewMode == WorkspaceBoardViewMode.Auto) 0 else 1,
                onSelect = { idx ->
                    onViewChange(if (idx == 0) WorkspaceBoardViewMode.Auto else WorkspaceBoardViewMode.Manual)
                },
                compact = true,
                modifier = Modifier.testTag("workspaceBoard.viewToggle"),
            )
            if (showActivity) {
                JTextButton(
                    text = stringResource(R.string.agents_workspace_board_activity),
                    onClick = onOpenActivity,
                    icon = PersonaIcons.time,
                    modifier = Modifier.testTag("workspaceBoard.activityButton"),
                )
            }
            if (showBulkEntry) {
                JTextButton(
                    text = stringResource(R.string.agents_workspace_board_select_cards),
                    onClick = onStartBulk,
                    enabled = bulkEntryEnabled,
                    icon = PersonaIcons.done,
                    modifier = Modifier.testTag("workspaceBoard.selectCardsButton"),
                )
            }
        }

        JSearchField(
            query = search,
            onQueryChange = onSearchChange,
            placeholder = stringResource(R.string.agents_workspace_board_search_placeholder),
            modifier = Modifier.fillMaxWidth().testTag("workspaceBoard.searchField"),
        )

        Row(
            modifier = Modifier.fillMaxWidth().horizontalScroll(rememberScrollState()),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            JChip(
                text = stringResource(R.string.agents_workspace_board_all_machines),
                selected = selectedMachineId.isEmpty(),
                onClick = { onSelectMachine("") },
            )
            machineOptions.forEach { (id, label) ->
                JChip(
                    text = label,
                    selected = selectedMachineId == id,
                    onClick = { onSelectMachine(if (selectedMachineId == id) "" else id) },
                )
            }
            JChip(
                text = stringResource(R.string.agents_workspace_board_archived),
                selected = archived,
                onClick = onToggleArchived,
                icon = PersonaIcons.archive,
                modifier = Modifier.testTag("workspaceBoard.archivedChip"),
            )
        }
    }
}

@Composable
private fun WorkspaceBoardStatusBanners(
    uiState: WorkspaceBoardUiState,
    viewMode: WorkspaceBoardViewMode,
    disabled: Boolean,
    index: WorkspaceBoardIndex,
    onSwitchToAuto: () -> Unit,
    onUndo: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type

    if (uiState.canUndo) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .background(palette.surfaceOpaque)
                .padding(horizontal = Tokens.Space.page, vertical = Tokens.Space.xs)
                .testTag("workspaceBoard.undoBanner"),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(
                text = stringResource(R.string.agents_workspace_board_bulk_updated),
                style = type.caption,
                color = palette.ink2,
                modifier = Modifier.weight(1f),
            )
            JButton(
                text = stringResource(R.string.agents_workspace_board_bulk_undo),
                onClick = onUndo,
                kind = JButtonKind.Secondary,
                size = JButtonSize.Small,
                icon = PersonaIcons.undo,
                enabled = !disabled,
                modifier = Modifier.testTag("workspaceBoard.undoButton"),
            )
        }
    }

    if (uiState.board != null) {
        if (viewMode == WorkspaceBoardViewMode.Manual) {
            Text(
                text = stringResource(R.string.agents_workspace_board_auto_promo),
                style = type.caption,
                color = palette.accent,
                modifier = Modifier
                    .fillMaxWidth()
                    .background(palette.accentSoft)
                    .clickable(enabled = !uiState.busy, onClick = onSwitchToAuto)
                    .padding(horizontal = Tokens.Space.page, vertical = Tokens.Space.xs),
            )
        } else {
            Text(
                text = stringResource(R.string.agents_workspace_board_auto_hint),
                style = type.caption,
                color = palette.ink2,
                modifier = Modifier
                    .fillMaxWidth()
                    .background(palette.sunken)
                    .padding(horizontal = Tokens.Space.page, vertical = Tokens.Space.xs),
            )
        }
    }

    if (uiState.readonly) {
        Text(
            text = stringResource(R.string.agents_workspace_board_readonly),
            style = type.caption,
            color = palette.ink2,
            modifier = Modifier
                .fillMaxWidth()
                .background(palette.sunken)
                .padding(horizontal = Tokens.Space.page, vertical = Tokens.Space.xs),
        )
    }

    if (uiState.conflictReloaded) {
        Text(
            text = stringResource(R.string.agents_workspace_board_conflict_reloaded),
            style = type.caption,
            color = palette.danger.text,
            modifier = Modifier
                .fillMaxWidth()
                .background(palette.danger.tint)
                .padding(horizontal = Tokens.Space.page, vertical = Tokens.Space.xs),
        )
    } else if (uiState.error.isNotEmpty() && uiState.board != null) {
        Text(
            text = uiState.error,
            style = type.caption,
            color = palette.danger.text,
            modifier = Modifier
                .fillMaxWidth()
                .background(palette.danger.tint)
                .padding(horizontal = Tokens.Space.page, vertical = Tokens.Space.xs),
        )
    }

    if (uiState.discoveryError.isNotEmpty() || uiState.discovery.errors.isNotEmpty()) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .background(palette.needsYou.tint)
                .padding(horizontal = Tokens.Space.page, vertical = Tokens.Space.xs),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
        ) {
            if (uiState.discoveryError.isNotEmpty()) {
                Text(
                    text = stringResource(R.string.agents_workspace_board_discovery_failed, uiState.discoveryError),
                    style = type.caption,
                    color = palette.needsYou.text,
                )
            }
            uiState.discovery.errors.forEach { err ->
                val machineLabel = index.machineOf(err.machineId)?.displayName?.ifBlank { err.machineId } ?: err.machineId
                Text(
                    text = stringResource(R.string.agents_workspace_board_machine_error, machineLabel, err.error),
                    style = type.caption,
                    color = palette.needsYou.text,
                )
            }
            Text(
                text = stringResource(R.string.agents_workspace_board_discovery_kept),
                style = type.caption,
                color = palette.needsYou.text,
            )
        }
    }
}

@Composable
private fun WorkspaceBoardOverlays(
    board: WorkspaceBoardState,
    uiState: WorkspaceBoardUiState,
    index: WorkspaceBoardIndex,
    machines: List<Machine>,
    api: WorkspaceBoardApi,
    detailCardId: String?,
    menuCard: WorkspaceBoardCard?,
    menuColumn: WorkspaceBoardColumn?,
    bindingColumn: WorkspaceBoardColumn?,
    nameEdit: BoardNameEdit?,
    deletingColumn: WorkspaceBoardColumn?,
    activityOpen: Boolean,
    browseDirectories: (suspend (machineId: String, path: String) -> AgentDirectories)?,
    onDismissDetail: () -> Unit,
    onOpenDetail: (String) -> Unit,
    onDismissCardMenu: () -> Unit,
    onOpenCardMenu: (WorkspaceBoardCard) -> Unit,
    onDismissColumnMenu: () -> Unit,
    onDismissBind: () -> Unit,
    onEditName: (BoardNameEdit?) -> Unit,
    onDeleteColumn: (WorkspaceBoardColumn?) -> Unit,
    onDismissActivity: () -> Unit,
    onSubmitMutation: (WorkspaceBoardMutation, () -> Unit) -> Unit,
    onOpenAgent: (SessionKey) -> Unit,
    onOpenNewAgent: (WorkspaceBoardCard) -> Unit,
) {
    val placement = rememberSecondaryPlacement(SecondaryPlacementRegion.AgentsBoard)
    val detailCard = detailCardId?.let { id -> board.cards.firstOrNull { it.id == id } }
    if (detailCard != null) {
        val pinned = if (uiState.readonly || uiState.busy) emptyList() else placement.menu(
            workspaceCardActions(board, detailCard, onDismissDetail, onEditName, onSubmitMutation)
                .filter { (action, _) -> action != null && placement.pinned(action) },
        )
        WorkspaceCardDetailSheet(
            card = detailCard,
            columnTitle = board.columns.firstOrNull { it.id == detailCard.columnId }?.title.orEmpty(),
            machine = index.machineOf(detailCard.machineId),
            workspace = index.workspaceOf(detailCard),
            sessions = index.sessionsOf(detailCard),
            activityEnabled = board.activity,
            api = api,
            boardRevision = board.revision,
            readonly = uiState.readonly,
            onDismiss = onDismissDetail,
            onOpenAgent = onOpenAgent,
            onOpenNewAgent = onOpenNewAgent,
            onOpenMenu = { onOpenCardMenu(detailCard) },
            pinnedActions = pinned,
        )
    }

    menuCard?.let { card ->
        val actions = workspaceCardActions(board, card, onDismissCardMenu, onEditName, onSubmitMutation)
        val menu = placement.menu(actions.filter { (action, _) -> action == null || placement.more(action) })
        if (menu.isNotEmpty()) JActionSheet(actions = menu, onDismiss = onDismissCardMenu, title = card.title)
    }

    menuColumn?.let { col ->
        val pos = board.columns.indexOfFirst { it.id == col.id }
        val actions = placement.menu(listOf(
            BoardRename to JAction(
                label = stringResource(R.string.agents_workspace_board_rename_column),
                icon = PersonaIcons.edit,
                onClick = {
                    onDismissColumnMenu()
                    onEditName(BoardNameEdit.RenameColumn(col))
                },
            ),
            BoardReorder to JAction(
                label = stringResource(R.string.agents_workspace_board_move_left),
                icon = PersonaIcons.back,
                enabled = pos > 0,
                onClick = {
                    onDismissColumnMenu()
                    onSubmitMutation(
                        WorkspaceBoardMutation(
                            revision = board.revision,
                            action = WorkspaceBoardAction.MOVE_COLUMN,
                            id = col.id,
                            beforeId = board.columns.getOrNull(pos - 1)?.id,
                        ),
                    ) {}
                },
            ),
            BoardReorder to JAction(
                label = stringResource(R.string.agents_workspace_board_move_right),
                icon = PersonaIcons.forward,
                enabled = pos in 0 until board.columns.lastIndex,
                onClick = {
                    onDismissColumnMenu()
                    onSubmitMutation(
                        WorkspaceBoardMutation(
                            revision = board.revision,
                            action = WorkspaceBoardAction.MOVE_COLUMN,
                            id = col.id,
                            beforeId = board.columns.getOrNull(pos + 2)?.id,
                        ),
                    ) {}
                },
            ),
            null to JAction(
                label = stringResource(R.string.agents_workspace_board_delete_column),
                icon = PersonaIcons.delete,
                destructive = true,
                enabled = board.columns.size > 1,
                separatorBefore = true,
                onClick = {
                    onDismissColumnMenu()
                    onDeleteColumn(col)
                },
            ),
        ))
        JActionSheet(actions = actions, onDismiss = onDismissColumnMenu, title = col.title)
    }

    bindingColumn?.let { col ->
        WorkspaceBindSheet(
            column = col,
            board = board,
            workspaces = uiState.discovery.workspaces,
            machines = machines,
            busy = uiState.busy,
            readonly = uiState.readonly,
            error = uiState.error,
            browseDirectories = browseDirectories,
            onDismiss = onDismissBind,
            onSubmit = { mutation ->
                onSubmitMutation(mutation) { onDismissBind() }
            },
        )
    }

    nameEdit?.let { edit ->
        val (titleRes, initial) = when (edit) {
            BoardNameEdit.AddColumn -> R.string.agents_workspace_board_add_column to ""
            is BoardNameEdit.RenameColumn -> R.string.agents_workspace_board_rename_column to edit.column.title
            is BoardNameEdit.RenameCard -> R.string.agents_workspace_board_rename_card to edit.card.title
        }
        WorkspaceNameDialog(
            title = stringResource(titleRes),
            initialValue = initial,
            busy = uiState.busy,
            onDismiss = { onEditName(null) },
            onConfirm = { newTitle ->
                val mutation = when (edit) {
                    BoardNameEdit.AddColumn -> WorkspaceBoardMutation(
                        revision = board.revision,
                        action = WorkspaceBoardAction.ADD_COLUMN,
                        title = newTitle,
                    )
                    is BoardNameEdit.RenameColumn -> WorkspaceBoardMutation(
                        revision = board.revision,
                        action = WorkspaceBoardAction.UPDATE_COLUMN,
                        id = edit.column.id,
                        title = newTitle,
                    )
                    is BoardNameEdit.RenameCard -> WorkspaceBoardMutation(
                        revision = board.revision,
                        action = WorkspaceBoardAction.UPDATE_CARD,
                        id = edit.card.id,
                        title = newTitle,
                    )
                }
                onSubmitMutation(mutation) { onEditName(null) }
            },
        )
    }

    deletingColumn?.let { col ->
        WorkspaceDeleteColumnDialog(
            column = col,
            otherColumns = board.columns.filter { it.id != col.id },
            hasCards = board.cards.any { it.columnId == col.id },
            busy = uiState.busy,
            onDismiss = { onDeleteColumn(null) },
            onConfirm = { moveTo ->
                onSubmitMutation(
                    WorkspaceBoardMutation(
                        revision = board.revision,
                        action = WorkspaceBoardAction.DELETE_COLUMN,
                        id = col.id,
                        moveTo = moveTo,
                    ),
                ) { onDeleteColumn(null) }
            },
        )
    }

    if (board.activity && activityOpen) {
        WorkspaceActivitySheet(
            api = api,
            cards = board.cards,
            boardRevision = board.revision,
            onDismiss = onDismissActivity,
            onOpenCard = { cardId ->
                onDismissActivity()
                onOpenDetail(cardId)
            },
        )
    }
}

@Composable
private fun workspaceCardActions(
    board: WorkspaceBoardState,
    card: WorkspaceBoardCard,
    onDismissCardMenu: () -> Unit,
    onEditName: (BoardNameEdit?) -> Unit,
    onSubmitMutation: (WorkspaceBoardMutation, () -> Unit) -> Unit,
): List<Pair<SecondaryAction?, JAction>> {
    val peers = columnBoardCards(board, card.columnId, archived = card.archived).filter { it.pinned == card.pinned }
    val pos = peers.indexOfFirst { it.id == card.id }
    return buildList {
        add(
            BoardRename to JAction(
                label = stringResource(R.string.agents_workspace_board_rename_card),
                icon = PersonaIcons.edit,
                onClick = {
                    onDismissCardMenu()
                    onEditName(BoardNameEdit.RenameCard(card))
                },
            ),
        )
        add(
            BoardPin to JAction(
                label = stringResource(
                    if (card.pinned) R.string.agents_workspace_board_unpin else R.string.agents_workspace_board_pin,
                ),
                icon = PersonaIcons.pin,
                onClick = {
                    onDismissCardMenu()
                    onSubmitMutation(
                        WorkspaceBoardMutation(
                            revision = board.revision,
                            action = WorkspaceBoardAction.UPDATE_CARD,
                            id = card.id,
                            pinned = !card.pinned,
                        ),
                    ) {}
                },
            ),
        )
        add(
            BoardReorder to JAction(
                label = stringResource(R.string.agents_workspace_board_move_up),
                icon = PersonaIcons.queueUp,
                enabled = pos > 0,
                onClick = {
                    onDismissCardMenu()
                    onSubmitMutation(
                        WorkspaceBoardMutation(
                            revision = board.revision,
                            action = WorkspaceBoardAction.MOVE_CARD,
                            id = card.id,
                            columnId = card.columnId,
                            beforeId = peers.getOrNull(pos - 1)?.id,
                        ),
                    ) {}
                },
            ),
        )
        add(
            BoardReorder to JAction(
                label = stringResource(R.string.agents_workspace_board_move_down),
                icon = PersonaIcons.queueDown,
                enabled = pos in 0 until peers.lastIndex,
                onClick = {
                    onDismissCardMenu()
                    onSubmitMutation(
                        WorkspaceBoardMutation(
                            revision = board.revision,
                            action = WorkspaceBoardAction.MOVE_CARD,
                            id = card.id,
                            columnId = card.columnId,
                            beforeId = peers.getOrNull(pos + 2)?.id,
                        ),
                    ) {}
                },
            ),
        )
        board.columns.filter { it.id != card.columnId }.forEach { target ->
            add(
                BoardMove to JAction(
                    label = stringResource(R.string.agents_workspace_board_move_to, target.title),
                    icon = PersonaIcons.space,
                    onClick = {
                        onDismissCardMenu()
                        onSubmitMutation(
                            WorkspaceBoardMutation(
                                revision = board.revision,
                                action = WorkspaceBoardAction.MOVE_CARD,
                                id = card.id,
                                columnId = target.id,
                            ),
                        ) {}
                    },
                ),
            )
        }
        add(
            null to JAction(
                label = stringResource(
                    if (card.archived) R.string.agents_workspace_board_restore_card
                    else R.string.agents_workspace_board_archive_card,
                ),
                icon = if (card.archived) PersonaIcons.undo else PersonaIcons.archive,
                separatorBefore = true,
                onClick = {
                    onDismissCardMenu()
                    onSubmitMutation(
                        WorkspaceBoardMutation(
                            revision = board.revision,
                            action = WorkspaceBoardAction.UPDATE_CARD,
                            id = card.id,
                            archived = !card.archived,
                        ),
                    ) {}
                },
            ),
        )
    }
}
