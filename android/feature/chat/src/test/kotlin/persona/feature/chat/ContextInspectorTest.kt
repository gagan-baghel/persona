package persona.feature.chat

import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.CompactBoundary
import persona.core.contracts.Fold
import persona.core.contracts.Injected
import persona.core.contracts.Item
import persona.core.domain.lines.ChatLine
import persona.core.domain.lines.ChatRow
import persona.core.domain.lines.ChatTurn
import persona.core.domain.lines.LineItem
import persona.core.domain.lines.ToolCall
import persona.core.domain.lines.WorkItem

class ContextInspectorTest {

    private fun item(
        id: String,
        text: String? = "",
        role: String = "user",
        kind: String = "text",
        toolUseId: String? = null,
        toolName: String? = null,
        toolInput: kotlinx.serialization.json.JsonElement? = null,
        withdrawn: Boolean = false,
        supervisionUser: Boolean? = null,
        fold: Fold? = null,
        wake: Boolean? = null,
        compact: CompactBoundary? = null,
        injected: Injected? = null,
    ) = Item(
        id = id,
        role = role,
        kind = kind,
        text = text,
        toolUseId = toolUseId,
        toolName = toolName,
        toolInput = toolInput,
        withdrawn = withdrawn,
        supervisionUser = supervisionUser,
        fold = fold,
        wake = wake,
        compact = compact,
        injected = injected,
    )

    private fun rowLine(item: Item, type: String = "user"): ChatLine.Row =
        ChatLine.Row(ChatRow(type = type, item = LineItem(item)))

    @Test
    fun emptyItemsStaysEmptyAndNeverFabricatesServerPrompts() {
        val inspection = ContextInspector.build(items = emptyList(), lines = emptyList())
        assertTrue(inspection.isEmpty)
        assertEquals(0L, inspection.loadedEstimatedTokens)
        assertNull(inspection.reportedContextTokens)
        assertNull(inspection.contextWindowTokens)
        assertNull(inspection.windowUsedPercent)
        assertTrue(inspection.topSegments.isEmpty())

        val sys = inspection.bucket(ContextInspectorBucketKey.SystemAndRules)
        assertTrue(sys.unavailable)
        assertNull(sys.estimatedTokens)
        assertEquals(1, sys.segments.size)
        assertEquals(ContextSegmentKind.Runtime, sys.segments.first().kind)
        assertFalse(sys.segments.first().hasPayload)
        assertFalse(sys.segments.first().canJump)

        val tools = inspection.bucket(ContextInspectorBucketKey.ToolsAndMcp)
        assertTrue(tools.unavailable)
        assertNull(tools.estimatedTokens)
        assertEquals(1, tools.segments.size)
        assertEquals(ContextSegmentKind.Runtime, tools.segments.first().kind)
        assertFalse(tools.segments.first().hasPayload)
    }

