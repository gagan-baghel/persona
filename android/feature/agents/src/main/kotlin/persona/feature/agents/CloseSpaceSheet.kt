package persona.feature.agents

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.Stable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.pluralStringResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import persona.core.contracts.Session
import persona.core.contracts.api.AgentOperations
import persona.core.contracts.api.SpaceCloseAgent
import persona.core.contracts.api.SpaceCloseWorkspace
import persona.core.designsystem.FeedbackAction
import persona.core.designsystem.FeedbackNotice
import persona.core.designsystem.FeedbackStyle
import persona.core.designsystem.InlineTone
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JCard
import persona.core.designsystem.JDivider
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JInlineStatus
import persona.core.designsystem.JLoading
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JSheet
import persona.core.designsystem.JTextButton
import persona.core.designsystem.JToastState
import persona.core.designsystem.LocalAppFeedback
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import persona.core.designsystem.UiText
import persona.core.designsystem.UndoToastMillis
import persona.core.designsystem.icons.PersonaIcons
import persona.core.designsystem.text
import persona.core.domain.sort.AgentSpace

/** Screen-scoped Close Space coordinator for menus, preview sheet, and 10-minute Undo banner. */
@Stable
internal class CloseSpaceActions(
    val api: AgentOperations,
    val registry: CloseSpaceRegistry,
) {
    var sessions: List<Session> by mutableStateOf(emptyList())
    var access: Map<String, Boolean> by mutableStateOf(emptyMap())
    var pendingUndo: PendingSpaceCloseUndo? by mutableStateOf(null)
    var activeTarget: CloseSpaceTarget? by mutableStateOf(null)
    var onRefresh: () -> Unit = {}
    var onRestored: () -> Unit = {}
    var onClosed: () -> Unit = {}
    var showToast: (UiText, FeedbackStyle, FeedbackAction?) -> Unit = { _, _, _ -> }

    fun ensureAccess(machineId: String) {
        registry.ensureAccess(api, machineId)
    }

    fun hasFullAccess(machineId: String): Boolean = access[machineId] == true

    fun targetFor(space: AgentSpace): CloseSpaceTarget? {
        if (!hasFullAccess(space.machineId)) return null
        return buildCloseSpaceTarget(space, sessions)
    }

    fun open(target: CloseSpaceTarget) {
        activeTarget = target
    }

    fun dismiss() {
        activeTarget = null
    }

    fun undo() {
        registry.undo(
            api = api,
            onRestored = onRestored,
            onRefresh = onRefresh,
            onNotify = { text, style -> showToast(text, style, null) },
        )
    }

    fun dismissUndo() {
        registry.dismissUndo()
    }
}

/** Remembers [CloseSpaceActions] bound to the current pairing scope and toast/feedback hosts. */
@Composable
internal fun rememberCloseSpaceActions(
    api: AgentOperations?,
    sessions: List<Session>,
    onRefresh: () -> Unit,
    onRestored: () -> Unit,
    toast: JToastState,
    onClosed: () -> Unit = {},
): CloseSpaceActions? {
    if (api == null) return null
    val registry = remember(api.scope) { CloseSpaceRegistry.of(api.scope) }
    val access by registry.access.collectAsState()
    val pendingUndo by registry.pendingUndo.collectAsState()
    val feedback = LocalAppFeedback.current
    val resources = agentResources()
    val refreshState by rememberUpdatedState(onRefresh)
    val restoredState by rememberUpdatedState(onRestored)
    val closedState by rememberUpdatedState(onClosed)
    fun CloseSpaceActions.sync() {
        this.sessions = sessions
        this.access = access
        this.pendingUndo = pendingUndo
        this.onRefresh = { refreshState() }
        this.onRestored = { restoredState() }
        this.onClosed = { closedState() }
        this.showToast = { text, style, action ->
            val message = text.resolve(resources)
            val handled = if (action != null) {
                feedback?.notice(message, action, style) == true
            } else {
                feedback?.notice(message, style) == true
            }
            if (!handled) {
                toast.show(
                    FeedbackNotice(
                        message = message,
                        action = action,
                        style = style,
                        durationMillis = if (action != null) UndoToastMillis else null,
                    ),
                )
            }
        }
    }
    val actions = remember(api, registry) { CloseSpaceActions(api, registry).apply { sync() } }
    SideEffect { actions.sync() }
    return actions
}

