package persona.feature.chat

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonNull
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import persona.core.contracts.Item
import persona.core.contracts.ProtocolCompatibility
import persona.core.domain.WithdrawnMessages
import persona.core.domain.decodeXmlEntities
import persona.core.domain.injectedOf
import persona.core.domain.lines.ChatLine
import persona.core.domain.lines.WorkItem
import kotlin.math.roundToInt

internal const val CONTEXT_PREVIEW_CHAR_LIMIT = 6_000
internal const val CONTEXT_PREVIEW_LINE_LIMIT = 120
internal const val CONTEXT_SEGMENT_LIMIT = 80
internal const val CONTEXT_SCAN_LIMIT = 64_000
internal const val CONTEXT_INPUT_NODE_LIMIT = 256
internal const val CONTEXT_INPUT_MAX_DEPTH = 8
internal const val CONTEXT_MAX_PARTS = 16
internal const val CONTEXT_TITLE_LIMIT = 160
internal const val CONTEXT_TOP_LIMIT = 5

private val ContextAttrRegex = Regex("""([\w-]+)\s*=\s*(?:"([^"]*)"|'([^']*)')""")
private val SecretToolNameRegex = Regex("""(?:^|[._])secret_(?:run|store|read|get)$""", RegexOption.IGNORE_CASE)

/** Four-category breakdown aligned with Web (#28760) and HarmonyOS (#31280). */
internal enum class ContextInspectorBucketKey {
    SystemAndRules,
    ToolsAndMcp,
    PersonaContext,
    TurnsAndOutputs,
}

internal enum class ContextSegmentKind {
    Runtime,
    System,
    Tools,
    Context,
    Recovery,
    User,
    Assistant,
    Thinking,
    Tool,
    Other,
}

internal data class ContextPayloadPreview(
    val text: String,
    val truncated: Boolean,
    val charCount: Int,
    val lineCount: Int,
)

internal data class ContextInspectorSegment(
    val id: String,
    val bucket: ContextInspectorBucketKey,
    val kind: ContextSegmentKind,
    val title: String,
    val ordinal: Int,
    val weightChars: Long,
    val estimatedTokens: Long?,
    val sharePercent: Double,
    val itemId: String?,
    val lineId: String?,
    val preview: ContextPayloadPreview?,
) {
    val hasPayload: Boolean get() = preview != null && preview.text.isNotEmpty()
    val canJump: Boolean get() = !itemId.isNullOrBlank() && !lineId.isNullOrBlank()
}

internal data class ContextInspectorBucket(
    val key: ContextInspectorBucketKey,
    val estimatedTokens: Long?,
    val unavailable: Boolean,
    val sharePercent: Double,
    val segments: List<ContextInspectorSegment>,
) {
    val inspectableCount: Int get() = segments.count { it.hasPayload }
}

/**
 * Local snapshot built on demand from already-loaded chat [Item] and [ChatLine] data.
 * Never fabricates server-side system prompts, tool schemas, or cache boundaries.
 */
internal data class ContextInspection(
    val buckets: List<ContextInspectorBucket>,
    val topSegments: List<ContextInspectorSegment>,
    val loadedEstimatedTokens: Long,
    val reportedContextTokens: Long?,
    val contextWindowTokens: Long?,
    val windowUsedPercent: Int?,
    val hasOlder: Boolean,
    val limited: Boolean,
) {
    val isEmpty: Boolean get() = loadedEstimatedTokens <= 0L && topSegments.isEmpty() && buckets.all { !it.segments.any(ContextInspectorSegment::hasPayload) }

    fun bucket(key: ContextInspectorBucketKey): ContextInspectorBucket =
        buckets.firstOrNull { it.key == key } ?: buckets.first()
}

internal fun formatContextShare(percent: Double): String {
    if (!percent.isFinite() || percent <= 0.0) return "0%"
    val clamped = percent.coerceIn(0.0, 100.0)
    if (clamped < 0.5) return "<1%"
    return "${clamped.roundToInt()}%"
}

internal fun estimateTokensFromChars(chars: Long): Long =
    if (chars <= 0L) 0L else (chars + 3L) / 4L

