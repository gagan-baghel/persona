package persona.core.domain.tasks

import persona.core.contracts.AgentState
import persona.core.contracts.Interaction
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.Todo
import persona.core.contracts.parseTime
import kotlin.math.max

/**
 * Node state vocabulary aligned 1-to-1 with Web `request-graph.ts` (`NodeState`):
 * - [Queued]: waits for unmet prerequisites (`waitsFor`) and no agent has started yet
 * - [Ready]: nothing it waits for is pending and nobody took it yet
 * - [Working]: an agent on it works or waits in background
 * - [NeedsYou]: waits on the owner (decision, asking agent, supervisor needs_user, interrupted)
 * - [Review]: reports done / delivered and awaits acceptance
 * - [Stopped]: agents ended their turn at rest
 * - [Done]: closed as completed (or accepted at rest)
 * - [Cancelled]: closed by cancellation
 * - [Failed]: agent failed to start (`start_error`)
 */
enum class GraphNodeState {
    Queued,
    Ready,
    Working,
    NeedsYou,
    Review,
    Stopped,
    Done,
    Cancelled,
    Failed,
}

/** One blocker a piece waits on, with its title when known (empty when deleted; never a raw to-do ID). */
data class GraphWait(
    val key: String,
    val title: String,
)

/** One piece node in a request dependency DAG (`web/src/lib/request-graph.ts` `GraphNode`). */
data class RequestGraphNode(
    val key: String,
    val todoId: String,
    val title: String,
    val todo: Todo,
    val layer: Int,
    val row: Int,
    val after: List<String>,
    val waitsFor: List<GraphWait>,
    val state: GraphNodeState,
    val detail: String,
    val activeAgentCount: Int,
)

/** One directed dependency connector (`root` -> layer-1 piece, or prerequisite -> dependent). */
data class RequestGraphEdge(
    val from: String,
    val to: String,
    /** True when entering a piece whose state is [GraphNodeState.Queued]. */
    val dashed: Boolean,
)

/** Complete laid-out dependency DAG for a request containing a focused to-do. */
data class TodoRequestGraphModel(
    val rootKey: String,
    val rootTodo: Todo?,
    val rootTitle: String,
    val rootQuote: String,
    val rootDone: Boolean,
    val rootCancelled: Boolean,
    val rootCancelReason: String,
    val nodes: List<RequestGraphNode>,
    val edges: List<RequestGraphEdge>,
    val layers: Int,
    val rows: Int,
    val doneCount: Int,
    val totalCount: Int,
)

/** Closed by the hub as done (not a failed start); a piece waiting for it may proceed (`request-graph.ts` `isDoneTodo`). */
fun isGraphDoneTodo(todo: Todo): Boolean = todo.isDone && todo.startError.isNullOrEmpty()

private val QUOTE_LINE = Regex(
    "^\\s*(?:(?:用户|用戶)?的?原[话話文]|(?:ユーザーの|ご本人の)?(?:原文|言葉)|(?:the\\s+)?(?:owner'?s?|user'?s?|your|original|own)\\s+words)\\s*(?:[（(][^）)]*[）)])?\\s*[:：]\\s*(.*)$", // i18n-ignore: matches server-formatted owner quote lines
    RegexOption.IGNORE_CASE,
)
private val OUTER_QUOTES = Regex("^\\s*[「“\"『‘'](.*)[」”\"』’']\\s*$", RegexOption.DOT_MATCHES_ALL) // i18n-ignore: strips outer quote marks from owner quote lines

/** Extracts the owner's quoted words from a request to-do's notes, matching Web `notesWords`. */
fun extractRequestQuote(notes: String?): String {
    if (notes.isNullOrBlank()) return ""
    val lines = notes.split(Regex("\\r?\\n"))
    for (i in lines.indices) {
        val m = QUOTE_LINE.matchEntire(lines[i]) ?: continue
        val rest = m.groupValues[1].trim()
        val text = rest.ifEmpty { lines.drop(i + 1).firstOrNull { it.isNotBlank() }?.trim().orEmpty() }
        if (text.isEmpty()) return ""
        return (OUTER_QUOTES.matchEntire(text)?.groupValues?.get(1) ?: text).trim()
    }
    return ""
}

