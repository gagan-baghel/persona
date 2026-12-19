package persona.core.domain.workspaceboard

import java.util.Locale
import persona.core.contracts.AgentState
import persona.core.contracts.Interaction
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.Todo
import persona.core.contracts.WorkspaceBoardAction
import persona.core.contracts.WorkspaceBoardCard
import persona.core.contracts.WorkspaceBoardCardChange
import persona.core.contracts.WorkspaceBoardMutation
import persona.core.contracts.WorkspaceBoardState
import persona.core.contracts.api.AgentWorkspace
import persona.core.contracts.parseTime
import persona.core.domain.sort.AgentPreferences
import persona.core.domain.tasks.TriageStatus
import persona.core.domain.tasks.acceptedAtRest
import persona.core.domain.tasks.deliveredAwaitingReview
import persona.core.domain.tasks.reviewState
import persona.core.domain.tasks.triageStatus
import persona.core.domain.tasks.waitsForOwner

/** Auto-view lanes aligned with `web/src/lib/workspace-board-auto.ts` (`WORK_LANES`). */
enum class WorkspaceWorkLane(val wire: String) {
    NeedsYou("needs_you"),
    Working("working"),
    Review("review"),
    Planned("planned"),
    Idle("idle"),
}

/** One entry rendered inside an Auto lane: bound workspace card, unbound session, or to-do. */
sealed interface WorkspaceAutoItem {
    val id: String
    val lane: WorkspaceWorkLane
    val title: String
    val activityMillis: Long
    val pinned: Boolean

    data class BoundWorkspace(
        override val id: String,
        override val lane: WorkspaceWorkLane,
        override val title: String,
        override val activityMillis: Long,
        override val pinned: Boolean,
        val card: WorkspaceBoardCard,
    ) : WorkspaceAutoItem

    data class UnboundSession(
        override val id: String,
        override val lane: WorkspaceWorkLane,
        override val title: String,
        override val activityMillis: Long,
        val session: Session,
    ) : WorkspaceAutoItem {
        override val pinned: Boolean = false
    }

    data class LinkedTodo(
        override val id: String,
        override val lane: WorkspaceWorkLane,
        override val title: String,
        override val activityMillis: Long,
        val todo: Todo,
        val status: TriageStatus,
    ) : WorkspaceAutoItem {
        override val pinned: Boolean = false
    }
}

data class WorkspaceAutoLaneGroup(
    val lane: WorkspaceWorkLane,
    val items: List<WorkspaceAutoItem>,
)

/** O(N+M) pre-built lookups matching `web/src/lib/workspace-board-index.ts`. */
class WorkspaceBoardIndex(
    machines: List<Machine>,
    sessions: List<Session>,
    workspaces: List<AgentWorkspace>,
) {
    private val machineMap: Map<String, Machine> = LinkedHashMap<String, Machine>(machines.size).apply {
        for (machine in machines) putIfAbsent(machine.id, machine)
    }

    private val sessionGroups: Map<String, List<Session>> = LinkedHashMap<String, MutableList<Session>>().apply {
        for (session in sessions) {
            val key = placeKey(session.machineId, session.workspaceCwd?.takeIf(String::isNotBlank) ?: session.cwd)
                ?: continue
            getOrPut(key) { ArrayList() }.add(session)
        }
    }

    private val workspaceById: Map<String, Int>
    private val workspaceByPlace: Map<String, Int>
    private val allWorkspaces: List<AgentWorkspace> = workspaces

    init {
        val byId = LinkedHashMap<String, Int>(workspaces.size)
        val byPlace = LinkedHashMap<String, Int>(workspaces.size)
        workspaces.forEachIndexed { index, ws ->
            if (ws.id.isNotEmpty()) byId.putIfAbsent(ws.id, index)
            val key = placeKey(ws.machineId, ws.cwd)
            if (key != null) byPlace.putIfAbsent(key, index)
        }
        workspaceById = byId
        workspaceByPlace = byPlace
    }

    fun machineOf(machineId: String): Machine? = machineMap[machineId]

    fun sessionsOf(card: WorkspaceBoardCard): List<Session> {
        val key = placeKey(card.machineId, card.cwd) ?: return emptyList()
        return sessionGroups[key] ?: emptyList()
    }

    fun workspaceOf(card: WorkspaceBoardCard): AgentWorkspace? {
        val key = placeKey(card.machineId, card.cwd)
        val i = workspaceById[card.workspaceId]
        val j = key?.let { workspaceByPlace[it] }
        val first = when {
            i == null -> j
            j == null -> i
            else -> minOf(i, j)
        }
        return first?.let { allWorkspaces.getOrNull(it) }
    }
}

