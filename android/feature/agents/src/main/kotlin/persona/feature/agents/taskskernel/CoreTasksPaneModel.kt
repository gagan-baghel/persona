package persona.feature.agents.taskskernel

import java.time.Instant
import persona.core.contracts.AgentState
import persona.core.contracts.GroupKeys
import persona.core.contracts.Interaction
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.Todo
import persona.core.contracts.TodoAgent
import persona.core.contracts.api.TaskAddress
import persona.core.contracts.generated.TaskID
import persona.core.contracts.generated.TaskManagerID
import persona.core.domain.tasks.todoAgentState

/**
 * Width thresholds (in dp) for the wide-screen Tasks workspace panes (aligned with web
 * `tasks-session-layout.ts` and `docs/design/DESIGN_SYSTEM.md` "Tasks page panes").
 */
object CoreTasksPaneMetrics {
    const val LIST_PANE_WIDTH_DP = 320f
    const val DETAIL_MIN_DP = 420f
    const val SESSION_MIN_DP = 360f
    const val SESSION_DEFAULT_DP = 480f
}

/** Explicit user fold preferences for the Tasks detail and session panes; never overwritten by auto-folding. */
data class CoreTasksPanePrefs(
    val detailFolded: Boolean = false,
    val sessionFolded: Boolean = false,
    /** When both panes are enabled but only one fits, prefer the session only after an explicit request. */
    val preferSession: Boolean = false,
) {
    /** Folds or unfolds the detail pane while guaranteeing at least one of detail/session remains open. */
    fun withDetailFolded(folded: Boolean): CoreTasksPanePrefs = copy(
        detailFolded = folded,
        sessionFolded = if (folded) false else sessionFolded,
        preferSession = false,
    )

    /** Folds or unfolds the session pane while guaranteeing at least one of detail/session remains open. */
    fun withSessionFolded(folded: Boolean): CoreTasksPanePrefs = copy(
        sessionFolded = folded,
        detailFolded = if (folded) false else detailFolded,
        preferSession = !folded,
    )
}

/** Resolved layout for the Tasks workspace panes given available width and explicit user preferences. */
data class CoreTasksPaneLayout(
    /** True when the window can show the side-by-side Tasks workspace (false on phones / narrow screens). */
    val wide: Boolean,
    val showList: Boolean,
    val showDetail: Boolean,
    val showSession: Boolean,
    /** True when the detail pane was folded solely for room (3 panes did not fit); [CoreTasksPanePrefs] stays untouched. */
    val detailAutoFolded: Boolean,
    val listWidthDp: Float,
    val detailWidthDp: Float,
    val sessionWidthDp: Float,
)

/**
 * Resolves which Tasks panes are visible for [availableWidthDp] without mutating [prefs].
 *
 * - When [hasListPane] is true (Tasks page): widths below `LIST_PANE_WIDTH_DP + SESSION_MIN_DP` (680 dp)
 *   stay single-column (phone flow). Wider windows show list + detail + session when `room >= DETAIL_MIN_DP + SESSION_MIN_DP`,
 *   otherwise keep detail beside the list until the user opens the session or folds detail.
 * - When [hasListPane] is false (direct task detail entry): widths below `DETAIL_MIN_DP + SESSION_MIN_DP` (780 dp)
 *   keep detail alone; wider windows show detail beside session.
 */
fun resolveCoreTasksPaneLayout(
    availableWidthDp: Float,
    hasListPane: Boolean,
    prefs: CoreTasksPanePrefs,
): CoreTasksPaneLayout {
    val listWidth = if (hasListPane) CoreTasksPaneMetrics.LIST_PANE_WIDTH_DP else 0f
    val room = (availableWidthDp - listWidth).coerceAtLeast(0f)
    val bothThreshold = CoreTasksPaneMetrics.DETAIL_MIN_DP + CoreTasksPaneMetrics.SESSION_MIN_DP
    val minWideRoom = if (hasListPane) CoreTasksPaneMetrics.SESSION_MIN_DP else bothThreshold
    if (availableWidthDp <= 0f || room < minWideRoom) {
        return CoreTasksPaneLayout(
            wide = false,
            showList = hasListPane,
            showDetail = !hasListPane,
            showSession = false,
            detailAutoFolded = false,
            listWidthDp = if (hasListPane) availableWidthDp.coerceAtLeast(0f) else 0f,
            detailWidthDp = if (hasListPane) 0f else availableWidthDp.coerceAtLeast(0f),
            sessionWidthDp = 0f,
        )
    }

    val fitsBoth = room >= bothThreshold
    val showSession = !prefs.sessionFolded && (fitsBoth || prefs.detailFolded || prefs.preferSession)
    val showDetail = !showSession || (fitsBoth && !prefs.detailFolded)
    val sessionWidth = when {
        !showSession -> 0f
        !showDetail -> room
        else -> minOf(CoreTasksPaneMetrics.SESSION_DEFAULT_DP, room - CoreTasksPaneMetrics.DETAIL_MIN_DP)
    }
    return CoreTasksPaneLayout(
        wide = true,
        showList = hasListPane,
        showDetail = showDetail,
        showSession = showSession,
        detailAutoFolded = !fitsBoth && showSession && !prefs.detailFolded,
        listWidthDp = listWidth,
        detailWidthDp = room - sessionWidth,
        sessionWidthDp = sessionWidth,
    )
}

