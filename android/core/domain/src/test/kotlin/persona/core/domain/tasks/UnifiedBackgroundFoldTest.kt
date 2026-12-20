package persona.core.domain.tasks

import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Item
import persona.core.contracts.MessageSource
import persona.core.contracts.ModelRefusal
import persona.core.domain.lines.ChatLine
import persona.core.domain.lines.LineItem
import persona.core.domain.lines.LineOptions
import persona.core.domain.lines.chatLines

/** #35466: heterogeneous unified background coalescing, settled-approval collapse and fail-visible boundaries. */
class UnifiedBackgroundFoldTest {
    private fun user(n: Int, text: String, source: MessageSource? = null) =
        Item("u$n", n, ts = "2026-12-20T10:00:${n.toString().padStart(2, '0')}Z", role = "user", kind = "text",
            text = text, source = source)
    private fun reply(n: Int, text: String = "Done") =
        Item("a$n", n, role = "assistant", kind = "text", text = text)
    private fun use(n: Int, tool: String, input: kotlinx.serialization.json.JsonObject? = null) =
        Item("use$n", n, role = "assistant", kind = "tool_use", toolUseId = "call$n", toolName = tool, toolInput = input)
    private fun result(n: Int, call: Int, text: String = "ok", error: Boolean? = null) =
        Item("res$n", n, role = "user", kind = "tool_result", toolUseId = "call$call", text = text, isError = error)

    private fun project(items: List<Item>, folding: BackgroundFolding = BackgroundFolding(unified = true)): List<ChatLine> =
        AssistantConversation.project(chatLines(items.map(::LineItem), LineOptions()).lines, items, folding).foreground

    private fun groups(lines: List<ChatLine>): List<UnifiedBackgroundGroup> =
        lines.mapNotNull { (it as? ChatLine.Extra)?.payload as? UnifiedBackgroundGroup }

    private fun rounds(lines: List<ChatLine>): List<BackgroundRound> =
        lines.mapNotNull { (it as? ChatLine.Extra)?.payload as? BackgroundRound }

    @Test fun heterogeneousRoundsBetweenTwoUserMessagesCoalesceIntoOneGroupWithBreakdown() {
        val conv = MessageSource("conversation", "c2", "Release plan")
        val patrol = MessageSource("patrol", title = "Daily check")
        val items = listOf(
            user(1, "My question"), reply(2),
            user(3, "Check the build", conv), use(4, "Bash"), result(5, 4), reply(6, "Build green"),
            user(7, "Daily check", patrol), reply(8, "All quiet"),
            user(9, "Next question"), reply(10),
        )
        val group = groups(project(items)).single()
        assertEquals(2, group.count)
        assertEquals(listOf(BackgroundFoldCategories.CONVERSATION, BackgroundFoldCategories.PATROL),
            group.counts.map { it.kind })
        assertEquals(listOf(1, 1), group.counts.map { it.count })
        // The individual round headers are not emitted while the group is collapsed.
        assertTrue(rounds(project(items)).isEmpty())
        // The real user messages stay in the stream around the group.
        val lines = project(items)
        val groupIndex = lines.indexOfFirst { (it as? ChatLine.Extra)?.payload is UnifiedBackgroundGroup }
        assertTrue(groupIndex > 0)
        assertEquals("u9", lines[groupIndex + 1].id)
    }

