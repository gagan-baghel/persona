package persona.core.domain.tasks

import java.util.Locale
import persona.core.contracts.Todo
import persona.core.contracts.generated.TodoWait
import persona.core.contracts.parseTime

/** Completion state of a prerequisite to-do shown under "Blocked by". */
enum class TodoPrerequisiteState {
    Open,
    Done,
    Cancelled,
}

/** One prerequisite to-do resolved by title (never exposing raw to-do IDs when deleted or absent). */
data class TodoPrerequisiteItem(
    val id: String,
    val title: String?,
    val state: TodoPrerequisiteState,
    val openable: Boolean,
    val removable: Boolean,
)

/** One open to-do waiting on the current to-do, shown under "Blocks". */
data class TodoDependentItem(
    val id: String,
    val title: String,
)

/**
 * Resolves all prerequisites of [todo] (`after`, `prerequisites`, and `prerequisiteBlockers`) by title.
 *
 * Title resolution order:
 * 1. Server-supplied `todo.prerequisites` title
 * 2. Matching row in [todosById]
 * 3. `null` (callers render a localized "Deleted task" fallback and never the raw to-do ID)
 */
fun resolveTodoPrerequisites(
    todo: Todo,
    todosById: Map<String, Todo>,
): List<TodoPrerequisiteItem> {
    val afterIds = todo.after.map(String::trim).filter(String::isNotEmpty)
    val afterSet = afterIds.toSet()
    val serverPrereqsById = todo.prerequisites.orEmpty().associateBy { it.todoId.raw.trim() }
    val orderedIds = LinkedHashSet<String>()
    orderedIds.addAll(afterIds)
    todo.prerequisites.orEmpty().forEach { prereq ->
        prereq.todoId.raw.trim().takeIf(String::isNotEmpty)?.let(orderedIds::add)
    }
    todo.prerequisiteBlockers.orEmpty().forEach { blocker ->
        blocker.trim().takeIf(String::isNotEmpty)?.let(orderedIds::add)
    }
    return orderedIds.map { id ->
        val serverPrereq = serverPrereqsById[id]
        val known = todosById[id]
        val title = serverPrereq?.title?.trim()?.takeIf(String::isNotEmpty)
            ?: known?.title?.trim()?.takeIf(String::isNotEmpty)
        val state = when {
            known?.isCancelled == true -> TodoPrerequisiteState.Cancelled
            (known != null && isGraphDoneTodo(known)) || serverPrereq?.done == true -> TodoPrerequisiteState.Done
            else -> TodoPrerequisiteState.Open
        }
        TodoPrerequisiteItem(
            id = id,
            title = title,
            state = state,
            openable = title != null || known != null,
            removable = id in afterSet,
        )
    }
}

/**
 * Resolves only the unmet (still-open) prerequisites of [todo], used for list-row "Blocked by <title>" cues.
 * Never exposes raw to-do IDs (`title` is null when the target was deleted and no title is available).
 */
fun resolveUnmetTodoPrerequisites(
    todo: Todo,
    todosById: Map<String, Todo>,
): List<TodoPrerequisiteItem> {
    if (todo.isDone || todo.isCancelled) return emptyList()
    val afterSet = todo.after.map(String::trim).filter(String::isNotEmpty).toSet()
    val serverPrereqs = todo.prerequisites
    if (serverPrereqs != null) {
        return serverPrereqs.mapNotNull { prereq ->
            val id = prereq.todoId.raw.trim()
            if (id.isEmpty() || prereq.done) return@mapNotNull null
            val known = todosById[id]
            if (known != null && isGraphDoneTodo(known)) return@mapNotNull null
            val title = prereq.title.trim().takeIf(String::isNotEmpty)
                ?: known?.title?.trim()?.takeIf(String::isNotEmpty)
            TodoPrerequisiteItem(
                id = id,
                title = title,
                state = if (known?.isCancelled == true) TodoPrerequisiteState.Cancelled else TodoPrerequisiteState.Open,
                openable = title != null || known != null,
                removable = id in afterSet,
            )
        }
    }
    val blockers = todo.prerequisiteBlockers
    val sourceIds = if (blockers != null) {
        blockers.map(String::trim).filter(String::isNotEmpty).distinct()
    } else {
        todo.after.map(String::trim).filter(String::isNotEmpty).distinct()
    }
    return sourceIds.mapNotNull { id ->
        val known = todosById[id]
        if (known != null && isGraphDoneTodo(known)) return@mapNotNull null
        val title = known?.title?.trim()?.takeIf(String::isNotEmpty)
        TodoPrerequisiteItem(
            id = id,
            title = title,
            state = if (known?.isCancelled == true) TodoPrerequisiteState.Cancelled else TodoPrerequisiteState.Open,
            openable = title != null || known != null,
            removable = id in afterSet,
        )
    }
}

