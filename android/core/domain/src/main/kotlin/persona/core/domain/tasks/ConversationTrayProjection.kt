package persona.core.domain.tasks

import persona.core.contracts.GroupKeys
import persona.core.contracts.Todo
import persona.core.contracts.generated.ConversationTray
import persona.core.contracts.generated.ConversationTrayRow

/**
 * Result of applying a hub-sorted [ConversationTray] onto locally projected [AssistantEntries]
 * (aligned with Web `lib/conversation-tray.ts`, #25810, #26144).
 *
 * When the connected hub does not publish a conversation tray (or its `entries.running` is absent),
 * [runningCount] is `null` and [entries] is returned unchanged so callers gracefully fall back to
 * local calculation without losing functionality.
 */
data class ConversationTrayRunning(
    val entries: AssistantEntries,
    /** The hub-computed In progress count (`tray.entries.running.n`), or null when unavailable. */
    val runningCount: Int? = null,
    /** Row keys explicitly marked `uncounted: true` by the hub's running entry. */
    val uncountedKeys: Set<String> = emptySet(),
)

/**
 * Whether [next] replaces the [kept] tray: a new epoch (the manager restarted), or a `rev`
 * at least as high within the same epoch.
 */
fun newerTray(kept: ConversationTray?, next: ConversationTray): Boolean =
    kept == null || kept.epoch != next.epoch || next.rev >= kept.rev

/**
 * Assigns each task in [items] to its highest visible ancestor in [items] through `partOf`
 * (crossing off-tray intermediates, cycle-safe), matching Web `trayTaskRoots`.
 */
fun trayTaskRoots(
    items: List<RunningEntry>,
    todos: List<Todo> = emptyList(),
): Map<String, String> {
    val roots = LinkedHashMap<String, String>()
    for (item in items) {
        if (item is RunningEntry.Task) roots[item.todo.id] = item.todo.id
    }
    if (roots.size < 2) return roots
    val parents = HashMap<String, String?>()
    for (item in items) {
        if (item is RunningEntry.Task) {
            parents[item.todo.id] = item.todo.partOf?.trim()?.takeIf(String::isNotEmpty)
        }
    }
    for (todo in todos) {
        parents[todo.id] = todo.partOf?.trim()?.takeIf(String::isNotEmpty)
    }
    for (id in roots.keys.toList()) {
        val path = mutableListOf(id)
        var root = id
        var parent = parents[id]
        while (parent != null) {
            val cycle = path.indexOf(parent)
            if (cycle >= 0) {
                // Cycle members stay individually visible; a tail attaches to the first visible cycle member.
                root = if (cycle == 0) id else path.subList(cycle, path.size).firstOrNull { it in roots } ?: root
                break
            }
            path += parent
            if (parent in roots) root = parent
            parent = parents[parent]
        }
        roots[id] = root
    }
    return roots
}

private fun RunningEntry.rawTrayKey(): String = when (this) {
    is RunningEntry.Agent -> "agent:${GroupKeys.raw(session.machineId)}/${session.sessionId}"
    is RunningEntry.Task -> key
}

private fun NeedsYouEntry.rawTrayKey(): String = when (this) {
    is NeedsYouEntry.Agent -> "agent:${GroupKeys.raw(session.machineId)}/${session.sessionId}"
    else -> key
}

/**
 * Applies the hub's `tray.entries.running` ordering, root grouping, shelved list, and count onto
 * locally projected [entries] (matching Web `withTrayRunning` in `web/src/lib/conversation-tray.ts`):
 *
 * - Each server row is resolved against the local item with the same raw tray key across `running`, `shelved`,
 *   and `parked` (stripping any multi-hub `GroupKeys` machine namespace on standalone Agent rows so linked-group
 *   agents match hub `agent:<raw-machine>/<session>` keys; unknown keys are omitted until the local store receives them).
 * - Freshness rule 1: any row locally filed under `Needs you` (which includes `To verify` / `user_check`
 *   on Android) stays in `needsYou`, because a newly received card is fresher than an older tray snapshot.
 * - Freshness rule 2: any row locally in `entries.running` that the hub tray does not list stays
 *   appended at the foot (e.g., an answered card just moved to In progress before the next `assistant_tray`
 *   event arrives, or a supervisor-review row kept in Android's In progress tray).
 * - Without a tray or without `tray.entries.running`, [entries] is returned untouched with `runningCount = null`.
 */
fun withTrayRunning(
    entries: AssistantEntries,
    tray: ConversationTray?,
    todos: List<Todo> = emptyList(),
): ConversationTrayRunning {
    val hub = tray?.entries?.running ?: return ConversationTrayRunning(entries = entries, runningCount = null)
    val items = LinkedHashMap<String, RunningEntry>()
    for (item in entries.running) items[item.rawTrayKey()] = item
    for (item in entries.shelved) items.putIfAbsent(item.rawTrayKey(), item)
    for (item in entries.parked) items.putIfAbsent(item.rawTrayKey(), item)

    val owners = entries.needsYou.mapTo(HashSet()) { it.rawTrayKey() }
    val listed = HashSet<String>()
    for (row in hub.rows.orEmpty()) listed += row.key.raw
    for (row in hub.shelved.orEmpty()) listed += row.key.raw

    val roots = LinkedHashMap<String, String>()
    val uncounted = LinkedHashSet<String>()

    fun pick(rows: List<ConversationTrayRow>?): MutableList<RunningEntry> {
        val out = mutableListOf<RunningEntry>()
        for (row in rows.orEmpty()) {
            val key = row.key.raw
            if (key in owners) continue
            val item = items[key] ?: continue
            if (item is RunningEntry.Task) {
                val rootRaw = row.root?.raw
                val rootId = if (rootRaw != null && rootRaw.startsWith("task:") && rootRaw.length > "task:".length) {
                    rootRaw.substring("task:".length)
                } else {
                    item.todo.id
                }
                roots[item.todo.id] = rootId
            }
            if (row.uncounted == true) uncounted += item.key
            out += item
        }
        return out
    }

    val running = pick(hub.rows)
    val shelved = pick(hub.shelved)

    for (item in entries.running) {
        if (item.rawTrayKey() in listed) continue
        running += item
        if (item is RunningEntry.Task) {
            roots[item.todo.id] = entries.runningRoots[item.todo.id] ?: item.todo.id
        }
    }

    val taken = HashSet<String>(running.size + shelved.size)
    for (item in running) taken += item.key
    for (item in shelved) taken += item.key

    val remainingParked = entries.parked.filterNot { it.key in taken }
    val updatedParkedCount = if (remainingParked.size == entries.parked.size) {
        entries.parkedCount
    } else {
        trayTaskRoots(remainingParked, todos).values.toSet().size
    }

    return ConversationTrayRunning(
        entries = entries.copy(
            running = running,
            shelved = shelved,
            parked = remainingParked,
            runningCount = hub.n,
            parkedCount = updatedParkedCount,
            runningRoots = roots,
        ),
        runningCount = hub.n,
        uncountedKeys = uncounted,
    )
}