    @Test
    fun attributesCategoriesPairsToolOutputsSortsDescendingAndSeparatesWindowUsage() {
        val sysItem = item("sys-1", "Workspace policy note", role = "system")
        val userItem = item(
            "u-1",
            """<persona-context kind="memory" title="Release notes">Ship checklist</persona-context>Please check the build log.""",
            role = "user",
        )
        val thinkItem = item("th-1", "Analyzing test failures across modules.", role = "assistant", kind = "thinking")
        val toolUse = item(
            id = "tu-1",
            text = "",
            role = "assistant",
            kind = "tool_use",
            toolUseId = "call-read",
            toolName = "Read",
            toolInput = buildJsonObject { put("path", "android/build.gradle.kts") },
        )
        val toolResult = item(
            id = "tr-1",
            text = "R".repeat(800),
            role = "user",
            kind = "tool_result",
            toolUseId = "call-read",
        )
        val answerItem = item("a-1", "Everything compiles cleanly.", role = "assistant")
        val injectedItem = item(
            id = "inj-1",
            text = "",
            role = "user",
            kind = "text",
            injected = Injected(title = "Task brief", line = "Line one", detail = "Detail two"),
        )
        val recapItem = item("rec-1", "Compaction summary", role = "system", kind = "recap")

        val lines = listOf(
            rowLine(sysItem, "notice"),
            rowLine(userItem, "user"),
            ChatLine.Work(
                id = "work-1",
                steps = listOf(
                    WorkItem.Thought(LineItem(thinkItem)),
                    WorkItem.Tool(ToolCall(use = LineItem(toolUse), result = LineItem(toolResult), images = emptyList())),
                ),
                live = false,
                start = null,
                end = null,
                open = false,
            ),
            rowLine(answerItem, "reply"),
            rowLine(injectedItem, "injected"),
            ChatLine.Recaps(listOf(LineItem(recapItem))),
        )

        val inspection = ContextInspector.build(
            items = listOf(sysItem, userItem, thinkItem, toolUse, toolResult, answerItem, injectedItem, recapItem),
            lines = lines,
            contextTokens = 48_000L,
            contextWindow = 200_000L,
        )

        assertFalse(inspection.isEmpty)
        assertEquals(48_000L, inspection.reportedContextTokens)
        assertEquals(200_000L, inspection.contextWindowTokens)
        assertEquals(24, inspection.windowUsedPercent)
        assertTrue(inspection.loadedEstimatedTokens > 0L)
        assertTrue(inspection.loadedEstimatedTokens < 48_000L)

        // System & rules keeps runtime unavailable marker plus visible system text
        val sysBucket = inspection.bucket(ContextInspectorBucketKey.SystemAndRules)
        assertFalse(sysBucket.unavailable)
        assertTrue(sysBucket.segments.any { it.kind == ContextSegmentKind.Runtime && !it.hasPayload })
        val sysSeg = sysBucket.segments.first { it.kind == ContextSegmentKind.System }
        assertEquals("sys-1", sysSeg.itemId)
        assertTrue(sysSeg.canJump)

        // Tools & MCP records observed tools without double-counting tool payloads
        val toolsBucket = inspection.bucket(ContextInspectorBucketKey.ToolsAndMcp)
        assertTrue(toolsBucket.unavailable)
        val observed = toolsBucket.segments.first { it.kind == ContextSegmentKind.Tools }
        assertEquals("Read", observed.preview?.text)
        assertFalse(observed.canJump)

        // Persona context captures leading tag, injected item, and recap
        val ctxBucket = inspection.bucket(ContextInspectorBucketKey.PersonaContext)
        assertEquals(3, ctxBucket.segments.size)
        assertTrue(ctxBucket.segments.any { it.kind == ContextSegmentKind.Context && it.title == "Release notes" && it.itemId == "u-1" && it.canJump })
        assertTrue(ctxBucket.segments.any { it.kind == ContextSegmentKind.Context && it.title == "Task brief" && it.preview?.text == "Line one\nDetail two" })
        assertTrue(ctxBucket.segments.any { it.kind == ContextSegmentKind.Recovery && it.itemId == "rec-1" && it.canJump })

        // Turns & outputs merges tool_use + tool_result and sorts descending by estimated tokens
        val turnsBucket = inspection.bucket(ContextInspectorBucketKey.TurnsAndOutputs)
        assertEquals(4, turnsBucket.segments.size)
        assertEquals(ContextSegmentKind.Tool, turnsBucket.segments.first().kind)
        assertEquals("Read", turnsBucket.segments.first().title)
        assertEquals("tu-1", turnsBucket.segments.first().itemId)
        assertEquals("work-1/tu-1", turnsBucket.segments.first().lineId)
        assertTrue(turnsBucket.segments.first().canJump)
        assertTrue(turnsBucket.segments.first().preview?.text?.contains("android/build.gradle.kts") == true)
        assertTrue(turnsBucket.segments.first().preview?.text?.contains("RRRR") == true)
        assertTrue(turnsBucket.segments.any { it.kind == ContextSegmentKind.Thinking && it.itemId == "th-1" && it.canJump })
        assertTrue(turnsBucket.segments.any { it.kind == ContextSegmentKind.User && it.preview?.text == "Please check the build log." })
        val tokenCounts = turnsBucket.segments.map { it.estimatedTokens ?: 0L }
        assertEquals(tokenCounts.sortedDescending(), tokenCounts)

        // Top segments ranked descending
        assertEquals("tu-1", inspection.topSegments.first().itemId)
    }

