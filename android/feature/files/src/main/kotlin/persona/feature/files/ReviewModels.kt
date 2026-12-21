package persona.feature.files

import persona.core.contracts.GitReview
import persona.core.contracts.GitReviewFile
import persona.core.contracts.GitReviewHunk
import persona.core.contracts.GitReviewScopeKind

/** Which side of a unified diff a line-level review comment attaches to. */
enum class ReviewLineSide { OLD, NEW }

/** One flattened line from a [GitReviewHunk], ready for display and line-level commenting. */
internal data class ReviewLineRow(
    val key: String,
    val hunkIndex: Int,
    val kind: FileLineKind,
    val oldLine: Int?,
    val newLine: Int?,
    val text: String,
    val rawLine: String,
) {
    /** Canonical side and line number for commenting on this row; null for non-commentable info rows. */
    val target: Pair<ReviewLineSide, Int>?
        get() = when {
            kind == FileLineKind.Info -> null
            kind == FileLineKind.Delete && oldLine != null -> ReviewLineSide.OLD to oldLine
            newLine != null -> ReviewLineSide.NEW to newLine
            oldLine != null -> ReviewLineSide.OLD to oldLine
            else -> null
        }
}

/** One line-level review comment authored by the user, with an optional suggested replacement code block. */
data class ReviewLineComment(
    val id: String,
    val path: String,
    val side: ReviewLineSide,
    val line: Int,
    val codeLine: String,
    val body: String,
    val suggestion: String? = null,
)

/** Active state of the session code-review screen. */
data class ReviewDraftState(
    val scope: GitReviewScopeKind = GitReviewScopeKind.UNCOMMITTED,
    val commitBase: String = "",
    val review: GitReview? = null,
    val loading: Boolean = false,
    val error: String? = null,
    val errorCode: String? = null,
    val viewedPaths: Set<String> = emptySet(),
    val collapsedPaths: Set<String> = emptySet(),
    val loadingFilePaths: Set<String> = emptySet(),
    val loadedFiles: Map<String, GitReviewFile> = emptyMap(),
    val comments: List<ReviewLineComment> = emptyList(),
    val summary: String = "",
) {
    fun effectiveFile(file: GitReviewFile): GitReviewFile = loadedFiles[file.path] ?: file

    val canSubmit: Boolean
        get() = comments.isNotEmpty() || summary.isNotBlank()
}

/** Flattens a file's unified diff [hunks] into commentable rows with exact old/new line numbers. */
internal fun flattenReviewHunks(hunks: List<GitReviewHunk>): List<ReviewLineRow> {
    val rows = ArrayList<ReviewLineRow>()
    hunks.forEachIndexed { hunkIndex, hunk ->
        val headerText = buildString {
            append("@@ -")
            append(hunk.oldStart)
            append(" +")
            append(hunk.newStart)
            append(" @@")
            if (hunk.header.isNotBlank()) {
                append(' ')
                append(hunk.header)
            }
        }
        rows += ReviewLineRow(
            key = "h$hunkIndex:hdr",
            hunkIndex = hunkIndex,
            kind = FileLineKind.Info,
            oldLine = null,
            newLine = null,
            text = headerText,
            rawLine = headerText,
        )
        var oldNum = hunk.oldStart
        var newNum = hunk.newStart
        hunk.lines.forEachIndexed { lineIndex, raw ->
            val clean = raw.removeSuffix("\r")
            val expanded = clean.replace("\t", "    ")
            when {
                expanded.startsWith('+') -> {
                    val number = newNum++
                    rows += ReviewLineRow(
                        key = "h$hunkIndex:l$lineIndex",
                        hunkIndex = hunkIndex,
                        kind = FileLineKind.Add,
                        oldLine = null,
                        newLine = number,
                        text = expanded.drop(1),
                        rawLine = clean,
                    )
                }
                expanded.startsWith('-') -> {
                    val number = oldNum++
                    rows += ReviewLineRow(
                        key = "h$hunkIndex:l$lineIndex",
                        hunkIndex = hunkIndex,
                        kind = FileLineKind.Delete,
                        oldLine = number,
                        newLine = null,
                        text = expanded.drop(1),
                        rawLine = clean,
                    )
                }
                expanded.startsWith(' ') -> {
                    val oldN = oldNum++
                    val newN = newNum++
                    rows += ReviewLineRow(
                        key = "h$hunkIndex:l$lineIndex",
                        hunkIndex = hunkIndex,
                        kind = FileLineKind.Context,
                        oldLine = oldN,
                        newLine = newN,
                        text = expanded.drop(1),
                        rawLine = clean,
                    )
                }
                else -> {
                    rows += ReviewLineRow(
                        key = "h$hunkIndex:l$lineIndex",
                        hunkIndex = hunkIndex,
                        kind = FileLineKind.Info,
                        oldLine = null,
                        newLine = null,
                        text = expanded,
                        rawLine = clean,
                    )
                }
            }
        }
    }
    return rows
}

/**
 * Formats line-level review comments (ordered by file order then line number) and an optional summary into a
 * structured Markdown block suitable for insertion into the chat composer draft.
 */
internal fun formatReviewDraft(
    review: GitReview?,
    comments: List<ReviewLineComment>,
    summary: String,
): String {
    val cleanSummary = summary.trim()
    if (comments.isEmpty() && cleanSummary.isEmpty()) return ""
    val fileOrder = review?.files?.mapIndexed { index, file -> file.path to index }?.toMap().orEmpty()
    val ordered = comments.sortedWith(
        compareBy<ReviewLineComment>(
            { fileOrder[it.path] ?: Int.MAX_VALUE },
            { it.path },
            { it.line },
            { if (it.side == ReviewLineSide.OLD) 0 else 1 },
        ),
    )
    val blocks = ArrayList<String>()
    ordered.forEachIndexed { index, comment ->
        val sideSuffix = if (comment.side == ReviewLineSide.OLD) " (old)" else ""
        val lines = ArrayList<String>()
        lines += "Code comment ${index + 1}"
        lines += "File: ${comment.path}:${comment.line}$sideSuffix"
        if (comment.codeLine.isNotEmpty()) {
            lines += "```diff"
            lines += comment.codeLine
            lines += "```"
        }
        val body = comment.body.trim()
        if (body.isNotEmpty()) {
            lines += ""
            lines += body
        }
        val suggestion = comment.suggestion?.trimEnd()
        if (!suggestion.isNullOrBlank()) {
            lines += ""
            lines += "```suggestion"
            lines += suggestion
            lines += "```"
        }
        blocks += lines.joinToString("\n")
    }
    if (cleanSummary.isNotEmpty()) {
        blocks += cleanSummary
    }
    return blocks.joinToString("\n\n")
}
