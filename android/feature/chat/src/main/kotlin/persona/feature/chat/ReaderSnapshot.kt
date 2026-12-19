package persona.feature.chat

import kotlinx.coroutines.ensureActive
import java.util.regex.Pattern
import kotlin.coroutines.coroutineContext

internal data class ReaderRange(val start: Int, val end: Int)

internal data class ReaderSearch(val matches: List<ReaderRange>, val truncated: Boolean) {
    companion object {
        val EMPTY = ReaderSearch(emptyList(), truncated = false)
    }
}

/** Offsets use UTF-16, matching Compose text layout and Kotlin String indices. */
internal class ReaderSnapshot(val text: String, pageSize: Int = 8192) {
    val pages: List<ReaderRange>

    init {
        require(pageSize > 0)
        val matcher = Pattern.compile("\\X").matcher(text)
        val ranges = mutableListOf<ReaderRange>()
        var start = 0
        var end = 0
        while (matcher.find()) {
            if (matcher.end() - start > pageSize && end > start) {
                ranges += ReaderRange(start, end)
                start = end
            }
            // A single oversized grapheme stays intact, even when it exceeds the page budget.
            end = matcher.end()
        }
        if (end > start || ranges.isEmpty()) ranges += ReaderRange(start, end)
        pages = ranges.toList()
    }

    fun pageAt(offset: Int): Int {
        val found = pages.binarySearch { range ->
            when {
                offset < range.start -> 1
                offset >= range.end -> -1
                else -> 0
            }
        }
        return if (found >= 0) found else (-found - 1).coerceIn(pages.indices)
    }

    /**
     * Finds at most [limit] ranges. [truncated] says another match exists beyond the retained window. The loop checks
     * its coroutine job periodically so changing the query or closing the reader can stop a whole-text search.
     */
    suspend fun search(query: String, page: Int? = null, limit: Int = MAX_SEARCH_MATCHES): ReaderSearch {
        require(limit > 0)
        if (query.isEmpty()) return ReaderSearch.EMPTY
        coroutineContext.ensureActive()
        val bounds = page?.let { pages[it] } ?: ReaderRange(0, text.length)
        val matches = ArrayList<ReaderRange>(minOf(limit, 256))
        var from = bounds.start
        var iterations = 0
        while (from <= bounds.end - query.length) {
            if ((iterations++ and 255) == 0) coroutineContext.ensureActive()
            val offset = text.indexOf(query, from, ignoreCase = true)
            if (offset < 0 || offset + query.length > bounds.end) break
            matches += ReaderRange(offset, offset + query.length)
            from = offset + query.length
            if (matches.size == limit) {
                val more = from <= bounds.end - query.length &&
                    text.indexOf(query, from, ignoreCase = true).let { it >= 0 && it + query.length <= bounds.end }
                return ReaderSearch(matches, more)
            }
        }
        return ReaderSearch(matches, truncated = false)
    }

    internal companion object {
        const val MAX_SEARCH_MATCHES = 5_000
    }
}

/** Adjacent removals and additions form one navigable change. */
internal fun diffChangeStarts(diff: ToolDiff): List<Int> = diff.lines.indices.filter { index ->
    diff.lines[index].sign in "+-" && (index == 0 || diff.lines[index - 1].sign !in "+-")
}