private fun sameNormalizedWords(a: String, b: String): Boolean =
    a.trim().replace(Regex("\\s+"), " ") == b.trim().replace(Regex("\\s+"), " ")

/**
 * Builds the dependency topology DAG (`part_of` parent/children and `after` / `prerequisite_blockers`) for [todoId].
 *
 * Returns null when [todoId] is not in [todos], or when it is a standalone to-do with no parent, no child pieces,
 * no `after` prerequisites/dependents, and no unmet `prerequisite_blockers` (and optionally no multi-task plan peers
 * unless [includePlanPeers] is true).
 */
fun buildTodoRequestGraphFor(
    todoId: String,
    todos: List<Todo>,
    sessionLookup: (SessionKey) -> Session?,
    pendingCards: Map<SessionKey, List<Interaction>> = emptyMap(),
    nowMs: Long = System.currentTimeMillis(),
    includePlanPeers: Boolean = false,
): TodoRequestGraphModel? {
    val byId = todos.associateBy { it.id }
    val target = byId[todoId] ?: return null

    // Valid one-level parent lookup (mirrors Web `placement.pieceOf`).
    fun parentOf(t: Todo): String? {
        val p = t.partOf?.trim()?.takeIf(String::isNotEmpty) ?: return null
        val parent = byId[p] ?: return null
        return if (p != t.id && parent.partOf.isNullOrBlank()) p else null
    }

    val targetParentId = parentOf(target)
    val childrenByParent = HashMap<String, MutableList<Todo>>()
    for (t in todos) {
        val p = parentOf(t) ?: continue
        childrenByParent.getOrPut(p) { mutableListOf() }.add(t)
    }

    val rootTodo: Todo?
    val members: List<Todo>

    when {
        targetParentId != null -> {
            rootTodo = byId[targetParentId]
            members = childrenByParent[targetParentId].orEmpty()
        }
        !childrenByParent[target.id].isNullOrEmpty() -> {
            rootTodo = target
            members = childrenByParent[target.id].orEmpty()
        }
        else -> {
            // Collect connected component along `after` edges (excluding pieces that belong to another parent).
            val related = collectAfterComponent(target, todos, byId, ::parentOf)
            val hasExternalBlockers = !target.prerequisiteBlockers.isNullOrEmpty()
            val hasExplicitAfter = target.after.isNotEmpty()
            if (related.size > 1 || hasExternalBlockers || hasExplicitAfter) {
                rootTodo = null
                members = related
            } else if (includePlanPeers && !target.planId.isNullOrBlank()) {
                val peers = todos.filter { it.planId == target.planId && parentOf(it) == null }
                if (peers.size <= 1) return null
                rootTodo = null
                members = peers
            } else {
                return null
            }
        }
    }

    if (members.isEmpty()) return null

    val sortedMembers = members.sortedWith(
        compareBy<Todo>({ parseTime(it.createdAt)?.toEpochMilli() ?: Long.MAX_VALUE }, { it.id }),
    )

    val rawNodes = sortedMembers.map { todo ->
        createInitialNode(todo, sessionLookup, pendingCards, nowMs)
    }
    val wants = sortedMembers.associate { t ->
        nodeKey(t.id) to t.after.map(::nodeKey)
    }

    val layout = layoutRequestNodes(rawNodes, wants)
    val nodeByKey = layout.nodes.associateBy { it.key }

    // Fill waitsFor and promote ready -> queued when unmet blockers remain (mirrors Web `finish`).
    // Never fall back to raw to-do IDs when a referenced prerequisite was deleted or omitted.
    val finalNodes = layout.nodes.map { node ->
        val blockers = node.todo.prerequisiteBlockers
        val serverPrereqs = node.todo.prerequisites.orEmpty().associateBy { it.todoId.raw.trim() }
        val waitsFor = if (blockers != null) {
            blockers.distinct().map { id ->
                val key = nodeKey(id)
                val title = nodeByKey[key]?.title?.takeIf(String::isNotBlank)
                    ?: byId[id]?.title?.trim()?.takeIf(String::isNotEmpty)
                    ?: serverPrereqs[id]?.title?.trim()?.takeIf(String::isNotEmpty)
                    ?: ""
                GraphWait(key = key, title = title)
            }
        } else {
            val keptKeys = node.after.toSet()
            node.todo.after.distinct().mapNotNull { priorId ->
                val priorKey = nodeKey(priorId)
                val priorNode = nodeByKey[priorKey]
                if (priorNode != null && priorKey !in keptKeys) return@mapNotNull null
                val priorTodo = priorNode?.todo ?: byId[priorId]
                val serverPrereq = serverPrereqs[priorId]
                val done = (priorTodo != null && isGraphDoneTodo(priorTodo)) || serverPrereq?.done == true
                if (done) {
                    null
                } else {
                    val title = priorNode?.title?.takeIf(String::isNotBlank)
                        ?: priorTodo?.title?.trim()?.takeIf(String::isNotEmpty)
                        ?: serverPrereq?.title?.trim()?.takeIf(String::isNotEmpty)
                        ?: ""
                    GraphWait(key = priorKey, title = title)
                }
            }
        }
        val state = if (waitsFor.isNotEmpty() && node.state == GraphNodeState.Ready) {
            GraphNodeState.Queued
        } else {
            node.state
        }
        node.copy(waitsFor = waitsFor, state = state)
    }
    val finalByKey = finalNodes.associateBy { it.key }

    val edges = mutableListOf<RequestGraphEdge>()
    for (node in finalNodes) {
        val dashed = node.state == GraphNodeState.Queued
        if (rootTodo != null && node.layer == 1) {
            edges += RequestGraphEdge(from = ROOT_NODE_KEY, to = node.key, dashed = dashed)
        }
        for (prereq in node.after) {
            if (prereq in finalByKey) {
                edges += RequestGraphEdge(from = prereq, to = node.key, dashed = dashed)
            }
        }
    }

    val rootTitle = rootTodo?.title?.trim()?.ifEmpty { target.title } ?: target.title
    val rawQuote = rootTodo?.let { extractRequestQuote(it.notes) }.orEmpty()
    val rootQuote = if (rawQuote.isNotEmpty() && !sameNormalizedWords(rawQuote, rootTitle)) rawQuote else ""
    val doneCount = finalNodes.count { it.state == GraphNodeState.Done }
    val rootCancelled = rootTodo?.isCancelled == true
    val rootCancelReason = if (rootCancelled) rootTodo?.cancellationReason.orEmpty() else ""
    val rootDone = finalNodes.isNotEmpty() &&
        finalNodes.all { it.state == GraphNodeState.Done } &&
        (rootTodo == null || (isGraphDoneTodo(rootTodo) && !rootCancelled))

    return TodoRequestGraphModel(
        rootKey = rootTodo?.let { nodeKey(it.id) } ?: ROOT_NODE_KEY,
        rootTodo = rootTodo,
        rootTitle = rootTitle,
        rootQuote = rootQuote,
        rootDone = rootDone,
        rootCancelled = rootCancelled,
        rootCancelReason = rootCancelReason,
        nodes = finalNodes,
        edges = edges,
        layers = layout.layers,
        rows = layout.rows,
        doneCount = doneCount,
        totalCount = finalNodes.size,
    )
}

