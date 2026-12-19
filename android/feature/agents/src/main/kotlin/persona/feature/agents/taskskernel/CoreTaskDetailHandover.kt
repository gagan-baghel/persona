package persona.feature.agents.taskskernel

import androidx.annotation.StringRes
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyListScope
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
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextOverflow
import java.util.Locale
import java.util.UUID
import kotlinx.coroutines.launch
import persona.core.contracts.GroupKeys
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.TodoAgent
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.CoreTaskDetail
import persona.core.contracts.api.CoreTaskHandoffInput
import persona.core.contracts.api.HandoffDeliveryStatus
import persona.core.contracts.api.HubCodedFailure
import persona.core.contracts.api.TaskAddress
import persona.core.contracts.api.TodoContextHandoff
import persona.core.designsystem.GroupPosition
import persona.core.designsystem.JButton
import persona.core.designsystem.JButtonKind
import persona.core.designsystem.JButtonSize
import persona.core.designsystem.JChip
import persona.core.designsystem.JDialog
import persona.core.designsystem.JGroupItem
import persona.core.designsystem.JIcon
import persona.core.designsystem.JIconButton
import persona.core.designsystem.JNotice
import persona.core.designsystem.JRow
import persona.core.designsystem.JSearchField
import persona.core.designsystem.JSectionHeader
import persona.core.designsystem.JSheet
import persona.core.designsystem.JSwitchRow
import persona.core.designsystem.JTag
import persona.core.designsystem.JTextButton
import persona.core.designsystem.JTextField
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Status
import persona.core.designsystem.Tokens
import persona.core.designsystem.icons.PersonaIcons
import persona.feature.agents.R

/** Pure session filtering, linked-agent partitioning, and error mapping for handover and agent binding. */
internal object CoreTaskHandoverSupport {
    private val SEARCH_SPLIT = Regex("\\s+")
    private const val SEARCH_THRESHOLD = 4

    data class LinkedAgentsPartition(
        val active: List<TodoAgent>,
        val released: List<TodoAgent>,
    )

    fun splitLinkedAgents(agents: List<TodoAgent>): LinkedAgentsPartition {
        val active = mutableListOf<TodoAgent>()
        val released = mutableListOf<TodoAgent>()
        for (agent in agents) {
            if (agent.releasedAt != null || agent.dismissedAt != null) {
                released += agent
            } else {
                active += agent
            }
        }
        return LinkedAgentsPartition(active = active, released = released)
    }

    fun hasActiveLinkedAgent(agents: List<TodoAgent>): Boolean =
        agents.any { it.releasedAt == null && it.dismissedAt == null }

    fun activeAgentKeys(agents: List<TodoAgent>): Set<SessionKey> =
        agents.asSequence()
            .filter { it.releasedAt == null && it.dismissedAt == null }
            .map { GroupKeys.rawKey(it.key) }
            .toSet()

    fun eligibleHandoverSessions(
        sessions: List<Session>,
        machines: List<Machine>,
        linkedAgents: List<TodoAgent>,
    ): List<Session> {
        val onlineIds = machines.asSequence().filter { it.online }.map { it.id }.toSet()
        val linked = activeAgentKeys(linkedAgents)
        return sessions.asSequence()
            .filter { session ->
                !session.assistant &&
                    !session.archived &&
                    !session.deleted &&
                    session.machineId.isNotBlank() &&
                    session.sessionId.isNotBlank() &&
                    session.capabilities?.send != false &&
                    if (machines.isNotEmpty()) {
                        session.machineId in onlineIds
                    } else {
                        session.status != "offline" && session.state != "offline"
                    }
            }
            .sortedWith(
                compareByDescending<Session> {
                    GroupKeys.rawKey(SessionKey(it.machineId, it.sessionId)) in linked
                }
                    .thenBy { GroupKeys.raw(it.machineId).lowercase(Locale.ROOT) }
                    .thenBy { sessionTitle(it).lowercase(Locale.ROOT) }
                    .thenBy { it.sessionId },
            )
            .toList()
    }

    fun eligibleBindSessions(
        sessions: List<Session>,
        machines: List<Machine>,
        linkedAgents: List<TodoAgent>,
    ): List<Session> {
        val linked = activeAgentKeys(linkedAgents)
        return eligibleHandoverSessions(sessions, machines, linkedAgents)
            .filter { GroupKeys.rawKey(SessionKey(it.machineId, it.sessionId)) !in linked }
    }

