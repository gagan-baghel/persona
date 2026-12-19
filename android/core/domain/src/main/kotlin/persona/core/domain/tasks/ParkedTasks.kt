package persona.core.domain.tasks

import java.time.Instant
import java.time.LocalDate
import java.time.LocalDateTime
import java.time.LocalTime
import java.time.OffsetDateTime
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.util.Locale
import persona.core.contracts.Todo
import persona.core.contracts.generated.TodoWait
import persona.core.contracts.generated.TodoWaitKind
import persona.core.contracts.parseTime

/** A top-level parked task card together with any folded parked `part_of` descendants. */
data class ParkedTaskGroup(
    val item: RunningEntry.Task,
    val subtasks: List<RunningEntry.Task> = emptyList(),
)

/**
 * Earliest known start epoch ms of this uninterrupted parked wait, matching Web `waitStart`.
 * Returns null when no wait start timestamp is recorded.
 */
fun parkedWaitStartMs(todo: Todo, now: Long): Long? {
    val wait = todo.wait
    if (wait != null) {
        return parseTime(wait.since)?.toEpochMilli()?.takeIf { it > 0L }
    }
    if (todo.isDone || todo.supervision?.state != "parked") return null
    val reviews = todo.supervision?.reviews.orEmpty()
    var earliest: Long? = null
    for (i in reviews.lastIndex downTo 0) {
        val review = reviews[i]
        if (review.verdict != "parked") break
        val at = parseTime(review.at)?.toEpochMilli() ?: continue
        if (at in 1L..now && (earliest == null || at < earliest)) {
            earliest = at
        }
    }
    return earliest
}

/**
 * Orders parked tasks by wait age (oldest known wait start first, unknown wait starts last,
 * tie-broken deterministically by task id), matching Web `compareWaitAge`.
 */
fun compareParkedWaitAge(a: Todo, b: Todo, now: Long): Int {
    val aStart = parkedWaitStartMs(a, now) ?: Long.MAX_VALUE
    val bStart = parkedWaitStartMs(b, now) ?: Long.MAX_VALUE
    val cmp = aStart.compareTo(bStart)
    return if (cmp != 0) cmp else a.id.compareTo(b.id)
}

/**
 * Deduplicates parked `part_of` descendants under their highest visible parked ancestor (including chains
 * crossing non-parked intermediates) while keeping orphan parked subtasks top-level.
 *
 * Defends against self-references, 2-node cycles, and tails entering a cycle so no parked task is ever
 * dropped or loops infinitely. Does not alter `entries.parked` membership or counts.
 */
fun groupParkedTasks(
    items: List<RunningEntry>,
    allTodos: List<Todo> = emptyList(),
    now: Long = System.currentTimeMillis(),
): List<ParkedTaskGroup> {
    val sorted = items
        .filterIsInstance<RunningEntry.Task>()
        .sortedWith { a, b -> compareParkedWaitAge(a.todo, b.todo, now) }

    val parkedById = LinkedHashMap<String, RunningEntry.Task>(sorted.size)
    for (item in sorted) {
        parkedById.putIfAbsent(item.todo.id, item)
    }

    val allById = LinkedHashMap<String, Todo>(allTodos.size + parkedById.size)
    for (todo in allTodos) {
        allById[todo.id] = todo
    }
    for ((id, item) in parkedById) {
        allById.putIfAbsent(id, item.todo)
    }

    val rootCache = HashMap<String, String>(parkedById.size)
    fun resolveRoot(startId: String): String {
        rootCache[startId]?.let { return it }
        val path = ArrayList<String>()
        val seen = HashMap<String, Int>()
        var curr: String? = startId
        var cycleAt = -1
        while (curr != null) {
            val hit = seen[curr]
            if (hit != null) {
                cycleAt = hit
                break
            }
            seen[curr] = path.size
            path += curr
            val parentId = allById[curr]?.partOf?.trim()?.takeIf(String::isNotEmpty)
            curr = if (parentId != null && parentId in allById) parentId else null
        }

        val root = when {
            cycleAt == 0 -> {
                // Self-reference or cycle member: keep top-level so neither member hides the other.
                startId
            }
            cycleAt > 0 -> {
                // Tail into a cycle: attach to the first parked cycle member (guaranteed top-level),
                // or the highest parked node before the cycle.
                var found: String? = null
                for (i in cycleAt until path.size) {
                    if (path[i] in parkedById) {
                        found = path[i]
                        break
                    }
                }
                if (found == null) {
                    for (i in cycleAt - 1 downTo 0) {
                        if (path[i] in parkedById) {
                            found = path[i]
                            break
                        }
                    }
                }
                found ?: startId
            }
            else -> {
                var highest = startId
                for (i in path.lastIndex downTo 0) {
                    if (path[i] in parkedById) {
                        highest = path[i]
                        break
                    }
                }
                highest
            }
        }
        rootCache[startId] = root
        return root
    }

    val groupsById = LinkedHashMap<String, Pair<RunningEntry.Task, MutableList<RunningEntry.Task>>>()
    val order = ArrayList<String>()
    val deferredChildren = ArrayList<Pair<String, RunningEntry.Task>>()

    for (item in sorted) {
        val id = item.todo.id
        if (parkedById[id] !== item) continue
        val rootId = resolveRoot(id)
        if (rootId == id) {
            groupsById[id] = item to mutableListOf()
            order += id
        } else {
            deferredChildren += rootId to item
        }
    }

    val extraGroups = ArrayList<ParkedTaskGroup>()
    for ((rootId, item) in deferredChildren) {
        val parent = groupsById[rootId]
        if (parent != null) {
            parent.second += item
        } else {
            extraGroups += ParkedTaskGroup(item)
        }
    }

    val result = ArrayList<ParkedTaskGroup>(order.size + extraGroups.size)
    for (id in order) {
        val (parent, children) = groupsById.getValue(id)
        result += ParkedTaskGroup(parent, children)
    }
    result += extraGroups
    return result
}

