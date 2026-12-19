package persona.core.domain.inbox

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.InboxFolderBy
import persona.core.contracts.InboxFolders

class InboxFolderFilteringTest {
    private val items = listOf(
        InboxItem(id = "a", title = "Engine alert", tier = "action", folder = "work/alerts/engine", folderBy = InboxFolderBy.MODEL),
        InboxItem(id = "b", title = "CI done", tier = "fyi", doneAt = "2026-11-09T09:00:00Z", folder = "work/alerts/ci", folderBy = InboxFolderBy.USER),
        InboxItem(id = "c", title = "Review PR", tier = "fyi", folder = "work/reviews", folderBy = InboxFolderBy.MODEL),
        InboxItem(id = "d", title = "Workshop note", tier = "action", folder = "workshop/notes", folderBy = InboxFolderBy.MODEL),
        InboxItem(id = "e", title = "Unfiled item", tier = "action", folder = null),
        InboxItem(id = "f", title = "Manual unfiled", tier = "fyi", doneAt = "2026-11-09T09:05:00Z", folder = "", folderBy = InboxFolderBy.USER),
    )

    private val waitingAgent = InboxInteraction(
        id = "ix1",
        machineId = "m1",
        sessionId = "s1",
        createdAt = "2026-11-09T09:00:00Z",
        sessionTitle = "Release prep",
        title = "Approve plan",
    )

    @Test fun filtersItemsByFolderPrefixAndExcludesWaitingAgentsWhenFolderActive() {
        val root = buildInboxList(items, interactions = listOf(waitingAgent), settings = InboxListSettings(folder = ""))
        val rootActionIds = root.groups.first { it.id == "action" }.rows.map { it.id }
        assertTrue("ix1" in rootActionIds)
        assertTrue("a" in rootActionIds && "d" in rootActionIds && "e" in rootActionIds)

        val work = buildInboxList(items, interactions = listOf(waitingAgent), settings = InboxListSettings(folder = "work"))
        assertEquals(listOf("a"), work.groups.first { it.id == "action" }.rows.map { it.id })
        assertEquals(listOf("c"), work.groups.first { it.id == "fyi" }.rows.map { it.id })
        assertEquals(listOf("b"), work.groups.first { it.id == "done" }.rows.map { it.id })

        val unfiled = buildInboxList(
            items,
            interactions = listOf(waitingAgent),
            settings = InboxListSettings(folder = InboxFolders.UNFILED_FILTER),
        )
        assertEquals(listOf("e"), unfiled.groups.first { it.id == "action" }.rows.map { it.id })
        assertEquals(listOf("f"), unfiled.groups.first { it.id == "done" }.rows.map { it.id })
        assertTrue(unfiled.groups.none { it.id == "fyi" })
    }

    @Test fun inboxBarTreatsFolderFilterAsNarrowedForDoneDaysAndEmptyState() {
        val emptyWorkSettings = InboxListSettings(folder = "work/empty")
        val emptyResult = buildInboxList(items, interactions = listOf(waitingAgent), settings = emptyWorkSettings)
        val bar = InboxBar.bar(emptyResult.groups, InboxBar.ACTION, emptyWorkSettings, doneDays = 10)
        assertEquals(InboxBar.Empty.Filtered, bar.empty)
        assertTrue(bar.choices.none { it.id == InboxBar.DONE })

        val rootResult = buildInboxList(emptyList(), settings = InboxListSettings())
        val rootBar = InboxBar.bar(rootResult.groups, InboxBar.DONE, InboxListSettings(), doneDays = 5)
        assertNull(rootBar.empty)
        assertTrue(rootBar.choices.any { it.id == InboxBar.DONE })
    }
}
