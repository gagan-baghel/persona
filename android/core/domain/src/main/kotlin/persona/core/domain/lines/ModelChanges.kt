package persona.core.domain.lines

import persona.core.contracts.Item
import persona.core.contracts.ModelNames
import persona.core.contracts.ModelRefusal
import persona.core.contracts.Session
import persona.core.domain.models.ModelVariantGroups
import persona.core.domain.models.OrchestratorModelLogic
import java.util.Locale

/**
 * What an exchange's footer says of the model that wrote its reply (#26575 / #26534, `web/src/lib/model-change.ts`):
 * - [answered]: exact ID reported by the transcript (`Item.model`), shown in the reply's model detail sheet.
 * - [picked]: ID asked for at that point, where known (preceding `model_switch` or `requested_model`, never `model_pick`).
 * - [switched]: model ID a `model_switch` notice just before this exchange switched to.
 * - [off]: true when [answered] differs from [picked] (`!ModelNames.same`) and this reply should show the warning.
 */
data class ReplyModel(
    val answered: String,
    val picked: String? = null,
    val switched: String? = null,
    val off: Boolean = false,
)

/** Output of [ModelChanges.markReplyModels]: lines with silent `model_switch` notices folded away, and reply models by anchor id. */
data class ReplyModelProjection(
    val lines: List<ChatLine>,
    val byId: Map<String, ReplyModel>,
)

/**
 * Where the chat marks that the replies' model changed (#5055, #26575, the web's `lib/model-change.ts`):
 * - [replyModelName] formats any model ID with [ModelNames.display] (pinned by `spec/fixtures/model-names/names.json`).
 * - [mark] inserts [ChatLine.ModelChange] between visible exchanges whose reply models differ.
 * - [markReplyModels] folds `Item.modelSwitch` notices onto the following reply, attaches [ReplyModel] to every
 *   finished reply (quiet name, `"Switched to …"`, or warning when answering model disagrees with picked model),
 *   and leaves legacy hubs (`/model` user messages and `"Set model to …"` notices without `model_switch`) untouched.
 */
object ModelChanges {
    /** A model id as the chat compares and names it: the same model written another way has the same [canonical]. */
    data class Identity(val canonical: String, val name: String)

    /**
     * A model id without what only says where it runs or which snapshot it is, its case kept: a gateway's vendor path
     * ("vendor/glm-5.1"), Bedrock's region and vendor prefix and version suffix ("us.anthropic.…-v1:0"), Vertex's
     * "@<date>", a trailing "-YYYYMMDD". A context-size suffix ("[1m]") stays for canonical comparison.
     */
    fun bareModel(id: String): String {
        val trimmed = id.trim()
        var s = trimmed.substringAfterLast('/')
        s = s.replace(bedrock, "")
        s = s.replace(vertex, "")
        s = s.replace(bedrockVersion, "")
        s = s.replace(snapshot, "")
        return s.ifEmpty { trimmed }
    }

    /** Claude's id as its family and version ("claude-sonnet-4-5" is "sonnet 4.5", "[1m]" "… 1M"); any other id as it is. */
    fun claudeShort(id: String): String {
        val m = claudeId.matchEntire(id.trim()) ?: return id.trim()
        val version = m.groupValues[2].split('-').filter(String::isNotEmpty).joinToString(".")
        return listOf(m.groupValues[1].lowercase(Locale.ROOT), version, if (m.groupValues[3].isNotEmpty()) "1M" else "")
            .filter(String::isNotEmpty).joinToString(" ")
    }

    private val identities = object : LinkedHashMap<String, Identity>(64, 0.75f, true) {
        override fun removeEldestEntry(eldest: MutableMap.MutableEntry<String, Identity>?) = size > MAX_IDENTITIES
    }

    /**
     * [Identity] of [id]: friendly display name via [ModelNames.display] (without gateway routing, `[1m]` marker,
     * or snapshot date), falling back to [bareModel].
     */
    fun identity(id: String): Identity = synchronized(identities) {
        identities.getOrPut(id) {
            val bare = bareModel(id)
            val display = ModelNames.display(id).ifEmpty { bare }
            Identity(bare.lowercase(Locale.ROOT), display)
        }
    }

    /** How a reply's model is named in the chat (friendly name via [ModelNames.display]). */
    fun replyModelName(id: String): String = identity(id).name