    @Test
    fun excludesUnknownWithdrawnInternalAndSecretToolsSafely() {
        val normal = item("ok", "Visible message", role = "user")
        val unknown = item("unk", "Unknown kind payload", role = "assistant", kind = "unknown")
        val withdrawn = item("wd", "Withdrawn secret text", role = "user", withdrawn = true)
        val supervised = item("sup", "Supervised internal", role = "user", supervisionUser = true)
        val folded = item("fld", "Fold summary", role = "system", kind = "fold", fold = Fold(items = 2, tools = 1, thoughts = 0, throughSeq = 4, throughId = "x"))
        val wake = item("wk", "Wake notice", role = "system", kind = "notice", wake = true)
        val image = item("img", "Image caption", role = "user", kind = "image")
        val secretCall = item("sec-use", "", role = "assistant", kind = "tool_use", toolUseId = "sec-1", toolName = "mcp__persona__secret_run", toolInput = buildJsonObject { put("secret", "top-secret-token") })
        val secretRes = item("sec-res", "secret-output-value", role = "user", kind = "tool_result", toolUseId = "sec-1")

        val inspection = ContextInspector.build(
            items = listOf(normal, unknown, withdrawn, supervised, folded, wake, image, secretCall, secretRes),
            lines = listOf(rowLine(normal, "user")),
        )

        val allPreviewText = inspection.buckets
            .flatMap { it.segments }
            .mapNotNull { it.preview?.text }
            .joinToString("\n")

        assertTrue(allPreviewText.contains("Visible message"))
        assertFalse(allPreviewText.contains("Unknown kind payload"))
        assertFalse(allPreviewText.contains("Withdrawn secret text"))
        assertFalse(allPreviewText.contains("Supervised internal"))
        assertFalse(allPreviewText.contains("top-secret-token"))
        assertFalse(allPreviewText.contains("secret-output-value"))
        assertFalse(allPreviewText.contains("secret_run"))
        assertEquals(1, inspection.topSegments.size)
        assertEquals("ok", inspection.topSegments.single().itemId)
    }

    @Test
    fun boundsLongTextByCharsAndLinesAndSurrogateSafeUnicodeAndDeepJson() {
        val longChars = "a".repeat(CONTEXT_PREVIEW_CHAR_LIMIT - 1) + "\uD83D\uDE80" + "tail"
        val charPreview = boundedPayloadPreview(longChars)
        assertTrue(charPreview.truncated)
        assertEquals(CONTEXT_PREVIEW_CHAR_LIMIT - 1, charPreview.text.length)
        assertFalse(Character.isHighSurrogate(charPreview.text.last()))

        val manyLines = (1..250).joinToString("\n") { "line-$it" }
        val linePreview = boundedPayloadPreview(manyLines)
        assertTrue(linePreview.truncated)
        assertEquals(CONTEXT_PREVIEW_LINE_LIMIT, linePreview.lineCount)
        assertTrue(linePreview.text.contains("line-120"))
        assertFalse(linePreview.text.contains("line-121"))

        var deep: kotlinx.serialization.json.JsonElement = JsonPrimitive("beyond")
        repeat(12) { deep = JsonObject(mapOf("nested" to deep)) }
        val deepPreview = boundedJsonPreview(deep)
        assertTrue(deepPreview.truncated)
        assertFalse(deepPreview.text.contains("beyond"))

        val hugeArray = buildJsonArray {
            repeat(500) { add(JsonPrimitive(it)) }
        }
        val arrayPreview = boundedJsonPreview(hugeArray)
        assertTrue(arrayPreview.truncated)
        assertTrue(arrayPreview.charCount <= CONTEXT_PREVIEW_CHAR_LIMIT)
    }