/** Stable graph node key for a to-do id (`todo:<id>`). */
fun nodeKey(todoId: String): String = "todo:$todoId"

/** Sentinel source key for edges leaving the root request card. */
const val ROOT_NODE_KEY: String = "root"

/**
 * Returns the focused node key plus all its ancestors, all its descendants, and [ROOT_NODE_KEY],
 * matching Web `request-graph.ts` `lineage`.
 */
fun requestGraphLineage(model: TodoRequestGraphModel, focusKey: String): Set<String> {
    val byKey = model.nodes.associateBy { it.key }
    if (focusKey == ROOT_NODE_KEY || focusKey == model.rootKey) {
        return buildSet {
            add(ROOT_NODE_KEY)
            add(model.rootKey)
            model.nodes.forEach { add(it.key) }
        }
    }
    if (focusKey !in byKey) return emptySet()
    val out = LinkedHashSet<String>()
    out += ROOT_NODE_KEY
    out += model.rootKey
    out += focusKey

    fun walkUp(key: String) {
        for (prereq in byKey[key]?.after.orEmpty()) {
            if (out.add(prereq)) walkUp(prereq)
        }
    }

    fun walkDown(key: String) {
        for (candidate in model.nodes) {
            if (key in candidate.after && out.add(candidate.key)) {
                walkDown(candidate.key)
            }
        }
    }

    walkUp(focusKey)
    walkDown(focusKey)
    return out
}