internal fun clipSurrogateSafe(text: String, maxChars: Int): String {
    if (maxChars <= 0 || text.isEmpty()) return ""
    if (text.length <= maxChars) return text
    val end = if (Character.isHighSurrogate(text[maxChars - 1])) maxChars - 1 else maxChars
    return text.substring(0, end.coerceAtLeast(0))
}

internal fun boundedPayloadPreview(
    text: String,
    maxChars: Int = CONTEXT_PREVIEW_CHAR_LIMIT,
    maxLines: Int = CONTEXT_PREVIEW_LINE_LIMIT,
): ContextPayloadPreview {
    if (text.isEmpty() || maxChars <= 0 || maxLines <= 0) {
        return ContextPayloadPreview(text = "", truncated = text.isNotEmpty(), charCount = 0, lineCount = 0)
    }
    val out = StringBuilder(minOf(text.length, maxChars))
    var lines = 1
    var index = 0
    var truncated = false
    while (index < text.length) {
        val ch = text[index]
        if (ch == '\n') {
            if (lines >= maxLines) {
                truncated = true
                break
            }
            if (out.length + 1 > maxChars) {
                truncated = true
                break
            }
            out.append('\n')
            lines++
            index++
            continue
        }
        val step = if (Character.isHighSurrogate(ch) && index + 1 < text.length && Character.isLowSurrogate(text[index + 1])) 2 else 1
        if (out.length + step > maxChars) {
            truncated = true
            break
        }
        out.append(text, index, index + step)
        index += step
    }
    if (index < text.length) truncated = true
    val result = out.toString()
    return ContextPayloadPreview(
        text = result,
        truncated = truncated,
        charCount = result.length,
        lineCount = if (result.isEmpty()) 0 else lines,
    )
}

/**
 * Walks [JsonElement] with strict character, line, node, and depth budgets without serializing the full payload first.
 */
internal fun boundedJsonPreview(
    element: JsonElement,
    maxChars: Int = CONTEXT_PREVIEW_CHAR_LIMIT,
    maxLines: Int = CONTEXT_PREVIEW_LINE_LIMIT,
    maxNodes: Int = CONTEXT_INPUT_NODE_LIMIT,
    maxDepth: Int = CONTEXT_INPUT_MAX_DEPTH,
): ContextPayloadPreview {
    val writer = BoundedJsonWriter(maxChars = maxChars, maxLines = maxLines, maxNodes = maxNodes, maxDepth = maxDepth)
    writer.write(element, depth = 0)
    return writer.finish()
}

private class BoundedJsonWriter(
    private val maxChars: Int,
    private val maxLines: Int,
    private val maxNodes: Int,
    private val maxDepth: Int,
) {
    private val out = StringBuilder()
    private var lines = 1
    private var visited = 0
    private var truncated = false

    private fun appendText(text: String) {
        if (truncated || text.isEmpty()) return
        var i = 0
        while (i < text.length) {
            val ch = text[i]
            if (ch == '\n') {
                if (lines >= maxLines || out.length + 1 > maxChars) {
                    truncated = true
                    return
                }
                out.append('\n')
                lines++
                i++
                continue
            }
            val step = if (Character.isHighSurrogate(ch) && i + 1 < text.length && Character.isLowSurrogate(text[i + 1])) 2 else 1
            if (out.length + step > maxChars) {
                truncated = true
                return
            }
            out.append(text, i, i + step)
            i += step
        }
    }

    private fun appendQuoted(raw: String) {
        appendText("\"")
        var i = 0
        while (i < raw.length && !truncated) {
            when (val ch = raw[i]) {
                '\\' -> appendText("\\\\")
                '"' -> appendText("\\\"")
                '\n' -> appendText("\\n")
                '\r' -> appendText("\\r")
                '\t' -> appendText("\\t")
                else -> {
                    val step = if (Character.isHighSurrogate(ch) && i + 1 < raw.length && Character.isLowSurrogate(raw[i + 1])) 2 else 1
                    appendText(raw.substring(i, i + step))
                    i += step - 1
                }
            }
            i++
        }
        if (!truncated) appendText("\"")
    }

    fun write(element: JsonElement, depth: Int) {
        if (truncated || out.length >= maxChars || ++visited > maxNodes || depth > maxDepth) {
            truncated = true
            return
        }
        when (element) {
            is JsonNull -> appendText("null")
            is JsonPrimitive -> {
                if (element.isString) appendQuoted(element.content)
                else appendText(element.content)
            }
            is JsonArray -> {
                appendText("[")
                for (i in element.indices) {
                    if (truncated || visited >= maxNodes) {
                        truncated = true
                        break
                    }
                    if (i > 0) appendText(", ")
                    write(element[i], depth + 1)
                }
                if (!truncated) appendText("]")
            }
            is JsonObject -> {
                appendText("{")
                var index = 0
                for ((key, value) in element) {
                    if (truncated || visited >= maxNodes) {
                        truncated = true
                        break
                    }
                    if (index++ > 0) appendText(", ")
                    appendQuoted(key)
                    if (truncated) break
                    appendText(": ")
                    write(value, depth + 1)
                }
                if (!truncated) appendText("}")
            }
        }
    }

    fun finish(): ContextPayloadPreview {
        val text = out.toString()
        return ContextPayloadPreview(
            text = text,
            truncated = truncated,
            charCount = text.length,
            lineCount = if (text.isEmpty()) 0 else lines,
        )
    }
}