    @Test
    fun capsSegmentsPerBucketAndPreservesTotalsInOverflowSummary() {
        val items = (1..100).map { i ->
            item("m-$i", "x".repeat(i * 12), role = "user")
        }
        val inspection = ContextInspector.build(items = items, lines = emptyList())
        assertTrue(inspection.limited)
        val turns = inspection.bucket(ContextInspectorBucketKey.TurnsAndOutputs)
        assertEquals(CONTEXT_SEGMENT_LIMIT + 1, turns.segments.size)
        val overflow = turns.segments.last()
        assertEquals(ContextSegmentKind.Other, overflow.kind)
        assertFalse(overflow.hasPayload)
        assertFalse(overflow.canJump)
        assertNotNull(overflow.estimatedTokens)
        assertTrue(overflow.estimatedTokens!! > 0L)
        // Heaviest item is first
        assertEquals("m-100", turns.segments.first().itemId)
        assertEquals(CONTEXT_TOP_LIMIT, inspection.topSegments.size)
        assertEquals("m-100", inspection.topSegments.first().itemId)
    }

    @Test
    fun ambiguousOrMissingLocatorsDegradeSafelyAndCanonicalAliasesResolve() {
        val locators = mutableMapOf<String, String>()
        registerContextLocator(locators, "dup", "row-1")
        registerContextLocator(locators, "dup", "row-2")
        registerContextLocator(locators, "same", "row-3")
        registerContextLocator(locators, "same", "row-3")
        assertEquals("", locators["dup"])
        assertEquals("row-3", locators["same"])

        val visibleItem = item("canonical-id", "Visible with alias", role = "user")
        val missingItem = item("offscreen-id", "Not in current lines", role = "assistant")
        val visibleLine = ChatLine.Row(ChatRow(type = "user", item = LineItem(item("display-id", "Visible with alias"))), contentKey = "display-id")

        val inspection = ContextInspector.build(
            items = listOf(visibleItem, missingItem),
            lines = listOf(visibleLine),
            canonicalItemIds = mapOf("display-id" to "canonical-id"),
        )
        val turns = inspection.bucket(ContextInspectorBucketKey.TurnsAndOutputs)
        val canonicalSeg = turns.segments.first { it.itemId == "canonical-id" }
        val missingSeg = turns.segments.first { it.itemId == "offscreen-id" }

        assertTrue(canonicalSeg.canJump)
        assertEquals("display-id", canonicalSeg.lineId)
        assertFalse(missingSeg.canJump)
        assertNull(missingSeg.lineId)
        assertTrue(missingSeg.hasPayload)
    }

    @Test
    fun inlineContextTagStaysLiteralInUserMessage() {
        val tag = """<persona-context kind="memory">abc</persona-context>"""
        val quoted = item("u-inline", "Please explain $tag in detail", role = "user")
        val inspection = ContextInspector.build(items = listOf(quoted), lines = listOf(rowLine(quoted)))

        assertTrue(inspection.bucket(ContextInspectorBucketKey.PersonaContext).segments.isEmpty())
        val userSeg = inspection.bucket(ContextInspectorBucketKey.TurnsAndOutputs).segments.single()
        assertEquals("Please explain $tag in detail", userSeg.preview?.text)
    }