    fun filterSessions(
        candidates: List<Session>,
        machineNames: Map<String, String>,
        query: String,
    ): List<Session> {
        val terms = query.trim().lowercase(Locale.ROOT)
            .split(SEARCH_SPLIT)
            .filter(String::isNotEmpty)
        if (terms.isEmpty()) return candidates
        return candidates.filter { session ->
            val haystack = listOf(
                sessionTitle(session),
                sessionLocation(session, machineNames),
                defaultLauncherFor(session).orEmpty(),
            ).joinToString(" ").lowercase(Locale.ROOT)
            terms.all { term -> term in haystack }
        }
    }

    fun showSearch(candidateCount: Int): Boolean = candidateCount > SEARCH_THRESHOLD

    fun sessionTitle(session: Session): String =
        session.title.trim().takeIf(String::isNotEmpty)
            ?: session.cwd.trim().takeIf(String::isNotEmpty)
            ?: session.sessionId

    fun sessionLocation(session: Session, machineNames: Map<String, String>): String =
        listOfNotNull(
            session.spaceName?.trim()?.takeIf(String::isNotEmpty),
            machineNames[session.machineId]?.trim()?.takeIf(String::isNotEmpty)
                ?: GroupKeys.raw(session.machineId).takeIf(String::isNotBlank),
        ).joinToString(" · ")

    fun defaultLauncherFor(session: Session?): String? =
        session?.launcher?.trim()?.takeIf(String::isNotEmpty)
            ?: session?.agent?.trim()?.takeIf(String::isNotEmpty)

    fun agentDisplayLabel(agent: TodoAgent): String =
        agent.title?.trim()?.takeIf(String::isNotEmpty) ?: agent.sessionId

    @StringRes
    fun handoffSuccessToastRes(status: HandoffDeliveryStatus?): Int = when (status) {
        HandoffDeliveryStatus.Accepted -> R.string.agents_tasks_kernel_hand_over_delivered_toast
        HandoffDeliveryStatus.Pending -> R.string.agents_tasks_kernel_hand_over_pending_toast
        HandoffDeliveryStatus.Unknown -> R.string.agents_tasks_kernel_hand_over_unknown_toast
        HandoffDeliveryStatus.Rejected -> R.string.agents_tasks_kernel_hand_over_rejected_toast
        null -> R.string.agents_tasks_kernel_hand_over_recorded_toast
    }

    @StringRes
    fun handoffErrorMessageRes(error: Throwable): Int? {
        val coded = error as? HubCodedFailure ?: return null
        return when (coded.code) {
            "handoff_in_progress" -> R.string.agents_tasks_kernel_hand_over_err_in_progress
            "missing_sources" -> R.string.agents_tasks_kernel_hand_over_err_missing_sources
            "missing_workspace" -> R.string.agents_tasks_kernel_hand_over_err_missing_workspace
            "machine_offline" -> R.string.agents_tasks_kernel_hand_over_err_machine_offline
            else -> when (coded.status) {
                403 -> R.string.agents_tasks_kernel_hand_over_err_read_only
                423 -> R.string.agents_tasks_kernel_hand_over_err_locked
                502, 503, 504 -> R.string.agents_tasks_kernel_hand_over_err_gateway
                else -> null
            }
        }
    }

    @StringRes
    fun agentBindErrorMessageRes(error: Throwable): Int? {
        val coded = error as? HubCodedFailure ?: return null
        return when (coded.code) {
            "agent_not_listed" -> R.string.agents_tasks_kernel_agent_err_not_listed
            "machine_offline" -> R.string.agents_tasks_kernel_hand_over_err_machine_offline
            else -> when (coded.status) {
                403 -> R.string.agents_tasks_kernel_hand_over_err_read_only
                409 -> if (error.message?.contains("completed", ignoreCase = true) == true) {
                    R.string.agents_tasks_kernel_agent_err_completed
                } else {
                    null
                }
                423 -> R.string.agents_tasks_kernel_hand_over_err_locked
                502, 503, 504 -> R.string.agents_tasks_kernel_hand_over_err_gateway
                else -> null
            }
        }
    }
}

