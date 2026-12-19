package persona.feature.agents.workspaceboard

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import androidx.lifecycle.compose.collectAsStateWithLifecycle
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.WorkspaceBoardAction
import persona.core.contracts.WorkspaceBoardActivityChange
import persona.core.contracts.WorkspaceBoardActivityField
import persona.core.contracts.WorkspaceBoardActivityKind
import persona.core.contracts.WorkspaceBoardActivitySummary
import persona.core.contracts.WorkspaceBoardActivityValue
import persona.core.contracts.WorkspaceBoardCard
import persona.core.contracts.WorkspaceBoardColumn
import persona.core.contracts.WorkspaceBoardMutation
import persona.core.contracts.WorkspaceBoardState
import persona.core.contracts.api.AgentDirectories
import persona.core.contracts.api.AgentWorkspace
import persona.core.contracts.api.WorkspaceBoardApi
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JChip
import persona.core.designsystem.JDialog
import persona.core.designsystem.JDivider
import persona.core.designsystem.JIcon
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JLoading
import persona.core.designsystem.JSearchField
import persona.core.designsystem.JSegment
import persona.core.designsystem.JSegmented
import persona.core.designsystem.JSheet
import persona.core.designsystem.JStatusDot
import persona.core.designsystem.JTag
import persona.core.designsystem.JTextButton
import persona.core.designsystem.JTextField
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.Tone
import persona.core.designsystem.icons.PersonaIcons
import persona.core.domain.workspaceboard.boundBoardCard
import persona.feature.agents.R

@Composable
internal fun WorkspaceCardDetailSheet(
    card: WorkspaceBoardCard,
    columnTitle: String,
    machine: Machine?,
    workspace: AgentWorkspace?,
    sessions: List<Session>,
    activityEnabled: Boolean,
    api: WorkspaceBoardApi,
    boardRevision: Long,
    readonly: Boolean,
    onDismiss: () -> Unit,
    onOpenAgent: (SessionKey) -> Unit,
    onOpenNewAgent: (WorkspaceBoardCard) -> Unit,
    onOpenMenu: () -> Unit,
    pinnedActions: List<persona.core.designsystem.JAction> = emptyList(),
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val availability = workspaceAvailabilityLabel(machine, workspace)
    val offline = machine?.online == false
    val scope = rememberCoroutineScope()
    val activityController = remember(api, card.id, activityEnabled) {
        if (activityEnabled) WorkspaceBoardActivityController(api, scope, cardId = card.id) else null
    }

    LaunchedEffect(activityController) {
        activityController?.refresh()
    }
    LaunchedEffect(activityController, boardRevision) {
        activityController?.noteRevision(boardRevision)
    }

    JSheet(onDismiss = onDismiss, title = card.title) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .verticalScroll(rememberScrollState())
                .padding(horizontal = Tokens.Space.page, vertical = Tokens.Space.s)
                .testTag("workspaceBoard.cardDetailSheet"),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                Text(text = card.cwd, style = type.codeSmall, color = palette.ink2)
                Row(
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    if (columnTitle.isNotEmpty()) {
                        JTag(text = stringResource(R.string.agents_workspace_board_column_label, columnTitle), tone = Tone.Neutral)
                    }
                    card.branch?.takeIf(String::isNotBlank)?.let { branch ->
                        JTag(text = stringResource(R.string.agents_workspace_board_branch_label, branch), tone = Tone.Neutral)
                    }
                    if (availability != null) {
                        JTag(text = availability, tone = Tone.Neutral)
                    }
                }
            }

            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                JButton(
                    text = stringResource(R.string.agents_workspace_board_new_agent),
                    onClick = { onOpenNewAgent(card) },
                    kind = JButtonKind.Primary,
                    size = JButtonSize.Small,
                    icon = PersonaIcons.add,
                    enabled = !readonly && !offline,
                )
                JButton(
                    text = stringResource(R.string.agents_workspace_board_more_actions),
                    onClick = onOpenMenu,
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Small,
                    icon = PersonaIcons.moreMenu,
                    enabled = !readonly,
                )
            }

            JDivider()

            Text(
                text = stringResource(R.string.agents_workspace_board_agents_here),
                style = type.headline,
                color = palette.ink,
            )
            if (sessions.isEmpty()) {
                Text(
                    text = stringResource(R.string.agents_workspace_board_no_agents_detail),
                    style = type.caption,
                    color = palette.ink3,
                )
            } else {
                Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
                    sessions.forEach { session ->
                        JCard(
                            onClick = { onOpenAgent(session.key) },
                            status = session.agentState.toDesignStatus(),
                            padding = Tokens.Space.m,
                        ) {
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                JStatusDot(status = session.agentState.toDesignStatus())
                                Column(modifier = Modifier.weight(1f)) {
                                    Text(
                                        text = session.title.ifBlank { session.sessionId },
                                        style = type.bodyStrong,
                                        color = palette.ink,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                    session.lastText?.takeIf(String::isNotBlank)?.let { snippet ->
                                        Text(
                                            text = snippet,
                                            style = type.caption,
                                            color = palette.ink3,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                    }
                                }
                                JIcon(
                                    icon = PersonaIcons.forward,
                                    contentDescription = null,
                                    size = Tokens.Size.markS,
                                    tint = palette.ink3,
                                    decorative = true,
                                )
                            }
                        }
                    }
                }
            }

            pinnedActions.forEach { action ->
                JTextButton(action.label, action.onClick, icon = action.icon, enabled = action.enabled)
            }

            if (activityController != null) {
                JDivider()
                Text(
                    text = stringResource(R.string.agents_workspace_board_activity_card_title),
                    style = type.headline,
                    color = palette.ink,
                )
                WorkspaceBoardActivityTimeline(
                    controller = activityController,
                    cardsById = emptyMap(),
                    isCardScoped = true,
                    onOpenCard = null,
                )
            }
        }
    }
}

