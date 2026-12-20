package persona.spacepro.state

import persona.core.domain.ShareRedact

/** Redacted quote excerpt staged from a committed transcript row for insertion into a session draft (Wave 38). */
data class SpatialQuotedReply(
    val stableId: String,
    val speaker: String,
    val excerpt: String,
)

/** One searchable slice of a projected transcript (UI-independent for pure JVM tests). */
data class SpatialSearchableSlice(
    val rowIndex: Int,
    val stableId: String,
    val searchableText: String,
)

/** One search match pointing at an exact transcript row index and row stableId. */
data class SpatialTranscriptSearchMatch(
    val rowIndex: Int,
    val stableId: String,
)

/**
 * Pure JVM-testable helpers for Wave 38 transcript actions:
 * - Credential-redacted atomic message copy (`ShareRedact` + `Bearer` token redaction + cut-mark stripping)
 * - Quote-reply staging & safe multi-line Markdown blockquote draft composition
 * - Case-insensitive transcript search & circular match navigation
 * - Credential-redacted Markdown transcript export with binder-safe surrogate-safe truncation
 */
object SpatialTranscriptActionsModel {
    private val BEARER_TOKEN_REGEX = Regex("""(?i)\bBearer\s+\S+""")
    private val MULTISPACE_REGEX = Regex("""\s+""")
    private val ISO_TIMESTAMP_REGEX = Regex("""^(\d{4}-\d{2}-\d{2})[T ](\d{2}:\d{2})(?::\d{2}(?:\.\d+)?)?(?:Z|[+-]\d{2}:?\d{2})?$""")
    private const val HUB_CUT_MARK = "\n…（已截断"
    internal const val MAX_QUOTE_EXCERPT_CHARS = 180
    internal const val MAX_EXPORT_MARKDOWN_CHARS = 256_000

    /** Formats verbose ISO-8601 timestamps into a calm `YYYY-MM-DD HH:MM` display stamp; keeps short labels intact. */
    fun formatDisplayTimestamp(raw: String?): String? {
        val trimmed = raw?.trim()?.takeIf(String::isNotEmpty) ?: return null
        val match = ISO_TIMESTAMP_REGEX.matchEntire(trimmed)
        return if (match != null) "${match.groupValues[1]} ${match.groupValues[2]}" else trimmed
    }

    /** Strips hub credentials, URL userinfo/sensitive query params, and `Bearer` tokens while preserving message structure. */
    fun redactForClipboard(raw: String): String {
        if (raw.isEmpty()) return ""
        val withoutBearer = BEARER_TOKEN_REGEX.replace(raw, "Bearer [redacted]")
        val withoutHubCreds = ShareRedact.stripHubCredentialsInText(withoutBearer)
        return ShareRedact.redactPlainText(withoutHubCreds)
    }

    /** Prepares a transcript message row's text for clipboard copy (strips hub truncation cut mark + credentials). */
    fun prepareCopyText(row: TranscriptRow.MessageRow): String {
        val raw = if (row.fullSize != null && row.text.contains(HUB_CUT_MARK)) {
            row.text.substringBeforeLast(HUB_CUT_MARK)
        } else {
            row.text
        }
        return redactForClipboard(raw).trim()
    }

    /** Builds a redacted, surrogate-safe single-line quote excerpt for [row], or `null` when [row] has no copyable text. */
    fun buildQuotedReply(
        row: TranscriptRow.MessageRow,
        speakerLabel: String,
        userLabel: String,
    ): SpatialQuotedReply? {
        if (row.optimisticStatus != null) return null
        val cleaned = prepareCopyText(row)
        if (cleaned.isEmpty()) return null
        val singleLine = MULTISPACE_REGEX.replace(cleaned, " ").trim()
        val truncated = if (singleLine.length > MAX_QUOTE_EXCERPT_CHARS) {
            SpatialKnowledgeWriteModel.truncateSurrogateSafe(singleLine, MAX_QUOTE_EXCERPT_CHARS - 1)
                .removeSuffix("…")
                .trimEnd() + "…"
        } else {
            singleLine
        }
        val speaker = if (row.isUser) {
            userLabel.trim()
        } else {
            row.senderName?.trim()?.takeIf(String::isNotEmpty) ?: speakerLabel.trim()
        }
        return SpatialQuotedReply(
            stableId = row.stableId,
            speaker = redactForClipboard(speaker),
            excerpt = truncated,
        )
    }

    /**
     * Composes a composer draft with [quote] prepended as a safe Markdown blockquote.
     * Every line inside [quote] is prefixed with `> ` so embedded newlines can never escape the quote block.
     * If [existingDraft] is blank, appends a trailing blank line so the user can type their reply directly below.
     */
    fun composeQuotedDraftText(quote: SpatialQuotedReply?, existingDraft: String): String {
        if (quote == null || quote.excerpt.isBlank()) return existingDraft
        val safeExcerptLines = redactForClipboard(quote.excerpt)
            .replace("\r\n", "\n")
            .replace('\r', '\n')
            .split('\n')
            .map { it.trim() }
            .filter(String::isNotEmpty)
        if (safeExcerptLines.isEmpty()) return existingDraft
        val safeSpeaker = redactForClipboard(quote.speaker)
            .replace("\r", " ")
            .replace("\n", " ")
            .trim()
        val quoteBlock = buildString {
            safeExcerptLines.forEachIndexed { index, line ->
                if (index > 0) append('\n')
                append("> ")
                if (index == 0 && safeSpeaker.isNotEmpty()) {
                    append(safeSpeaker)
                    append(": ")
                }
                append(line)
            }
        }
        val trimmedDraft = existingDraft.trim()
        if (trimmedDraft.isEmpty()) return "$quoteBlock\n\n"
        if (trimmedDraft.startsWith(quoteBlock)) return existingDraft
        return "$quoteBlock\n\n$trimmedDraft"
    }

