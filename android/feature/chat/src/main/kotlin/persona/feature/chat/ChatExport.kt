package persona.feature.chat

import android.content.Context
import android.content.res.Resources
import android.graphics.Bitmap
import persona.core.contracts.Item
import persona.core.contracts.Machine
import persona.core.contracts.MessageSource
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.parseTime
import persona.core.designsystem.AgentMarkSpec
import persona.core.designsystem.agentMark
import persona.core.domain.WithdrawnMessages
import persona.core.domain.injectedOf
import persona.core.domain.lines.ChatRow
import persona.core.domain.lines.ChatTurn
import persona.core.domain.lines.LineItem
import persona.core.domain.lines.WorkItem
import persona.core.domain.lines.chatTurns
import persona.core.domain.sourceOf
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle
import java.util.Locale
import kotlin.math.max
import kotlin.math.min

/**
 * Pure domain and presentation rules for selecting messages from the long-press menu, Include questions,
 * copying picked messages as plain text, and paginating phone-width exported images (#9470; aligned with
 * iOS `ChatExport.swift` and Web `lib/pick-export.ts`).
 */

/** One resolved message ready for plain-text Copy or image export. */
internal data class ExportMessage(
    val id: String,
    val role: ForwardMessage.Role,
    /** Who wrote it: localized "Me" for user messages, else the speaker name ("Persona", "Claude", relay source). */
    val author: String,
    val text: String,
    val time: Instant? = null,
    val photos: List<String> = emptyList(),
    val mark: AgentMarkSpec? = null,
    val hasImages: Boolean = photos.isNotEmpty(),
) {
    val isUser: Boolean get() = role == ForwardMessage.Role.User
}

/** Local client-only preferences for multi-select and image export (no hub API or Settings rows). */
internal interface ChatExportPreferences {
    fun includeQuestions(): Boolean
    fun setIncludeQuestions(enabled: Boolean)
    fun showHeading(): Boolean
    fun setShowHeading(enabled: Boolean)
}

internal class SharedPreferencesChatExportPreferences(context: Context) : ChatExportPreferences {
    private val prefs = context.applicationContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)

    override fun includeQuestions(): Boolean = prefs.getBoolean(KEY_INCLUDE_QUESTIONS, true)

    override fun setIncludeQuestions(enabled: Boolean) {
        prefs.edit().putBoolean(KEY_INCLUDE_QUESTIONS, enabled).apply()
    }

    override fun showHeading(): Boolean = prefs.getBoolean(KEY_SHOW_HEADING, true)

    override fun setShowHeading(enabled: Boolean) {
        prefs.edit().putBoolean(KEY_SHOW_HEADING, enabled).apply()
    }

    companion object {
        private const val PREFS_NAME = "persona_chat_export"
        internal const val KEY_INCLUDE_QUESTIONS = "pick_include_questions"
        internal const val KEY_SHOW_HEADING = "export_show_heading"
    }
}

internal class InMemoryChatExportPreferences(
    private var include: Boolean = true,
    private var heading: Boolean = true,
) : ChatExportPreferences {
    override fun includeQuestions(): Boolean = include
    override fun setIncludeQuestions(enabled: Boolean) { include = enabled }
    override fun showHeading(): Boolean = heading
    override fun setShowHeading(enabled: Boolean) { heading = enabled }
}

private val forwardableContextKinds = setOf(ChatLinkContext.QUOTE, "context", "edit", ForwardMessage.KIND)

/** Whether [target] carries real text, photo tags, attachments, or forwardable contexts and can enter multi-select. */
internal fun canPickTarget(target: MessageTarget?): Boolean {
    if (target == null || target.pending != null) return false
    if (target.text.isNotBlank()) return true
    if (target.raw.isBlank()) return false
    val model = messageModel(target.raw, target.from, user = target.user)
    return model.plain.isNotBlank() ||
        model.images.isNotEmpty() ||
        model.attached.isNotEmpty() ||
        model.contexts.any { it.kind in forwardableContextKinds }
}