/**
 * Registers an unambiguous [itemId] -> [lineId] mapping.
 * Two distinct rows claiming the same [itemId] invalidate the locator so jump never lands on the wrong row.
 */
internal fun registerContextLocator(locators: MutableMap<String, String>, itemId: String?, lineId: String?) {
    if (itemId.isNullOrBlank() || lineId.isNullOrBlank()) return
    val existing = locators[itemId]
    locators[itemId] = if (existing != null && existing != lineId) "" else lineId
}

/**
 * Builds [itemId] -> [lineId] locators strictly matching [searchTarget]'s two-pass priority and keys:
 * Pass 1 indexes visible top-level lines (`Row` by `row.id` only, `Step`, `Collaboration`, `ApiError`, `Recaps`);
 * Pass 2 indexes collapsed `Work` steps only for IDs absent from Pass 1. `ChatLine.Wakes.drawer` is intentionally not
 * indexed because [searchTarget] does not traverse wake drawers. Conflicting rows within the same pass remain ambiguous.
 */
internal fun buildContextLocators(lines: List<ChatLine>): Map<String, String> {
    val primaryLocators = LinkedHashMap<String, String>()
    val workLocators = LinkedHashMap<String, String>()
    fun collectWorkItem(target: MutableMap<String, String>, workItem: WorkItem, rowId: String) {
        when (workItem) {
            is WorkItem.Tool -> {
                registerContextLocator(target, workItem.call.use.id, rowId)
                workItem.call.results.forEach { registerContextLocator(target, it.id, rowId) }
            }
            is WorkItem.Thought -> registerContextLocator(target, workItem.item.id, rowId)
            is WorkItem.Narration -> registerContextLocator(target, workItem.item.id, rowId)
            is WorkItem.Folded -> registerContextLocator(target, workItem.item.id, rowId)
        }
    }
    for (line in lines) {
        when (line) {
            is ChatLine.Row -> registerContextLocator(primaryLocators, line.row.id, line.contentKey)
            is ChatLine.Step -> collectWorkItem(primaryLocators, line.step, line.id)
            is ChatLine.Collaboration -> {
                registerContextLocator(primaryLocators, line.call.use.id, line.id)
                line.call.results.forEach { registerContextLocator(primaryLocators, it.id, line.id) }
            }
            is ChatLine.ApiError -> registerContextLocator(primaryLocators, line.item.id, line.id)
            is ChatLine.Recaps -> line.items.forEach { registerContextLocator(primaryLocators, it.id, line.id) }
            else -> Unit
        }
    }
    for (line in lines) {
        if (line is ChatLine.Work) {
            line.steps.forEach { step -> collectWorkItem(workLocators, step, "${line.id}/${step.id}") }
        }
    }
    for ((id, rowId) in workLocators) {
        if (id !in primaryLocators) primaryLocators[id] = rowId
    }
    return primaryLocators
}