private val DATE_ONLY = Regex("""^(\d{4})-(\d{2})-(\d{2})$""")
private val LOCAL_DATE_TIME = Regex("""^(\d{4})-(\d{2})-(\d{2})[ T](\d{2}):(\d{2})(?::(\d{2}))?$""")
private val ISO_DATE_TIME = Regex("""^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}(?::\d{2}(?:\.\d+)?)?(?:Z|[+-]\d{2}:?\d{2})$""")
private val ALREADY_WAIT_TEXT = Regex(
    "^(?:\u7b49\u5f85|\u7b49\\s|waiting\\b|awaiting\\b)|(?:\u5f85\u3061|\u5f85\u6a5f\u4e2d)$",
    RegexOption.IGNORE_CASE,
)

/** True when [text] already starts or ends with a waiting phrase so wrapping it would double the verb. */
fun hasExistingWaitVerb(text: String): Boolean = ALREADY_WAIT_TEXT.containsMatchIn(text.trim())

/**
 * Formats a date-only (`YYYY-MM-DD`), local date-time (`YYYY-MM-DD HH:mm`), or RFC 3339 timestamp into a compact,
 * locale-appropriate date/time string (omitting the year when matching [now]'s year in [zone]), matching Web
 * `formatWaitDateTarget`. Returns null when [raw] is not a valid date/time literal.
 */
fun parseAndFormatWaitDateTarget(
    raw: String,
    now: Instant,
    zone: ZoneId = ZoneId.systemDefault(),
    locale: Locale = Locale.getDefault(),
): String? {
    val text = raw.trim()
    if (text.isEmpty()) return null
    val currentYear = now.atZone(zone).year
    val cjk = locale.language.equals("zh", ignoreCase = true) || locale.language.equals("ja", ignoreCase = true)

    DATE_ONLY.matchEntire(text)?.let { match ->
        val year = match.groupValues[1].toIntOrNull() ?: return null
        val month = match.groupValues[2].toIntOrNull() ?: return null
        val day = match.groupValues[3].toIntOrNull() ?: return null
        val date = runCatching { LocalDate.of(year, month, day) }.getOrNull() ?: return null
        val pattern = when {
            cjk && year == currentYear -> "M\u6708d\u65e5"
            cjk -> "y\u5e74M\u6708d\u65e5"
            year == currentYear -> "MMM d"
            else -> "MMM d, y"
        }
        return DateTimeFormatter.ofPattern(pattern, locale).format(date)
    }

    LOCAL_DATE_TIME.matchEntire(text)?.let { match ->
        val year = match.groupValues[1].toIntOrNull() ?: return null
        val month = match.groupValues[2].toIntOrNull() ?: return null
        val day = match.groupValues[3].toIntOrNull() ?: return null
        val hour = match.groupValues[4].toIntOrNull() ?: return null
        val minute = match.groupValues[5].toIntOrNull() ?: return null
        val second = match.groupValues[6].takeIf(String::isNotEmpty)?.toIntOrNull() ?: 0
        val dateTime = runCatching {
            LocalDateTime.of(LocalDate.of(year, month, day), LocalTime.of(hour, minute, second))
        }.getOrNull() ?: return null
        val pattern = when {
            cjk && year == currentYear -> "M\u6708d\u65e5 HH:mm"
            cjk -> "y\u5e74M\u6708d\u65e5 HH:mm"
            year == currentYear -> "MMM d, HH:mm"
            else -> "MMM d, y, HH:mm"
        }
        return DateTimeFormatter.ofPattern(pattern, locale).format(dateTime)
    }

    if (ISO_DATE_TIME.matches(text)) {
        val zoned = runCatching { OffsetDateTime.parse(text).atZoneSameInstant(zone) }.getOrNull()
            ?: parseTime(text)?.atZone(zone)
            ?: return null
        val sameYear = zoned.year == currentYear
        val pattern = when {
            cjk && sameYear -> "M\u6708d\u65e5 HH:mm"
            cjk -> "y\u5e74M\u6708d\u65e5 HH:mm"
            sameYear -> "MMM d, HH:mm"
            else -> "MMM d, y, HH:mm"
        }
        return DateTimeFormatter.ofPattern(pattern, locale).format(zoned)
    }

    return null
}