/** Accessible one-line summary read by TalkBack for a pickable message row (up to 200 characters). */
internal fun pickAccessibilityLabel(target: MessageTarget, resources: Resources): String {
    val shown = if (target.user || target.from != null) {
        messageModel(target.raw, target.from, user = target.user).plain.ifBlank { target.text }
    } else {
        target.text
    }
    val collapsed = shown.trim().replace(Regex("\\s+"), " ")
    if (collapsed.isEmpty()) {
        return if (target.hasImages) resources.getString(R.string.chat_export_image_placeholder) else ""
    }
    return if (collapsed.length > 200) collapsed.take(200) + "…" else collapsed
}

/** Resolves a [MessageTarget] directly from a transcript [Item] (for off-screen brought questions or Select all). */
internal fun messageTargetOf(
    item: Item,
    textUpdates: Map<String, ChatTextUpdate> = emptyMap(),
    canonicalIds: Map<String, String> = emptyMap(),
    resources: Resources? = null,
): MessageTarget? {
    if (item.withdrawn) return null
    val raw = textUpdates[item.id]?.text ?: item.text.orEmpty().let { if (item.fullSize != null) cutText(it) else it }
    val canonicalId = canonicalIds[item.id] ?: item.id
    val cut = canonicalId.takeIf { item.fullSize != null && textUpdates[item.id] == null }
    if (item.role == "user") {
        if (item.wake == true) return null
        val source = sourceOf(item)
        val injected = item.injected ?: injectedOf(item)
        if (source == null && injected != null) return null
        if (raw.trimStart().startsWith("/loop")) return null
        if (item.kind != "text") return null
        val isRelayed = source != null
        val model = messageModel(raw, item.from, user = !isRelayed)
        val plain = model.plain
        val hasImages = model.images.isNotEmpty()
        val hasForwardableContext = model.contexts.any { it.kind in forwardableContextKinds }
        if (plain.isBlank() && !hasImages && model.attached.isEmpty() && !hasForwardableContext) return null
        val fromLabel = when {
            source != null -> sourceFallbackTitle(source, resources)
            !item.from.isNullOrBlank() -> item.from
            else -> (model.parts.singleOrNull() as? MessagePart.Source)?.name?.takeIf(String::isNotBlank)
        }
        return MessageTarget(
            id = item.id,
            text = plain,
            user = !isRelayed && fromLabel == null,
            editText = model.editText(),
            time = item.ts,
            raw = raw,
            from = fromLabel,
            cut = cut,
            starItem = item,
            hasImages = hasImages,
            imageOnly = hasImages && plain.isBlank() && model.attached.isEmpty() && model.contexts.isEmpty(),
            canonicalId = canonicalId,
        )
    }
    if (item.role == "assistant" && item.kind == "text") {
        val model = messageModel(raw, item.from, user = false)
        if (model.plain.isBlank() && cut == null) return null
        val fromLabel = item.from?.takeIf(String::isNotBlank)
            ?: (model.parts.singleOrNull() as? MessagePart.Source)?.name?.takeIf(String::isNotBlank)
        return MessageTarget(
            id = item.id,
            text = model.plain,
            user = false,
            editText = model.editText(),
            time = item.ts,
            raw = raw,
            from = fromLabel,
            cut = cut,
            starItem = item,
            canonicalId = canonicalId,
        )
    }
    return null
}

private fun sourceFallbackTitle(source: MessageSource, resources: Resources?): String {
    source.title?.takeIf { it.isNotBlank() && it != "Persona" }?.let { return it }
    if (resources == null) return source.kind
    return resources.getString(
        when (source.kind) {
            "conversation" -> R.string.chat_source_conversation
            "patrol" -> R.string.chat_source_patrol
            "followup" -> R.string.chat_source_followup
            "scheduled_task" -> R.string.chat_source_scheduled_task
            "supervision" -> R.string.chat_source_supervision
            "notice" -> R.string.chat_source_notice
            "extension" -> R.string.chat_source_extension
            "peer" -> R.string.chat_content_other_session
            else -> R.string.chat_source_unknown
        },
    )
}

