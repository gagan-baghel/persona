package persona.core.domain

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import persona.core.contracts.api.CONVERSATION_GROUPS_MAX
import persona.core.contracts.api.ConversationGroup
import persona.core.contracts.api.ConversationGroupsSetting
import persona.core.contracts.api.ConversationTagFilters

class ConversationGroupingTest {
    private data class Chat(val id: String, val tags: List<String>? = null)

    @Test fun nextColorStartsAtBlueEndsAtGrayAndWraps() {
        val picked = mutableListOf<ConversationGroup>()
        repeat(10) { idx ->
            val color = nextConversationGroupColor(picked)
            picked += ConversationGroup("g$idx", color)
        }
        assertEquals(
            listOf("blue", "green", "amber", "orange", "pink", "purple", "teal", "gray", "blue", "green"),
            picked.map { it.color },
        )
    }

    @Test fun effectiveGroupsFallbackToFiltersWhenAbsentOrNullButRespectExplicitEmpty() {
        val filters = ConversationTagFilters(listOf(" Planning ", "Planning", "", "Trips"))
        val legacyProjected = effectiveConversationGroups(
            setting = ConversationGroupsSetting.Unsupported,
            tagFilters = filters,
            conditional = false,
        )
        assertEquals(
            listOf(ConversationGroup("Planning", "blue"), ConversationGroup("Trips", "green")),
            legacyProjected,
        )

        val explicitEmpty = effectiveConversationGroups(
            setting = ConversationGroupsSetting(emptyList(), supported = true),
            tagFilters = filters,
            conditional = true,
        )
        assertEquals(emptyList<ConversationGroup>(), explicitEmpty)

        val manyFilters = ConversationTagFilters((1..25).map { "t$it" })
        val capped = effectiveConversationGroups(
            setting = ConversationGroupsSetting(null, supported = true),
            tagFilters = manyFilters,
            conditional = true,
        )
        assertEquals(CONVERSATION_GROUPS_MAX, capped.size)
        assertEquals("t1", capped.first().tag)
        assertEquals("blue", capped.first().color)
    }

    @Test fun partitionAssignsEachChatToFirstMatchingGroupAndKeepsEmptyGroups() {
        val groups = listOf(
            ConversationGroup("Alpha", "blue"),
            ConversationGroup("Empty", "green"),
            ConversationGroup("Beta", "orange"),
        )
        val chats = listOf(
            Chat("c1", listOf("Beta", "Alpha")),
            Chat("c2", listOf("Beta", "misc")),
            Chat("c3", listOf("misc")),
            Chat("c4", null),
        )
        val partitioned = partitionConversationsByGroup(chats, groups, Chat::tags)
        assertEquals(listOf("Alpha", "Empty", "Beta"), partitioned.sections.map { it.group.tag })
        assertEquals(listOf("c1"), partitioned.sections[0].items.map { it.id })
        assertEquals(emptyList<String>(), partitioned.sections[1].items.map { it.id })
        assertEquals(listOf("c2"), partitioned.sections[2].items.map { it.id })
        assertEquals(listOf("c3", "c4"), partitioned.ungrouped.map { it.id })
        assertEquals("Alpha", conversationGroupOf(chats[0].tags, groups))
        assertNull(conversationGroupOf(chats[2].tags, groups))
    }

    @Test fun movedTagsReplaceOtherGroupTagsPreserveOrdinaryTagsAndEnforceTenTagLimit() {
        val groups = listOf(ConversationGroup("Work", "blue"), ConversationGroup("Home", "green"))
        assertEquals(
            listOf("urgent", "Home"),
            movedConversationGroupTags(listOf("Work", "urgent"), groups, "Home"),
        )
        assertEquals(
            listOf("urgent"),
            movedConversationGroupTags(listOf("Work", "urgent"), groups, ""),
        )
        val tenOrdinary = (1..10).map { "tag$it" }
        assertNull(movedConversationGroupTags(tenOrdinary, groups, "Work"))
    }

    @Test fun renameReorderValidationSuggestionsAndJoiningCountWork() {
        assertEquals(
            listOf("alpha", "Next", "beta"),
            renamedConversationGroupTags(listOf("alpha", "Old", "beta", "Next"), "Old", "Next"),
        )
        assertNull(renamedConversationGroupTags(listOf("alpha"), "Old", "Next"))

        val groups = listOf(
            ConversationGroup("One", "blue"),
            ConversationGroup("Two", "green"),
            ConversationGroup("Three", "amber"),
        )
        assertEquals(
            listOf("Two", "One", "Three"),
            moveConversationGroupTo(groups, "Two", 0).map { it.tag },
        )

        assertEquals(ConversationGroupNameProblem.Empty, validateConversationGroupName("   ", groups))
        assertEquals(
            ConversationGroupNameProblem.TooLong,
            validateConversationGroupName("a".repeat(33), groups),
        )
        assertNull(validateConversationGroupName("🐈".repeat(32), groups))
        assertEquals(
            ConversationGroupNameProblem.Taken,
            validateConversationGroupName("Two", groups, editingTag = "One"),
        )
        assertNull(validateConversationGroupName("One", groups, editingTag = "One"))

        val chats = listOf(
            Chat("target", listOf("notes")),
            Chat("ungrouped-1", listOf("notes", "ideas")),
            Chat("already-grouped", listOf("One", "notes")),
        )
        assertEquals(listOf("ideas", "notes"), ungroupedTagsInUse(chats, groups, Chat::tags))
        assertEquals(
            1,
            countOtherUngroupedChatsJoining(chats, "target", groups, "notes", Chat::id, Chat::tags),
        )
    }
}
