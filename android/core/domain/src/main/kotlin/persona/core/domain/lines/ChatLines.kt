package persona.core.domain.lines

import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.contentOrNull
import persona.core.contracts.AgentState
import persona.core.contracts.Interaction
import persona.core.contracts.Item
import persona.core.contracts.JsonCodec
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.canonicalMcpToolName
import persona.core.contracts.generated.AgentPhase
import persona.core.contracts.generated.ReasonHostUnknown
import persona.core.contracts.stripToolResultTimestampHeaders
import persona.core.domain.WithdrawnMessages
import persona.core.domain.injectedOf
import persona.core.domain.isOwnMessage
import persona.core.domain.isPersonaTool
import java.time.Instant

/** Pure transcript folding, in reading order. Live state is supplied by the session owner. */
fun chatLines(items: List<LineItem>, options: LineOptions = LineOptions()): ChatSnapshot {
    val source = lineSource(items, options)
    val blocks = lineBlocks(source)
    val live = liveTurnId(blocks, options)
    val waiting = waitingTurnId(blocks, options)
    val builder = LineBuilder(live, waiting, options)
    return chatSnapshot(source, blocks, blocks.flatMap(builder::lines), live, options)
}

/** The items [chatLines] draws, in reading order; a frozen window's up to the item it froze at. */
internal fun lineSource(items: List<LineItem>, options: LineOptions): List<LineItem> {
    val frozen = options.frozen
    return withoutWithdrawnLines(withoutViewFeedback(items)).sortedWith(itemOrder).let { ordered ->
        if (frozen == null) ordered else ordered.takeWhile {
            positionCompare(it.seq, it.part, frozen.seq, frozen.part) <= 0
        }
    }
}

/**
 * What spans the whole chat, from its blocks and their lines: [chatLines]' and [ChatLinesMemo]'s, which keeps the lines
 * of unchanged turns.
 */
internal fun chatSnapshot(
    source: List<LineItem>, blocks: List<Block>, blockLines: List<ChatLine>, live: String?, options: LineOptions,
): ChatSnapshot {
    // Working with nothing of this turn yet (the last block is a recap): the work line still shows, as on the web.
    val lines = if (live == null && options.live && options.frozen == null && options.liveTurnId == null)
        blockLines + ChatLine.Work(LiveWorkId, emptyList(), true, null, null, workOpen(LiveWorkId, options))
    else blockLines
    // As iOS does: API errors become cards and recaps in a row one line, before open work lines unfold.
    return ChatSnapshot(LineBuilder(live, waitingTurnId(blocks, options), options).unfold(foldRecaps(foldApiErrors(lines))), blocks.turns(),
        TaskIndex.build(source), options.pendingInteractionIds?.let(::ChatFooter), live)
}

/**
 * [chatLines]' turns alone, built by the same code: for callers that need where turns begin (the items cache keeps the
 * last two) and not the lines drawn from them, the task index or the folds.
 */
fun chatTurns(items: List<LineItem>): List<ChatTurn> = lineBlocks(withoutWithdrawnLines(withoutViewFeedback(items)).sortedWith(itemOrder)).turns()

/**
 * Drops messages Claude Code took back before answering (`Item.withdrawn`, #24231, #24370), including any user
 * image items sharing the same `#` entry prefix. The items stay in the store for history/tracking, but never draw
 * as sent bubbles or start a turn.
 */
internal fun withoutWithdrawnLines(items: List<LineItem>): List<LineItem> {
    if (items.none { it.item.withdrawn }) return items
    val hidden = WithdrawnMessages.hiddenItemIds(items.map { it.item })
    return if (hidden.isEmpty()) items else items.filterNot { it.id in hidden }
}

private val viewFeedbackRe = Regex("""<persona-view-errors\b[^>]*>[\s\S]*?</persona-view-errors>\s*""")

/**
 * The node's `<persona-view-errors>` feedback after the assistant's snapshot (its last rich views failed their check) is
 * for the model, not the user's words: an older hub (#4315) gave it as a user item of its own, the line's block before
 * the message, or at the start of the message, and the bubble showed its raw tags. Taken out of user text; an item
 * left with nothing goes.
 */