/** Structured natural wait summary rendered into localized copy by the UI layer without enum-prefix concatenation. */
sealed interface WaitSummarySpec {
    data class DateTime(val formattedTime: String) : WaitSummarySpec
    data class DateTarget(val target: String) : WaitSummarySpec
    data class PersonReply(val target: String) : WaitSummarySpec
    data class MergeReview(val target: String) : WaitSummarySpec
    data class PrMerge(val target: String) : WaitSummarySpec
    data class ExternalEvent(val target: String) : WaitSummarySpec
    data class TodoHandoff(val target: String) : WaitSummarySpec
    data class Agent(val target: String) : WaitSummarySpec
    data class UsageLimit(val target: String) : WaitSummarySpec
    data class DirectText(val text: String) : WaitSummarySpec
    data object WatchFallback : WaitSummarySpec
    data class KindFallback(val kind: TodoWaitKind) : WaitSummarySpec
}

/**
 * Resolves a [TodoWait] into a natural [WaitSummarySpec] aligned with Web PR #21408 (`waitSummary`):
 * - Formats `date` targets and `wake_at`/`until` timestamps compactly via [parseAndFormatWaitDateTarget].
 * - Avoids doubling existing wait verbs for `external_event` / `parked` / unknown waits.
 * - Falls back to [WaitSummarySpec.WatchFallback] when `wait.watch != null` without a target or reason (#20473).
 */
fun resolveNaturalWaitSummary(
    wait: TodoWait,
    now: Instant,
    zone: ZoneId = ZoneId.systemDefault(),
    locale: Locale = Locale.getDefault(),
): WaitSummarySpec {
    val kind = wait.kind
    val target = wait.waitingOn?.trim()?.takeIf(String::isNotEmpty)
    val reason = wait.reason?.trim()?.takeIf(String::isNotEmpty)

    if (kind == TodoWaitKind.Date) {
        if (target != null) {
            val formatted = parseAndFormatWaitDateTarget(target, now, zone, locale)
            return if (formatted != null) WaitSummarySpec.DateTime(formatted) else WaitSummarySpec.DateTarget(target)
        }
        val scheduled = (wait.wakeAt?.trim()?.takeIf(String::isNotEmpty) ?: wait.until?.trim()?.takeIf(String::isNotEmpty))
        val formatted = scheduled?.let { parseAndFormatWaitDateTarget(it, now, zone, locale) }
        if (formatted != null) return WaitSummarySpec.DateTime(formatted)
        return reason?.let(WaitSummarySpec::DirectText) ?: WaitSummarySpec.KindFallback(kind)
    }

    if (target != null) {
        if ((kind == TodoWaitKind.ExternalEvent || kind == TodoWaitKind.Parked || kind is TodoWaitKind.Unknown) &&
            hasExistingWaitVerb(target)
        ) {
            return WaitSummarySpec.DirectText(target)
        }
        return when (kind) {
            TodoWaitKind.PersonReply -> WaitSummarySpec.PersonReply(target)
            TodoWaitKind.MergeReview -> WaitSummarySpec.MergeReview(target)
            TodoWaitKind.PrMerge -> WaitSummarySpec.PrMerge(target)
            TodoWaitKind.ExternalEvent, TodoWaitKind.Parked, is TodoWaitKind.Unknown -> WaitSummarySpec.ExternalEvent(target)
            TodoWaitKind.TodoHandoff -> WaitSummarySpec.TodoHandoff(target)
            TodoWaitKind.Agent -> WaitSummarySpec.Agent(target)
            TodoWaitKind.UsageLimit -> WaitSummarySpec.UsageLimit(target)
            TodoWaitKind.Date -> WaitSummarySpec.DateTarget(target)
        }
    }

    if (reason != null) return WaitSummarySpec.DirectText(reason)
    if (wait.watch != null) return WaitSummarySpec.WatchFallback
    return WaitSummarySpec.KindFallback(kind)
}