/**
 * Toggles the detail pane from the session pane's header button or task eyebrow.
 * When detail was auto-folded because 3 panes did not fit, revealing detail folds the session pane instead.
 */
fun toggleDetailPane(layout: CoreTasksPaneLayout, prefs: CoreTasksPanePrefs): CoreTasksPanePrefs = when {
    layout.showDetail -> prefs.withDetailFolded(true)
    layout.detailAutoFolded -> prefs.withSessionFolded(true)
    else -> prefs.withDetailFolded(false)
}

/** Toggles the session pane from the detail pane's header button. */
fun toggleSessionPane(layout: CoreTasksPaneLayout, prefs: CoreTasksPanePrefs): CoreTasksPanePrefs =
    prefs.withSessionFolded(layout.showSession)

/** Status dot carried on the folded session-pane toggle button. */
enum class CoreTaskPaneDot { NeedsYou, Working, Unread }

data class LinkedTaskAgent(
    val agent: TodoAgent,
    val state: AgentState,
)

data class SplitLinkedTaskAgents(
    val active: List<LinkedTaskAgent>,
    val history: List<TodoAgent>,
)

private val PrimaryAgentOrder = listOf(AgentState.NeedsYou, AgentState.Working, AgentState.Unread)

/**
 * Partitions a task's linked Agents into active vs past sessions in link order, matching web `splitLinkedAgents`.
 */
fun splitTaskLinkedAgents(
    agents: List<TodoAgent>,
    doneAt: String?,
    sessions: List<Session>,
    pendingCards: Map<SessionKey, List<Interaction>>,
): SplitLinkedTaskAgents {
    if (agents.isEmpty()) return SplitLinkedTaskAgents(emptyList(), emptyList())
    val sessionByRawKey = sessions.associateBy { GroupKeys.rawKey(it.key) }
    val active = mutableListOf<LinkedTaskAgent>()
    val history = mutableListOf<TodoAgent>()
    val isDone = !doneAt.isNullOrBlank()
    for (agent in agents) {
        if (!agent.releasedAt.isNullOrBlank() || !agent.dismissedAt.isNullOrBlank()) {
            history += agent
            continue
        }
        val rawKey = GroupKeys.rawKey(agent.key)
        val session = sessionByRawKey[rawKey]
        if (session != null) {
            val state = todoAgentState(agent.key, session, pendingCards)
            val running = state == AgentState.Working || state == AgentState.NeedsYou
            if (state == AgentState.Offline || (isDone && !running)) {
                history += agent
            } else {
                active += LinkedTaskAgent(agent = agent, state = state)
            }
        } else if (isDone) {
            history += agent
        } else {
            active += LinkedTaskAgent(agent = agent, state = AgentState.Unknown)
        }
    }
    return SplitLinkedTaskAgents(active = active, history = history)
}

/** Picks the active linked Agent that most needs attention: NeedsYou > Working > Unread > first linked. */
fun primaryActiveTaskAgent(active: List<LinkedTaskAgent>): TodoAgent? {
    for (want in PrimaryAgentOrder) {
        val hit = active.firstOrNull { it.state == want }
        if (hit != null) return hit.agent
    }
    return active.firstOrNull()?.agent
}

/** Picks the most recently linked past session (tie-breaking on the later element, matching web `latestHistoryAgent`). */
fun latestHistoryTaskAgent(history: List<TodoAgent>): TodoAgent? {
    var latest: TodoAgent? = null
    var latestEpochMs = Long.MIN_VALUE
    for (agent in history) {
        val epochMs = parseInstantOrZero(agent.linkedAt)
        if (latest == null || epochMs >= latestEpochMs) {
            latest = agent
            latestEpochMs = epochMs
        }
    }
    return latest
}