fun withoutViewFeedback(items: List<LineItem>): List<LineItem> {
    fun carries(it: LineItem) = it.item.role == "user" && it.kind == "text" && it.item.text?.contains("<persona-view-errors") == true
    if (items.none(::carries)) return items
    return items.mapNotNull { line ->
        if (!carries(line)) return@mapNotNull line
        val left = viewFeedbackRe.replace(line.item.text.orEmpty(), "")
        if (left.isBlank()) null else line.copy(item = line.item.copy(text = left))
    }
}

private fun lineBlocks(source: List<LineItem>): List<Block> = buildBlocks(buildLineRows(foldCompactions(source)))

internal fun List<Block>.turns(): List<ChatTurn> = filterIsInstance<Block.Turn>().map { it.turn }

/** Running and historical work lines start collapsed; their owner supplies explicit persisted choices. */
fun workOpen(id: String, options: LineOptions): Boolean = id in options.openWork

/** A session status in which the last turn is still running: working, or blocked on you (iOS `isActive`). */
fun isLiveStatus(status: String?): Boolean = status == "working" || status == "blocked"

/**
 * Whether [Session]'s live runtime state is unknown (web `activityOf(session) === "unknown"`, #17708):
 * - when [Session.view] is present: an unrecognized [AgentPhase.Unknown], or [ReasonHostUnknown] (when not actively
 *   [AgentPhase.Working] or [AgentPhase.NeedsYou]);
 * - otherwise (older hub without `view`): [Session.agentState] == [AgentState.Unknown] (covers `state == "unknown"`
 *   and legacy `status == "unknown"` when `state` is omitted).
 */
fun Session.isStatusUnknown(): Boolean {
    val v = view
    if (v != null) {
        if (v.phase is AgentPhase.Unknown) return true
        if (v.phase == AgentPhase.Working || v.phase == AgentPhase.NeedsYou) return false
        return v.reason is ReasonHostUnknown
    }
    return agentState == AgentState.Unknown
}

/**
 * Whether a chat's session state is unknown for empty-response suppression (web `stateUnknown`, #17708):
 * a null session (metadata not yet loaded) counts as unknown; an explicit turn, host, or start failure settles the turn.
 */
fun isChatStatusUnknown(session: Session?): Boolean {
    if (session == null) return true
    val hasTurnFailure = !session.turnError.isNullOrBlank() ||
        !session.failureReason.isNullOrBlank() ||
        !session.startError.isNullOrBlank()
    return !hasTurnFailure && session.isStatusUnknown()
}

/**
 * Pure derivation of [EmptyResponseGuards] from session metadata, transcript readiness, and pending interactions for
 * [sessionKey] (web #16304, #16368, #17298, #17708).
 */
fun emptyResponseGuards(
    session: Session?,
    sessionKey: SessionKey,
    pendingInteractions: List<Interaction>,
    verified: Boolean,
    loading: Boolean,
    hasError: Boolean,
    streaming: Boolean = false,
): EmptyResponseGuards = EmptyResponseGuards(
    stale = !verified || loading || hasError,
    needsYou = session?.status == "blocked" ||
        session?.agentState == AgentState.NeedsYou ||
        session?.view?.phase == AgentPhase.NeedsYou ||
        (session?.pendingInteractions ?: 0) > 0 ||
        pendingInteractions.any { it.sessionKey == sessionKey },
    statusUnknown = isChatStatusUnknown(session),
    compacting = session?.compaction?.running == true,
    streaming = streaming,
)

/** The id of the work line drawn while the agent works and no turn of its own is in the transcript yet. */
const val LiveWorkId = "w-live"

/**
 * The running turn. A frozen window and an explicit id keep the turn they name; otherwise, while the agent is at work,
 * the last block is the running turn if it is one (iOS `liveTurnID`, the web's `chatLines`). Guessing it from the last
 * user message misses a turn that took a queued message in (its id is its first message's), one a notice or a wake
 * opened, and a recap at the end.
 */
internal fun liveTurnId(blocks: List<Block>, options: LineOptions): String? = when {
    options.frozen != null -> options.frozen.liveTurnId
    options.liveTurnId != null -> options.liveTurnId
    options.live -> (blocks.lastOrNull() as? Block.Turn)?.turn?.id
    else -> null
}

/**
 * The latest turn when it is waiting on the user, in unknown runtime state, compacting, or streaming: suppresses
 * [ChatLine.EmptyResponse] on the latest turn only while keeping `live = false` and leaving earlier turns untouched.
 */
