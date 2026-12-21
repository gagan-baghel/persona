package persona.feature.assistant

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.ExternalDirection
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.core.contracts.api.LeaderCounts
import persona.core.designsystem.DIRECTIONS_MAX_VISIBLE_DEFAULT
import persona.core.designsystem.DIRECTIONS_MAX_VISIBLE_PRESETS
import persona.core.designsystem.normalizeDirectionsMaxVisible

class SidebarDirectionsFoldLogicTest {

    private fun direction(
        id: String,
        status: String = "idle",
        state: String? = null,
        backgroundWaiting: Boolean = false,
    ) = Session(
        machineId = "hub",
        sessionId = id,
        title = "Direction $id",
        status = status,
        state = state,
        backgroundWaiting = backgroundWaiting,
    )

    @Test fun normalizeDirectionsMaxVisibleClampsNonPositiveToDefault() {
        assertEquals(0, DIRECTIONS_MAX_VISIBLE_DEFAULT)
        assertEquals(listOf(0, 3, 5, 8, 10), DIRECTIONS_MAX_VISIBLE_PRESETS)
        assertEquals(0, normalizeDirectionsMaxVisible(0))
        assertEquals(0, normalizeDirectionsMaxVisible(-1))
        assertEquals(0, normalizeDirectionsMaxVisible(Int.MIN_VALUE))
        assertEquals(3, normalizeDirectionsMaxVisible(3))
        assertEquals(5, normalizeDirectionsMaxVisible(5))
        assertEquals(8, normalizeDirectionsMaxVisible(8))
        assertEquals(10, normalizeDirectionsMaxVisible(10))
    }

    @Test fun partitionVisibleDirectionsRespectsAllPresetsAndNoLimit() {
        val list = (1..12).map { direction("d$it") }

        val unlimited = partitionVisibleDirections(list, maxVisible = 0, expanded = false)
        assertEquals(list.map { it.sessionId }, unlimited.visible.map { it.sessionId })
        assertTrue(unlimited.hidden.isEmpty())
        assertFalse(unlimited.hasOverflow)

        val negative = partitionVisibleDirections(list, maxVisible = -3, expanded = false)
        assertEquals(12, negative.visible.size)
        assertFalse(negative.hasOverflow)

        for (limit in listOf(3, 5, 8, 10)) {
            val folded = partitionVisibleDirections(list, maxVisible = limit, expanded = false)
            assertEquals(list.take(limit).map { it.sessionId }, folded.visible.map { it.sessionId })
            assertEquals(list.drop(limit).map { it.sessionId }, folded.hidden.map { it.sessionId })
            assertTrue("Preset $limit should overflow 12 items", folded.hasOverflow)

            val expanded = partitionVisibleDirections(list, maxVisible = limit, expanded = true)
            assertEquals(list.map { it.sessionId }, expanded.visible.map { it.sessionId })
            assertTrue(expanded.hidden.isEmpty())
            assertTrue(expanded.hasOverflow)
        }

        val exactFit = partitionVisibleDirections(list.take(5), maxVisible = 5, expanded = false)
        assertEquals(5, exactFit.visible.size)
        assertTrue(exactFit.hidden.isEmpty())
        assertFalse(exactFit.hasOverflow)
    }

    @Test fun partitionVisibleDirectionsSurfacesActiveOverflowDirectionWithoutBreakingOrder() {
        val list = (1..6).map { direction("d$it") }

        // Active inside head: no duplication, tail stays intact.
        val headActive = partitionVisibleDirections(list, maxVisible = 3, expanded = false, activeId = "d2")
        assertEquals(listOf("d1", "d2", "d3"), headActive.visible.map { it.sessionId })
        assertEquals(listOf("d4", "d5", "d6"), headActive.hidden.map { it.sessionId })
        assertTrue(headActive.hasOverflow)

        // Active in overflow slice: surfaced at end of visible, remaining hidden preserve relative order.
        val tailActive = partitionVisibleDirections(list, maxVisible = 3, expanded = false, activeId = "d5")
        assertEquals(listOf("d1", "d2", "d3", "d5"), tailActive.visible.map { it.sessionId })
        assertEquals(listOf("d4", "d6"), tailActive.hidden.map { it.sessionId })
        assertTrue(tailActive.hasOverflow)

        // When active is the sole overflow direction, no empty overflow toggle remains.
        val soleOverflow = partitionVisibleDirections(list.take(4), maxVisible = 3, expanded = false, activeId = "d4")
        assertEquals(listOf("d1", "d2", "d3", "d4"), soleOverflow.visible.map { it.sessionId })
        assertTrue(soleOverflow.hidden.isEmpty())
        assertFalse(soleOverflow.hasOverflow)
    }

    @Test fun directionFoldedCountsFollowsPriorityOrderAndExternalSemantics() {
        val entries = listOf(
            // Own NeedsYou wins over working & unread.
            direction("d1", status = "blocked", state = "needs_you"),
            // LeaderCounts.needsYou wins over own working.
            direction("d2", status = "working", state = "working"),
            // Background waiting wins over working.
            direction("d3", status = "working", state = "working", backgroundWaiting = true),
            // Own working.
            direction("d4", status = "working", state = "working"),
            // LeaderCounts.running counts as working even when conversation is idle.
            direction("d5", status = "idle"),
            // Unread conversation.
            direction("d6", status = "done", state = "unread"),
            // Idle conversation contributes 0.
            direction("d7", status = "idle"),
            // External direction with fabricated own status must ignore own state and count only LeaderCounts.
            direction("ext1", status = "done", state = "unread"),
            direction("ext2", status = "idle"),
        )
        val counts = mapOf(
            "d2" to LeaderCounts(running = true, needsYou = 1),
            "d5" to LeaderCounts(running = true, needsYou = 0),
            "ext2" to LeaderCounts(running = true, needsYou = 0),
        )
        val tally = directionFoldedCounts(
            entries = entries,
            counts = counts,
            externalDirectionIds = setOf("ext1", "ext2"),
        )
        assertEquals(2, tally.needsYou)
        assertEquals(1, tally.backgroundWaiting)
        assertEquals(3, tally.working)
        assertEquals(1, tally.unread)
        assertTrue(tally.hasAny)

        val empty = directionFoldedCounts(listOf(direction("idle1")), emptyMap())
        assertFalse(empty.hasAny)
    }

    @Test fun activeDirectionIdMatchesDirectAndExternalDirections() {
        val d1 = direction("d1")
        val ext = direction("ext1")
        val target = SessionKey("mac-1", "agent-9")
        val groups = ConversationGroups(
            main = direction("main"),
            directions = listOf(d1, ext),
            externalDirections = mapOf("ext1" to ExternalDirection(machineId = target.machineId, sessionId = target.sessionId)),
        )

        assertEquals("d1", activeDirectionId(groups, d1.key, shadedPlace = null, merged = false, shadeConversations = true))
        assertNull(activeDirectionId(groups, d1.key, shadedPlace = AssistantSidebarShade.Inbox, merged = false, shadeConversations = false))
        assertEquals("ext1", activeDirectionId(groups, target, shadedPlace = null, merged = false, shadeConversations = true))
        assertEquals("ext1", activeDirectionId(groups, null, shadedPlace = AssistantSidebarShade.agent(target), merged = false, shadeConversations = false))
        assertNull(activeDirectionId(groups, target, shadedPlace = AssistantSidebarShade.agent(target), merged = true, shadeConversations = false))
    }
}