    /**
     * Effective requested model for reply-model mismatch detection (`web/src/lib/model-change.ts` `effectiveRequestedModel`):
     * always derives from [Session.requestedModel] (NEVER [Session.modelPick] on its own, which targets the next message),
     * folding a persisted `model_pick.effort` only for Antigravity effort-suffixed variants when the pick names the same base model.
     */
    fun effectiveRequestedModel(session: Session?): String? {
        val requested = session?.requestedModel ?: return null
        if (requested.isEmpty()) return requested
        val pick = session.modelPick ?: return requested
        val effort = pick.effort?.trim()?.lowercase(Locale.ROOT)
        if (pick.model.isNullOrBlank() || effort == null || effort !in variantEffortLevels) return requested
        if (!ModelNames.same(requested, pick.model)) return requested
        val isAgy = session.agent == "agy" ||
            session.launcher == "agy" ||
            pick.runtime == "agy" ||
            pick.launcher == "agy"
        if (isAgy) {
            resolveAgyEffortVariant(requested, effort)?.let { return it }
        }
        val actualParts = splitAgyEffortVariant(session.model)
        if (actualParts != null && ModelNames.same(requested, actualParts.first)) {
            val window = windowSuffix.find(requested.trim())?.value.orEmpty()
            return "${actualParts.first}-$effort$window"
        }
        return requested
    }

    /**
     * [lines] with a [ChatLine.ModelChange] before each exchange whose reply's model differs from the previous visible
     * exchange's. Kept for callers/tests inspecting explicit model-change dividers.
     */
    fun mark(lines: List<ChatLine>, collaborationRoles: Boolean = false): List<ChatLine> {
        val exchanges = exchanges(lines)
        if (exchanges.size < 2) return lines
        val inserts = HashMap<Int, ChatLine.ModelChange>()
        var previous: Pair<String, Identity>? = null
        for (exchange in exchanges) {
            val model = replyModel(lines.subList(exchange.start, exchange.end)) ?: continue
            val identity = identity(model)
            val from = previous
            previous = model to identity
            if (from == null || from.second.canonical == identity.canonical || from.second.name == identity.name ||
                exchange.user?.let { EngineChanges.of(lines[it], collaborationRoles) } != null) continue
            val at = exchange.user?.let { it + 1 } ?: exchange.start
            inserts[at] = ChatLine.ModelChange("mc-" + lines[exchange.user ?: exchange.start].id, from.first, model)
        }
        if (inserts.isEmpty()) return lines
        return buildList(lines.size + inserts.size) {
            lines.forEachIndexed { i, line ->
                inserts[i]?.let(::add)
                add(line)
            }
            inserts[lines.size]?.let(::add)
        }
    }

    private class Era(var pick: String? = null, val marked: Boolean = false, val agent: String? = null)
    private class Mark(
        val anchorId: String,
        val answered: String,
        val switched: String? = null,
        val era: Int,
        var fallback: Boolean = false,
    )