/** Persistent 10-minute Undo strip shown on the Agents list after closing a space. */
@Composable
internal fun CloseSpaceUndoBanner(actions: CloseSpaceActions?, modifier: Modifier = Modifier) {
    val pending = actions?.pendingUndo ?: return
    val text = if (pending.undoing) {
        stringResource(R.string.agents_close_space_undo_working)
    } else {
        pending.message.text()
    }
    val tone = when {
        pending.undoing -> InlineTone.Busy
        pending.partial -> InlineTone.Caution
        else -> InlineTone.Done
    }
    JInlineStatus(
        text = text,
        modifier = modifier.testTag("close-space-undo-banner"),
        tone = tone,
        icon = if (pending.undoing) null else PersonaIcons.archive,
        action = {
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
            ) {
                if (!pending.undoing) {
                    JTextButton(
                        text = stringResource(R.string.agents_close_space_undo),
                        onClick = actions::undo,
                        modifier = Modifier.testTag("close-space-undo-action"),
                    )
                    JIconButton(
                        icon = PersonaIcons.close,
                        contentDescription = stringResource(R.string.agents_close),
                        onClick = actions::dismissUndo,
                        modifier = Modifier.testTag("close-space-undo-dismiss"),
                    )
                }
            }
        },
    )
}

/** Presents [CloseSpaceSheet] whenever [CloseSpaceActions.activeTarget] is set. */
@Composable
internal fun CloseSpaceHost(actions: CloseSpaceActions?) {
    val target = actions?.activeTarget ?: return
    val scope = rememberCoroutineScope()
    val undoLabel = stringResource(R.string.agents_close_space_undo)
    val controller = remember(actions, target) {
        CloseSpaceController(
            initialTarget = target,
            api = actions.api,
            registry = actions.registry,
            scope = scope,
            readSessions = { actions.sessions },
            onRefresh = { actions.onRefresh() },
            onOfferUndo = { pending ->
                val style = if (pending.partial) FeedbackStyle.Info else FeedbackStyle.Success
                actions.showToast(
                    pending.message,
                    style,
                    FeedbackAction(undoLabel) { actions.undo() },
                )
            },
            onNotify = { text, style -> actions.showToast(text, style, null) },
            onClosed = {
                actions.dismiss()
                actions.onClosed()
            },
        )
    }
    LaunchedEffect(controller) { controller.loadPreview() }
    val phase by controller.phase.collectAsState()
    CloseSpaceSheet(
        spaceName = controller.target.name,
        phase = phase,
        onDismiss = { if (!controller.isConfirming) actions.dismiss() },
        onConfirm = controller::confirm,
        onRefreshPreview = { controller.loadPreview(rebuildTarget = true) },
    )
}

/** Bottom sheet displaying the Close Space preview, partial results, or recoverable errors. */
@Composable
internal fun CloseSpaceSheet(
    spaceName: String,
    phase: CloseSpacePhase,
    onDismiss: () -> Unit,
    onConfirm: () -> Unit,
    onRefreshPreview: () -> Unit,
) {
    val confirming = (phase as? CloseSpacePhase.Preview)?.confirming == true
    val title = when (phase) {
        is CloseSpacePhase.Partial -> stringResource(R.string.agents_close_space_result_title, spaceName)
        else -> stringResource(R.string.agents_close_space_title, spaceName)
    }
    JSheet(
        onDismiss = onDismiss,
        title = title,
        dismissible = !confirming,
    ) {
        CloseSpaceSheetBody(
            phase = phase,
            onDismiss = onDismiss,
            onConfirm = onConfirm,
            onRefreshPreview = onRefreshPreview,
        )
    }
}