private fun placeKey(machineId: String, cwd: String): String? {
    val dir = workspaceDirectoryKey(cwd) ?: return null
    return "$machineId\u0000$dir"
}

/** A removed selection falls back to the first persisted column (`selectedColumn`). */
fun selectedBoardColumn(board: WorkspaceBoardState, columnId: String): String =
    if (board.columns.any { it.id == columnId }) columnId else board.columns.firstOrNull()?.id.orEmpty()

/** Cards belonging to [columnId] after search, machine, and archived filters; pinned first (`columnCards`). */
fun columnBoardCards(
    board: WorkspaceBoardState,
    columnId: String,
    search: String = "",
    machineId: String = "",
    archived: Boolean = false,
): List<WorkspaceBoardCard> {
    val query = search.trim().lowercase(Locale.ROOT)
    val matching = board.cards.filter { card ->
        card.columnId == columnId &&
            card.archived == archived &&
            (machineId.isEmpty() || card.machineId == machineId) &&
            (query.isEmpty() || "${card.title} ${card.cwd} ${card.branch.orEmpty()} ${card.machineId}".lowercase(Locale.ROOT).contains(query))
    }
    val pinned = matching.filter { it.pinned }
    val regular = matching.filterNot { it.pinned }
    return pinned + regular
}

/** Finds an existing board card already bound to [workspace] (`boundCard`). */
fun boundBoardCard(board: WorkspaceBoardState, workspace: AgentWorkspace): WorkspaceBoardCard? =
    board.cards.firstOrNull { card ->
        card.machineId == workspace.machineId && sameWorkspaceDirectory(card.cwd, workspace.cwd)
    }

/**
 * Projects reversible metadata edits optimistically while a mutation is in flight (`optimisticBoard`).
 * Additions (`add_card`, `add_column`) wait for server-assigned IDs and canonical paths.
 */
fun optimisticWorkspaceBoard(board: WorkspaceBoardState, mutation: WorkspaceBoardMutation): WorkspaceBoardState {
    if (mutation.action == WorkspaceBoardAction.BATCH_CARDS) {
        return mutation.changes.orEmpty().fold(board) { current, change ->
            var next = current
            if (change.columnId != null) {
                next = optimisticWorkspaceBoard(
                    next,
                    WorkspaceBoardMutation(
                        revision = next.revision,
                        action = WorkspaceBoardAction.MOVE_CARD,
                        id = change.id,
                        columnId = change.columnId,
                        beforeId = change.beforeId,
                    ),
                )
            }
            optimisticWorkspaceBoard(
                next,
                WorkspaceBoardMutation(
                    revision = next.revision,
                    action = WorkspaceBoardAction.UPDATE_CARD,
                    id = change.id,
                    pinned = change.pinned,
                    archived = change.archived,
                ),
            )
        }
    }
    return when (mutation.action) {
        WorkspaceBoardAction.MOVE_CARD -> {
            val card = board.cards.firstOrNull { it.id == mutation.id } ?: return board
            val targetColumn = mutation.columnId ?: return board
            if (mutation.id == mutation.beforeId) return board
            board.copy(cards = insertBefore(board.cards, card.copy(columnId = targetColumn), mutation.beforeId) { it.id })
        }
        WorkspaceBoardAction.UPDATE_CARD -> {
            val targetId = mutation.id ?: return board
            board.copy(
                cards = board.cards.map { card ->
                    if (card.id != targetId) card
                    else card.copy(
                        title = mutation.title ?: card.title,
                        pinned = mutation.pinned ?: card.pinned,
                        archived = mutation.archived ?: card.archived,
                    )
                },
            )
        }
        WorkspaceBoardAction.MOVE_COLUMN -> {
            val col = board.columns.firstOrNull { it.id == mutation.id } ?: return board
            if (mutation.id == mutation.beforeId) return board
            board.copy(columns = insertBefore(board.columns, col, mutation.beforeId) { it.id })
        }
        WorkspaceBoardAction.UPDATE_COLUMN -> {
            val targetId = mutation.id ?: return board
            val newTitle = mutation.title ?: return board
            board.copy(columns = board.columns.map { col -> if (col.id == targetId) col.copy(title = newTitle) else col })
        }
        else -> board
    }
}

/**
 * Computes exact inverse changes for a `batch_cards` mutation so Undo restores columns, ordering (`before_id`),
 * pinned state, and archive flags (`inverseBoardChanges`).
 */