/** Linked Agent sessions section with Link agent action and per-row Unlink confirmation trigger. */
internal fun LazyListScope.coreTaskAgentsSection(
    agents: List<TodoAgent>,
    canWrite: Boolean,
    terminal: Boolean,
    busy: Boolean,
    onOpenSession: (SessionKey) -> Unit,
    onLinkAgent: () -> Unit,
    onUnlinkAgent: (TodoAgent) -> Unit,
    shownAgentKey: SessionKey? = null,
    showInPane: Boolean = false,
) {
    if (agents.isEmpty() && (!canWrite || terminal)) return
    val partitioned = CoreTaskHandoverSupport.splitLinkedAgents(agents)
    val ordered = partitioned.active + partitioned.released
    val showStatusTags = partitioned.active.isNotEmpty() && partitioned.released.isNotEmpty()

    item(key = "core-detail-agents-header") {
        JSectionHeader(
            title = stringResource(R.string.agents_tasks_kernel_linked_agents_title),
            count = ordered.size.takeIf { it > 0 },
            action = if (canWrite && !terminal) ({
                JTextButton(
                    text = stringResource(R.string.agents_tasks_kernel_agent_link_action),
                    onClick = onLinkAgent,
                    enabled = !busy,
                    icon = PersonaIcons.add,
                    modifier = Modifier.testTag("core-detail-agent-link"),
                )
            }) else null,
            modifier = Modifier.testTag("core-detail-agents-header"),
        )
    }

    if (ordered.isEmpty()) {
        item(key = "core-detail-agent-link-empty") {
            JGroupItem(GroupPosition.Single) {
                JRow(
                    title = stringResource(R.string.agents_tasks_kernel_agent_link_empty_row),
                    leadingIcon = PersonaIcons.add,
                    leadingIconTint = PersonaTheme.palette.accent,
                    onClick = onLinkAgent,
                    enabled = !busy,
                    modifier = Modifier.testTag("core-detail-agent-link-empty"),
                )
            }
        }
        return
    }

    val shownRawKey = shownAgentKey?.let(GroupKeys::rawKey)
    ordered.forEachIndexed { index, agent ->
        val isReleased = agent.releasedAt != null || agent.dismissedAt != null
        val canUnlink = canWrite && !isReleased
        val isShownInPane = showInPane && shownRawKey != null && GroupKeys.rawKey(agent.key) == shownRawKey
        item(key = "core-detail-agent-${agent.machineId}-${agent.sessionId}-$index") {
            JGroupItem(GroupPosition.of(index, ordered.size)) {
                CoreTaskLinkedAgentRow(
                    agent = agent,
                    isReleased = isReleased,
                    showActiveTag = showStatusTags && !isReleased,
                    isShownInPane = isShownInPane,
                    showInPane = showInPane,
                    canUnlink = canUnlink,
                    busy = busy,
                    onOpen = { onOpenSession(agent.key) },
                    onUnlink = { onUnlinkAgent(agent) },
                )
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun CoreTaskLinkedAgentRow(
    agent: TodoAgent,
    isReleased: Boolean,
    showActiveTag: Boolean,
    isShownInPane: Boolean,
    showInPane: Boolean,
    canUnlink: Boolean,
    busy: Boolean,
    onOpen: () -> Unit,
    onUnlink: () -> Unit,
) {
    val palette = PersonaTheme.palette
    val label = CoreTaskHandoverSupport.agentDisplayLabel(agent)
    val meta = listOfNotNull(
        GroupKeys.raw(agent.machineId).takeIf(String::isNotBlank),
        agent.agent?.trim()?.takeIf(String::isNotEmpty),
        TasksKernelFormat.formatTimestamp(agent.linkedAt).takeIf(String::isNotEmpty),
    ).joinToString(" · ").takeIf(String::isNotEmpty)

    JRow(
        onClick = onOpen,
        onClickLabel = if (showInPane) stringResource(R.string.agents_tasks_panes_agent_show_here) else null,
        selected = isShownInPane,
        chevron = !canUnlink && !showInPane,
        modifier = Modifier.testTag("core-detail-agent-row-${agent.machineId}-${agent.sessionId}"),
        trailing = if (canUnlink) ({
            JIconButton(
                icon = PersonaIcons.close,
                contentDescription = stringResource(R.string.agents_tasks_kernel_agent_unlink_action),
                onClick = onUnlink,
                enabled = !busy,
                raised = false,
                modifier = Modifier.testTag("core-detail-agent-unlink-${agent.machineId}-${agent.sessionId}"),
            )
        }) else null,
    ) {
        JIcon(
            icon = PersonaIcons.agents,
            contentDescription = null,
            tint = when {
                isShownInPane -> palette.accent
                isReleased -> palette.ink3
                else -> palette.ink2
            },
        )
        Spacer(Modifier.width(Tokens.Space.m))
        Column(
            modifier = Modifier.weight(1f),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.xxs),
        ) {
            Text(
                text = label,
                style = if (isShownInPane) PersonaTheme.type.bodyStrong else PersonaTheme.type.body,
                color = if (isReleased) palette.ink2 else palette.ink,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
            )
            if (isShownInPane || isReleased || showActiveTag) {
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                ) {
                    if (isShownInPane) {
                        JTag(
                            text = stringResource(R.string.agents_tasks_panes_showing_here),
                            status = Status.Working,
                            modifier = Modifier.testTag("core-detail-agent-shown-${agent.machineId}-${agent.sessionId}"),
                        )
                    }
                    if (isReleased) {
                        JTag(text = stringResource(R.string.agents_tasks_kernel_agent_released_tag))
                    } else if (showActiveTag) {
                        JTag(
                            text = stringResource(R.string.agents_tasks_kernel_agent_active_tag),
                            status = Status.Working,
                        )
                    }
                }
            }
            if (meta != null) {
                Text(
                    text = meta,
                    style = PersonaTheme.type.caption,
                    color = palette.ink3,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
    }
}

/** Modal sheet to hand over a Core Task (`POST /api/v1/tasks/{id}/handoffs`) with draft preservation. */
@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun CoreTaskHandoverSheet(
    address: TaskAddress,
    detail: CoreTaskDetail,
    controller: CoreTasksController,
    machines: List<Machine>,
    sessions: List<Session>,
    loadLaunchers: (suspend (String) -> List<AgentLauncher>)?,
    onDismiss: () -> Unit,
    onHandedOver: (TodoContextHandoff) -> Unit,
) {
    val linkedAgents = detail.task.content.agents
    val linkedKeys = remember(linkedAgents) { CoreTaskHandoverSupport.activeAgentKeys(linkedAgents) }
    val onlineMachines = remember(machines) { machines.filter { it.online } }
    val machineNames = remember(machines) { machines.associate { it.id to it.displayName } }
    val candidates = remember(sessions, machines, linkedAgents) {
        CoreTaskHandoverSupport.eligibleHandoverSessions(sessions, machines, linkedAgents)
    }

    val initialSession = candidates.firstOrNull()
    val initialKey = initialSession?.let { SessionKey(it.machineId, it.sessionId) }
    val initialMachine = initialSession?.machineId ?: onlineMachines.firstOrNull()?.id.orEmpty()
    val initialLauncher = CoreTaskHandoverSupport.defaultLauncherFor(initialSession).orEmpty()

    var query by remember { mutableStateOf("") }
    var selectedSessionKey by remember { mutableStateOf(initialKey) }
    var targetMachine by remember { mutableStateOf(initialMachine) }
    var launcherText by remember { mutableStateOf(initialLauncher) }
    var promptText by remember { mutableStateOf("") }
    var regenerate by remember { mutableStateOf(false) }
    var deferOnMissingSources by remember { mutableStateOf(false) }
    var availableLaunchers by remember { mutableStateOf<List<AgentLauncher>>(emptyList()) }
    var operationId by remember { mutableStateOf(UUID.randomUUID().toString()) }
    var saving by remember { mutableStateOf(false) }
    var errorText by remember { mutableStateOf<String?>(null) }
    var askDiscard by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    val fallbackError = stringResource(R.string.agents_tasks_kernel_action_failed)

    val visibleSessions = remember(candidates, machineNames, query) {
        CoreTaskHandoverSupport.filterSessions(candidates, machineNames, query)
    }

    LaunchedEffect(targetMachine, loadLaunchers) {
        if (loadLaunchers == null || targetMachine.isBlank()) {
            availableLaunchers = emptyList()
            return@LaunchedEffect
        }
        val fetched = runCatching { loadLaunchers(targetMachine) }.getOrDefault(emptyList())
        availableLaunchers = fetched
        if (launcherText.isBlank() && fetched.isNotEmpty()) {
            launcherText = fetched.first().name
        }
    }

    val unsaved = promptText.isNotBlank() ||
        regenerate ||
        deferOnMissingSources ||
        selectedSessionKey != initialKey ||
        targetMachine != initialMachine ||
        (launcherText.trim() != initialLauncher.trim() && launcherText.isNotBlank())
    val ready = launcherText.trim().isNotEmpty()

    if (askDiscard) {
        JDialog(
            onDismiss = { askDiscard = false },
            title = stringResource(R.string.agents_tasks_kernel_discard_title),
            text = stringResource(R.string.agents_tasks_kernel_discard_body),
            destructive = true,
            confirm = stringResource(R.string.agents_tasks_kernel_discard_action) to {
                askDiscard = false
                onDismiss()
            },
            dismiss = stringResource(R.string.agents_tasks_kernel_keep_editing) to { askDiscard = false },
        )
    }

    val readOnlyError = stringResource(R.string.agents_tasks_kernel_hand_over_err_read_only)
    val inProgressError = stringResource(R.string.agents_tasks_kernel_hand_over_err_in_progress)
    val missingSourcesError = stringResource(R.string.agents_tasks_kernel_hand_over_err_missing_sources)
    val missingWorkspaceError = stringResource(R.string.agents_tasks_kernel_hand_over_err_missing_workspace)
    val machineOfflineError = stringResource(R.string.agents_tasks_kernel_hand_over_err_machine_offline)
    val lockedError = stringResource(R.string.agents_tasks_kernel_hand_over_err_locked)
    val gatewayError = stringResource(R.string.agents_tasks_kernel_hand_over_err_gateway)

    fun mapHandoffError(error: Throwable): String {
        return when (CoreTaskHandoverSupport.handoffErrorMessageRes(error)) {
            R.string.agents_tasks_kernel_hand_over_err_read_only -> readOnlyError
            R.string.agents_tasks_kernel_hand_over_err_in_progress -> inProgressError
            R.string.agents_tasks_kernel_hand_over_err_missing_sources -> missingSourcesError
            R.string.agents_tasks_kernel_hand_over_err_missing_workspace -> missingWorkspaceError
            R.string.agents_tasks_kernel_hand_over_err_machine_offline -> machineOfflineError
            R.string.agents_tasks_kernel_hand_over_err_locked -> lockedError
            R.string.agents_tasks_kernel_hand_over_err_gateway -> gatewayError
            else -> error.message?.takeIf(String::isNotBlank) ?: fallbackError
        }
    }

    JSheet(
        onDismiss = onDismiss,
        title = stringResource(R.string.agents_tasks_kernel_hand_over_title),
        dismissible = !saving && !unsaved,
        onBlockedDismiss = { if (!saving) askDiscard = true },
        scrollable = true,
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .imePadding()
                .testTag("core-handover-sheet"),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            errorText?.let { message ->
                JNotice(
                    text = message,
                    status = Status.NeedsYou,
                    icon = PersonaIcons.error,
                    modifier = Modifier.testTag("core-handover-error"),
                )
            }

            Text(
                text = stringResource(R.string.agents_tasks_kernel_hand_over_intro),
                style = PersonaTheme.type.callout,
                color = PersonaTheme.palette.ink2,
                modifier = Modifier.testTag("core-handover-intro"),
            )

            if (onlineMachines.isNotEmpty()) {
                Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                    Text(
                        text = stringResource(R.string.agents_tasks_kernel_hand_over_machine_label),
                        style = PersonaTheme.type.caption,
                        color = PersonaTheme.palette.ink2,
                    )
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    ) {
                        onlineMachines.forEach { machine ->
                            JChip(
                                text = machine.displayName,
                                selected = targetMachine == machine.id,
                                onClick = {
                                    if (!saving) {
                                        targetMachine = machine.id
                                        if (selectedSessionKey?.machineId != machine.id) {
                                            selectedSessionKey = null
                                        }
                                        operationId = UUID.randomUUID().toString()
                                        errorText = null
                                    }
                                },
                                modifier = Modifier.testTag("core-handover-machine-${machine.id}"),
                            )
                        }
                    }
                }
            }

            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                Text(
                    text = stringResource(R.string.agents_tasks_kernel_hand_over_launcher_label),
                    style = PersonaTheme.type.caption,
                    color = PersonaTheme.palette.ink2,
                )
                if (availableLaunchers.isNotEmpty()) {
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                        verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs),
                    ) {
                        availableLaunchers.forEach { launcher ->
                            JChip(
                                text = launcher.title,
                                selected = launcherText.trim() == launcher.name,
                                onClick = {
                                    if (!saving) {
                                        launcherText = launcher.name
                                        selectedSessionKey = null
                                        operationId = UUID.randomUUID().toString()
                                        errorText = null
                                    }
                                },
                                modifier = Modifier.testTag("core-handover-launcher-chip-${launcher.name}"),
                            )
                        }
                    }
                }
                JTextField(
                    value = launcherText,
                    onValueChange = { next ->
                        launcherText = next
                        selectedSessionKey = null
                        operationId = UUID.randomUUID().toString()
                        errorText = null
                    },
                    placeholder = stringResource(R.string.agents_tasks_kernel_hand_over_launcher_placeholder),
                    singleLine = true,
                    enabled = !saving,
                    modifier = Modifier.fillMaxWidth().testTag("core-handover-launcher-input"),
                )
            }

            Column(verticalArrangement = Arrangement.spacedBy(Tokens.Space.xs)) {
                Text(
                    text = stringResource(R.string.agents_tasks_kernel_hand_over_target_label),
                    style = PersonaTheme.type.caption,
                    color = PersonaTheme.palette.ink2,
                )
                Text(
                    text = stringResource(R.string.agents_tasks_kernel_hand_over_target_hint),
                    style = PersonaTheme.type.micro,
                    color = PersonaTheme.palette.ink3,
                )
                if (CoreTaskHandoverSupport.showSearch(candidates.size)) {
                    JSearchField(
                        query = query,
                        onQueryChange = { query = it },
                        placeholder = stringResource(R.string.agents_tasks_kernel_hand_over_search_placeholder),
                        modifier = Modifier.fillMaxWidth().testTag("core-handover-search"),
                    )
                }
                when {
                    candidates.isEmpty() -> JNotice(
                        text = stringResource(R.string.agents_tasks_kernel_hand_over_no_sessions),
                        icon = PersonaIcons.agents,
                        modifier = Modifier.testTag("core-handover-empty-sessions"),
                    )
                    visibleSessions.isEmpty() -> JNotice(
                        text = stringResource(R.string.agents_tasks_kernel_hand_over_no_matching_sessions),
                        icon = PersonaIcons.agents,
                        modifier = Modifier.testTag("core-handover-no-match"),
                    )
                    else -> Column {
                        visibleSessions.forEachIndexed { index, session ->
                            val key = SessionKey(session.machineId, session.sessionId)
                            val isSelected = selectedSessionKey == key
                            val isLinked = GroupKeys.rawKey(key) in linkedKeys
                            val subtitle = listOfNotNull(
                                CoreTaskHandoverSupport.sessionLocation(session, machineNames).takeIf(String::isNotEmpty),
                                CoreTaskHandoverSupport.defaultLauncherFor(session),
                            ).joinToString(" · ").takeIf(String::isNotEmpty)
                            JGroupItem(GroupPosition.of(index, visibleSessions.size)) {
                                JRow(
                                    title = CoreTaskHandoverSupport.sessionTitle(session),
                                    subtitle = subtitle,
                                    leadingIcon = PersonaIcons.agents,
                                    selected = isSelected,
                                    enabled = !saving,
                                    chevron = false,
                                    titleAccessory = if (isLinked) ({
                                        JTag(text = stringResource(R.string.agents_tasks_kernel_hand_over_linked_tag))
                                    }) else null,
                                    trailing = if (isSelected) ({
                                        JIcon(PersonaIcons.done, contentDescription = null, tint = PersonaTheme.palette.accent)
                                    }) else null,
                                    onClick = {
                                        selectedSessionKey = key
                                        targetMachine = session.machineId
                                        CoreTaskHandoverSupport.defaultLauncherFor(session)?.let { launcherText = it }
                                        operationId = UUID.randomUUID().toString()
                                        errorText = null
                                    },
                                    modifier = Modifier.testTag("core-handover-session-${session.machineId}-${session.sessionId}"),
                                )
                            }
                        }
                    }
                }
            }

            JTextField(
                value = promptText,
                onValueChange = { next ->
                    promptText = next
                    operationId = UUID.randomUUID().toString()
                },
                label = stringResource(R.string.agents_tasks_kernel_hand_over_prompt_label),
                placeholder = stringResource(R.string.agents_tasks_kernel_hand_over_prompt_placeholder),
                minLines = 2,
                maxLines = 5,
                enabled = !saving,
                readingContent = true,
                modifier = Modifier.fillMaxWidth().testTag("core-handover-prompt-input"),
            )

            Column {
                JGroupItem(GroupPosition.of(0, 2)) {
                    JSwitchRow(
                        title = stringResource(R.string.agents_tasks_kernel_hand_over_regenerate_title),
                        subtitle = stringResource(R.string.agents_tasks_kernel_hand_over_regenerate_subtitle),
                        checked = regenerate,
                        onCheckedChange = { next ->
                            regenerate = next
                            operationId = UUID.randomUUID().toString()
                        },
                        enabled = !saving,
                        modifier = Modifier.testTag("core-handover-regenerate-switch"),
                    )
                }
                JGroupItem(GroupPosition.of(1, 2)) {
                    JSwitchRow(
                        title = stringResource(R.string.agents_tasks_kernel_hand_over_defer_missing_title),
                        subtitle = stringResource(R.string.agents_tasks_kernel_hand_over_defer_missing_subtitle),
                        checked = deferOnMissingSources,
                        onCheckedChange = { next ->
                            deferOnMissingSources = next
                            operationId = UUID.randomUUID().toString()
                        },
                        enabled = !saving,
                        modifier = Modifier.testTag("core-handover-defer-missing-switch"),
                    )
                }
            }

            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
            ) {
                JButton(
                    text = stringResource(persona.core.designsystem.R.string.designsystem_cancel),
                    onClick = { if (unsaved) askDiscard = true else onDismiss() },
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Medium,
                    enabled = !saving,
                    modifier = Modifier.testTag("core-handover-cancel"),
                )
                JButton(
                    text = stringResource(R.string.agents_tasks_kernel_hand_over_submit),
                    onClick = {
                        val trimmedLauncher = launcherText.trim()
                        if (trimmedLauncher.isEmpty() || saving) return@JButton
                        saving = true
                        errorText = null
                        scope.launch {
                            val result = controller.handoff(
                                address,
                                CoreTaskHandoffInput(
                                    operationId = operationId,
                                    machine = targetMachine.trim().takeIf(String::isNotEmpty),
                                    launcher = trimmedLauncher,
                                    prompt = promptText.trim().takeIf(String::isNotEmpty),
                                    regenerate = regenerate,
                                    deferOnMissingSources = deferOnMissingSources,
                                ),
                            )
                            saving = false
                            result.onSuccess { record ->
                                onHandedOver(record)
                            }.onFailure { error ->
                                errorText = mapHandoffError(error)
                            }
                        }
                    },
                    kind = JButtonKind.Primary,
                    size = JButtonSize.Medium,
                    icon = PersonaIcons.handToAI,
                    enabled = ready && !saving,
                    loading = saving,
                    modifier = Modifier.testTag("core-handover-submit"),
                )
            }
        }
    }
}