/**
 * Resolves the Agent shown in the Tasks session pane: the user's explicit in-place pick while it remains linked,
 * else the primary active Agent, else the latest past Agent, else null.
 */
fun selectPaneAgent(linked: SplitLinkedTaskAgents, pickedKey: SessionKey?): TodoAgent? {
    if (pickedKey != null) {
        val target = GroupKeys.rawKey(pickedKey)
        val match = linked.active.firstOrNull { GroupKeys.rawKey(it.agent.key) == target }?.agent
            ?: linked.history.firstOrNull { GroupKeys.rawKey(it.key) == target }
        if (match != null) return match
    }
    return primaryActiveTaskAgent(linked.active) ?: latestHistoryTaskAgent(linked.history)
}

/** Resolves the status dot shown on a folded session-pane toggle for the task's shown Agent. */
fun paneDotForAgent(linked: SplitLinkedTaskAgents, shownAgent: TodoAgent?): CoreTaskPaneDot? {
    if (shownAgent == null) return null
    val target = GroupKeys.rawKey(shownAgent.key)
    val state = linked.active.firstOrNull { GroupKeys.rawKey(it.agent.key) == target }?.state
    return when (state) {
        AgentState.NeedsYou -> CoreTaskPaneDot.NeedsYou
        AgentState.Working -> CoreTaskPaneDot.Working
        AgentState.Unread -> CoreTaskPaneDot.Unread
        else -> null
    }
}

/** Compact subtask projection rendered in the right pane when the selected task has no direct linked Agent. */
data class CoreTaskSubtask(
    val address: TaskAddress,
    val title: String,
    val dot: CoreTaskPaneDot?,
    val done: Boolean,
    val agentCount: Int,
)

/**
 * Resolves direct non-cancelled subtasks of [taskAddress] from [todos], sorted by urgency
 * (NeedsYou -> Working -> Unread -> Open -> Done) matching the web no-agent session pane.
 */
fun resolveTaskSubtasks(
    taskAddress: TaskAddress,
    todos: List<Todo>,
    sessions: List<Session>,
    pendingCards: Map<SessionKey, List<Interaction>>,
): List<CoreTaskSubtask> {
    if (todos.isEmpty()) return emptyList()
    val parentId = taskAddress.id.raw
    val parentManager = taskAddress.manager.raw.trim()
    val children = todos.filter { todo ->
        val todoManager = todo.manager?.trim()
        todo.id != parentId &&
            todo.partOf?.trim() == parentId &&
            !todo.isCancelled &&
            (parentManager.isEmpty() || todoManager.isNullOrEmpty() || todoManager == parentManager)
    }
    if (children.isEmpty()) return emptyList()
    return children.map { child ->
        val linked = splitTaskLinkedAgents(child.agents, child.doneAt, sessions, pendingCards)
        val primary = primaryActiveTaskAgent(linked.active)
        val dot = paneDotForAgent(linked, primary)
        val childManager = child.manager?.trim()?.takeIf(String::isNotEmpty)?.let(::TaskManagerID) ?: taskAddress.manager
        val priority = when {
            child.isDone -> 4
            dot == CoreTaskPaneDot.NeedsYou -> 0
            dot == CoreTaskPaneDot.Working -> 1
            dot == CoreTaskPaneDot.Unread -> 2
            else -> 3
        }
        Triple(
            priority,
            parseInstantOrZero(child.updatedAt ?: child.createdAt),
            CoreTaskSubtask(
                address = TaskAddress(childManager, TaskID(child.id)),
                title = child.title.trim().ifEmpty { child.id },
                dot = dot,
                done = child.isDone,
                agentCount = linked.active.size,
            ),
        )
    }.sortedWith(
        compareBy<Triple<Int, Long, CoreTaskSubtask>> { it.first }
            .thenByDescending { it.second }
            .thenBy { it.third.title.lowercase() },
    ).map { it.third }
}

private fun parseInstantOrZero(iso: String?): Long {
    val trimmed = iso?.trim()?.takeIf(String::isNotEmpty) ?: return 0L
    return try {
        Instant.parse(trimmed).toEpochMilli()
    } catch (_: Exception) {
        0L
    }
}