fun inverseWorkspaceBoardChanges(
    board: WorkspaceBoardState,
    changes: List<WorkspaceBoardCardChange>,
): List<WorkspaceBoardCardChange> {
    val byId = changes.associateBy { it.id }
    val nextInColumn = HashMap<String, String>()
    val inverse = ArrayList<WorkspaceBoardCardChange>(changes.size)
    for (index in board.cards.lastIndex downTo 0) {
        val card = board.cards[index]
        val change = byId[card.id]
        if (change != null) {
            inverse.add(
                WorkspaceBoardCardChange(
                    id = card.id,
                    columnId = if (change.columnId != null) card.columnId else null,
                    beforeId = if (change.columnId != null) nextInColumn[card.columnId].orEmpty() else null,
                    pinned = if (change.pinned != null) card.pinned else null,
                    archived = if (change.archived != null) card.archived else null,
                ),
            )
        }
        nextInColumn[card.columnId] = card.id
    }
    return inverse
}

private fun <T> insertBefore(items: List<T>, item: T, beforeId: String?, idOf: (T) -> String): List<T> {
    val itemId = idOf(item)
    val rest = items.filterTo(ArrayList(items.size)) { idOf(it) != itemId }
    val index = if (!beforeId.isNullOrEmpty()) rest.indexOfFirst { idOf(it) == beforeId } else -1
    if (index < 0) rest.add(item) else rest.add(index, item)
    return rest
}

/** Auto lane computed from a card's live sessions (`autoLaneOf`). */
fun autoLaneOf(sessions: List<Session>, mutes: AgentPreferences = AgentPreferences()): WorkspaceWorkLane = when {
    sessions.any { it.agentState == AgentState.NeedsYou } -> WorkspaceWorkLane.NeedsYou
    sessions.any { it.agentState == AgentState.Working } -> WorkspaceWorkLane.Working
    sessions.any { isSessionReviewable(it, mutes) } -> WorkspaceWorkLane.Review
    else -> WorkspaceWorkLane.Idle
}

private fun isSessionReviewable(session: Session, mutes: AgentPreferences): Boolean {
    if (session.agentState == AgentState.Unread) return true
    if (session.work?.justFinished == true && session.agentState != AgentState.NeedsYou && session.agentState != AgentState.Working) {
        if (session.view != null) return true
        val spaceKey = session.spaceName?.takeIf { it.isNotBlank() }?.let { "${session.machineId}/$it" }
        return !mutes.mutes(session.key.path, spaceKey)
    }
    return false
}

/** Latest activity timestamp in epoch ms parsed via [parseTime] (`autoActivity`). */
fun autoActivityMillis(sessions: List<Session>): Long {
    var latest = 0L
    for (session in sessions) {
        val at = parseTime(session.updatedAt ?: session.stateSince)?.toEpochMilli() ?: 0L
        if (at > latest) latest = at
    }
    return latest
}

/** Most urgent & recently active session to open from a workspace card (`autoFocusSession`). */
fun autoFocusSession(sessions: List<Session>): Session? {
    val needy = sessions.filter { it.agentState == AgentState.NeedsYou }
    val working = sessions.filter { it.agentState == AgentState.Working }
    val pool = when {
        needy.isNotEmpty() -> needy
        working.isNotEmpty() -> working
        else -> sessions
    }
    return pool.maxByOrNull { autoActivityMillis(listOf(it)) }
}

/** Projects an unbound session into an Auto-lane [WorkspaceAutoItem] (`sessionItem`). */
fun sessionAutoItem(session: Session, mutes: AgentPreferences = AgentPreferences()): WorkspaceAutoItem.UnboundSession {
    val lane = when {
        session.agentState == AgentState.NeedsYou -> WorkspaceWorkLane.NeedsYou
        session.agentState == AgentState.Working -> WorkspaceWorkLane.Working
        isSessionReviewable(session, mutes) -> WorkspaceWorkLane.Review
        else -> WorkspaceWorkLane.Idle
    }
    return WorkspaceAutoItem.UnboundSession(
        id = "session:${session.machineId}/${session.sessionId}",
        lane = lane,
        title = session.title.ifBlank { session.sessionId },
        activityMillis = autoActivityMillis(listOf(session)),
        session = session,
    )
}