    /**
     * Folds `Item.modelSwitch` notices onto the next reply and computes per-reply [ReplyModel] attribution
     * (`web/src/lib/model-change.ts` `markReplyModels`, #26575 / #26534):
     * - Notices carrying `model_switch != null` do not take a visible row of their own; the following reply carries
     *   `switched` (shown as `"Switched to …"`).
     * - Legacy hubs (no `model_switch` field; `/model ...` user messages and `"Set model to ..."` notices) stay untouched.
     * - `picked` comes from the preceding `model_switch` notice, or for the latest era since the last switch from
     *   [asked] ([effectiveRequestedModel] — never `model_pick`).
     * - `off = true` when [ModelNames.same] disagrees (with Orchestrator attribution staying quiet unless explicit
     *   refusal fallback evidence exists).
     */
    fun markReplyModels(
        lines: List<ChatLine>,
        asked: String? = null,
        replyModelAgent: String? = null,
        activeModelFallback: ModelRefusal? = null,
        stale: Boolean = false,
        collaborationRoles: Boolean = false,
    ): ReplyModelProjection {
        val cleaned = ArrayList<ChatLine>(lines.size)
        val hiddenIndices = HashSet<Int>()

        // Identify the latest engine switch boundary so replyModelAgent only applies to the latest engine era.
        val latestEngineStart = lines.indexOfLast { line ->
            line is ChatLine.EngineChanged || (line is ChatLine.Row && EngineChanges.of(line, collaborationRoles) != null)
        }
        var agent: String? = if (latestEngineStart == -1) replyModelAgent else null
        val eras = mutableListOf(Era(marked = false, agent = agent))
        val marks = mutableListOf<Mark>()
        var pending: String? = null
        var previous: String? = null
        var fallbackTo: String? = null
        var latestAnswered = false

        fun isOrchestratorPick(eraAgent: String?, pick: String?): Boolean =
            eraAgent == "agy" && OrchestratorModelLogic.isOrchestratorModelId(ModelNames.clean(pick))

        // Walk lines grouped into exchanges delimited by user rows, standalone model_switch notices, or engine switches.
        val chunks = replyChunks(lines)
        for (chunk in chunks) {
            when (chunk) {
                is ReplyChunk.SwitchNotice -> {
                    pending = chunk.switched
                    fallbackTo = null
                    hiddenIndices += chunk.index
                }
                is ReplyChunk.RefusalNotice -> {
                    val lastReply = marks.lastOrNull()
                    if (latestAnswered && lastReply != null && ModelNames.same(lastReply.answered, chunk.to)) {
                        lastReply.fallback = true
                    }
                    if (chunk.scope == "session") fallbackTo = chunk.to
                }
                is ReplyChunk.EngineBoundary -> {
                    agent = (if (chunk.index == latestEngineStart) replyModelAgent else null) ?: chunk.to
                    eras += Era(marked = false, agent = agent)
                    pending = null
                    previous = null
                    fallbackTo = null
                }
                is ReplyChunk.Exchange -> {
                    val slice = lines.subList(chunk.start, chunk.end)
                    val engineSwitch = chunk.user?.let { EngineChanges.of(lines[it], collaborationRoles) }
                    if (engineSwitch != null) {
                        agent = (if (chunk.user == latestEngineStart) replyModelAgent else null) ?: engineSwitch.to
                        eras += Era(marked = false, agent = agent)
                        pending = null
                        previous = null
                        fallbackTo = null
                    }
                    val answered = replyModel(slice)
                    latestAnswered = answered != null
                    if (answered != null) {
                        var to: String? = null
                        val pendingNow = pending
                        val prev = previous
                        if (pendingNow != null) {
                            to = pendingNow.takeIf(String::isNotEmpty)
                            eras += Era(pick = to, marked = true, agent = agent)
                            pending = null
                            // A silent model_switch is carried by the reply's "Switched to …" label, never as a divider across the chat.
                            for (i in chunk.start until chunk.end) {
                                if (lines[i] is ChatLine.ModelChange) {
                                    hiddenIndices += i
                                }
                            }
                        } else if (prev != null &&
                            !ModelNames.same(prev, answered) &&
                            identity(prev).canonical != identity(answered).canonical &&
                            !isOrchestratorPick(agent, eras.last().pick)
                        ) {
                            eras += Era(marked = false, agent = agent)
                        }
                        if (fallbackTo != null && !ModelNames.same(fallbackTo, answered)) {
                            fallbackTo = null
                        }
                        val anchorId = replyAnchorId(slice)
                        if (anchorId != null) {
                            marks += Mark(
                                anchorId = anchorId,
                                answered = answered,
                                switched = to,
                                era = eras.lastIndex,
                                fallback = fallbackTo != null,
                            )
                        }
                        previous = answered
                    }
                    // A refusal notice placed as a trailing row inside this exchange applies to this reply.
                    for (line in slice) {
                        val noticeItem = (line as? ChatLine.Row)?.takeIf { it.row.type == "notice" }?.row?.item?.item
                        val refused = refusalSwitch(noticeItem)
                        if (refused != null) {
                            val lastReply = marks.lastOrNull()
                            if (latestAnswered && lastReply != null && ModelNames.same(lastReply.answered, refused.first)) {
                                lastReply.fallback = true
                            }
                            if (noticeItem?.modelRefusal?.scope == "session") fallbackTo = refused.first
                        }
                    }
                    // A switch inside the exchange's own work steps applies from the next exchange.
                    for (line in slice) {
                        if (line is ChatLine.Work) {
                            for (step in line.steps) {
                                val inner = (step as? WorkItem.Thought)?.item?.item?.let(::switchOf)
                                if (inner != null) {
                                    pending = inner
                                    fallbackTo = null
                                }
                            }
                        }
                    }
                }
            }
        }

        val lastEra = eras.last()
        val currentReply = latestAnswered && pending == null
        val latest = if (currentReply && !stale) marks.lastOrNull() else null
        val currentFallback = if (
            latest != null &&
            activeModelFallback?.subtype == "model_refusal_fallback" &&
            !activeModelFallback.fallbackModel.isNullOrBlank() &&
            ModelNames.same(activeModelFallback.fallbackModel, latest.answered)
        ) activeModelFallback else null
        val normalizedAsked = asked?.takeIf(String::isNotBlank)
        val orchestratorAsk = normalizedAsked?.takeIf { isOrchestratorPick(agent, it) }
        val fallbackAsk = currentFallback?.originalModel?.takeIf { isOrchestratorPick(agent, it) }
        if (currentReply && !lastEra.marked && orchestratorAsk == null && fallbackAsk == null) {
            lastEra.pick = normalizedAsked
        }

        val byId = LinkedHashMap<String, ReplyModel>(marks.size)
        for (m in marks) {
            val era = eras[m.era]
            val pick = era.pick ?: if (!era.marked && m === latest) (fallbackAsk ?: orchestratorAsk) else null
            val orchestrated = isOrchestratorPick(era.agent, pick)
            val off = pick != null &&
                !ModelNames.same(pick, m.answered) &&
                (!orchestrated || m.fallback || (m === latest && currentFallback != null))
            byId[m.anchorId] = ReplyModel(
                answered = m.answered,
                picked = pick,
                switched = m.switched?.takeIf { !orchestrated },
                off = off,
            )
        }

        // Filter out standalone model_switch notices and strip any model_switch step from work lines.
        lines.forEachIndexed { index, line ->
            if (index in hiddenIndices) return@forEachIndexed
            if (line is ChatLine.Work && line.steps.any { it is WorkItem.Thought && switchOf(it.item.item) != null }) {
                val kept = line.steps.filterNot { it is WorkItem.Thought && switchOf(it.item.item) != null }
                if (kept.isNotEmpty() || line.live) cleaned += line.copy(steps = kept)
                return@forEachIndexed
            }
            if (line is ChatLine.Step && line.step is WorkItem.Thought && switchOf(line.step.item.item) != null) {
                return@forEachIndexed
            }
            cleaned += line
        }

        return ReplyModelProjection(cleaned, byId)
    }