internal fun waitingTurnId(blocks: List<Block>, options: LineOptions): String? =
    if (options.needsYou || options.statusUnknown || options.compacting || options.streaming)
        (blocks.lastOrNull() as? Block.Turn)?.turn?.id
    else null

/** Canonical transcript interrupt notice markers in en/zh/ja (web `isInterruptNotice`). */
internal fun isInterruptNoticeText(text: String?): Boolean {
    val value = text.orEmpty()
    return value == "Interrupted" || value.contains("中断") // i18n-ignore: canonical transcript interrupt markers
}

internal fun buildLineRows(items: List<LineItem>): List<ChatRow> {
    val taskCalls = TaskIndex.build(items).calls
    fun resultCall(item: LineItem): String? = when {
        item.kind == "tool_result" -> item.item.toolUseId ?: taskCalls[item.id]
        item.kind == "notice" && item.task?.kind == "agent" -> taskCalls[item.id]
        else -> null
    }
    val results = items.mapNotNull { item -> resultCall(item)?.let { it to item } }
        .groupBy({ it.first }, { it.second })
    val images = items.filter { it.kind == "image" && it.item.toolUseId != null && it.item.image != null }
        .groupBy { it.item.toolUseId }
    val rows = mutableListOf<ChatRow>()
    val run = mutableListOf<WorkItem>()
    val thoughts = mutableListOf<LineItem>()
    fun flushThoughts(asRows: Boolean) {
        if (asRows) rows += thoughts.map { ChatRow("thinking", it) }
        else run += thoughts.map { WorkItem.Thought(it) }
        thoughts.clear()
    }
    fun flushRun() {
        if (run.isNotEmpty()) rows += ChatRow("tools", steps = run.toList())
        run.clear()
    }
    for (it in items) {
        when (it.kind) {
            "tool_use" -> {
                flushThoughts(run.isEmpty())
                val callId = it.item.toolUseId
                val reports = results[callId].orEmpty()
                run += WorkItem.Tool(ToolCall(it, reports.lastOrNull(), images[callId].orEmpty(), reports))
            }
            "thinking" -> thoughts += it
            "fold" -> {
                flushThoughts(run.isEmpty())
                run += WorkItem.Folded(it)
            }
            "tool_result" -> if (it.task?.kind == "agent" && it.item.wake == true) {
                // A subagent's report that woke the idle agent: drawn under its call, and where the next turn starts.
                flushThoughts(run.isEmpty())
                flushRun()
                rows += ChatRow(WakeRow, it)
            }
            else -> {
                if (resultCall(it) != null || (it.kind == "image" && it.item.toolUseId != null)) continue
                flushThoughts(run.isEmpty())
                flushRun()
                val type = when (it.kind) {
                    "text" -> if (it.item.role == "user") "user" else "reply"
                    "notice", "recap", "image" -> it.kind
                    else -> continue
                }
                rows += ChatRow(type, it)
            }
        }
    }
    flushThoughts(run.isEmpty())
    flushRun()
    return rows
}

/** A subagent's report that woke the idle agent (a `tool_result` with `wake`): it opens a turn and draws no line. */
internal const val WakeRow = "wake"

/** What woke the idle agent (docs/protocol/protocol.md `wake`): a background task's notice or a subagent's report. */
private val ChatRow.isWake get() = (type == "notice" || type == WakeRow) && item?.item?.wake == true

internal sealed interface Block {
    data class Row(val row: ChatRow) : Block
    data class Turn(val turn: ChatTurn, val nextOpening: LineItem?) : Block
}

private class RawTurn(val id: String) {
    val users = mutableListOf<ChatRow>()
    val process = mutableListOf<ChatRow>()
    val trailing = mutableListOf<ChatRow>()
    val wakes = mutableListOf<LineItem>()
    val ordered = mutableListOf<ChatRow>()

