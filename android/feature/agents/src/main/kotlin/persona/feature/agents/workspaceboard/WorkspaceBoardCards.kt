package persona.feature.agents.workspaceboard

import android.content.Context
import android.text.format.DateFormat
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.style.TextOverflow
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.util.Locale
import persona.core.contracts.AgentState
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.WorkspaceBoardCard
import persona.core.contracts.api.AgentWorkspace
import persona.core.contracts.parseTime
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JIcon
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JStatusDot
import persona.core.designsystem.JTag
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.Tone
import persona.core.designsystem.icons.PersonaIcons
import persona.core.domain.tasks.TriageStatus
import persona.core.domain.workspaceboard.WorkspaceAutoItem
import persona.core.domain.workspaceboard.WorkspaceWorkLane
import persona.core.domain.workspaceboard.autoFocusSession
import persona.feature.agents.R

@Composable
internal fun WorkspaceWorkLane.displayLabel(): String = stringResource(
    when (this) {
        WorkspaceWorkLane.NeedsYou -> R.string.agents_workspace_board_lane_needs_you
        WorkspaceWorkLane.Working -> R.string.agents_workspace_board_lane_working
        WorkspaceWorkLane.Review -> R.string.agents_workspace_board_lane_review
        WorkspaceWorkLane.Planned -> R.string.agents_workspace_board_lane_planned
        WorkspaceWorkLane.Idle -> R.string.agents_workspace_board_lane_idle
    },
)

@Composable
internal fun WorkspaceWorkLane.emptyLabel(): String = stringResource(
    when (this) {
        WorkspaceWorkLane.NeedsYou -> R.string.agents_workspace_board_lane_empty_needs_you
        WorkspaceWorkLane.Working -> R.string.agents_workspace_board_lane_empty_working
        WorkspaceWorkLane.Review -> R.string.agents_workspace_board_lane_empty_review
        WorkspaceWorkLane.Planned -> R.string.agents_workspace_board_lane_empty_planned
        WorkspaceWorkLane.Idle -> R.string.agents_workspace_board_lane_empty_idle
    },
)

internal fun WorkspaceWorkLane.status(): Status = when (this) {
    WorkspaceWorkLane.NeedsYou -> Status.NeedsYou
    WorkspaceWorkLane.Working -> Status.Working
    WorkspaceWorkLane.Review -> Status.Unread
    WorkspaceWorkLane.Planned -> Status.Waiting
    WorkspaceWorkLane.Idle -> Status.Idle
}

internal fun AgentState.toDesignStatus(): Status = when (this) {
    AgentState.NeedsYou -> Status.NeedsYou
    AgentState.Working -> Status.Working
    AgentState.Unread -> Status.Unread
    AgentState.Offline -> Status.Offline
    AgentState.Idle, AgentState.Unknown -> Status.Idle
}

internal fun TriageStatus.toDesignStatus(): Status = when (this) {
    TriageStatus.NeedsYou, TriageStatus.Interrupted, TriageStatus.UsageLimit, TriageStatus.Failed -> Status.NeedsYou
    TriageStatus.Working, TriageStatus.Waiting -> Status.Working
    TriageStatus.Unread -> Status.Unread
    TriageStatus.Done, TriageStatus.NotStarted, TriageStatus.FollowUp -> Status.Idle
}

@Composable
internal fun workspaceAvailabilityLabel(machine: Machine?, workspace: AgentWorkspace?): String? = when {
    machine?.online == false || workspace?.online == false -> stringResource(R.string.agents_workspace_board_machine_offline)
    workspace?.available == false -> stringResource(R.string.agents_workspace_board_space_unavailable)
    workspace == null -> stringResource(R.string.agents_workspace_board_space_not_found)
    else -> null
}

/** Formats an RFC3339 timestamp safely via [parseTime] (never `Instant.parse`). */
internal fun formatBoardTimestamp(context: Context, raw: String?): String {
    val instant = parseTime(raw) ?: return ""
    val zoned = instant.atZone(ZoneId.systemDefault())
    val pattern = if (DateFormat.is24HourFormat(context)) "MM-dd HH:mm" else "MM-dd h:mm a"
    return DateTimeFormatter.ofPattern(pattern, Locale.getDefault()).format(zoned)
}