@Composable
internal fun CloseSpaceSheetBody(
    phase: CloseSpacePhase,
    onDismiss: () -> Unit,
    onConfirm: () -> Unit,
    onRefreshPreview: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = PersonaTheme.palette
    val confirming = (phase as? CloseSpacePhase.Preview)?.confirming == true
    Column(
        modifier = modifier.fillMaxWidth().testTag("close-space-sheet"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
    ) {
        Column(
            modifier = Modifier.fillMaxWidth().weight(1f, fill = false).verticalScroll(rememberScrollState()),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            when (phase) {
                CloseSpacePhase.Loading -> {
                    JLoading(
                        modifier = Modifier.fillMaxWidth().padding(vertical = Tokens.Space.l).testTag("close-space-loading"),
                        text = stringResource(R.string.agents_close_space_previewing),
                    )
                }
                is CloseSpacePhase.Error -> {
                    JInlineStatus(
                        text = phase.message.text(),
                        modifier = Modifier.testTag("close-space-error"),
                        tone = InlineTone.Failed,
                        maxLines = Int.MAX_VALUE,
                    )
                    if (phase.needsFreshPreview) {
                        Text(
                            text = stringResource(R.string.agents_close_space_preview_again),
                            style = PersonaTheme.type.caption,
                            color = palette.ink2,
                        )
                    }
                }
                is CloseSpacePhase.Preview -> {
                    val preview = phase.preview
                    val blocked = !preview.ready || preview.token.isNullOrBlank()
                    if (phase.confirming) {
                        JInlineStatus(
                            text = stringResource(R.string.agents_close_space_closing),
                            modifier = Modifier.testTag("close-space-closing"),
                            tone = InlineTone.Busy,
                        )
                    } else if (blocked) {
                        JInlineStatus(
                            text = stringResource(R.string.agents_close_space_blocked),
                            modifier = Modifier.testTag("close-space-blocked"),
                            tone = InlineTone.Caution,
                            maxLines = Int.MAX_VALUE,
                            action = {
                                JTextButton(
                                    text = stringResource(R.string.agents_close_space_refresh_preview),
                                    onClick = onRefreshPreview,
                                    modifier = Modifier.testTag("close-space-refresh"),
                                )
                            },
                        )
                    }
                    SpaceCloseOutcomesList(agents = preview.agents, workspace = preview.workspace)
                    if (!blocked) {
                        Text(
                            text = stringResource(R.string.agents_close_space_footer),
                            style = PersonaTheme.type.caption,
                            color = palette.ink2,
                        )
                    }
                }
                is CloseSpacePhase.Partial -> {
                    JInlineStatus(
                        text = stringResource(R.string.agents_close_space_partial),
                        modifier = Modifier.testTag("close-space-partial"),
                        tone = InlineTone.Caution,
                        maxLines = Int.MAX_VALUE,
                    )
                    SpaceCloseOutcomesList(agents = phase.result.agents, workspace = phase.result.workspace)
                }
            }
        }
        CloseSpaceSheetActions(
            phase = phase,
            confirming = confirming,
            onDismiss = onDismiss,
            onConfirm = onConfirm,
            onRefreshPreview = onRefreshPreview,
        )
    }
}

@Composable
private fun SpaceCloseOutcomesList(
    agents: List<SpaceCloseAgent>,
    workspace: SpaceCloseWorkspace?,
) {
    val palette = PersonaTheme.palette
    if (agents.isNotEmpty()) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
            JSectionHeader(stringResource(R.string.agents_close_space_agents), count = agents.size)
            JCard(padding = Tokens.Space.m) {
                agents.forEachIndexed { index, agent ->
                    if (index > 0) {
                        Spacer(Modifier.height(Tokens.Space.s))
                        JDivider()
                        Spacer(Modifier.height(Tokens.Space.s))
                    }
                    SpaceCloseAgentRow(agent)
                }
            }
        }
    }
    if (workspace != null) {
        Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
            JSectionHeader(stringResource(R.string.agents_close_space_workspace))
            JCard(modifier = Modifier.testTag("close-space-workspace"), padding = Tokens.Space.m) {
                val summary = when (workspace.action) {
                    "close" -> stringResource(R.string.agents_close_space_workspace_closes)
                    "closed" -> stringResource(R.string.agents_close_space_workspace_closed)
                    else -> workspace.reason?.takeIf(String::isNotBlank)
                        ?: stringResource(R.string.agents_close_space_workspace_stays)
                }
                Text(
                    text = summary,
                    style = PersonaTheme.type.callout,
                    color = palette.ink,
                )
                if (workspace.action == "close" && workspace.dirty > 0) {
                    Spacer(Modifier.height(Tokens.Space.xs))
                    Text(
                        text = pluralStringResource(R.plurals.agents_close_space_dirty, workspace.dirty, workspace.dirty),
                        modifier = Modifier.testTag("close-space-dirty"),
                        style = PersonaTheme.type.caption,
                        color = palette.cautionText,
                    )
                }
            }
        }
    }
}