@Composable
internal fun WorkspaceActivitySheet(
    api: WorkspaceBoardApi,
    cards: List<WorkspaceBoardCard>,
    boardRevision: Long,
    onDismiss: () -> Unit,
    onOpenCard: (String) -> Unit,
) {
    val scope = rememberCoroutineScope()
    val controller = remember(api) { WorkspaceBoardActivityController(api, scope, cardId = null) }
    val cardsById = remember(cards) { cards.associateBy { it.id } }

    LaunchedEffect(controller) {
        controller.refresh()
    }
    LaunchedEffect(controller, boardRevision) {
        controller.noteRevision(boardRevision)
    }

    JSheet(onDismiss = onDismiss, title = stringResource(R.string.agents_workspace_board_activity_title)) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .verticalScroll(rememberScrollState())
                .padding(horizontal = Tokens.Space.page, vertical = Tokens.Space.s)
                .testTag("workspaceBoard.activitySheet"),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            WorkspaceBoardActivityTimeline(
                controller = controller,
                cardsById = cardsById,
                isCardScoped = false,
                onOpenCard = onOpenCard,
            )
        }
    }
}

@Composable
internal fun WorkspaceBoardActivityTimeline(
    controller: WorkspaceBoardActivityController,
    cardsById: Map<String, WorkspaceBoardCard>,
    isCardScoped: Boolean,
    onOpenCard: ((String) -> Unit)?,
) {
    val state by controller.state.collectAsStateWithLifecycle()
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type

    Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.s)) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Text(
                text = stringResource(
                    if (isCardScoped) R.string.agents_workspace_board_activity_card_intro
                    else R.string.agents_workspace_board_activity_intro,
                ),
                style = type.caption,
                color = palette.ink3,
                modifier = Modifier.weight(1f),
            )
            JTextButton(
                text = stringResource(R.string.agents_workspace_board_activity_refresh),
                onClick = controller::refresh,
                enabled = !state.loading,
                icon = PersonaIcons.retry,
            )
        }

        if (state.newer) {
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .clip(PersonaTheme.shapes.controlShape)
                    .background(palette.accentSoft)
                    .padding(Tokens.Space.s),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Text(
                    text = stringResource(R.string.agents_workspace_board_activity_newer),
                    style = type.caption,
                    color = palette.accent,
                    modifier = Modifier.weight(1f),
                )
                JButton(
                    text = stringResource(R.string.agents_workspace_board_activity_show_latest),
                    onClick = controller::refresh,
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Small,
                    enabled = !state.loading,
                )
            }
        }

        if (state.loading && state.entries.isEmpty()) {
            JLoading(text = stringResource(R.string.agents_workspace_board_activity_loading))
        } else if (state.error.isNotEmpty() && state.entries.isEmpty()) {
            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                Text(text = state.error, style = type.caption, color = palette.danger.text)
                JButton(
                    text = stringResource(R.string.agents_workspace_board_retry),
                    onClick = controller::refresh,
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Small,
                )
            }
        } else if (state.entries.isEmpty()) {
            Text(
                text = stringResource(R.string.agents_workspace_board_activity_empty),
                style = type.caption,
                color = palette.ink3,
            )
        } else {
            state.entries.forEach { entry ->
                WorkspaceActivityEntryRow(
                    entry = entry,
                    detail = state.details[entry.revision],
                    cardsById = cardsById,
                    onExpand = { controller.expand(entry.revision) },
                    onMoreDetails = { controller.loadMoreDetails(entry.revision) },
                    onOpenCard = onOpenCard,
                )
            }
            if (state.nextCursor != null) {
                JButton(
                    text = stringResource(R.string.agents_workspace_board_activity_load_more),
                    onClick = controller::loadMore,
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Small,
                    loading = state.loadingMore,
                    enabled = !state.loading && !state.loadingMore,
                    modifier = Modifier.fillMaxWidth(),
                )
            }
            if (state.retentionLimit > 0) {
                Text(
                    text = stringResource(R.string.agents_workspace_board_activity_retention, state.retentionLimit),
                    style = type.caption,
                    color = palette.ink3,
                )
            }
        }
    }
}