private fun collectAfterComponent(
    start: Todo,
    todos: List<Todo>,
    byId: Map<String, Todo>,
    parentOf: (Todo) -> String?,
): List<Todo> {
    val dependents = HashMap<String, MutableList<String>>()
    for (t in todos) {
        if (parentOf(t) != null) continue
        for (prereq in t.after) {
            dependents.getOrPut(prereq) { mutableListOf() }.add(t.id)
        }
    }
    val visited = LinkedHashSet<String>()
    val queue = ArrayDeque<String>()
    visited += start.id
    queue += start.id
    while (queue.isNotEmpty()) {
        val currentId = queue.removeFirst()
        val current = byId[currentId] ?: continue
        for (prereq in current.after) {
            val prereqTodo = byId[prereq] ?: continue
            if (parentOf(prereqTodo) == null && visited.add(prereq)) {
                queue += prereq
            }
        }
        for (dep in dependents[currentId].orEmpty()) {
            val depTodo = byId[dep] ?: continue
            if (parentOf(depTodo) == null && visited.add(dep)) {
                queue += dep
            }
        }
    }
    return visited.mapNotNull { byId[it] }
}

private fun createInitialNode(
    todo: Todo,
    sessionLookup: (SessionKey) -> Session?,
    pendingCards: Map<SessionKey, List<Interaction>>,
    nowMs: Long,
): RequestGraphNode {
    val status = todo.triageStatus(sessionLookup, nowMs, pendingCards)
    val active = todo.currentAgents
    val sessions = active.mapNotNull { sessionLookup(it.key) }
    val autoDoneUnseen = todo.isDone && todo.doneBy == "auto" && todo.seenAt == null
    val reportedDone = todo.supervision?.progress?.kind == "done" && run {
        val lastReviewAt = todo.supervision?.reviews?.lastOrNull()?.at?.let(::parseTime)
        val progressAt = todo.supervision?.progress?.at?.let(::parseTime)
        lastReviewAt == null || progressAt == null || lastReviewAt.isBefore(progressAt)
    }

    val state = when {
        todo.isCancelled -> GraphNodeState.Cancelled
        !todo.startError.isNullOrBlank() || status == TriageStatus.Failed -> GraphNodeState.Failed
        autoDoneUnseen -> GraphNodeState.Review
        todo.isDone -> GraphNodeState.Done
        todo.waitsForOwner() || status == TriageStatus.NeedsYou || status == TriageStatus.Interrupted ||
            status == TriageStatus.UsageLimit -> GraphNodeState.NeedsYou
        status == TriageStatus.Working || status == TriageStatus.Waiting -> GraphNodeState.Working
        todo.acceptedAtRest(sessionLookup, nowMs, pendingCards) -> GraphNodeState.Done
        todo.deliveredAwaitingReview(sessionLookup, nowMs, pendingCards) ||
            status == TriageStatus.Unread || reportedDone -> GraphNodeState.Review
        active.isEmpty() -> GraphNodeState.Ready
        else -> GraphNodeState.Stopped
    }

    val askingSession = sessions.firstOrNull { it.agentState == AgentState.NeedsYou }
    val detail = when (state) {
        GraphNodeState.Failed -> todo.startError.orEmpty().trim()
        GraphNodeState.Cancelled -> todo.cancellationReason.orEmpty().trim()
        GraphNodeState.NeedsYou -> todo.ask?.asked?.trim()?.takeIf(String::isNotEmpty)
            ?: askingSession?.asks?.trim()?.takeIf(String::isNotEmpty)
            ?: sessions.firstNotNullOfOrNull { it.turnError?.trim()?.takeIf(String::isNotEmpty) }
            ?: ""
        GraphNodeState.Review -> todo.ask?.verdict?.trim()?.takeIf(String::isNotEmpty)
            ?: todo.supervision?.progress?.line?.trim().orEmpty()
        else -> ""
    }

    return RequestGraphNode(
        key = nodeKey(todo.id),
        todoId = todo.id,
        title = todo.title,
        todo = todo,
        layer = 1,
        row = 0,
        after = emptyList(),
        waitsFor = emptyList(),
        state = state,
        detail = detail,
        activeAgentCount = active.size,
    )
}