/**
 * Include questions (#9470; iOS `PickQuestions`, Web `pickQuestions`):
 * maps every reply in a turn (final answer and interim replies) to the user questions of its turn,
 * plus any preceding unanswered turns' questions, in original chat order.
 * Withdrawn items, injected system lines, `/loop` ticks, and empty compaction-recovery items are excluded.
 */
internal object PickQuestions {
    fun map(turns: List<ChatTurn>, items: List<Item>): Map<String, List<String>> {
        val hidden = WithdrawnMessages.hiddenItemIds(items)
        val out = LinkedHashMap<String, List<String>>()
        var waiting = emptyList<String>()
        for (turn in turns) {
            val turnQuestions = turn.users.mapNotNull { row -> questionId(row, hidden) }
            val asked = (waiting + turnQuestions).distinct()
            val replies = buildList {
                collectReplyIds(turn.process, hidden, this)
                turn.answer?.let { collectReplyId(it, hidden, this) }
                collectReplyIds(turn.trailing, hidden, this)
                collectReplyIds(turn.afterWake, hidden, this)
                collectReplyIds(turn.tail, hidden, this)
            }.distinct()
            if (replies.isEmpty()) {
                waiting = asked
                continue
            }
            waiting = emptyList()
            if (asked.isEmpty()) continue
            for (replyId in replies) {
                out[replyId] = asked
            }
        }
        return out
    }

    /** Convenience builder directly from raw transcript [items]. */
    fun mapFromItems(items: List<Item>): Map<String, List<String>> =
        map(chatTurns(items.map(::LineItem)), items)

    /** Questions brought by [pickedIds] that are not already explicitly picked. */
    fun brought(pickedIds: Set<String>, questions: Map<String, List<String>>): Set<String> {
        val result = LinkedHashSet<String>()
        for (id in pickedIds) {
            for (q in questions[id].orEmpty()) {
                if (q !in pickedIds) result += q
            }
        }
        return result
    }

    /** Whether Include questions makes a difference for the current explicit selection. */
    fun offered(pickedIds: Set<String>, questions: Map<String, List<String>>): Boolean =
        brought(pickedIds, questions).isNotEmpty()

    /** Effective item IDs for Forward, Copy, and Export image. */
    fun effectiveIds(pickedIds: Set<String>, questions: Map<String, List<String>>, includeQuestions: Boolean): Set<String> =
        if (includeQuestions) pickedIds + brought(pickedIds, questions) else pickedIds

    /** All pickable targets in [timeline] in chat order, excluding withdrawn and unpickable items. */
    fun pickableTargets(
        timeline: List<Item>,
        textUpdates: Map<String, ChatTextUpdate> = emptyMap(),
        canonicalIds: Map<String, String> = emptyMap(),
        resources: Resources? = null,
    ): List<MessageTarget> {
        val hidden = WithdrawnMessages.hiddenItemIds(timeline)
        val seen = HashSet<String>()
        val out = mutableListOf<MessageTarget>()
        for (item in timeline) {
            if (item.id in hidden || !seen.add(item.id)) continue
            val target = messageTargetOf(item, textUpdates, canonicalIds, resources) ?: continue
            if (canPickTarget(target)) out += target
        }
        return out
    }

    /**
     * Resolves the ordered, deduplicated [MessageTarget]s for [picked] (plus brought questions when
     * [includeQuestions] is enabled), strictly preserving original chat order in [timeline].
     */
    fun orderedTargets(
        picked: Map<String, MessageTarget>,
        questions: Map<String, List<String>>,
        includeQuestions: Boolean,
        timeline: List<Item>,
        textUpdates: Map<String, ChatTextUpdate> = emptyMap(),
        canonicalIds: Map<String, String> = emptyMap(),
        resources: Resources? = null,
    ): List<MessageTarget> {
        val effective = effectiveIds(picked.keys, questions, includeQuestions)
        if (effective.isEmpty()) return emptyList()
        val hidden = WithdrawnMessages.hiddenItemIds(timeline)
        val seen = HashSet<String>()
        val ordered = mutableListOf<MessageTarget>()
        for (item in timeline) {
            if (item.id in hidden || item.id !in effective || !seen.add(item.id)) continue
            val resolved = picked[item.id] ?: messageTargetOf(item, textUpdates, canonicalIds, resources) ?: continue
            if (canPickTarget(resolved)) ordered += resolved
        }
        // Fallback for any explicitly picked target not present in the current timeline slice.
        for ((id, target) in picked) {
            if (id !in hidden && seen.add(id) && canPickTarget(target)) {
                ordered += target
            }
        }
        return ordered
    }