    /** The model a silent switch notice went to (`Item.modelSwitch`), or null for any other item. */
    internal fun switchOf(item: Item?): String? =
        if (item != null && item.role == "system" && item.kind == "notice" && item.modelSwitch != null) {
            item.modelSwitch
        } else null

    private fun refusalSwitch(item: Item?): Pair<String, String?>? {
        val r = item?.modelRefusal ?: return null
        val fallback = r.fallbackModel?.takeIf(String::isNotBlank) ?: return null
        return if (r.subtype == "model_refusal_fallback") fallback to r.category else null
    }

    private sealed interface ReplyChunk {
        data class SwitchNotice(val index: Int, val switched: String) : ReplyChunk
        data class RefusalNotice(val index: Int, val to: String, val scope: String?) : ReplyChunk
        data class EngineBoundary(val index: Int, val to: String) : ReplyChunk
        data class Exchange(val start: Int, val end: Int, val user: Int?) : ReplyChunk
    }

    private fun replyChunks(lines: List<ChatLine>): List<ReplyChunk> {
        val out = mutableListOf<ReplyChunk>()
        var exStart = -1
        var exUser: Int? = null
        fun flush(end: Int) {
            if (exStart in 0 until end) {
                out += ReplyChunk.Exchange(exStart, end, exUser)
            }
            exStart = -1
            exUser = null
        }
        var i = 0
        while (i < lines.size) {
            val line = lines[i]
            val switchTarget = (line as? ChatLine.Row)?.takeIf { it.row.type == "notice" }?.row?.item?.item?.let(::switchOf)
            if (switchTarget != null) {
                flush(i)
                out += ReplyChunk.SwitchNotice(i, switchTarget)
                i++
                continue
            }
            if (line is ChatLine.EngineChanged) {
                flush(i)
                out += ReplyChunk.EngineBoundary(i, line.change.to)
                i++
                continue
            }
            if (line is ChatLine.Row && line.row.type == "user") {
                val photoStart = if (i > 0 && lines[i - 1] is ChatLine.UserImages && exStart >= 0 && exStart <= i - 1) i - 1 else i
                if (photoStart == i - 1) {
                    flush(photoStart)
                    exStart = photoStart
                    exUser = i
                } else {
                    flush(i)
                    exStart = i
                    exUser = i
                }
                i++
                continue
            }
            if (exStart < 0) {
                val refusal = (line as? ChatLine.Row)?.takeIf { it.row.type == "notice" }?.row?.item?.item
                val refused = refusalSwitch(refusal)
                if (refused != null) {
                    out += ReplyChunk.RefusalNotice(i, refused.first, refusal?.modelRefusal?.scope)
                    i++
                    continue
                }
                exStart = i
                exUser = null
            }
            i++
        }
        flush(lines.size)
        return out
    }