    /** Builds searchable slices for committed transcript rows (skipping optimistic local placeholders). */
    fun searchableSlicesForRows(rows: List<TranscriptRow>): List<SpatialSearchableSlice> =
        rows.mapIndexedNotNull { idx, row ->
            when (row) {
                is TranscriptRow.MessageRow -> {
                    if (row.optimisticStatus != null) return@mapIndexedNotNull null
                    val text = prepareCopyText(row)
                    text.takeIf(String::isNotEmpty)?.let {
                        SpatialSearchableSlice(rowIndex = idx, stableId = row.stableId, searchableText = it)
                    }
                }
                is TranscriptRow.ToolGroupRow -> {
                    val text = row.steps.joinToString(" ") { "${it.name} ${it.detail}" }.trim()
                    val safe = redactForClipboard(text)
                    safe.takeIf(String::isNotEmpty)?.let {
                        SpatialSearchableSlice(rowIndex = idx, stableId = row.stableId, searchableText = it)
                    }
                }
            }
        }

    /** Finds all transcript slices matching [rawQuery] case-insensitively. */
    fun findTranscriptMatches(
        slices: List<SpatialSearchableSlice>,
        rawQuery: String,
    ): List<SpatialTranscriptSearchMatch> {
        val query = rawQuery.trim()
        if (query.isEmpty() || slices.isEmpty()) return emptyList()
        val out = ArrayList<SpatialTranscriptSearchMatch>()
        for (slice in slices) {
            if (slice.searchableText.isNotEmpty() && slice.searchableText.contains(query, ignoreCase = true)) {
                out += SpatialTranscriptSearchMatch(
                    rowIndex = slice.rowIndex,
                    stableId = slice.stableId,
                )
            }
        }
        return out
    }

    fun clampMatchIndex(current: Int, total: Int): Int =
        if (total <= 0) -1 else current.coerceIn(0, total - 1)

    fun nextMatchIndex(current: Int, total: Int): Int =
        when {
            total <= 0 -> -1
            current !in 0 until total -> 0
            else -> (current + 1) % total
        }

    fun prevMatchIndex(current: Int, total: Int): Int =
        when {
            total <= 0 -> -1
            current !in 0 until total -> total - 1
            else -> (current - 1 + total) % total
        }

    /**
     * Formats committed transcript rows as portable, credential-redacted Markdown suitable for clipboard export.
     * Excludes unsent/optimistic local placeholders and redacts all message text, titles, and tool step details.
     */
    fun formatTranscriptMarkdown(
        title: String,
        speakerLabel: String,
        userLabel: String,
        rows: List<TranscriptRow>,
        toolSummaryFormatter: (Int) -> String = { count -> "$count tool steps" },
        photoAttachmentNote: (Int) -> String = { count -> "[$count attachment(s)]" },
        maxChars: Int = MAX_EXPORT_MARKDOWN_CHARS,
    ): String {
        val blocks = ArrayList<String>(rows.size + 1)
        val cleanTitle = redactForClipboard(title).replace("\r", " ").replace("\n", " ").trim()
        if (cleanTitle.isNotEmpty()) {
            blocks += "# $cleanTitle"
        }
        for (row in rows) {
            when (row) {
                is TranscriptRow.MessageRow -> {
                    if (row.optimisticStatus != null) continue
                    val body = prepareCopyText(row)
                    val hasImages = row.imageCount > 0 || row.imageItemIds.isNotEmpty()
                    if (body.isEmpty() && !hasImages) continue
                    val author = if (row.isUser) {
                        userLabel.trim().ifEmpty { "You" }
                    } else {
                        row.senderName?.trim()?.takeIf(String::isNotEmpty) ?: speakerLabel.trim().ifEmpty { "Assistant" }
                    }
                    val ts = row.timestamp?.trim()?.takeIf(String::isNotEmpty)
                    val heading = buildString {
                        append("### ")
                        append(redactForClipboard(author))
                        if (ts != null) {
                            append(" · ")
                            append(ts)
                        }
                    }
                    val contentParts = ArrayList<String>(2)
                    if (body.isNotEmpty()) contentParts += body
                    if (hasImages) {
                        val imgCount = maxOf(row.imageCount, row.imageItemIds.size)
                        contentParts += photoAttachmentNote(imgCount)
                    }
                    blocks += "$heading\n\n${contentParts.joinToString("\n\n")}"
                }
                is TranscriptRow.ToolGroupRow -> {
                    if (row.steps.isEmpty()) continue
                    val header = "> _${toolSummaryFormatter(row.steps.size)}_"
                    val stepLines = row.steps.mapNotNull { step ->
                        val safeName = redactForClipboard(step.name).replace("\n", " ").trim()
                        if (safeName.isEmpty()) null else "> - `$safeName`"
                    }
                    blocks += if (stepLines.isEmpty()) header else "$header\n${stepLines.joinToString("\n")}"
                }
            }
        }
        if (blocks.isEmpty()) return ""
        val full = blocks.joinToString("\n\n") + "\n"
        val limit = maxChars.coerceAtLeast(64)
        return if (full.length <= limit) {
            full
        } else {
            SpatialKnowledgeWriteModel.truncateSurrogateSafe(full, limit - 3)
                .removeSuffix("…")
                .trimEnd() + "\n…\n"
        }
    }
}