/** Projects a To-do into an Auto-lane [WorkspaceAutoItem] (`todoItem` in `workspace-board-auto.ts`). */
fun todoAutoItem(
    todo: Todo,
    lookup: (SessionKey) -> Session?,
    now: Long = System.currentTimeMillis(),
    pendingCards: Map<SessionKey, List<Interaction>> = emptyMap(),
): WorkspaceAutoItem.LinkedTodo {
    val status = todo.triageStatus(lookup, now, pendingCards)
    val awaitsReview = !todo.isDone && !todo.isCancelled &&
        (todo.deliveredAwaitingReview(lookup, now, pendingCards) || todo.reviewState == "pending_review")
    val acceptedIdle = todo.acceptedAtRest(lookup, now, pendingCards)
    val lane = when {
        status == TriageStatus.NeedsYou ||
            status == TriageStatus.Interrupted ||
            status == TriageStatus.UsageLimit ||
            status == TriageStatus.Failed ||
            (!todo.isDone && !todo.isCancelled && todo.waitsForOwner()) -> WorkspaceWorkLane.NeedsYou
        status == TriageStatus.Working || status == TriageStatus.Waiting -> WorkspaceWorkLane.Working
        status == TriageStatus.Done || todo.isDone || todo.isCancelled -> WorkspaceWorkLane.Idle
        awaitsReview -> WorkspaceWorkLane.Review
        acceptedIdle -> WorkspaceWorkLane.Idle
        status == TriageStatus.Unread -> WorkspaceWorkLane.Review
        else -> WorkspaceWorkLane.Planned
    }
    return WorkspaceAutoItem.LinkedTodo(
        id = "todo:${todo.id}",
        lane = lane,
        title = todo.title,
        activityMillis = parseTime(todo.updatedAt)?.toEpochMilli() ?: 0L,
        todo = todo,
        status = status,
    )
}

/** Sessions no workspace card claims (excluding main assistant conversations, matching `unboundSessions`). */
fun unboundBoardSessions(sessions: List<Session>, cards: List<WorkspaceBoardCard>): List<Session> =
    sessions.filter { session ->
        !session.assistant && cards.none { card ->
            card.machineId == session.machineId &&
                sameWorkspaceDirectory(session.workspaceCwd?.takeIf(String::isNotBlank) ?: session.cwd, card.cwd)
        }
    }

/**
 * Builds the Auto-view lanes (`Needs you`, `Working`, `To review`, `Planned`, `Idle`) after applying
 * the board's search, machine, and archived filters (`WorkspaceBoard.tsx` `auto` memo + `workLanes`).
 */
fun buildWorkspaceAutoLanes(
    board: WorkspaceBoardState,
    index: WorkspaceBoardIndex,
    sessions: List<Session>,
    todos: List<Todo>,
    search: String = "",
    machineId: String = "",
    archived: Boolean = false,
    mutes: AgentPreferences = AgentPreferences(),
    now: Long = System.currentTimeMillis(),
    pendingCards: Map<SessionKey, List<Interaction>> = emptyMap(),
): List<WorkspaceAutoLaneGroup> {
    val query = search.trim().lowercase(Locale.ROOT)
    fun matches(text: String): Boolean = query.isEmpty() || text.lowercase(Locale.ROOT).contains(query)

    val filteredCards = board.columns.flatMap { col ->
        columnBoardCards(board, col.id, search = search, machineId = machineId, archived = archived)
    }
    val items = ArrayList<WorkspaceAutoItem>(filteredCards.size + sessions.size + todos.size)
    for (card in filteredCards) {
        val cardSessions = index.sessionsOf(card)
        items.add(
            WorkspaceAutoItem.BoundWorkspace(
                id = "workspace:${card.id}",
                lane = autoLaneOf(cardSessions, mutes),
                title = card.title,
                activityMillis = autoActivityMillis(cardSessions),
                pinned = card.pinned,
                card = card,
            ),
        )
    }
    if (!archived) {
        val sessionLookupMap = sessions.associateBy { it.key }
        val lookup: (SessionKey) -> Session? = { sessionLookupMap[it] }
        for (session in unboundBoardSessions(sessions, filteredCards)) {
            if (machineId.isNotEmpty() && session.machineId != machineId) continue
            if (!matches("${session.title} ${session.cwd} ${session.machineId}")) continue
            items.add(sessionAutoItem(session, mutes))
        }
        for (todo in todos) {
            if (machineId.isNotEmpty() && todo.agents.none { it.releasedAt.isNullOrEmpty() && it.machineId == machineId }) continue
            if (!matches("${todo.title} ${todo.notes.orEmpty()}")) continue
            items.add(todoAutoItem(todo, lookup, now, pendingCards))
        }
    }

    val comparator = Comparator<WorkspaceAutoItem> { a, b ->
        val actCmp = b.activityMillis.compareTo(a.activityMillis)
        if (actCmp != 0) return@Comparator actCmp
        val pinCmp = if (a.pinned == b.pinned) 0 else if (a.pinned) -1 else 1
        if (pinCmp != 0) return@Comparator pinCmp
        val titleCmp = a.title.compareTo(b.title, ignoreCase = true)
        if (titleCmp != 0) return@Comparator titleCmp
        a.id.compareTo(b.id)
    }

    return WorkspaceWorkLane.entries.map { lane ->
        WorkspaceAutoLaneGroup(
            lane = lane,
            items = items.filter { it.lane == lane }.sortedWith(comparator),
        )
    }
}