    private fun questionId(row: ChatRow, hidden: Set<String>): String? {
        val item = row.item?.item ?: return null
        if (item.id in hidden || item.withdrawn || item.wake == true) return null
        if (row.type != "user") return null
        val source = sourceOf(item)
        val injected = item.injected ?: injectedOf(item)
        if (source == null && injected != null) return null
        val raw = item.text.orEmpty()
        if (raw.trimStart().startsWith("/loop")) return null
        val model = messageModel(raw, item.from, user = source == null)
        val hasContent = model.plain.isNotBlank() ||
            model.images.isNotEmpty() ||
            model.attached.isNotEmpty() ||
            model.contexts.any { it.kind in forwardableContextKinds }
        return if (hasContent) item.id else null
    }

    private fun collectReplyIds(rows: List<ChatRow>, hidden: Set<String>, out: MutableList<String>) {
        for (row in rows) collectReplyId(row, hidden, out)
    }

    private fun collectReplyId(row: ChatRow, hidden: Set<String>, out: MutableList<String>) {
        if (row.type == "reply") {
            val item = row.item?.item
            if (item != null && item.id !in hidden && !item.withdrawn) out += item.id
        }
        for (step in row.steps) {
            if (step is WorkItem.Narration) {
                val item = step.item.item
                if (item.id !in hidden && !item.withdrawn) out += item.id
            }
        }
    }
}

/** Plain-text formatting for Copy in the multi-select bar (iOS `ExportText`, Web `copiedText`). */
internal object ExportText {
    private val excessBlankLines = Regex("\\n{3,}")

    /**
     * Cleans one message body for Copy or Export image, dropping compaction recovery and hub URL credentials.
     * Returns an empty string for caption-less photo messages so image export renders only the photos without
     * a duplicate placeholder bubble; [copy] and photo-load fallbacks supply `[Image]` where text is needed.
     */
    fun formatBody(
        raw: String,
        machine: String?,
        user: Boolean,
        resources: Resources,
        limit: Int = ForwardMessage.LIMIT,
    ): String {
        val rawBody = ForwardMessage.body(raw, machine, user, resources, limit = limit)
        return sanitizeMessageCopyOrShareText(rawBody)
            .replace("\r\n", "\n")
            .replace('\r', '\n')
            .replace(excessBlankLines, "\n\n")
            .trim()
    }

    /** Formats [messages] as `<author>:\n<body>` blocks separated by a blank line. */
    fun copy(messages: List<ExportMessage>, resources: Resources): String =
        messages.mapNotNull { message ->
            val body = message.text.trim().ifEmpty {
                if (message.hasImages) resources.getString(R.string.chat_export_image_placeholder) else ""
            }
            if (body.isEmpty()) return@mapNotNull null
            val heading = resources.getString(R.string.chat_export_copied_author, message.author)
            "$heading\n$body"
        }.joinToString("\n\n")
}