@Composable
internal fun WorkspaceBoardCardTile(
    card: WorkspaceBoardCard,
    machine: Machine?,
    workspace: AgentWorkspace?,
    sessions: List<Session>,
    disabled: Boolean,
    selecting: Boolean,
    checked: Boolean,
    onToggleSelect: () -> Unit,
    onOpen: () -> Unit,
    onMenu: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    val availability = workspaceAvailabilityLabel(machine, workspace)
    val hasNeedsYou = sessions.any { it.agentState == AgentState.NeedsYou }
    val hasWorking = !hasNeedsYou && sessions.any { it.agentState == AgentState.Working }
    val cardStatus = when {
        hasNeedsYou -> Status.NeedsYou
        hasWorking -> Status.Working
        else -> null
    }
    val highlightModifier = if (selecting && checked) {
        modifier.border(Tokens.Size.lineMedium, palette.accent, PersonaTheme.shapes.cardShape)
    } else {
        modifier
    }

    JCard(
        modifier = highlightModifier.fillMaxWidth().testTag("workspaceBoard.card.${card.id}"),
        onClick = { if (selecting) onToggleSelect() else onOpen() },
        status = cardStatus,
        padding = Tokens.Space.m,
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            verticalAlignment = Alignment.Top,
        ) {
            if (selecting) {
                WorkspaceSelectIndicator(
                    checked = checked,
                    enabled = !disabled,
                    onClick = onToggleSelect,
                    testTag = "workspaceBoard.select.${card.id}",
                )
            }
            Column(
                modifier = Modifier.weight(1f),
                verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                Row(
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    if (card.pinned) {
                        JIcon(
                            icon = PersonaIcons.pinned,
                            contentDescription = null,
                            size = Tokens.Size.markS,
                            tint = palette.accent,
                            decorative = true,
                        )
                    }
                    Text(
                        text = card.title,
                        style = type.bodyStrong,
                        color = palette.ink,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                Text(
                    text = card.cwd,
                    style = type.codeSmall,
                    color = palette.ink3,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            if (!selecting) {
                JIconButton(
                    icon = PersonaIcons.moreMenu,
                    contentDescription = stringResource(R.string.agents_workspace_board_card_menu, card.title),
                    onClick = onMenu,
                    enabled = !disabled,
                    raised = false,
                    modifier = Modifier.testTag("workspaceBoard.cardMenu.${card.id}"),
                )
            }
        }

        Row(
            modifier = Modifier.fillMaxWidth().padding(top = Tokens.Space.s),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Row(
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                verticalAlignment = Alignment.CenterVertically,
                modifier = Modifier.weight(1f, fill = false),
            ) {
                JIcon(
                    icon = PersonaIcons.laptop,
                    contentDescription = null,
                    size = Tokens.Size.markXS,
                    tint = palette.ink3,
                    decorative = true,
                )
                Text(
                    text = machine?.displayName?.ifBlank { card.machineId } ?: card.machineId,
                    style = type.caption,
                    color = palette.ink3,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            card.branch?.takeIf(String::isNotBlank)?.let { branch ->
                Row(
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    verticalAlignment = Alignment.CenterVertically,
                    modifier = Modifier.weight(1f, fill = false),
                ) {
                    JIcon(
                        icon = PersonaIcons.gitBranch,
                        contentDescription = null,
                        size = Tokens.Size.markXS,
                        tint = palette.ink3,
                        decorative = true,
                    )
                    Text(
                        text = branch,
                        style = type.caption,
                        color = palette.ink3,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
        }

        Row(
            modifier = Modifier.fillMaxWidth().padding(top = Tokens.Space.s),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            val agentCountText = when (sessions.size) {
                0 -> stringResource(R.string.agents_workspace_board_no_agents)
                1 -> stringResource(R.string.agents_workspace_board_agent_count_one)
                else -> stringResource(R.string.agents_workspace_board_agent_count, sessions.size)
            }
            Text(
                text = agentCountText,
                style = type.caption,
                color = palette.ink2,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            if (availability != null) {
                JTag(text = availability, tone = Tone.Neutral)
            }
            if (hasNeedsYou) {
                JTag(text = stringResource(R.string.agents_workspace_board_lane_needs_you), status = Status.NeedsYou)
            } else if (hasWorking) {
                JTag(text = stringResource(R.string.agents_workspace_board_lane_working), status = Status.Working)
            }
        }
    }
}

@Composable
internal fun WorkspaceBoardAutoCard(
    card: WorkspaceBoardCard,
    machine: Machine?,
    workspace: AgentWorkspace?,
    sessions: List<Session>,
    disabled: Boolean,
    onOpenCard: () -> Unit,
    onMenu: () -> Unit,
    onOpenAgent: (SessionKey) -> Unit,
    onOpenNewAgent: (WorkspaceBoardCard) -> Unit,
    onToggleArchive: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val focus = autoFocusSession(sessions)
    val offline = machine?.online == false
    Column(
        modifier = modifier.fillMaxWidth(),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
    ) {
        WorkspaceBoardCardTile(
            card = card,
            machine = machine,
            workspace = workspace,
            sessions = sessions,
            disabled = disabled,
            selecting = false,
            checked = false,
            onToggleSelect = {},
            onOpen = onOpenCard,
            onMenu = onMenu,
        )
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            if (focus != null) {
                JButton(
                    text = stringResource(R.string.agents_workspace_board_open_session),
                    onClick = { onOpenAgent(focus.key) },
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Small,
                    icon = PersonaIcons.agents,
                    modifier = Modifier.testTag("workspaceBoard.autoOpenSession.${card.id}"),
                )
            } else {
                JButton(
                    text = stringResource(R.string.agents_workspace_board_new_agent),
                    onClick = { onOpenNewAgent(card) },
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Small,
                    icon = PersonaIcons.add,
                    enabled = !disabled && !offline,
                    modifier = Modifier.testTag("workspaceBoard.autoNewAgent.${card.id}"),
                )
            }
            JButton(
                text = stringResource(
                    if (card.archived) R.string.agents_workspace_board_restore_card
                    else R.string.agents_workspace_board_archive_card,
                ),
                onClick = onToggleArchive,
                kind = JButtonKind.Quiet,
                size = JButtonSize.Small,
                icon = if (card.archived) PersonaIcons.undo else PersonaIcons.archive,
                enabled = !disabled,
                modifier = Modifier.testTag("workspaceBoard.autoArchive.${card.id}"),
            )
        }
    }
}

@Composable
internal fun WorkspaceBoardWorkItemCard(
    item: WorkspaceAutoItem,
    machine: Machine?,
    onOpenAgent: (SessionKey) -> Unit,
    onOpenTodo: (String) -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val type = PersonaTheme.type
    when (item) {
        is WorkspaceAutoItem.UnboundSession -> {
            val session = item.session
            JCard(
                modifier = modifier.fillMaxWidth().testTag("workspaceBoard.work.${item.id}"),
                onClick = { onOpenAgent(session.key) },
                status = session.agentState.toDesignStatus(),
                padding = Tokens.Space.m,
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    verticalAlignment = Alignment.Top,
                ) {
                    JIcon(
                        icon = PersonaIcons.agents,
                        contentDescription = null,
                        size = Tokens.Size.markS,
                        tint = palette.ink3,
                        decorative = true,
                    )
                    Column(
                        modifier = Modifier.weight(1f),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    ) {
                        Text(
                            text = item.title,
                            style = type.bodyStrong,
                            color = palette.ink,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                        )
                        val place = listOfNotNull(
                            machine?.displayName?.ifBlank { session.machineId } ?: session.machineId,
                            session.cwd.takeIf(String::isNotBlank),
                        ).joinToString(" · ")
                        Text(
                            text = place,
                            style = type.caption,
                            color = palette.ink3,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                    JStatusDot(status = session.agentState.toDesignStatus())
                }
                Row(modifier = Modifier.padding(top = Tokens.Space.s)) {
                    JButton(
                        text = stringResource(R.string.agents_workspace_board_open_session),
                        onClick = { onOpenAgent(session.key) },
                        kind = JButtonKind.Quiet,
                        size = JButtonSize.Small,
                        icon = PersonaIcons.forward,
                    )
                }
            }
        }
        is WorkspaceAutoItem.LinkedTodo -> {
            JCard(
                modifier = modifier.fillMaxWidth().testTag("workspaceBoard.work.${item.id}"),
                onClick = { onOpenTodo(item.todo.id) },
                status = item.status.toDesignStatus(),
                padding = Tokens.Space.m,
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s),
                    verticalAlignment = Alignment.Top,
                ) {
                    JIcon(
                        icon = PersonaIcons.todo,
                        contentDescription = null,
                        size = Tokens.Size.markS,
                        tint = palette.ink3,
                        decorative = true,
                    )
                    Column(
                        modifier = Modifier.weight(1f),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    ) {
                        Text(
                            text = item.title,
                            style = type.bodyStrong,
                            color = palette.ink,
                            maxLines = 2,
                            overflow = TextOverflow.Ellipsis,
                        )
                        Text(
                            text = stringResource(R.string.agents_workspace_board_work_todo),
                            style = type.caption,
                            color = palette.ink3,
                            maxLines = 1,
                        )
                    }
                    JStatusDot(status = item.status.toDesignStatus())
                }
                Row(modifier = Modifier.padding(top = Tokens.Space.s)) {
                    JButton(
                        text = stringResource(R.string.agents_workspace_board_open_todo),
                        onClick = { onOpenTodo(item.todo.id) },
                        kind = JButtonKind.Quiet,
                        size = JButtonSize.Small,
                        icon = PersonaIcons.forward,
                    )
                }
            }
        }
        is WorkspaceAutoItem.BoundWorkspace -> Unit
    }
}

@Composable
private fun WorkspaceSelectIndicator(
    checked: Boolean,
    enabled: Boolean,
    onClick: () -> Unit,
    testTag: String,
) {
    val palette = PersonaTheme.palette
    val shape = PersonaTheme.shapes.controlShape
    Box(
        modifier = Modifier
            .size(Tokens.Size.icon)
            .clip(shape)
            .background(if (checked) palette.accent else palette.sunken)
            .border(Tokens.Size.line, if (checked) palette.accent else palette.line, shape)
            .clickable(enabled = enabled, role = Role.Checkbox, onClick = onClick)
            .testTag(testTag),
        contentAlignment = Alignment.Center,
    ) {
        if (checked) {
            JIcon(
                icon = PersonaIcons.done,
                contentDescription = null,
                size = Tokens.Size.markS,
                tint = palette.onAction,
                decorative = true,
            )
        }
    }
}