private class MutableSegment(
    val id: String,
    val bucket: ContextInspectorBucketKey,
    val kind: ContextSegmentKind,
    val title: String,
    val ordinal: Int,
    val itemId: String?,
    val lineId: String?,
) {
    var weightChars: Long = 0L
    private val previewParts = ArrayList<String>()
    private var remainingChars: Int = CONTEXT_PREVIEW_CHAR_LIMIT
    private var usedLines: Int = 0
    private var truncated: Boolean = false

    fun addText(text: String, actualChars: Long = text.length.toLong(), alreadyTruncated: Boolean = false) {
        if (actualChars > 0L) weightChars += actualChars
        if (alreadyTruncated) truncated = true
        if (text.isEmpty()) return
        if (previewParts.size >= CONTEXT_MAX_PARTS) {
            truncated = true
            return
        }
        val sepChars = if (previewParts.isEmpty()) 0 else 2
        val sepLines = if (previewParts.isEmpty()) 0 else 2
        val charBudget = remainingChars - sepChars
        val lineBudget = CONTEXT_PREVIEW_LINE_LIMIT - usedLines - sepLines
        if (charBudget <= 0 || lineBudget <= 0) {
            truncated = true
            return
        }
        val clipped = boundedPayloadPreview(text, maxChars = charBudget, maxLines = lineBudget)
        if (clipped.truncated) truncated = true
        if (clipped.text.isNotEmpty()) {
            previewParts += clipped.text
            remainingChars -= sepChars + clipped.charCount
            usedLines += sepLines + clipped.lineCount
        }
    }

    fun toPreview(): ContextPayloadPreview? {
        if (previewParts.isEmpty()) return null
        val joined = previewParts.joinToString("\n\n")
        return ContextPayloadPreview(
            text = joined,
            truncated = truncated,
            charCount = joined.length,
            lineCount = usedLines.coerceAtLeast(1),
        )
    }
}

private fun isOmittedItem(item: Item, withdrawnIds: Set<String>): Boolean =
    item.withdrawn ||
        item.id in withdrawnIds ||
        item.supervisionUser == true ||
        item.fold != null ||
        item.wake == true ||
        item.kind == "image" ||
        item.kind == "turn_duration"

private fun parseContextAttrs(raw: String): Map<String, String> =
    ContextAttrRegex.findAll(raw).associate { match ->
        match.groupValues[1] to decodeXmlEntities(match.groupValues[2].ifEmpty { match.groupValues[3] })
    }