/** Builds an [ExportMessage] from a resolved [MessageTarget] and its full raw text. */
internal fun exportMessageOf(
    target: MessageTarget,
    raw: String,
    session: Session?,
    machine: Machine?,
    style: ChatRenderStyle,
    resources: Resources,
    personaName: String = "Persona",
): ExportMessage {
    val persona = style == ChatRenderStyle.Assistant || session?.assistant == true
    val role = when {
        target.from != null -> ForwardMessage.Role.Other
        target.user -> ForwardMessage.Role.User
        persona -> ForwardMessage.Role.Persona
        else -> ForwardMessage.Role.Agent
    }
    val author = when (role) {
        ForwardMessage.Role.User -> resources.getString(R.string.chat_forward_me)
        ForwardMessage.Role.Other -> target.from.orEmpty()
        ForwardMessage.Role.Persona -> personaName.ifBlank { "Persona" }
        ForwardMessage.Role.Agent -> session?.agentLabel?.takeIf(String::isNotBlank) ?: "Claude"
    }
    val model = if (role == ForwardMessage.Role.User) messageModel(raw, user = true) else null
    val photos = model?.images.orEmpty()
    val hasImages = target.hasImages || photos.isNotEmpty()
    val body = ExportText.formatBody(
        raw = raw,
        machine = if (persona) null else machine?.displayName,
        user = role == ForwardMessage.Role.User,
        resources = resources,
        limit = ForwardMessage.LIMIT,
    )
    return ExportMessage(
        id = target.id,
        role = role,
        author = author,
        text = body,
        time = parseTime(target.time),
        photos = photos,
        mark = if (role == ForwardMessage.Role.Agent) session?.agentMark else null,
        hasImages = hasImages,
    )
}

/** Builds the conversation title and speaker metadata for the export header. */
internal data class ExportHeaderMeta(
    val title: String,
    val agent: String,
)

internal fun exportHeaderMeta(
    session: Session?,
    style: ChatRenderStyle,
    forwarding: ChatForwarding?,
    personaName: String,
    fallbackTitle: String,
): ExportHeaderMeta {
    val persona = style == ChatRenderStyle.Assistant || session?.assistant == true
    val title = when {
        session == null -> fallbackTitle
        persona -> forwarding?.conversationTitle(session)?.takeIf(String::isNotBlank)
            ?: session.title.takeIf(String::isNotBlank)
            ?: fallbackTitle
        else -> session.displayTitle.takeIf(String::isNotBlank) ?: fallbackTitle
    }
    val agent = if (persona) personaName.ifBlank { "Persona" } else session?.agentLabel?.takeIf(String::isNotBlank) ?: "Claude"
    return ExportHeaderMeta(title = title, agent = agent)
}

/** Heading subtitle: date (or date range when messages span multiple days) plus optional agent name. */
internal object ExportSubtitle {
    fun format(
        messages: List<ExportMessage>,
        agent: String,
        locale: Locale,
        zone: ZoneId = ZoneId.systemDefault(),
        now: Instant = Instant.now(),
    ): String {
        val times = messages.mapNotNull { it.time }
        val first = times.minOrNull() ?: now
        val last = times.maxOrNull() ?: first
        val firstDay = first.atZone(zone).toLocalDate()
        val lastDay = last.atZone(zone).toLocalDate()
        val fmt = DateTimeFormatter.ofLocalizedDate(FormatStyle.MEDIUM).withLocale(locale)
        val dateText = if (firstDay == lastDay) fmt.format(firstDay) else "${fmt.format(firstDay)} – ${fmt.format(lastDay)}"
        return listOf(dateText, agent.trim()).filter { it.isNotEmpty() }.joinToString(" · ")
    }
}

/**
 * Splits a long assistant Markdown message into bounded chunks so each offscreen block stays well
 * under GPU / Canvas bitmap limits while preserving fenced code blocks (iOS `ExportParts`).
 */
internal object ExportParts {
    /** Approximate character budget for adjacent prose blocks rendered together. */
    const val RUN_CHARS = 1_200

    /** Fenced code blocks longer than this are split into consecutive fenced pieces. */
    const val CODE_LINES = 60

    data class Piece(
        val markdown: String,
        val isCodePiece: Boolean = false,
    )