    /** Anchor ID where a reply's model label renders: the reply text item's ID, or the non-live work line's ID when there is no answer text. */
    private fun replyAnchorId(lines: List<ChatLine>): String? {
        val reply = lines.lastOrNull { it is ChatLine.Row && it.row.type == "reply" } as? ChatLine.Row
        if (reply != null) return reply.row.item?.id
        val work = lines.lastOrNull { it is ChatLine.Work } as? ChatLine.Work
        return work?.takeUnless { it.live }?.id
    }

    /** One exchange's lines, [start] to [end] (exclusive), and where its user message is. */
    private data class Exchange(val start: Int, val end: Int, val user: Int?)

    private fun exchanges(lines: List<ChatLine>): List<Exchange> {
        val starts = mutableListOf<Pair<Int, Int?>>()
        lines.forEachIndexed { i, line ->
            if (line is ChatLine.Row && line.row.type == "user") {
                // its photos come right before it and belong to it
                val first = if (i > 0 && lines[i - 1] is ChatLine.UserImages) i - 1 else i
                starts += first to i
            }
        }
        if (starts.isEmpty() || starts.first().first > 0) starts.add(0, 0 to null)
        return starts.mapIndexed { k, (start, user) -> Exchange(start, starts.getOrNull(k + 1)?.first ?: lines.size, user) }
    }

    /** The model that wrote an exchange's reply: that of its latest assistant item naming one. */
    private fun replyModel(lines: List<ChatLine>): String? {
        var latest: LineItem? = null
        fun see(item: LineItem?) {
            if (item == null || item.item.role != "assistant" || item.item.model.isNullOrBlank()) return
            val now = latest
            if (now == null || positionCompare(item.seq, item.part, now.seq, now.part) > 0) latest = item
        }
        fun see(step: WorkItem) = when (step) {
            is WorkItem.Tool -> see(step.call.use)
            is WorkItem.Thought -> see(step.item)
            is WorkItem.Folded -> see(step.item)
            is WorkItem.Narration -> see(step.item)
        }
        for (line in lines) when (line) {
            is ChatLine.Row -> { see(line.row.item); line.row.steps.forEach { see(it) } }
            is ChatLine.Work -> line.steps.forEach { see(it) }
            is ChatLine.Step -> see(line.step)
            is ChatLine.Collaboration -> see(line.call.use)
            else -> Unit
        }
        return latest?.item?.model?.trim()
    }

    private fun splitAgyEffortVariant(id: String?): Pair<String, String>? =
        ModelVariantGroups.splitAgyEffortVariant(id)?.let { it.base to it.effort }

    private fun resolveAgyEffortVariant(requested: String, effort: String): String? =
        ModelVariantGroups.resolveAgyEffortVariant(requested, effort)

    private const val MAX_IDENTITIES = 256
    private val variantEffortLevels = setOf("low", "medium", "high", "xhigh", "max")
    private val windowSuffix = Regex("""\[1m]$""", RegexOption.IGNORE_CASE)
    private val bedrock = Regex("""^(?:[a-z]+\.)?anthropic\.""", RegexOption.IGNORE_CASE)
    private val vertex = Regex("""@[^@]*$""")
    // only with the colon: "deepseek-v3" is a model
    private val bedrockVersion = Regex("""-v\d+:\d+(?=(?:\[[^\]]*])?$)""", RegexOption.IGNORE_CASE)
    private val snapshot = Regex("""-\d{8}(?=(?:\[[^\]]*])?$)""")
    private val claudeId = Regex("""^claude-([a-z]+)((?:-\d{1,2})*)(?:-\d{8})?(\[1m])?$""", RegexOption.IGNORE_CASE)
}