@Composable
private fun WorkspaceActivityEntryRow(
    entry: WorkspaceBoardActivitySummary,
    detail: WorkspaceBoardActivityDetailState?,
    cardsById: Map<String, WorkspaceBoardCard>,
    onExpand: () -> Unit,
    onMoreDetails: () -> Unit,
    onOpenCard: ((String) -> Unit)?,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val context = LocalContext.current
    var expanded by remember(entry.revision) { mutableStateOf(false) }
    val timestamp = remember(entry.at) { formatBoardTimestamp(context, entry.at) }
    val headline = when {
        entry.cardCount == 1 -> stringResource(R.string.agents_workspace_board_activity_workspaces_changed_one)
        entry.cardCount > 1 -> stringResource(R.string.agents_workspace_board_activity_workspaces_changed, entry.cardCount)
        else -> stringResource(R.string.agents_workspace_board_activity_board_changed)
    }
    val changeCountText = if (entry.changeCount == 1) {
        stringResource(R.string.agents_workspace_board_activity_changes_count_one)
    } else {
        stringResource(R.string.agents_workspace_board_activity_changes_count, entry.changeCount)
    }
    val kindLabels = entry.kinds.map { activityKindLabel(it) }.distinct().joinToString(" · ")

    JCard(
        modifier = Modifier.fillMaxWidth().testTag("workspaceBoard.activity.${entry.revision}"),
        onClick = {
            if (!expanded) onExpand()
            expanded = !expanded
        },
        padding = Tokens.Space.m,
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            verticalAlignment = Alignment.Top,
        ) {
            JIcon(
                icon = if (expanded) PersonaIcons.expand else PersonaIcons.forward,
                contentDescription = null,
                size = Tokens.Size.markS,
                tint = palette.ink3,
                decorative = true,
            )
            Column(
                modifier = Modifier.weight(1f),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
            ) {
                Text(text = headline, style = type.bodyStrong, color = palette.ink)
                if (kindLabels.isNotEmpty()) {
                    Text(text = kindLabels, style = type.caption, color = palette.ink2)
                }
                val meta = listOfNotNull(
                    timestamp.takeIf(String::isNotEmpty),
                    stringResource(R.string.agents_workspace_board_activity_revision, entry.revision),
                    changeCountText,
                ).joinToString(" · ")
                Text(text = meta, style = type.caption, color = palette.ink3)
            }
        }

        if (expanded) {
            Column(
                modifier = Modifier.fillMaxWidth().padding(top = Tokens.Space.s),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            ) {
                if (detail?.loading == true) {
                    JLoading(text = stringResource(R.string.agents_workspace_board_activity_loading_details))
                }
                if (!detail?.error.isNullOrEmpty()) {
                    Text(text = detail?.error.orEmpty(), style = type.caption, color = palette.danger.text)
                }
                detail?.changes.orEmpty().forEach { change ->
                    WorkspaceActivityChangeCard(
                        change = change,
                        cardsById = cardsById,
                        onOpenCard = onOpenCard,
                    )
                }
                if (detail?.nextOffset != null) {
                    val remaining = (detail.total - detail.changes.size).coerceAtLeast(0)
                    JButton(
                        text = stringResource(R.string.agents_workspace_board_activity_more_details, remaining),
                        onClick = onMoreDetails,
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Small,
                        enabled = !detail.loading,
                    )
                }
            }
        }
    }
}