private data class LaidOutNodes(
    val nodes: List<RequestGraphNode>,
    val layers: Int,
    val rows: Int,
)

/**
 * Exact cycle-breaking DFS + layer assignment + barycenter row ordering ported from Web `request-graph.ts` `layOut`.
 */
private fun layoutRequestNodes(
    nodes: List<RequestGraphNode>,
    wants: Map<String, List<String>>,
): LaidOutNodes {
    val byKey = nodes.associateBy { it.key }
    val kept = HashMap<String, List<String>>(nodes.size)
    val mark = HashMap<String, Int>(nodes.size) // 1 = visiting, 2 = visited

    fun walk(key: String) {
        mark[key] = 1
        val keep = mutableListOf<String>()
        for (w in wants[key].orEmpty()) {
            if (w == key || w !in byKey || w in keep) continue
            if (mark[w] == 1) continue // cycle-closing edge dropped
            if (w !in mark) walk(w)
            keep += w
        }
        kept[key] = keep
        mark[key] = 2
    }

    for (n in nodes) {
        if (n.key !in mark) walk(n.key)
    }

    val layerOf = HashMap<String, Int>(nodes.size)
    fun layer(key: String): Int {
        layerOf[key]?.let { return it }
        val maxPrereq = kept[key].orEmpty().maxOfOrNull(::layer) ?: 0
        val value = 1 + maxPrereq
        layerOf[key] = value
        return value
    }

    val layered = nodes.map { n ->
        n.copy(after = kept[n.key].orEmpty(), layer = layer(n.key))
    }
    val maxLayer = layered.maxOfOrNull { it.layer } ?: 0

    val rowOf = HashMap<String, Int>(layered.size)
    var maxRows = 0
    for (l in 1..maxLayer) {
        val indexed = layered.mapIndexedNotNull { idx, node ->
            if (node.layer == l) idx to node else null
        }
        val ordered = if (l > 1) {
            indexed.sortedWith(
                compareBy<Pair<Int, RequestGraphNode>>(
                    { (_, node) ->
                        if (node.after.isEmpty()) Double.POSITIVE_INFINITY
                        else node.after.mapNotNull { rowOf[it] }.average().takeIf { !it.isNaN() } ?: Double.POSITIVE_INFINITY
                    },
                    { (idx, _) -> idx },
                ),
            )
        } else {
            indexed
        }
        ordered.forEachIndexed { r, (_, node) -> rowOf[node.key] = r }
        maxRows = max(maxRows, ordered.size)
    }

    val positioned = layered.map { n -> n.copy(row = rowOf[n.key] ?: 0) }
    return LaidOutNodes(nodes = positioned, layers = maxLayer, rows = maxRows)
}