internal object ContextInspector {
    /**
     * Builds a bounded progressive inspection snapshot from already-loaded chat [items] and [lines].
     * Does not perform network calls, expand folds, or fabricate server-private prompts/schemas.
     */
    fun build(
        items: List<Item>,
        lines: List<ChatLine> = emptyList(),
        contextTokens: Long? = null,
        contextWindow: Long? = null,
        hasOlder: Boolean = false,
        canonicalItemIds: Map<String, String> = emptyMap(),
    ): ContextInspection {
        val locators = buildContextLocators(lines)
        val withdrawnIds = WithdrawnMessages.hiddenItemIds(items)
        val byBucket = ContextInspectorBucketKey.entries.associateWith { ArrayList<MutableSegment>() }
        val callsByToolUseId = LinkedHashMap<String, MutableSegment>()
        val privateToolUseIds = HashSet<String>()
        val observedToolNames = LinkedHashSet<String>()

        var limited = hasOlder
        var ordinal = 0

        fun resolveLineId(itemId: String): String? {
            val displayId = canonicalItemIds.displayItemId(itemId)
            return locators[displayId]?.takeIf { it.isNotEmpty() }
        }

        for (item in items) {
            val callId = item.toolUseId?.takeIf { it.isNotBlank() }
            val toolName = clipSurrogateSafe(item.toolName.orEmpty().trim(), CONTEXT_TITLE_LIMIT)
            val isToolUse = item.kind == "tool_use"
            val isToolResult = item.kind == "tool_result"

            if (isToolUse && callId != null) callsByToolUseId.remove(callId)
            if (isToolUse && (isOmittedItem(item, withdrawnIds) || SecretToolNameRegex.containsMatchIn(toolName))) {
                if (callId != null) privateToolUseIds += callId
                continue
            }
            if (isOmittedItem(item, withdrawnIds) || (isToolResult && callId != null && callId in privateToolUseIds)) {
                continue
            }

            val text = item.text.orEmpty()
            val ownerCall = if (isToolResult && callId != null) callsByToolUseId[callId] else null
            if (ownerCall != null) {
                ownerCall.addText(text)
                continue
            }

            val lineId = resolveLineId(item.id)
            val injected = item.injected ?: injectedOf(item)
            val isRecovery = item.compact != null || item.kind == "recap"
            if (injected != null || isRecovery) {
                val title = clipSurrogateSafe(injected?.title.orEmpty().trim(), CONTEXT_TITLE_LIMIT)
                val body = text.ifEmpty {
                    listOfNotNull(
                        injected?.line?.takeIf { it.isNotBlank() },
                        injected?.detail?.takeIf { it.isNotBlank() },
                    ).joinToString("\n")
                }
                if (body.isNotEmpty()) {
                    val seg = MutableSegment(
                        id = "seg-${ordinal}-${item.id}",
                        bucket = ContextInspectorBucketKey.PersonaContext,
                        kind = if (isRecovery) ContextSegmentKind.Recovery else ContextSegmentKind.Context,
                        title = title,
                        ordinal = ordinal++,
                        itemId = item.id,
                        lineId = lineId,
                    )
                    seg.addText(body)
                    byBucket.getValue(ContextInspectorBucketKey.PersonaContext) += seg
                }
                continue
            }

            if (isToolUse) {
                if (toolName.isNotEmpty() && observedToolNames.size < CONTEXT_SEGMENT_LIMIT) {
                    observedToolNames += toolName
                }
                val seg = MutableSegment(
                    id = "seg-${ordinal}-${item.id}",
                    bucket = ContextInspectorBucketKey.TurnsAndOutputs,
                    kind = ContextSegmentKind.Tool,
                    title = toolName,
                    ordinal = ordinal++,
                    itemId = item.id,
                    lineId = lineId,
                )
                if (text.isNotEmpty()) seg.addText(text)
                item.toolInput?.let { input ->
                    val inputPreview = boundedJsonPreview(input)
                    seg.addText(
                        text = inputPreview.text,
                        actualChars = inputPreview.charCount.toLong(),
                        alreadyTruncated = inputPreview.truncated,
                    )
                }
                if (callId != null) callsByToolUseId[callId] = seg
                byBucket.getValue(ContextInspectorBucketKey.TurnsAndOutputs) += seg
                continue
            }

            if (isToolResult) {
                if (text.isNotEmpty()) {
                    val seg = MutableSegment(
                        id = "seg-${ordinal}-${item.id}",
                        bucket = ContextInspectorBucketKey.TurnsAndOutputs,
                        kind = ContextSegmentKind.Tool,
                        title = toolName,
                        ordinal = ordinal++,
                        itemId = item.id,
                        lineId = lineId,
                    )
                    seg.addText(text)
                    byBucket.getValue(ContextInspectorBucketKey.TurnsAndOutputs) += seg
                }
                continue
            }

            if (item.kind == "thinking") {
                if (text.isNotBlank()) {
                    val seg = MutableSegment(
                        id = "seg-${ordinal}-${item.id}",
                        bucket = ContextInspectorBucketKey.TurnsAndOutputs,
                        kind = ContextSegmentKind.Thinking,
                        title = "",
                        ordinal = ordinal++,
                        itemId = item.id,
                        lineId = lineId,
                    )
                    seg.addText(text)
                    byBucket.getValue(ContextInspectorBucketKey.TurnsAndOutputs) += seg
                }
                continue
            }

            if (item.kind != "text" && item.kind != "notice") continue

            if (item.role == "user" && item.kind == "text" && text.isNotEmpty()) {
                val scanPrefix = if (text.length > CONTEXT_SCAN_LIMIT) {
                    limited = true
                    clipSurrogateSafe(text, CONTEXT_SCAN_LIMIT)
                } else {
                    text
                }
                val (leadingBlocks, endOffset) = ProtocolCompatibility.findLeadingContextBlocks(scanPrefix)
                for ((blockIndex, block) in leadingBlocks.withIndex()) {
                    val attrs = parseContextAttrs(block.attributes)
                    val kind = if (attrs["kind"] == "compaction-recovery") {
                        ContextSegmentKind.Recovery
                    } else {
                        ContextSegmentKind.Context
                    }
                    val blockTitle = clipSurrogateSafe(attrs["title"].orEmpty().trim(), CONTEXT_TITLE_LIMIT)
                    val rawBlock = scanPrefix.substring(block.start, block.end)
                    val ctxSeg = MutableSegment(
                        id = "seg-${ordinal}-${item.id}-ctx-$blockIndex",
                        bucket = ContextInspectorBucketKey.PersonaContext,
                        kind = kind,
                        title = blockTitle,
                        ordinal = ordinal++,
                        itemId = item.id,
                        lineId = lineId,
                    )
                    ctxSeg.addText(rawBlock)
                    byBucket.getValue(ContextInspectorBucketKey.PersonaContext) += ctxSeg
                }
                val remainderChars = text.length - endOffset
                if (remainderChars > 0) {
                    val remainderSample = text.substring(endOffset)
                    if (remainderSample.isNotBlank()) {
                        val userSeg = MutableSegment(
                            id = "seg-${ordinal}-${item.id}",
                            bucket = ContextInspectorBucketKey.TurnsAndOutputs,
                            kind = ContextSegmentKind.User,
                            title = "",
                            ordinal = ordinal++,
                            itemId = item.id,
                            lineId = lineId,
                        )
                        userSeg.addText(remainderSample, actualChars = remainderChars.toLong())
                        byBucket.getValue(ContextInspectorBucketKey.TurnsAndOutputs) += userSeg
                    }
                }
                continue
            }

            if (text.isBlank()) continue
            val (bucketKey, segKind) = when (item.role) {
                "system" -> ContextInspectorBucketKey.SystemAndRules to ContextSegmentKind.System
                "assistant" -> ContextInspectorBucketKey.TurnsAndOutputs to ContextSegmentKind.Assistant
                else -> ContextInspectorBucketKey.TurnsAndOutputs to ContextSegmentKind.User
            }
            val seg = MutableSegment(
                id = "seg-${ordinal}-${item.id}",
                bucket = bucketKey,
                kind = segKind,
                title = "",
                ordinal = ordinal++,
                itemId = item.id,
                lineId = lineId,
            )
            seg.addText(text)
            byBucket.getValue(bucketKey) += seg
        }

        // Compute loaded token totals per bucket without fabricating unexposed server baselines.
        val rawBucketWeights = ContextInspectorBucketKey.entries.associateWith { key ->
            byBucket.getValue(key).sumOf { it.weightChars }
        }
        val rawBucketTokens = ContextInspectorBucketKey.entries.associateWith { key ->
            val chars = rawBucketWeights.getValue(key)
            when (key) {
                ContextInspectorBucketKey.SystemAndRules -> if (chars > 0L) estimateTokensFromChars(chars) else null
                ContextInspectorBucketKey.ToolsAndMcp -> null
                ContextInspectorBucketKey.PersonaContext,
                ContextInspectorBucketKey.TurnsAndOutputs,
                -> estimateTokensFromChars(chars)
            }
        }
        val loadedEstimatedTokens = rawBucketTokens.values.filterNotNull().sum()

        fun shareOf(tokens: Long?): Double {
            if (tokens == null || tokens <= 0L || loadedEstimatedTokens <= 0L) return 0.0
            return tokens.toDouble() / loadedEstimatedTokens.toDouble() * 100.0
        }

        val allRankable = ArrayList<ContextInspectorSegment>()
        val buckets = ContextInspectorBucketKey.entries.map { key ->
            val raw = byBucket.getValue(key)
                .sortedWith(
                    compareByDescending<MutableSegment> { estimateTokensFromChars(it.weightChars) }
                        .thenByDescending { it.weightChars }
                        .thenBy { it.ordinal },
                )
            val kept = if (raw.size > CONTEXT_SEGMENT_LIMIT) {
                limited = true
                raw.take(CONTEXT_SEGMENT_LIMIT)
            } else {
                raw
            }
            val overflowChars = if (raw.size > CONTEXT_SEGMENT_LIMIT) {
                raw.drop(CONTEXT_SEGMENT_LIMIT).sumOf { it.weightChars }
            } else {
                0L
            }

            val finalSegments = buildList {
                if (key == ContextInspectorBucketKey.SystemAndRules || key == ContextInspectorBucketKey.ToolsAndMcp) {
                    add(
                        ContextInspectorSegment(
                            id = "${key.name}-runtime-unavailable",
                            bucket = key,
                            kind = ContextSegmentKind.Runtime,
                            title = "",
                            ordinal = -2,
                            weightChars = 0L,
                            estimatedTokens = null,
                            sharePercent = 0.0,
                            itemId = null,
                            lineId = null,
                            preview = null,
                        ),
                    )
                }
                if (key == ContextInspectorBucketKey.ToolsAndMcp && observedToolNames.isNotEmpty()) {
                    val toolPreview = boundedPayloadPreview(observedToolNames.joinToString("\n"))
                    add(
                        ContextInspectorSegment(
                            id = "observed-tools",
                            bucket = key,
                            kind = ContextSegmentKind.Tools,
                            title = "",
                            ordinal = -1,
                            weightChars = 0L,
                            estimatedTokens = null,
                            sharePercent = 0.0,
                            itemId = null,
                            lineId = null,
                            preview = toolPreview,
                        ),
                    )
                }
                for (seg in kept) {
                    val tokens = estimateTokensFromChars(seg.weightChars)
                    val built = ContextInspectorSegment(
                        id = seg.id,
                        bucket = seg.bucket,
                        kind = seg.kind,
                        title = seg.title,
                        ordinal = seg.ordinal,
                        weightChars = seg.weightChars,
                        estimatedTokens = tokens,
                        sharePercent = shareOf(tokens),
                        itemId = seg.itemId,
                        lineId = seg.lineId,
                        preview = seg.toPreview(),
                    )
                    add(built)
                    if (key == ContextInspectorBucketKey.PersonaContext || key == ContextInspectorBucketKey.TurnsAndOutputs) {
                        if (built.hasPayload && (built.estimatedTokens ?: 0L) > 0L) allRankable += built
                    }
                }
                if (overflowChars > 0L) {
                    val overflowTokens = estimateTokensFromChars(overflowChars)
                    add(
                        ContextInspectorSegment(
                            id = "${key.name}-overflow",
                            bucket = key,
                            kind = ContextSegmentKind.Other,
                            title = "",
                            ordinal = Int.MAX_VALUE,
                            weightChars = overflowChars,
                            estimatedTokens = overflowTokens,
                            sharePercent = shareOf(overflowTokens),
                            itemId = null,
                            lineId = null,
                            preview = null,
                        ),
                    )
                }
            }

            val bucketTokens = rawBucketTokens[key]
            val unavailable = bucketTokens == null
            ContextInspectorBucket(
                key = key,
                estimatedTokens = bucketTokens,
                unavailable = unavailable,
                sharePercent = shareOf(bucketTokens),
                segments = finalSegments,
            )
        }

        val topSegments = allRankable
            .sortedWith(
                compareByDescending<ContextInspectorSegment> { it.estimatedTokens ?: 0L }
                    .thenByDescending { it.weightChars }
                    .thenBy { it.ordinal },
            )
            .take(CONTEXT_TOP_LIMIT)

        val validReported = contextTokens?.takeIf { it > 0L }
        val validWindow = contextWindow?.takeIf { it > 0L }
        val windowPercent = if (validReported != null && validWindow != null) {
            (validReported.toDouble() / validWindow.toDouble() * 100.0).roundToInt().coerceIn(0, 100)
        } else {
            null
        }

        return ContextInspection(
            buckets = buckets,
            topSegments = topSegments,
            loadedEstimatedTokens = loadedEstimatedTokens,
            reportedContextTokens = validReported,
            contextWindowTokens = validWindow,
            windowUsedPercent = windowPercent,
            hasOlder = hasOlder,
            limited = limited,
        )
    }
}