@Composable
private fun WorkspaceActivityChangeCard(
    change: WorkspaceBoardActivityChange,
    cardsById: Map<String, WorkspaceBoardCard>,
    onOpenCard: ((String) -> Unit)?,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val card = change.id?.takeIf { change.kind.startsWith("card_") }?.let { cardsById[it] }
    val displayTitle = change.title?.takeIf(String::isNotBlank)
        ?: change.after?.title?.takeIf(String::isNotBlank)
        ?: change.before?.title?.takeIf(String::isNotBlank)
    val fieldsToShow = listOf(
        WorkspaceBoardActivityField.TITLE,
        WorkspaceBoardActivityField.COLUMN,
        WorkspaceBoardActivityField.PINNED,
        WorkspaceBoardActivityField.ARCHIVED,
    ).filter { field ->
        field in change.fields || (change.fields.isEmpty() && hasFieldValue(change, field))
    }

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .clip(PersonaTheme.shapes.controlShape)
            .background(palette.sunken)
            .padding(Tokens.Space.s),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Column(modifier = Modifier.weight(1f)) {
                Text(
                    text = displayTitle ?: activityKindLabel(change.kind),
                    style = type.bodyStrong,
                    color = palette.ink,
                )
                if (displayTitle != null) {
                    Text(text = activityKindLabel(change.kind), style = type.caption, color = palette.ink3)
                }
            }
            if (card != null && onOpenCard != null) {
                JButton(
                    text = stringResource(R.string.agents_workspace_board_activity_open_workspace),
                    onClick = { onOpenCard(card.id) },
                    kind = JButtonKind.Secondary,
                    size = JButtonSize.Small,
                )
            }
        }

        fieldsToShow.forEach { field ->
            Text(text = activityFieldLabel(field), style = type.labelSmall, color = palette.ink2)
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                ActivitySideBox(
                    label = stringResource(R.string.agents_workspace_board_activity_before),
                    value = formatActivityValue(change.before, field),
                    modifier = Modifier.weight(1f),
                )
                ActivitySideBox(
                    label = stringResource(R.string.agents_workspace_board_activity_after),
                    value = formatActivityValue(change.after, field),
                    modifier = Modifier.weight(1f),
                )
            }
        }

        if (change.cardIds.isNotEmpty()) {
            Text(
                text = stringResource(R.string.agents_workspace_board_activity_order_count, change.cardIds.size),
                style = type.caption,
                color = palette.ink2,
            )
        } else if (fieldsToShow.isEmpty()) {
            Text(
                text = stringResource(R.string.agents_workspace_board_activity_details_unavailable),
                style = type.caption,
                color = palette.ink2,
            )
        }
    }
}

