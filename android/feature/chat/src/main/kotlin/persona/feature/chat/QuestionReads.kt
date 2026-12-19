package persona.feature.chat

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch
import persona.core.contracts.Item
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ChatActions
import persona.core.contracts.api.QUESTION_READS_MAX_BATCH
import persona.core.contracts.api.QUESTION_READS_MAX_ID_BYTES
import persona.core.contracts.api.QuestionReadsResult
import persona.core.contracts.api.QuestionReadsSnapshot
import persona.core.contracts.parseTime
import persona.core.domain.isOwnMessage
import persona.core.domain.lines.ChatLine
import persona.core.domain.lines.ChatRow
import persona.core.domain.lines.ChatTurn
import persona.core.domain.lines.LineItem
import java.time.Instant

/** Completed question/answer exchange eligible for per-question read synchronization (#18592). */
internal data class QuestionReadTarget(
    val inputId: String,
    val answeredAt: Instant? = null,
)

/** Lookup maps from drawn transcript row keys to their owning completed-answer read target. */
internal data class QuestionReadIndex(
    val answerTargetsByLineKey: Map<String, QuestionReadTarget> = emptyMap(),
    val jumpTargetsByLineKey: Map<String, QuestionReadTarget> = emptyMap(),
)

/** Lightweight geometry snapshot of one visible `LazyColumn` item. */
internal data class VisibleItemSpan(
    val key: Any,
    val offset: Int,
    val size: Int,
)

/** Pure visibility and ID normalization rules shared across scroll observation and jumps (#18592). */
internal object QuestionReadVisibility {
    internal const val BATCH_LIMIT: Int = QUESTION_READS_MAX_BATCH
    private const val MAX_ID_BYTES: Int = QUESTION_READS_MAX_ID_BYTES

    /** Drops any `#n` part suffix and validates the server's non-empty <= 256 UTF-8 byte constraint. */
    fun normalizeId(raw: String): String? {
        val entry = raw.substringBefore('#')
        if (entry.isEmpty()) return null
        if (entry.toByteArray(Charsets.UTF_8).size > MAX_ID_BYTES) return null
        return entry
    }

    /**
     * Exact 50% rule matching Web `useQuestionMarks.rowOpened` and iOS `QuestionReadVisibility.countsAsRead`:
     * - item height <= viewport height: visibleHeight / itemHeight >= 0.50
     * - item height > viewport height: visibleHeight / viewportHeight >= 0.50
     * Integer multiplication avoids floating-point boundary drift.
     */
    fun isVisibleEnough(
        itemStart: Int,
        itemEnd: Int,
        viewportStart: Int,
        viewportEnd: Int,
    ): Boolean {
        val itemHeight = itemEnd - itemStart
        val viewportHeight = viewportEnd - viewportStart
        if (itemHeight <= 0 || viewportHeight <= 0) return false
        val visibleStart = maxOf(itemStart, viewportStart)
        val visibleEnd = minOf(itemEnd, viewportEnd)
        val visibleHeight = visibleEnd - visibleStart
        if (visibleHeight <= 0) return false
        val required = minOf(itemHeight, viewportHeight)
        return visibleHeight.toLong() * 2L >= required.toLong()
    }

    /**
     * For a long reply tiled across multiple lazy rows whose endpoints are not all currently mounted,
     * the mounted span proves a read only once it covers at least 50% of the viewport (matching iOS).
     */
    fun isPartialSpanVisibleEnough(
        spanStart: Int,
        spanEnd: Int,
        viewportStart: Int,
        viewportEnd: Int,
    ): Boolean {
        val viewportHeight = viewportEnd - viewportStart
        if (viewportHeight <= 0) return false
        val visibleStart = maxOf(spanStart, viewportStart)
        val visibleEnd = minOf(spanEnd, viewportEnd)
        val visibleHeight = visibleEnd - visibleStart
        return visibleHeight > 0 && visibleHeight.toLong() * 2L >= viewportHeight.toLong()
    }