    fun finish(): ChatTurn {
        val order = ordered.toList()
        var work = process.toList()
        var afterWake = emptyList<ChatRow>()
        var tail = emptyList<ChatRow>()
        if (wakes.isNotEmpty()) {
            // A woken turn opens with its wake: what the wake led to, and what came after the turn's last words.
            // Both stay in ordered/process, where the lines are drawn from.
            afterWake = order.filterNot { it.isUserInput }
            val lastReply = order.indexOfLast { it.type == "reply" && !it.item?.text.isNullOrBlank() }
            if (lastReply >= 0) tail = order.drop(lastReply + 1).filterNot { it.isUserInput }
        }
        val steps = work
        val answerIndex = work.indexOfLast { it.type == "reply" && !it.item?.text.isNullOrBlank() }
        val answer = work.getOrNull(answerIndex)
        work = work.filterIndexed { i, _ -> i != answerIndex }
        return ChatTurn(id, users.toList(), work, answer, trailing.toList(), wakes.toList(), afterWake, tail, order,
            (users + steps).firstNotNullOfOrNull { it.start },
            (steps + trailing).asReversed().firstNotNullOfOrNull { it.end })
    }
}

internal fun buildBlocks(rows: List<ChatRow>): List<Block> {
    val blocks = mutableListOf<Block>()
    var current: RawTurn? = null
    fun close(nextOpening: LineItem? = null) {
        val raw = current ?: return
        blocks += Block.Turn(raw.finish(), nextOpening)
        current = null
    }
    // A background task woke the idle agent: the turn before it was over, and the last words of that turn stay its
    // answer. The work it woke is a turn of its own that opens with the notice, where a message would be (#9140: kept
    // in the turn before it, each woken turn's last words took the answer's place and the real answer folded into the
    // work). After a recap it follows the recap.
    fun wake(row: ChatRow) {
        close(row.item)
        current = RawTurn(row.id).also { it.wakes += row.item!!; it.process += row; it.ordered += row }
    }
    for (row in rows) {
        when (row.type) {
            "user" -> {
                if (row.item?.item?.queued != true || current == null) {
                    close(row.item)
                    current = RawTurn(row.id)
                }
                current!!.users += row
                current!!.ordered += row
            }
            "recap" -> {
                close(row.item)
                blocks += Block.Row(row)
            }
            WakeRow -> wake(row)
            "notice" -> {
                val item = row.item!!
                if (item.item.modelRefusal != null) {
                    // #2528: an upstream refusal (and the model Claude Code moved to) is a line of its own after the
                    // exchange, never folded into the work row where it would go unseen (web buildBlocks)
                    if (current == null) current = RawTurn(row.id)
                    current!!.trailing += row
                } else if (row.isWake) {
                    wake(row)
                } else if (row.isStandaloneCompaction || row.isCompactionCommand || item.item.modelSwitch != null) {
                    // A standalone compaction or silent model switch closes the exchange before it so any
                    // continuation starts its own exchange instead of swallowing the prior answer.
                    close(row.item)
                    blocks += Block.Row(row)
                } else if (current == null) {
                    current = RawTurn(row.id).also { it.process += row; it.ordered += row }
                } else if (item.task == null && isInterruptNoticeText(item.text)) {
                    current!!.trailing += row
                } else {
                    current!!.process += row
                    current!!.ordered += row
                }
            }
            else -> {
                if (current == null) current = RawTurn(row.exchangeId)
                current!!.process += row
                current!!.ordered += row
            }
        }
    }
    close()
    return blocks
}

private data class Segment(val user: ChatRow?, val rows: List<ChatRow>)
private fun segments(ordered: List<ChatRow>): List<Segment> {
    val out = mutableListOf<Segment>()
    var user: ChatRow? = null
    var rows = mutableListOf<ChatRow>()
    var started = false
    for (row in ordered) {
        if (row.type == "user") {
            if (started) out += Segment(user, rows)
            user = row
            rows = mutableListOf()
        } else rows += row
        started = true
    }
    if (started) out += Segment(user, rows)
    return out
}

private val ChatRow.isCompaction get() = type == "notice" && item?.compaction != null
private val ChatRow.isStandaloneCompaction get() = type == "notice" && item?.compaction?.isStandalone == true
private val ChatRow.isCompactionCommand get() = type == "notice" && item?.isCompactionCommand() == true

private fun ChatRow.hasItemAfter(stop: LineItem, nextOpening: LineItem?): Boolean {
    // Tool results stay attached to their call even when another turn has started.
    fun followsStop(item: LineItem) = itemOrder.compare(item, stop) > 0 &&
        (nextOpening == null || itemOrder.compare(item, nextOpening) < 0)
    return item?.let(::followsStop) ?: steps.any { step ->
        when (step) {
            is WorkItem.Tool -> followsStop(step.call.use) || step.call.results.any(::followsStop)
            is WorkItem.Folded -> followsStop(step.item)
            is WorkItem.Thought -> followsStop(step.item)
            is WorkItem.Narration -> followsStop(step.item)
        }
    }
}