@Composable
private fun ActivitySideBox(
    label: String,
    value: String,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    Column(
        modifier = modifier
            .clip(PersonaTheme.shapes.controlShape)
            .background(palette.surfaceOpaque)
            .padding(Tokens.Space.xs),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
    ) {
        Text(text = label, style = type.micro, color = palette.ink3)
        Text(text = value, style = type.caption, color = palette.ink)
    }
}

private fun hasFieldValue(change: WorkspaceBoardActivityChange, field: String): Boolean = when (field) {
    WorkspaceBoardActivityField.TITLE -> !change.before?.title.isNullOrEmpty() || !change.after?.title.isNullOrEmpty()
    WorkspaceBoardActivityField.COLUMN -> !change.before?.columnTitle.isNullOrEmpty() || !change.after?.columnTitle.isNullOrEmpty()
    WorkspaceBoardActivityField.PINNED -> change.before?.pinned != null || change.after?.pinned != null
    WorkspaceBoardActivityField.ARCHIVED -> change.before?.archived != null || change.after?.archived != null
    else -> false
}

@Composable
private fun formatActivityValue(value: WorkspaceBoardActivityValue?, field: String): String {
    if (value == null) return stringResource(R.string.agents_workspace_board_activity_absent)
    return when (field) {
        WorkspaceBoardActivityField.COLUMN -> value.columnTitle?.takeIf(String::isNotBlank)
            ?: stringResource(R.string.agents_workspace_board_activity_unknown_column)
        WorkspaceBoardActivityField.PINNED -> when (value.pinned) {
            true -> stringResource(R.string.agents_workspace_board_activity_pinned)
            false -> stringResource(R.string.agents_workspace_board_activity_not_pinned)
            null -> stringResource(R.string.agents_workspace_board_activity_absent)
        }
        WorkspaceBoardActivityField.ARCHIVED -> when (value.archived) {
            true -> stringResource(R.string.agents_workspace_board_activity_archived)
            false -> stringResource(R.string.agents_workspace_board_activity_on_board)
            null -> stringResource(R.string.agents_workspace_board_activity_absent)
        }
        else -> value.title.ifBlank { stringResource(R.string.agents_workspace_board_activity_untitled) }
    }
}

@Composable
private fun activityFieldLabel(field: String): String = stringResource(
    when (field) {
        WorkspaceBoardActivityField.TITLE -> R.string.agents_workspace_board_activity_field_title
        WorkspaceBoardActivityField.COLUMN -> R.string.agents_workspace_board_activity_field_column
        WorkspaceBoardActivityField.PINNED -> R.string.agents_workspace_board_activity_field_pinned
        WorkspaceBoardActivityField.ARCHIVED -> R.string.agents_workspace_board_activity_field_archived
        else -> R.string.agents_workspace_board_activity_field_title
    },
)

@Composable
private fun activityKindLabel(kind: String): String = stringResource(
    when (kind) {
        WorkspaceBoardActivityKind.CARD_ADDED -> R.string.agents_workspace_board_activity_kind_card_added
        WorkspaceBoardActivityKind.CARD_REMOVED -> R.string.agents_workspace_board_activity_kind_card_removed
        WorkspaceBoardActivityKind.CARD_UPDATED -> R.string.agents_workspace_board_activity_kind_card_updated
        WorkspaceBoardActivityKind.COLUMN_ADDED -> R.string.agents_workspace_board_activity_kind_column_added
        WorkspaceBoardActivityKind.COLUMN_REMOVED -> R.string.agents_workspace_board_activity_kind_column_removed
        WorkspaceBoardActivityKind.COLUMN_RENAMED -> R.string.agents_workspace_board_activity_kind_column_renamed
        WorkspaceBoardActivityKind.CARDS_REORDERED -> R.string.agents_workspace_board_activity_kind_cards_reordered
        WorkspaceBoardActivityKind.COLUMNS_REORDERED -> R.string.agents_workspace_board_activity_kind_columns_reordered
        else -> R.string.agents_workspace_board_activity_kind_other
    },
)