    /** Computes newly qualifying targets from already laid-out `LazyListLayoutInfo.visibleItemsInfo`. */
    fun visibleTargets(
        visibleItems: List<VisibleItemSpan>,
        viewportStart: Int,
        viewportEnd: Int,
        targetsByLineKey: Map<String, QuestionReadTarget>,
        isActive: Boolean,
        expectedTileCount: (String) -> Int = { 1 },
    ): List<QuestionReadTarget> {
        if (!isActive || viewportEnd <= viewportStart || targetsByLineKey.isEmpty() || visibleItems.isEmpty()) {
            return emptyList()
        }
        val spans = LinkedHashMap<String, MutableSpan>()
        for (item in visibleItems) {
            if (item.size <= 0) continue
            val lineKey = transcriptLineKey(item.key) as? String ?: continue
            if (lineKey !in targetsByLineKey) continue
            val start = item.offset
            val end = item.offset + item.size
            val current = spans[lineKey]
            if (current == null) {
                spans[lineKey] = MutableSpan(start, end, 1)
            } else {
                if (start < current.start) current.start = start
                if (end > current.end) current.end = end
                current.count++
            }
        }
        if (spans.isEmpty()) return emptyList()
        val seenIds = HashSet<String>(spans.size)
        val out = ArrayList<QuestionReadTarget>(spans.size)
        for ((lineKey, span) in spans) {
            val target = targetsByLineKey[lineKey] ?: continue
            val expected = expectedTileCount(lineKey).coerceAtLeast(1)
            val qualified = if (span.count < expected) {
                isPartialSpanVisibleEnough(span.start, span.end, viewportStart, viewportEnd)
            } else {
                isVisibleEnough(span.start, span.end, viewportStart, viewportEnd)
            }
            if (qualified && seenIds.add(target.inputId)) {
                out += target
            }
        }
        return out
    }

    private class MutableSpan(var start: Int, var end: Int, var count: Int)
}

private val questionLoopTickRe = Regex("^/loop(?:\\s|$)")

private fun isQuestionLoopTick(item: Item): Boolean =
    questionLoopTickRe.containsMatchIn(item.text.orEmpty().trim())

private val ChatRow.isWakeRow: Boolean
    get() = (type == "notice" || type == "wake") && item?.item?.wake == true

private val ChatRow.isCompactionNotice: Boolean
    get() = type == "notice" && item?.compaction != null

private data class TurnSegment(val user: ChatRow?, val rows: List<ChatRow>)

private fun splitTurnSegments(ordered: List<ChatRow>): List<TurnSegment> {
    val body = if (ordered.firstOrNull()?.isWakeRow == true) ordered.drop(1) else ordered
    val out = mutableListOf<TurnSegment>()
    var user: ChatRow? = null
    var rows = mutableListOf<ChatRow>()
    var started = false
    for (row in body) {
        if (row.type == "user") {
            if (started) out += TurnSegment(user, rows)
            user = row
            rows = mutableListOf()
        } else {
            rows += row
        }
        started = true
    }
    if (started) out += TurnSegment(user, rows)
    return out
}

/**
 * Maps drawn transcript row keys to their completed question-read targets.
 * Only completed answers with an owning user input are included; running, streaming, or unanswered turns are excluded.
 */
internal fun questionReadTargets(
    turns: List<ChatTurn>,
    lines: List<ChatLine>,
    liveTurnId: String?,
    live: Boolean,
    streamingItemIds: Set<String> = emptySet(),
    liveAnswerId: String? = null,
    canonicalItemIds: Map<String, String> = emptyMap(),
): QuestionReadIndex {
    if (turns.isEmpty() || lines.isEmpty()) return QuestionReadIndex()
    val replyKeyByItemId = HashMap<String, String>()
    val userKeyByItemId = HashMap<String, String>()
    val userImagesKeyByFirstId = HashMap<String, String>()
    for (line in lines) {
        when (line) {
            is ChatLine.Row -> {
                val itemId = line.row.item?.id ?: continue
                when (line.row.type) {
                    "reply" -> replyKeyByItemId[itemId] = line.contentKey
                    "user" -> userKeyByItemId[itemId] = line.contentKey
                }
            }
            is ChatLine.UserImages -> {
                line.images.firstOrNull()?.id?.let { userImagesKeyByFirstId[it] = line.contentKey }
            }
            else -> Unit
        }
    }
    if (replyKeyByItemId.isEmpty()) return QuestionReadIndex()

    val answerTargets = LinkedHashMap<String, QuestionReadTarget>()
    val jumpTargets = LinkedHashMap<String, QuestionReadTarget>()

    for (turn in turns) {
        val segments = splitTurnSegments(turn.ordered)
        for ((index, seg) in segments.withIndex()) {
            val isLastSegment = index == segments.lastIndex
            if (live && turn.id == liveTurnId && isLastSegment) continue

            val owningInput: LineItem? = if (seg.user != null) {
                val userItem = seg.user.item
                if (userItem == null || userItem.item.withdrawn || userItem.injected != null ||
                    !isOwnMessage(userItem.item) || isQuestionLoopTick(userItem.item)
                ) {
                    null
                } else {
                    userItem
                }
            } else {
                seg.rows.firstOrNull { row ->
                    row.type == "image" && row.isUserInput && row.item?.item?.image != null &&
                        row.item?.item?.withdrawn != true
                }?.item
            }
            if (owningInput == null) continue

            val lastReplyIndex = seg.rows.indexOfLast { it.type == "reply" && !it.item?.text.isNullOrBlank() }
            if (lastReplyIndex < 0) continue

            val hasLaterWork = seg.rows.subList(lastReplyIndex + 1, seg.rows.size).any { row ->
                when (row.type) {
                    "tools" -> true
                    "thinking" -> !row.item?.text.isNullOrBlank()
                    "notice" -> !row.isCompactionNotice
                    else -> false
                }
            }
            if (hasLaterWork) continue

            val answerItem = seg.rows[lastReplyIndex].item ?: continue
            if (answerItem.id in streamingItemIds || answerItem.id == liveAnswerId) continue

            val canonicalInputId = canonicalItemIds.canonicalItemId(owningInput.id)
            val inputId = QuestionReadVisibility.normalizeId(canonicalInputId) ?: continue
            val answeredAt = answerItem.time ?: seg.rows.asReversed().firstNotNullOfOrNull { it.end } ?: turn.end
            val target = QuestionReadTarget(inputId = inputId, answeredAt = answeredAt)

            val answerLineKey = replyKeyByItemId[answerItem.id]
            if (answerLineKey != null) {
                answerTargets[answerLineKey] = target
                jumpTargets[answerLineKey] = target
            }
            val userLineKey = if (seg.user != null) userKeyByItemId[owningInput.id] else userImagesKeyByFirstId[owningInput.id]
            if (userLineKey != null && answerLineKey != null) {
                jumpTargets[userLineKey] = target
            }
        }
    }
    return QuestionReadIndex(answerTargetsByLineKey = answerTargets, jumpTargetsByLineKey = jumpTargets)
}