    @Test
    fun locatorsStayStrictlyConsistentWithMessageJumpStepAcrossWakesTwoPassPriorityAndAliases() {
        val wakeReply = item("wake-reply", "Background wake drawer reply", role = "assistant")
        val sharedNarration = item("shared-1", "Visible reply also referenced in work", role = "assistant")
        val collapsedToolUse = item("work-tool", "", role = "assistant", kind = "tool_use", toolUseId = "c-1", toolName = "Read")
        val collapsedToolRes = item("work-res", "output body", role = "user", kind = "tool_result", toolUseId = "c-1")
        val remappedOriginal = item("orig-only", "Original ID mapped to absent display ID", role = "user")
        val remappedFound = item("canonical-ok", "Canonical item mapped to visible display ID", role = "user")
        val rowDisplay = item("display-ok", "Canonical item mapped to visible display ID", role = "user")

        val emptyTurn = ChatTurn(
            id = "turn-wakes",
            users = emptyList(),
            process = emptyList(),
            answer = null,
            trailing = emptyList(),
            wakes = emptyList(),
            afterWake = emptyList(),
            tail = emptyList(),
            ordered = emptyList(),
            start = null,
            end = null,
        )

        val lines = listOf(
            // Wake drawer is not traversed by searchTarget -> must NOT be jumpable
            ChatLine.Wakes(turn = emptyTurn, live = false, drawer = listOf(rowLine(wakeReply, "reply"))),
            // Present in BOTH visible Row (Pass 1) and collapsed Work (Pass 2) -> Pass 1 wins, remains jumpable
            ChatLine.Row(ChatRow(type = "reply", item = LineItem(sharedNarration)), contentKey = "shared-row-key"),
            ChatLine.Work(
                id = "work-group",
                steps = listOf(
                    WorkItem.Narration(LineItem(sharedNarration)),
                    WorkItem.Tool(ToolCall(use = LineItem(collapsedToolUse), result = LineItem(collapsedToolRes), images = emptyList())),
                ),
                live = false,
                start = null,
                end = null,
                open = false,
            ),
            // Raw orig-only exists in lines, but canonicalItemIds redirects orig-only -> absent-display-id
            rowLine(remappedOriginal, "user"),
            // Visible display-ok represents canonical-ok
            rowLine(rowDisplay, "user"),
        )
        val canonicalItemIds = mapOf(
            "absent-display-id" to "orig-only",
            "display-ok" to "canonical-ok",
        )

        val inspection = ContextInspector.build(
            items = listOf(wakeReply, sharedNarration, collapsedToolUse, collapsedToolRes, remappedOriginal, remappedFound),
            lines = lines,
            canonicalItemIds = canonicalItemIds,
        )
        val allSegments = inspection.buckets.flatMap { it.segments }

        // 1. Wakes drawer entry must not claim jumpability
        val wakeSeg = allSegments.first { it.itemId == "wake-reply" }
        assertFalse(wakeSeg.canJump)
        assertNull(wakeSeg.lineId)
        assertEquals(
            MessageJumpStep.NotFound,
            messageJumpStep(lines, "wake-reply", expanded = emptySet(), hasOlder = false, pages = 0, canonicalItemIds = canonicalItemIds),
        )

        // 2. Visible Row + Work duplicate keeps Pass 1 Row target and stays jumpable
        val sharedSeg = allSegments.first { it.itemId == "shared-1" }
        assertTrue(sharedSeg.canJump)
        assertEquals("shared-row-key", sharedSeg.lineId)

        // 3. No fallback to locators[itemId] when canonical displayId is absent from lines
        val remappedAbsentSeg = allSegments.first { it.itemId == "orig-only" }
        assertFalse(remappedAbsentSeg.canJump)
        assertNull(remappedAbsentSeg.lineId)
        assertEquals(
            MessageJumpStep.NotFound,
            messageJumpStep(lines, "orig-only", expanded = emptySet(), hasOlder = false, pages = 0, canonicalItemIds = canonicalItemIds),
        )

        // 4. Canonical alias present in lines is jumpable
        val remappedOkSeg = allSegments.first { it.itemId == "canonical-ok" }
        assertTrue(remappedOkSeg.canJump)
        assertEquals("display-ok", remappedOkSeg.lineId)

        // 5. Every jumpable segment strictly resolves to Scroll or Expand in messageJumpStep (never NotFound/LoadOlder)
        val jumpable = allSegments.filter { it.canJump }
        assertEquals(setOf("shared-1", "work-tool", "canonical-ok"), jumpable.mapNotNull { it.itemId }.toSet())
        for (seg in jumpable) {
            val step = messageJumpStep(
                lines = lines,
                itemId = seg.itemId!!,
                expanded = emptySet(),
                hasOlder = true,
                pages = 0,
                canonicalItemIds = canonicalItemIds,
            )
            assertTrue(
                "Expected Scroll or Expand for ${seg.itemId}, got $step",
                step is MessageJumpStep.Scroll || step is MessageJumpStep.Expand,
            )
        }
    }
}