    fun of(markdown: String): List<Piece> {
        val trimmed = markdown.trim()
        if (trimmed.isEmpty()) return emptyList()
        val rawBlocks = splitBlocks(trimmed)
        val out = mutableListOf<Piece>()
        val pending = mutableListOf<String>()
        var pendingLen = 0

        fun flush() {
            if (pending.isEmpty()) return
            out += Piece(pending.joinToString("\n\n"))
            pending.clear()
            pendingLen = 0
        }

        for (block in rawBlocks) {
            val lines = block.split('\n')
            val firstTrimmed = lines.first().trim()
            val fence = openingFence(firstTrimmed)
            if (fence != null && lines.size - 2 > CODE_LINES) {
                flush()
                out += splitLongFence(lines, lines.first(), fence)
            } else if (fence != null) {
                // Keep structured cards and medium code fences isolated for cleaner page breaks.
                if (pendingLen + block.length > RUN_CHARS) flush()
                pending += block
                pendingLen += block.length
            } else {
                if (pendingLen > 0 && pendingLen + block.length > RUN_CHARS) flush()
                pending += block
                pendingLen += block.length
            }
        }
        flush()
        return out
    }

    /** Splits Markdown at blank lines, keeping fenced blocks whole regardless of internal blank lines. */
    fun splitBlocks(markdown: String): List<String> {
        val blocks = mutableListOf<String>()
        val current = mutableListOf<String>()
        var openFence: Pair<Char, Int>? = null
        for (line in markdown.split('\n')) {
            val trimmed = line.trim()
            val fence = openFence
            if (fence != null) {
                current += line
                if (closesFence(fence, trimmed)) openFence = null
                continue
            }
            val opened = openingFence(trimmed)
            if (opened != null) {
                if (current.isNotEmpty()) {
                    blocks += current.joinToString("\n")
                    current.clear()
                }
                openFence = opened
                current += line
                continue
            }
            if (trimmed.isEmpty()) {
                if (current.isNotEmpty()) {
                    blocks += current.joinToString("\n")
                    current.clear()
                }
            } else {
                current += line
            }
        }
        if (current.isNotEmpty()) blocks += current.joinToString("\n")
        return blocks
    }

    private fun splitLongFence(lines: List<String>, openingLine: String, fence: Pair<Char, Int>): List<Piece> {
        val marker = fence.first.toString().repeat(fence.second)
        val closed = lines.size > 1 && closesFence(fence, lines.last().trim())
        val body = lines.subList(1, if (closed) lines.size - 1 else lines.size)
        if (body.isEmpty()) return listOf(Piece(lines.joinToString("\n"), isCodePiece = true))
        val pieces = mutableListOf<Piece>()
        var start = 0
        while (start < body.size) {
            val end = min(start + CODE_LINES, body.size)
            val chunk = buildString {
                append(openingLine).append('\n')
                for (i in start until end) {
                    append(body[i]).append('\n')
                }
                append(marker)
            }
            pieces += Piece(chunk, isCodePiece = true)
            start = end
        }
        return pieces
    }

    private fun openingFence(trimmed: String): Pair<Char, Int>? {
        if (!trimmed.startsWith("```") && !trimmed.startsWith("~~~")) return null
        val ch = trimmed.first()
        val count = trimmed.takeWhile { it == ch }.length
        if (ch == '`' && '`' in trimmed.drop(count)) return null
        return ch to count
    }

    private fun closesFence(fence: Pair<Char, Int>, trimmed: String): Boolean {
        val count = trimmed.takeWhile { it == fence.first }.length
        return count >= fence.second && trimmed.drop(count).all { it == ' ' || it == '\t' }
    }
}

/**
 * Automatic pagination for long exported images (#9470; iOS `ExportPages`, Web `pagePlan`).
 * Caps each page at ~16,000 px and 64 MiB decoded ARGB_8888, breaking cleanly between blocks or at
 * blank pixel rows inside any block taller than one page.
 */
internal object ExportPages {
    const val MAX_PIXELS = 16_000
    const val MAX_BYTES = 64L * 1024L * 1024L

    /** Minimum remaining vertical room (in dp) worth starting a sliced tall block on. */
    const val LEAST_DP = 120

    data class Slice(
        val block: Int,
        val from: Int,
        val to: Int,
    ) {
        val height: Int get() = to - from
    }

    /** Phone-width export column in dp, clamped to [360, 430] like iOS `ChatExportRenderer.width`. */
    fun exportWidthDp(screenWidthDp: Float): Float = screenWidthDp.coerceIn(360f, 430f)