/** Modal sheet to bind an existing online Agent session to a Core Task (`PUT /api/v1/tasks/{id}/agents/{mid}/{sid}`). */
@Composable
internal fun CoreTaskLinkAgentSheet(
    address: TaskAddress,
    detail: CoreTaskDetail,
    controller: CoreTasksController,
    machines: List<Machine>,
    sessions: List<Session>,
    onDismiss: () -> Unit,
    onLinked: () -> Unit,
) {
    val linkedAgents = detail.task.content.agents
    val machineNames = remember(machines) { machines.associate { it.id to it.displayName } }
    val candidates = remember(sessions, machines, linkedAgents) {
        CoreTaskHandoverSupport.eligibleBindSessions(sessions, machines, linkedAgents)
    }

    var query by remember { mutableStateOf("") }
    var selectedKey by remember(candidates) {
        mutableStateOf(candidates.firstOrNull()?.let { SessionKey(it.machineId, it.sessionId) })
    }
    var saving by remember { mutableStateOf(false) }
    var errorText by remember { mutableStateOf<String?>(null) }
    val scope = rememberCoroutineScope()
    val fallbackError = stringResource(R.string.agents_tasks_kernel_action_failed)
    val notListedError = stringResource(R.string.agents_tasks_kernel_agent_err_not_listed)
    val completedError = stringResource(R.string.agents_tasks_kernel_agent_err_completed)
    val machineOfflineError = stringResource(R.string.agents_tasks_kernel_hand_over_err_machine_offline)
    val readOnlyError = stringResource(R.string.agents_tasks_kernel_hand_over_err_read_only)
    val lockedError = stringResource(R.string.agents_tasks_kernel_hand_over_err_locked)
    val gatewayError = stringResource(R.string.agents_tasks_kernel_hand_over_err_gateway)

    val visibleSessions = remember(candidates, machineNames, query) {
        CoreTaskHandoverSupport.filterSessions(candidates, machineNames, query)
    }
    val chosen = visibleSessions.firstOrNull { SessionKey(it.machineId, it.sessionId) == selectedKey }

    fun mapBindError(error: Throwable): String {
        return when (CoreTaskHandoverSupport.agentBindErrorMessageRes(error)) {
            R.string.agents_tasks_kernel_agent_err_not_listed -> notListedError
            R.string.agents_tasks_kernel_agent_err_completed -> completedError
            R.string.agents_tasks_kernel_hand_over_err_machine_offline -> machineOfflineError
            R.string.agents_tasks_kernel_hand_over_err_read_only -> readOnlyError
            R.string.agents_tasks_kernel_hand_over_err_locked -> lockedError
            R.string.agents_tasks_kernel_hand_over_err_gateway -> gatewayError
            else -> error.message?.takeIf(String::isNotBlank) ?: fallbackError
        }
    }

    JSheet(
        onDismiss = onDismiss,
        title = stringResource(R.string.agents_tasks_kernel_agent_link_title),
        dismissible = !saving,
        scrollable = true,
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .imePadding()
                .testTag("core-link-agent-sheet"),
            verticalArrangement = Arrangement.spacedBy(Tokens.Space.m),
        ) {
            errorText?.let { message ->
                JNotice(
                    text = message,
                    status = Status.NeedsYou,
                    icon = PersonaIcons.error,
                    modifier = Modifier.testTag("core-link-agent-error"),
                )
            }

            if (CoreTaskHandoverSupport.showSearch(candidates.size)) {
                JSearchField(
                    query = query,
                    onQueryChange = { query = it },
                    placeholder = stringResource(R.string.agents_tasks_kernel_hand_over_search_placeholder),
                    modifier = Modifier.fillMaxWidth().testTag("core-link-agent-search"),
                )
            }

            when {
                candidates.isEmpty() -> JNotice(
                    text = stringResource(R.string.agents_tasks_kernel_agent_link_no_candidates),
                    icon = PersonaIcons.agents,
                    modifier = Modifier.testTag("core-link-agent-empty"),
                )
                visibleSessions.isEmpty() -> JNotice(
                    text = stringResource(R.string.agents_tasks_kernel_hand_over_no_matching_sessions),
                    icon = PersonaIcons.agents,
                    modifier = Modifier.testTag("core-link-agent-no-match"),
                )
                else -> Column {
                    visibleSessions.forEachIndexed { index, session ->
                        val key = SessionKey(session.machineId, session.sessionId)
                        val isSelected = selectedKey == key
                        val subtitle = listOfNotNull(
                            CoreTaskHandoverSupport.sessionLocation(session, machineNames).takeIf(String::isNotEmpty),
                            CoreTaskHandoverSupport.defaultLauncherFor(session),
                        ).joinToString(" · ").takeIf(String::isNotEmpty)
                        JGroupItem(GroupPosition.of(index, visibleSessions.size)) {
                            JRow(
                                title = CoreTaskHandoverSupport.sessionTitle(session),
                                subtitle = subtitle,
                                leadingIcon = PersonaIcons.agents,
                                selected = isSelected,
                                enabled = !saving,
                                chevron = false,
                                trailing = if (isSelected) ({
                                    JIcon(PersonaIcons.done, contentDescription = null, tint = PersonaTheme.palette.accent)
                                }) else null,
                                onClick = {
                                    selectedKey = key
                                    errorText = null
                                },
                                modifier = Modifier.testTag("core-link-agent-option-${session.machineId}-${session.sessionId}"),
                            )
                        }
                    }
                }
            }

            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(Tokens.Space.s, Alignment.End),
            ) {
                JButton(
                    text = stringResource(persona.core.designsystem.R.string.designsystem_cancel),
                    onClick = onDismiss,
                    kind = JButtonKind.Quiet,
                    size = JButtonSize.Medium,
                    enabled = !saving,
                    modifier = Modifier.testTag("core-link-agent-cancel"),
                )
                JButton(
                    text = stringResource(R.string.agents_tasks_kernel_agent_link_confirm),
                    onClick = {
                        val target = chosen ?: return@JButton
                        if (saving) return@JButton
                        saving = true
                        errorText = null
                        scope.launch {
                            val result = controller.bindAgent(address, target.machineId, target.sessionId)
                            saving = false
                            result.onSuccess { onLinked() }.onFailure { error ->
                                errorText = mapBindError(error)
                            }
                        }
                    },
                    kind = JButtonKind.Primary,
                    size = JButtonSize.Medium,
                    icon = PersonaIcons.link,
                    enabled = chosen != null && !saving,
                    loading = saving,
                    modifier = Modifier.testTag("core-link-agent-submit"),
                )
            }
        }
    }
}

/** Confirmation dialog for unlinking a linked Agent (`DELETE /api/v1/tasks/{id}/agents/{mid}/{sid}`). */
@Composable
internal fun CoreTaskUnlinkAgentDialog(
    agent: TodoAgent,
    busy: Boolean,
    onDismiss: () -> Unit,
    onConfirm: () -> Unit,
) {
    JDialog(
        onDismiss = { if (!busy) onDismiss() },
        title = stringResource(R.string.agents_tasks_kernel_agent_unlink_title),
        text = stringResource(
            R.string.agents_tasks_kernel_agent_unlink_body,
            CoreTaskHandoverSupport.agentDisplayLabel(agent),
        ),
        destructive = true,
        confirmLoading = busy,
        confirm = stringResource(R.string.agents_tasks_kernel_agent_unlink_action) to onConfirm,
    )
}