/** Narrow transport abstraction so the synchronizer stays pure and directly unit-testable. */
internal interface QuestionReadsTransport {
    suspend fun load(session: SessionKey): QuestionReadsResult<QuestionReadsSnapshot>
    suspend fun post(session: SessionKey, ids: List<String>): QuestionReadsResult<Unit>
}

internal fun ChatActions.asQuestionReadsTransport(): QuestionReadsTransport = object : QuestionReadsTransport {
    override suspend fun load(session: SessionKey): QuestionReadsResult<QuestionReadsSnapshot> = questionReads(session)
    override suspend fun post(session: SessionKey, ids: List<String>): QuestionReadsResult<Unit> = markQuestionsRead(session, ids)
}

/**
 * Per-hub, session-isolated synchronizer for `GET/POST /api/v1/sessions/{mid}/{sid}/question-reads` (#18592).
 *
 * Guarantees:
 * - Loads existing marks on open/reopen before posting pending marks.
 * - Immediately deduplicates and retains newly read IDs locally before returning (local-first).
 * - Rejects marks while inactive/backgrounded or from stale conversation openings.
 * - Sends at most 200 IDs per POST in order; retains unsent IDs on transient failure for retry on the
 *   next mark, foreground resume, or reopen.
 * - Degrades cleanly to local-only per session on HTTP 404/405 without retrying or throwing.
 */