@Composable
internal fun WorkspaceBindSheet(
    column: WorkspaceBoardColumn,
    board: WorkspaceBoardState,
    workspaces: List<AgentWorkspace>,
    machines: List<Machine>,
    busy: Boolean,
    readonly: Boolean,
    error: String,
    browseDirectories: (suspend (machineId: String, path: String) -> AgentDirectories)?,
    onDismiss: () -> Unit,
    onSubmit: (WorkspaceBoardMutation) -> Unit,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val scope = rememberCoroutineScope()
    var modeIndex by remember { mutableStateOf(0) }
    var search by remember { mutableStateOf("") }
    val onlineMachines = remember(machines) { machines.filter { it.online } }
    var selectedMachineId by remember(onlineMachines) { mutableStateOf(onlineMachines.firstOrNull()?.id.orEmpty()) }
    var dirPath by remember { mutableStateOf("") }
    var projectTitle by remember { mutableStateOf("") }
    var browsed by remember { mutableStateOf<AgentDirectories?>(null) }
    var browseLoading by remember { mutableStateOf(false) }
    var browseError by remember { mutableStateOf("") }

    fun loadDirectory(machineId: String, path: String) {
        val loader = browseDirectories ?: return
        if (machineId.isBlank()) return
        browseLoading = true
        browseError = ""
        scope.launch {
            try {
                browsed = loader(machineId, path)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (err: Exception) {
                browseError = err.message.orEmpty()
            } finally {
                browseLoading = false
            }
        }
    }

    JSheet(onDismiss = onDismiss, title = stringResource(R.string.agents_workspace_board_bind_workspace)) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .verticalScroll(rememberScrollState())
                .padding(horizontal = Tokens.Space.page, vertical = Tokens.Space.s)
                .testTag("workspaceBoard.bindSheet"),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            JSegmented(
                options = listOf(
                    JSegment(stringResource(R.string.agents_workspace_board_mode_existing)),
                    JSegment(stringResource(R.string.agents_workspace_board_mode_directory)),
                    JSegment(stringResource(R.string.agents_workspace_board_mode_project)),
                ),
                selected = modeIndex,
                onSelect = { modeIndex = it },
                compact = true,
            )

            if (error.isNotEmpty()) {
                Text(text = error, style = type.caption, color = palette.danger.text)
            }

            if (modeIndex == 0) {
                JSearchField(
                    query = search,
                    onQueryChange = { search = it },
                    placeholder = stringResource(R.string.agents_workspace_board_search_bindable),
                )
                val q = search.trim()
                val filtered = workspaces.filter { ws ->
                    q.isEmpty() || ws.title.contains(q, ignoreCase = true) || ws.cwd.contains(q, ignoreCase = true)
                }
                if (filtered.isEmpty()) {
                    Text(
                        text = stringResource(R.string.agents_workspace_board_none_discovered),
                        style = type.caption,
                        color = palette.ink3,
                    )
                } else {
                    filtered.forEach { ws ->
                        val existing = boundBoardCard(board, ws)
                        val machine = machines.firstOrNull { it.id == ws.machineId }
                        val online = machine?.online != false && ws.online != false
                        JCard(padding = Tokens.Space.m) {
                            Row(
                                modifier = Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                Column(modifier = Modifier.weight(1f)) {
                                    Text(
                                        text = ws.title.ifBlank { ws.cwd },
                                        style = type.bodyStrong,
                                        color = palette.ink,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                    Text(
                                        text = "${machine?.displayName?.ifBlank { ws.machineId } ?: ws.machineId} · ${ws.cwd}",
                                        style = type.caption,
                                        color = palette.ink3,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                                if (existing != null) {
                                    JButton(
                                        text = stringResource(
                                            if (existing.archived) R.string.agents_workspace_board_restore
                                            else R.string.agents_workspace_board_bound,
                                        ),
                                        onClick = {
                                            onSubmit(
                                                WorkspaceBoardMutation(
                                                    revision = board.revision,
                                                    action = WorkspaceBoardAction.UPDATE_CARD,
                                                    id = existing.id,
                                                    archived = false,
                                                ),
                                            )
                                        },
                                        kind = JButtonKind.Secondary,
                                        size = JButtonSize.Small,
                                        enabled = !readonly && !busy && existing.archived,
                                    )
                                } else {
                                    JButton(
                                        text = stringResource(
                                            if (online) R.string.agents_workspace_board_bind
                                            else R.string.agents_workspace_board_offline,
                                        ),
                                        onClick = {
                                            onSubmit(
                                                WorkspaceBoardMutation(
                                                    revision = board.revision,
                                                    action = WorkspaceBoardAction.ADD_CARD,
                                                    columnId = column.id,
                                                    machineId = ws.machineId,
                                                    workspaceId = ws.id,
                                                    cwd = ws.cwd,
                                                    title = ws.title.ifBlank { null },
                                                ),
                                            )
                                        },
                                        kind = JButtonKind.Primary,
                                        size = JButtonSize.Small,
                                        enabled = !readonly && !busy && online && ws.cwd.isNotBlank() && ws.available != false,
                                    )
                                }
                            }
                        }
                    }
                }
            } else {
                val isProject = modeIndex == 2
                if (isProject) {
                    JTextField(
                        value = projectTitle,
                        onValueChange = { if (it.length <= 200) projectTitle = it },
                        label = stringResource(R.string.agents_workspace_board_project_name),
                        singleLine = true,
                    )
                }
                Text(
                    text = stringResource(R.string.agents_workspace_board_pick_machine),
                    style = type.caption,
                    color = palette.ink2,
                )
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    onlineMachines.forEach { machine ->
                        JChip(
                            text = machine.displayName.ifBlank { machine.id },
                            selected = machine.id == selectedMachineId,
                            onClick = {
                                selectedMachineId = machine.id
                                browsed = null
                            },
                        )
                    }
                }
                JTextField(
                    value = dirPath,
                    onValueChange = { dirPath = it },
                    label = stringResource(R.string.agents_workspace_board_directory_label),
                    placeholder = stringResource(R.string.agents_workspace_board_directory_placeholder),
                    singleLine = true,
                )
                if (browseDirectories != null && selectedMachineId.isNotBlank()) {
                    JButton(
                        text = stringResource(R.string.agents_workspace_board_browse_folders),
                        onClick = { loadDirectory(selectedMachineId, dirPath) },
                        kind = JButtonKind.Secondary,
                        size = JButtonSize.Small,
                        icon = PersonaIcons.folder,
                        loading = browseLoading,
                        enabled = !browseLoading,
                    )
                }
                if (browseError.isNotEmpty()) {
                    Text(text = browseError, style = type.caption, color = palette.danger.text)
                }
                browsed?.let { listing ->
                    Column(
                        modifier = Modifier
                            .fillMaxWidth()
                            .heightIn(max = Tokens.Size.box280)
                            .clip(PersonaTheme.shapes.controlShape)
                            .background(palette.sunken)
                            .verticalScroll(rememberScrollState())
                            .padding(Tokens.Space.s),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    ) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            if (listing.parent.isNotBlank()) {
                                JIconButton(
                                    icon = PersonaIcons.back,
                                    contentDescription = stringResource(R.string.agents_workspace_board_parent_directory),
                                    onClick = { loadDirectory(selectedMachineId, listing.parent) },
                                    raised = false,
                                )
                            }
                            Text(
                                text = listing.path,
                                style = type.codeSmall,
                                color = palette.ink2,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f),
                            )
                            JTextButton(
                                text = stringResource(R.string.agents_workspace_board_choose_this),
                                onClick = { dirPath = listing.path },
                            )
                        }
                        listing.entries.forEach { entry ->
                            Row(
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .clickable { loadDirectory(selectedMachineId, entry.path) }
                                    .padding(vertical = Tokens.Space.xs),
                                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                JIcon(
                                    icon = PersonaIcons.folder,
                                    contentDescription = null,
                                    size = Tokens.Size.markS,
                                    tint = palette.ink3,
                                    decorative = true,
                                )
                                Text(
                                    text = entry.name,
                                    style = type.body,
                                    color = palette.ink,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                    modifier = Modifier.weight(1f),
                                )
                                JTextButton(
                                    text = stringResource(R.string.agents_workspace_board_choose),
                                    onClick = { dirPath = entry.path },
                                )
                            }
                        }
                    }
                }
                Text(
                    text = stringResource(
                        if (isProject) R.string.agents_workspace_board_create_project_hint
                        else R.string.agents_workspace_board_bind_directory_hint,
                    ),
                    style = type.caption,
                    color = palette.ink3,
                )
                val canSubmit = !readonly && !busy && selectedMachineId.isNotBlank() &&
                    dirPath.trim().isNotEmpty() && (!isProject || projectTitle.trim().isNotEmpty())
                JButton(
                    text = stringResource(
                        if (isProject) R.string.agents_workspace_board_create_project
                        else R.string.agents_workspace_board_bind_directory,
                    ),
                    onClick = {
                        onSubmit(
                            WorkspaceBoardMutation(
                                revision = board.revision,
                                action = WorkspaceBoardAction.ADD_CARD,
                                columnId = column.id,
                                machineId = selectedMachineId,
                                cwd = dirPath.trim(),
                                title = if (isProject) projectTitle.trim() else null,
                                createDirectory = if (isProject) true else null,
                            ),
                        )
                    },
                    kind = JButtonKind.Primary,
                    loading = busy,
                    enabled = canSubmit,
                    modifier = Modifier.fillMaxWidth(),
                )
            }
        }
    }
}