private fun photos(rows: List<ChatRow>): List<LineItem> = rows.filter {
    it.type == "image" && it.isUserInput && it.item?.item?.image != null
}.map { it.item!! }

private fun workItems(rows: List<ChatRow>): List<WorkItem> = rows.flatMap {
    when (it.type) {
        "thinking" -> if (it.item?.text.isNullOrBlank()) emptyList() else listOf(WorkItem.Thought(it.item!!))
        "tools" -> it.steps
        "notice" -> listOf(WorkItem.Thought(it.item!!))
        "reply" -> listOf(WorkItem.Narration(it.item!!))
        else -> emptyList()
    }
}

private val compactCommandRe = Regex("^/compact(?:\\s|$)")
private val slashCommandRe = Regex("^/[a-zA-Z][\\w:-]*(?:\\s|$)")
private val loopCommandRe = Regex("^/loop(?:\\s|$)")

private fun isLoopTick(item: Item): Boolean = loopCommandRe.containsMatchIn(item.text.orEmpty().trim())

/**
 * Local slash commands (`/compact` with or without args, or another slash command answered only by non-error local
 * notices) never produce an assistant reply and must not be marked empty or offered for Retry (web #16368).
 */
private fun isLocalCommandTurn(item: Item, photos: List<LineItem>, steps: List<WorkItem>): Boolean {
    val text = item.text.orEmpty().trim()
    if (compactCommandRe.containsMatchIn(text)) return true
    return photos.isEmpty() && slashCommandRe.containsMatchIn(text) && steps.isNotEmpty() &&
        steps.all { step ->
            step is WorkItem.Thought && step.item.kind == "notice" &&
                step.item.task == null && step.item.item.wake != true &&
                ApiErrorInfo.parse(step.item.text) == null
        }
}

private fun supervisionToolName(rawName: String?): String? {
    val name = rawName?.let(::canonicalMcpToolName) ?: return null
    val bare = if (name.startsWith("mcp__") && isPersonaTool(name)) name.substringAfterLast("__") else name
    return bare.takeIf { it in setOf("notify_user", "ask_user", "supervision_finish", "task_review") }
}