internal class QuestionReadsSynchronizer(
    private val scope: CoroutineScope,
    private val transport: QuestionReadsTransport,
    private val clock: () -> Instant = Instant::now,
) {
    /** Unique token per chat opening so stale callbacks after a switch or reopen cannot write to another visit. */
    data class ConversationToken(val session: SessionKey, val openingId: Long)

    /** Immutable snapshot of a session's local read book (used for inspection and testing). */
    data class BookSnapshot(
        val since: Instant?,
        val ids: Set<String>,
        val pendingCount: Int,
        val localOnly: Boolean,
        val loaded: Boolean,
    )

    private class SessionBook(val openedAt: Instant) {
        var since: Instant? = null
        val read = LinkedHashSet<String>()
        val pending = LinkedHashMap<String, Instant?>()
        var localOnly = false
        var loaded = false
        var needsLoad = true
        var workRequested = false
        var worker: Job? = null
    }

    private sealed interface SyncStep {
        data object Load : SyncStep
        data class Post(val ids: List<String>) : SyncStep
    }

    private val lock = Any()
    private val books = HashMap<SessionKey, SessionBook>()
    private var nextOpeningId = 1L
    private var current: ConversationToken? = null
    private var active = false

    fun open(session: SessionKey, isActive: Boolean): ConversationToken = synchronized(lock) {
        val token = ConversationToken(session, nextOpeningId++)
        current = token
        active = isActive
        val book = books.getOrPut(session) { SessionBook(clock()) }
        if (!book.localOnly) {
            book.needsLoad = true
        }
        scheduleSyncLocked(session, book)
        token
    }

    fun setActive(token: ConversationToken, isActive: Boolean) = synchronized(lock) {
        if (current != token || active == isActive) return
        active = isActive
        val book = books[token.session] ?: return
        scheduleSyncLocked(token.session, book)
    }

    fun close(token: ConversationToken) = synchronized(lock) {
        if (current != token) return
        current = null
        active = false
    }

    /** Retains newly read IDs immediately and triggers background sync (or retry of unsent IDs). */
    fun markRead(token: ConversationToken, targets: List<QuestionReadTarget>) = synchronized(lock) {
        if (current != token || !active || targets.isEmpty()) return
        val book = books[token.session] ?: return
        for (target in targets) {
            val id = QuestionReadVisibility.normalizeId(target.inputId) ?: continue
            val since = book.since
            if (since != null && target.answeredAt != null && target.answeredAt.isBefore(since)) continue
            if (book.read.add(id) && !book.localOnly) {
                book.pending[id] = target.answeredAt
            }
        }
        scheduleSyncLocked(token.session, book)
    }

    fun snapshot(session: SessionKey): BookSnapshot? = synchronized(lock) {
        val book = books[session] ?: return null
        BookSnapshot(
            since = book.since,
            ids = book.read.toSet(),
            pendingCount = book.pending.size,
            localOnly = book.localOnly,
            loaded = book.loaded,
        )
    }

    /** Awaits any currently running background worker for [session] (deterministic test synchronization). */
    suspend fun awaitIdle(session: SessionKey) {
        while (true) {
            val job = synchronized(lock) { books[session]?.worker } ?: return
            job.join()
        }
    }

    private fun scheduleSyncLocked(session: SessionKey, book: SessionBook) {
        if (current?.session != session || !active || book.localOnly) return
        if (!book.needsLoad && book.pending.isEmpty()) return
        book.workRequested = true
        if (book.worker?.isActive == true) return
        book.worker = scope.launch { sync(session, book) }
    }

    private suspend fun sync(session: SessionKey, book: SessionBook) {
        while (true) {
            val step = synchronized(lock) {
                if (current?.session != session || !active || book.localOnly) {
                    book.worker = null
                    return
                }
                book.workRequested = false
                when {
                    book.needsLoad -> {
                        book.needsLoad = false
                        SyncStep.Load
                    }
                    book.pending.isNotEmpty() -> {
                        SyncStep.Post(book.pending.keys.take(QuestionReadVisibility.BATCH_LIMIT))
                    }
                    else -> {
                        book.worker = null
                        return
                    }
                }
            }
            when (step) {
                SyncStep.Load -> {
                    try {
                        when (val result = transport.load(session)) {
                            is QuestionReadsResult.Ok -> {
                                val parsedSince = result.value.since?.let { raw ->
                                    parseTime(raw) ?: runCatching { Instant.parse(raw) }.getOrNull()
                                }
                                val normalizedIds = result.value.ids.mapNotNull(QuestionReadVisibility::normalizeId)
                                synchronized(lock) {
                                    if (parsedSince != null) book.since = parsedSince
                                    book.read.addAll(normalizedIds)
                                    normalizedIds.forEach { book.pending.remove(it) }
                                    val since = book.since
                                    if (since != null) {
                                        val iter = book.pending.entries.iterator()
                                        while (iter.hasNext()) {
                                            val entry = iter.next()
                                            val answeredAt = entry.value
                                            if (answeredAt != null && answeredAt.isBefore(since)) {
                                                iter.remove()
                                            }
                                        }
                                    }
                                    book.loaded = true
                                }
                            }
                            QuestionReadsResult.Unsupported -> {
                                synchronized(lock) {
                                    book.localOnly = true
                                    book.loaded = true
                                    if (book.since == null) book.since = book.openedAt
                                    book.pending.clear()
                                    book.worker = null
                                }
                                return
                            }
                        }
                    } catch (cancelled: CancellationException) {
                        synchronized(lock) {
                            book.needsLoad = true
                            book.worker = null
                        }
                        throw cancelled
                    } catch (_: Exception) {
                        val shouldRetry = synchronized(lock) {
                            book.needsLoad = true
                            if (!book.workRequested) {
                                book.worker = null
                                false
                            } else {
                                true
                            }
                        }
                        if (!shouldRetry) return
                    }
                }
                is SyncStep.Post -> {
                    try {
                        when (transport.post(session, step.ids)) {
                            is QuestionReadsResult.Ok -> {
                                synchronized(lock) {
                                    step.ids.forEach { book.pending.remove(it) }
                                }
                            }
                            QuestionReadsResult.Unsupported -> {
                                synchronized(lock) {
                                    book.localOnly = true
                                    book.loaded = true
                                    if (book.since == null) book.since = book.openedAt
                                    book.pending.clear()
                                    book.worker = null
                                }
                                return
                            }
                        }
                    } catch (cancelled: CancellationException) {
                        synchronized(lock) {
                            book.worker = null
                        }
                        throw cancelled
                    } catch (_: Exception) {
                        val shouldRetry = synchronized(lock) {
                            if (!book.workRequested) {
                                book.worker = null
                                false
                            } else {
                                true
                            }
                        }
                        if (!shouldRetry) return
                    }
                }
            }
        }
    }
}