@Composable
private fun SpaceCloseAgentRow(agent: SpaceCloseAgent) {
    val palette = PersonaTheme.palette
    val title = agent.title.ifBlank { stringResource(R.string.agents_close_space_untitled_agent) }
    val (outcomeText, outcomeColor) = when (agent.outcome) {
        "close" -> stringResource(R.string.agents_close_space_agent_closes) to palette.ink2
        "archive" -> stringResource(R.string.agents_close_space_agent_archives) to palette.ink2
        "gone" -> stringResource(R.string.agents_close_space_agent_gone) to palette.ink3
        "closed" -> stringResource(R.string.agents_close_space_agent_closed) to palette.positive
        "not_running" -> stringResource(R.string.agents_close_space_agent_archived) to palette.ink2
        else -> {
            val reason = agent.reason?.takeIf(String::isNotBlank) ?: stringResource(R.string.agents_close_space_agent_stays)
            val text = if (agent.archived) {
                stringResource(R.string.agents_close_space_agent_archived_open, reason)
            } else {
                reason
            }
            text to palette.cautionText
        }
    }
    Column(
        modifier = Modifier.fillMaxWidth().testTag("close-space-agent:${agent.sessionId}"),
        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
    ) {
        Text(
            text = title,
            style = PersonaTheme.type.body,
            color = palette.ink,
            maxLines = 2,
            overflow = TextOverflow.Ellipsis,
        )
        Text(
            text = outcomeText,
            style = PersonaTheme.type.caption,
            color = outcomeColor,
        )
    }
}

@Composable
private fun CloseSpaceSheetActions(
    phase: CloseSpacePhase,
    confirming: Boolean,
    onDismiss: () -> Unit,
    onConfirm: () -> Unit,
    onRefreshPreview: () -> Unit,
) {
    Row(
        modifier = Modifier.fillMaxWidth(),
        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        when (phase) {
            CloseSpacePhase.Loading -> {
                JButton(
                    text = stringResource(persona.core.designsystem.R.string.designsystem_cancel),
                    onClick = onDismiss,
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Medium,
                    modifier = Modifier.testTag("close-space-cancel"),
                )
            }
            is CloseSpacePhase.Partial -> {
                JButton(
                    text = stringResource(R.string.agents_close),
                    onClick = onDismiss,
                    kind = JButtonKind.Primary,
                    size = JButtonSize.Medium,
                    modifier = Modifier.testTag("close-space-done-close"),
                )
            }
            is CloseSpacePhase.Error -> {
                if (phase.canRetry) {
                    JButton(
                        text = stringResource(persona.core.designsystem.R.string.designsystem_cancel),
                        onClick = onDismiss,
                        kind = JButtonKind.Quiet,
                        size = JButtonSize.Medium,
                        modifier = Modifier.testTag("close-space-cancel"),
                    )
                    JButton(
                        text = stringResource(R.string.agents_close_space_refresh_preview),
                        onClick = onRefreshPreview,
                        kind = JButtonKind.Primary,
                        size = JButtonSize.Medium,
                        modifier = Modifier.testTag("close-space-retry"),
                    )
                } else {
                    JButton(
                        text = stringResource(R.string.agents_close),
                        onClick = onDismiss,
                        kind = JButtonKind.Primary,
                        size = JButtonSize.Medium,
                        modifier = Modifier.testTag("close-space-close"),
                    )
                }
            }
            is CloseSpacePhase.Preview -> {
                val canConfirm = phase.preview.ready && !phase.preview.token.isNullOrBlank() && !confirming
                JButton(
                    text = stringResource(persona.core.designsystem.R.string.designsystem_cancel),
                    onClick = onDismiss,
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Medium,
                    enabled = !confirming,
                    modifier = Modifier.testTag("close-space-cancel"),
                )
                JButton(
                    text = stringResource(R.string.agents_close_space_confirm),
                    onClick = onConfirm,
                    kind = JButtonKind.Destructive,
                    size = JButtonSize.Medium,
                    enabled = canConfirm,
                    loading = confirming,
                    modifier = Modifier.testTag("close-space-confirm"),
                )
            }
        }
    }
}