private fun jsonStringField(obj: JsonObject?, key: String): String? =
    (obj?.get(key) as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull

/** True when the turn completed via a non-error `supervision_finish` with `visibility == "silent"` and no user promotion. */
private fun isCompletedSilentSupervision(ordered: List<ChatRow>, steps: List<WorkItem>): Boolean {
    val promoted = ordered.any { row ->
        val item = row.item?.item ?: return@any false
        item.supervisionUser == true || item.fold?.supervisionUser == true ||
            (injectedOf(item)?.let { it.state == "supervise" && it.level == "user" } == true)
    }
    if (promoted) return false
    var silent = false
    for (step in steps) {
        if (step !is WorkItem.Tool) continue
        val name = supervisionToolName(step.call.use.item.toolName) ?: continue
        val result = step.call.result?.item ?: continue
        if (result.isError == true) continue
        when (name) {
            "notify_user", "ask_user" -> return false
            "task_review" -> {
                val inputObj = step.call.use.item.toolInput as? JsonObject
                val verdict = jsonStringField(inputObj, "verdict")
                val userCheck = (inputObj?.get("user_check") as? JsonPrimitive)?.contentOrNull == "true"
                val internalAccepted = verdict == "accepted" && !userCheck && runCatching {
                    val obj = JsonCodec.parseToJsonElement(stripToolResultTimestampHeaders(result.text.orEmpty())) as? JsonObject
                    (obj?.get("background") as? JsonPrimitive)?.contentOrNull == "true"
                }.getOrDefault(false)
                if ((verdict == "accepted" || verdict == "needs_user") && !internalAccepted) return false
            }
            "supervision_finish" -> {
                val visibility = runCatching {
                    val obj = JsonCodec.parseToJsonElement(stripToolResultTimestampHeaders(result.text.orEmpty())) as? JsonObject
                    jsonStringField(obj, "visibility")
                }.getOrNull()
                if (visibility == "user") return false
                if (visibility == "silent") silent = true
            }
        }
    }
    return silent
}

private fun hasNonTextAssistantOutput(segRows: List<ChatRow>, steps: List<WorkItem>, turnOrdered: List<ChatRow>): Boolean {
    if (segRows.any { (it.type == "image" && it.item?.item?.role == "assistant") || it.type == "visualization" || it.item?.kind == "visualization" }) {
        return true
    }
    val hasPendingSilentFinish = steps.any { step ->
        step is WorkItem.Tool && step.call.result == null &&
            supervisionToolName(step.call.use.item.toolName) == "supervision_finish" &&
            jsonStringField(step.call.use.item.toolInput as? JsonObject, "visibility") == "silent"
    }
    return hasPendingSilentFinish || isCompletedSilentSupervision(turnOrdered, steps)
}

internal class LineBuilder(val liveId: String?, val waitingId: String? = null, val options: LineOptions) {
    fun unfold(lines: List<ChatLine>): List<ChatLine> = lines.flatMap { line ->
        if (line is ChatLine.Work && line.open && line.steps.isNotEmpty()) {
            listOf(line) + line.steps.mapIndexed { i, step -> ChatLine.Step(line.id, step, i == 0) } +
                ChatLine.End(line.id, line.steps.sumOf {
                    if (it is WorkItem.Folded) it.item.fold?.let { f -> f.tools + f.thoughts } ?: 1 else 1
                })
        } else listOf(line)
    }

    fun lines(block: Block): List<ChatLine> = when (block) {
        is Block.Row -> listOf(ChatLine.Row(block.row))
        is Block.Turn -> turnLines(block.turn, block.nextOpening)
    }

    private fun turnLines(turn: ChatTurn, nextOpening: LineItem?): List<ChatLine> = buildList {
        var ordered = turn.ordered
        // Work a background task woke the agent for opens with that notice, where a message would be (a subagent's
        // report that woke it is drawn under its call, so that one opens with the work).
        val woke = ordered.firstOrNull()?.takeIf { it.isWake }
        if (woke != null) {
            if (woke.type == "notice") add(ChatLine.Row(woke))
            ordered = ordered.drop(1)
        }
        val wokeAt = woke?.start
        // Woken and at work with nothing of it here yet: its work line.
        val segments = segments(ordered).ifEmpty {
            if (woke != null && turn.id == liveId) listOf(Segment(null, emptyList())) else emptyList()
        }
        for ((k, seg) in segments.withIndex()) {
            // The work a wake opened is known by the wake: its line keeps its id from before its first step.
            val opening = if (k == 0 && seg.user == null) woke?.id else null
            val isLastSegment = k == segments.lastIndex
            val live = turn.id == liveId && isLastSegment
            val waiting = turn.id == waitingId && isLastSegment
            val photos = photos(seg.rows)
            if (photos.isNotEmpty()) add(ChatLine.UserImages(photos))
            seg.user?.let { add(ChatLine.Row(it)) }
            val last = seg.rows.indexOfLast { it.type == "reply" && !it.item?.text.isNullOrBlank() }
            val id = "w-" + (seg.user?.id ?: opening ?: seg.rows.firstOrNull()?.exchangeId ?: turn.id)
            val open = workOpen(id, options)
            val laterWork = open && last >= 0 && seg.rows.subList(last + 1, seg.rows.size).any {
                when (it.type) {
                    "tools" -> !options.collaborationRoles || it.steps.any { step ->
                        step !is WorkItem.Tool || !CollaborationCalls.standalone(step.call)
                    }
                    "notice" -> !it.isCompaction
                    "thinking" -> !it.item?.text.isNullOrBlank()
                    else -> false
                }
            }
            val stop = if (laterWork && !live && isLastSegment) {
                turn.trailing.lastOrNull { it.item?.task == null && isInterruptNoticeText(it.item?.text) }?.item
            } else null
            val interrupted = stop != null && seg.rows.none { it.hasItemAfter(stop, nextOpening) }
            // An open timeline keeps narration at its original step when later work followed it.
            val tail = if (laterWork && (live || interrupted)) -1 else last
            // A compaction after the answer (idle, a /compact of its own) is a divider after it, not a step hidden in
            // the turn's work line.
            val after = if (last < 0) emptySet() else
                seg.rows.indices.filter { it > last && seg.rows[it].isCompaction }.toSet()
            val rows = seg.rows.filterIndexed { i, _ -> i != tail && i !in after }
            val steps = workItems(rows)
            val roles = if (!options.collaborationRoles) emptyMap() else buildMap {
                for (step in steps.filterIsInstance<WorkItem.Tool>()) {
                    if (!CollaborationCalls.standalone(step.call)) continue
                    val row = ChatLine.Collaboration(step.call, CollaborationCalls.role(step.call).orEmpty(), live, open = false)
                    put(step.id, row.copy(open = workOpen(row.id, options)))
                }
            }
            val ordinary = if (roles.isEmpty()) steps else steps.filterNot { it.id in roles }
            val compactionsOnly = !live && ordinary.isNotEmpty() &&
                ordinary.all { it is WorkItem.Thought && it.item.compaction != null }
            if (compactionsOnly && roles.isEmpty()) {
                // Only compactions: dividers across the chat, no work line to open.
                addAll(rows.filter { it.isCompaction }.map { ChatLine.Row(it) })
            } else {
                val work = if (ordinary.isNotEmpty() || (steps.isEmpty() && live)) {
                    ChatLine.Work(id, ordinary, live, seg.user?.start ?: (if (k == 0) wokeAt else null) ?:
                        seg.rows.firstOrNull()?.start ?: turn.start, seg.rows.lastOrNull()?.end, open)
                } else null
                if (roles.isEmpty()) {
                    work?.let(::add)
                } else {
                    // Keep the role rows in order around the first ordinary step of the single work summary.
                    var summary = work
                    for (step in steps) {
                        val role = roles[step.id]
                        when {
                            role != null -> add(role)
                            compactionsOnly -> rows.firstOrNull { it.id == step.id }?.let { add(ChatLine.Row(it)) }
                            else -> {
                                summary?.let(::add)
                                summary = null
                            }
                        }
                    }
                }
            }
            // Between the work and the answer: what the work looked at.
            ViewedImages.of(ordinary).takeIf { it.isNotEmpty() }?.let { add(ChatLine.Viewed("vi-" + id.removePrefix("w-"), it)) }
            // Final text and the collapsed preview share the same slot.
            seg.rows.getOrNull(tail)?.let { add(ChatLine.Row(it, contentKey = "$id/latest-text")) }
            // Then what it sent to Lark (a BotMux session), after the turn's last words (web SegmentView).
            val botmux = botmuxReplies(steps)
            if (botmux.isNotEmpty()) add(ChatLine.BotmuxReplies("bm-" + id.removePrefix("w-"), botmux))
            val userItem = seg.user?.item
            if (isLastSegment &&
                userItem != null &&
                !live &&
                !waiting &&
                !options.stale &&
                last < 0 &&
                turn.trailing.isEmpty() &&
                isOwnMessage(userItem.item) &&
                userItem.item.queued != true &&
                !isLoopTick(userItem.item) &&
                !isLocalCommandTurn(userItem.item, photos, steps) &&
                botmux.isEmpty() &&
                roles.isEmpty() &&
                !hasNonTextAssistantOutput(seg.rows, steps, turn.ordered)
            ) {
                add(ChatLine.EmptyResponse("empty-" + userItem.id, userItem))
            }
            addAll(after.sorted().map { ChatLine.Row(seg.rows[it]) })
        }
        addAll(turn.trailing.map { ChatLine.Row(it) })
    }
}

/** Synchronous state operations make each result a complete snapshot, including late tool results. */
class LineStore {
    var items: List<LineItem> = emptyList()
        private set

    fun merge(page: List<LineItem>) {
        val folds = page.filter { f -> f.kind == "fold" && items.none { it.id == f.id && it.fold == f.fold } }
        val retained = items.filterNot { it.isWork && folds.any { fold -> fold.covers(it) } }
        val merged = LinkedHashMap<String, LineItem>(retained.size + page.size)
        for (item in retained) merged[item.id] = item
        for (item in page) merged[item.id] = item
        items = merged.values.sortedWith(itemOrder)
    }

    fun replace(page: List<LineItem>) {
        items = page.distinctBy { it.id }.sortedWith(itemOrder)
    }

    fun unfold(foldId: String, page: List<LineItem>) {
        if (items.none { it.id == foldId }) return
        items = items.filterNot { it.id == foldId }
        merge(page.filterNot { it.kind == "fold" })
    }

    fun snapshot(options: LineOptions = LineOptions()): ChatSnapshot = chatLines(items, options)
}
