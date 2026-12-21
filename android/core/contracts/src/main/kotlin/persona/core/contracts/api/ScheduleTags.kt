package persona.core.contracts.api

/**
 * Validation failure for scheduled-task tags, mirroring `server/internal/assistant/schedule/schedule_tags.go`.
 */
enum class ScheduleTagProblem {
    /** A normalized tag exceeds [ScheduleTags.MAX_LENGTH] Unicode code points. */
    TooLong,
    /** Distinct normalized tags exceed [ScheduleTags.MAX_COUNT]. */
    TooMany,
}

/**
 * Pure normalization, validation, filtering, and collection rules for scheduled-task tags,
 * mirroring `server/internal/assistant/schedule/schedule_tags.go` (`normalizeTaskTags`, `taskTagFilter`).
 */
object ScheduleTags {
    /** Maximum number of distinct tags allowed on one scheduled task (`maxTaskTags`). */
    const val MAX_COUNT = 16

    /** Maximum length of a single tag in Unicode code points (`maxTaskTagLength`). */
    const val MAX_LENGTH = 64

    /**
     * Matches Go's `unicode.IsSpace` as used by `strings.TrimSpace` on the hub,
     * including U+0085 (NEL) and U+3000 (ideographic space) and excluding U+FEFF (BOM).
     */
    fun isGoWhitespace(ch: Char): Boolean = when (ch) {
        '\t', '\n', '\u000B', '\u000C', '\r', ' ',
        '\u0085', '\u00A0', '\u1680',
        '\u2028', '\u2029', '\u202F', '\u205F', '\u3000',
        -> true
        in '\u2000'..'\u200A' -> true
        else -> false
    }

    /** Trims leading and trailing hub-recognized whitespace from [raw]. */
    fun trim(raw: String): String {
        var start = 0
        var end = raw.length
        while (start < end && isGoWhitespace(raw[start])) start++
        while (end > start && isGoWhitespace(raw[end - 1])) end--
        return if (start == 0 && end == raw.length) raw else raw.substring(start, end)
    }

    /**
     * Trims each entry, drops blank tags, and removes exact case-sensitive duplicates while preserving first-seen order.
     */
    fun normalize(tags: Iterable<String>): List<String> {
        val out = LinkedHashSet<String>()
        for (raw in tags) {
            val tag = trim(raw)
            if (tag.isNotEmpty()) out.add(tag)
        }
        return out.toList()
    }

    /**
     * Returns the first validation failure the hub would reject [tags] for, or null when valid.
     * Deduplication and trimming run before enforcing [MAX_COUNT], matching `normalizeTaskTags`.
     */
    fun problem(tags: Iterable<String>): ScheduleTagProblem? {
        val seen = LinkedHashSet<String>()
        for (raw in tags) {
            val tag = trim(raw)
            if (tag.isEmpty() || tag in seen) continue
            if (tag.codePointCount(0, tag.length) > MAX_LENGTH) return ScheduleTagProblem.TooLong
            if (seen.size == MAX_COUNT) return ScheduleTagProblem.TooMany
            seen.add(tag)
        }
        return null
    }

    /** Validates adding one raw candidate tag onto [current]. */
    fun addProblem(current: List<String>, rawCandidate: String): ScheduleTagProblem? =
        problem(current + rawCandidate)

    /** Exact, case-sensitive tag match; a blank or null [selectedTag] matches every task. */
    fun matches(taskTags: List<String>, selectedTag: String?): Boolean {
        val wanted = selectedTag?.let(::trim).orEmpty()
        if (wanted.isEmpty()) return true
        return taskTags.any { trim(it) == wanted }
    }

    /** Filters [tasks] by exact [selectedTag]; returns [tasks] unchanged when [selectedTag] is null or blank. */
    fun filterTasks(tasks: List<ScheduledTask>, selectedTag: String?): List<ScheduledTask> {
        val wanted = selectedTag?.let(::trim).orEmpty()
        if (wanted.isEmpty()) return tasks
        return tasks.filter { matches(it.tags, wanted) }
    }

    /** Collects all distinct normalized tags present across [tasks], sorted deterministically. */
    fun collectTags(tasks: Iterable<ScheduledTask>): List<String> {
        val distinct = LinkedHashSet<String>()
        for (task in tasks) {
            for (raw in task.tags) {
                val tag = trim(raw)
                if (tag.isNotEmpty()) distinct.add(tag)
            }
        }
        return distinct.sorted()
    }
}