    /** Sharp bitmap scale factor (2× or 3×), matching iOS and Web. */
    fun exportScale(density: Float): Int = kotlin.math.round(density).toInt().coerceIn(2, 3)

    /** Maximum height in pixels for a page [widthPx] pixels wide, obeying both 16,000 px and 64 MiB caps. */
    fun maxPageHeightPx(widthPx: Int): Int {
        val safeWidth = widthPx.coerceAtLeast(1)
        val byMemory = (MAX_BYTES / (4L * safeWidth)).toInt()
        return min(MAX_PIXELS, byMemory).coerceAtLeast(1)
    }

    /**
     * Stacks blocks with [heights] and leading [gaps] into pages of at most [room] pixels.
     * [cut] receives `(blockIndex, fromY, limitY)` and returns a safe break row in `(fromY, limitY]`.
     */
    fun split(
        heights: List<Int>,
        gaps: List<Int>,
        room: Int,
        least: Int = LEAST_DP * 2,
        cut: (block: Int, from: Int, limit: Int) -> Int = { _, _, limit -> limit },
    ): List<List<Slice>> {
        if (room <= 0) return emptyList()
        val minSlice = least.coerceIn(1, room)
        val pages = mutableListOf<List<Slice>>()
        var page = mutableListOf<Slice>()
        var used = 0

        fun flushPage() {
            if (page.isNotEmpty()) {
                pages += page
                page = mutableListOf()
                used = 0
            }
        }

        heights.forEachIndexed { index, height ->
            if (height <= 0) return@forEachIndexed
            val gap = if (page.isEmpty()) 0 else gaps.getOrElse(index) { 0 }
            if (used + gap + height <= room) {
                page += Slice(block = index, from = 0, to = height)
                used += gap + height
                return@forEachIndexed
            }
            if (height <= room) {
                flushPage()
                page += Slice(block = index, from = 0, to = height)
                used = height
                return@forEachIndexed
            }
            // Taller than a single page: start on current page if enough room remains, else fresh page.
            var from = 0
            if (room - used - gap < minSlice) flushPage()
            while (from < height) {
                val lead = if (page.isEmpty()) 0 else gaps.getOrElse(index) { 0 }
                val left = (room - used - lead).coerceAtLeast(1)
                if (height - from <= left) {
                    page += Slice(block = index, from = from, to = height)
                    used += lead + (height - from)
                    break
                }
                val limit = from + left
                val floor = min(from + minSlice, limit)
                val to = cut(index, from, limit).coerceIn(floor, limit)
                page += Slice(block = index, from = from, to = to)
                from = to
                flushPage()
            }
        }
        flushPage()
        return pages
    }
}

/** Finds uniform/blank horizontal pixel rows where a tall rendered block can be cut without splitting text. */
internal object ExportSlicer {
    fun blankRows(bitmap: Bitmap): List<Int> {
        val width = bitmap.width
        val height = bitmap.height
        if (width <= 0 || height <= 0) return emptyList()
        val row = IntArray(width)
        val blanks = mutableListOf<Int>()
        for (y in 0 until height) {
            bitmap.getPixels(row, 0, width, 0, y, width, 1)
            val first = row[0]
            var uniform = true
            for (x in 1 until width) {
                if (row[x] != first) {
                    uniform = false
                    break
                }
            }
            if (uniform) blanks += y
        }
        return blanks
    }

    /** Picks the lowest blank row inside `(from + minSlice, limit]`, or [limit] when none exists. */
    fun bestCut(blanks: List<Int>, from: Int, limit: Int, minSlice: Int): Int {
        val floor = from + minSlice
        if (blanks.isEmpty() || floor >= limit) return limit
        // Binary search for the largest blank row <= limit.
        var lo = 0
        var hi = blanks.lastIndex
        var candidate = -1
        while (lo <= hi) {
            val mid = (lo + hi) ushr 1
            val y = blanks[mid]
            if (y <= limit) {
                candidate = y
                lo = mid + 1
            } else {
                hi = mid - 1
            }
        }
        return if (candidate > floor) candidate else limit
    }
}