/** Resolves open to-dos in [todos] that currently wait on [todo] (the "Blocks" section). */
fun resolveTodoDependents(
    todo: Todo,
    todos: List<Todo>,
): List<TodoDependentItem> {
    val targetId = todo.id.trim()
    if (targetId.isEmpty()) return emptyList()
    return todos
        .asSequence()
        .filter { other ->
            other.id != targetId &&
                !other.isDone &&
                !other.isCancelled &&
                other.title.isNotBlank() &&
                (
                    other.after.any { it.trim() == targetId } ||
                        other.prerequisiteBlockers.orEmpty().any { it.trim() == targetId } ||
                        other.prerequisites.orEmpty().any { it.todoId.raw.trim() == targetId && !it.done }
                    )
        }
        .sortedWith(compareBy<Todo>({ parseTime(it.createdAt)?.toEpochMilli() ?: Long.MAX_VALUE }, { it.id }))
        .map { TodoDependentItem(id = it.id, title = it.title.trim()) }
        .toList()
}

/**
 * Returns open to-dos eligible to be added to [target]'s `after` list via title search.
 * Excludes [target] itself, existing `after` prerequisites, closed/cancelled items, [target]'s `part_of` parent
 * request, items from another manager, and any transitive dependent that already waits on [target] (cycle prevention).
 */
fun eligibleAfterCandidates(
    target: Todo,
    todos: List<Todo>,
    query: String = "",
    limit: Int = 50,
): List<Todo> {
    val dependentsByPrereq = HashMap<String, MutableList<String>>()
    for (item in todos) {
        for (raw in item.after) {
            val prereq = raw.trim()
            if (prereq.isNotEmpty()) {
                dependentsByPrereq.getOrPut(prereq) { mutableListOf() }.add(item.id)
            }
        }
    }
    val excluded = HashSet<String>()
    excluded.add(target.id)
    target.after.map(String::trim).filter(String::isNotEmpty).forEach(excluded::add)
    target.partOf?.trim()?.takeIf(String::isNotEmpty)?.let(excluded::add)

    val queue = ArrayDeque<String>()
    queue.add(target.id)
    while (queue.isNotEmpty()) {
        val current = queue.removeFirst()
        for (dependent in dependentsByPrereq[current].orEmpty()) {
            if (excluded.add(dependent)) {
                queue.add(dependent)
            }
        }
    }

    val needle = query.trim().lowercase(Locale.ROOT)
    val targetManager = target.manager?.trim()?.takeIf(String::isNotEmpty)
    return todos
        .asSequence()
        .filter { candidate ->
            !candidate.isDone &&
                !candidate.isCancelled &&
                candidate.id !in excluded &&
                candidate.title.isNotBlank() &&
                (targetManager == null || candidate.manager.isNullOrBlank() || candidate.manager?.trim() == targetManager) &&
                (needle.isEmpty() || candidate.title.lowercase(Locale.ROOT).contains(needle))
        }
        .take(limit)
        .toList()
}

/**
 * Resolves a human-readable title for a `todo_handoff` [wait], preferring `wait.waitingOn` (when it is not the raw
 * handoff ID) and then [todosById]; returns `null` when unavailable so callers never show a raw to-do ID.
 */
fun resolveWaitHandoffTitle(
    wait: TodoWait,
    todosById: Map<String, Todo>,
): String? {
    val handoffId = wait.handoffTodoId?.raw?.trim()?.takeIf(String::isNotEmpty)
    val explicit = wait.waitingOn?.trim()?.takeIf { it.isNotEmpty() && it != handoffId }
    if (explicit != null) return explicit
    return handoffId?.let { id -> todosById[id]?.title?.trim()?.takeIf(String::isNotEmpty) }
}