    @Test fun separateRunsAroundRealUserMessagesBecomeSeparateGroups() {
        val conv = MessageSource("conversation", "c2", "Plan")
        val patrol = MessageSource("patrol", title = "Patrol")
        val items = listOf(
            user(1, "First"),
            user(2, "Background one", conv), reply(3),
            user(4, "Background two", patrol), reply(5),
            user(6, "Real reply question"), reply(7),
            user(8, "Background three", conv), reply(9),
            user(10, "Background four", patrol), reply(11),
            user(12, "Done"),
        )
        val all = project(items)
        val groups = groups(all)
        assertEquals(2, groups.size)
        assertEquals(2, groups[0].count)
        assertEquals(2, groups[1].count)
        // A real user message sits between the two group rows.
        fun ChatLine.isGroup() = (this as? ChatLine.Extra)?.payload is UnifiedBackgroundGroup
        val firstGroup = all.indexOfFirst { it.isGroup() }
        val secondGroup = all.drop(firstGroup + 1).indexOfFirst { it.isGroup() } + firstGroup + 1
        assertTrue(firstGroup < secondGroup)
        assertTrue(all.subList(firstGroup, secondGroup).any { it.id == "u6" })
    }

    @Test fun settledAskUserRoundIsClassifiedSettledApprovalAndCollapsesIntoGroup() {
        val conv = MessageSource("conversation", "c2", "Release")
        val patrol = MessageSource("patrol", title = "Patrol")
        val settledAsk = buildJsonObject { put("interaction_id", "ia-1") }
        val items = listOf(
            user(1, "Go"),
            user(2, "Approve the release", conv),
            use(3, "ask_user", buildJsonObject { put("question", "Ship it?") }),
            result(4, 3, settledAsk.toString()),
            use(5, "Bash"), result(6, 5),
            user(7, "Daily patrol", patrol), reply(8),
            user(9, "Thanks"),
        )
        val category = unifiedRoundCategory(
            items.filter { it.seq in 2..6 },
            items.filter { it.kind == "tool_result" }.associateBy { it.toolUseId!! },
            conv, ActivePendingSignals(),
        )
        assertEquals(BackgroundFoldCategories.SETTLED_APPROVAL, category)
        val group = groups(project(items)).single()
        assertEquals(2, group.count)
        assertEquals(BackgroundFoldCategories.SETTLED_APPROVAL, group.counts.first { it.kind == BackgroundFoldCategories.SETTLED_APPROVAL }.kind)
        assertEquals(1, group.counts.first { it.kind == BackgroundFoldCategories.SETTLED_APPROVAL }.count)
    }

    @Test fun pendingAskUserWithoutResultStaysFailVisible() {
        val conv = MessageSource("conversation", "c2", "Release")
        val items = listOf(
            user(1, "Go"),
            user(2, "Approve?", conv),
            use(3, "ask_user", buildJsonObject { put("question", "Ship it?") }),
            user(4, "Next"),
        )
        val category = unifiedRoundCategory(
            items.filter { it.seq in 2..3 },
            emptyMap(), conv, ActivePendingSignals(),
        )
        assertNull(category)
        val lines = project(items)
        assertTrue("The waiting round must be promoted, not grouped", groups(lines).isEmpty())
        assertTrue("The pending user/ask line stays visible", lines.any { it.id == "u2" })
    }

    @Test fun pendingAskUserWithActiveInteractionIdStaysFailVisible() {
        val conv = MessageSource("conversation", "c2", "Release")
        val receipt = buildJsonObject { put("interaction_id", "ia-live") }.toString()
        val ordered = listOf(
            user(2, "Approve?", conv),
            use(3, "ask_user"), result(4, 3, receipt),
        )
        val results = ordered.filter { it.kind == "tool_result" }.associateBy { it.toolUseId!! }
        assertNull(unifiedRoundCategory(ordered, results, conv, ActivePendingSignals(activeInteractionIds = setOf("ia-live"))))
        assertEquals(
            BackgroundFoldCategories.SETTLED_APPROVAL,
            unifiedRoundCategory(ordered, results, conv, ActivePendingSignals(activeInteractionIds = setOf("other"))),
        )
    }