@Composable
internal fun WorkspaceNameDialog(
    title: String,
    initialValue: String,
    busy: Boolean,
    onDismiss: () -> Unit,
    onConfirm: (String) -> Unit,
) {
    var value by remember(initialValue) { mutableStateOf(initialValue) }
    val trimmed = value.trim()
    JDialog(
        onDismiss = onDismiss,
        title = title,
        confirm = stringResource(R.string.agents_workspace_board_save) to {
            if (trimmed.isNotEmpty()) onConfirm(trimmed)
        },
        dismiss = stringResource(R.string.agents_workspace_board_cancel) to onDismiss,
        confirmEnabled = !busy && trimmed.isNotEmpty(),
    ) {
        JTextField(
            value = value,
            onValueChange = { if (it.length <= 200) value = it },
            label = stringResource(R.string.agents_workspace_board_name_label),
            singleLine = true,
            modifier = Modifier.fillMaxWidth().testTag("workspaceBoard.nameField"),
        )
    }
}

@Composable
internal fun WorkspaceDeleteColumnDialog(
    column: WorkspaceBoardColumn,
    otherColumns: List<WorkspaceBoardColumn>,
    hasCards: Boolean,
    busy: Boolean,
    onDismiss: () -> Unit,
    onConfirm: (moveTo: String?) -> Unit,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    var targetId by remember(column.id, otherColumns) { mutableStateOf(otherColumns.firstOrNull()?.id.orEmpty()) }
    JDialog(
        onDismiss = onDismiss,
        title = stringResource(R.string.agents_workspace_board_delete_column_title, column.title),
        text = stringResource(R.string.agents_workspace_board_delete_column_body),
        confirm = stringResource(R.string.agents_workspace_board_delete_column) to {
            onConfirm(if (hasCards) targetId.takeIf(String::isNotBlank) else null)
        },
        dismiss = stringResource(R.string.agents_workspace_board_cancel) to onDismiss,
        destructive = true,
        confirmEnabled = !busy && (!hasCards || targetId.isNotBlank()),
    ) {
        if (hasCards) {
            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                Text(
                    text = stringResource(R.string.agents_workspace_board_move_cards_to),
                    style = type.caption,
                    color = palette.ink2,
                )
                otherColumns.forEach { target ->
                    JChip(
                        text = target.title,
                        selected = target.id == targetId,
                        onClick = { targetId = target.id },
                    )
                }
            }
        }
    }
}
