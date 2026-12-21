package persona.core.domain.tasks

import java.time.Instant
import kotlinx.coroutines.delay
import persona.core.contracts.generated.TodoBoardDue
import persona.core.contracts.generated.TodoBoardDueKey
import persona.core.contracts.parseTime

// By due date (#23786, docs/protocol/protocol.md "Due buckets on the to-do board (#19376)"):
// The hub decides which bucket each open to-do is in, their order and their counts in the owner's time zone;
// Android only joins the hub's todo_ids to the rows currently shown on the list and refreshes at next_boundary.

/** One due bucket as the list draws it: its visible items in the hub's order, and the count its header shows. */
data class TodoDueSection<T>(
    val key: TodoBoardDueKey,
    val items: List<T>,
    val count: Int,
)

/** True when [due] carries at least one bucket key this build recognizes. */
fun hasKnownDueBuckets(due: TodoBoardDue?): Boolean =
    due != null && due.groups.any { it.key in TodoBoardDueKey.ALL }

/**
 * Joins the hub's [due] buckets to [shownById] in the hub's exact bucket and row order, with no client-side bucketing,
 * reordering, or merging. Unknown bucket keys, unloaded or filtered ids, ids already drawn, and empty buckets are
 * omitted.
 *
 * When [narrowed] is false (no search or filter narrowing the list), each section displays the hub's authoritative
 * `total_count`; when [narrowed] is true, it displays the count of visible rows in [TodoDueSection.items].
 */
fun <T> consumeBoardDue(
    due: TodoBoardDue,
    shownById: Map<String, T>,
    narrowed: Boolean = false,
): List<TodoDueSection<T>> {
    val drawn = HashSet<String>()
    return due.groups.mapNotNull { group ->
        if (group.key !in TodoBoardDueKey.ALL) return@mapNotNull null
        val items = group.todoIds.mapNotNull { id ->
            val raw = id.raw
            val item = shownById[raw]
            if (item != null && drawn.add(raw)) item else null
        }
        if (items.isEmpty()) return@mapNotNull null
        TodoDueSection(
            key = group.key,
            items = items,
            count = if (narrowed) items.size else group.totalCount,
        )
    }
}

/** How long after the hub's `next_boundary` to re-read, so the hub's clock has passed the boundary too. */
const val DUE_BOUNDARY_GRACE_MS: Long = 1_000L

/** Wait between retries when a boundary has already passed and the hub still returns the same boundary. */
const val DUE_BOUNDARY_RETRY_MS: Long = 60_000L

/** Maximum number of refresh attempts for one unchanged boundary. */
const val DUE_BOUNDARY_MAX_TRIES: Int = 3

/** Maximum single sleep step when waiting for a boundary days away, so the clock is re-checked periodically. */
const val DUE_BOUNDARY_STEP_MS: Long = 6L * 3_600_000L

/** Parses the hub's RFC 3339 `next_boundary` timestamp; returns null when absent or invalid. */
fun parseDueBoundary(boundary: String?): Instant? = parseTime(boundary)

/**
 * Computes how many milliseconds to wait at [now] before checking or refreshing for [boundary]:
 * - Further than [DUE_BOUNDARY_STEP_MS]: wait one step and re-check the clock.
 * - Future within one step: wait until [DUE_BOUNDARY_GRACE_MS] past [boundary].
 * - Already past: wait [DUE_BOUNDARY_GRACE_MS] before the first attempt, then [DUE_BOUNDARY_RETRY_MS] per retry.
 */
fun dueBoundaryDelayMs(boundary: Instant, now: Instant, tried: Int): Long {
    val remainingMs = boundary.toEpochMilli() - now.toEpochMilli()
    return when {
        remainingMs > DUE_BOUNDARY_STEP_MS -> DUE_BOUNDARY_STEP_MS
        remainingMs > 0L -> remainingMs + DUE_BOUNDARY_GRACE_MS
        tried == 0 -> DUE_BOUNDARY_GRACE_MS
        else -> DUE_BOUNDARY_RETRY_MS
    }
}

/**
 * Waits until just after [boundary] (`board.due.next_boundary`) and invokes [onRefresh].
 * If [boundary] is already in the past or the refresh leaves it unchanged, retries up to [DUE_BOUNDARY_MAX_TRIES]
 * times at [DUE_BOUNDARY_RETRY_MS] intervals and then stops.
 */
suspend fun runDueBoundaryRefresh(
    boundary: String?,
    nowProvider: () -> Instant = { Instant.now() },
    delayFn: suspend (Long) -> Unit = { delay(it) },
    onRefresh: suspend () -> Unit,
) {
    val target = parseDueBoundary(boundary) ?: return
    var tried = 0
    while (tried < DUE_BOUNDARY_MAX_TRIES) {
        val waitMs = dueBoundaryDelayMs(target, nowProvider(), tried)
        delayFn(waitMs)
        if (nowProvider().isBefore(target)) continue
        onRefresh()
        tried += 1
    }
}