    @Test fun urgentCallAndRefusalAlwaysStayOwnerVisible() {
        val conv = MessageSource("conversation", "c2", "On-call")
        val urgent = listOf(user(2, "Call", conv), use(3, "urgent_call"))
        // urgent_call is an explicit ring and always stays expanded.
        assertEquals("owner", roundSignal(urgent, emptyMap(), ActivePendingSignals()))

        val refusal = listOf(user(2, "Do it", conv),
            Item("r3", 3, role = "assistant", kind = "text", text = "I can't", modelRefusal = ModelRefusal()))
        assertEquals("owner", roundSignal(refusal, emptyMap(), ActivePendingSignals()))
    }

    @Test fun serverFoldCountsTolerateUnknownKindsAndMissingCategories() {
        val fold = persona.core.contracts.Fold(
            scope = "background", rounds = 3,
            categories = listOf(
                persona.core.contracts.FoldCategoryCount("patrol", 2),
                persona.core.contracts.FoldCategoryCount("future_kind", 1),
            ),
        )
        val counts = serverFoldCounts(fold)
        assertEquals(listOf("patrol", "notice"), counts.map { it.kind })
        assertEquals(3, counts.sumOf { it.count })
        assertEquals(3, serverFoldRounds(fold))

        val empty = persona.core.contracts.Fold(scope = "background")
        assertEquals(1, serverFoldRounds(empty))
        assertEquals(listOf(BackgroundFoldCategories.SUPERVISION), serverFoldCounts(empty).map { it.kind })
    }

    @Test fun continuationCursorFollowsMoreAndStopsAtTheBoundary() {
        assertEquals(6, backgroundFoldNextFromSeq(currentFrom = 1, throughSeq = 10, lastSeq = 5, more = true))
        assertNull(backgroundFoldNextFromSeq(1, 10, 5, more = false))
        assertNull(backgroundFoldNextFromSeq(1, 10, 10, more = true))
        // A cursor that did not move past the current from must not spin.
        assertNull(backgroundFoldNextFromSeq(5, 10, 4, more = true))
        assertNull(backgroundFoldNextFromSeq(1, 10, null, more = true))
    }

    @Test fun serverBackgroundFoldPlaceholderProjectsAsLazyServerFoldMember() {
        val foldItem = Item(
            "bgfold1#0", 20, role = "assistant", kind = "fold",
            fold = persona.core.contracts.Fold(
                throughSeq = 40, scope = "background", rounds = 2,
                categories = listOf(persona.core.contracts.FoldCategoryCount("patrol", 2)),
            ),
        )
        // A real user message frames the tail run; the server fold is the background activity in it.
        val items = listOf(user(1, "Question"), reply(2), foldItem)
        val lines = project(items)
        val serverFolds = lines.mapNotNull { (it as? ChatLine.Extra)?.payload as? UnifiedFoldMember.ServerFold }
        // Either a standalone ServerFold row or a group containing it; the placeholder must not render as raw work.
        val groupWithServer = groups(lines).flatMap { g ->
            g.members.filterIsInstance<UnifiedFoldMember.ServerFold>()
        }
        assertTrue(serverFolds.isNotEmpty() || groupWithServer.isNotEmpty())
        val member = (serverFolds + groupWithServer).single()
        assertEquals("bgfold1#0", member.id)
        assertEquals(2, member.count)
        assertEquals(BackgroundFoldCategories.PATROL, member.categories.single().kind)
    }

    @Test fun groupOpenStateHonorsGroupAndMemberIds() {        val member = UnifiedFoldMember.Round(
            BackgroundRound("bg-u2", MessageSource("patrol"), live = false, open = false, lines = emptyList()),
            BackgroundFoldCategories.PATROL,
        )
        val closed = coalesceUnifiedGroups(listOf(member))
        assertFalse(closed.single().open)
        val byGroup = coalesceUnifiedGroups(listOf(member), openIds = setOf(closed.single().id))
        assertTrue(byGroup.single().open)
        val byMember = coalesceUnifiedGroups(listOf(member), revealId = "bg-u2")
        assertTrue(byMember.single().open)
        assertNotNull(unifiedGroupId("bg-u2"))
    }
}
